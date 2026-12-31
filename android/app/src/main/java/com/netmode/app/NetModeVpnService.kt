package com.netmode.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.IpPrefix
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.ProxyInfo
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.util.Log
import androidx.annotation.RequiresApi
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import com.netmode.core.mobile.Mobile
import com.netmode.core.mobile.Protector
import org.json.JSONArray
import org.json.JSONObject
import java.io.FileInputStream
import java.net.Inet4Address
import java.net.InetAddress
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/**
 * Whole-device entry point for NetMode on Android.
 *
 * Two data paths are supported and selectable in Advanced options:
 *
 *  1. Full-device tunnel (default): a real 0.0.0.0/0 (+ ::/0) TUN interface is
 *     created with DNS 10.0.0.2 and its file descriptor is handed to the Go
 *     core's userspace netstack (`core/tunnel`). Every TCP/UDP flow from every
 *     app enters the TUN; DNS is answered through NetMode's cached DoH engine,
 *     TCP is re-dialed through protected sockets (with SNI split / ECH checks
 *     in those modes) and UDP is relayed with idle cleanup. NetMode itself is
 *     excluded from the VPN and every outbound socket is also passed to
 *     VpnService.protect.
 *  2. System HTTP proxy fallback: the original v0.4 behavior. An unused /32 is
 *     routed into the VPN only to advertise 127.0.0.1:<port> via setHttpProxy.
 *     Apps that follow the system proxy use it; others bypass it. This path is
 *     used automatically when the full-device tunnel cannot start.
 */
class NetModeVpnService : VpnService() {

    private var tun: ParcelFileDescriptor? = null
    private var drainThread: Thread? = null
    private var engineRunning = false
    private val engineWorker = Executors.newSingleThreadExecutor()
    private var connectedSinceWallMs = 0L
    private var lastRepostWallMs = 0L
    private var stopTimedOut = false

    // Full-device tunnel: the original TUN descriptor stays open here so the
    // VPN interface survives a tunnel-core restart (the Go core receives a dup
    // of this descriptor and closing its dup never tears down the interface).
    private var tunnelPfd: ParcelFileDescriptor? = null

    // Underlying-network watcher (Wi-Fi <-> mobile data auto-reconnect).
    private val networkHandler = Handler(Looper.getMainLooper())
    private val networkLock = Any()
    private var networkCallback: ConnectivityManager.NetworkCallback? = null
    private var networkCallbackArmed = false
    private var currentUnderlyingNetwork: Network? = null
    private val networkChangeRunnable = Runnable { handleUnderlyingNetworkChange() }

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(AppLocale.wrap(newBase))
    }

    override fun onCreate() {
        super.onCreate()
        try {
            Mobile.setDataDir(filesDir.absolutePath)
        } catch (t: Throwable) {
            Log.w(TAG, "Could not set the core data directory", t)
        }
        createNotificationChannel()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_START -> {
                startTunnel()
                // START_STICKY asks Android to keep the foreground service
                // (tunnel + notification) alive through task removal and
                // memory pressure while the engine is actually running.
                return if (engineRunning) START_STICKY else START_NOT_STICKY
            }
            ACTION_STOP -> {
                stopTunnel(message = null)
                return START_NOT_STICKY
            }
            ACTION_REPOST -> {
                repostNotification()
                return if (engineRunning || stopTimedOut) START_STICKY else START_NOT_STICKY
            }
            // A null action means the OS restarted the service after the
            // process was killed; the old TUN descriptor is gone with it.
            else -> stopSelf()
        }
        return START_NOT_STICKY
    }

    /** Pushes the new snapshot to the UI and any home screen widgets. */
    private fun updateState(snapshot: NetModeState.Snapshot) {
        NetModeState.update(snapshot)
        NetModeWidgetProvider.refreshWidget(this)
    }

    private fun startTunnel() {
        val config = NetModeConfig(this)
        val mode = config.mode
        val port = config.proxyPort
        connectedSinceWallMs = 0L
        stopTimedOut = false
        unregisterNetworkCallback()

        // Push the saved ad-block allowlist, My Blocklist and category
        // switches to the Go core first so both the full-device tunnel (config
        // JSON below) and the proxy fallback pick them up on this start.
        try {
            Mobile.setAdBlockAllowlist(config.adBlockAllowlist.joinToString(","))
            Mobile.setCustomBlocklist(config.customBlocklist.joinToString(","))
            Mobile.setAdBlockCategoriesJSON(
                JSONObject()
                    .put("ads", config.adBlockAds)
                    .put("tracking", config.adBlockTracking)
                    .put("malware", config.adBlockMalware)
                    .toString()
            )
        } catch (t: Throwable) {
            Log.w(TAG, "Could not apply the ad-block settings", t)
        }
        // Quiet background list check (at most once per 24h, offline-safe:
        // any failure keeps the bundled or cached list active).
        try {
            Thread {
                try {
                    Mobile.maybeRefreshBlocklist()
                } catch (_: Throwable) {
                }
            }.start()
        } catch (_: Throwable) {
        }

        // startForeground() must be called promptly after startForegroundService().
        if (!promoteToForeground(buildNotification(mode, port, connected = false, startWallMs = 0L, fullTunnel = config.tunnelMode))) {
            updateState(
                NetModeState.Snapshot(
                    phase = NetModeState.Phase.ERROR,
                    mode = mode,
                    port = port,
                    message = getString(R.string.error_foreground_service)
                )
            )
            stopSelf()
            return
        }

        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) {
            fail(getString(R.string.error_needs_android10), mode, port)
            return
        }

        updateState(
            NetModeState.Snapshot(
                phase = NetModeState.Phase.CONNECTING,
                mode = mode,
                port = port,
                fullTunnel = config.tunnelMode
            )
        )

        // Changing settings or the mode while connected restarts in place.
        if (tun != null || engineRunning || Mobile.isRunning() || Mobile.isTunnelRunning()) {
            if (!stopEngineBlocking()) {
                Log.e(TAG, "Previous engine did not stop within ${STOP_TIMEOUT_SECONDS}s; aborting restart")
                stopTimedOut = true
                updateState(
                    NetModeState.Snapshot(
                        phase = NetModeState.Phase.ERROR,
                        mode = mode,
                        port = port,
                        message = getString(R.string.error_stop_timeout)
                    )
                )
                notify(buildStopTimeoutNotification())
                return
            }
            closeTunnel()
        }

        val protector = Protector { descriptor -> protect(descriptor.toInt()) }

        if (config.tunnelMode) {
            if (startFullTunnel(config, mode, protector)) {
                markConnected(mode, port, fullTunnel = true, fallbackFromTunnel = false)
                return
            }
            Log.w(TAG, "Full-device tunnel could not start; falling back to the system HTTP proxy mode")
        }

        if (startProxyTunnel(config, mode, port, protector)) {
            markConnected(mode, port, fullTunnel = false, fallbackFromTunnel = config.tunnelMode)
            return
        }
        fail(getString(R.string.error_all_modes_failed), mode, port)
    }

    /** Builds a 0.0.0.0/0 + ::/0 TUN interface and hands its FD to Go. */
    @RequiresApi(Build.VERSION_CODES.Q)
    private fun startFullTunnel(config: NetModeConfig, mode: String, protector: Protector): Boolean {
        val builder = Builder()
            .setSession("NetMode")
            .addAddress(VPN_TUN_ADDRESS, VPN_TUN_PREFIX)
            .addRoute("0.0.0.0", 0)
            .addAddress(VPN_TUN_IPV6_ADDRESS, VPN_TUN_IPV6_PREFIX)
            .addRoute("::", 0)
            .addDnsServer(VPN_TUN_DNS)
            .setMtu(VPN_TUN_MTU)
            .setMetered(false)
            // Keep the Android default (non-blocking): the Go engine puts the
            // descriptor into the runtime poller, so stopping the engine can
            // interrupt the blocked read and close the TUN. A blocking TUN read
            // makes Engine.Stop() (and so the VPN itself) hang forever.

        setConfigureIntent(builder)

        // Keep local LAN traffic outside the VPN when possible. 10.0.0.0/24 is
        // intentionally not excluded because the tunnel's own DNS server
        // (10.0.0.2) lives there; other private 10/8 destinations still work
        // through the tunnel because NetMode's upstream sockets are protected.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            for ((address, prefix) in LAN_EXCLUSIONS) {
                try {
                    builder.excludeRoute(IpPrefix(InetAddress.getByName(address), prefix))
                } catch (t: Throwable) {
                    Log.w(TAG, "Could not exclude LAN route $address/$prefix", t)
                }
            }
        }
        try {
            builder.addDisallowedApplication(packageName)
        } catch (e: Exception) {
            Log.w(TAG, "Could not exclude NetMode from its own VPN", e)
        }
        applyBypassedApps(builder, config)

        val fd = try {
            builder.establish()
        } catch (t: Throwable) {
            Log.e(TAG, "Full-device VPN establish failed", t)
            null
        } ?: return false

        // Own the established descriptor for the lifetime of the VPN interface.
        // The Go core gets a duplicate so restarting the tunnel core never
        // closes the interface itself.
        tunnelPfd = fd
        if (!startTunnelCore(config, protector)) {
            closeTunnel()
            return false
        }
        return true
    }

    /** JSON configuration passed to the Go tunnel launcher. */
    private fun buildTunnelConfigJson(config: NetModeConfig): String = JSONObject().apply {
        put("mode", config.mode)
        put("doh_url", config.dohUrl)
        put("split_size", config.splitSize)
        put("split_delay_ms", config.splitDelayMs)
        put("mtu", VPN_TUN_MTU)
        put("dns_address", VPN_TUN_DNS)
        put("auto_dns", config.autoDnsSwitch)
        put("random_split", config.randomSplitPattern)
        put("ad_block", config.adBlockEnabled)
        put("ad_block_allowlist", JSONArray(config.adBlockAllowlist.toList()))
        put("ad_block_categories", JSONObject().apply {
            put("ads", config.adBlockAds)
            put("tracking", config.adBlockTracking)
            put("malware", config.adBlockMalware)
        })
        put("ad_block_blocklist", JSONArray(config.customBlocklist.toList()))
    }.toString()

    /**
     * Hands a duplicated TUN descriptor to the Go tunnel core. Must run on a
     * thread other than the main thread when restarting a live connection.
     */
    private fun startTunnelCore(config: NetModeConfig, protector: Protector): Boolean {
        val pfd = tunnelPfd ?: return false
        val dup = try {
            ParcelFileDescriptor.dup(pfd.fileDescriptor)
        } catch (t: Throwable) {
            Log.e(TAG, "Could not duplicate the TUN descriptor", t)
            return false
        }
        val rawFd = try {
            dup.detachFd()
        } catch (t: Throwable) {
            Log.e(TAG, "Could not detach the duplicated TUN descriptor", t)
            try {
                dup.close()
            } catch (_: Throwable) {
            }
            return false
        }

        return try {
            Mobile.startTunnel(rawFd.toLong(), buildTunnelConfigJson(config), protector)
            engineRunning = true
            true
        } catch (t: Throwable) {
            Log.e(TAG, "NetMode full-device tunnel failed", t)
            engineRunning = false
            false
        }
    }

    /** The v0.4 system HTTP proxy mode, kept as a rock-solid fallback. */
    @RequiresApi(Build.VERSION_CODES.Q)
    private fun startProxyTunnel(config: NetModeConfig, mode: String, port: Int, protector: Protector): Boolean {
        val builder = Builder()
            .setSession("NetMode")
            .addAddress(VPN_ADDRESS, 32)
            .addRoute(VPN_ROUTE, 32)
            .setMtu(1500)
            .setMetered(false)
            .setBlocking(true)
            .setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", port))
        setConfigureIntent(builder)

        // Keep DNS working for any socket bound to the VPN network: advertise
        // the underlying network's resolvers. No DNS traffic enters the TUN.
        for (server in underlyingDnsServers()) {
            try {
                builder.addDnsServer(server)
            } catch (t: Throwable) {
                Log.w(TAG, "Could not add DNS server $server", t)
            }
        }
        try {
            builder.addDisallowedApplication(packageName)
        } catch (e: Exception) {
            Log.w(TAG, "Could not exclude NetMode from its own VPN", e)
        }
        applyBypassedApps(builder, config)

        val fd = try {
            builder.establish()
        } catch (t: Throwable) {
            Log.e(TAG, "VPN establish failed", t)
            null
        } ?: return false
        tun = fd
        startDrain(fd)

        return try {
            Mobile.start(
                mode,
                "127.0.0.1:$port",
                config.dohUrl,
                config.splitSize.toLong(),
                config.splitDelayMs.toLong(),
                config.autoDnsSwitch,
                config.randomSplitPattern,
                config.adBlockEnabled,
                protector
            )
            engineRunning = true
            true
        } catch (t: Throwable) {
            Log.e(TAG, "NetMode engine failed to start", t)
            engineRunning = false
            closeTunnel()
            false
        }
    }

    /**
     * Applies the user's "Bypass apps" list (per-app split tunneling): every
     * listed package is disallowed from the VPN, so its traffic goes straight
     * out the underlying network instead of through NetMode. NetMode itself is
     * always excluded separately, and packages that were uninstalled after
     * being picked are skipped so a stale entry can never break the connect.
     */
    private fun applyBypassedApps(builder: Builder, config: NetModeConfig) {
        val self = packageName
        for (pkg in config.bypassedPackages) {
            if (pkg.isBlank() || pkg == self) continue
            try {
                builder.addDisallowedApplication(pkg)
            } catch (_: PackageManager.NameNotFoundException) {
                // The app is no longer installed; nothing to exclude.
            } catch (t: Throwable) {
                Log.w(TAG, "Could not bypass $pkg from the VPN", t)
            }
        }
    }

    private fun setConfigureIntent(builder: Builder) {
        try {
            builder.setConfigureIntent(
                PendingIntent.getActivity(
                    this,
                    3,
                    Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
                )
            )
        } catch (t: Throwable) {
            Log.w(TAG, "Could not set the VPN configure intent", t)
        }
    }

    private fun markConnected(mode: String, port: Int, fullTunnel: Boolean, fallbackFromTunnel: Boolean) {
        val startWallMs = System.currentTimeMillis()
        connectedSinceWallMs = startWallMs
        updateState(
            NetModeState.Snapshot(
                phase = NetModeState.Phase.CONNECTED,
                mode = mode,
                port = port,
                connectedAtElapsed = SystemClock.elapsedRealtime(),
                fullTunnel = fullTunnel,
                fallbackFromTunnel = fallbackFromTunnel
            )
        )
        notify(buildNotification(mode, port, connected = true, startWallMs = startWallMs, fullTunnel = fullTunnel))
        registerNetworkCallback()
    }

    // ---------------------------------------------------------------------
    // Auto-reconnect on network switch (Wi-Fi <-> 5G/LTE)
    // ---------------------------------------------------------------------

    /**
     * Watches the underlying physical/telephony networks (NOT_VPN excludes
     * NetMode's own TUN). When the active network changes while connected we
     * debounce briefly, re-race DoH from scratch on the new ISP, and restart
     * the tunnel core if its socket dropped while keeping the VPN interface
     * and notification alive.
     */
    private fun registerNetworkCallback() {
        if (networkCallback != null) return
        val cm = getSystemService(ConnectivityManager::class.java) ?: return
        val request = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                onUnderlyingNetworkEvent(network, available = true)
            }

            override fun onLost(network: Network) {
                onUnderlyingNetworkEvent(network, available = false)
            }
        }
        try {
            cm.registerNetworkCallback(request, callback)
            synchronized(networkLock) {
                networkCallback = callback
                networkCallbackArmed = false
                currentUnderlyingNetwork = null
            }
            Log.i(TAG, "Watching for underlying network changes")
        } catch (t: Throwable) {
            Log.w(TAG, "Could not watch for network changes", t)
        }
    }

    private fun unregisterNetworkCallback() {
        val cm = getSystemService(ConnectivityManager::class.java)
        val callback: ConnectivityManager.NetworkCallback?
        synchronized(networkLock) {
            callback = networkCallback
            networkCallback = null
            networkCallbackArmed = false
            currentUnderlyingNetwork = null
        }
        networkHandler.removeCallbacks(networkChangeRunnable)
        if (cm != null && callback != null) {
            try {
                cm.unregisterNetworkCallback(callback)
            } catch (t: Throwable) {
                Log.w(TAG, "Could not unregister the network callback", t)
            }
        }
    }

    private fun onUnderlyingNetworkEvent(network: Network, available: Boolean) {
        synchronized(networkLock) {
            if (!engineRunning || networkCallback == null) return
            if (!networkCallbackArmed) {
                // The first onAvailable after registering reports the current
                // network; remember it without treating it as a switch.
                if (available) {
                    networkCallbackArmed = true
                    currentUnderlyingNetwork = network
                }
                return
            }
            if (available) {
                if (network == currentUnderlyingNetwork) return
                currentUnderlyingNetwork = network
            } else {
                if (network != currentUnderlyingNetwork) return
                currentUnderlyingNetwork = null
            }
        }
        // Debounce ~500 ms so a Wi-Fi -> mobile handoff settles first.
        networkHandler.removeCallbacks(networkChangeRunnable)
        networkHandler.postDelayed(networkChangeRunnable, NETWORK_CHANGE_DEBOUNCE_MS)
    }

    private fun handleUnderlyingNetworkChange() {
        if (!engineRunning) return
        try {
            engineWorker.execute {
                if (!engineRunning) return@execute
                // Re-race Cloudflare / Google / Quad9 from scratch on the new
                // network: no stale winner, RTT or dead pooled socket.
                try {
                    Mobile.resetAndRaceDNS()
                } catch (t: Throwable) {
                    Log.w(TAG, "DNS re-race after network change failed", t)
                }
                restartTunnelIfDropped()
            }
        } catch (t: Throwable) {
            Log.w(TAG, "Could not schedule the network-change refresh", t)
        }
    }

    /** Restarts only the Go tunnel core when its TUN socket dropped or errored. */
    private fun restartTunnelIfDropped() {
        if (!engineRunning) return
        if (tunnelPfd == null) return // proxy fallback has no TUN core to restart
        val stats = try {
            JSONObject(Mobile.tunnelStats())
        } catch (_: Throwable) {
            JSONObject()
        }
        val lastError = stats.optString("last_error", "")
        val tunSocketError = lastError.startsWith("read TUN") || lastError.startsWith("write TUN")
        val running = try {
            Mobile.isTunnelRunning()
        } catch (_: Throwable) {
            false
        }
        if (running && !tunSocketError) return

        Log.w(TAG, "Tunnel core dropped after a network change; restarting on the live VPN interface")
        try {
            Mobile.stopTunnel()
        } catch (t: Throwable) {
            Log.w(TAG, "Tunnel engine stop before restart failed", t)
        }
        val config = NetModeConfig(this)
        val protector = Protector { descriptor -> protect(descriptor.toInt()) }
        if (startTunnelCore(config, protector)) {
            Log.i(TAG, "Tunnel core restarted after network change")
        } else {
            Log.e(TAG, "Tunnel core restart after network change failed")
        }
    }

    /**
     * Called when the notification is dismissed (Android 14+ can allow swiping
     * an ongoing foreground notification). Re-posts it once only while the VPN
     * is genuinely still connected, guarded against tight loops.
     */
    private fun repostNotification() {
        val connected = engineRunning && connectedSinceWallMs > 0L
        if (!connected && !stopTimedOut) return
        val now = System.currentTimeMillis()
        if (now - lastRepostWallMs < REPOST_MIN_INTERVAL_MS) return
        lastRepostWallMs = now
        if (!connected && stopTimedOut) {
            notify(buildStopTimeoutNotification())
            return
        }
        val config = NetModeConfig(this)
        notify(
            buildNotification(
                config.mode,
                config.proxyPort,
                connected = true,
                startWallMs = connectedSinceWallMs,
                fullTunnel = config.tunnelMode
            )
        )
    }

    private fun fail(message: String, mode: String, port: Int) {
        connectedSinceWallMs = 0L
        unregisterNetworkCallback()
        val stopped = stopEngineBlocking()
        closeTunnel()
        if (!stopped) {
            Log.e(TAG, "Engine stop timed out after ${STOP_TIMEOUT_SECONDS}s while reporting a failure")
            stopTimedOut = true
            updateState(
                NetModeState.Snapshot(
                    phase = NetModeState.Phase.ERROR,
                    mode = mode,
                    port = port,
                    message = "$message ${getString(R.string.error_stop_timeout)}"
                )
            )
            notify(buildStopTimeoutNotification())
            return
        }
        updateState(
            NetModeState.Snapshot(
                phase = NetModeState.Phase.ERROR,
                mode = mode,
                port = port,
                message = message
            )
        )
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    /**
     * Disconnects the tunnel and stops the engine. Returns true when the
     * engine actually stopped within the timeout and the notification and
     * service were torn down cleanly.
     */
    private fun stopTunnel(message: String?): Boolean {
        connectedSinceWallMs = 0L
        unregisterNetworkCallback()
        val stopped = stopEngineBlocking()
        closeTunnel()
        val config = NetModeConfig(this)
        if (!stopped) {
            // Never show DISCONNECTED while the Go engine is still inside
            // Stop(): the TUN descriptor and VPN interface may still be alive.
            Log.e(TAG, "Engine stop timed out after ${STOP_TIMEOUT_SECONDS}s")
            stopTimedOut = true
            updateState(
                NetModeState.Snapshot(
                    phase = NetModeState.Phase.ERROR,
                    mode = config.mode,
                    port = config.proxyPort,
                    message = getString(R.string.error_stop_timeout)
                )
            )
            notify(buildStopTimeoutNotification())
            return false
        }
        stopTimedOut = false
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
        updateState(
            NetModeState.Snapshot(
                phase = if (message != null) NetModeState.Phase.ERROR else NetModeState.Phase.DISCONNECTED,
                mode = config.mode,
                port = config.proxyPort,
                message = message
            )
        )
        stopSelf()
        return true
    }

    /**
     * Stops the Go proxy and/or tunnel engine on a worker thread and waits
     * briefly. Returns true only when the engine confirmed it stopped.
     */
    private fun stopEngineBlocking(): Boolean {
        engineRunning = false
        val latch = CountDownLatch(1)
        return try {
            engineWorker.execute {
                try {
                    Mobile.stop()
                } catch (t: Throwable) {
                    Log.w(TAG, "Proxy engine stop failed", t)
                }
                try {
                    Mobile.stopTunnel()
                } catch (t: Throwable) {
                    Log.w(TAG, "Tunnel engine stop failed", t)
                } finally {
                    latch.countDown()
                }
            }
            latch.await(STOP_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        } catch (t: Throwable) {
            Log.w(TAG, "Engine stop wait failed", t)
            false
        }
    }

    private fun closeTunnel() {
        drainThread?.interrupt()
        drainThread = null
        try {
            tun?.close()
        } catch (_: Throwable) {
        }
        tun = null
        try {
            tunnelPfd?.close()
        } catch (_: Throwable) {
        }
        tunnelPfd = null
    }

    /** Reads and discards anything that reaches the proxy-only TUN so its queue never fills. */
    private fun startDrain(pfd: ParcelFileDescriptor) {
        drainThread?.interrupt()
        drainThread = Thread({
            val buffer = ByteArray(32 * 1024)
            try {
                FileInputStream(pfd.fileDescriptor).use { input ->
                    while (!Thread.currentThread().isInterrupted) {
                        if (input.read(buffer) < 0) break
                    }
                }
            } catch (_: Throwable) {
                // The TUN was closed on disconnect; the reader simply ends.
            }
        }, "netmode-tun-drain").apply {
            isDaemon = true
            start()
        }
    }

    /** DNS servers of the active underlying network (this app is outside the VPN). */
    private fun underlyingDnsServers(): List<String> {
        return try {
            val cm = getSystemService(ConnectivityManager::class.java)
            cm?.activeNetwork?.let { cm.getLinkProperties(it) }?.dnsServers.orEmpty()
                .filterIsInstance<Inet4Address>()
                .mapNotNull { it.hostAddress }
        } catch (t: Throwable) {
            Log.w(TAG, "Could not read underlying DNS servers", t)
            emptyList()
        }
    }

    /** Another VPN took over, or the user disconnected NetMode in system settings. */
    override fun onRevoke() {
        stopTunnel(message = null)
        super.onRevoke()
    }

    /**
     * Swiping the app away from Recents only removes the activity task. The
     * service is declared with stopWithTask="false" and returns START_STICKY,
     * so the tunnel and its persistent foreground notification keep running
     * until the user taps Disconnect or Android revokes the VPN.
     */
    override fun onTaskRemoved(rootIntent: Intent?) {
        Log.i(TAG, "Task removed; keeping the VPN service and notification alive")
        super.onTaskRemoved(rootIntent)
    }

    override fun onDestroy() {
        unregisterNetworkCallback()
        stopEngineBlocking()
        closeTunnel()
        engineWorker.shutdownNow()
        super.onDestroy()
    }

    private fun promoteToForeground(notification: Notification): Boolean {
        return try {
            val type = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE
            } else {
                0
            }
            ServiceCompat.startForeground(this, NOTIFICATION_ID, notification, type)
            true
        } catch (t: Throwable) {
            Log.e(TAG, "startForeground failed", t)
            false
        }
    }

    private fun createNotificationChannel() {
        val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val channel = NotificationChannel(
            CHANNEL_ID,
            getString(R.string.notif_channel_name),
            NotificationManager.IMPORTANCE_LOW
        )
        channel.description = getString(R.string.notif_channel_desc)
        channel.setShowBadge(false)
        channel.lockscreenVisibility = Notification.VISIBILITY_PUBLIC
        manager.createNotificationChannel(channel)
    }

    private fun buildNotification(
        mode: String,
        port: Int,
        connected: Boolean,
        startWallMs: Long,
        fullTunnel: Boolean
    ): Notification {
        val openIntent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val contentIntent = PendingIntent.getActivity(
            this,
            1,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val stopIntent = PendingIntent.getService(
            this,
            2,
            Intent(this, NetModeVpnService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val repostIntent = PendingIntent.getService(
            this,
            4,
            Intent(this, NetModeVpnService::class.java).setAction(ACTION_REPOST),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val text = if (fullTunnel) {
            getString(R.string.notif_text_tunnel_fmt, NetModeConfig.modeLabel(mode))
        } else {
            getString(R.string.notif_text_fmt, NetModeConfig.modeLabel(mode), port)
        }
        val builder = NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_netmode)
            .setColor(0xFF102A7C.toInt())
            .setContentTitle(
                getString(if (connected) R.string.notif_title_connected else R.string.notif_title_connecting)
            )
            .setContentText(text)
            .setContentIntent(contentIntent)
            .setOngoing(true)
            .setAutoCancel(false)
            .setDeleteIntent(repostIntent)
            .setOnlyAlertOnce(true)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)

        if (connected) {
            // Counts up from the moment the connection became live.
            builder.setUsesChronometer(true).setWhen(startWallMs)
            builder.addAction(0, getString(R.string.notif_action_disconnect), stopIntent)
        }
        val notification = builder.build()
        notification.flags = notification.flags or Notification.FLAG_NO_CLEAR or Notification.FLAG_ONGOING_EVENT
        return notification
    }

    private fun notify(notification: Notification) {
        val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        manager.notify(NOTIFICATION_ID, notification)
    }

    /**
     * Honest persistent notification shown when the Go engine did not stop
     * within the timeout. It stays ongoing and uncleareable, and tapping
     * Disconnect retries the stop.
     */
    private fun buildStopTimeoutNotification(): Notification {
        val openIntent = Intent(this, MainActivity::class.java).apply {
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val contentIntent = PendingIntent.getActivity(
            this,
            1,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val stopIntent = PendingIntent.getService(
            this,
            2,
            Intent(this, NetModeVpnService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val repostIntent = PendingIntent.getService(
            this,
            4,
            Intent(this, NetModeVpnService::class.java).setAction(ACTION_REPOST),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val builder = NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_netmode)
            .setColor(0xFF102A7C.toInt())
            .setContentTitle(getString(R.string.notif_title_stop_timeout))
            .setContentText(getString(R.string.notif_text_stop_timeout))
            .setContentIntent(contentIntent)
            .setOngoing(true)
            .setAutoCancel(false)
            .setDeleteIntent(repostIntent)
            .setOnlyAlertOnce(true)
            .setCategory(NotificationCompat.CATEGORY_SERVICE)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .addAction(0, getString(R.string.notif_action_disconnect), stopIntent)
        val notification = builder.build()
        notification.flags = notification.flags or Notification.FLAG_NO_CLEAR or Notification.FLAG_ONGOING_EVENT
        return notification
    }

    companion object {
        private const val TAG = "NetModeVpn"
        const val ACTION_START = "com.netmode.app.action.START"
        const val ACTION_STOP = "com.netmode.app.action.STOP"
        const val ACTION_REPOST = "com.netmode.app.action.REPOST"
        private const val CHANNEL_ID = "netmode_connection"
        private const val NOTIFICATION_ID = 1001
        private const val STOP_TIMEOUT_SECONDS = 4L
        private const val REPOST_MIN_INTERVAL_MS = 1000L
        private const val NETWORK_CHANGE_DEBOUNCE_MS = 500L

        // Full-device tunnel interface parameters (DNS 10.0.0.2 is intercepted
        // by the Go userspace DoH engine; gVisor's internal address is 10.0.0.254).
        private const val VPN_TUN_ADDRESS = "10.0.0.1"
        private const val VPN_TUN_PREFIX = 24
        private const val VPN_TUN_IPV6_ADDRESS = "fd00::1"
        private const val VPN_TUN_IPV6_PREFIX = 64
        private const val VPN_TUN_DNS = "10.0.0.2"
        // Local point-to-point TUN MTU: carrier traffic still uses standard host
        // sockets (path MTU untouched), so jumbo 16 KiB packets cut per-packet
        // overhead inside the userspace engine without breaking mobile networks.
        private const val VPN_TUN_MTU = 16384

        private val LAN_EXCLUSIONS = listOf(
            "192.168.0.0" to 16,
            "172.16.0.0" to 12,
            "169.254.0.0" to 16
        )

        // The system HTTP proxy fallback only advertises the local proxy.
        // Traffic to this unused documentation-range /32 (RFC 5737 TEST-NET-2)
        // enters the TUN buffer and is dropped.
        private const val VPN_ADDRESS = "198.51.100.2"
        private const val VPN_ROUTE = "198.51.100.0"
    }
}

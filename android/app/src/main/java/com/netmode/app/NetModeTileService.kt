package com.netmode.app

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.drawable.Icon
import android.net.VpnService
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import androidx.core.content.ContextCompat

/**
 * Quick Settings tile: shows the live NetMode state and toggles the VPN.
 *
 *  - Connected / connecting -> tapping stops the VPN.
 *  - Disconnected, VPN consent already granted -> starts the VPN directly.
 *  - Disconnected, consent still needed -> opens MainActivity to request it.
 */
class NetModeTileService : TileService(), NetModeState.Listener {

    private var listening = false

    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(AppLocale.wrap(newBase))
    }

    override fun onStartListening() {
        super.onStartListening()
        if (!listening) {
            listening = true
            NetModeState.addListener(this)
        }
        refreshTile()
    }

    override fun onStopListening() {
        super.onStopListening()
        if (listening) {
            listening = false
            NetModeState.removeListener(this)
        }
    }

    override fun onClick() {
        super.onClick()
        if (isLocked) {
            unlockAndRun { toggleConnection() }
        } else {
            toggleConnection()
        }
    }

    override fun onStateChanged(snapshot: NetModeState.Snapshot) {
        refreshTile()
    }

    private fun toggleConnection() {
        val phase = NetModeState.snapshot.phase
        if (phase == NetModeState.Phase.CONNECTED || phase == NetModeState.Phase.CONNECTING) {
            try {
                startService(Intent(this, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_STOP))
            } catch (_: Throwable) {
                // If the service is already gone there is nothing left to stop.
            }
            return
        }
        if (VpnService.prepare(this) == null) {
            val start = Intent(this, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_START)
            try {
                ContextCompat.startForegroundService(this, start)
            } catch (_: Throwable) {
                // Android 14/15 can reject a foreground service start straight
                // from a tile; opening the app starts it from the foreground.
                openMainToConnect()
            }
        } else {
            openMainToConnect()
        }
    }

    @SuppressLint("StartActivityAndCollapseDeprecated")
    private fun openMainToConnect() {
        val intent = Intent(this, MainActivity::class.java).apply {
            action = MainActivity.ACTION_CONNECT
            flags = Intent.FLAG_ACTIVITY_NEW_TASK or
                Intent.FLAG_ACTIVITY_SINGLE_TOP or
                Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            val pending = PendingIntent.getActivity(
                this,
                REQUEST_CODE_OPEN_MAIN,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )
            startActivityAndCollapse(pending)
        } else {
            @Suppress("DEPRECATION")
            startActivityAndCollapse(intent)
        }
    }

    private fun refreshTile() {
        val tile = qsTile ?: return
        val snapshot = NetModeState.snapshot
        val modeLabel = NetModeConfig.modeLabel(snapshot.mode)
        val active = snapshot.phase == NetModeState.Phase.CONNECTED ||
            snapshot.phase == NetModeState.Phase.CONNECTING
        tile.state = if (active) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        when (snapshot.phase) {
            NetModeState.Phase.CONNECTED -> {
                tile.label = getString(R.string.tile_label_connected_fmt, modeLabel)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    tile.subtitle = getString(R.string.tile_subtitle_connected)
                }
            }
            NetModeState.Phase.CONNECTING -> {
                tile.label = getString(R.string.app_name)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    tile.subtitle = getString(R.string.tile_subtitle_connecting)
                }
            }
            else -> {
                tile.label = getString(R.string.app_name)
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                    tile.subtitle = getString(R.string.tile_subtitle_off)
                }
            }
        }
        tile.icon = Icon.createWithResource(this, R.drawable.ic_qs_netmode)
        tile.contentDescription = tile.label
        tile.updateTile()
    }

    private companion object {
        const val REQUEST_CODE_OPEN_MAIN = 10
    }
}

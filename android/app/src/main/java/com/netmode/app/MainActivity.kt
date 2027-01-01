package com.netmode.app

import android.Manifest
import android.app.Dialog
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Color
import android.graphics.RenderEffect
import android.graphics.Shader
import android.graphics.Typeface
import android.graphics.drawable.ColorDrawable
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.os.SystemClock
import android.provider.Settings
import android.util.TypedValue
import android.view.Gravity
import android.view.HapticFeedbackConstants
import android.view.View
import android.view.ViewGroup
import android.view.Window
import android.view.animation.DecelerateInterpolator
import android.view.inputmethod.InputMethodManager
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.TextView
import androidx.appcompat.widget.SwitchCompat
import android.widget.Toast
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.appcompat.app.AppCompatDelegate
import androidx.core.content.ContextCompat
import androidx.core.os.LocaleListCompat
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.updatePadding
import com.netmode.core.mobile.Mobile
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.InetSocketAddress
import java.net.Proxy
import java.net.URL
import java.text.NumberFormat
import java.util.Locale
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.sin

/**
 * Single-screen NetMode UI: first-launch welcome, the Connect home screen
 * with the signature line animation and live timer, and the settings sheet.
 */
class MainActivity : AppCompatActivity(), NetModeState.Listener {

    private lateinit var config: NetModeConfig

    private lateinit var rootView: View
    private lateinit var welcomeRoot: View
    private lateinit var languageRoot: View
    private lateinit var homeRoot: View
    private lateinit var homeScroll: View
    private lateinit var netsendRoot: FrameLayout
    private lateinit var navHomeView: View
    private lateinit var navNetSendView: View
    private lateinit var navMenuView: View
    private var activeTab = "home"
    private var netSendPanel: NetSendPanel? = null
    private var breachAlertShowing = false
    private lateinit var brandBar: View
    private lateinit var bottomNav: View
    private lateinit var signatureLine: SignatureLineView
    private lateinit var statusText: TextView
    private lateinit var detailText: TextView
    private lateinit var connectButton: ConnectButtonView
    private lateinit var modePill: View
    private lateinit var modePillText: TextView
    private lateinit var timerChip: View
    private lateinit var timerDot: View
    private lateinit var timerText: TextView
    private lateinit var latencyText: TextView

    private lateinit var menuOverlay: View
    private lateinit var menuScrim: View
    private lateinit var menuSheet: View
    private lateinit var etDohUrl: EditText
    private lateinit var etPort: EditText
    private lateinit var etSplitDelay: EditText
    private lateinit var tvSplitSize: TextView
    private lateinit var chipThemeLight: TextView
    private lateinit var chipThemeDark: TextView
    private lateinit var chipThemeSystem: TextView
    private lateinit var chipLangSystem: TextView
    private lateinit var chipLangEn: TextView
    private lateinit var chipLangKo: TextView
    private lateinit var chipLangJa: TextView
    private lateinit var tvLangTitle: TextView
    private lateinit var tvLangSubtitle: TextView
    private lateinit var langCardEn: TextView
    private lateinit var langCardKo: TextView
    private lateinit var langCardJa: TextView
    private lateinit var btnLangContinue: TextView
    private lateinit var advToggle: View
    private lateinit var advChevron: View
    private lateinit var advancedContainer: View
    private lateinit var tvUpdateStatus: TextView
    private lateinit var tvVersion: TextView
    private lateinit var switchAutoUpdate: SwitchCompat
    private lateinit var switchTunnelMode: SwitchCompat
    private lateinit var switchAdBlock: SwitchCompat
    private lateinit var tvAdBlockStatus: TextView
    private lateinit var tvTunnelStats: TextView
    private lateinit var btnBypassApps: View
    private lateinit var tvBypassSummary: TextView
    private lateinit var switchAutoDns: SwitchCompat
    private lateinit var tvDnsLiveStatus: TextView
    private lateinit var tvDohUrlLabel: TextView
    private lateinit var tvDohUrlHelp: TextView
    private lateinit var switchRandomSplit: SwitchCompat
    private lateinit var btnLiveStats: View
    private lateinit var tvStatsSummary: TextView
    private lateinit var btnAdBlockAllowlist: View
    private lateinit var tvAllowlistSummary: TextView
    private lateinit var switchBlockAds: SwitchCompat
    private lateinit var switchBlockTracking: SwitchCompat
    private lateinit var switchBlockMalware: SwitchCompat
    private lateinit var tvBlockCategoriesLocked: TextView
    private lateinit var btnEmailBreach: View
    private lateinit var btnBlockedLog: View
    private lateinit var tvBlockedLogSummary: TextView
    private lateinit var btnMyBlocklist: View
    private lateinit var tvBlocklistSummary: TextView
    private lateinit var btnRefreshBlocklist: View
    private lateinit var tvBlocklistUpdateSummary: TextView
    private lateinit var btnBatteryOptimization: View
    private lateinit var tvBatterySummary: TextView
    private var bindingBlockCategories = false
    private var blocklistRefreshRunning = false

    private var pendingAutoDns = true
    private var pendingRandomSplit = true
    private var pendingAdBlock = true
    private var onboardingLanguage = NetModeConfig.LANGUAGE_EN
    private var dnsAutoRunning = false
    private val dnsInFlight = AtomicBoolean(false)
    private var liveDnsValid = false
    private var liveDnsAuto = false
    private var liveDnsName = ""
    private var liveDnsUrl = ""
    private var liveDnsRttMs = -1L
    private var liveDnsConnected = false
    private val dnsExecutor = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "netmode-dns-status").apply { isDaemon = true }
    }

    private var menuOpen = false
    private var autoUpdatePromptShown = false
    private var advancedExpanded = false
    private var pendingSplitSize = NetModeConfig.DEFAULT_SPLIT_SIZE
    private var pendingSplitDelayMs = NetModeConfig.DEFAULT_SPLIT_DELAY_MS
    private var pendingTunnelMode = true
    private var updateBusy = false
    private var pendingConnectRequest = false
    private var latencyActive = false
    private var latencyGeneration = 0
    private val latencyExecutor = Executors.newSingleThreadExecutor { runnable ->
        Thread(runnable, "netmode-latency").apply { isDaemon = true }
    }

    private val main = Handler(Looper.getMainLooper())
    private var timerRunning = false
    private val timerTick = object : Runnable {
        override fun run() {
            updateTimer()
            if (timerRunning) main.postDelayed(this, 500)
        }
    }

    private var statsRunning = false
    private val statsTick = object : Runnable {
        override fun run() {
            updateTunnelStats()
            if (statsRunning) main.postDelayed(this, STATS_INTERVAL_MS)
        }
    }

    private val latencyTick = object : Runnable {
        override fun run() {
            if (!latencyActive) return
            val snapshot = NetModeState.snapshot
            if (snapshot.phase != NetModeState.Phase.CONNECTED) {
                stopLatency()
                return
            }
            val generation = latencyGeneration
            val port = snapshot.port
            latencyExecutor.execute {
                val result = measureLatency(port, snapshot.fullTunnel)
                main.post {
                    if (!latencyActive || generation != latencyGeneration) return@post
                    if (NetModeState.snapshot.phase != NetModeState.Phase.CONNECTED) return@post
                    latencyText.text = if (result != null) {
                        getString(R.string.latency_value_fmt, result)
                    } else {
                        getString(R.string.latency_placeholder)
                    }
                }
            }
            main.postDelayed(this, LATENCY_INTERVAL_MS)
        }
    }

    /** Periodically reads the live DNS resolver status (and re-races while on). */
    private val dnsTick = object : Runnable {
        override fun run() {
            pollDnsStatus()
            if (dnsAutoRunning) main.postDelayed(this, DNS_POLL_INTERVAL_MS)
        }
    }

    private val vpnConsentLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == RESULT_OK) {
            startVpnService()
        } else {
            showToast(getString(R.string.error_vpn_permission))
        }
    }

    private val notificationPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { _ ->
        // Whether or not notifications are allowed, continue to the VPN prompt.
        requestVpnConsent()
    }

    // NetSend Nearby Bluetooth permissions (requested only when the user opens
    // the NetSend tab or taps Scan, never on app launch).
    private val netSendBluetoothPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.RequestMultiplePermissions()
    ) { _ ->
        netSendPanel?.onBluetoothPermissionsResult()
    }

    // NetSend file picker (SAF document picker).
    private val netSendFilePickerLauncher = registerForActivityResult(
        ActivityResultContracts.OpenDocument()
    ) { uri ->
        netSendPanel?.onFilePicked(uri)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        // Apply the saved app language before the activity inflates any
        // string so System / English / 한국어 / 日本語 are live immediately.
        applySavedLanguage()
        config = NetModeConfig(this)
        AppCompatDelegate.setDefaultNightMode(nightModeFor(config.themeMode))
        super.onCreate(savedInstanceState)
        try {
            Mobile.setDataDir(filesDir.absolutePath)
        } catch (_: Throwable) {
        }
        WindowCompat.setDecorFitsSystemWindows(window, false)
        setContentView(R.layout.activity_main)

        bindViews()
        netSendPanel = NetSendPanel(this, netsendRoot)
        setupWindow()
        setupInsets()
        setupListeners()
        setupBackHandling()

        menuOverlay.visibility = View.GONE
        applyWelcomeState(animate = false)
        refreshHome(NetModeState.snapshot)
        tvVersion.text = getString(R.string.about_version_fmt, BuildConfig.VERSION_NAME, Mobile.version())
        handleLaunchIntent(intent)
        if (savedInstanceState == null) {
            scheduleAutoUpdateCheck()
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleLaunchIntent(intent)
    }

    override fun onResume() {
        super.onResume()
        refreshBatterySummary()
        maybeShowBatteryPrompt()
        maybeRunBreachWatchCheck()
        if (activeTab == "netsend") netSendPanel?.onShown()
        if (pendingConnectRequest) {
            pendingConnectRequest = false
            if (!config.welcomeCompleted) {
                config.welcomeCompleted = true
                applyWelcomeState(animate = true)
            }
            val phase = NetModeState.snapshot.phase
            if (phase == NetModeState.Phase.DISCONNECTED || phase == NetModeState.Phase.ERROR) {
                onConnectClicked()
            }
        }
    }

    /** A Quick Settings tile or home screen widget asked us to connect. */
    private fun handleLaunchIntent(intent: Intent?) {
        if (intent == null) return
        val wantsConnect = intent.action == ACTION_CONNECT ||
            intent.getBooleanExtra(EXTRA_CONNECT, false)
        if (!wantsConnect) return
        intent.action = null
        intent.removeExtra(EXTRA_CONNECT)
        pendingConnectRequest = true
    }

    override fun onStart() {
        super.onStart()
        NetModeState.addListener(this)
        startDnsPolling()
    }

    override fun onStop() {
        super.onStop()
        netSendPanel?.onActivityStopped()
        NetModeState.removeListener(this)
        stopTimer()
        stopLatency()
        stopStats()
        stopDnsPolling()
    }

    override fun onDestroy() {
        stopTimer()
        stopLatency()
        stopStats()
        stopDnsPolling()
        main.removeCallbacks(timerTick)
        main.removeCallbacks(dnsTick)
        latencyExecutor.shutdownNow()
        dnsExecutor.shutdownNow()
        super.onDestroy()
    }

    // ---------------------------------------------------------------------
    // Setup
    // ---------------------------------------------------------------------

    private fun bindViews() {
        rootView = findViewById(R.id.root)
        welcomeRoot = findViewById(R.id.welcomeRoot)
        languageRoot = findViewById(R.id.languageRoot)
        homeRoot = findViewById(R.id.homeRoot)
        homeScroll = findViewById(R.id.homeScroll)
        netsendRoot = findViewById(R.id.netsendRoot)
        navHomeView = findViewById(R.id.navHome)
        navNetSendView = findViewById(R.id.navNetSend)
        navMenuView = findViewById(R.id.navMenu)
        brandBar = findViewById(R.id.brandBar)
        bottomNav = findViewById(R.id.bottomNav)
        signatureLine = findViewById(R.id.signatureLine)
        statusText = findViewById(R.id.statusText)
        detailText = findViewById(R.id.detailText)
        connectButton = findViewById(R.id.connectButton)
        modePill = findViewById(R.id.modePill)
        modePillText = findViewById(R.id.modePillText)
        timerChip = findViewById(R.id.timerChip)
        timerDot = findViewById(R.id.timerDot)
        timerText = findViewById(R.id.timerText)
        latencyText = findViewById(R.id.latencyText)

        menuOverlay = findViewById(R.id.menuOverlay)
        menuScrim = findViewById(R.id.menuScrim)
        menuSheet = findViewById(R.id.menuSheet)
        etDohUrl = findViewById(R.id.etDohUrl)
        etPort = findViewById(R.id.etPort)
        etSplitDelay = findViewById(R.id.etSplitDelay)
        tvSplitSize = findViewById(R.id.tvSplitSize)
        chipThemeLight = findViewById(R.id.chipThemeLight)
        chipThemeDark = findViewById(R.id.chipThemeDark)
        chipThemeSystem = findViewById(R.id.chipThemeSystem)
        chipLangSystem = findViewById(R.id.chipLangSystem)
        chipLangEn = findViewById(R.id.chipLangEn)
        chipLangKo = findViewById(R.id.chipLangKo)
        chipLangJa = findViewById(R.id.chipLangJa)
        tvLangTitle = findViewById(R.id.tvLangTitle)
        tvLangSubtitle = findViewById(R.id.tvLangSubtitle)
        langCardEn = findViewById(R.id.langCardEn)
        langCardKo = findViewById(R.id.langCardKo)
        langCardJa = findViewById(R.id.langCardJa)
        btnLangContinue = findViewById(R.id.btnLangContinue)
        advToggle = findViewById(R.id.advToggle)
        advChevron = findViewById(R.id.advChevron)
        advancedContainer = findViewById(R.id.advancedContainer)
        tvUpdateStatus = findViewById(R.id.tvUpdateStatus)
        tvVersion = findViewById(R.id.tvVersion)
        switchAutoUpdate = findViewById(R.id.switchAutoUpdate)
        switchTunnelMode = findViewById(R.id.switchTunnelMode)
        switchAdBlock = findViewById(R.id.switchAdBlock)
        tvAdBlockStatus = findViewById(R.id.tvAdBlockStatus)
        tvTunnelStats = findViewById(R.id.tvTunnelStats)
        btnBypassApps = findViewById(R.id.btnBypassApps)
        tvBypassSummary = findViewById(R.id.tvBypassSummary)
        switchAutoDns = findViewById(R.id.switchAutoDns)
        tvDnsLiveStatus = findViewById(R.id.tvDnsLiveStatus)
        tvDohUrlLabel = findViewById(R.id.tvDohUrlLabel)
        tvDohUrlHelp = findViewById(R.id.tvDohUrlHelp)
        switchRandomSplit = findViewById(R.id.switchRandomSplit)
        btnLiveStats = findViewById(R.id.btnLiveStats)
        tvStatsSummary = findViewById(R.id.tvStatsSummary)
        btnAdBlockAllowlist = findViewById(R.id.btnAdBlockAllowlist)
        tvAllowlistSummary = findViewById(R.id.tvAllowlistSummary)
        switchBlockAds = findViewById(R.id.switchBlockAds)
        switchBlockTracking = findViewById(R.id.switchBlockTracking)
        switchBlockMalware = findViewById(R.id.switchBlockMalware)
        tvBlockCategoriesLocked = findViewById(R.id.tvBlockCategoriesLocked)
        btnEmailBreach = findViewById(R.id.btnEmailBreach)
        btnBlockedLog = findViewById(R.id.btnBlockedLog)
        tvBlockedLogSummary = findViewById(R.id.tvBlockedLogSummary)
        btnMyBlocklist = findViewById(R.id.btnMyBlocklist)
        tvBlocklistSummary = findViewById(R.id.tvBlocklistSummary)
        btnRefreshBlocklist = findViewById(R.id.btnRefreshBlocklist)
        tvBlocklistUpdateSummary = findViewById(R.id.tvBlocklistUpdateSummary)
        btnBatteryOptimization = findViewById(R.id.btnBatteryOptimization)
        tvBatterySummary = findViewById(R.id.tvBatterySummary)
    }

    @Suppress("DEPRECATION")
    private fun setupWindow() {
        // Edge-to-edge: the system bars stay transparent over the sky-blue
        // background so no white stripe appears below the bottom navigation bar.
        window.statusBarColor = Color.TRANSPARENT
        window.navigationBarColor = Color.TRANSPARENT
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            window.isStatusBarContrastEnforced = false
            window.isNavigationBarContrastEnforced = false
            window.navigationBarDividerColor = Color.TRANSPARENT
        }
        applySystemBarAppearance(showWelcome = !config.welcomeCompleted)
    }

    private fun nightModeFor(themeMode: String): Int = when (NetModeConfig.normalizeThemeMode(themeMode)) {
        NetModeConfig.THEME_DARK -> AppCompatDelegate.MODE_NIGHT_YES
        NetModeConfig.THEME_SYSTEM -> AppCompatDelegate.MODE_NIGHT_FOLLOW_SYSTEM
        else -> AppCompatDelegate.MODE_NIGHT_NO
    }

    private fun isNightActive(): Boolean =
        (resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES

    /** Transparent bars over the app background; icons turn light in dark mode. */
    private fun applySystemBarAppearance(showWelcome: Boolean) {
        val controller = WindowCompat.getInsetsController(window, window.decorView)
        val lightIcons = if (showWelcome) false else isNightActive()
        controller.isAppearanceLightStatusBars = !lightIcons
        controller.isAppearanceLightNavigationBars = !lightIcons
    }

    private fun setupInsets() {
        val baseBrandTop = (10 * resources.displayMetrics.density).toInt()
        ViewCompat.setOnApplyWindowInsetsListener(rootView) { _, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars())
            val ime = insets.getInsets(WindowInsetsCompat.Type.ime())

            brandBar.updatePadding(top = baseBrandTop + bars.top)
            val navLp = bottomNav.layoutParams as ViewGroup.MarginLayoutParams
            if (navLp.bottomMargin != bars.bottom) {
                navLp.bottomMargin = bars.bottom
                bottomNav.layoutParams = navLp
            }
            welcomeRoot.updatePadding(top = bars.top, bottom = bars.bottom)
            menuSheet.updatePadding(bottom = maxOf(bars.bottom, ime.bottom))
            insets
        }
    }

    private fun setupListeners() {
        findViewById<View>(R.id.btnLetsGo).setOnClickListener {
            showLanguageStep()
        }
        langCardEn.setOnClickListener { selectOnboardingLanguage(NetModeConfig.LANGUAGE_EN) }
        langCardKo.setOnClickListener { selectOnboardingLanguage(NetModeConfig.LANGUAGE_KO) }
        langCardJa.setOnClickListener { selectOnboardingLanguage(NetModeConfig.LANGUAGE_JA) }
        btnLangContinue.setOnClickListener { finishOnboarding() }
        connectButton.setOnClickListener { onConnectClicked() }
        modePill.setOnClickListener { showModeMenu() }
        navHomeView.setOnClickListener {
            closeMenu()
            showTab("home")
        }
        navNetSendView.setOnClickListener {
            closeMenu()
            showTab("netsend")
        }
        navMenuView.setOnClickListener { openMenu() }
        findViewById<View>(R.id.btnCloseMenu).setOnClickListener { closeMenu() }
        menuScrim.setOnClickListener { closeMenu() }
        findViewById<View>(R.id.btnCheckProtection).setOnClickListener {
            haptic(it)
            hideKeyboard()
            closeMenu()
            ProtectionCheckDialog(this, config).show()
        }

        chipThemeLight.setOnClickListener { selectTheme(NetModeConfig.THEME_LIGHT) }
        chipThemeDark.setOnClickListener { selectTheme(NetModeConfig.THEME_DARK) }
        chipThemeSystem.setOnClickListener { selectTheme(NetModeConfig.THEME_SYSTEM) }
        chipLangSystem.setOnClickListener { selectLanguage(NetModeConfig.LANGUAGE_SYSTEM) }
        chipLangEn.setOnClickListener { selectLanguage(NetModeConfig.LANGUAGE_EN) }
        chipLangKo.setOnClickListener { selectLanguage(NetModeConfig.LANGUAGE_KO) }
        chipLangJa.setOnClickListener { selectLanguage(NetModeConfig.LANGUAGE_JA) }
        advToggle.setOnClickListener { toggleAdvanced() }

        findViewById<View>(R.id.btnSplitMinus).setOnClickListener { changePendingSplitSize(-1) }
        findViewById<View>(R.id.btnSplitPlus).setOnClickListener { changePendingSplitSize(1) }

        findViewById<View>(R.id.btnSave).setOnClickListener { saveSettings() }
        findViewById<View>(R.id.btnCheckUpdates).setOnClickListener { runUpdateCheck() }
        switchAutoUpdate.setOnCheckedChangeListener { _, checked ->
            if (!config.autoUpdateCheck != checked) {
                config.autoUpdateCheck = checked
            }
        }
        switchTunnelMode.setOnCheckedChangeListener { _, checked ->
            pendingTunnelMode = checked
        }
        switchAdBlock.setOnCheckedChangeListener { _, checked ->
            pendingAdBlock = checked
            applyCategoryLockState()
        }
        btnBypassApps.setOnClickListener { openBypassApps() }
        btnLiveStats.setOnClickListener {
            haptic(it)
            hideKeyboard()
            StatsDialog(this).show()
        }
        btnAdBlockAllowlist.setOnClickListener {
            haptic(it)
            openAllowlistDialog()
        }
        switchBlockAds.setOnCheckedChangeListener { _, checked -> onBlockCategoryToggled(checkBox = 0, checked) }
        switchBlockTracking.setOnCheckedChangeListener { _, checked -> onBlockCategoryToggled(checkBox = 1, checked) }
        switchBlockMalware.setOnCheckedChangeListener { _, checked -> onBlockCategoryToggled(checkBox = 2, checked) }
        btnEmailBreach.setOnClickListener {
            haptic(it)
            hideKeyboard()
            closeMenu()
            EmailBreachDialog(this).show()
        }
        btnBlockedLog.setOnClickListener {
            haptic(it)
            hideKeyboard()
            BlockedLogDialog(this, config) {
                refreshAllowlistSummary()
                updateAdBlockStatus()
            }.show()
        }
        btnMyBlocklist.setOnClickListener {
            haptic(it)
            openMyBlocklistDialog()
        }
        btnRefreshBlocklist.setOnClickListener {
            haptic(it)
            refreshBlocklistNow()
        }
        btnBatteryOptimization.setOnClickListener {
            haptic(it)
            requestBatteryExemption()
        }
        switchAutoDns.setOnCheckedChangeListener { _, checked ->
            pendingAutoDns = checked
            applyDnsModeUi()
            if (checked && menuOpen) pollDnsStatus()
        }
        switchRandomSplit.setOnCheckedChangeListener { _, checked ->
            pendingRandomSplit = checked
        }
        findViewById<View>(R.id.tvOpenReleases).setOnClickListener { openUrl(UpdateChecker.RELEASES_URL) }
        findViewById<View>(R.id.tvGithub).setOnClickListener { openUrl(UpdateChecker.REPO_URL) }
        findViewById<View>(R.id.btnResetWelcome).setOnClickListener {
            config.welcomeCompleted = false
            closeMenu()
            applyWelcomeState(animate = true)
        }
    }

    private fun setupBackHandling() {
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (menuOpen) {
                    closeMenu()
                } else {
                    isEnabled = false
                    onBackPressedDispatcher.onBackPressed()
                }
            }
        })
    }

    // ---------------------------------------------------------------------
    // Welcome + home state
    // ---------------------------------------------------------------------

    private fun applyWelcomeState(animate: Boolean) {
        val showWelcome = !config.welcomeCompleted
        if (::languageRoot.isInitialized) languageRoot.visibility = View.GONE
        welcomeRoot.visibility = if (showWelcome) View.VISIBLE else View.GONE
        homeRoot.visibility = if (showWelcome) View.GONE else View.VISIBLE
        if (showWelcome) {
            activeTab = "home"
            netSendPanel?.onHidden()
        }
        applyTabVisibility()
        applySystemBarAppearance(showWelcome)
        if (animate) {
            val shown = if (showWelcome) welcomeRoot else homeRoot
            shown.alpha = 0f
            shown.animate().alpha(1f).setDuration(260).start()
        }
    }

    // ---------------------------------------------------------------------
    // First-launch onboarding: Welcome -> Apple-style language step -> Main
    // ---------------------------------------------------------------------

    /** Shows the minimalist language step with English highlighted by default. */
    private fun showLanguageStep() {
        onboardingLanguage = when (config.appLanguage) {
            NetModeConfig.LANGUAGE_KO, NetModeConfig.LANGUAGE_JA -> config.appLanguage
            else -> NetModeConfig.LANGUAGE_EN
        }
        welcomeRoot.visibility = View.GONE
        homeRoot.visibility = View.GONE
        languageRoot.visibility = View.VISIBLE
        renderOnboardingLanguage()
        languageRoot.alpha = 0f
        languageRoot.animate().alpha(1f).setDuration(240).start()
    }

    private fun selectOnboardingLanguage(language: String) {
        onboardingLanguage = language
        haptic(langCardEn)
        renderOnboardingLanguage()
    }

    /** Updates the onboarding step text in the currently highlighted language. */
    private fun renderOnboardingLanguage() {
        langCardEn.isSelected = onboardingLanguage == NetModeConfig.LANGUAGE_EN
        langCardKo.isSelected = onboardingLanguage == NetModeConfig.LANGUAGE_KO
        langCardJa.isSelected = onboardingLanguage == NetModeConfig.LANGUAGE_JA
        val texts = ONBOARDING_TEXTS[onboardingLanguage] ?: ONBOARDING_TEXTS.getValue(NetModeConfig.LANGUAGE_EN)
        tvLangTitle.text = texts[0]
        tvLangSubtitle.text = localizedStringFor(onboardingLanguage, R.string.onboarding_subtitle)
        btnLangContinue.text = texts[1]
    }

    /** Reads a string resource in a specific language regardless of the device locale. */
    private fun localizedStringFor(language: String, resId: Int): String {
        return try {
            val config = Configuration(resources.configuration)
            config.setLocale(Locale.forLanguageTag(language))
            createConfigurationContext(config).getString(resId)
        } catch (_: Throwable) {
            getString(resId)
        }
    }

    private fun finishOnboarding() {
        val language = onboardingLanguage
        config.appLanguage = language
        config.welcomeCompleted = true
        val changed = applyAppLocales(language)
        if (!changed) {
            languageRoot.visibility = View.GONE
            applyWelcomeState(animate = true)
            refreshHome(NetModeState.snapshot)
        }
        // When the locale changed AppCompat recreates the activity and it
        // opens straight on the main screen in the chosen language.
    }

    /**
     * Reads app_language from SharedPreferences before super.onCreate and
     * applies it through AppCompatDelegate so every locale resource (values,
     * values-ko, values-ja) is used immediately.
     */
    private fun applySavedLanguage() {
        val prefs = getSharedPreferences(NetModeConfig.PREFS_NAME, Context.MODE_PRIVATE)
        val language = NetModeConfig.normalizeLanguage(
            prefs.getString(NetModeConfig.KEY_APP_LANGUAGE, NetModeConfig.LANGUAGE_SYSTEM)
        )
        val desired = desiredLocales(language)
        if (AppCompatDelegate.getApplicationLocales() != desired) {
            AppCompatDelegate.setApplicationLocales(desired)
        }
    }

    private fun desiredLocales(language: String): LocaleListCompat =
        if (language == NetModeConfig.LANGUAGE_SYSTEM) {
            LocaleListCompat.getEmptyLocaleList()
        } else {
            LocaleListCompat.forLanguageTags(language)
        }

    /** Applies language via AppCompatDelegate; returns true when a recreate is pending. */
    private fun applyAppLocales(language: String): Boolean {
        val desired = desiredLocales(language)
        if (AppCompatDelegate.getApplicationLocales() == desired) return false
        AppCompatDelegate.setApplicationLocales(desired)
        return true
    }

    /** Language chips in Advanced options call this: immediate + persisted. */
    private fun selectLanguage(language: String) {
        val normalized = NetModeConfig.normalizeLanguage(language)
        if (config.appLanguage == normalized) return
        haptic(chipLangEn)
        config.appLanguage = normalized
        if (!applyAppLocales(normalized)) {
            recreate()
        }
    }

    override fun onStateChanged(snapshot: NetModeState.Snapshot) {
        refreshHome(snapshot)
    }

    private fun refreshHome(snapshot: NetModeState.Snapshot) {
        val modeLabel = NetModeConfig.modeLabel(snapshot.mode)
        when (snapshot.phase) {
            NetModeState.Phase.DISCONNECTED -> {
                signatureLine.setPhase(SignatureLineView.Phase.DISCONNECTED)
                connectButton.setPhase(ConnectButtonView.Phase.DISCONNECTED)
                statusText.text = getString(R.string.status_not_connected)
                detailText.visibility = View.GONE
                connectButton.contentDescription = getString(R.string.cd_connect_button)
                timerChip.visibility = View.GONE
                stopTimer()
                stopLatency()
            }
            NetModeState.Phase.CONNECTING -> {
                signatureLine.setPhase(SignatureLineView.Phase.CONNECTING)
                connectButton.setPhase(ConnectButtonView.Phase.CONNECTING)
                statusText.text = getString(R.string.status_connecting)
                detailText.visibility = View.VISIBLE
                detailText.text = if (snapshot.fullTunnel) {
                    getString(R.string.detail_full_tunnel)
                } else {
                    getString(R.string.detail_local_proxy_fmt, snapshot.port)
                }
                connectButton.contentDescription = getString(R.string.cd_connect_button)
                timerChip.visibility = View.GONE
                stopTimer()
                stopLatency()
            }
            NetModeState.Phase.CONNECTED -> {
                signatureLine.setPhase(SignatureLineView.Phase.CONNECTED)
                connectButton.setPhase(ConnectButtonView.Phase.CONNECTED)
                statusText.text = getString(R.string.status_connected_fmt, modeLabel)
                detailText.visibility = View.VISIBLE
                detailText.text = when {
                    snapshot.fullTunnel -> getString(R.string.detail_full_tunnel)
                    snapshot.fallbackFromTunnel -> getString(R.string.detail_proxy_fallback_fmt, snapshot.port)
                    else -> getString(R.string.detail_local_proxy_fmt, snapshot.port)
                }
                connectButton.contentDescription = getString(R.string.cd_disconnect_button)
                timerChip.visibility = View.VISIBLE
                startTimer()
                startLatency()
            }
            NetModeState.Phase.ERROR -> {
                signatureLine.setPhase(SignatureLineView.Phase.DISCONNECTED)
                connectButton.setPhase(ConnectButtonView.Phase.DISCONNECTED)
                statusText.text = getString(R.string.status_not_connected)
                detailText.visibility = View.VISIBLE
                detailText.text = snapshot.message ?: getString(R.string.detail_idle_fmt, snapshot.port)
                connectButton.contentDescription = getString(R.string.cd_connect_button)
                timerChip.visibility = View.GONE
                stopTimer()
                stopLatency()
            }
        }
        modePillText.text = NetModeConfig.modeLabel(config.mode)
    }

    // ---------------------------------------------------------------------
    // Connect / disconnect
    // ---------------------------------------------------------------------

    private fun onConnectClicked() {
        haptic(connectButton, strong = true)
        when (NetModeState.snapshot.phase) {
            NetModeState.Phase.CONNECTING -> return
            NetModeState.Phase.CONNECTED -> disconnect()
            else -> {
                if (Build.VERSION.SDK_INT < Build.VERSION_CODES.Q) {
                    showToast(getString(R.string.error_needs_android10))
                    return
                }
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
                    ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) !=
                    PackageManager.PERMISSION_GRANTED
                ) {
                    notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    requestVpnConsent()
                }
            }
        }
    }

    private fun requestVpnConsent() {
        val prepareIntent = VpnService.prepare(this)
        if (prepareIntent != null) {
            vpnConsentLauncher.launch(prepareIntent)
        } else {
            startVpnService()
        }
    }

    private fun startVpnService() {
        val intent = Intent(this, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_START)
        ContextCompat.startForegroundService(this, intent)
    }

    private fun disconnect() {
        val intent = Intent(this, NetModeVpnService::class.java).setAction(NetModeVpnService.ACTION_STOP)
        startService(intent)
    }

    // ---------------------------------------------------------------------
    // Mode selector
    // ---------------------------------------------------------------------

    private fun showModeMenu() {
        if (NetModeState.snapshot.phase == NetModeState.Phase.CONNECTING) return
        val modes = listOf(
            NetModeConfig.MODE_DOH to getString(R.string.mode_doh_option),
            NetModeConfig.MODE_SPLIT to getString(R.string.mode_split_option),
            NetModeConfig.MODE_ECH to getString(R.string.mode_ech_option)
        )
        // Custom themed list instead of PopupMenu so dark mode never shows a
        // bright white system popup.
        val dialog = Dialog(this)
        val root = FrameLayout(this).apply {
            setPadding(dp(20), dp(20), dp(20), dp(20))
        }
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_dialog)
            setPadding(dp(12), dp(12), dp(12), dp(12))
        }
        root.addView(
            card,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        )
        for ((mode, label) in modes) {
            val selected = mode == NetModeConfig.normalizeMode(config.mode)
            val row = TextView(this).apply {
                text = if (selected) "✓  $label" else label
                gravity = Gravity.CENTER_VERTICAL
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 15f)
                setTextColor(getColor(R.color.navy_ink))
                setTypeface(typeface, if (selected) Typeface.BOLD else Typeface.NORMAL)
                setPadding(dp(14), dp(13), dp(14), dp(13))
                isClickable = true
                isFocusable = true
                background = GradientDrawable().apply {
                    cornerRadius = dp(14).toFloat()
                    if (selected) {
                        setColor(getColor(R.color.chip_selected))
                        setStroke(dp(1), getColor(R.color.mint))
                    }
                }
                setOnClickListener {
                    dialog.dismiss()
                    applyMode(mode)
                }
            }
            card.addView(
                row,
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT
                ).apply { topMargin = if (mode == modes.first().first) dp(2) else dp(6) }
            )
        }
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }
    }

    private fun applyMode(mode: String) {
        if (config.mode == mode) return
        haptic(modePill)
        config.mode = mode
        modePillText.text = NetModeConfig.modeLabel(mode)
        NetModeWidgetProvider.refreshWidget(this)
        if (NetModeState.snapshot.phase == NetModeState.Phase.CONNECTED) {
            // Restart the tunnel in place with the new mode.
            startVpnService()
        }
    }

    // ---------------------------------------------------------------------
    // Timer
    // ---------------------------------------------------------------------

    private fun startTimer() {
        if (timerRunning) return
        timerRunning = true
        main.removeCallbacks(timerTick)
        main.post(timerTick)
    }

    private fun stopTimer() {
        timerRunning = false
        main.removeCallbacks(timerTick)
    }

    private fun updateTimer() {
        val snapshot = NetModeState.snapshot
        if (snapshot.phase != NetModeState.Phase.CONNECTED) return
        val elapsedMs = (SystemClock.elapsedRealtime() - snapshot.connectedAtElapsed).coerceAtLeast(0L)
        val totalSeconds = elapsedMs / 1000
        val hours = totalSeconds / 3600
        val minutes = (totalSeconds % 3600) / 60
        val seconds = totalSeconds % 60
        timerText.text = String.format(Locale.US, "%02d:%02d:%02d", hours, minutes, seconds)

        // Gentle pulse on the mint dot.
        val wave = 0.5f + 0.5f * sin((elapsedMs % 1600) / 1600f * 2f * Math.PI.toFloat())
        timerDot.alpha = 0.45f + 0.55f * wave
    }

    // ---------------------------------------------------------------------
    // Live latency (through the active local proxy)
    // ---------------------------------------------------------------------

    private fun startLatency() {
        if (latencyActive) return
        if (NetModeState.snapshot.phase != NetModeState.Phase.CONNECTED) return
        latencyActive = true
        latencyGeneration++
        latencyText.text = getString(R.string.latency_placeholder)
        main.removeCallbacks(latencyTick)
        main.post(latencyTick)
    }

    private fun stopLatency() {
        latencyActive = false
        latencyGeneration++
        main.removeCallbacks(latencyTick)
        if (::latencyText.isInitialized) {
            latencyText.text = getString(R.string.latency_placeholder)
        }
    }

    // ---------------------------------------------------------------------
    // Tunnel diagnostics (in-memory counters from the Go engine)
    // ---------------------------------------------------------------------

    private fun startStats() {
        if (statsRunning) return
        statsRunning = true
        main.removeCallbacks(statsTick)
        main.post(statsTick)
    }

    private fun stopStats() {
        statsRunning = false
        main.removeCallbacks(statsTick)
    }

    private fun updateTunnelStats() {
        updateAdBlockStatus()
        updateStatsSummary()
        updateBlockedLogSummary()
        if (!::tvTunnelStats.isInitialized) return
        val snapshot = NetModeState.snapshot
        tvTunnelStats.text = when {
            snapshot.phase != NetModeState.Phase.CONNECTED -> getString(R.string.tunnel_stats_idle)
            !snapshot.fullTunnel -> getString(R.string.tunnel_stats_proxy)
            else -> {
                val stats = try {
                    JSONObject(Mobile.tunnelStats())
                } catch (_: Throwable) {
                    null
                }
                val counters = getString(
                    R.string.tunnel_stats_fmt,
                    stats?.optInt("read_packets", 0) ?: 0,
                    stats?.optInt("write_packets", 0) ?: 0,
                    stats?.optInt("dns_queries", 0) ?: 0,
                    stats?.optInt("tcp_flows", 0) ?: 0,
                    stats?.optInt("udp_flows", 0) ?: 0,
                    stats?.optInt("tcp_dial_errors", 0) ?: 0,
                    stats?.optInt("protect_rejects", 0) ?: 0
                )
                val lastError = stats?.optString("last_error", "")?.trim().orEmpty()
                if (lastError.isEmpty()) {
                    counters
                } else {
                    counters + "\n" + getString(R.string.tunnel_stats_error_fmt, lastError)
                }
            }
        }
    }

    /** Live "Blocked: N" subtitle under the Ad & tracker blocking switch. */
    private fun updateAdBlockStatus() {
        if (!::tvAdBlockStatus.isInitialized) return
        val snapshot = NetModeState.snapshot
        tvAdBlockStatus.text = if (snapshot.phase == NetModeState.Phase.CONNECTED) {
            val blocked = try {
                Mobile.blockedCount()
            } catch (_: Throwable) {
                0L
            }
            getString(R.string.adblock_status_fmt, blocked)
        } else {
            getString(R.string.adblock_status_idle)
        }
    }

    /**
     * Compact live summary under the Protection card: total DNS queries,
     * blocked ads and the latest DNS response time from the in-memory stats.
     */
    private fun updateStatsSummary() {
        if (!::tvStatsSummary.isInitialized) return
        val stats = LiveStatsSnapshot.read()
        if (stats == null || !stats.running) {
            tvStatsSummary.text = getString(R.string.stats_summary_idle)
            return
        }
        val rtt = stats.rttSamplesMs.lastOrNull()
        val rttText = if (rtt != null) {
            getString(R.string.stats_summary_rtt_fmt, rtt)
        } else {
            getString(R.string.stats_summary_no_rtt)
        }
        tvStatsSummary.text = getString(R.string.stats_summary_fmt, stats.totalQueries, stats.blockedAds, rttText)
    }

    // ---------------------------------------------------------------------
    // Ad-block allowlist (Allowed sites)
    // ---------------------------------------------------------------------

    /** Shows "None" or "N sites" on the Advanced options row. */
    private fun refreshAllowlistSummary() {
        val count = config.adBlockAllowlist.size
        tvAllowlistSummary.text = when (count) {
            0 -> getString(R.string.allowlist_summary_none)
            1 -> getString(R.string.allowlist_summary_one)
            else -> getString(R.string.allowlist_summary_count_fmt, count)
        }
    }

    private fun openAllowlistDialog() {
        hideKeyboard()
        AllowlistDialog(this, config, onChanged = {
            // Changes are applied live to the running engine by the dialog, so
            // only the summary and the Ad blocking status line need a refresh.
            refreshAllowlistSummary()
            updateAdBlockStatus()
        }).show()
    }

    // ---------------------------------------------------------------------
    // v0.5.6: block categories, My Blocklist, recent blocks, list refresh,
    // battery optimization shortcut
    // ---------------------------------------------------------------------

    /** Called when one of the Ads / Tracking / Malware switches changes. */
    private fun onBlockCategoryToggled(checkBox: Int, checked: Boolean) {
        if (bindingBlockCategories) return
        when (checkBox) {
            0 -> config.adBlockAds = checked
            1 -> config.adBlockTracking = checked
            2 -> config.adBlockMalware = checked
        }
        applyBlockCategoriesLive()
    }

    /** Pushes the category switches to the running engine (live, no reconnect). */
    private fun applyBlockCategoriesLive() {
        try {
            Mobile.setAdBlockCategoriesJSON(
                JSONObject()
                    .put("ads", config.adBlockAds)
                    .put("tracking", config.adBlockTracking)
                    .put("malware", config.adBlockMalware)
                    .toString()
            )
        } catch (_: Throwable) {
        }
    }

    /**
     * v0.5.7: the three category switches are visually dimmed (alpha 0.45) and
     * disabled while the master Ad & tracker blocking switch is OFF. Saved
     * category states are kept and come back when the master switch is turned
     * on again.
     */
    private fun applyCategoryLockState() {
        if (!::switchBlockAds.isInitialized || !::tvBlockCategoriesLocked.isInitialized) return
        val unlocked = pendingAdBlock
        val alpha = if (unlocked) 1f else 0.45f
        for (sw in arrayOf(switchBlockAds, switchBlockTracking, switchBlockMalware)) {
            sw.isEnabled = unlocked
            sw.alpha = alpha
        }
        tvBlockCategoriesLocked.visibility = if (unlocked) View.GONE else View.VISIBLE
    }

    /**
     * v0.5.7: non-blocking battery optimization prompt on launch. Shown once per
     * app session when NetMode is not yet exempt from battery optimization. If
     * already exempt (or while the first-run welcome is still open) nothing is
     * shown; "Later" simply dismisses it and the app stays fully usable.
     */
    private fun maybeShowBatteryPrompt() {
        if (batteryPromptHandled) return
        if (!config.welcomeCompleted) return
        if (isBatteryUnrestricted()) {
            batteryPromptHandled = true
            return
        }
        batteryPromptHandled = true
        main.postDelayed({
            if (isFinishing || isDestroyed) return@postDelayed
            if (isBatteryUnrestricted()) return@postDelayed
            showBatteryPrompt()
        }, 700)
    }

    private fun showBatteryPrompt() {
        showThemedDialog(
            title = getString(R.string.battery_prompt_title),
            message = getString(R.string.battery_prompt_body),
            positiveText = getString(R.string.battery_prompt_allow),
            onPositive = { requestBatteryExemption() },
            negativeText = getString(R.string.action_later)
        )
    }

    private fun refreshBlocklistSummary() {
        val count = config.customBlocklist.size
        tvBlocklistSummary.text = when (count) {
            0 -> getString(R.string.allowlist_summary_none)
            1 -> getString(R.string.allowlist_summary_one)
            else -> getString(R.string.allowlist_summary_count_fmt, count)
        }
    }

    private fun openMyBlocklistDialog() {
        hideKeyboard()
        AllowlistDialog(this, config, onChanged = {
            refreshBlocklistSummary()
        }, mode = AllowlistDialog.Mode.BLOCK).show()
    }

    /** Shows the active blocklist snapshot (bundled vs updated and counts). */
    private fun refreshBlocklistUpdateSummary() {
        if (!::tvBlocklistUpdateSummary.isInitialized) return
        try {
            val status = JSONObject(Mobile.getBlocklistStatusJSON())
            val total = status.optInt("total", 0)
            val source = status.optString("source", "bundled")
            val updatedAt = status.optString("updated_at", "")
            val totalText = NumberFormat.getIntegerInstance(Locale.US).format(total)
            tvBlocklistUpdateSummary.text = if (source == "updated" && updatedAt.isNotEmpty()) {
                val day = if (updatedAt.length >= 10) updatedAt.substring(0, 10) else updatedAt
                getString(R.string.blocklist_update_summary_updated_fmt, day, totalText)
            } else {
                getString(R.string.blocklist_update_summary_bundled_fmt, totalText)
            }
        } catch (_: Throwable) {
            tvBlocklistUpdateSummary.text = getString(R.string.blocklist_update_summary_idle)
        }
    }

    /** Manual "Check for list updates" — downloads, validates and saves the lists. */
    private fun refreshBlocklistNow() {
        if (blocklistRefreshRunning) return
        blocklistRefreshRunning = true
        tvBlocklistUpdateSummary.text = getString(R.string.blocklist_update_checking)
        Thread {
            var ok = false
            var error = ""
            try {
                val result = JSONObject(Mobile.refreshBlocklist())
                ok = result.optBoolean("ok", false)
                error = result.optString("error", "")
            } catch (_: Throwable) {
            }
            runOnUiThread {
                blocklistRefreshRunning = false
                if (ok) {
                    showToast(getString(R.string.blocklist_update_done))
                } else if (error.isNotEmpty()) {
                    // Offline or invalid answer: the bundled/cached list stays.
                    android.util.Log.w("NetMode", "Blocklist refresh failed: $error")
                }
                refreshBlocklistUpdateSummary()
            }
        }.start()
    }

    /** Summary text on the Recent blocks row. */
    private fun updateBlockedLogSummary() {
        if (!::tvBlockedLogSummary.isInitialized) return
        try {
            val root = JSONObject(Mobile.getBlockedLogJSON())
            val entries = root.optJSONArray("entries")?.length() ?: 0
            tvBlockedLogSummary.text = if (root.optBoolean("running", false)) {
                getString(R.string.blocked_log_row_count_fmt, entries)
            } else {
                getString(R.string.blocked_log_row_summary)
            }
        } catch (_: Throwable) {
            tvBlockedLogSummary.text = getString(R.string.blocked_log_row_summary)
        }
    }

    private fun isBatteryUnrestricted(): Boolean = try {
        val pm = getSystemService(PowerManager::class.java)
        pm != null && pm.isIgnoringBatteryOptimizations(packageName)
    } catch (_: Throwable) {
        false
    }

    private fun refreshBatterySummary() {
        if (!::tvBatterySummary.isInitialized) return
        tvBatterySummary.text = getString(
            if (isBatteryUnrestricted()) R.string.battery_status_ok else R.string.battery_status_tap
        )
    }

    /** Opens the system battery-optimization exemption screen for NetMode. */
    private fun requestBatteryExemption() {
        if (isBatteryUnrestricted()) {
            showToast(getString(R.string.battery_already_ok))
            refreshBatterySummary()
            return
        }
        try {
            val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS)
            intent.data = Uri.parse("package:$packageName")
            startActivity(intent)
        } catch (_: Throwable) {
            try {
                startActivity(Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS))
            } catch (_: Throwable) {
                showToast(getString(R.string.battery_open_failed))
            }
        }
    }

    /**
     * Measures one round trip through 127.0.0.1:<port> (the active NetMode
     * proxy) to a lightweight 204 endpoint. Returns milliseconds or null.
     * Nothing is logged or stored.
     */
    private fun measureLatency(port: Int, fullTunnel: Boolean): Int? {
        var connection: HttpURLConnection? = null
        return try {
            val url = URL(LATENCY_PROBE_URL)
            val started = System.nanoTime()
            connection = if (fullTunnel) {
                url.openConnection() as HttpURLConnection
            } else {
                val proxy = Proxy(Proxy.Type.HTTP, InetSocketAddress("127.0.0.1", port))
                url.openConnection(proxy) as HttpURLConnection
            }
            connection.requestMethod = "GET"
            connection.connectTimeout = LATENCY_TIMEOUT_MS
            connection.readTimeout = LATENCY_TIMEOUT_MS
            connection.useCaches = false
            connection.instanceFollowRedirects = false
            connection.setRequestProperty("User-Agent", "NetMode-Android")
            val code = connection.responseCode
            val elapsed = ((System.nanoTime() - started) / 1_000_000L).toInt()
            if (code in 200..399) elapsed.coerceAtLeast(0) else null
        } catch (_: Throwable) {
            null
        } finally {
            try {
                connection?.disconnect()
            } catch (_: Throwable) {
            }
        }
    }

    /** Best-effort haptic feedback for primary actions. */
    fun haptic(view: View, strong: Boolean = false) {
        try {
            val constant = if (strong && Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                HapticFeedbackConstants.CONFIRM
            } else {
                HapticFeedbackConstants.VIRTUAL_KEY
            }
            view.performHapticFeedback(constant)
        } catch (_: Throwable) {
            // Haptics are optional; never block the action.
        }
    }

    // ---------------------------------------------------------------------
    // Menu sheet
    // ---------------------------------------------------------------------

    private fun openMenu() {
        if (menuOpen) return
        menuOpen = true

        pendingSplitSize = config.splitSize
        pendingSplitDelayMs = config.splitDelayMs
        etDohUrl.setText(config.dohUrl)
        etDohUrl.error = null
        etPort.setText(config.proxyPort.toString())
        etPort.error = null
        etSplitDelay.setText(config.splitDelayMs.toString())
        etSplitDelay.error = null
        switchAutoUpdate.isChecked = config.autoUpdateCheck
        pendingTunnelMode = config.tunnelMode
        switchTunnelMode.isChecked = pendingTunnelMode
        pendingAutoDns = config.autoDnsSwitch
        pendingRandomSplit = config.randomSplitPattern
        pendingAdBlock = config.adBlockEnabled
        switchAutoDns.isChecked = pendingAutoDns
        switchRandomSplit.isChecked = pendingRandomSplit
        switchAdBlock.isChecked = pendingAdBlock
        bindingBlockCategories = true
        switchBlockAds.isChecked = config.adBlockAds
        switchBlockTracking.isChecked = config.adBlockTracking
        switchBlockMalware.isChecked = config.adBlockMalware
        bindingBlockCategories = false
        applyCategoryLockState()
        advancedExpanded = false
        applyAdvancedVisibility(animate = false)
        refreshBypassSummary()
        refreshAllowlistSummary()
        refreshBlocklistSummary()
        refreshBlocklistUpdateSummary()
        refreshBatterySummary()
        applyDnsModeUi()
        refreshMenuSelection()
        updateAdBlockStatus()
        updateBlockedLogSummary()
        updateStatsSummary()
        startStats()

        val sheetHeight = (rootView.height * 0.90f).toInt()
        val lp = menuSheet.layoutParams
        lp.height = sheetHeight
        menuSheet.layoutParams = lp

        menuOverlay.visibility = View.VISIBLE
        menuSheet.translationY = sheetHeight.toFloat()
        menuSheet.animate().translationY(0f).setDuration(280).setInterpolator(DecelerateInterpolator()).start()
        menuScrim.alpha = 0f
        menuScrim.animate().alpha(1f).setDuration(280).start()
        applyBlur(true)
    }

    private fun closeMenu() {
        if (!menuOpen) return
        menuOpen = false
        stopStats()
        hideKeyboard()
        menuSheet.animate()
            .translationY(menuSheet.height.toFloat())
            .setDuration(220)
            .withEndAction {
                if (!menuOpen) menuOverlay.visibility = View.GONE
            }
            .start()
        menuScrim.animate().alpha(0f).setDuration(220).start()
        applyBlur(false)
    }

    private fun applyBlur(enabled: Boolean) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            homeRoot.setRenderEffect(
                if (enabled) RenderEffect.createBlurEffect(22f, 22f, Shader.TileMode.CLAMP) else null
            )
        }
    }

    // ---------------------------------------------------------------------
    // Bottom navigation: Home (홈) — NetSend — Menu (메뉴)
    // ---------------------------------------------------------------------

    private fun showTab(tab: String) {
        if (activeTab == tab) {
            applyTabVisibility()
            return
        }
        activeTab = tab
        applyTabVisibility()
        if (tab == "netsend") {
            netSendPanel?.onShown()
        } else {
            netSendPanel?.onHidden()
        }
    }

    private fun applyTabVisibility() {
        val netSendActive = activeTab == "netsend"
        homeScroll.visibility = if (netSendActive) View.GONE else View.VISIBLE
        netsendRoot.visibility = if (netSendActive) View.VISIBLE else View.GONE
        navHomeView.setBackgroundResource(if (!netSendActive) R.drawable.bg_nav_selected else 0)
        navNetSendView.setBackgroundResource(if (netSendActive) R.drawable.bg_nav_selected else 0)
        navMenuView.setBackgroundResource(0)
    }

    /** Called by NetSendPanel to ask for Nearby Bluetooth permissions. */
    fun requestNetSendBluetoothPermissions() {
        try {
            netSendBluetoothPermissionLauncher.launch(NetSendBluetooth.requiredPermissions())
        } catch (_: Throwable) {
        }
    }

    /** Called by NetSendPanel to open the SAF file picker. */
    fun launchNetSendFilePicker() {
        try {
            netSendFilePickerLauncher.launch(arrayOf("*/*"))
        } catch (_: Throwable) {
        }
    }

    // ---------------------------------------------------------------------
    // Daily email breach watch (#13): check on app open + in-app alert
    // ---------------------------------------------------------------------

    private fun maybeRunBreachWatchCheck() {
        Thread {
            var alert = false
            try {
                BreachWatchManager.setUp(applicationContext)
                val raw = Mobile.breachWatchCheckIfDueJSON()
                alert = try {
                    JSONObject(raw).optBoolean("alert", false)
                } catch (_: Throwable) {
                    false
                }
                if (alert) BreachWatchManager.notifyNewBreach(applicationContext)
            } catch (_: Throwable) {
            }
            val statusRaw = try {
                BreachWatchManager.statusJson(applicationContext)
            } catch (_: Throwable) {
                ""
            }
            main.post {
                if (!isFinishing && !isDestroyed && statusRaw.isNotEmpty()) {
                    showBreachAlertIfAny(statusRaw)
                }
            }
        }.start()
    }

    private fun showBreachAlertIfAny(statusJson: String) {
        if (breachAlertShowing) return
        val obj = try {
            JSONObject(statusJson)
        } catch (_: Throwable) {
            return
        }
        val alert = obj.optJSONObject("alert") ?: return
        val email = obj.optString("email", "")
        val found = alert.optInt("found", 0)
        val previous = alert.optInt("previous", 0)
        val added = alert.optInt("newCount", maxOf(0, found - previous))
        val message = getString(R.string.breach_watch_alert_fmt, email, previous, found, added)
        breachAlertShowing = true
        showThemedDialog(
            title = getString(R.string.breach_watch_alert_title),
            message = message,
            positiveText = getString(R.string.breach_watch_dismiss),
            onPositive = {
                Thread {
                    try {
                        BreachWatchManager.acknowledge(applicationContext)
                    } catch (_: Throwable) {
                    }
                }.start()
            },
            onDismiss = { breachAlertShowing = false }
        )
    }

    private fun hideKeyboard() {
        val imm = getSystemService(Context.INPUT_METHOD_SERVICE) as InputMethodManager
        imm.hideSoftInputFromWindow(menuSheet.windowToken, 0)
        currentFocus?.clearFocus()
    }

    private fun selectTheme(themeMode: String) {
        val normalized = NetModeConfig.normalizeThemeMode(themeMode)
        if (config.themeMode == normalized) return
        haptic(chipThemeLight)
        config.themeMode = normalized
        AppCompatDelegate.setDefaultNightMode(nightModeFor(normalized))
        recreate()
    }

    private fun toggleAdvanced() {
        advancedExpanded = !advancedExpanded
        applyAdvancedVisibility(animate = true)
    }

    private fun applyAdvancedVisibility(animate: Boolean) {
        advancedContainer.visibility = if (advancedExpanded) View.VISIBLE else View.GONE
        if (menuOpen) startStats() else stopStats()
        if (animate) {
            advChevron.animate().rotation(if (advancedExpanded) 180f else 0f).setDuration(180).start()
        } else {
            advChevron.rotation = if (advancedExpanded) 180f else 0f
        }
    }

    private fun changePendingSplitSize(delta: Int) {
        pendingSplitSize = (pendingSplitSize + delta)
            .coerceIn(NetModeConfig.MIN_SPLIT_SIZE, NetModeConfig.MAX_SPLIT_SIZE)
        refreshMenuSelection()
    }

    private fun refreshMenuSelection() {
        chipThemeLight.isSelected = config.themeMode == NetModeConfig.THEME_LIGHT
        chipThemeDark.isSelected = config.themeMode == NetModeConfig.THEME_DARK
        chipThemeSystem.isSelected = config.themeMode == NetModeConfig.THEME_SYSTEM
        chipLangSystem.isSelected = config.appLanguage == NetModeConfig.LANGUAGE_SYSTEM
        chipLangEn.isSelected = config.appLanguage == NetModeConfig.LANGUAGE_EN
        chipLangKo.isSelected = config.appLanguage == NetModeConfig.LANGUAGE_KO
        chipLangJa.isSelected = config.appLanguage == NetModeConfig.LANGUAGE_JA
        tvSplitSize.text = pendingSplitSize.toString()
    }

    private fun saveSettings() {
        // With Real-time DNS switching on, the field only mirrors the live
        // fastest resolver (read-only); the saved manual URL is left as is.
        val dohUrl = if (pendingAutoDns) {
            config.dohUrl
        } else {
            val manual = etDohUrl.text.toString().trim()
            if (!NetModeConfig.isValidDoHUrl(manual)) {
                etDohUrl.error = getString(R.string.error_doh_url)
                etDohUrl.requestFocus()
                return
            }
            manual
        }
        val port = etPort.text.toString().trim().toIntOrNull()
        if (port == null || port < NetModeConfig.MIN_PORT || port > NetModeConfig.MAX_PORT) {
            etPort.error = getString(R.string.error_port)
            etPort.requestFocus()
            return
        }
        if (pendingSplitSize < NetModeConfig.MIN_SPLIT_SIZE || pendingSplitSize > NetModeConfig.MAX_SPLIT_SIZE) {
            showToast(getString(R.string.error_split_size))
            return
        }
        val splitDelay = etSplitDelay.text.toString().trim().toIntOrNull()
        if (splitDelay == null || splitDelay < NetModeConfig.MIN_SPLIT_DELAY_MS || splitDelay > NetModeConfig.MAX_SPLIT_DELAY_MS) {
            etSplitDelay.error = getString(R.string.error_split_delay)
            etSplitDelay.requestFocus()
            return
        }

        val phase = NetModeState.snapshot.phase
        val wasRunning = phase == NetModeState.Phase.CONNECTED || phase == NetModeState.Phase.CONNECTING
        val autoChanged = config.autoDnsSwitch != pendingAutoDns
        val changed = config.dohUrl != dohUrl ||
            config.splitSize != pendingSplitSize ||
            config.splitDelayMs != splitDelay ||
            config.proxyPort != port ||
            config.tunnelMode != pendingTunnelMode ||
            autoChanged ||
            config.randomSplitPattern != pendingRandomSplit ||
            config.adBlockEnabled != pendingAdBlock

        config.dohUrl = dohUrl
        config.splitSize = pendingSplitSize
        config.splitDelayMs = splitDelay
        config.proxyPort = port
        config.tunnelMode = pendingTunnelMode
        config.autoDnsSwitch = pendingAutoDns
        config.randomSplitPattern = pendingRandomSplit
        config.adBlockEnabled = pendingAdBlock
        if (autoChanged) liveDnsValid = false

        closeMenu()
        showToast(getString(R.string.toast_settings_saved))
        refreshHome(NetModeState.snapshot)
        NetModeWidgetProvider.refreshWidget(this)
        if (wasRunning && changed) {
            startVpnService()
        }
    }

    // ---------------------------------------------------------------------
    // Bypass apps (per-app split tunneling)
    // ---------------------------------------------------------------------

    /** Shows "None" or "N apps" on the Advanced options row. */
    private fun refreshBypassSummary() {
        val count = config.bypassedPackages.count { it != packageName }
        tvBypassSummary.text = when (count) {
            0 -> getString(R.string.bypass_summary_none)
            1 -> getString(R.string.bypass_summary_one)
            else -> getString(R.string.bypass_summary_count_fmt, count)
        }
    }

    private fun openBypassApps() {
        hideKeyboard()
        BypassAppsDialog(this, config) { changed ->
            refreshBypassSummary()
            // The bypass list is applied when the VPN interface is built, so a
            // live tunnel keeps the old list until the user reconnects.
            if (changed && NetModeState.snapshot.phase == NetModeState.Phase.CONNECTED) {
                showBypassReconnectPrompt()
            }
        }.show()
    }

    private fun showBypassReconnectPrompt() {
        showThemedDialog(
            title = getString(R.string.bypass_reconnect_title),
            message = getString(R.string.bypass_reconnect_message),
            positiveText = getString(R.string.bypass_action_reconnect),
            onPositive = { startVpnService() },
            negativeText = getString(R.string.action_later)
        )
    }

    // ---------------------------------------------------------------------
    // Live DNS switching status (Advanced options)
    // ---------------------------------------------------------------------

    private fun startDnsPolling() {
        if (dnsAutoRunning) return
        dnsAutoRunning = true
        main.removeCallbacks(dnsTick)
        main.post(dnsTick)
    }

    private fun stopDnsPolling() {
        dnsAutoRunning = false
        main.removeCallbacks(dnsTick)
    }

    /**
     * Asks the Go core for the live resolver status once per tick. While
     * connected with Real-time DNS switching on it first triggers a re-race so
     * the active URL follows the fastest resolver in real time. Everything runs
     * on a background thread; the UI is never blocked.
     */
    private fun pollDnsStatus() {
        if (!dnsInFlight.compareAndSet(false, true)) return
        val connected = NetModeState.snapshot.phase == NetModeState.Phase.CONNECTED
        val wantRefresh = connected && config.autoDnsSwitch
        dnsExecutor.execute {
            try {
                if (wantRefresh) {
                    try {
                        Mobile.refreshAutoDNS()
                    } catch (_: Throwable) {
                    }
                }
                val raw = try {
                    Mobile.activeDNSJSON()
                } catch (_: Throwable) {
                    "{}"
                }
                main.post {
                    dnsInFlight.set(false)
                    applyDnsStatus(raw, connected)
                }
            } catch (_: Throwable) {
                main.post { dnsInFlight.set(false) }
            }
        }
    }

    private fun applyDnsStatus(raw: String, connected: Boolean) {
        liveDnsConnected = connected
        val obj = try {
            if (raw.isBlank() || raw == "{}") null else JSONObject(raw)
        } catch (_: Throwable) {
            null
        }
        liveDnsAuto = obj?.optBoolean("auto", false) == true
        liveDnsName = obj?.optString("name", "").orEmpty()
        liveDnsUrl = obj?.optString("url", "").orEmpty()
        liveDnsRttMs = obj?.optLong("rtt_ms", -1L) ?: -1L
        liveDnsValid = liveDnsAuto && liveDnsUrl.isNotEmpty()
        if (menuOpen) applyDnsModeUi()
    }

    /**
     * With Real-time DNS switching on, the DoH URL field becomes a read-only
     * live readout of the winning resolver (URL + name + RTT). With it off,
     * the field is editable and shows the pinned URL (Cloudflare by default).
     */
    private fun applyDnsModeUi() {
        if (!::switchAutoDns.isInitialized) return
        val auto = pendingAutoDns
        if (switchAutoDns.isChecked != auto) switchAutoDns.isChecked = auto
        if (auto) {
            tvDohUrlLabel.setText(R.string.label_doh_url_live)
            tvDohUrlHelp.setText(R.string.help_doh_url_live)
            etDohUrl.error = null
            etDohUrl.isFocusable = false
            etDohUrl.isFocusableInTouchMode = false
            etDohUrl.isClickable = false
            etDohUrl.isCursorVisible = false
            etDohUrl.alpha = 0.72f
            tvDnsLiveStatus.visibility = View.VISIBLE
            if (liveDnsValid) {
                if (etDohUrl.text?.toString() != liveDnsUrl) etDohUrl.setText(liveDnsUrl)
                tvDnsLiveStatus.text = if (liveDnsRttMs >= 0) {
                    getString(R.string.dns_auto_status_live_fmt, liveDnsName, liveDnsRttMs)
                } else {
                    getString(R.string.dns_auto_status_live_nofmt, liveDnsName)
                }
            } else {
                val url = config.dohUrl
                if (etDohUrl.text?.toString() != url) etDohUrl.setText(url)
                tvDnsLiveStatus.text = getString(
                    if (liveDnsConnected) R.string.dns_auto_status_waiting else R.string.dns_auto_status_idle
                )
            }
        } else {
            tvDohUrlLabel.setText(R.string.label_doh_url)
            tvDohUrlHelp.setText(R.string.help_doh_url)
            etDohUrl.isFocusable = true
            etDohUrl.isFocusableInTouchMode = true
            etDohUrl.isClickable = true
            etDohUrl.isCursorVisible = true
            etDohUrl.alpha = 1f
            tvDnsLiveStatus.visibility = View.GONE
            val url = config.dohUrl
            if (etDohUrl.text?.toString() != url) etDohUrl.setText(url)
        }
    }

    // ---------------------------------------------------------------------
    // Update check
    // ---------------------------------------------------------------------

    /**
     * Silent launch-time update check. It never blocks startup and never shows
     * an error or "up to date" message; it only prompts when a newer release
     * exists. Runs ~1.5 s after the app opens when auto-check is enabled.
     */
    private fun scheduleAutoUpdateCheck() {
        if (!config.autoUpdateCheck) return
        main.postDelayed({
            if (isFinishing || isDestroyed || autoUpdatePromptShown || menuOpen) return@postDelayed
            UpdateChecker.check(BuildConfig.VERSION_NAME) { result ->
                if (isFinishing || isDestroyed || autoUpdatePromptShown) return@check
                if (!result.ok || !result.updateAvailable) return@check
                autoUpdatePromptShown = true
                val latest = result.latestVersion ?: ""
                val url = result.releaseUrl
                showThemedDialog(
                    title = getString(R.string.update_dialog_title),
                    message = getString(R.string.update_dialog_message_fmt, latest),
                    positiveText = getString(R.string.action_update),
                    onPositive = {
                        if (url != null && UpdateChecker.isAllowedReleaseUrl(url)) {
                            openUrl(url)
                        }
                    },
                    negativeText = getString(R.string.action_later)
                )
            }
        }, AUTO_UPDATE_DELAY_MS)
    }

    private fun runUpdateCheck() {
        if (updateBusy) return
        updateBusy = true
        tvUpdateStatus.text = getString(R.string.update_checking)
        UpdateChecker.check(BuildConfig.VERSION_NAME) { result ->
            updateBusy = false
            if (!result.ok) {
                tvUpdateStatus.text = getString(R.string.update_failed)
                return@check
            }
            val latest = result.latestVersion ?: ""
            if (result.updateAvailable) {
                tvUpdateStatus.text = getString(R.string.update_available_fmt, latest)
                val url = result.releaseUrl
                showThemedDialog(
                    title = getString(R.string.update_dialog_title),
                    message = getString(R.string.update_dialog_message_fmt, latest),
                    positiveText = getString(R.string.action_open_download),
                    onPositive = {
                        if (url != null && UpdateChecker.isAllowedReleaseUrl(url)) {
                            openUrl(url)
                        }
                    },
                    negativeText = getString(R.string.action_later)
                )
            } else {
                tvUpdateStatus.text = getString(R.string.update_up_to_date_fmt, latest)
                showThemedDialog(
                    title = getString(R.string.update_up_to_date_title),
                    message = getString(R.string.update_up_to_date_message_fmt, latest.removePrefix("v")),
                    positiveText = getString(R.string.action_ok)
                )
            }
        }
    }

    private fun openUrl(url: String) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        } catch (_: ActivityNotFoundException) {
            // No browser installed; nothing else to do.
        }
    }

    private fun showToast(message: String) {
        Toast.makeText(this, message, Toast.LENGTH_SHORT).show()
    }

    private fun dp(value: Int): Int = (value * resources.displayMetrics.density).toInt()

    /**
     * Themed replacement for AlertDialog (which stayed bright white in dark
     * mode because the app theme is a Light theme with night color resources).
     */
    private fun showThemedDialog(
        title: String,
        message: String,
        positiveText: String,
        onPositive: (() -> Unit)? = null,
        negativeText: String? = null,
        onDismiss: (() -> Unit)? = null
    ) {
        val dialog = Dialog(this)
        val root = FrameLayout(this).apply {
            setPadding(dp(20), dp(20), dp(20), dp(20))
        }
        val card = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundResource(R.drawable.bg_dialog)
            setPadding(dp(18), dp(18), dp(18), dp(14))
        }
        root.addView(
            card,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT
            )
        )
        card.addView(TextView(this).apply {
            text = title
            setTextColor(getColor(R.color.navy_ink))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 18f)
            setTypeface(typeface, Typeface.BOLD)
        })
        card.addView(TextView(this).apply {
            text = message
            setTextColor(getColor(R.color.slate))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
            setLineSpacing(0f, 1.15f)
            setPadding(0, dp(8), 0, 0)
        })
        val buttons = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(16), 0, 0)
        }
        fun actionButton(text: String, primary: Boolean, onClick: (() -> Unit)?): TextView =
            TextView(this).apply {
                this.text = text
                gravity = Gravity.CENTER
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14.5f)
                setTypeface(typeface, Typeface.BOLD)
                setTextColor(getColor(if (primary) R.color.cta_text else R.color.navy_ink))
                setBackgroundResource(if (primary) R.drawable.bg_navy_button else R.drawable.bg_secondary_button)
                isClickable = true
                isFocusable = true
                setPadding(dp(10), dp(10), dp(10), dp(10))
                setOnClickListener {
                    dialog.dismiss()
                    onClick?.invoke()
                }
            }
        if (negativeText != null) {
            buttons.addView(
                actionButton(negativeText, primary = false, onClick = null),
                LinearLayout.LayoutParams(0, dp(46), 1f).apply { marginEnd = dp(5) }
            )
            buttons.addView(
                actionButton(positiveText, primary = true, onClick = onPositive),
                LinearLayout.LayoutParams(0, dp(46), 1f).apply { marginStart = dp(5) }
            )
        } else {
            buttons.addView(
                actionButton(positiveText, primary = true, onClick = onPositive),
                LinearLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    dp(46)
                )
            )
        }
        card.addView(buttons)

        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE)
        dialog.setContentView(root)
        dialog.setCanceledOnTouchOutside(true)
        dialog.setOnDismissListener { onDismiss?.invoke() }
        dialog.show()
        dialog.window?.apply {
            setBackgroundDrawable(ColorDrawable(Color.TRANSPARENT))
            setLayout(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT)
            setGravity(Gravity.CENTER)
        }
    }

    companion object {
        const val ACTION_CONNECT = "com.netmode.app.action.CONNECT"
        const val EXTRA_CONNECT = "com.netmode.app.extra.CONNECT"
        // v0.5.7: battery optimization prompt is shown at most once per app
        // session (process), so dismissing it never loops on resume.
        @Volatile
        private var batteryPromptHandled = false
        private const val LATENCY_PROBE_URL = "https://cp.cloudflare.com/generate_204"
        private const val LATENCY_INTERVAL_MS = 20_000L
        private const val DNS_POLL_INTERVAL_MS = 1_500L
        private const val STATS_INTERVAL_MS = 1_000L
        private const val AUTO_UPDATE_DELAY_MS = 1_500L
        private const val LATENCY_TIMEOUT_MS = 4_000

        // Apple-style onboarding language step, shown in the currently
        // highlighted language: title, Continue button. The subtitle comes
        // from the onboarding_subtitle string resource in that language.
        private val ONBOARDING_TEXTS: Map<String, List<String>> = mapOf(
            NetModeConfig.LANGUAGE_EN to listOf(
                "Choose your language",
                "Continue"
            ),
            NetModeConfig.LANGUAGE_KO to listOf(
                "언어를 선택하세요",
                "계속"
            ),
            NetModeConfig.LANGUAGE_JA to listOf(
                "言語を選択してください",
                "続行"
            )
        )
    }
}

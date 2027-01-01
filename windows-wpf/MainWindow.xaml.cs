using System;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Media.Effects;
using System.Windows.Shapes;
using System.Windows.Threading;
using NetMode.Models;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// NetMode v0.3 main window: native WPF shell for the onboarding screen, the
/// Connect screen with its animated signature line, the settings drawer, the
/// system tray icon and the Go proxy engine / Windows system proxy lifecycle.
/// </summary>
public partial class MainWindow : Window
{
    private enum ConnectionState
    {
        Disconnected,
        Connecting,
        Connected,
    }

    // Signature line geometry constants (560 x 262 design space, same as the v0.2 web UI).
    private const double GeoW = 560;
    private const double GeoYB = 238;
    private const double GeoCX = 280;
    private const double GeoR = 84;
    private const double GeoH = 152;
    private const double GeoS = 46;
    private const double GeoK = 0.5523;
    private const double GeoStrokeThickness = 5.4;
    private const double MorphMs = 620;

    private readonly AppConfig _config;
    private readonly CoreProcessService _core = new();
    private readonly NetSendService _netSend = new();
    private readonly TrayService _tray;
    private readonly DispatcherTimer _breachWatchTimer = new() { Interval = TimeSpan.FromSeconds(5) };
    private string _activeTab = "home";
    private bool _breachWatchBusy;
    private readonly DispatcherTimer _timerTick = new() { Interval = TimeSpan.FromMilliseconds(250) };
    private readonly DispatcherTimer _morphTick = new() { Interval = TimeSpan.FromMilliseconds(15) };
    private readonly DispatcherTimer _toastTimer = new();
    private readonly DispatcherTimer _pulseDelayTimer = new();
    private readonly DispatcherTimer _latencyTimer = new() { Interval = TimeSpan.FromSeconds(20) };
    private readonly DispatcherTimer _autoUpdateTimer = new() { Interval = TimeSpan.FromMilliseconds(1500) };
    private readonly DispatcherTimer _startupPromptTimer = new() { Interval = TimeSpan.FromMilliseconds(900) };

    private ConnectionState _state = ConnectionState.Disconnected;
    private bool _busy;
    private bool _menuOpen;
    private bool _hoverConnect;
    private bool _isExiting;
    private bool _trayTipShown;
    private bool _loadingFields;
    private bool _updateBusy;
    private bool _autoUpdatePrompted;
    private bool _autoUpdateStarted;
    private bool _elevationPrompted;
    private bool _activeTunnel;
    private bool _tunnelFallback;
    private int _latencyGeneration;
    private DateTime _connectedAt = DateTime.MinValue;
    private CoreStatus? _lastCoreStatus;
    private bool _dnsUiUpdating;
    private string _onboardingLanguage = Localization.English;

    // Signature line morph state (1 = rounded arch, 0 = flat straight line).
    private double _lift = 1.0;
    private double _liftFrom = 1.0;
    private double _liftTo = 1.0;
    private DateTime _morphStart;

    // ---------------------------------------------------------------------
    // Brushes and effects (frozen so they can be shared freely)
    // ---------------------------------------------------------------------

    // Rebuilt from ThemeService whenever the light/dark palette changes.
    private SolidColorBrush WhiteBrush = MakeBrush(0xFFFFFFFF);
    private SolidColorBrush MintBrush = MakeBrush(0xFF3DF56D);
    private SolidColorBrush MintSoftBrush = MakeBrush(0xFFD9FFE6);
    private SolidColorBrush NavInkBrush = MakeBrush(0xFF0D1E52);
    private SolidColorBrush MintInkBrush = MakeBrush(0xFF0A3A26);
    private SolidColorBrush IdleBorderBrush = MakeBrush(0x85193280);
    private SolidColorBrush ActiveBorderBrush = MakeBrush(0xF23DF56D);
    private SolidColorBrush NavActiveBrush = MakeBrush(0x33FFFFFF);
    private SolidColorBrush NavBorderBrush = MakeBrush(0x5CFFFFFF);
    private SolidColorBrush MintSelectedBrush = MakeBrush(0x293DF56D);

    private Brush ConnectBgIdle = Brushes.Transparent;
    private Brush ConnectBgConnected = Brushes.Transparent;
    private Brush HaloIdle = Brushes.Transparent;
    private Brush HaloConnected = Brushes.Transparent;
    private Brush LineGradientBrush = Brushes.Transparent;
    private Effect MarkShadowIdle = new DropShadowEffect();
    private Effect MarkShadowConnected = new DropShadowEffect();
    private Effect LineShadowEffect = new DropShadowEffect();
    private Effect LineGlowEffect = new DropShadowEffect();

    private void RefreshThemeBrushes()
    {
        bool dark = ThemeService.IsDark;
        WhiteBrush = MakeBrush(dark ? 0xFFE8F1FAu : 0xFFFFFFFFu);
        MintBrush = MakeBrush(dark ? 0xFF2CE59Bu : 0xFF3DF56Du);
        MintSoftBrush = MakeBrush(dark ? 0xFF8FF0C8u : 0xFFD9FFE6u);
        NavInkBrush = MakeBrush(dark ? 0xFFE8F1FAu : 0xFF0D1E52u);
        MintInkBrush = MakeBrush(dark ? 0xFFE8F1FAu : 0xFF0A3A26u);
        IdleBorderBrush = MakeBrush(dark ? 0x66E8F1FAu : 0x85193280u);
        ActiveBorderBrush = MakeBrush(dark ? 0xF22CE59Bu : 0xF23DF56Du);
        NavActiveBrush = MakeBrush(dark ? 0x262CE59Bu : 0x33FFFFFFu);
        NavBorderBrush = MakeBrush(dark ? 0x592CE59Bu : 0x5CFFFFFFu);
        MintSelectedBrush = MakeBrush(dark ? 0x332CE59Bu : 0x293DF56Du);

        if (dark)
        {
            ConnectBgIdle = MakeRadial(
                new[] { (0x66274B6Bu, 0.0), (0x26274B6Bu, 0.46), (0x14274B6Bu, 0.72), (0x33274B6Bu, 1.0) },
                0.5,
                0.24);
            ConnectBgConnected = MakeRadial(
                new[] { (0x66274B6Bu, 0.0), (0x2E2CE59Bu, 0.46), (0x1F2CE59Bu, 0.72), (0x332CE59Bu, 1.0) },
                0.5,
                0.24);
            HaloIdle = MakeRadial(
                new[] { (0x40E8F1FAu, 0.0), (0x00E8F1FAu, 0.66) },
                0.5,
                0.5);
            HaloConnected = MakeRadial(
                new[] { (0x8C2CE59Bu, 0.0), (0x002CE59Bu, 0.7) },
                0.5,
                0.5);
        }
        else
        {
            ConnectBgIdle = MakeRadial(
                new[] { (0x6BFFFFFFu, 0.0), (0x1AFFFFFFu, 0.46), (0x0DFFFFFFu, 0.72), (0x29FFFFFFu, 1.0) },
                0.5,
                0.24);
            ConnectBgConnected = MakeRadial(
                new[] { (0x80FFFFFFu, 0.0), (0x47D6FFE4u, 0.46), (0x293DF56Du, 0.72), (0x423DF56Du, 1.0) },
                0.5,
                0.24);
            HaloIdle = MakeRadial(
                new[] { (0x59FFFFFFu, 0.0), (0x00FFFFFFu, 0.66) },
                0.5,
                0.5);
            HaloConnected = MakeRadial(
                new[] { (0x8C3DF56Du, 0.0), (0x003DF56Du, 0.7) },
                0.5,
                0.5);
        }

        LineGradientBrush = CreateLineGradient(dark);
        MarkShadowIdle = CreateMarkShadow(false, dark);
        MarkShadowConnected = CreateMarkShadow(true, dark);
        LineShadowEffect = CreateLineShadow(dark);
        LineGlowEffect = CreateLineGlow(dark);
    }

    // ---------------------------------------------------------------------
    // Construction
    // ---------------------------------------------------------------------

    public MainWindow(AppConfig config)
    {
        _config = config;
        InitializeComponent();

        Localization.SetPreference(_config.Language);
        Localization.ApplyTo(this);
        Localization.ApplyTo(ModePopupBorder);
        AboutVersionText.Text = UpdateService.CurrentVersion;
        ThemeService.Changed += OnThemeChanged;
        _core.StatusUpdated += OnCoreStatus;
        NetSendPanel.Attach(_netSend);
        _breachWatchTimer.Tick += async (_, _) => await CheckBreachWatchAsync();
        _breachWatchTimer.Start();
        _ = CheckBreachWatchAsync();
        RefreshThemeBrushes();

        _latencyTimer.Tick += (_, _) => _ = MeasureLatencyAsync();
        _autoUpdateTimer.Tick += async (_, _) =>
        {
            _autoUpdateTimer.Stop();
            await AutoCheckForUpdateAsync();
        };
        _startupPromptTimer.Tick += (_, _) =>
        {
            _startupPromptTimer.Stop();
            RunStartupPermissionFlow();
        };

        _tray = new TrayService();
        _tray.OpenRequested += ShowFromTray;
        _tray.ToggleConnectionRequested += () => { _ = ToggleConnectionAsync(); };
        _tray.ExitRequested += () => Dispatcher.BeginInvoke(new Action(ShutdownSafely));

        _timerTick.Tick += (_, _) =>
        {
            if (_state == ConnectionState.Connected)
            {
                TimerText.Text = FormatElapsed(DateTime.Now - _connectedAt);
            }
        };
        _morphTick.Tick += MorphTick_Tick;
        _toastTimer.Tick += (_, _) =>
        {
            _toastTimer.Stop();
            ToastBorder.BeginAnimation(OpacityProperty, new DoubleAnimation(0.0, TimeSpan.FromMilliseconds(220)));
        };
        _pulseDelayTimer.Tick += (_, _) =>
        {
            _pulseDelayTimer.Stop();
            if (_state == ConnectionState.Connected)
            {
                StartPulseRingCore(PulseRing2, PulseScale2);
            }
        };

        _lift = 1.0;
        _liftTo = 1.0;
        UpdateLineGeometry();
        UpdateThemeUi();
        UpdateLanguageUi();
        UpdateModeUi();
        SetState(ConnectionState.Disconnected);
        ApplyDnsModeUi(_config.AutoDNS);
        UpdateLiveDnsAndAdBlockUi();
        RefreshAllowlistUi();
        RefreshBlocklistUi();
        RefreshBlockedLogUi();
        _ = RefreshBlocklistUpdateUiAsync();

        if (_config.WelcomeCompleted)
        {
            ShowMainView(animate: false);
            ScheduleStartupPermissionFlow();
        }
        else
        {
            ShowWelcomeView();
        }
    }

    // ---------------------------------------------------------------------
    // Public lifecycle hooks (App.OnExit / tray / single-instance listener)
    // ---------------------------------------------------------------------

    /// <summary>Brings the window back from the tray (or restores it from minimized).</summary>
    public void ShowFromTray()
    {
        if (_isExiting)
        {
            return;
        }

        bool wasHidden = !IsVisible;
        if (wasHidden)
        {
            Show();
        }

        if (wasHidden || WindowState == WindowState.Minimized)
        {
            WindowState = WindowState.Normal;
        }

        Activate();
        try
        {
            Topmost = true;
            Topmost = false;
        }
        catch
        {
            // Ignore.
        }

        Focus();

        if (!_elevationPrompted && WelcomeLayer.Visibility != Visibility.Visible)
        {
            ScheduleStartupPermissionFlow();
        }
    }

    /// <summary>Idempotent emergency cleanup: stops the proxy engine and restores the proxy.</summary>
    public void EmergencyCleanup()
    {
        try
        {
            _breachWatchTimer.Stop();
            _netSend.Stop();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            _timerTick.Stop();
            _morphTick.Stop();
            _toastTimer.Stop();
            _pulseDelayTimer.Stop();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            _core.Stop();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            SystemProxyService.Restore();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            // The engine process was just stopped; clear any Wintun route
            // residue and the tunnel session marker it left behind.
            CoreProcessService.RecoverSystemState();
        }
        catch
        {
            // Ignore.
        }
    }

    /// <summary>
    /// Marks the exit as explicit (Windows session end, crash shutdown) so the
    /// window is allowed to close instead of hiding to the tray, and restores
    /// the proxy engine / Windows system proxy.
    /// </summary>
    public void PrepareForExit()
    {
        _isExiting = true;
        EmergencyCleanup();
    }

    /// <summary>
    /// Explicit exit path (tray Exit, app shutdown hook): stops the proxy engine,
    /// restores the Windows system proxy, disposes the tray icon and shuts the
    /// app down.
    /// </summary>
    public void ShutdownSafely()
    {
        if (_isExiting)
        {
            return;
        }

        _isExiting = true;
        ThemeService.Changed -= OnThemeChanged;

        try
        {
            ModePopup.IsOpen = false;
        }
        catch
        {
            // Ignore.
        }

        EmergencyCleanup();

        try
        {
            _tray.Dispose();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            Application.Current.Shutdown();
        }
        catch
        {
            // Ignore.
        }
    }

    // ---------------------------------------------------------------------
    // Window chrome / keyboard
    // ---------------------------------------------------------------------

    private void Window_Loaded(object sender, RoutedEventArgs e)
    {
        ApplyLayout();
    }

    private void Window_Closing(object sender, CancelEventArgs e)
    {
        if (_isExiting)
        {
            return;
        }

        // Close button (X) and Alt+F4 hide the window to the system tray and
        // keep the proxy engine and the Windows system proxy running. Only an
        // explicit exit (tray Exit, Windows session end) quits the app.
        e.Cancel = true;
        HideToTray();
    }

    private void Window_PreviewKeyDown(object sender, KeyEventArgs e)
    {
        if (e.Key != Key.Escape)
        {
            return;
        }

        if (ModePopup.IsOpen)
        {
            ModePopup.IsOpen = false;
            e.Handled = true;
        }
        else if (_menuOpen)
        {
            CloseMenu();
            e.Handled = true;
        }
    }

    private void Window_PreviewMouseLeftButtonDown(object sender, MouseButtonEventArgs e)
    {
        // Clicking anywhere outside the mode dropdown closes it.
        if (!ModePopup.IsOpen)
        {
            return;
        }

        if (ModeButton.IsMouseOver || ModePopup.IsMouseOver)
        {
            return;
        }

        ModePopup.IsOpen = false;
    }

    private void Window_MouseLeftButtonDown(object sender, MouseButtonEventArgs e)
    {
        if (e.ChangedButton != MouseButton.Left)
        {
            return;
        }

        if (_menuOpen)
        {
            return;
        }

        if (IsInteractiveSource(e.OriginalSource as DependencyObject))
        {
            return;
        }

        if (e.ClickCount == 2)
        {
            WindowState = WindowState == WindowState.Maximized ? WindowState.Normal : WindowState.Maximized;
            return;
        }

        try
        {
            DragMove();
        }
        catch (InvalidOperationException)
        {
            // Mouse button was released before the drag started.
        }
    }

    private static bool IsInteractiveSource(DependencyObject? source)
    {
        int guard = 0;
        while (source != null && guard++ < 64)
        {
            if (source is ButtonBase || source is TextBoxBase || source is Thumb || source is ScrollBar)
            {
                return true;
            }

            if (source is Visual || source is System.Windows.Media.Media3D.Visual3D)
            {
                source = VisualTreeHelper.GetParent(source);
            }
            else
            {
                source = LogicalTreeHelper.GetParent(source);
            }
        }

        return false;
    }

    private void MinimizeButton_Click(object sender, RoutedEventArgs e)
    {
        WindowState = WindowState.Minimized;
    }

    private void CloseButton_Click(object sender, RoutedEventArgs e)
    {
        HideToTray();
    }

    /// <summary>
    /// Hides the window to the system tray while the proxy engine and the
    /// system proxy stay active. The first hide shows a one-time balloon tip.
    /// </summary>
    private void HideToTray()
    {
        if (_isExiting)
        {
            return;
        }

        try
        {
            ModePopup.IsOpen = false;
        }
        catch
        {
            // Ignore.
        }

        CloseMenu();
        Hide();

        if (!_trayTipShown)
        {
            _trayTipShown = true;
            _tray.ShowBalloonTip(
                "NetMode",
                Localization.T("NetMode is still running in the system tray. Right-click the icon and choose Exit to quit."));
        }
    }

    // ---------------------------------------------------------------------
    // Responsive layout
    // ---------------------------------------------------------------------

    private void Window_SizeChanged(object sender, SizeChangedEventArgs e)
    {
        ApplyLayout();
    }

    private void ApplyLayout()
    {
        double w = ActualWidth;
        double h = ActualHeight;
        if (w < 1 || h < 1)
        {
            return;
        }

        bool narrow = w < 780;

        // ---- Bottom navigation bar ----
        double navHeight = Math.Clamp(h * 0.115, 62, 110);
        BottomNav.Height = navHeight;
        double navButtonWidth = Math.Clamp(w * 0.17, 104, 190);
        double navButtonHeight = Math.Clamp(navHeight - 24, 46, 70);
        NavHomeButton.Width = navButtonWidth;
        NavNetSendButton.Width = navButtonWidth;
        NavMenuButton.Width = navButtonWidth;
        NavHomeButton.Height = navButtonHeight;
        NavNetSendButton.Height = navButtonHeight;
        NavMenuButton.Height = navButtonHeight;
        double navGap = Math.Clamp(w * 0.012, 4, 14);
        NavHomeButton.Margin = new Thickness(0, 0, navGap, 0);
        NavNetSendButton.Margin = new Thickness(navGap, 0, navGap, 0);
        NavMenuButton.Margin = new Thickness(navGap, 0, 0, 0);

        // ---- Brand ----
        BrandMark.Height = Math.Clamp(h * 0.052, 26, 50);
        BrandName.FontSize = Math.Clamp(w * 0.012, 14, 21);
        if (narrow)
        {
            BrandPanel.HorizontalAlignment = HorizontalAlignment.Center;
            BrandPanel.Margin = new Thickness(48, 18, 48, 0);
        }
        else
        {
            BrandPanel.HorizontalAlignment = HorizontalAlignment.Left;
            BrandPanel.Margin = new Thickness(
                Math.Clamp(w * 0.025, 18, 46),
                Math.Clamp(h * 0.03, 16, 34),
                0,
                0);
        }

        // ---- Stage grid: wide = two columns, narrow = stacked rows ----
        double circleDiameter;
        double sceneWidth;
        if (narrow)
        {
            StageCol0.Width = new GridLength(1, GridUnitType.Star);
            StageCol1.Width = new GridLength(0);
            StageRow0.Height = new GridLength(0.95, GridUnitType.Star);
            StageRow1.Height = new GridLength(1.05, GridUnitType.Star);

            Grid.SetRow(VisualPanel, 0);
            Grid.SetColumn(VisualPanel, 0);
            Grid.SetRow(ControlsPanel, 1);
            Grid.SetColumn(ControlsPanel, 0);

            StageGrid.Margin = new Thickness(16, 56, 16, navHeight);
            VisualPanel.Margin = new Thickness(0);
            ControlsPanel.Margin = new Thickness(0, 0, 0, 6);

            double available = Math.Max(240, h - navHeight - 64);
            double row0 = available * 0.475;
            double sceneHeight = Math.Max(110, row0 - 58);
            sceneWidth = Math.Min(w - 40, Math.Max(190, sceneHeight * (560.0 / 262.0)));
            circleDiameter = Math.Clamp(Math.Min(w * 0.46, available * 0.23), 116, 250);
        }
        else
        {
            StageCol0.Width = new GridLength(0.95, GridUnitType.Star);
            StageCol1.Width = new GridLength(1.5, GridUnitType.Star);
            StageRow0.Height = new GridLength(1, GridUnitType.Star);
            StageRow1.Height = new GridLength(0);

            Grid.SetRow(ControlsPanel, 0);
            Grid.SetColumn(ControlsPanel, 0);
            Grid.SetRow(VisualPanel, 0);
            Grid.SetColumn(VisualPanel, 1);

            StageGrid.Margin = new Thickness(
                Math.Clamp(w * 0.05, 24, 110),
                Math.Clamp(h * 0.08, 38, 90),
                Math.Clamp(w * 0.05, 24, 110),
                navHeight);
            ControlsPanel.Margin = new Thickness(0, 14, 0, 0);
            VisualPanel.Margin = new Thickness(0, -6, 0, 0);

            sceneWidth = Math.Min(820, Math.Max(300, Math.Min(w * 0.52, h * 0.64)));
            circleDiameter = Math.Clamp(Math.Min(w * 0.21, h * 0.39), 168, 420);
        }

        // ---- Connect circle ----
        ConnectButton.Width = circleDiameter;
        ConnectButton.Height = circleDiameter;
        ConnectHalo.Width = circleDiameter * 1.22;
        ConnectHalo.Height = circleDiameter * 1.22;
        PulseRing1.Width = circleDiameter;
        PulseRing1.Height = circleDiameter;
        PulseRing2.Width = circleDiameter;
        PulseRing2.Height = circleDiameter;

        double markHeight = circleDiameter * 0.37;
        ConnectMark.Height = markHeight;
        ConnectMark.Width = markHeight * (561.0 / 639.0);
        ConnectLabel.FontSize = Math.Clamp(circleDiameter * 0.105, 16, 34);
        ConnectLabel.Margin = new Thickness(0, Math.Clamp(circleDiameter * 0.025, 4, 12), 0, 0);

        // ---- Mode pill and timer ----
        ModeButton.Margin = new Thickness(0, Math.Clamp(circleDiameter * 0.075, 10, 22), 0, 0);
        ModeCurrentText.FontSize = Math.Clamp(circleDiameter * 0.064, 13, 19);
        ModeCurrentText.MinWidth = Math.Clamp(circleDiameter * 0.30, 54, 84);
        ModeChevron.Width = Math.Clamp(circleDiameter * 0.06, 12, 17);
        ModeChevron.Height = ModeChevron.Width;
        TimerText.FontSize = Math.Clamp(circleDiameter * 0.06, 12, 16);
        TimerCapsule.Margin = new Thickness(0, Math.Clamp(circleDiameter * 0.055, 8, 16), 0, 0);

        // ---- Signature line scene ----
        VisualScene.Width = sceneWidth;
        VisualScene.Height = sceneWidth * (262.0 / 560.0);
        if (narrow)
        {
            StatusText.FontSize = Math.Clamp(w * 0.05, 17, 26);
            StatusSubText.FontSize = 12.5;
        }
        else
        {
            StatusText.FontSize = Math.Clamp(w * 0.0185, 18, 32);
            StatusSubText.FontSize = Math.Clamp(w * 0.0105, 12, 19);
        }

        // ---- Menu drawer ----
        if (_menuOpen)
        {
            MenuPanel.Width = Math.Min(440, Math.Max(300, w * 0.94));
        }

        // ---- Welcome screen ----
        ApplyWelcomeLayout(narrow, w, h);
    }

    private void ApplyWelcomeLayout(bool narrow, double w, double h)
    {
        double sidePad = Math.Clamp(w * 0.044, 22, 84);
        if (narrow)
        {
            WelcomeArtHost.Margin = new Thickness(sidePad, Math.Clamp(h * 0.07, 28, 70), sidePad, 0);
            WelcomeBar.Margin = new Thickness(sidePad, 18, sidePad, Math.Clamp(h * 0.06, 24, 56));
            WelcomeTitle.FontSize = Math.Clamp(w * 0.068, 22, 38);
            WelcomeTitle.HorizontalAlignment = HorizontalAlignment.Center;
            WelcomeTitle.TextAlignment = TextAlignment.Center;
            WelcomeTitle.TextWrapping = TextWrapping.Wrap;
            WelcomeTitle.Margin = new Thickness(0, 0, 0, 22);

            Grid.SetColumn(LetsGoButton, 0);
            Grid.SetRow(LetsGoButton, 1);
            LetsGoButton.HorizontalAlignment = HorizontalAlignment.Center;
            LetsGoButton.Width = Math.Min(420, Math.Max(220, w - sidePad * 2));
            LetsGoButton.Padding = new Thickness(24, 18, 24, 18);
            LetsGoButton.FontSize = 24;
        }
        else
        {
            WelcomeArtHost.Margin = new Thickness(sidePad, Math.Clamp(h * 0.055, 24, 60), sidePad, 0);
            WelcomeBar.Margin = new Thickness(
                sidePad,
                0,
                sidePad,
                Math.Clamp(h * 0.05, 24, 54));
            WelcomeTitle.FontSize = Math.Clamp(w * 0.0355, 28, 60);
            WelcomeTitle.HorizontalAlignment = HorizontalAlignment.Left;
            WelcomeTitle.TextAlignment = TextAlignment.Left;
            WelcomeTitle.TextWrapping = TextWrapping.NoWrap;
            WelcomeTitle.Margin = new Thickness(0);

            Grid.SetColumn(LetsGoButton, 1);
            Grid.SetRow(LetsGoButton, 0);
            LetsGoButton.HorizontalAlignment = HorizontalAlignment.Right;
            LetsGoButton.Width = Math.Clamp(w * 0.30, 240, 480);
            LetsGoButton.Padding = new Thickness(30, 22, 30, 22);
            LetsGoButton.FontSize = Math.Clamp(w * 0.0205, 20, 34);
        }
    }

    // ---------------------------------------------------------------------
    // Welcome screen
    // ---------------------------------------------------------------------

    private void LetsGoButton_Click(object sender, RoutedEventArgs e)
    {
        ShowLanguageStep();
    }

    /// <summary>
    /// Apple-style onboarding step 2: shown after Let's Go. Three large cards
    /// (English selected by default, 한국어, 日本語); Continue saves app_language,
    /// marks onboarding complete and opens the main screen in that language.
    /// </summary>
    private void ShowLanguageStep()
    {
        _onboardingLanguage = Localization.NormalizePreference(_config.Language) switch
        {
            Localization.Korean => Localization.Korean,
            Localization.Japanese => Localization.Japanese,
            _ => Localization.English,
        };
        WelcomeLayer.Visibility = Visibility.Collapsed;
        AppLayer.Visibility = Visibility.Collapsed;
        LanguageLayer.Visibility = Visibility.Visible;
        UpdateOnboardingLanguage();
        LanguageLayer.BeginAnimation(OpacityProperty, new DoubleAnimation(0.0, 1.0, TimeSpan.FromMilliseconds(240)));
    }

    private void LangOption_Click(object sender, RoutedEventArgs e)
    {
        if (sender is Button button && button.Tag is string lang)
        {
            _onboardingLanguage = Localization.NormalizePreference(lang) == Localization.SystemLanguage
                ? Localization.English
                : Localization.NormalizePreference(lang);
            UpdateOnboardingLanguage();
        }
    }

    private void LangContinueButton_Click(object sender, RoutedEventArgs e)
    {
        _config.Language = _onboardingLanguage == Localization.Korean || _onboardingLanguage == Localization.Japanese
            ? _onboardingLanguage
            : Localization.English;
        _config.WelcomeCompleted = true;
        ConfigService.Save(_config);
        Localization.SetPreference(_config.Language);
        Localization.ApplyTo(this);
        Localization.ApplyTo(ModePopupBorder);
        LanguageLayer.Visibility = Visibility.Collapsed;
        RefreshDynamicTexts();
        ShowMainView(animate: true);
        ScheduleStartupPermissionFlow();
    }

    private void UpdateOnboardingLanguage()
    {
        StyleThemeChip(LangOptionEn, _onboardingLanguage == Localization.English);
        StyleThemeChip(LangOptionKo, _onboardingLanguage == Localization.Korean);
        StyleThemeChip(LangOptionJa, _onboardingLanguage == Localization.Japanese);
        (string title, string subtitle, string cta) = _onboardingLanguage switch
        {
            Localization.Korean => ("언어를 선택하세요", "메뉴에서 언제든 바꿀 수 있어요.", "계속"),
            Localization.Japanese => ("言語を選択してください", "メニューからいつでも変更できます。", "続行"),
            _ => ("Choose your language", "You can change this anytime in Menu.", "Continue"),
        };
        LangStepTitle.Text = title;
        LangStepSubtitle.Text = subtitle;
        LangContinueButton.Content = cta;
    }

    /// <summary>
    /// Schedules the once-per-session Administrator permission flow shortly
    /// after the main view appears.
    /// </summary>
    private void ScheduleStartupPermissionFlow()
    {
        if (_isExiting || _elevationPrompted)
        {
            return;
        }

        _startupPromptTimer.Stop();
        _startupPromptTimer.Start();
    }

    /// <summary>
    /// When the full-device tunnel is enabled, NetMode is not elevated and the
    /// bundled wintun.dll is present, asks once per session whether to restart
    /// with Administrator permission. Either choice stays open: "Browser only"
    /// keeps the Windows system HTTP proxy mode, "Allow (full protection)"
    /// restarts through UAC and falls back to Browser-only if UAC is cancelled.
    /// </summary>
    private void RunStartupPermissionFlow()
    {
        if (_isExiting)
        {
            return;
        }

        bool needsPrompt = _config.TunnelEnabled
            && !_elevationPrompted
            && ElevationService.HasBundledWintun()
            && !ElevationService.IsElevated()
            && WelcomeLayer.Visibility != Visibility.Visible;

        if (needsPrompt && IsVisible)
        {
            _elevationPrompted = true;
            ShowElevationPrompt();
            if (_isExiting)
            {
                return;
            }
        }

        EnsureAutoUpdateTimerStarted();
    }

    private void ShowElevationPrompt()
    {
        var prompt = new ElevationPromptWindow { Owner = this };
        bool allow = prompt.ShowDialog() == true && prompt.AllowElevation;
        if (allow)
        {
            ElevationStartResult result = (Application.Current as App)?.RestartElevated()
                ?? ElevationStartResult.Failed;
            if (result == ElevationStartResult.Started)
            {
                ShutdownSafely();
                return;
            }

            if (result == ElevationStartResult.Cancelled)
            {
                ShowToast(Localization.T("Administrator permission was cancelled. Continuing in Browser-only mode."));
            }
            else
            {
                ShowToast(Localization.T("Could not request Administrator permission. Continuing in Browser-only mode."));
            }

            return;
        }

        ShowToast(Localization.T("Browser-only mode: browsers and proxy-aware apps use the Windows system proxy."));
    }

    private void EnsureAutoUpdateTimerStarted()
    {
        if (_autoUpdateStarted || !_config.AutoUpdateCheck)
        {
            return;
        }

        _autoUpdateStarted = true;
        _autoUpdateTimer.Start();
    }

    private void ResetWelcomeButton_Click(object sender, RoutedEventArgs e)
    {
        _config.WelcomeCompleted = false;
        ConfigService.Save(_config);
        ShowWelcomeView();
    }

    private void ShowMainView(bool animate)
    {
        WelcomeLayer.Visibility = Visibility.Collapsed;
        LanguageLayer.Visibility = Visibility.Collapsed;
        AppLayer.Visibility = Visibility.Visible;
        WindowButtons.Visibility = Visibility.Visible;
        if (animate)
        {
            AppLayer.BeginAnimation(OpacityProperty, new DoubleAnimation(0.0, 1.0, TimeSpan.FromMilliseconds(350)));
        }
        else
        {
            AppLayer.BeginAnimation(OpacityProperty, null);
            AppLayer.Opacity = 1;
        }

        ApplyLayout();
        ApplyChromeColors();
    }

    private void ShowWelcomeView()
    {
        CloseMenu();
        AppLayer.Visibility = Visibility.Collapsed;
        LanguageLayer.Visibility = Visibility.Collapsed;
        WelcomeLayer.Visibility = Visibility.Visible;
        WindowButtons.Visibility = Visibility.Visible;
        ApplyLayout();
        ApplyChromeColors();
    }

    private void ApplyChromeColors()
    {
        Brush brush;
        if (WelcomeLayer.Visibility == Visibility.Visible)
        {
            // The welcome layer stays light in every theme, so its chrome stays dark.
            brush = MakeBrush(0xFF0D1E52u);
        }
        else
        {
            brush = ThemeService.Resource("NavyInkBrush");
        }

        ChromeMinIcon.Stroke = brush;
        ChromeCloseIcon.Stroke = brush;
    }

    // ---------------------------------------------------------------------
    // Connection lifecycle
    // ---------------------------------------------------------------------

    private async void ConnectButton_Click(object sender, RoutedEventArgs e)
    {
        await ToggleConnectionAsync();
    }

    private void ConnectButton_MouseEnter(object sender, MouseEventArgs e)
    {
        _hoverConnect = true;
        if (_state == ConnectionState.Connected)
        {
            UpdateConnectButtonVisual();
        }
    }

    private void ConnectButton_MouseLeave(object sender, MouseEventArgs e)
    {
        _hoverConnect = false;
        if (_state == ConnectionState.Connected)
        {
            UpdateConnectButtonVisual();
        }
    }

    // ---------------------------------------------------------------------
    // Protection self-check (Menu -> Check protection)
    // ---------------------------------------------------------------------

    private async void CheckProtectionButton_Click(object sender, RoutedEventArgs e)
    {
        if (_state == ConnectionState.Connected)
        {
            await WaitForFreshCoreStatusAsync();
        }

        var window = new ProtectionCheckWindow(BuildProtectionCheckInput)
        {
            Owner = this,
        };
        window.ShowDialog();
    }

    // ---------------------------------------------------------------------
    // Live stats mini graph + ad-block allowlist (v0.5.5)
    // ---------------------------------------------------------------------

    private void LiveStatsButton_Click(object sender, RoutedEventArgs e)
    {
        var window = new StatsWindow(() => _lastCoreStatus)
        {
            Owner = this,
        };
        window.ShowDialog();
    }

    private void AllowlistButton_Click(object sender, RoutedEventArgs e)
    {
        var window = new AllowlistWindow(_config.AdBlockAllowlist, async domains =>
        {
            _config.AdBlockAllowlist = domains;
            ConfigService.Save(_config);
            RefreshAllowlistUi();
            // Apply to the live engine without reconnecting. When not connected
            // the saved list is picked up on the next start (--adblock-allow).
            if (_state == ConnectionState.Connected)
            {
                await _core.SetAllowlistAsync(domains);
            }
        })
        {
            Owner = this,
        };
        window.ShowDialog();
        RefreshAllowlistUi();
    }

    /// <summary>Refreshes the "None / N sites" summary under the allowlist button.</summary>
    private void RefreshAllowlistUi()
    {
        if (!IsInitialized || AllowlistSummaryText == null)
        {
            return;
        }

        int count = _config.AdBlockAllowlist?.Count ?? 0;
        AllowlistSummaryText.Text = count switch
        {
            0 => Localization.T("None"),
            1 => Localization.T("1 site"),
            _ => Localization.F("{0} sites", count),
        };
    }

    // ---------------------------------------------------------------------
    // v0.5.6: blocklist categories, My Blocklist, recent blocks, list updates
    // ---------------------------------------------------------------------

    // v0.5.7: the category switches dim and lock while the master Ad & tracker
    // blocking switch is OFF. Saved category states stay in place and come
    // back as soon as the master switch is turned on again.
    private void AdBlockToggle_Toggled(object sender, RoutedEventArgs e)
    {
        if (_loadingFields)
        {
            return;
        }
        UpdateCategoryToggleLock();
    }

    private void UpdateCategoryToggleLock()
    {
        if (BlockAdsToggle == null || BlockTrackingToggle == null || BlockMalwareToggle == null)
        {
            return;
        }
        bool unlocked = AdBlockToggle?.IsChecked == true;
        double alpha = unlocked ? 1.0 : 0.45;
        foreach (CheckBox toggle in new[] { BlockAdsToggle, BlockTrackingToggle, BlockMalwareToggle })
        {
            toggle.IsEnabled = unlocked;
            toggle.Opacity = alpha;
        }
        if (BlockCategoriesLockedText != null)
        {
            BlockCategoriesLockedText.Visibility = unlocked ? Visibility.Collapsed : Visibility.Visible;
        }
    }

    // v0.5.7: Email breach check (LeakCheck Public API, local SHA-256 hash).
    private void EmailBreachButton_Click(object sender, RoutedEventArgs e)
    {
        var window = new EmailBreachWindow(email => _core.CheckEmailBreachAsync(email), _netSend)
        {
            Owner = this,
        };
        window.ShowDialog();
    }

    private void BlockCategoryToggle_Click(object sender, RoutedEventArgs e)
    {
        if (_loadingFields || BlockAdsToggle == null)
        {
            return;
        }
        _ = ApplyBlockCategoriesAsync();
    }

    private async Task ApplyBlockCategoriesAsync()
    {
        _config.AdBlockCategories ??= new AdBlockCategoriesConfig();
        bool ads = BlockAdsToggle.IsChecked == true;
        bool tracking = BlockTrackingToggle.IsChecked == true;
        bool malware = BlockMalwareToggle.IsChecked == true;
        if (_config.AdBlockCategories.Ads == ads
            && _config.AdBlockCategories.Tracking == tracking
            && _config.AdBlockCategories.Malware == malware)
        {
            return;
        }
        _config.AdBlockCategories.Ads = ads;
        _config.AdBlockCategories.Tracking = tracking;
        _config.AdBlockCategories.Malware = malware;
        ConfigService.Save(_config);
        // Category switches apply immediately to the running engine (cached DNS
        // answers are flushed by the core), so no reconnect is needed.
        if (_state == ConnectionState.Connected)
        {
            await _core.SetCategoriesAsync(ads, tracking, malware);
        }
    }

    private void BlockedLogButton_Click(object sender, RoutedEventArgs e)
    {
        var window = new BlockedLogWindow(_config.AdBlockAllowlist, () => _core.GetBlockedLogAsync(), async domain =>
        {
            if (AdBlockAllowlist.TryAdd(_config.AdBlockAllowlist, domain))
            {
                ConfigService.Save(_config);
                RefreshAllowlistUi();
                if (_state == ConnectionState.Connected)
                {
                    await _core.SetAllowlistAsync(_config.AdBlockAllowlist);
                }
            }
        })
        {
            Owner = this,
        };
        window.ShowDialog();
        RefreshAllowlistUi();
        RefreshBlockedLogUi();
    }

    private void BlocklistButton_Click(object sender, RoutedEventArgs e)
    {
        var window = new AllowlistWindow(_config.AdBlockBlocklist, async domains =>
        {
            _config.AdBlockBlocklist = domains;
            ConfigService.Save(_config);
            RefreshBlocklistUi();
            if (_state == ConnectionState.Connected)
            {
                await _core.SetBlocklistAsync(domains);
            }
        }, isBlocklist: true)
        {
            Owner = this,
        };
        window.ShowDialog();
        RefreshBlocklistUi();
    }

    /// <summary>Refreshes the "None / N sites" summary under the My Blocklist button.</summary>
    private void RefreshBlocklistUi()
    {
        if (!IsInitialized || BlocklistSummaryText == null)
        {
            return;
        }

        int count = _config.AdBlockBlocklist?.Count ?? 0;
        BlocklistSummaryText.Text = count switch
        {
            0 => Localization.T("None"),
            1 => Localization.T("1 site"),
            _ => Localization.F("{0} sites", count),
        };
    }

    private async void RefreshBlockedLogUi()
    {
        if (!IsInitialized || BlockedLogSummaryText == null)
        {
            return;
        }
        if (_state != ConnectionState.Connected)
        {
            BlockedLogSummaryText.Text = Localization.T("See what was blocked · tap Allow to unblock");
            return;
        }
        CoreBlockedLog log = await _core.GetBlockedLogAsync();
        BlockedLogSummaryText.Text = log.Ok
            ? Localization.F("{0} blocked this session · kept in memory only", log.Entries.Length)
            : Localization.T("See what was blocked · tap Allow to unblock");
    }

    private async Task RefreshBlocklistUpdateUiAsync()
    {
        if (!IsInitialized || BlocklistUpdateSummaryText == null)
        {
            return;
        }
        if (_state == ConnectionState.Connected)
        {
            CoreBlocklistSummary? status = await _core.GetBlocklistStatusAsync();
            if (status != null)
            {
                BlocklistUpdateSummaryText.Text = status.Source == "updated" && status.UpdatedAt.Length >= 10
                    ? Localization.F("Updated {0} · {1} domains", status.UpdatedAt[..10], status.Total.ToString("N0"))
                    : Localization.F("Bundled list · {0} domains", status.Total.ToString("N0"));
                return;
            }
        }
        BlocklistUpdateSummaryText.Text = Localization.T("Bundled list · tap to check for updates");
    }

    private async void RefreshBlocklistButton_Click(object sender, RoutedEventArgs e)
    {
        if (RefreshBlocklistButton == null || !RefreshBlocklistButton.IsEnabled)
        {
            return;
        }
        if (_state != ConnectionState.Connected)
        {
            BlocklistUpdateSummaryText.Text = Localization.T("Connect first to check for list updates");
            return;
        }
        RefreshBlocklistButton.IsEnabled = false;
        BlocklistUpdateSummaryText.Text = Localization.T("Checking for list updates…");
        try
        {
            CoreRefreshResult result = await _core.RefreshBlocklistAsync();
            if (result.Ok)
            {
                BlocklistUpdateSummaryText.Text = Localization.F("Updated · {0} domains", result.Total.ToString("N0"));
                ShowToast(Localization.T("Blocklist updated"));
            }
            else
            {
                // Offline or invalid answer: the bundled/cached list stays active.
                BlocklistUpdateSummaryText.Text = Localization.T("Couldn't check · using the current list");
            }
        }
        finally
        {
            RefreshBlocklistButton.IsEnabled = true;
        }
    }

    /// <summary>Refreshes the compact live stats line next to Protection check.</summary>
    private void UpdateStatsSummaryUi()
    {
        if (!IsInitialized || StatsSummaryText == null)
        {
            return;
        }

        CoreStats? stats = _lastCoreStatus?.Stats;
        if (_state != ConnectionState.Connected || stats == null)
        {
            StatsSummaryText.Text = Localization.T("DNS — · ads — · — ms");
            return;
        }

        string rtt = stats.RttSamplesMs.Length > 0
            ? Localization.F("{0} ms", stats.RttSamplesMs[^1])
            : Localization.T("— ms");
        StatsSummaryText.Text = Localization.F("DNS {0} · ads {1} · {2}", stats.TotalQueries, stats.BlockedAds, rtt);
    }

    private ProtectionCheckInput BuildProtectionCheckInput()
    {
        return new ProtectionCheckInput
        {
            Connected = _state == ConnectionState.Connected,
            ActiveTunnel = _state == ConnectionState.Connected && _activeTunnel,
            Mode = _config.Mode,
            RandomSplit = _config.RandomSplit,
            AdBlock = _config.AdBlock,
            CoreStatus = _lastCoreStatus,
        };
    }

    /// <summary>
    /// Waits briefly (up to 1.5 s) for the live engine status line to carry a
    /// DoH winner and RTT so the DNS check reflects the current network.
    /// </summary>
    private async Task WaitForFreshCoreStatusAsync()
    {
        for (int i = 0; i < 15; i++)
        {
            CoreStatus? status = _lastCoreStatus;
            if (status != null && !string.IsNullOrEmpty(status.Url) && status.RttMs >= 0)
            {
                return;
            }

            await Task.Delay(100);
        }
    }

    private async Task ToggleConnectionAsync()
    {
        if (_busy)
        {
            return;
        }

        if (_state == ConnectionState.Connected)
        {
            Disconnect();
            return;
        }

        if (_state == ConnectionState.Connecting)
        {
            return;
        }

        await ConnectAsync();
    }

    /// <summary>
    /// True when the full-device Wintun tunnel can run: NetMode is elevated
    /// and the official wintun.dll sits next to NetMode.exe.
    /// </summary>
    private static bool TunnelPrerequisitesMet()
    {
        return ElevationService.CanUseFullDeviceTunnel();
    }

    /// <summary>
    /// Starts the Go core in full-device tunnel mode when requested and
    /// possible, falling back to the HTTP proxy + system proxy mode otherwise.
    /// </summary>
    private async Task<CoreStartResult> StartCoreWithFallbackAsync()
    {
        bool wantTunnel = _config.TunnelEnabled;
        _tunnelFallback = false;
        if (wantTunnel && !TunnelPrerequisitesMet())
        {
            wantTunnel = false;
            _tunnelFallback = true;
        }

        CoreStartResult result = await Task.Run(() => _core.Start(_config, _config.ProxyPort, wantTunnel));
        if (!result.Ok && wantTunnel)
        {
            wantTunnel = false;
            _tunnelFallback = true;
            result = await Task.Run(() => _core.Start(_config, _config.ProxyPort, false));
            if (result.Ok)
            {
                ShowToast(Localization.T("Full-device tunnel could not start; using the Windows system HTTP proxy mode."));
            }
        }

        _activeTunnel = result.Ok && wantTunnel;
        return result;
    }

    private async Task ConnectAsync()
    {
        _busy = true;
        try
        {
            // Start from a clean slate: no stale engine, no stale proxy backup.
            _core.Stop();
            SystemProxyService.Restore();
            SetState(ConnectionState.Connecting);

            CoreStartResult result = await StartCoreWithFallbackAsync();
            if (!result.Ok)
            {
                FailConnect(result.Error ?? Localization.T("Could not start the local proxy."));
                return;
            }

            if (!_activeTunnel && _config.SystemProxyEnabled)
            {
                if (!SystemProxyService.Apply(_config.ProxyPort, out string? proxyError))
                {
                    FailConnect(Localization.T("Could not enable the Windows system proxy: ") + (proxyError ?? Localization.T("unknown error")));
                    return;
                }
            }

            _connectedAt = DateTime.MinValue;
            SetState(ConnectionState.Connected);
        }
        catch (Exception ex)
        {
            FailConnect(ex.Message);
        }
        finally
        {
            _busy = false;
        }
    }

    private void FailConnect(string message)
    {
        try
        {
            _core.Stop();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            SystemProxyService.Restore();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            CoreProcessService.RecoverSystemState();
        }
        catch
        {
            // Ignore.
        }

        _activeTunnel = false;
        SetState(ConnectionState.Disconnected);
        ShowToast(message);
    }

    private void Disconnect()
    {
        try
        {
            _core.Stop();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            SystemProxyService.Restore();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            CoreProcessService.RecoverSystemState();
        }
        catch
        {
            // Ignore.
        }

        _activeTunnel = false;
        _tunnelFallback = false;
        SetState(ConnectionState.Disconnected);
    }

    /// <summary>
    /// Restarts the proxy with the current settings while staying connected:
    /// gives the system proxy back, restarts the Go core and re-applies it.
    /// </summary>
    private async Task ApplyConfigLiveAsync()
    {
        if (_state != ConnectionState.Connected)
        {
            return;
        }

        _busy = true;
        try
        {
            SystemProxyService.Restore();
            SetState(ConnectionState.Connecting);

            CoreStartResult result = await StartCoreWithFallbackAsync();
            if (!result.Ok)
            {
                FailConnect(result.Error ?? Localization.T("Could not restart the local proxy."));
                return;
            }

            if (!_activeTunnel && _config.SystemProxyEnabled)
            {
                if (!SystemProxyService.Apply(_config.ProxyPort, out string? proxyError))
                {
                    FailConnect(Localization.T("Could not enable the Windows system proxy: ") + (proxyError ?? Localization.T("unknown error")));
                    return;
                }
            }

            SetState(ConnectionState.Connected);
        }
        catch (Exception ex)
        {
            FailConnect(ex.Message);
        }
        finally
        {
            _busy = false;
        }
    }

    private void SetState(ConnectionState state)
    {
        _state = state;
        bool connected = state == ConnectionState.Connected;
        bool connecting = state == ConnectionState.Connecting;

        UpdateConnectButtonVisual();

        // ---- Status copy ----
        if (connecting)
        {
            StatusText.Text = Localization.T("Connecting...");
        }
        else if (connected)
        {
            StatusText.Text = Localization.T("Connected") + " \u00B7 " + ModeDisplayName(_config.Mode);
        }
        else
        {
            StatusText.Text = Localization.T("Not connected...");
        }

        if (connected && _activeTunnel)
        {
            StatusSubText.Text = Localization.T("Full-device tunnel \u00B7 DNS 10.0.0.2");
        }
        else
        {
            string detailPrefix = _tunnelFallback
                ? Localization.T("System HTTP proxy (full-device tunnel unavailable) \u00B7 127.0.0.1:")
                : Localization.T("Local proxy \u00B7 127.0.0.1:");
            StatusSubText.Text = detailPrefix + _config.ProxyPort
                + (connected && SystemProxyService.IsApplied ? Localization.T(" \u00B7 System proxy on") : string.Empty);
        }
        StatusSubText.Opacity = connected ? 1.0 : 0.0;

        // ---- Live timer ----
        if (connected)
        {
            if (_connectedAt == DateTime.MinValue)
            {
                _connectedAt = DateTime.Now;
            }

            TimerText.Text = FormatElapsed(DateTime.Now - _connectedAt);
            TimerCapsule.Opacity = 1.0;
            if (!_timerTick.IsEnabled)
            {
                _timerTick.Start();
            }

            if (!_latencyTimer.IsEnabled)
            {
                LatencyText.Text = "\u00B7 -- ms";
                _latencyTimer.Start();
                _ = MeasureLatencyAsync();
            }
        }
        else
        {
            _timerTick.Stop();
            _latencyTimer.Stop();
            _latencyGeneration++;
            LatencyText.Text = "\u00B7 -- ms";
            if (!connecting)
            {
                _connectedAt = DateTime.MinValue;
                TimerText.Text = "00:00:00";
            }

            TimerCapsule.Opacity = 0.0;
        }

        // ---- Signature line ----
        SetLiftTarget(connected || connecting ? 0.0 : 1.0);
        ApplyLineStyle(connected, connecting);

        // ---- Pulse rings ----
        if (connected)
        {
            StartPulseRings();
        }
        else
        {
            StopPulseRings();
        }

        // ---- Tray ----
        try
        {
            _tray.SetState(connected, ModeDisplayName(_config.Mode));
        }
        catch
        {
            // Tray is cosmetic.
        }

        UpdateLiveDnsAndAdBlockUi();
    }

    private void UpdateConnectButtonVisual()
    {
        bool connected = _state == ConnectionState.Connected;
        bool connecting = _state == ConnectionState.Connecting;

        if (connected)
        {
            ConnectLabel.Text = _hoverConnect ? Localization.T("Disconnect") : Localization.T("Connected");
        }
        else
        {
            ConnectLabel.Text = connecting ? Localization.T("Connecting...") : Localization.T("Connect");
        }

        ConnectLabel.Foreground = connected ? MintInkBrush : NavInkBrush;
        ConnectButton.BorderBrush = connected ? ActiveBorderBrush : IdleBorderBrush;
        ConnectButton.Background = connected ? ConnectBgConnected : ConnectBgIdle;
        ConnectHalo.Fill = connected ? HaloConnected : HaloIdle;
        ConnectHalo.Opacity = connected ? 1.0 : 0.9;
        ConnectMark.Effect = connected ? MarkShadowConnected : MarkShadowIdle;
    }

    private static string FormatElapsed(TimeSpan span)
    {
        if (span < TimeSpan.Zero)
        {
            span = TimeSpan.Zero;
        }

        int hours = (int)span.TotalHours;
        return string.Format("{0:00}:{1:00}:{2:00}", hours, span.Minutes, span.Seconds);
    }

    // ---------------------------------------------------------------------
    // Signature line: arch <-> flat flowing line
    // ---------------------------------------------------------------------

    private void SetLiftTarget(double target)
    {
        if (Math.Abs(target - _liftTo) < 1e-6 && (_morphTick.IsEnabled || Math.Abs(_lift - target) < 1e-4))
        {
            return;
        }

        _liftFrom = _lift;
        _liftTo = target;
        _morphStart = DateTime.UtcNow;

        if (Math.Abs(_liftFrom - target) < 1e-4)
        {
            _morphTick.Stop();
            _lift = target;
            UpdateLineGeometry();
            return;
        }

        if (!_morphTick.IsEnabled)
        {
            _morphTick.Start();
        }
    }

    private void MorphTick_Tick(object? sender, EventArgs e)
    {
        double progress = Math.Min(1.0, (DateTime.UtcNow - _morphStart).TotalMilliseconds / MorphMs);
        _lift = _liftFrom + (_liftTo - _liftFrom) * EaseMorph(progress);
        UpdateLineGeometry();
        if (progress >= 1.0)
        {
            _morphTick.Stop();
            _lift = _liftTo;
            UpdateLineGeometry();
        }
    }

    /// <summary>Cubic-bezier(0.65, 0, 0.35, 1) easing, solved the same way as the web UI.</summary>
    private static double EaseMorph(double p)
    {
        if (p <= 0)
        {
            return 0;
        }

        if (p >= 1)
        {
            return 1;
        }

        const double x1 = 0.65;
        const double y1 = 0.0;
        const double x2 = 0.35;
        const double y2 = 1.0;

        double cx = 3 * x1;
        double bx = 3 * (x2 - x1) - cx;
        double ax = 1 - cx - bx;
        double cy = 3 * y1;
        double by = 3 * (y2 - y1) - cy;
        double ay = 1 - cy - by;

        double SampleX(double t) => ((ax * t + bx) * t + cx) * t;
        double SampleY(double t) => ((ay * t + by) * t + cy) * t;
        double SampleDX(double t) => (3 * ax * t + 2 * bx) * t + cx;

        double x = p;
        for (int i = 0; i < 8; i++)
        {
            double err = SampleX(x) - p;
            if (Math.Abs(err) < 1e-6)
            {
                return SampleY(x);
            }

            double d = SampleDX(x);
            if (Math.Abs(d) < 1e-6)
            {
                break;
            }

            x -= err / d;
        }

        double lo = 0;
        double hi = 1;
        x = p;
        for (int i = 0; i < 24; i++)
        {
            double v = SampleX(x);
            if (Math.Abs(v - p) < 1e-6)
            {
                break;
            }

            if (v < p)
            {
                lo = x;
            }
            else
            {
                hi = x;
            }

            x = (lo + hi) / 2;
        }

        return SampleY(x);
    }

    private void UpdateLineGeometry()
    {
        double lift = _lift;
        double xl = GeoCX - GeoR;
        double xr = GeoCX + GeoR;

        double Y(double height) => GeoYB - lift * height;

        var geometry = new StreamGeometry();
        using (StreamGeometryContext ctx = geometry.Open())
        {
            ctx.BeginFigure(new Point(0, Y(0)), false, false);
            ctx.LineTo(new Point(xl - GeoS, Y(0)), true, true);
            ctx.BezierTo(
                new Point(xl - GeoS * 0.45, Y(0)),
                new Point(xl, Y(GeoS * 0.45)),
                new Point(xl, Y(GeoS)),
                true,
                true);
            ctx.LineTo(new Point(xl, Y(GeoH - GeoR)), true, true);
            ctx.BezierTo(
                new Point(xl, Y(GeoH - GeoR + GeoR * GeoK)),
                new Point(GeoCX - GeoR * GeoK, Y(GeoH)),
                new Point(GeoCX, Y(GeoH)),
                true,
                true);
            ctx.BezierTo(
                new Point(GeoCX + GeoR * GeoK, Y(GeoH)),
                new Point(xr, Y(GeoH - GeoR + GeoR * GeoK)),
                new Point(xr, Y(GeoH - GeoR)),
                true,
                true);
            ctx.LineTo(new Point(xr, Y(GeoS)), true, true);
            ctx.BezierTo(
                new Point(xr, Y(GeoS * 0.45)),
                new Point(xr + GeoS * 0.45, Y(0)),
                new Point(xr + GeoS, Y(0)),
                true,
                true);
            ctx.LineTo(new Point(GeoW, Y(0)), true, true);
        }

        geometry.Freeze();
        StatusLine.Data = geometry;
        StatusLineGlow.Data = geometry;
    }

    private void ApplyLineStyle(bool connected, bool connecting)
    {
        if (connected || connecting)
        {
            StatusLine.StrokeDashArray = CreateDashArray();
            StatusLine.BeginAnimation(Shape.StrokeDashOffsetProperty, CreateDashFlowAnimation());

            StatusLineGlow.StrokeDashArray = CreateDashArray();
            StatusLineGlow.BeginAnimation(Shape.StrokeDashOffsetProperty, CreateDashFlowAnimation());
            StatusLineGlow.BeginAnimation(OpacityProperty, null);

            if (connected)
            {
                StatusLine.Stroke = LineGradientBrush;
                StatusLine.Effect = LineGlowEffect;
                StatusLineGlow.Stroke = MintBrush;
                StatusLineGlow.Opacity = 0.8;
            }
            else
            {
                StatusLine.Stroke = WhiteBrush;
                StatusLine.Effect = LineShadowEffect;
                StatusLineGlow.Stroke = MintSoftBrush;
                StatusLineGlow.Opacity = 0.55;
            }
        }
        else
        {
            StatusLine.Stroke = WhiteBrush;
            StatusLine.Effect = LineShadowEffect;
            StatusLine.StrokeDashArray = new DoubleCollection();
            StatusLine.BeginAnimation(Shape.StrokeDashOffsetProperty, null);
            StatusLine.StrokeDashOffset = 0;

            StatusLineGlow.Stroke = WhiteBrush;
            StatusLineGlow.StrokeDashArray = new DoubleCollection();
            StatusLineGlow.BeginAnimation(Shape.StrokeDashOffsetProperty, null);
            StatusLineGlow.StrokeDashOffset = 0;

            // Gentle breathing glow behind the solid arch.
            var breathe = new DoubleAnimation(0.28, 0.5, TimeSpan.FromSeconds(2.6))
            {
                AutoReverse = true,
                RepeatBehavior = RepeatBehavior.Forever,
            };
            StatusLineGlow.BeginAnimation(OpacityProperty, breathe);
        }
    }

    private static DoubleCollection CreateDashArray()
    {
        // 15 17 user units, expressed in multiples of the stroke thickness.
        return new DoubleCollection { 15.0 / GeoStrokeThickness, 17.0 / GeoStrokeThickness };
    }

    private static DoubleAnimation CreateDashFlowAnimation()
    {
        return new DoubleAnimation(0, -32.0 / GeoStrokeThickness, TimeSpan.FromSeconds(0.82))
        {
            RepeatBehavior = RepeatBehavior.Forever,
        };
    }

    // ---------------------------------------------------------------------
    // Outer pulse rings (connected only)
    // ---------------------------------------------------------------------

    private void StartPulseRings()
    {
        StartPulseRingCore(PulseRing1, PulseScale1);
        _pulseDelayTimer.Stop();
        _pulseDelayTimer.Interval = TimeSpan.FromSeconds(1.45);
        _pulseDelayTimer.Start();
    }

    private static void StartPulseRingCore(Ellipse ring, ScaleTransform scale)
    {
        TimeSpan duration = TimeSpan.FromSeconds(2.9);
        var easing = new CubicEase { EasingMode = EasingMode.EaseOut };

        var scaleX = new DoubleAnimation(1.0, 1.42, duration) { RepeatBehavior = RepeatBehavior.Forever, EasingFunction = easing };
        var scaleY = new DoubleAnimation(1.0, 1.42, duration) { RepeatBehavior = RepeatBehavior.Forever, EasingFunction = easing };

        var opacity = new DoubleAnimationUsingKeyFrames { Duration = duration, RepeatBehavior = RepeatBehavior.Forever };
        opacity.KeyFrames.Add(new LinearDoubleKeyFrame(0.72, KeyTime.FromPercent(0.0)));
        opacity.KeyFrames.Add(new LinearDoubleKeyFrame(0.10, KeyTime.FromPercent(0.70)));
        opacity.KeyFrames.Add(new LinearDoubleKeyFrame(0.0, KeyTime.FromPercent(1.0)));

        scale.BeginAnimation(ScaleTransform.ScaleXProperty, scaleX);
        scale.BeginAnimation(ScaleTransform.ScaleYProperty, scaleY);
        ring.BeginAnimation(OpacityProperty, opacity);
    }

    private void StopPulseRings()
    {
        _pulseDelayTimer.Stop();
        StopPulseRing(PulseRing1, PulseScale1);
        StopPulseRing(PulseRing2, PulseScale2);
    }

    private static void StopPulseRing(Ellipse ring, ScaleTransform scale)
    {
        scale.BeginAnimation(ScaleTransform.ScaleXProperty, null);
        scale.BeginAnimation(ScaleTransform.ScaleYProperty, null);
        scale.ScaleX = 1.0;
        scale.ScaleY = 1.0;
        ring.BeginAnimation(OpacityProperty, null);
        ring.Opacity = 0.0;
    }

    // ---------------------------------------------------------------------
    // Mode selector
    // ---------------------------------------------------------------------

    private static string ModeDisplayName(string mode)
    {
        switch (mode)
        {
            case "split":
                return Localization.T("SNI Split");
            case "ech":
                return "ECH";
            default:
                return "DoH";
        }
    }

    private void UpdateModeUi()
    {
        ModeCurrentText.Text = ModeDisplayName(_config.Mode);

        ModeOptionDoh.Background = _config.Mode == "doh" ? MintSelectedBrush : Brushes.Transparent;
        ModeOptionSplit.Background = _config.Mode == "split" ? MintSelectedBrush : Brushes.Transparent;
        ModeOptionEch.Background = _config.Mode == "ech" ? MintSelectedBrush : Brushes.Transparent;

        CheckDoh.Visibility = _config.Mode == "doh" ? Visibility.Visible : Visibility.Collapsed;
        CheckSplit.Visibility = _config.Mode == "split" ? Visibility.Visible : Visibility.Collapsed;
        CheckEch.Visibility = _config.Mode == "ech" ? Visibility.Visible : Visibility.Collapsed;
    }

    private void ModeButton_Click(object sender, RoutedEventArgs e)
    {
        if (ModePopup.IsOpen)
        {
            ModePopup.IsOpen = false;
            return;
        }

        ModePopup.PlacementTarget = ModeButton;

        double popupWidth = ModePopupBorder.Width + ModePopupBorder.Margin.Left + ModePopupBorder.Margin.Right;
        ModePopup.HorizontalOffset = -((popupWidth - ModeButton.ActualWidth) / 2.0);

        bool openUp = false;
        try
        {
            Point bottom = ModeButton.TransformToAncestor(this).Transform(
                new Point(ModeButton.ActualWidth / 2.0, ModeButton.ActualHeight));
            openUp = (ActualHeight - bottom.Y) < 250;
        }
        catch
        {
            openUp = false;
        }

        ModePopup.Placement = openUp ? PlacementMode.Top : PlacementMode.Bottom;
        ModePopup.VerticalOffset = openUp ? -10 : 10;

        Localization.ApplyTo(ModePopupBorder);
        ModePopup.IsOpen = true;
        ModeChevronRotate.Angle = 180;
    }

    private void ModePopup_Closed(object sender, EventArgs e)
    {
        ModeChevronRotate.Angle = 0;
    }

    private async void ModeOption_Click(object sender, RoutedEventArgs e)
    {
        if (sender is not Button button || button.Tag is not string mode)
        {
            return;
        }

        ModePopup.IsOpen = false;
        if (mode == _config.Mode)
        {
            return;
        }

        _config.Mode = mode;
        ConfigService.Save(_config);
        UpdateModeUi();

        if (_state == ConnectionState.Connected)
        {
            await ApplyConfigLiveAsync();
        }
        else
        {
            SetState(_state);
        }
    }

    // ---------------------------------------------------------------------
    // Menu drawer
    // ---------------------------------------------------------------------

    private void NavHomeButton_Click(object sender, RoutedEventArgs e)
    {
        CloseMenu();
        ShowTab("home");
    }

    private void NavNetSendButton_Click(object sender, RoutedEventArgs e)
    {
        CloseMenu();
        ShowTab("netsend");
    }

    /// <summary>Switches between the Home (홈) and NetSend tabs.</summary>
    private void ShowTab(string tab)
    {
        _activeTab = tab;
        bool netSend = tab == "netsend";
        StageGrid.Visibility = netSend ? Visibility.Collapsed : Visibility.Visible;
        BrandPanel.Visibility = netSend ? Visibility.Collapsed : Visibility.Visible;
        NetSendHost.Visibility = netSend ? Visibility.Visible : Visibility.Collapsed;
        if (netSend)
        {
            NetSendPanel.OnShown();
        }
        else
        {
            NetSendPanel.OnHidden();
        }
    }

    private void NavMenuButton_Click(object sender, RoutedEventArgs e)
    {
        if (_menuOpen)
        {
            CloseMenu();
        }
        else
        {
            OpenMenu();
        }
    }

    private void MenuCloseButton_Click(object sender, RoutedEventArgs e)
    {
        CloseMenu();
    }

    private void MenuScrim_MouseLeftButtonDown(object sender, MouseButtonEventArgs e)
    {
        e.Handled = true;
        CloseMenu();
    }

    private void OpenMenu()
    {
        if (_menuOpen)
        {
            return;
        }

        _menuOpen = true;
        ModePopup.IsOpen = false;

        _loadingFields = true;
        DohUrlBox.Text = _config.DoHUrl;
        SplitSizeBox.Text = _config.SplitSize.ToString();
        SplitDelayBox.Text = _config.SplitDelayMs.ToString();
        PortBox.Text = _config.ProxyPort.ToString();
        TunnelToggle.IsChecked = _config.TunnelEnabled;
        SystemProxyToggle.IsChecked = _config.SystemProxyEnabled;
        AutoDnsToggle.IsChecked = _config.AutoDNS;
        RandomSplitToggle.IsChecked = _config.RandomSplit;
        AdBlockToggle.IsChecked = _config.AdBlock;
        BlockAdsToggle.IsChecked = _config.AdBlockCategories?.Ads != false;
        BlockTrackingToggle.IsChecked = _config.AdBlockCategories?.Tracking != false;
        BlockMalwareToggle.IsChecked = _config.AdBlockCategories?.Malware != false;
        StartMinimizedToggle.IsChecked = _config.StartMinimized;
        AutoUpdateToggle.IsChecked = _config.AutoUpdateCheck;
        _loadingFields = false;
        UpdateCategoryToggleLock();
        ApplyDnsModeUi(_config.AutoDNS);
        UpdateLanguageUi();
        UpdateLiveDnsAndAdBlockUi();
        RefreshAllowlistUi();
        RefreshBlocklistUi();
        RefreshBlockedLogUi();
        _ = RefreshBlocklistUpdateUiAsync();
        UpdateStatsSummaryUi();
        AdvancedPanel.Visibility = Visibility.Collapsed;
        SetAdvancedChevron(false);
        UpdateThemeUi();
        SaveStatusText.Text = string.Empty;
        SaveStatusText.Foreground = ThemeService.Resource("SuccessBrush");

        MenuPanel.Width = Math.Min(440, Math.Max(300, ActualWidth * 0.94));
        MenuScrim.Visibility = Visibility.Visible;
        MenuPanel.Visibility = Visibility.Visible;
        MainContentGrid.Effect = new BlurEffect
        {
            Radius = 14,
            KernelType = KernelType.Gaussian,
            RenderingBias = RenderingBias.Performance,
        };

        MenuTranslate.X = 60;
        MenuTranslate.BeginAnimation(
            TranslateTransform.XProperty,
            new DoubleAnimation(0.0, TimeSpan.FromMilliseconds(320))
            {
                EasingFunction = new CubicEase { EasingMode = EasingMode.EaseOut },
            });
        MenuPanel.BeginAnimation(OpacityProperty, new DoubleAnimation(0.0, 1.0, TimeSpan.FromMilliseconds(220)));
        MenuScrim.BeginAnimation(OpacityProperty, new DoubleAnimation(0.0, 1.0, TimeSpan.FromMilliseconds(260)));

        WindowButtons.Visibility = Visibility.Collapsed;
        SetNavActive(activeHome: false);
    }

    private void CloseMenu()
    {
        if (!_menuOpen)
        {
            return;
        }

        _menuOpen = false;
        MainContentGrid.Effect = null;
        MenuScrim.Visibility = Visibility.Collapsed;
        MenuPanel.Visibility = Visibility.Collapsed;
        MenuScrim.BeginAnimation(OpacityProperty, null);
        MenuPanel.BeginAnimation(OpacityProperty, null);
        MenuTranslate.BeginAnimation(TranslateTransform.XProperty, null);

        if (WelcomeLayer.Visibility != Visibility.Visible)
        {
            WindowButtons.Visibility = Visibility.Visible;
        }

        SetNavActive(activeHome: true);
    }

    private void SetNavActive(bool activeHome)
    {
        if (activeHome)
        {
            NavHomeButton.Background = NavActiveBrush;
            NavHomeButton.BorderBrush = NavBorderBrush;
            NavMenuButton.Background = Brushes.Transparent;
            NavMenuButton.BorderBrush = Brushes.Transparent;
        }
        else
        {
            NavMenuButton.Background = NavActiveBrush;
            NavMenuButton.BorderBrush = NavBorderBrush;
            NavHomeButton.Background = Brushes.Transparent;
            NavHomeButton.BorderBrush = Brushes.Transparent;
        }
    }

    // ---------------------------------------------------------------------
    // Settings
    // ---------------------------------------------------------------------

    private void SettingField_Changed(object sender, TextChangedEventArgs e)
    {
        if (_loadingFields || _dnsUiUpdating || SaveStatusText == null)
        {
            return;
        }

        SaveStatusText.Text = string.Empty;
    }

    private void SplitMinus_Click(object sender, RoutedEventArgs e)
    {
        NudgeSplitSize(-1);
    }

    private void SplitPlus_Click(object sender, RoutedEventArgs e)
    {
        NudgeSplitSize(1);
    }

    private void NudgeSplitSize(int delta)
    {
        int current;
        if (!int.TryParse(SplitSizeBox.Text.Trim(), out current))
        {
            current = _config.SplitSize;
        }

        int next = Math.Clamp(current + delta, AppConfig.MinSplitSize, AppConfig.MaxSplitSize);
        SplitSizeBox.Text = next.ToString();
    }

    private void SetSaveStatus(string message, bool isError)
    {
        SaveStatusText.Text = message;
        SaveStatusText.Foreground = ThemeService.Resource(isError ? "ErrorBrush" : "SuccessBrush");
    }

    private async void SaveSettings_Click(object sender, RoutedEventArgs e)
    {
        bool autoDnsOn = AutoDnsToggle.IsChecked == true;
        string doh = autoDnsOn ? _config.DoHUrl : DohUrlBox.Text.Trim();
        if (!autoDnsOn && !ConfigService.IsValidDoHUrl(doh))
        {
            SetSaveStatus(Localization.T("Enter a valid DoH URL that starts with https:// or http://."), isError: true);
            return;
        }

        if (!int.TryParse(SplitSizeBox.Text.Trim(), out int split)
            || split < AppConfig.MinSplitSize
            || split > AppConfig.MaxSplitSize)
        {
            SetSaveStatus(
                Localization.F(
                    "SNI split size must be a whole number between {0} and {1}.",
                    AppConfig.MinSplitSize,
                    AppConfig.MaxSplitSize),
                isError: true);
            return;
        }

        if (!int.TryParse(SplitDelayBox.Text.Trim(), out int splitDelay)
            || splitDelay < AppConfig.MinSplitDelayMs
            || splitDelay > AppConfig.MaxSplitDelayMs)
        {
            SetSaveStatus(
                Localization.F(
                    "Split delay must be a whole number between {0} and {1} ms.",
                    AppConfig.MinSplitDelayMs,
                    AppConfig.MaxSplitDelayMs),
                isError: true);
            return;
        }

        if (!int.TryParse(PortBox.Text.Trim(), out int port) || port < 1 || port > 65535)
        {
            SetSaveStatus(Localization.T("Port must be a whole number between 1 and 65535."), isError: true);
            return;
        }

        bool tunnelOn = TunnelToggle.IsChecked == true;
        bool systemProxyOn = SystemProxyToggle.IsChecked == true;
        bool startMinimized = StartMinimizedToggle.IsChecked == true;
        bool randomSplitOn = RandomSplitToggle.IsChecked == true;
        bool adBlockOn = AdBlockToggle.IsChecked == true;

        bool changed = doh != _config.DoHUrl
            || split != _config.SplitSize
            || splitDelay != _config.SplitDelayMs
            || port != _config.ProxyPort
            || tunnelOn != _config.TunnelEnabled
            || systemProxyOn != _config.SystemProxyEnabled
            || startMinimized != _config.StartMinimized
            || autoDnsOn != _config.AutoDNS
            || randomSplitOn != _config.RandomSplit
            || adBlockOn != _config.AdBlock;

        _config.DoHUrl = doh;
        _config.SplitSize = split;
        _config.SplitDelayMs = splitDelay;
        _config.ProxyPort = port;
        _config.TunnelEnabled = tunnelOn;
        _config.SystemProxyEnabled = systemProxyOn;
        _config.StartMinimized = startMinimized;
        _config.AutoDNS = autoDnsOn;
        _config.RandomSplit = randomSplitOn;
        _config.AdBlock = adBlockOn;
        ConfigService.Save(_config);

        SetSaveStatus(Localization.T("Saved."), isError: false);
        ApplyDnsModeUi(autoDnsOn);
        SetState(_state);

        if (_state == ConnectionState.Connected && changed)
        {
            await ApplyConfigLiveAsync();
            SetSaveStatus(Localization.T("Saved and applied."), isError: false);
        }
    }

    /// <summary>
    /// Measures one round trip through the active local proxy to a light
    /// 204 endpoint. Returns milliseconds, or null when the probe fails.
    /// </summary>
    private async Task MeasureLatencyAsync()
    {
        if (_state != ConnectionState.Connected)
        {
            return;
        }

        int generation = ++_latencyGeneration;
        int port = _config.ProxyPort;
        bool tunnelActive = _activeTunnel;
        int? result = await Task.Run(() =>
        {
            try
            {
                var handler = new HttpClientHandler
                {
                    AllowAutoRedirect = false,
                };
                if (!tunnelActive)
                {
                    handler.Proxy = new WebProxy("http://127.0.0.1:" + port);
                    handler.UseProxy = true;
                }

                using var client = new HttpClient(handler)
                {
                    Timeout = TimeSpan.FromSeconds(4),
                };
                using var request = new HttpRequestMessage(HttpMethod.Get, "https://cp.cloudflare.com/generate_204");
                var watch = Stopwatch.StartNew();
                using HttpResponseMessage response = client.SendAsync(request).GetAwaiter().GetResult();
                watch.Stop();
                return (int?)watch.ElapsedMilliseconds;
            }
            catch
            {
                return (int?)null;
            }
        });

        if (generation != _latencyGeneration || _state != ConnectionState.Connected)
        {
            return;
        }

        LatencyText.Text = result.HasValue ? "\u00B7 " + result.Value + " ms" : "\u00B7 -- ms";
    }

    // ---------------------------------------------------------------------
    // Theme + advanced options
    // ---------------------------------------------------------------------

    private void ThemeLightButton_Click(object sender, RoutedEventArgs e) => SelectTheme(ThemeService.Light);

    private void ThemeDarkButton_Click(object sender, RoutedEventArgs e) => SelectTheme(ThemeService.Dark);

    private void ThemeSystemButton_Click(object sender, RoutedEventArgs e) => SelectTheme(ThemeService.System);

    private void SelectTheme(string mode)
    {
        mode = ThemeService.Normalize(mode);
        if (_config.ThemeMode == mode)
        {
            return;
        }

        _config.ThemeMode = mode;
        ConfigService.Save(_config);
        ThemeService.Apply(mode);
    }

    private void OnThemeChanged()
    {
        Dispatcher.BeginInvoke(new Action(() =>
        {
            RefreshThemeBrushes();
            UpdateThemeUi();
            UpdateLanguageUi();
            UpdateConnectButtonVisual();
            UpdateModeUi();
            SetNavActive(!_menuOpen);
            ApplyLineStyle(_state == ConnectionState.Connected, _state == ConnectionState.Connecting);
            ApplyChromeColors();
        }));
    }

    private void UpdateThemeUi()
    {
        StyleThemeChip(ThemeLightButton, _config.ThemeMode == ThemeService.Light);
        StyleThemeChip(ThemeDarkButton, _config.ThemeMode == ThemeService.Dark);
        StyleThemeChip(ThemeSystemButton, _config.ThemeMode == ThemeService.System);
    }

    private static void StyleThemeChip(Button button, bool selected)
    {
        button.Background = ThemeService.Resource(selected ? "ModeSelectedBrush" : "SecondaryBgBrush");
        button.BorderBrush = ThemeService.Resource(selected ? "MintBrush" : "SecondaryBorderBrush");
    }

    // ---------------------------------------------------------------------
    // Language (English / 한국어 / 日本語)
    // ---------------------------------------------------------------------

    private void LanguageSystemButton_Click(object sender, RoutedEventArgs e) => SelectLanguage(Localization.SystemLanguage);

    private void LanguageEnButton_Click(object sender, RoutedEventArgs e) => SelectLanguage(Localization.English);

    private void LanguageKoButton_Click(object sender, RoutedEventArgs e) => SelectLanguage(Localization.Korean);

    private void LanguageJaButton_Click(object sender, RoutedEventArgs e) => SelectLanguage(Localization.Japanese);

    private void SelectLanguage(string language)
    {
        string normalized = Localization.NormalizePreference(language);
        if (_config.Language == normalized)
        {
            return;
        }

        _config.Language = normalized;
        ConfigService.Save(_config);
        Localization.SetPreference(normalized);
        Localization.ApplyTo(this);
        Localization.ApplyTo(ModePopupBorder);
        RefreshDynamicTexts();
    }

    private void UpdateLanguageUi()
    {
        StyleThemeChip(LanguageSystemButton, _config.Language == Localization.SystemLanguage);
        StyleThemeChip(LanguageEnButton, _config.Language == Localization.English);
        StyleThemeChip(LanguageKoButton, _config.Language == Localization.Korean);
        StyleThemeChip(LanguageJaButton, _config.Language == Localization.Japanese);
        // Bottom navigation labels are owned by code (named TextBlocks inside
        // the nav buttons) so they always follow the selected language.
        NavHomeLabel.Text = Localization.T("home");
        NavNetSendLabel.Text = Localization.T("NetSend");
        NavMenuLabel.Text = Localization.T("menu");
        NetSendPanel.RefreshTexts();
    }

    /// <summary>Re-applies localized text for controls whose text is code-driven.</summary>
    private void RefreshDynamicTexts()
    {
        UpdateModeUi();
        UpdateConnectButtonVisual();
        SetState(_state);
        ApplyDnsModeUi(AutoDnsToggle.IsChecked == true);
        UpdateThemeUi();
        UpdateLanguageUi();
        AboutVersionText.Text = UpdateService.CurrentVersion;
        RefreshAllowlistUi();
        UpdateStatsSummaryUi();
        if (UpdateStatusText != null && string.IsNullOrEmpty(UpdateStatusText.Text))
        {
            UpdateStatusText.Text = Localization.T("Not checked yet.");
        }

        if (LanguageLayer.Visibility == Visibility.Visible)
        {
            UpdateOnboardingLanguage();
        }
    }

    // ---------------------------------------------------------------------
    // Real-time DNS switching + ad blocking live status
    // ---------------------------------------------------------------------

    private void OnCoreStatus(CoreStatus status)
    {
        Dispatcher.BeginInvoke(new Action(() =>
        {
            _lastCoreStatus = status;
            UpdateLiveDnsAndAdBlockUi();
        }));
    }

    private void AutoDnsToggle_Click(object sender, RoutedEventArgs e)
    {
        ApplyDnsModeUi(AutoDnsToggle.IsChecked == true);
    }

    /// <summary>
    /// With Real-time DNS switching on, the DoH URL box becomes a read-only
    /// live readout of the winning resolver URL. With it off it is editable
    /// again and shows the saved manual URL (preserved across toggles).
    /// </summary>
    private void ApplyDnsModeUi(bool autoOn)
    {
        _dnsUiUpdating = true;
        try
        {
            DohUrlLabel.Text = Localization.T(autoOn ? "DoH server (live)" : "DoH server URL");
            DohUrlHelp.Text = Localization.T(autoOn
                ? "This is the resolver that answered fastest right now; it updates live while connected. Turn the switch off to pin your own DoH server."
                : "The DNS-over-HTTPS server used to look up website addresses. The default works everywhere.");
            DohUrlBox.IsReadOnly = autoOn;
            DohUrlBox.IsTabStop = !autoOn;
            DohUrlBox.Focusable = !autoOn;
            DohUrlBox.Opacity = autoOn ? 0.78 : 1.0;
            DnsLiveStatusText.Visibility = autoOn ? Visibility.Visible : Visibility.Collapsed;
            if (!autoOn && DohUrlBox.Text != _config.DoHUrl)
            {
                DohUrlBox.Text = _config.DoHUrl;
            }
        }
        finally
        {
            _dnsUiUpdating = false;
        }

        UpdateLiveDnsAndAdBlockUi();
    }

    /// <summary>Updates the live DNS resolver readout and the blocked counter.</summary>
    private void UpdateLiveDnsAndAdBlockUi()
    {
        if (!IsInitialized || AdBlockStatusText == null || DnsLiveStatusText == null)
        {
            return;
        }

        bool connected = _state == ConnectionState.Connected;
        bool autoOn = AutoDnsToggle != null && AutoDnsToggle.IsChecked == true;

        AdBlockStatusText.Text = connected
            ? Localization.F("Blocked: {0}", _lastCoreStatus?.Blocked ?? 0)
            : Localization.T("Blocks ads and trackers while connected");
        UpdateStatsSummaryUi();

        if (!autoOn)
        {
            return;
        }

        CoreStatus? status = _lastCoreStatus;
        if (connected && status != null && status.Auto && !string.IsNullOrEmpty(status.Url))
        {
            _dnsUiUpdating = true;
            try
            {
                if (DohUrlBox.Text != status.Url)
                {
                    DohUrlBox.Text = status.Url;
                }
            }
            finally
            {
                _dnsUiUpdating = false;
            }

            DnsLiveStatusText.Text = status.RttMs >= 0
                ? Localization.F("● Live · {0} · {1} ms", status.Name, status.RttMs)
                : Localization.F("● Live · {0}", status.Name);
        }
        else
        {
            DnsLiveStatusText.Text = Localization.T(connected
                ? "Finding the fastest resolver…"
                : "Picks the fastest resolver when connected");
            _dnsUiUpdating = true;
            try
            {
                if (DohUrlBox.Text != _config.DoHUrl)
                {
                    DohUrlBox.Text = _config.DoHUrl;
                }
            }
            finally
            {
                _dnsUiUpdating = false;
            }
        }
    }

    private void AdvancedToggleButton_Click(object sender, RoutedEventArgs e)
    {
        bool show = AdvancedPanel.Visibility != Visibility.Visible;
        AdvancedPanel.Visibility = show ? Visibility.Visible : Visibility.Collapsed;
        SetAdvancedChevron(show);
        if (show)
        {
            ApplyDnsModeUi(AutoDnsToggle.IsChecked == true);
            UpdateLiveDnsAndAdBlockUi();
        }
    }

    private void SetAdvancedChevron(bool open)
    {
        if (AdvancedToggleButton.Template?.FindName("AdvancedChevronRotate", AdvancedToggleButton) is RotateTransform rotate)
        {
            rotate.Angle = open ? 180 : 0;
        }
    }

    private void AutoUpdateToggle_Click(object sender, RoutedEventArgs e)
    {
        _config.AutoUpdateCheck = AutoUpdateToggle.IsChecked == true;
        ConfigService.Save(_config);
    }

    /// <summary>
    /// Silent launch-time update check: never shows errors or "up to date",
    /// only prompts when a genuinely newer release exists.
    /// </summary>
    private async Task AutoCheckForUpdateAsync()
    {
        if (_autoUpdatePrompted || _isExiting || !_config.AutoUpdateCheck)
        {
            return;
        }

        UpdateResult result = await UpdateService.CheckAsync();
        if (_isExiting || result.Status != UpdateStatus.Available)
        {
            return;
        }

        _autoUpdatePrompted = true;
        var prompt = new UpdatePromptWindow(result.Latest ?? "new") { Owner = this };
        bool accepted = prompt.ShowDialog() == true && prompt.UpdateNow;
        if (!accepted)
        {
            return;
        }

        InstallerDownloadResult download = await UpdateService.DownloadInstallerAsync(result.SetupUrl, result.SetupSha256);
        if (download.Status != InstallerDownloadStatus.Ok || string.IsNullOrEmpty(download.Path))
        {
            // v0.5.8: the installer is only executed after its SHA-256 has been
            // verified. A missing checksum, incomplete download or checksum
            // mismatch refuses to run the file (it has been deleted) and
            // shows a clear message before falling back to the release page.
            string reason = download.Status switch
            {
                InstallerDownloadStatus.MissingExpectedChecksum => Localization.T(
                    "The update could not be verified because no SHA-256 checksum was published for it, so it was not run. Opening the release page instead."),
                InstallerDownloadStatus.ChecksumMismatch => Localization.T(
                    "The update file failed its SHA-256 checksum verification and was deleted. It was not run. Opening the release page instead."),
                InstallerDownloadStatus.DownloadFailed or InstallerDownloadStatus.TooSmall => Localization.T(
                    "The update download was incomplete or failed, so it was not run. Opening the release page instead."),
                _ => Localization.T("Could not start the installer. Opening the release page instead."),
            };
            ShowToast(reason);
            if (UpdateService.IsAllowedUrl(result.ReleaseUrl))
            {
                UpdateService.OpenInBrowser(result.ReleaseUrl!);
            }

            return;
        }

        LaunchInstallerAndExit(download.Path!);
    }

    private void LaunchInstallerAndExit(string installerPath)
    {
        _isExiting = true;
        ThemeService.Changed -= OnThemeChanged;
        try
        {
            ModePopup.IsOpen = false;
        }
        catch
        {
            // Ignore.
        }

        // Stop the proxy engine and restore the Windows system proxy first so
        // the installer can replace NetMode.exe / netmode-core.exe cleanly.
        EmergencyCleanup();

        try
        {
            Process.Start(new ProcessStartInfo(installerPath)
            {
                UseShellExecute = true,
                Arguments = "/SILENT",
            });
        }
        catch
        {
            _isExiting = false;
            ShowToast(Localization.T("Could not start the installer. Opening the release page instead."));
            if (UpdateService.IsAllowedUrl(UpdateService.ReleasesUrl))
            {
                UpdateService.OpenInBrowser(UpdateService.ReleasesUrl);
            }

            return;
        }

        try
        {
            _tray.Dispose();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            Application.Current.Shutdown();
        }
        catch
        {
            // Ignore.
        }
    }

    // ---------------------------------------------------------------------
    // Updates and links
    // ---------------------------------------------------------------------

    private async void CheckUpdateButton_Click(object sender, RoutedEventArgs e)
    {
        if (_updateBusy)
        {
            return;
        }

        _updateBusy = true;
        CheckUpdateButton.IsEnabled = false;
        UpdateStatusText.Text = UpdateService.StatusLabel(new UpdateResult(UpdateStatus.Checking, null, null, null));
        try
        {
            UpdateResult result = await UpdateService.CheckAsync();
            UpdateStatusText.Text = UpdateService.StatusLabel(result);

            if (result.Status == UpdateStatus.Available && result.Latest != null)
            {
                string message = Localization.F(
                    "A new version of NetMode is available ({0}).\nYou are currently running {1}.\n\nOpen the download page now?",
                    result.Latest,
                    UpdateService.CurrentVersion);
                MessageBoxResult answer = MessageBox.Show(
                    this,
                    message,
                    Localization.T("NetMode Update Available"),
                    MessageBoxButton.YesNo,
                    MessageBoxImage.Information);
                if (answer == MessageBoxResult.Yes
                    && !string.IsNullOrEmpty(result.ReleaseUrl)
                    && UpdateService.IsAllowedUrl(result.ReleaseUrl))
                {
                    UpdateService.OpenInBrowser(result.ReleaseUrl!);
                }
            }
            else if (result.Status == UpdateStatus.Error)
            {
                ShowToast(UpdateService.StatusLabel(result));
            }
        }
        finally
        {
            _updateBusy = false;
            CheckUpdateButton.IsEnabled = true;
        }
    }

    private void OpenReleasesButton_Click(object sender, RoutedEventArgs e)
    {
        UpdateService.OpenInBrowser(UpdateService.ReleasesUrl);
    }

    private void OpenRepoButton_Click(object sender, RoutedEventArgs e)
    {
        UpdateService.OpenInBrowser(UpdateService.RepoUrl);
    }

    // ---------------------------------------------------------------------
    // Toast
    // ---------------------------------------------------------------------

    private void ShowToast(string message)
    {
        if (string.IsNullOrWhiteSpace(message))
        {
            return;
        }

        ToastText.Text = message;
        ToastBorder.BeginAnimation(OpacityProperty, new DoubleAnimation(1.0, TimeSpan.FromMilliseconds(180)));
        _toastTimer.Stop();
        _toastTimer.Interval = TimeSpan.FromSeconds(Math.Clamp(2.6 + message.Length * 0.05, 3.0, 8.0));
        _toastTimer.Start();
    }

    // ---------------------------------------------------------------------
    // Static brush / effect factories
    // ---------------------------------------------------------------------

    private static Color Argb(uint value)
    {
        return Color.FromArgb(
            (byte)(value >> 24),
            (byte)(value >> 16),
            (byte)(value >> 8),
            (byte)value);
    }

    private static SolidColorBrush MakeBrush(uint argb)
    {
        var brush = new SolidColorBrush(Argb(argb));
        brush.Freeze();
        return brush;
    }

    private static RadialGradientBrush MakeRadial((uint argb, double offset)[] stops, double cx, double cy)
    {
        var brush = new RadialGradientBrush
        {
            Center = new Point(cx, cy),
            GradientOrigin = new Point(cx, cy),
            RadiusX = 0.5,
            RadiusY = 0.5,
        };
        foreach ((uint argb, double offset) in stops)
        {
            brush.GradientStops.Add(new GradientStop(Argb(argb), offset));
        }

        brush.Freeze();
        return brush;
    }

    private static LinearGradientBrush CreateLineGradient(bool dark)
    {
        var brush = new LinearGradientBrush
        {
            MappingMode = BrushMappingMode.Absolute,
            StartPoint = new Point(0, 235),
            EndPoint = new Point(560, 235),
        };
        uint edge = dark ? 0xFFE8F1FAu : 0xFFFFFFFFu;
        uint soft = dark ? 0xFF8FF0C8u : 0xFFDBFFE8u;
        uint core = dark ? 0xFF2CE59Bu : 0xFF5CF98Au;
        brush.GradientStops.Add(new GradientStop(Argb(edge), 0.0));
        brush.GradientStops.Add(new GradientStop(Argb(soft), 0.2));
        brush.GradientStops.Add(new GradientStop(Argb(core), 0.5));
        brush.GradientStops.Add(new GradientStop(Argb(soft), 0.8));
        brush.GradientStops.Add(new GradientStop(Argb(edge), 1.0));
        brush.Freeze();
        return brush;
    }

    private static Effect CreateMarkShadow(bool connected, bool dark)
    {
        uint mint = dark ? 0xFF2CE59Bu : 0xFF3DF56Du;
        DropShadowEffect effect = connected
            ? new DropShadowEffect
            {
                Color = Argb(mint),
                BlurRadius = 14,
                ShadowDepth = 0,
                Opacity = 0.65,
            }
            : new DropShadowEffect
            {
                Color = Argb(dark ? 0xFF000000u : 0xFF102A7Cu),
                BlurRadius = 5,
                ShadowDepth = 2,
                Direction = 270,
                Opacity = 0.16,
            };
        effect.Freeze();
        return effect;
    }

    private static Effect CreateLineShadow(bool dark)
    {
        var effect = new DropShadowEffect
        {
            Color = Argb(dark ? 0xFF000000u : 0xFF102A7Cu),
            BlurRadius = 3,
            ShadowDepth = 1,
            Direction = 270,
            Opacity = 0.2,
        };
        effect.Freeze();
        return effect;
    }

    private static Effect CreateLineGlow(bool dark)
    {
        var effect = new DropShadowEffect
        {
            Color = Argb(dark ? 0xFF2CE59Bu : 0xFF3DF56Du),
            BlurRadius = 6,
            ShadowDepth = 0,
            Opacity = 0.6,
        };
        effect.Freeze();
        return effect;
    }
    // ---------------------------------------------------------------------
    // Daily email breach watch (#13): alert banner + background check timer
    // ---------------------------------------------------------------------

    private async Task CheckBreachWatchAsync()
    {
        if (_breachWatchBusy)
        {
            return;
        }
        _breachWatchBusy = true;
        try
        {
            if (!await _netSend.EnsureStartedAsync())
            {
                return;
            }
            BreachWatchCheck? check = await _netSend.CheckBreachWatchAsync();
            BreachWatchStatus? status = await _netSend.GetBreachWatchAsync();
            if (status != null)
            {
                ApplyBreachAlert(status);
            }
        }
        catch
        {
            // Never break the window over a background check.
        }
        finally
        {
            _breachWatchBusy = false;
        }
    }

    private void ApplyBreachAlert(BreachWatchStatus status)
    {
        BreachWatchAlert? alert = status.Alert;
        if (alert == null || string.IsNullOrWhiteSpace(status.Email))
        {
            BreachAlertBanner.Visibility = Visibility.Collapsed;
            return;
        }
        BreachAlertTitle.Text = Localization.T("New breach found");
        BreachAlertText.Text = Localization.F(
            "{0}: {1} → {2} breaches (+{3})",
            status.Email,
            alert.Previous,
            alert.Found,
            alert.NewCount);
        BreachAlertBanner.Visibility = Visibility.Visible;
    }

    private async void BreachAlertDismissButton_Click(object sender, RoutedEventArgs e)
    {
        BreachAlertBanner.Visibility = Visibility.Collapsed;
        try
        {
            await _netSend.AckBreachWatchAsync();
        }
        catch
        {
            // Ignore.
        }
    }

}

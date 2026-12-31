using System;
using System.Threading;
using System.Windows;
using System.Windows.Threading;
using NetMode.Models;
using NetMode.Services;

namespace NetMode;

/// <summary>
/// Application lifetime: single instance, crash recovery of the Windows system
/// proxy, and guaranteed cleanup on unhandled exceptions and Windows session end.
/// </summary>
public partial class App : Application
{
    private const string InstanceMutexName = @"Local\NetMode.SingleInstance";
    private const string ShowEventName = @"Local\NetMode.ShowWindow";

    private Mutex? _instanceMutex;
    private EventWaitHandle? _showEvent;
    private MainWindow? _mainWindow;

    protected override void OnStartup(StartupEventArgs e)
    {
        base.OnStartup(e);

        AppDomain.CurrentDomain.UnhandledException += OnDomainUnhandledException;
        DispatcherUnhandledException += OnDispatcherUnhandledException;

        // Single instance: a second launch asks the running instance to show its window.
        _instanceMutex = new Mutex(initiallyOwned: false, InstanceMutexName, out bool createdNew);
        if (!createdNew)
        {
            try
            {
                if (EventWaitHandle.TryOpenExisting(ShowEventName, out var existing))
                {
                    existing.Set();
                    existing.Dispose();
                }
                else
                {
                    MessageBox.Show(
                        "NetMode is already running. Look for the NetMode icon in the system tray.",
                        "NetMode",
                        MessageBoxButton.OK,
                        MessageBoxImage.Information);
                }
            }
            catch
            {
                // Best effort only.
            }

            Shutdown(0);
            return;
        }

        _showEvent = new EventWaitHandle(false, EventResetMode.AutoReset, ShowEventName);
        StartShowListener();

        // Crash recovery: if a previous run left the Windows system proxy pointing at
        // NetMode (proxy-backup.json still on disk), restore the original settings now,
        // then clear any orphaned proxy engine from that crashed run.
        SystemProxyService.RecoverFromCrashIfNeeded();
        CoreProcessService.KillStaleCores();
        // Crash recovery for the full-device tunnel: if a previous run left its
        // session marker (or Wintun routes) behind, remove that residue now.
        CoreProcessService.RecoverSystemState();

        AppConfig config = ConfigService.Load();
        ThemeService.Apply(config.ThemeMode);
        _mainWindow = new MainWindow(config);
        MainWindow = _mainWindow;
        if (!config.StartMinimized)
        {
            _mainWindow.Show();
        }
    }

    private void StartShowListener()
    {
        EventWaitHandle? evt = _showEvent;
        if (evt == null)
        {
            return;
        }

        EventWaitHandle handle = evt;
        var thread = new Thread(() =>
        {
            try
            {
                while (true)
                {
                    if (!handle.WaitOne())
                    {
                        continue;
                    }

                    Dispatcher.BeginInvoke(new Action(() => _mainWindow?.ShowFromTray()));
                }
            }
            catch (ObjectDisposedException)
            {
                // Application is shutting down.
            }
        })
        {
            IsBackground = true,
            Name = "NetModeShowListener",
        };
        thread.Start();
    }

    /// <summary>
    /// Releases the single-instance gates, then asks Windows to restart NetMode
    /// with Administrator permission (UAC prompt). On success the caller shuts
    /// this instance down so the elevated copy takes over; when the user closes
    /// the UAC prompt the gates are re-acquired and the app keeps running in
    /// Browser-only mode. Never throws.
    /// </summary>
    public ElevationStartResult RestartElevated()
    {
        string? exePath = Environment.ProcessPath;
        if (string.IsNullOrEmpty(exePath))
        {
            return ElevationStartResult.Failed;
        }

        ReleaseSingleInstance();
        ElevationStartResult result = ElevationService.StartElevated(exePath);
        if (result == ElevationStartResult.Started)
        {
            return result;
        }

        ReacquireSingleInstance();
        return result;
    }

    private void ReleaseSingleInstance()
    {
        try
        {
            _showEvent?.Dispose();
        }
        catch
        {
            // Ignore.
        }

        _showEvent = null;

        try
        {
            _instanceMutex?.Dispose();
        }
        catch
        {
            // Ignore.
        }

        _instanceMutex = null;
    }

    private void ReacquireSingleInstance()
    {
        try
        {
            if (_instanceMutex == null)
            {
                _instanceMutex = new Mutex(initiallyOwned: false, InstanceMutexName, out _);
            }

            if (_showEvent == null)
            {
                _showEvent = new EventWaitHandle(false, EventResetMode.AutoReset, ShowEventName);
                StartShowListener();
            }
        }
        catch
        {
            // Best effort: staying open in Browser-only mode must never crash.
        }
    }

    protected override void OnSessionEnding(SessionEndingCancelEventArgs e)
    {
        // Windows shutdown / logoff: stop the proxy engine, restore the proxy and
        // allow the window to close (bypasses the hide-to-tray handling).
        _mainWindow?.PrepareForExit();
        base.OnSessionEnding(e);
    }

    protected override void OnExit(ExitEventArgs e)
    {
        try
        {
            _mainWindow?.EmergencyCleanup();
        }
        catch
        {
            // Already exiting.
        }

        try
        {
            _showEvent?.Dispose();
        }
        catch
        {
            // Ignore.
        }

        try
        {
            _instanceMutex?.Dispose();
        }
        catch
        {
            // Ignore.
        }

        base.OnExit(e);
    }

    private void OnDispatcherUnhandledException(object sender, DispatcherUnhandledExceptionEventArgs e)
    {
        try
        {
            _mainWindow?.PrepareForExit();
        }
        catch
        {
            // Best effort during crash handling.
        }

        try
        {
            MessageBox.Show(
                "NetMode hit an unexpected error and will close.\n\n" + e.Exception.Message,
                "NetMode",
                MessageBoxButton.OK,
                MessageBoxImage.Error);
        }
        catch
        {
            // Never let the error dialog hide the cleanup above.
        }

        e.Handled = true;
        Shutdown(1);
    }

    private void OnDomainUnhandledException(object sender, UnhandledExceptionEventArgs e)
    {
        try
        {
            _mainWindow?.PrepareForExit();
        }
        catch
        {
            // Best effort during crash handling.
        }
    }
}

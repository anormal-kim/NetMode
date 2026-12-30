using System;
using System.Drawing;
using Forms = System.Windows.Forms;

namespace NetMode.Services;

/// <summary>
/// System tray icon and context menu (Open NetMode, Connect/Disconnect, Exit).
/// The Exit item always routes to the same full cleanup path as closing the window.
/// </summary>
public sealed class TrayService : IDisposable
{
    private readonly Forms.NotifyIcon _notifyIcon;
    private readonly Forms.ToolStripMenuItem _connectItem;
    private readonly Forms.ContextMenuStrip _menu;
    private bool _disposed;

    public event Action? OpenRequested;

    public event Action? ToggleConnectionRequested;

    public event Action? ExitRequested;

    public TrayService()
    {
        _menu = new Forms.ContextMenuStrip();

        var openItem = new Forms.ToolStripMenuItem("Open NetMode");
        openItem.Click += (_, _) => OpenRequested?.Invoke();

        _connectItem = new Forms.ToolStripMenuItem("Connect");
        _connectItem.Click += (_, _) => ToggleConnectionRequested?.Invoke();

        var exitItem = new Forms.ToolStripMenuItem("Exit");
        exitItem.Click += (_, _) => ExitRequested?.Invoke();

        _menu.Items.Add(openItem);
        _menu.Items.Add(_connectItem);
        _menu.Items.Add(new Forms.ToolStripSeparator());
        _menu.Items.Add(exitItem);

        _notifyIcon = new Forms.NotifyIcon
        {
            Icon = LoadAppIcon(),
            Text = "NetMode",
            Visible = true,
            ContextMenuStrip = _menu,
        };
        _notifyIcon.DoubleClick += (_, _) => OpenRequested?.Invoke();
    }

    public void SetState(bool connected, string modeName)
    {
        if (_disposed)
        {
            return;
        }

        try
        {
            _connectItem.Text = connected ? "Disconnect" : "Connect";
            string text = connected
                ? "NetMode - Connected (" + modeName + ")"
                : "NetMode - Not connected";
            _notifyIcon.Text = text.Length > 63 ? text[..63] : text;
        }
        catch
        {
            // Tray text updates are cosmetic.
        }
    }

    private static Icon LoadAppIcon()
    {
        try
        {
            var info = System.Windows.Application.GetResourceStream(
                new Uri("pack://application:,,,/Assets/NetMode.ico", UriKind.Absolute));
            if (info != null)
            {
                using var stream = info.Stream;
                return new Icon(stream, Forms.SystemInformation.SmallIconSize);
            }
        }
        catch
        {
            // Fall through to the executable icon.
        }

        try
        {
            string? exe = Environment.ProcessPath;
            if (!string.IsNullOrEmpty(exe))
            {
                Icon? extracted = Icon.ExtractAssociatedIcon(exe!);
                if (extracted != null)
                {
                    return extracted;
                }
            }
        }
        catch
        {
            // Fall through to the default icon.
        }

        return SystemIcons.Application;
    }

    public void Dispose()
    {
        if (_disposed)
        {
            return;
        }

        _disposed = true;
        try
        {
            _notifyIcon.Visible = false;
            _notifyIcon.Dispose();
            _menu.Dispose();
        }
        catch
        {
            // Best effort.
        }
    }
}

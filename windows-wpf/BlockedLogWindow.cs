using System;
using System.Collections.Generic;
using System.Globalization;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Threading;
using NetMode.Models;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// "Recent blocks" dialog (v0.5.6): shows the in-memory ring buffer of the last
/// 100 blocked queries from the running engine (GET /blocked-log) and lets the
/// user tap Allow on any row to add that domain to Allowed sites immediately
/// (no reconnect). Nothing is stored on disk.
/// </summary>
public sealed class BlockedLogWindow : Window
{
    private readonly Func<Task<CoreBlockedLog>> _fetch;
    private readonly Func<string, Task> _onAllow;
    private readonly List<string> _allowed;
    private readonly DispatcherTimer _timer;
    private readonly StackPanel _listPanel;
    private readonly TextBlock _subtitle;
    private readonly TextBlock _count;
    private bool _loading;
    private bool _closed;

    public BlockedLogWindow(IEnumerable<string> allowed, Func<Task<CoreBlockedLog>> fetch, Func<string, Task> onAllow)
    {
        _allowed = AdBlockAllowlist.Normalize(allowed);
        _fetch = fetch;
        _onAllow = onAllow;

        Title = Localization.T("Recent blocks");
        Width = 500;
        SizeToContent = SizeToContent.Height;
        MaxHeight = 740;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        ShowInTaskbar = false;
        Background = ThemeService.Resource("PopupBrush");
        Foreground = ThemeService.Resource("NavyInkBrush");

        var root = new StackPanel { Margin = new Thickness(24, 20, 24, 18) };
        root.Children.Add(new TextBlock
        {
            Text = Localization.T("Recent blocks"),
            FontSize = 20,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
        });
        _subtitle = new TextBlock
        {
            Text = Localization.T("Newest first · cleared when you disconnect"),
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 4, 0, 0),
        };
        root.Children.Add(_subtitle);

        _count = new TextBlock
        {
            FontSize = 12,
            Foreground = ThemeService.Resource("MutedBrush"),
            Margin = new Thickness(0, 10, 0, 0),
        };
        root.Children.Add(_count);

        _listPanel = new StackPanel { Margin = new Thickness(0, 6, 0, 0) };
        root.Children.Add(new ScrollViewer
        {
            MaxHeight = 340,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
            Content = _listPanel,
        });

        root.Children.Add(new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 10, 0, 0),
            Child = new TextBlock
            {
                Text = Localization.T("Kept in memory only · never written to disk"),
                FontSize = 12,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("MintNoteTextBrush"),
                TextWrapping = TextWrapping.Wrap,
            },
        });

        var doneButton = new Button
        {
            Content = Localization.T("Done"),
            MinWidth = 96,
            MinHeight = 40,
            HorizontalAlignment = HorizontalAlignment.Right,
            Margin = new Thickness(0, 12, 0, 0),
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        doneButton.Click += (_, _) => Close();
        root.Children.Add(doneButton);

        Content = root;

        _timer = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(1200) };
        _timer.Tick += async (_, _) => await RefreshAsync();
        Loaded += async (_, _) =>
        {
            await RefreshAsync();
            _timer.Start();
        };
        Closed += (_, _) =>
        {
            _closed = true;
            _timer.Stop();
        };
    }

    private async Task RefreshAsync()
    {
        if (_closed || _loading)
        {
            return;
        }

        _loading = true;
        try
        {
            CoreBlockedLog log = await _fetch();
            if (_closed)
            {
                return;
            }

            _subtitle.Text = log.Ok
                ? Localization.T("Newest first · cleared when you disconnect")
                : Localization.T("Not connected — connect to see blocked domains");
            _count.Text = Localization.F("{0} of the last {1} blocks shown", log.Entries.Length, log.Capacity);
            _listPanel.Children.Clear();

            if (log.Entries.Length == 0)
            {
                _listPanel.Children.Add(new TextBlock
                {
                    Text = Localization.T("Nothing blocked yet"),
                    FontSize = 13.5,
                    Foreground = ThemeService.Resource("MutedBrush"),
                    HorizontalAlignment = HorizontalAlignment.Center,
                    Margin = new Thickness(0, 16, 0, 16),
                });
                return;
            }

            foreach (CoreBlockedEntry entry in log.Entries)
            {
                _listPanel.Children.Add(BuildRow(entry));
            }
        }
        catch
        {
            // A refresh must never break the dialog.
        }
        finally
        {
            _loading = false;
        }
    }

    private Border BuildRow(CoreBlockedEntry entry)
    {
        var grid = new Grid();
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

        var texts = new StackPanel { VerticalAlignment = VerticalAlignment.Center };
        texts.Children.Add(new TextBlock
        {
            Text = entry.Domain,
            FontSize = 14,
            FontWeight = FontWeights.SemiBold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            TextTrimming = TextTrimming.CharacterEllipsis,
        });

        string category = entry.Category switch
        {
            "ads" => Localization.T("Ads"),
            "tracking" => Localization.T("Tracking"),
            "malware" => Localization.T("Malware & Scam"),
            "custom" => Localization.T("My Blocklist"),
            _ => entry.Category,
        };
        string detail = !string.IsNullOrEmpty(entry.CnameTarget) && entry.Source == "cname"
            ? Localization.F("{0} · via CNAME → {1}", category, entry.CnameTarget)
            : category;
        if (entry.TimeMs > 0)
        {
            string time = DateTimeOffset.FromUnixTimeMilliseconds(entry.TimeMs).LocalDateTime.ToString("HH:mm:ss", CultureInfo.InvariantCulture);
            detail += " · " + time;
        }
        texts.Children.Add(new TextBlock
        {
            Text = detail,
            FontSize = 11.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
        });
        Grid.SetColumn(texts, 0);
        grid.Children.Add(texts);

        bool allowed = false;
        foreach (string a in _allowed)
        {
            if (AdBlockAllowlist.Covers(a, entry.Domain))
            {
                allowed = true;
                break;
            }
        }

        var allow = new Button
        {
            Content = Localization.T(allowed ? "Allowed" : "Allow"),
            MinWidth = 72,
            MinHeight = 34,
            IsEnabled = !allowed,
            Style = Application.Current.TryFindResource(allowed ? "SecondaryButtonStyle" : "PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
            Margin = new Thickness(8, 0, 0, 0),
        };
        allow.Click += async (_, _) =>
        {
            await _onAllow(entry.Domain);
            if (!_allowed.Contains(entry.Domain))
            {
                _allowed.Add(entry.Domain);
            }
            await RefreshAsync();
        };
        Grid.SetColumn(allow, 1);
        grid.Children.Add(allow);

        return new Border
        {
            Background = ThemeService.Resource("SubtleBgBrush"),
            CornerRadius = new CornerRadius(12),
            Padding = new Thickness(12, 6, 8, 6),
            Margin = new Thickness(0, 0, 0, 8),
            Child = grid,
        };
    }
}

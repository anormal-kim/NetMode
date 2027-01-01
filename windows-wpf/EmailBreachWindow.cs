using System;
using System.Diagnostics;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Documents;
using System.Windows.Media;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// "Email breach check" dialog (v0.5.7): looks up an email address with the
/// LeakCheck Public API (https://leakcheck.io). The Go core trims,
/// lower-cases and SHA-256 hashes the address on this device; only the hash
/// is sent, and the address and its hash are never stored or logged. The
/// dialog always shows the clickable "Powered by LeakCheck" attribution link
/// required by the LeakCheck Public API terms.
/// </summary>
public sealed class EmailBreachWindow : Window
{
    private const string AttributionUrl = "https://leakcheck.io";
    private const int MaxSourcesShown = 50;

    private readonly Func<string, Task<CoreBreachResult>> _check;
    private readonly NetSendService? _netSend;
    private readonly TextBox _emailBox;
    private readonly Button _checkButton;
    private readonly TextBlock _status;
    private readonly ScrollViewer _resultScroll;
    private readonly StackPanel _resultPanel;
    private readonly Grid _inputRow;
    private readonly Grid _registeredRow;
    private readonly TextBlock _registeredEmailText;
    private readonly Button _manualCheckButton;
    private readonly CheckBox _watchSwitch;
    private readonly TextBlock _watchStatus;
    private readonly Border _watchAlertBox;
    private readonly TextBlock _watchAlertText;
    private readonly Border _watchCard;
    private bool _busy;
    private bool _closed;
    private bool _watchBusy;
    private bool _updatingWatch;
    private bool _registered;
    private string _registeredEmail = string.Empty;
    private bool _pendingEnabled;

    public EmailBreachWindow(Func<string, Task<CoreBreachResult>> check, NetSendService? netSend = null)
    {
        _check = check;
        _netSend = netSend;

        Title = Localization.T("Email breach check");
        Width = 500;
        SizeToContent = SizeToContent.Height;
        MaxHeight = 760;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        ShowInTaskbar = false;
        Background = ThemeService.Resource("PopupBrush");
        Foreground = ThemeService.Resource("NavyInkBrush");

        var root = new StackPanel { Margin = new Thickness(24, 20, 24, 18) };

        root.Children.Add(new TextBlock
        {
            Text = Localization.T("Email breach check"),
            FontSize = 20,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
        });
        root.Children.Add(new TextBlock
        {
            Text = Localization.T("See whether this email address appears in known data breaches."),
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 4, 0, 0),
        });

        // Email input row: [등록] saves the email for daily monitoring. Once
        // registered, this row is replaced in place by the registered email
        // text and a red [해제] button.
        _inputRow = new Grid { Margin = new Thickness(0, 12, 0, 0) };
        _inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        _inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

        _emailBox = new TextBox
        {
            Style = Application.Current.TryFindResource("InputBoxStyle") as Style,
            MinHeight = 42,
            VerticalContentAlignment = VerticalAlignment.Center,
            ToolTip = "you@example.com",
            FontSize = 14,
        };
        _emailBox.KeyDown += (_, e) =>
        {
            if (e.Key == System.Windows.Input.Key.Enter)
            {
                e.Handled = true;
                _ = RegisterWatchAsync();
            }
        };
        Grid.SetColumn(_emailBox, 0);
        _inputRow.Children.Add(_emailBox);

        _checkButton = new Button
        {
            Content = Localization.T("Register"),
            MinWidth = 84,
            MinHeight = 42,
            Margin = new Thickness(8, 0, 0, 0),
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        _checkButton.Click += (_, _) => _ = RegisterWatchAsync();
        Grid.SetColumn(_checkButton, 1);
        _inputRow.Children.Add(_checkButton);
        root.Children.Add(_inputRow);

        // Registered email display + red [해제] button (replaces the input row).
        _registeredRow = new Grid { Margin = new Thickness(0, 12, 0, 0), Visibility = Visibility.Collapsed };
        _registeredRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        _registeredRow.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        _registeredEmailText = new TextBlock
        {
            FontSize = 14.5,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            VerticalAlignment = VerticalAlignment.Center,
            TextTrimming = TextTrimming.CharacterEllipsis,
            Margin = new Thickness(0, 0, 8, 0),
        };
        Grid.SetColumn(_registeredEmailText, 0);
        _registeredRow.Children.Add(_registeredEmailText);
        var removeButton = new Button
        {
            Content = Localization.T("Remove"),
            MinWidth = 72,
            MinHeight = 40,
            Foreground = ThemeService.Resource("ErrorBrush"),
            BorderBrush = ThemeService.Resource("ErrorBrush"),
            Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        removeButton.Click += (_, _) => _ = RemoveWatchAsync();
        Grid.SetColumn(removeButton, 1);
        _registeredRow.Children.Add(removeButton);
        root.Children.Add(_registeredRow);

        _manualCheckButton = new Button
        {
            Content = Localization.T("Check now"),
            MinHeight = 36,
            Margin = new Thickness(0, 8, 0, 0),
            Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        _manualCheckButton.Click += (_, _) => _ = RunCheckAsync();
        root.Children.Add(_manualCheckButton);

        // Daily automatic alert card (#13)
        _watchSwitch = new CheckBox
        {
            Style = Application.Current.TryFindResource("ToggleSwitchStyle") as Style,
            VerticalAlignment = VerticalAlignment.Center,
            FocusVisualStyle = null,
        };
        _watchSwitch.Click += (_, _) => _ = ToggleWatchAsync(_watchSwitch.IsChecked == true);
        var watchHeader = new Grid();
        watchHeader.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        watchHeader.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
        watchHeader.Children.Add(new TextBlock
        {
            Text = Localization.T("Daily automatic alert"),
            FontSize = 14,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            VerticalAlignment = VerticalAlignment.Center,
        });
        Grid.SetColumn(_watchSwitch, 1);
        watchHeader.Children.Add(_watchSwitch);

        _watchStatus = new TextBlock
        {
            FontSize = 12,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 6, 0, 0),
        };
        _watchAlertText = new TextBlock
        {
            FontSize = 12.5,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("ErrorBrush"),
            TextWrapping = TextWrapping.Wrap,
        };
        _watchAlertBox = new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(12),
            Padding = new Thickness(10, 8, 10, 8),
            Margin = new Thickness(0, 8, 0, 0),
            Visibility = Visibility.Collapsed,
            Cursor = System.Windows.Input.Cursors.Hand,
            Child = _watchAlertText,
        };
        _watchAlertBox.MouseLeftButtonUp += (_, _) => _ = AckWatchAsync();

        var watchStack = new StackPanel();
        watchStack.Children.Add(watchHeader);
        watchStack.Children.Add(_watchStatus);
        watchStack.Children.Add(_watchAlertBox);
        watchStack.Children.Add(new TextBlock
        {
            Text = Localization.T("Checks once every 24 hours and alerts only when new breaches appear. Only a SHA-256 hash is sent to LeakCheck."),
            FontSize = 11.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 6, 0, 0),
        });
        _watchCard = new Border
        {
            Background = ThemeService.Resource("CardBrush"),
            BorderBrush = ThemeService.Resource("CardBorderBrush"),
            BorderThickness = new Thickness(1),
            CornerRadius = new CornerRadius(16),
            Padding = new Thickness(14, 12, 14, 12),
            Margin = new Thickness(0, 10, 0, 0),
            Child = watchStack,
            Visibility = _netSend == null ? Visibility.Collapsed : Visibility.Visible,
        };
        root.Children.Add(_watchCard);

        // Privacy note (always visible, before any lookup)
        root.Children.Add(new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 10, 0, 0),
            Child = new TextBlock
            {
                Text = Localization.T("Your email is hashed locally (SHA-256) before lookup and is never sent in plain text or saved."),
                FontSize = 12,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("MintNoteTextBrush"),
                TextWrapping = TextWrapping.Wrap,
            },
        });

        _status = new TextBlock
        {
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 10, 0, 0),
            Visibility = Visibility.Collapsed,
        };
        root.Children.Add(_status);

        _resultPanel = new StackPanel();
        _resultScroll = new ScrollViewer
        {
            MaxHeight = 300,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
            Content = _resultPanel,
            Margin = new Thickness(0, 8, 0, 0),
            Visibility = Visibility.Collapsed,
        };
        root.Children.Add(_resultScroll);

        // Mandatory visible, clickable attribution link (LeakCheck Public API terms).
        var link = new Hyperlink(new Run(Localization.T("Powered by LeakCheck")))
        {
            Foreground = ThemeService.Resource("LinkBrush"),
            TextDecorations = TextDecorations.Underline,
            FontWeight = FontWeights.Bold,
        };
        link.Click += (_, _) => OpenAttribution();
        root.Children.Add(new TextBlock
        {
            Inlines = { link },
            FontSize = 13,
            HorizontalAlignment = HorizontalAlignment.Center,
            Margin = new Thickness(0, 12, 0, 0),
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
        Closed += (_, _) => _closed = true;
        Loaded += (_, _) =>
        {
            _emailBox.Focus();
            _ = RefreshWatchAsync();
        };
    }

    private void OpenAttribution()
    {
        try
        {
            Process.Start(new ProcessStartInfo(AttributionUrl) { UseShellExecute = true });
        }
        catch
        {
            // No default browser available; the link stays visible regardless.
        }
    }

    private async Task RunCheckAsync()
    {
        if (_busy)
        {
            return;
        }
        _busy = true;
        _checkButton.IsEnabled = false;
        _status.Visibility = Visibility.Visible;
        _status.Foreground = ThemeService.Resource("MutedBrush");
        _status.Text = Localization.T("Checking LeakCheck…");
        _resultScroll.Visibility = Visibility.Collapsed;
        _resultPanel.Children.Clear();
        string email = _registered ? _registeredEmail : _emailBox.Text;
        try
        {
            CoreBreachResult result = await _check(email);
            if (_closed)
            {
                return;
            }
            Render(result);
        }
        catch
        {
            if (!_closed)
            {
                Render(new CoreBreachResult(false, false, 0, Array.Empty<string>(), Array.Empty<CoreBreachSource>(), "network", string.Empty));
            }
        }
        finally
        {
            _busy = false;
            if (!_closed)
            {
                _checkButton.IsEnabled = true;
            }
        }
    }

    private static string ErrorMessage(string code) => code switch
    {
        "invalid_email" => Localization.T("Enter a valid email address."),
        "rate_limited" => Localization.T("Too many requests. Wait a moment and try again."),
        "network" => Localization.T("Could not reach LeakCheck. Check your connection and try again."),
        "timeout" => Localization.T("The request to LeakCheck timed out. Try again."),
        "server" => Localization.T("LeakCheck is having trouble right now. Try again later."),
        _ => Localization.T("LeakCheck returned an unexpected response."),
    };

    private void Render(CoreBreachResult result)
    {
        _resultPanel.Children.Clear();
        if (!result.Ok)
        {
            _status.Visibility = Visibility.Visible;
            _status.Foreground = ThemeService.Resource("ErrorBrush");
            _status.Text = ErrorMessage(result.Error);
            _resultScroll.Visibility = Visibility.Collapsed;
            return;
        }

        _status.Visibility = Visibility.Collapsed;
        _resultScroll.Visibility = Visibility.Visible;

        if (result.Clean || (result.Found <= 0 && result.Sources.Length == 0))
        {
            _resultPanel.Children.Add(new Border
            {
                Background = ThemeService.Resource("MintNoteBrush"),
                CornerRadius = new CornerRadius(14),
                Padding = new Thickness(12, 10, 12, 10),
                Child = new TextBlock
                {
                    Text = Localization.T("No breaches found"),
                    FontSize = 15,
                    FontWeight = FontWeights.Bold,
                    Foreground = ThemeService.Resource("MintNoteTextBrush"),
                },
            });
            _resultPanel.Children.Add(new TextBlock
            {
                Text = Localization.T("This email address was not found in the LeakCheck breach dataset."),
                FontSize = 12.5,
                Foreground = ThemeService.Resource("MutedBrush"),
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 8, 0, 0),
            });
            return;
        }

        _resultPanel.Children.Add(new TextBlock
        {
            Text = Localization.F("{0} breaches found", result.Found),
            FontSize = 16,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("ErrorBrush"),
        });

        if (result.Fields.Length > 0)
        {
            _resultPanel.Children.Add(new TextBlock
            {
                Text = Localization.T("Exposed data"),
                FontSize = 12.5,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("SlateBrush"),
                Margin = new Thickness(0, 12, 0, 0),
            });
            _resultPanel.Children.Add(new TextBlock
            {
                Text = string.Join(", ", result.Fields),
                FontSize = 13,
                Foreground = ThemeService.Resource("NavyInkBrush"),
                TextWrapping = TextWrapping.Wrap,
                Margin = new Thickness(0, 4, 0, 0),
            });
        }

        if (result.Sources.Length > 0)
        {
            _resultPanel.Children.Add(new TextBlock
            {
                Text = Localization.T("Breached sites"),
                FontSize = 12.5,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("SlateBrush"),
                Margin = new Thickness(0, 12, 0, 0),
            });
            int shown = Math.Min(result.Sources.Length, MaxSourcesShown);
            for (int i = 0; i < shown; i++)
            {
                CoreBreachSource source = result.Sources[i];
                string label = string.IsNullOrEmpty(source.Date) ? source.Name : source.Name + " · " + source.Date;
                _resultPanel.Children.Add(new TextBlock
                {
                    Text = label,
                    FontSize = 13,
                    Foreground = ThemeService.Resource("NavyInkBrush"),
                    TextWrapping = TextWrapping.Wrap,
                    Margin = new Thickness(0, 5, 0, 0),
                });
            }
            if (result.Sources.Length > shown)
            {
                _resultPanel.Children.Add(new TextBlock
                {
                    Text = Localization.F("Showing the first {0} of {1} sources", shown, result.Sources.Length),
                    FontSize = 12,
                    Foreground = ThemeService.Resource("MutedBrush"),
                    Margin = new Thickness(0, 8, 0, 0),
                });
            }
        }
    }
    // ------------------------------------------------------------------
    // Daily automatic breach watch (#13)
    // ------------------------------------------------------------------

    private async Task RefreshWatchAsync()
    {
        if (_netSend == null || _closed)
        {
            return;
        }
        try
        {
            if (!await _netSend.EnsureStartedAsync())
            {
                return;
            }
            BreachWatchStatus? status = await _netSend.GetBreachWatchAsync();
            if (status != null && !_closed)
            {
                ApplyWatch(status);
            }
        }
        catch
        {
            // Ignore.
        }
    }

    private void ApplyWatch(BreachWatchStatus status)
    {
        _registered = status.Registered && !string.IsNullOrWhiteSpace(status.Email);
        _registeredEmail = _registered ? status.Email : string.Empty;
        _pendingEnabled = status.Enabled;
        _updatingWatch = true;
        _watchSwitch.IsChecked = _registered ? status.Enabled : _pendingEnabled;
        _updatingWatch = false;
        _inputRow.Visibility = _registered ? Visibility.Collapsed : Visibility.Visible;
        _registeredRow.Visibility = _registered ? Visibility.Visible : Visibility.Collapsed;
        _registeredEmailText.Text = _registeredEmail;
        if (!_registered)
        {
            _watchAlertBox.Visibility = Visibility.Collapsed;
            _watchStatus.Text = Localization.T(_pendingEnabled ? "Type an email and tap Register to monitor it daily." : "Checks once every 24 hours and alerts only when new breaches appear. Only a SHA-256 hash is sent to LeakCheck.");
            return;
        }
        string checkedText = status.LastChecked > 0
            ? Localization.F("Last checked: {0} · {1} breaches", FormatWatchTime(status.LastChecked), status.LastFound)
            : Localization.T("Not checked yet");
        string nextText = status.Enabled && status.NextCheckAt > 0
            ? " · " + Localization.F("Next check: {0}", FormatWatchTime(status.NextCheckAt))
            : string.Empty;
        _watchStatus.Text = checkedText + nextText;
        BreachWatchAlert? alert = status.Alert;
        if (alert != null)
        {
            _watchAlertText.Text = Localization.T("New breach found") + "\n" +
                Localization.F("{0}: {1} → {2} breaches (+{3})", _registeredEmail, alert.Previous, alert.Found, alert.NewCount) +
                "\n" + Localization.T("Dismiss");
            _watchAlertBox.Visibility = Visibility.Visible;
        }
        else
        {
            _watchAlertBox.Visibility = Visibility.Collapsed;
        }
    }

    private static string FormatWatchTime(long millis)
    {
        try
        {
            return DateTimeOffset.FromUnixTimeMilliseconds(millis).ToLocalTime().ToString("yyyy-MM-dd HH:mm");
        }
        catch
        {
            return "-";
        }
    }

    private async Task RegisterWatchAsync()
    {
        if (_netSend == null || _watchBusy || _busy)
        {
            return;
        }
        string email = _emailBox.Text?.Trim() ?? string.Empty;
        if (email.Length == 0)
        {
            _status.Visibility = Visibility.Visible;
            _status.Foreground = ThemeService.Resource("ErrorBrush");
            _status.Text = Localization.T("Enter an email address first.");
            return;
        }
        _watchBusy = true;
        try
        {
            if (!await _netSend.EnsureStartedAsync())
            {
                return;
            }
            bool enabled = _pendingEnabled || _watchSwitch.IsChecked == true;
            BreachWatchStatus? status = await _netSend.RegisterBreachWatchAsync(email, enabled);
            if (_closed)
            {
                return;
            }
            if (status != null && status.Registered && !string.IsNullOrWhiteSpace(status.Email))
            {
                _emailBox.Text = string.Empty;
                _status.Visibility = Visibility.Collapsed;
                ApplyWatch(status);
            }
            else
            {
                _status.Visibility = Visibility.Visible;
                _status.Foreground = ThemeService.Resource("ErrorBrush");
                _status.Text = Localization.T("Enter a valid email address.");
            }
        }
        catch
        {
            // Ignore.
        }
        finally
        {
            _watchBusy = false;
        }
    }

    private async Task ToggleWatchAsync(bool enabled)
    {
        if (_netSend == null || _updatingWatch)
        {
            return;
        }
        if (!_registered)
        {
            _pendingEnabled = enabled;
            _watchStatus.Text = Localization.T(enabled ? "Type an email and tap Register to monitor it daily." : "Checks once every 24 hours and alerts only when new breaches appear. Only a SHA-256 hash is sent to LeakCheck.");
            return;
        }
        try
        {
            BreachWatchStatus? status = await _netSend.SetBreachWatchEnabledAsync(enabled);
            if (status != null && !_closed)
            {
                ApplyWatch(status);
            }
        }
        catch
        {
            // Ignore.
        }
    }

    private async Task RemoveWatchAsync()
    {
        if (_netSend == null)
        {
            return;
        }
        try
        {
            BreachWatchStatus? status = await _netSend.RemoveBreachWatchAsync();
            if (!_closed && status != null)
            {
                _emailBox.Text = string.Empty;
                _pendingEnabled = false;
                ApplyWatch(status);
            }
        }
        catch
        {
            // Ignore.
        }
    }

    private async Task AckWatchAsync()
    {
        if (_netSend == null)
        {
            return;
        }
        try
        {
            BreachWatchStatus? status = await _netSend.AckBreachWatchAsync();
            if (!_closed && status != null)
            {
                ApplyWatch(status);
            }
        }
        catch
        {
            // Ignore.
        }
    }

}

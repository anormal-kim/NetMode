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
    private readonly TextBox _emailBox;
    private readonly Button _checkButton;
    private readonly TextBlock _status;
    private readonly ScrollViewer _resultScroll;
    private readonly StackPanel _resultPanel;
    private bool _busy;
    private bool _closed;

    public EmailBreachWindow(Func<string, Task<CoreBreachResult>> check)
    {
        _check = check;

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

        // Email input + Check button
        var inputRow = new Grid { Margin = new Thickness(0, 12, 0, 0) };
        inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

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
                _ = RunCheckAsync();
            }
        };
        Grid.SetColumn(_emailBox, 0);
        inputRow.Children.Add(_emailBox);

        _checkButton = new Button
        {
            Content = Localization.T("Check"),
            MinWidth = 84,
            MinHeight = 42,
            Margin = new Thickness(8, 0, 0, 0),
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        _checkButton.Click += (_, _) => _ = RunCheckAsync();
        Grid.SetColumn(_checkButton, 1);
        inputRow.Children.Add(_checkButton);
        root.Children.Add(inputRow);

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
        Loaded += (_, _) => _emailBox.Focus();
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
        string email = _emailBox.Text;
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
}

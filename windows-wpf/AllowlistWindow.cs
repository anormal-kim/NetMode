using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using NetMode.Models;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// "Allowed sites" (ad-block exceptions) dialog. Every add or remove is saved
/// to config.json and pushed straight into the running Go engine through its
/// loopback control endpoint, so the change applies to the live connection
/// without reconnecting. Allowing example.com also allows sub.example.com.
/// </summary>
public sealed class AllowlistWindow : Window
{
    private readonly List<string> _domains;
    private readonly Func<List<string>, Task> _onApply;
    private readonly bool _isBlocklist;
    private readonly TextBox _input;
    private readonly TextBlock _error;
    private readonly TextBlock _count;
    private readonly StackPanel _listPanel;

    public AllowlistWindow(IEnumerable<string> initial, Func<List<string>, Task> onApply, bool isBlocklist = false)
    {
        _domains = AdBlockAllowlist.Normalize(initial);
        _onApply = onApply;
        _isBlocklist = isBlocklist;

        Title = Localization.T(_isBlocklist ? "My Blocklist" : "Allowed sites");
        Width = 470;
        SizeToContent = SizeToContent.Height;
        MaxHeight = 720;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        ShowInTaskbar = false;
        Background = ThemeService.Resource("PopupBrush");
        Foreground = ThemeService.Resource("NavyInkBrush");

        var root = new StackPanel { Margin = new Thickness(24, 20, 24, 18) };

        root.Children.Add(new TextBlock
        {
            Text = Localization.T(_isBlocklist ? "My Blocklist" : "Allowed sites"),
            FontSize = 20,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
        });
        root.Children.Add(new TextBlock
        {
            Text = Localization.T(_isBlocklist
                ? "These domains are always blocked. Subdomains like sub.example.com are blocked too."
                : "These domains skip ad blocking. Subdomains like sub.example.com are allowed too."),
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 4, 0, 0),
        });

        var inputRow = new Grid { Margin = new Thickness(0, 12, 0, 0) };
        inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        inputRow.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

        _input = new TextBox
        {
            Style = Application.Current.TryFindResource("InputBoxStyle") as Style,
            MinHeight = 42,
            VerticalContentAlignment = VerticalAlignment.Center,
            ToolTip = Localization.T("example.com"),
        };
        _input.KeyDown += (_, e) =>
        {
            if (e.Key == System.Windows.Input.Key.Enter)
            {
                e.Handled = true;
                AddFromInput();
            }
        };
        Grid.SetColumn(_input, 0);
        inputRow.Children.Add(_input);

        var addButton = new Button
        {
            Content = Localization.T(_isBlocklist ? "Block" : "Allow"),
            MinWidth = 84,
            MinHeight = 42,
            Margin = new Thickness(8, 0, 0, 0),
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        addButton.Click += (_, _) => AddFromInput();
        Grid.SetColumn(addButton, 1);
        inputRow.Children.Add(addButton);
        root.Children.Add(inputRow);

        _error = new TextBlock
        {
            FontSize = 12,
            Foreground = ThemeService.Resource("ErrorBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 6, 0, 0),
            Visibility = Visibility.Collapsed,
        };
        root.Children.Add(_error);

        _count = new TextBlock
        {
            FontSize = 12,
            Foreground = ThemeService.Resource("MutedBrush"),
            Margin = new Thickness(0, 8, 0, 0),
        };
        root.Children.Add(_count);

        _listPanel = new StackPanel { Margin = new Thickness(0, 6, 0, 0) };
        var scroll = new ScrollViewer
        {
            MaxHeight = 240,
            VerticalScrollBarVisibility = ScrollBarVisibility.Auto,
            Content = _listPanel,
        };
        root.Children.Add(scroll);

        var note = new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 10, 0, 0),
            Child = new TextBlock
            {
                Text = Localization.T("Applied right away · no reconnect needed"),
                FontSize = 12,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("MintNoteTextBrush"),
                TextWrapping = TextWrapping.Wrap,
            },
        };
        root.Children.Add(note);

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
        Loaded += (_, _) => Rebuild();
    }

    private async void AddFromInput()
    {
        string raw = _input.Text ?? string.Empty;
        if (AdBlockAllowlist.NormalizeDomain(raw) == null)
        {
            ShowError("Enter a domain like example.com");
            return;
        }

        if (!AdBlockAllowlist.TryAdd(_domains, raw))
        {
            ShowError(_isBlocklist ? "Already blocked" : "Already allowed");
            _input.Text = string.Empty;
            Rebuild();
            return;
        }

        _input.Text = string.Empty;
        HideError();
        Rebuild();
        await ApplyAsync();
    }

    private async void RemoveDomain(string domain)
    {
        if (!_domains.Remove(domain))
        {
            return;
        }

        HideError();
        Rebuild();
        await ApplyAsync();
    }

    private async Task ApplyAsync()
    {
        try
        {
            await _onApply(new List<string>(_domains));
        }
        catch
        {
            // Saving/applying must never close the dialog or crash the app.
        }
    }

    private void ShowError(string key)
    {
        _error.Text = Localization.T(key);
        _error.Visibility = Visibility.Visible;
    }

    private void HideError()
    {
        _error.Visibility = Visibility.Collapsed;
    }

    private void Rebuild()
    {
        _count.Text = Localization.F(_isBlocklist ? "{0} blocked" : "{0} allowed", _domains.Count);
        _listPanel.Children.Clear();

        if (_domains.Count == 0)
        {
            _listPanel.Children.Add(new TextBlock
            {
                Text = Localization.T(_isBlocklist ? "No custom blocks yet" : "No allowed sites yet"),
                FontSize = 13.5,
                Foreground = ThemeService.Resource("MutedBrush"),
                HorizontalAlignment = HorizontalAlignment.Center,
                Margin = new Thickness(0, 16, 0, 16),
            });
            return;
        }

        foreach (string domain in _domains)
        {
            var grid = new Grid();
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
            grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

            var name = new TextBlock
            {
                Text = domain,
                FontSize = 14,
                FontWeight = FontWeights.SemiBold,
                Foreground = ThemeService.Resource("NavyInkBrush"),
                VerticalAlignment = VerticalAlignment.Center,
                TextTrimming = TextTrimming.CharacterEllipsis,
            };
            Grid.SetColumn(name, 0);
            grid.Children.Add(name);

            var remove = new Button
            {
                Content = "✕",
                MinWidth = 36,
                MinHeight = 32,
                ToolTip = Localization.T("Remove"),
                Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
                FocusVisualStyle = null,
                Margin = new Thickness(8, 0, 0, 0),
            };
            remove.Click += (_, _) => RemoveDomain(domain);
            Grid.SetColumn(remove, 1);
            grid.Children.Add(remove);

            _listPanel.Children.Add(new Border
            {
                Background = ThemeService.Resource("SubtleBgBrush"),
                CornerRadius = new CornerRadius(12),
                Padding = new Thickness(12, 6, 8, 6),
                Margin = new Thickness(0, 0, 0, 8),
                Child = grid,
            });
        }
    }
}

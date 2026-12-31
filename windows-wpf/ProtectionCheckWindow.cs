using System;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// Result dialog for the one-tap protection self-check: score out of 100,
/// pass / warn / fail badges per item, an honest one-line note about DNS ad
/// blocking, and Close / Re-check buttons.
/// </summary>
public sealed class ProtectionCheckWindow : Window
{
    private readonly Func<ProtectionCheckInput> _inputProvider;
    private readonly TextBlock _scoreText;
    private readonly StackPanel _itemsPanel;
    private readonly Button _recheckButton;
    private int _generation;

    public ProtectionCheckWindow(Func<ProtectionCheckInput> inputProvider)
    {
        _inputProvider = inputProvider;
        Title = Localization.T("Protection check");
        Width = 470;
        SizeToContent = SizeToContent.Height;
        MaxHeight = 720;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        ShowInTaskbar = false;
        Background = ThemeService.Resource("PopupBrush");
        Foreground = ThemeService.Resource("NavyInkBrush");

        var root = new StackPanel { Margin = new Thickness(24, 20, 24, 18) };

        _scoreText = new TextBlock
        {
            Text = Localization.T("Checking…"),
            FontSize = 32,
            FontWeight = FontWeights.ExtraBold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            HorizontalAlignment = HorizontalAlignment.Center,
            TextAlignment = TextAlignment.Center,
        };
        root.Children.Add(_scoreText);

        var note = new TextBlock
        {
            Text = Localization.T("DNS blocking blocks separate ad/tracker domains, not same-domain/first-party page overlays."),
            FontSize = 11.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            TextAlignment = TextAlignment.Center,
            Margin = new Thickness(0, 6, 0, 12),
        };
        root.Children.Add(note);

        _itemsPanel = new StackPanel();
        root.Children.Add(_itemsPanel);

        var buttons = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            HorizontalAlignment = HorizontalAlignment.Right,
            Margin = new Thickness(0, 16, 0, 0),
        };

        _recheckButton = new Button
        {
            Content = Localization.T("Re-check"),
            MinWidth = 104,
            MinHeight = 40,
            Margin = new Thickness(0, 0, 10, 0),
            Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        _recheckButton.Click += async (_, _) => await RunCheckAsync();
        buttons.Children.Add(_recheckButton);

        var closeButton = new Button
        {
            Content = Localization.T("Close"),
            MinWidth = 96,
            MinHeight = 40,
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        closeButton.Click += (_, _) => Close();
        buttons.Children.Add(closeButton);

        root.Children.Add(buttons);
        Content = root;
        Loaded += async (_, _) => await RunCheckAsync();
    }

    private async Task RunCheckAsync()
    {
        int generation = ++_generation;
        _recheckButton.IsEnabled = false;
        _scoreText.Text = Localization.T("Checking…");
        _scoreText.Foreground = ThemeService.Resource("NavyInkBrush");
        _itemsPanel.Children.Clear();

        ProtectionCheckInput input = _inputProvider();
        ProtectionReport? report = null;
        try
        {
            report = await Task.Run(() =>
            {
                bool? probe = ProtectionCheckService.ProbeEmbeddedAdBlock();
                bool embeddedHit = probe ?? (input.CoreStatus?.AdBlockProbe ?? false);
                return ProtectionCheckService.Evaluate(input, embeddedHit);
            });
        }
        catch
        {
            report = null;
        }

        if (generation != _generation || !IsLoaded)
        {
            return;
        }

        _recheckButton.IsEnabled = true;
        if (report != null)
        {
            Render(report);
        }
    }

    private void Render(ProtectionReport report)
    {
        _scoreText.Text = report.Score + " / " + report.MaxScore;
        string scoreBrushKey = report.Score >= 90
            ? "SuccessBrush"
            : report.Score >= 50
                ? "WarnBrush"
                : "ErrorBrush";
        _scoreText.Foreground = ThemeService.Resource(scoreBrushKey);

        _itemsPanel.Children.Clear();
        foreach (ProtectionItem item in report.Items)
        {
            _itemsPanel.Children.Add(BuildItemView(item));
        }
    }

    private static Border BuildItemView(ProtectionItem item)
    {
        (string badgeText, string badgeBrushKey) = item.Status switch
        {
            ProtectionStatus.Pass => (Localization.T("PASS"), "SuccessBrush"),
            ProtectionStatus.Warn => (Localization.T("WARN"), "WarnBrush"),
            _ => (Localization.T("FAIL"), "ErrorBrush"),
        };

        var grid = new Grid();
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
        grid.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });

        var title = new TextBlock
        {
            Text = item.Title + "  ·  " + item.Points + "/" + item.MaxPoints,
            FontSize = 14.5,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            VerticalAlignment = VerticalAlignment.Center,
            TextWrapping = TextWrapping.Wrap,
        };
        Grid.SetColumn(title, 0);
        grid.Children.Add(title);

        var badge = new TextBlock
        {
            Text = badgeText,
            FontSize = 12,
            FontWeight = FontWeights.ExtraBold,
            Foreground = ThemeService.Resource(badgeBrushKey),
            VerticalAlignment = VerticalAlignment.Center,
            Margin = new Thickness(10, 0, 0, 0),
        };
        Grid.SetColumn(badge, 1);
        grid.Children.Add(badge);

        var stack = new StackPanel();
        stack.Children.Add(grid);
        stack.Children.Add(new TextBlock
        {
            Text = item.Detail,
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 3, 0, 0),
        });

        return new Border
        {
            Background = ThemeService.Resource("SubtleBgBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 0, 0, 8),
            Child = stack,
        };
    }
}

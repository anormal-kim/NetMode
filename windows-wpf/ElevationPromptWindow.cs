using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// Friendly in-app prompt shown once per session when NetMode is not running
/// with Administrator permission and the full-device tunnel is enabled.
/// "Browser only" keeps NetMode open in the system HTTP proxy mode; "Allow
/// (full protection)" restarts NetMode through the Windows UAC prompt. Matches
/// the look of UpdatePromptWindow.
/// </summary>
public sealed class ElevationPromptWindow : Window
{
    public const string TitleText = "Administrator Permission";

    public const string BodyText =
        "NET. Mode needs Administrator permission to protect your entire internet connection "
        + "(all apps, games, and UDP).";

    public const string BrowserOnlyLabel = "Browser only";

    public const string AllowLabel = "Allow (full protection)";

    public bool AllowElevation { get; private set; }

    public ElevationPromptWindow()
    {
        Title = Localization.T(TitleText);
        Width = 440;
        SizeToContent = SizeToContent.Height;
        ResizeMode = ResizeMode.NoResize;
        WindowStartupLocation = WindowStartupLocation.CenterOwner;
        ShowInTaskbar = false;
        Background = ThemeService.Resource("PopupBrush");
        Foreground = ThemeService.Resource("NavyInkBrush");

        var grid = new Grid { Margin = new Thickness(24, 22, 24, 20) };
        grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        grid.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });

        var heading = new TextBlock
        {
            Text = Localization.T(TitleText),
            FontSize = 19,
            FontWeight = FontWeights.ExtraBold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            TextWrapping = TextWrapping.Wrap,
        };
        Grid.SetRow(heading, 0);
        grid.Children.Add(heading);

        var body = new TextBlock
        {
            Text = Localization.T(BodyText),
            FontSize = 13,
            Foreground = ThemeService.Resource("MutedBrush"),
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 10, 0, 0),
        };
        Grid.SetRow(body, 1);
        grid.Children.Add(body);

        var buttons = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            HorizontalAlignment = HorizontalAlignment.Right,
            Margin = new Thickness(0, 20, 0, 0),
        };

        var browserOnly = new Button
        {
            Content = Localization.T(BrowserOnlyLabel),
            MinWidth = 108,
            Margin = new Thickness(0, 0, 10, 0),
            Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        browserOnly.Click += (_, _) => { AllowElevation = false; DialogResult = false; Close(); };
        buttons.Children.Add(browserOnly);

        var allow = new Button
        {
            Content = Localization.T(AllowLabel),
            MinWidth = 164,
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        allow.Click += (_, _) => { AllowElevation = true; DialogResult = true; Close(); };
        buttons.Children.Add(allow);

        Grid.SetRow(buttons, 2);
        grid.Children.Add(buttons);

        Content = grid;
    }
}

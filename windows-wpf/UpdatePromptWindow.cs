using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// Small friendly prompt shown when the launch-time update check finds a newer
/// release. Offers "Update now" (downloads and launches the installer) or
/// "Later". Looks up no network itself.
/// </summary>
public sealed class UpdatePromptWindow : Window
{
    public bool UpdateNow { get; private set; }

    public UpdatePromptWindow(string latestVersion)
    {
        Title = Localization.T("NetMode Update");
        Width = 420;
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
            Text = Localization.F("NetMode {0} is ready", latestVersion),
            FontSize = 19,
            FontWeight = FontWeights.ExtraBold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
            TextWrapping = TextWrapping.Wrap,
        };
        Grid.SetRow(heading, 0);
        grid.Children.Add(heading);

        var body = new TextBlock
        {
            Text = Localization.T("A newer version is available. NetMode will download the official installer from GitHub, then close and run the setup so the update finishes on its own. Your settings stay as they are."),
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

        var later = new Button
        {
            Content = Localization.T("Later"),
            MinWidth = 96,
            Margin = new Thickness(0, 0, 10, 0),
            Style = Application.Current.TryFindResource("SecondaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        later.Click += (_, _) => { DialogResult = false; Close(); };
        buttons.Children.Add(later);

        var update = new Button
        {
            Content = Localization.T("Update now"),
            MinWidth = 128,
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        update.Click += (_, _) => { UpdateNow = true; DialogResult = true; Close(); };
        buttons.Children.Add(update);

        Grid.SetRow(buttons, 2);
        grid.Children.Add(buttons);

        Content = grid;
    }
}

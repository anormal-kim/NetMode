using System;
using System.Collections.Generic;
using System.Windows;
using System.Windows.Media;
using Microsoft.Win32;

namespace NetMode.Services;

/// <summary>
/// Applies the Light (sky-blue default) / Dark (sky-night navy-slate + mint) /
/// System theme by swapping the brush resources that the window references
/// with DynamicResource.
/// </summary>
public static class ThemeService
{
    public const string Light = "light";
    public const string Dark = "dark";
    public const string System = "system";

    public static event Action? Changed;

    public static string CurrentMode { get; private set; } = Light;

    /// <summary>True when the dark palette is currently active.</summary>
    public static bool IsDark { get; private set; }

    public static string Normalize(string? raw)
    {
        switch ((raw ?? string.Empty).Trim().ToLowerInvariant())
        {
            case Dark:
                return Dark;
            case System:
                return System;
            default:
                return Light;
        }
    }

    /// <summary>Reads a brush from the current application resources.</summary>
    public static Brush Resource(string key)
    {
        if (Application.Current != null && Application.Current.Resources[key] is Brush brush)
        {
            return brush;
        }

        return Brushes.Transparent;
    }

    /// <summary>Reads the Windows "Choose your default app mode" setting.</summary>
    public static bool IsWindowsDark()
    {
        try
        {
            using RegistryKey? key = Registry.CurrentUser.OpenSubKey(
                @"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize");
            object? value = key?.GetValue("AppsUseLightTheme");
            if (value is int i)
            {
                return i == 0;
            }
        }
        catch
        {
            // Registry not readable: keep the light theme.
        }

        return false;
    }

    private static readonly string[] Keys =
    {
        "NavyBrush", "NavyInkBrush", "SlateBrush", "MutedBrush", "MintBrush", "MintInkBrush",
        "LinkBrush", "LinkHoverBrush", "LineBrush", "OnSkyBrush", "SubInkBrush", "AccentTextBrush",
        "AccentHoverBrush", "SkySolidBrush", "DrawerBorderBrush", "CardBrush", "CardBorderBrush",
        "PopupBrush", "PopupBorderBrush", "InputBgBrush", "InputBorderBrush", "InputFocusBrush",
        "CheckBrush", "TimerCapsuleBrush", "TimerCapsuleBorderBrush", "DividerBrush", "ScrimBrush",
        "MintNoteBrush", "MintNoteTextBrush", "ShieldStrokeBrush", "SubtleBgBrush", "ScopeTextBrush",
        "ToastBgBrush", "MintRingBrush", "ModeButtonBgBrush", "ModeButtonBorderBrush",
        "ModeButtonHoverBrush", "ModeSelectedBrush", "ModeOptionHoverBrush", "SecondaryBgBrush",
        "SecondaryBorderBrush", "StepperBgBrush", "StepperBorderBrush", "GhostBorderBrush",
        "GhostHoverBrush", "ChromeBgBrush", "ChromeHoverBrush", "IconBgBrush", "IconHoverBrush",
        "ToggleTrackOffBrush", "ToggleKnobBrush", "SuccessBrush", "ErrorBrush", "WarnBrush",
        "SkyBackgroundBrush", "SkyWashBrush", "SkyGlowBrush", "DrawerBackgroundBrush",
    };

    private static readonly Dictionary<string, string> LightColors = new()
    {
        ["NavyBrush"] = "#102A7C",
        ["NavyInkBrush"] = "#0D1E52",
        ["SlateBrush"] = "#3F5590",
        ["MutedBrush"] = "#4A5D8C",
        ["MintBrush"] = "#3DF56D",
        ["MintInkBrush"] = "#0A3A26",
        ["LinkBrush"] = "#1A4BB5",
        ["LinkHoverBrush"] = "#0F2F80",
        ["LineBrush"] = "#2E102A7C",
        ["OnSkyBrush"] = "#FFFFFF",
        ["SubInkBrush"] = "#B30D1E52",
        ["AccentTextBrush"] = "#FFFFFF",
        ["AccentHoverBrush"] = "#17369B",
        ["SkySolidBrush"] = "#A8D6FF",
        ["DrawerBorderBrush"] = "#D9FFFFFF",
        ["CardBrush"] = "#B8FFFFFF",
        ["CardBorderBrush"] = "#EBFFFFFF",
        ["PopupBrush"] = "#F8FBFDFF",
        ["PopupBorderBrush"] = "#E6FFFFFF",
        ["InputBgBrush"] = "#E6FFFFFF",
        ["InputBorderBrush"] = "#2E102A7C",
        ["InputFocusBrush"] = "#A6185ADC",
        ["CheckBrush"] = "#0A9B4A",
        ["TimerCapsuleBrush"] = "#3D0B3A26",
        ["TimerCapsuleBorderBrush"] = "#57FFFFFF",
        ["DividerBrush"] = "#EBFFFFFF",
        ["ScrimBrush"] = "#4D0C265C",
        ["MintNoteBrush"] = "#243DF56D",
        ["MintNoteTextBrush"] = "#16425A",
        ["ShieldStrokeBrush"] = "#0F9B48",
        ["SubtleBgBrush"] = "#12102A7C",
        ["ScopeTextBrush"] = "#3C4C74",
        ["ToastBgBrush"] = "#E60D1E52",
        ["MintRingBrush"] = "#A63DF56D",
        ["ModeButtonBgBrush"] = "#33FFFFFF",
        ["ModeButtonBorderBrush"] = "#99FFFFFF",
        ["ModeButtonHoverBrush"] = "#52FFFFFF",
        ["ModeSelectedBrush"] = "#293DF56D",
        ["ModeOptionHoverBrush"] = "#4D8EC5FA",
        ["SecondaryBgBrush"] = "#CCFFFFFF",
        ["SecondaryBorderBrush"] = "#2E102A7C",
        ["StepperBgBrush"] = "#BFFFFFFF",
        ["StepperBorderBrush"] = "#29102A7C",
        ["GhostBorderBrush"] = "#33102A7C",
        ["GhostHoverBrush"] = "#12102A7C",
        ["ChromeBgBrush"] = "#26102A7C",
        ["ChromeHoverBrush"] = "#4D102A7C",
        ["IconBgBrush"] = "#14102A7C",
        ["IconHoverBrush"] = "#29102A7C",
        ["ToggleTrackOffBrush"] = "#33102A7C",
        ["ToggleKnobBrush"] = "#FFFFFF",
        ["SuccessBrush"] = "#0F8A41",
        ["ErrorBrush"] = "#C33A3A",
        ["WarnBrush"] = "#B26A00",
    };

    private static readonly Dictionary<string, string> DarkColors = new()
    {
        ["NavyBrush"] = "#2CE59B",
        ["NavyInkBrush"] = "#E8F1FA",
        ["SlateBrush"] = "#9FB6CE",
        ["MutedBrush"] = "#9FB6CE",
        ["MintBrush"] = "#2CE59B",
        ["MintInkBrush"] = "#E8F1FA",
        ["LinkBrush"] = "#7CD8FF",
        ["LinkHoverBrush"] = "#A8F5D5",
        ["LineBrush"] = "#3A5876",
        ["OnSkyBrush"] = "#E8F1FA",
        ["SubInkBrush"] = "#CCE8F1FA",
        ["AccentTextBrush"] = "#06231A",
        ["AccentHoverBrush"] = "#5CF0B4",
        ["SkySolidBrush"] = "#0F2032",
        ["DrawerBorderBrush"] = "#1F3A52",
        ["CardBrush"] = "#E615293D",
        ["CardBorderBrush"] = "#1F3A52",
        ["PopupBrush"] = "#15293D",
        ["PopupBorderBrush"] = "#1F3A52",
        ["InputBgBrush"] = "#0F2032",
        ["InputBorderBrush"] = "#3A5876",
        ["InputFocusBrush"] = "#2CE59B",
        ["CheckBrush"] = "#2CE59B",
        ["TimerCapsuleBrush"] = "#6610263A",
        ["TimerCapsuleBorderBrush"] = "#33415A73",
        ["DividerBrush"] = "#33415A73",
        ["ScrimBrush"] = "#99060E18",
        ["MintNoteBrush"] = "#262CE59B",
        ["MintNoteTextBrush"] = "#A7F3D0",
        ["ShieldStrokeBrush"] = "#2CE59B",
        ["SubtleBgBrush"] = "#1F3A52",
        ["ScopeTextBrush"] = "#9FB6CE",
        ["ToastBgBrush"] = "#F2101F31",
        ["MintRingBrush"] = "#A62CE59B",
        ["ModeButtonBgBrush"] = "#331B3A55",
        ["ModeButtonBorderBrush"] = "#4D2CE59B",
        ["ModeButtonHoverBrush"] = "#4D2CE59B",
        ["ModeSelectedBrush"] = "#332CE59B",
        ["ModeOptionHoverBrush"] = "#332CE59B",
        ["SecondaryBgBrush"] = "#CC1B3248",
        ["SecondaryBorderBrush"] = "#3A5876",
        ["StepperBgBrush"] = "#0F2032",
        ["StepperBorderBrush"] = "#3A5876",
        ["GhostBorderBrush"] = "#3A5876",
        ["GhostHoverBrush"] = "#262CE59B",
        ["ChromeBgBrush"] = "#331B3248",
        ["ChromeHoverBrush"] = "#4D2CE59B",
        ["IconBgBrush"] = "#331B3248",
        ["IconHoverBrush"] = "#4D2CE59B",
        ["ToggleTrackOffBrush"] = "#4D3A5876",
        ["ToggleKnobBrush"] = "#E8F1FA",
        ["SuccessBrush"] = "#2CE59B",
        ["ErrorBrush"] = "#FF8A8A",
        ["WarnBrush"] = "#FFB74D",
    };

    private static bool _subscribed;

    /// <summary>Resolves and applies a theme mode ("light", "dark" or "system").</summary>
    public static void Apply(string? themeMode)
    {
        CurrentMode = Normalize(themeMode);
        bool dark = CurrentMode == Dark || (CurrentMode == System && IsWindowsDark());
        IsDark = dark;
        ApplyPalette(dark);

        if (!_subscribed)
        {
            _subscribed = true;
            try
            {
                SystemEvents.UserPreferenceChanged += OnUserPreferenceChanged;
            }
            catch
            {
                // Not available outside an interactive Windows session.
            }
        }

        Changed?.Invoke();
    }

    private static void OnUserPreferenceChanged(object sender, UserPreferenceChangedEventArgs e)
    {
        if (CurrentMode != System)
        {
            return;
        }

        Application? app = Application.Current;
        if (app == null)
        {
            return;
        }

        app.Dispatcher.BeginInvoke(new Action(() =>
        {
            bool dark = IsWindowsDark();
            if (dark != IsDark)
            {
                IsDark = dark;
                ApplyPalette(dark);
                Changed?.Invoke();
            }
        }));
    }

    private static void ApplyPalette(bool dark)
    {
        ResourceDictionary resources = Application.Current.Resources;
        Dictionary<string, string> colors = dark ? DarkColors : LightColors;
        foreach (string key in Keys)
        {
            if (TryGetColor(key, colors, out Brush? brush) && brush != null)
            {
                resources[key] = brush;
            }
        }

        // Gradients are swapped as whole frozen brushes so DynamicResource picks them up.
        resources["SkyBackgroundBrush"] = dark
            ? CreateLinear("#0D1B2A", "#101F30", "#13263A")
            : CreateLinear("#B5DCFF", "#A8D6FF", "#8EC5FA");
        resources["SkyWashBrush"] = dark
            ? CreateRadial("#14FFFFFF", "#00FFFFFF", 0.16, 0.10, 0.62, 0.48)
            : CreateRadial("#66FFFFFF", "#00FFFFFF", 0.16, 0.10, 0.62, 0.48);
        resources["SkyGlowBrush"] = dark
            ? CreateRadial("#222CE59B", "#002CE59B", 0.88, 0.94, 0.55, 0.5)
            : CreateRadial("#1A3DF56D", "#003DF56D", 0.88, 0.94, 0.55, 0.5);
        resources["DrawerBackgroundBrush"] = dark
            ? CreateLinearFull("#101F31", "#13263A")
            : CreateLinearFull("#F7FBFD", "#F4EAF4");
        resources["InputFocusBrush"] = Freeze(ColorFromHex(dark ? "#2CE59B" : "#A6185ADC"));
    }

    private static bool TryGetColor(string key, Dictionary<string, string> colors, out Brush? brush)
    {
        brush = null;
        if (key == "SkyBackgroundBrush" || key == "SkyWashBrush" || key == "SkyGlowBrush" || key == "DrawerBackgroundBrush")
        {
            return false;
        }

        if (!colors.TryGetValue(key, out string? hex))
        {
            return false;
        }

        brush = Freeze(ColorFromHex(hex));
        return true;
    }

    private static Color ColorFromHex(string hex)
    {
        string s = hex.TrimStart('#');
        if (s.Length == 6)
        {
            s = "FF" + s;
        }

        byte a = Convert.ToByte(s.Substring(0, 2), 16);
        byte r = Convert.ToByte(s.Substring(2, 2), 16);
        byte g = Convert.ToByte(s.Substring(4, 2), 16);
        byte b = Convert.ToByte(s.Substring(6, 2), 16);
        return Color.FromArgb(a, r, g, b);
    }

    private static SolidColorBrush Freeze(Color color)
    {
        var brush = new SolidColorBrush(color);
        brush.Freeze();
        return brush;
    }

    private static LinearGradientBrush CreateLinear(string a, string b, string c)
    {
        var brush = new LinearGradientBrush
        {
            StartPoint = new Point(0.28, 0),
            EndPoint = new Point(0.72, 1),
        };
        brush.GradientStops.Add(new GradientStop(ColorFromHex(a), 0));
        brush.GradientStops.Add(new GradientStop(ColorFromHex(b), 0.38));
        brush.GradientStops.Add(new GradientStop(ColorFromHex(c), 1));
        brush.Freeze();
        return brush;
    }

    private static LinearGradientBrush CreateLinearFull(string a, string b)
    {
        var brush = new LinearGradientBrush
        {
            StartPoint = new Point(0.5, 0),
            EndPoint = new Point(0.5, 1),
        };
        brush.GradientStops.Add(new GradientStop(ColorFromHex(a), 0));
        brush.GradientStops.Add(new GradientStop(ColorFromHex(b), 1));
        brush.Freeze();
        return brush;
    }

    private static RadialGradientBrush CreateRadial(string a, string b, double cx, double cy, double rx, double ry)
    {
        var brush = new RadialGradientBrush
        {
            Center = new Point(cx, cy),
            GradientOrigin = new Point(cx, cy),
            RadiusX = rx,
            RadiusY = ry,
        };
        brush.GradientStops.Add(new GradientStop(ColorFromHex(a), 0));
        brush.GradientStops.Add(new GradientStop(ColorFromHex(b), 0.6));
        brush.Freeze();
        return brush;
    }
}

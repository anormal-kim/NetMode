using System;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;
using System.Windows.Media;
using System.Windows.Threading;
using NetMode.Services;
using Localization = NetMode.Services.Localization;

namespace NetMode;

/// <summary>
/// "Live stats" window: three KPI counters, a DNS response-time sparkline and
/// a blocked-ads mini bar chart, refreshed once a second while open. All values
/// come from the Go core's in-memory ring buffers (nothing is written to disk
/// and no visited domain is kept).
/// </summary>
public sealed class StatsWindow : Window
{
    private readonly Func<CoreStatus?> _provider;
    private readonly TextBlock _subtitle;
    private readonly TextBlock _totalValue;
    private readonly TextBlock _blockedValue;
    private readonly TextBlock _allowedValue;
    private readonly TextBlock _rttLatest;
    private readonly TextBlock _blockedLatest;
    private readonly SparklineElement _sparkline = new();
    private readonly BarsElement _bars = new();
    private readonly DispatcherTimer _timer = new() { Interval = TimeSpan.FromSeconds(1) };

    public StatsWindow(Func<CoreStatus?> provider)
    {
        _provider = provider;
        Title = Localization.T("Live stats");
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
            Text = Localization.T("Live stats"),
            FontSize = 20,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
        });

        _subtitle = new TextBlock
        {
            Text = Localization.T("This session at a glance"),
            FontSize = 12.5,
            Foreground = ThemeService.Resource("MutedBrush"),
            Margin = new Thickness(0, 4, 0, 0),
            TextWrapping = TextWrapping.Wrap,
        };
        root.Children.Add(_subtitle);

        var kpis = new UniformGrid { Rows = 1, Columns = 3, Margin = new Thickness(-3, 12, -3, 0) };
        _totalValue = AddKpi(kpis, "Total DNS");
        _blockedValue = AddKpi(kpis, "Ads Blocked");
        _allowedValue = AddKpi(kpis, "Allowed Exceptions");
        root.Children.Add(kpis);

        root.Children.Add(BuildHeader("DNS response time (ms)", out _rttLatest));
        _sparkline.Height = 76;
        _sparkline.Margin = new Thickness(0, 4, 0, 0);
        root.Children.Add(_sparkline);

        root.Children.Add(BuildHeader("Ads blocked (last 2 min)", out _blockedLatest));
        _bars.Height = 76;
        _bars.Margin = new Thickness(0, 4, 0, 0);
        root.Children.Add(_bars);

        var note = new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(12, 10, 12, 10),
            Margin = new Thickness(0, 14, 0, 0),
            Child = new TextBlock
            {
                Text = Localization.T("Kept in memory only · zero browsing history saved"),
                FontSize = 12,
                FontWeight = FontWeights.Bold,
                Foreground = ThemeService.Resource("MintNoteTextBrush"),
                TextWrapping = TextWrapping.Wrap,
            },
        };
        root.Children.Add(note);

        var closeButton = new Button
        {
            Content = Localization.T("Close"),
            MinWidth = 100,
            MinHeight = 40,
            HorizontalAlignment = HorizontalAlignment.Right,
            Margin = new Thickness(0, 14, 0, 0),
            Style = Application.Current.TryFindResource("PrimaryButtonStyle") as Style,
            FocusVisualStyle = null,
        };
        closeButton.Click += (_, _) => Close();
        root.Children.Add(closeButton);

        Content = root;
        Loaded += (_, _) =>
        {
            Refresh();
            _timer.Tick += (_, _) => Refresh();
            _timer.Start();
        };
        Closed += (_, _) => _timer.Stop();
    }

    private TextBlock AddKpi(UniformGrid parent, string captionKey)
    {
        var value = new TextBlock
        {
            Text = "0",
            FontSize = 22,
            FontWeight = FontWeights.ExtraBold,
            Foreground = ThemeService.Resource("MintNoteTextBrush"),
            HorizontalAlignment = HorizontalAlignment.Center,
        };
        var stack = new StackPanel();
        stack.Children.Add(value);
        stack.Children.Add(new TextBlock
        {
            Text = Localization.T(captionKey),
            FontSize = 11,
            Foreground = ThemeService.Resource("MutedBrush"),
            HorizontalAlignment = HorizontalAlignment.Center,
            TextAlignment = TextAlignment.Center,
            TextWrapping = TextWrapping.Wrap,
            Margin = new Thickness(0, 2, 0, 0),
        });
        parent.Children.Add(new Border
        {
            Background = ThemeService.Resource("MintNoteBrush"),
            CornerRadius = new CornerRadius(14),
            Padding = new Thickness(6, 10, 6, 10),
            Margin = new Thickness(3, 0, 3, 0),
            Child = stack,
        });
        return value;
    }

    private static StackPanel BuildHeader(string labelKey, out TextBlock latest)
    {
        var row = new StackPanel
        {
            Orientation = Orientation.Horizontal,
            Margin = new Thickness(0, 14, 0, 0),
        };
        row.Children.Add(new TextBlock
        {
            Text = Localization.T(labelKey),
            FontSize = 13,
            FontWeight = FontWeights.Bold,
            Foreground = ThemeService.Resource("NavyInkBrush"),
        });
        latest = new TextBlock
        {
            Text = "—",
            FontSize = 12,
            Foreground = ThemeService.Resource("MutedBrush"),
            Margin = new Thickness(10, 0, 0, 0),
            VerticalAlignment = VerticalAlignment.Center,
        };
        row.Children.Add(latest);
        return row;
    }

    private void Refresh()
    {
        CoreStatus? status = _provider();
        CoreStats? stats = status?.Stats;
        bool running = stats != null;
        _subtitle.Text = Localization.T(running
            ? "This session at a glance"
            : "Not connected — connect to collect live stats");
        _totalValue.Text = (stats?.TotalQueries ?? 0).ToString();
        _blockedValue.Text = (stats?.BlockedAds ?? 0).ToString();
        _allowedValue.Text = (stats?.AllowedByException ?? 0).ToString();

        long[] rtt = stats?.RttSamplesMs ?? Array.Empty<long>();
        _sparkline.SetSamples(rtt);
        _rttLatest.Text = rtt.Length > 0
            ? Localization.F("{0} ms", rtt[^1])
            : Localization.T("— ms");

        long[] bars = stats?.BlockedSamples ?? Array.Empty<long>();
        _bars.SetSamples(bars);
        long latest = bars.Length > 0 ? bars[^1] : 0;
        _blockedLatest.Text = latest > 0
            ? Localization.F("{0} blocked", latest)
            : Localization.T("None");
    }
}

/// <summary>Sky/mint sparkline for recent DNS response times (ms).</summary>
internal sealed class SparklineElement : FrameworkElement
{
    private long[] _samples = Array.Empty<long>();

    public void SetSamples(long[]? samples)
    {
        _samples = samples ?? Array.Empty<long>();
        InvalidateVisual();
    }

    protected override void OnRender(DrawingContext dc)
    {
        double w = ActualWidth;
        double h = ActualHeight;
        if (w <= 0 || h <= 0)
        {
            return;
        }

        double pad = 6;
        var gridPen = new Pen(ThemeService.Resource("LineBrush"), 1);
        for (int i = 0; i <= 2; i++)
        {
            double y = pad + (h - 2 * pad) * i / 2.0;
            dc.DrawLine(gridPen, new Point(pad, y), new Point(w - pad, y));
        }

        if (_samples.Length < 2)
        {
            return;
        }

        long max = 1;
        foreach (long v in _samples)
        {
            if (v > max)
            {
                max = v;
            }
        }

        Color accent = (ThemeService.Resource("MintBrush") as SolidColorBrush)?.Color ?? Colors.MediumSpringGreen;
        int n = _samples.Length;
        double stepX = (w - 2 * pad) / (n - 1);

        Point PointAt(int i)
        {
            double x = pad + stepX * i;
            double ratio = Math.Clamp((double)_samples[i] / max, 0, 1);
            double y = pad + (h - 2 * pad) * (1 - ratio);
            return new Point(x, y);
        }

        var line = new StreamGeometry();
        using (StreamGeometryContext ctx = line.Open())
        {
            ctx.BeginFigure(PointAt(0), false, false);
            for (int i = 1; i < n; i++)
            {
                ctx.LineTo(PointAt(i), true, true);
            }
        }

        var area = new StreamGeometry();
        using (StreamGeometryContext ctx = area.Open())
        {
            ctx.BeginFigure(new Point(pad, h - pad), true, true);
            for (int i = 0; i < n; i++)
            {
                ctx.LineTo(PointAt(i), true, true);
            }
            ctx.LineTo(new Point(pad + stepX * (n - 1), h - pad), true, true);
        }

        var areaBrush = new LinearGradientBrush(
            Color.FromArgb(90, accent.R, accent.G, accent.B),
            Color.FromArgb(0, accent.R, accent.G, accent.B),
            new Point(0, 0),
            new Point(0, 1));
        dc.DrawGeometry(areaBrush, null, area);

        var linePen = new Pen(new SolidColorBrush(accent), 2.2)
        {
            LineJoin = PenLineJoin.Round,
            StartLineCap = PenLineCap.Round,
            EndLineCap = PenLineCap.Round,
        };
        dc.DrawGeometry(null, linePen, line);

        Point last = PointAt(n - 1);
        dc.DrawEllipse(new SolidColorBrush(accent), null, last, 3.2, 3.2);
    }
}

/// <summary>Mint mini bar chart for blocked ads per interval (oldest to newest).</summary>
internal sealed class BarsElement : FrameworkElement
{
    private long[] _bars = Array.Empty<long>();

    public void SetSamples(long[]? samples)
    {
        _bars = samples ?? Array.Empty<long>();
        InvalidateVisual();
    }

    protected override void OnRender(DrawingContext dc)
    {
        double w = ActualWidth;
        double h = ActualHeight;
        if (w <= 0 || h <= 0)
        {
            return;
        }

        double pad = 6;
        double baseline = h - pad;
        Brush lineBrush = ThemeService.Resource("LineBrush");
        dc.DrawLine(new Pen(lineBrush, 1), new Point(pad, baseline), new Point(w - pad, baseline));

        int n = _bars.Length;
        if (n == 0)
        {
            return;
        }

        double gap = 3;
        double barW = ((w - 2 * pad) - gap * (n - 1)) / n;
        if (barW <= 0)
        {
            return;
        }

        long max = 1;
        foreach (long v in _bars)
        {
            if (v > max)
            {
                max = v;
            }
        }

        Color accent = (ThemeService.Resource("MintBrush") as SolidColorBrush)?.Color ?? Colors.MediumSpringGreen;
        var full = new SolidColorBrush(accent);
        var soft = new SolidColorBrush(Color.FromArgb(150, accent.R, accent.G, accent.B));
        double radius = Math.Min(barW / 2, 4);

        for (int i = 0; i < n; i++)
        {
            double x = pad + i * (barW + gap);
            long v = _bars[i];
            if (v <= 0)
            {
                dc.DrawRoundedRectangle(lineBrush, null, new Rect(x, baseline - 1.5, barW, 1.5), 1, 1);
                continue;
            }

            double barH = Math.Max((h - 2 * pad) * (double)v / max, 3);
            dc.DrawRoundedRectangle(i == n - 1 ? full : soft, null, new Rect(x, baseline - barH, barW, barH), radius, radius);
        }
    }
}

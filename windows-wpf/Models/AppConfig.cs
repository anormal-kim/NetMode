using System.Text.Json.Serialization;

namespace NetMode.Models;

/// <summary>
/// Persisted user settings (%AppData%\NetMode\config.json). Field names match
/// the v0.2 desktop config so existing settings keep working after upgrade.
/// </summary>
public sealed class AppConfig
{
    public const string DefaultMode = "doh";
    public const string DefaultDoHUrl = "https://cloudflare-dns.com/dns-query";
    public const int DefaultSplitSize = 2;
    public const int MinSplitSize = 2;
    public const int MaxSplitSize = 64;
    public const int DefaultProxyPort = 8080;
    public const int DefaultSplitDelayMs = 1;
    public const int MinSplitDelayMs = 0;
    public const int MaxSplitDelayMs = 1000;
    public const string DefaultThemeMode = "light";

    [JsonPropertyName("schema")]
    public int Schema { get; set; } = 1;

    [JsonPropertyName("mode")]
    public string Mode { get; set; } = DefaultMode;

    [JsonPropertyName("doh_url")]
    public string DoHUrl { get; set; } = DefaultDoHUrl;

    [JsonPropertyName("split_size")]
    public int SplitSize { get; set; } = DefaultSplitSize;

    [JsonPropertyName("proxy_port")]
    public int ProxyPort { get; set; } = DefaultProxyPort;

    [JsonPropertyName("split_delay_ms")]
    public int SplitDelayMs { get; set; } = DefaultSplitDelayMs;

    /// <summary>"light" (default sky blue), "dark" (sky-night) or "system".</summary>
    [JsonPropertyName("theme_mode")]
    public string ThemeMode { get; set; } = DefaultThemeMode;

    /// <summary>Silently checks GitHub for a newer release shortly after launch.</summary>
    [JsonPropertyName("auto_update_check")]
    public bool AutoUpdateCheck { get; set; } = true;

    [JsonPropertyName("welcome_completed")]
    public bool WelcomeCompleted { get; set; }

    /// <summary>
    /// When ON (the default), Connect routes all device traffic through the
    /// full-device Wintun tunnel when Administrator permission is allowed
    /// (the official wintun.dll is bundled with NetMode); otherwise it falls
    /// back to the Windows system HTTP proxy in Browser-only mode.
    /// </summary>
    [JsonPropertyName("tunnel_enabled")]
    public bool TunnelEnabled { get; set; } = true;

    /// <summary>
    /// When ON (the default), Connect points the Windows system proxy at
    /// 127.0.0.1:&lt;port&gt; so browsers and WinINET-aware apps use NetMode.
    /// Used when the full-device tunnel is off or unavailable.
    /// </summary>
    [JsonPropertyName("system_proxy_enabled")]
    public bool SystemProxyEnabled { get; set; } = true;

    [JsonPropertyName("start_minimized")]
    public bool StartMinimized { get; set; }
}

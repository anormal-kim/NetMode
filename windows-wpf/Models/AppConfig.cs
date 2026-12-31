using System.Collections.Generic;
using System.Text.Json.Serialization;

namespace NetMode.Models;

/// <summary>
/// Built-in blocklist category switches (v0.5.6). All three default to on.
/// </summary>
public sealed class AdBlockCategoriesConfig
{
    [JsonPropertyName("ads")]
    public bool Ads { get; set; } = true;

    [JsonPropertyName("tracking")]
    public bool Tracking { get; set; } = true;

    [JsonPropertyName("malware")]
    public bool Malware { get; set; } = true;
}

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
    public const string DefaultLanguage = "system";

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

    /// <summary>
    /// Built-in ad, tracker, malware and scam blocking (ShadowWhisperer
    /// blocklist, Unlicense / public domain). On by default.
    /// </summary>
    [JsonPropertyName("ad_block")]
    public bool AdBlock { get; set; } = true;

    /// <summary>
    /// Ad-block exceptions ("Allowed sites"): normalized domains that the
    /// built-in blocklist must never block. Allowing example.com also allows
    /// sub.example.com. Stored in config.json on this device only.
    /// </summary>
    [JsonPropertyName("ad_block_allowlist")]
    public List<string> AdBlockAllowlist { get; set; } = new();

    /// <summary>
    /// Built-in blocklist category switches: Ads, Tracking and Malware/Scam
    /// (ShadowWhisperer blocklist, Unlicense). All on by default.
    /// </summary>
    [JsonPropertyName("ad_block_categories")]
    public AdBlockCategoriesConfig AdBlockCategories { get; set; } = new();

    /// <summary>
    /// "My Blocklist" — custom user denylist blocked on top of the built-in
    /// categories. Subdomains are covered too. Stored on this device only.
    /// </summary>
    [JsonPropertyName("ad_block_blocklist")]
    public List<string> AdBlockBlocklist { get; set; } = new();

    /// <summary>
    /// Real-time DNS switching: race the built-in DoH resolvers and use the
    /// fastest one live. On by default; when off the pinned DoHUrl is used.
    /// </summary>
    [JsonPropertyName("auto_dns")]
    public bool AutoDNS { get; set; } = true;

    /// <summary>Randomized TLS ClientHello split pattern in split mode.</summary>
    [JsonPropertyName("random_split")]
    public bool RandomSplit { get; set; } = true;

    /// <summary>App language: "system" (follow Windows), "en", "ko" or "ja".</summary>
    [JsonPropertyName("language")]
    public string Language { get; set; } = DefaultLanguage;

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

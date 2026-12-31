using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Net.NetworkInformation;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Threading;
using NetMode.Models;

namespace NetMode.Services;

public sealed record CoreStartResult(bool Ok, string? Error);

/// <summary>In-memory live statistics snapshot emitted by netmode-core.</summary>
public sealed record CoreStats(
    long TotalQueries,
    long BlockedAds,
    long AllowedByException,
    long[] RttSamplesMs,
    long[] BlockedSamples,
    long BucketMs,
    bool MemoryOnly);

/// <summary>Live engine status emitted once per second by netmode-core.</summary>
public sealed record CoreStatus(
    bool Auto,
    string Name,
    string Url,
    long RttMs,
    long Blocked,
    string Mode = "",
    bool RandomSplit = false,
    bool AdBlock = false,
    bool AdBlockProbe = false,
    string[]? AdBlockAllowlist = null,
    CoreStats? Stats = null,
    bool AdBlockAds = true,
    bool AdBlockTracking = true,
    bool AdBlockMalware = true,
    string[]? AdBlockBlocklist = null);

/// <summary>One entry of the in-memory recent blocked log.</summary>
public sealed record CoreBlockedEntry(
    long TimeMs,
    string Domain,
    string Category,
    string Source,
    string CnameTarget);

/// <summary>Response of GET /blocked-log on the loopback control endpoint.</summary>
public sealed record CoreBlockedLog(bool Ok, CoreBlockedEntry[] Entries, int Capacity);

/// <summary>Response of GET /blocklist-status.</summary>
public sealed record CoreBlocklistSummary(
    string Source,
    long Ads,
    long Tracking,
    long Malware,
    long Total,
    string UpdatedAt);

/// <summary>Response of POST /refresh-blocklist.</summary>
public sealed record CoreRefreshResult(
    bool Ok,
    bool Updated,
    string Source,
    long Ads,
    long Tracking,
    long Malware,
    long Total,
    string UpdatedAt,
    string Error);

/// <summary>One breach source reported by the LeakCheck Public API (v0.5.7).</summary>
public sealed record CoreBreachSource(string Name, string Date);

/// <summary>Result of an email breach lookup (LeakCheck Public API, v0.5.7).</summary>
public sealed record CoreBreachResult(
    bool Ok,
    bool Clean,
    int Found,
    string[] Fields,
    CoreBreachSource[] Sources,
    string Error,
    string Message);

internal sealed class CoreStatsPayload
{
    [JsonPropertyName("total_queries")] public long TotalQueries { get; set; }
    [JsonPropertyName("blocked_ads")] public long BlockedAds { get; set; }
    [JsonPropertyName("allowed_by_exception")] public long AllowedByException { get; set; }
    [JsonPropertyName("rtt_samples_ms")] public long[]? RttSamplesMs { get; set; }
    [JsonPropertyName("blocked_samples")] public long[]? BlockedSamples { get; set; }
    [JsonPropertyName("bucket_ms")] public long BucketMs { get; set; }
    [JsonPropertyName("memory_only")] public bool MemoryOnly { get; set; }
}

internal sealed class CoreStatusPayload
{
    [JsonPropertyName("auto")] public bool Auto { get; set; }
    [JsonPropertyName("name")] public string? Name { get; set; }
    [JsonPropertyName("url")] public string? Url { get; set; }
    [JsonPropertyName("rtt_ms")] public long RttMs { get; set; }
    [JsonPropertyName("blocked")] public long Blocked { get; set; }
    [JsonPropertyName("mode")] public string? Mode { get; set; }
    [JsonPropertyName("random_split")] public bool RandomSplit { get; set; }
    [JsonPropertyName("ad_block")] public bool AdBlock { get; set; }
    [JsonPropertyName("ad_block_probe")] public bool AdBlockProbe { get; set; }
    [JsonPropertyName("ad_block_allowlist")] public string[]? AdBlockAllowlist { get; set; }
    [JsonPropertyName("ad_block_categories")] public CoreCategoriesPayload? AdBlockCategories { get; set; }
    [JsonPropertyName("ad_block_blocklist")] public string[]? AdBlockBlocklist { get; set; }
    [JsonPropertyName("stats")] public CoreStatsPayload? Stats { get; set; }
}

internal sealed class CoreCategoriesPayload
{
    [JsonPropertyName("ads")] public bool Ads { get; set; } = true;
    [JsonPropertyName("tracking")] public bool Tracking { get; set; } = true;
    [JsonPropertyName("malware")] public bool Malware { get; set; } = true;
}

internal sealed class CoreBlockedLogPayload
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("entries")] public List<CoreBlockedEntryPayload>? Entries { get; set; }
    [JsonPropertyName("capacity")] public int Capacity { get; set; }
}

internal sealed class CoreBlockedEntryPayload
{
    [JsonPropertyName("time_ms")] public long TimeMs { get; set; }
    [JsonPropertyName("domain")] public string? Domain { get; set; }
    [JsonPropertyName("category")] public string? Category { get; set; }
    [JsonPropertyName("source")] public string? Source { get; set; }
    [JsonPropertyName("cname_target")] public string? CnameTarget { get; set; }
}

internal sealed class CoreBlocklistSummaryPayload
{
    [JsonPropertyName("source")] public string? Source { get; set; }
    [JsonPropertyName("ads")] public long Ads { get; set; }
    [JsonPropertyName("tracking")] public long Tracking { get; set; }
    [JsonPropertyName("malware")] public long Malware { get; set; }
    [JsonPropertyName("total")] public long Total { get; set; }
    [JsonPropertyName("updated_at")] public string? UpdatedAt { get; set; }
}

internal sealed class CoreRefreshPayload
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("updated")] public bool Updated { get; set; }
    [JsonPropertyName("source")] public string? Source { get; set; }
    [JsonPropertyName("ads")] public long Ads { get; set; }
    [JsonPropertyName("tracking")] public long Tracking { get; set; }
    [JsonPropertyName("malware")] public long Malware { get; set; }
    [JsonPropertyName("total")] public long Total { get; set; }
    [JsonPropertyName("updated_at")] public string? UpdatedAt { get; set; }
    [JsonPropertyName("error")] public string? Error { get; set; }
}

internal sealed class CoreBlocklistResponse
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("blocklist")] public string[]? Blocklist { get; set; }
    [JsonPropertyName("changed")] public bool Changed { get; set; }
    [JsonPropertyName("error")] public string? Error { get; set; }
}

internal sealed class CoreBreachPayload
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("clean")] public bool Clean { get; set; }
    [JsonPropertyName("found")] public int Found { get; set; }
    [JsonPropertyName("fields")] public string[]? Fields { get; set; }
    [JsonPropertyName("sources")] public CoreBreachSourcePayload[]? Sources { get; set; }
    [JsonPropertyName("error")] public string? Error { get; set; }
    [JsonPropertyName("message")] public string? Message { get; set; }
}

internal sealed class CoreBreachSourcePayload
{
    [JsonPropertyName("name")] public string? Name { get; set; }
    [JsonPropertyName("date")] public string? Date { get; set; }
}

internal sealed class CoreCategoriesResponse
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("categories")] public CoreCategoriesPayload? Categories { get; set; }
    [JsonPropertyName("error")] public string? Error { get; set; }
}

internal sealed class CoreControlPayload
{
    [JsonPropertyName("port")] public int Port { get; set; }
    [JsonPropertyName("token")] public string? Token { get; set; }
}

internal sealed class CoreAllowlistResponse
{
    [JsonPropertyName("ok")] public bool Ok { get; set; }
    [JsonPropertyName("allowlist")] public string[]? Allowlist { get; set; }
}

/// <summary>
/// Launches and supervises the bundled Go proxy engine (netmode-core.exe)
/// that sits right next to NetMode.exe.
/// </summary>
public sealed class CoreProcessService : IDisposable
{
    private readonly object _gate = new();
    private readonly StringBuilder _log = new();
    private Process? _process;
    private const string StatusPrefix = "[NetMode] STATUS ";
    private const string ControlPrefix = "[NetMode] CONTROL ";
    private const string ControlTokenHeader = "X-NetMode-Token";
    private static readonly HttpClient ControlHttp = new() { Timeout = TimeSpan.FromSeconds(3) };
    private static readonly HttpClient BreachHttp = new() { Timeout = TimeSpan.FromSeconds(25) };
    private int _controlPort;
    private string? _controlToken;

    /// <summary>Raised on a background thread whenever the engine prints a status line.</summary>
    public event Action<CoreStatus>? StatusUpdated;

    /// <summary>True once the engine printed its loopback control endpoint.</summary>
    public bool HasControl
    {
        get
        {
            lock (_gate)
            {
                return _controlPort > 0 && !string.IsNullOrEmpty(_controlToken);
            }
        }
    }

    /// <summary>
    /// Applies the ad-block exception list to the running engine through its
    /// authenticated loopback control endpoint, without dropping the
    /// connection. Returns true when the engine confirmed the new list.
    /// </summary>
    public async System.Threading.Tasks.Task<bool> SetAllowlistAsync(IReadOnlyList<string> domains)
    {
        int port;
        string? token;
        lock (_gate)
        {
            port = _controlPort;
            token = _controlToken;
        }

        if (port <= 0 || string.IsNullOrEmpty(token))
        {
            return false;
        }

        try
        {
            var body = new
            {
                set = domains,
            };
            using var request = new HttpRequestMessage(HttpMethod.Post, "http://127.0.0.1:" + port + "/allowlist")
            {
                Content = new StringContent(JsonSerializer.Serialize(body), Encoding.UTF8, "application/json"),
            };
            request.Headers.TryAddWithoutValidation(ControlTokenHeader, token);
            using HttpResponseMessage response = await ControlHttp.SendAsync(request).ConfigureAwait(false);
            if (!response.IsSuccessStatusCode)
            {
                return false;
            }

            string raw = await response.Content.ReadAsStringAsync().ConfigureAwait(false);
            CoreAllowlistResponse? parsed = JsonSerializer.Deserialize<CoreAllowlistResponse>(raw);
            return parsed?.Ok == true;
        }
        catch
        {
            return false;
        }
    }

    /// <summary>
    /// Sends one authenticated request to the loopback control endpoint.
    /// Returns the response body, or null when not connected / on failure.
    /// </summary>
    private async System.Threading.Tasks.Task<string?> ControlSendAsync(HttpMethod method, string path, string? jsonBody, int timeoutSeconds = 4)
    {
        int port;
        string? token;
        lock (_gate)
        {
            port = _controlPort;
            token = _controlToken;
        }

        if (port <= 0 || string.IsNullOrEmpty(token))
        {
            return null;
        }

        try
        {
            using var request = new HttpRequestMessage(method, "http://127.0.0.1:" + port + path);
            if (jsonBody != null)
            {
                request.Content = new StringContent(jsonBody, Encoding.UTF8, "application/json");
            }
            request.Headers.TryAddWithoutValidation(ControlTokenHeader, token);
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(timeoutSeconds));
            using HttpResponseMessage response = await ControlHttp.SendAsync(request, cts.Token).ConfigureAwait(false);
            if (!response.IsSuccessStatusCode)
            {
                return null;
            }
            return await response.Content.ReadAsStringAsync().ConfigureAwait(false);
        }
        catch
        {
            return null;
        }
    }

    /// <summary>Replaces My Blocklist on the running engine without reconnecting.</summary>
    public async System.Threading.Tasks.Task<bool> SetBlocklistAsync(IReadOnlyList<string> domains)
    {
        string? raw = await ControlSendAsync(HttpMethod.Post, "/blocklist", JsonSerializer.Serialize(new { set = domains })).ConfigureAwait(false);
        if (raw == null)
        {
            return false;
        }
        try
        {
            return JsonSerializer.Deserialize<CoreBlocklistResponse>(raw)?.Ok == true;
        }
        catch
        {
            return false;
        }
    }

    /// <summary>Applies the built-in blocklist category switches live.</summary>
    public async System.Threading.Tasks.Task<bool> SetCategoriesAsync(bool ads, bool tracking, bool malware)
    {
        string? raw = await ControlSendAsync(HttpMethod.Post, "/categories", JsonSerializer.Serialize(new { ads, tracking, malware })).ConfigureAwait(false);
        if (raw == null)
        {
            return false;
        }
        try
        {
            return JsonSerializer.Deserialize<CoreCategoriesResponse>(raw)?.Ok == true;
        }
        catch
        {
            return false;
        }
    }

    /// <summary>Reads the in-memory recent blocked log from the running engine.</summary>
    public async System.Threading.Tasks.Task<CoreBlockedLog> GetBlockedLogAsync()
    {
        string? raw = await ControlSendAsync(HttpMethod.Get, "/blocked-log", null).ConfigureAwait(false);
        if (raw == null)
        {
            return new CoreBlockedLog(false, Array.Empty<CoreBlockedEntry>(), 100);
        }
        try
        {
            CoreBlockedLogPayload? payload = JsonSerializer.Deserialize<CoreBlockedLogPayload>(raw);
            if (payload == null)
            {
                return new CoreBlockedLog(false, Array.Empty<CoreBlockedEntry>(), 100);
            }
            var entries = new List<CoreBlockedEntry>();
            if (payload.Entries != null)
            {
                foreach (CoreBlockedEntryPayload e in payload.Entries)
                {
                    entries.Add(new CoreBlockedEntry(e.TimeMs, e.Domain ?? string.Empty, e.Category ?? string.Empty, e.Source ?? string.Empty, e.CnameTarget ?? string.Empty));
                }
            }
            return new CoreBlockedLog(payload.Ok, entries.ToArray(), payload.Capacity > 0 ? payload.Capacity : 100);
        }
        catch
        {
            return new CoreBlockedLog(false, Array.Empty<CoreBlockedEntry>(), 100);
        }
    }

    /// <summary>Downloads and applies the latest ShadowWhisperer lists on the engine.</summary>
    public async System.Threading.Tasks.Task<CoreRefreshResult> RefreshBlocklistAsync()
    {
        string? raw = await ControlSendAsync(HttpMethod.Post, "/refresh-blocklist", "{}", timeoutSeconds: 50).ConfigureAwait(false);
        if (raw == null)
        {
            return new CoreRefreshResult(false, false, string.Empty, 0, 0, 0, 0, string.Empty, "engine not reachable");
        }
        try
        {
            CoreRefreshPayload? p = JsonSerializer.Deserialize<CoreRefreshPayload>(raw);
            if (p == null)
            {
                return new CoreRefreshResult(false, false, string.Empty, 0, 0, 0, 0, string.Empty, "invalid response");
            }
            return new CoreRefreshResult(p.Ok, p.Updated, p.Source ?? string.Empty, p.Ads, p.Tracking, p.Malware, p.Total, p.UpdatedAt ?? string.Empty, p.Error ?? string.Empty);
        }
        catch
        {
            return new CoreRefreshResult(false, false, string.Empty, 0, 0, 0, 0, string.Empty, "invalid response");
        }
    }

    /// <summary>Reads the active blocklist snapshot summary from the engine.</summary>
    public async System.Threading.Tasks.Task<CoreBlocklistSummary?> GetBlocklistStatusAsync()
    {
        string? raw = await ControlSendAsync(HttpMethod.Get, "/blocklist-status", null).ConfigureAwait(false);
        if (raw == null)
        {
            return null;
        }
        try
        {
            CoreBlocklistSummaryPayload? p = JsonSerializer.Deserialize<CoreBlocklistSummaryPayload>(raw);
            if (p == null)
            {
                return null;
            }
            return new CoreBlocklistSummary(p.Source ?? "bundled", p.Ads, p.Tracking, p.Malware, p.Total, p.UpdatedAt ?? string.Empty);
        }
        catch
        {
            return null;
        }
    }

    /// <summary>
    /// Checks whether an email address appears in known data breaches using the
    /// LeakCheck Public API (v0.5.7). The Go core hashes the address locally
    /// (SHA-256) before the lookup; the email and its hash are never stored or
    /// logged here. Uses the running engine's authenticated loopback endpoint
    /// when available, otherwise runs the bundled core once with
    /// --breach-check so the check also works while disconnected.
    /// </summary>
    public async System.Threading.Tasks.Task<CoreBreachResult> CheckEmailBreachAsync(string email)
    {
        int port;
        string? token;
        lock (_gate)
        {
            port = _controlPort;
            token = _controlToken;
        }

        string? raw = null;
        if (port > 0 && !string.IsNullOrEmpty(token))
        {
            try
            {
                using var request = new HttpRequestMessage(HttpMethod.Post, "http://127.0.0.1:" + port + "/breach-check")
                {
                    Content = new StringContent(JsonSerializer.Serialize(new { email }), Encoding.UTF8, "application/json"),
                };
                request.Headers.TryAddWithoutValidation(ControlTokenHeader, token);
                using HttpResponseMessage response = await BreachHttp.SendAsync(request).ConfigureAwait(false);
                if (response.IsSuccessStatusCode)
                {
                    raw = await response.Content.ReadAsStringAsync().ConfigureAwait(false);
                }
            }
            catch
            {
                raw = null;
            }
        }

        if (raw == null)
        {
            raw = await System.Threading.Tasks.Task.Run(() => RunBreachCheckCli(email)).ConfigureAwait(false);
        }

        return ParseBreachResult(raw);
    }

    private static string? RunBreachCheckCli(string email)
    {
        try
        {
            string exe = CoreExePath;
            if (!File.Exists(exe))
            {
                return null;
            }
            var info = new ProcessStartInfo
            {
                FileName = exe,
                WorkingDirectory = AppContext.BaseDirectory,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            info.ArgumentList.Add("--breach-check");
            info.ArgumentList.Add(email);
            using Process? process = Process.Start(info);
            if (process == null)
            {
                return null;
            }
            System.Threading.Tasks.Task<string> readOut = process.StandardOutput.ReadToEndAsync();
            System.Threading.Tasks.Task<string> readErr = process.StandardError.ReadToEndAsync();
            if (!process.WaitForExit(22000))
            {
                try { process.Kill(); } catch { }
                return null;
            }
            string output = readOut.GetAwaiter().GetResult();
            _ = readErr.GetAwaiter().GetResult();
            return output;
        }
        catch
        {
            return null;
        }
    }

    private static CoreBreachResult ParseBreachResult(string? raw)
    {
        if (string.IsNullOrEmpty(raw))
        {
            return new CoreBreachResult(false, false, 0, Array.Empty<string>(), Array.Empty<CoreBreachSource>(), "network", string.Empty);
        }
        string json = raw.Trim();
        const string marker = "[NetMode] BREACH ";
        int markerIndex = json.IndexOf(marker, StringComparison.Ordinal);
        if (markerIndex >= 0)
        {
            json = json[(markerIndex + marker.Length)..];
            int newline = json.IndexOf('\n');
            if (newline >= 0)
            {
                json = json[..newline];
            }
        }
        try
        {
            CoreBreachPayload? payload = JsonSerializer.Deserialize<CoreBreachPayload>(json.Trim());
            if (payload == null)
            {
                return new CoreBreachResult(false, false, 0, Array.Empty<string>(), Array.Empty<CoreBreachSource>(), "invalid_response", string.Empty);
            }
            var sources = new List<CoreBreachSource>();
            if (payload.Sources != null)
            {
                foreach (CoreBreachSourcePayload source in payload.Sources)
                {
                    sources.Add(new CoreBreachSource(source.Name ?? string.Empty, source.Date ?? string.Empty));
                }
            }
            return new CoreBreachResult(
                payload.Ok,
                payload.Clean,
                payload.Found,
                payload.Fields ?? Array.Empty<string>(),
                sources.ToArray(),
                payload.Error ?? string.Empty,
                payload.Message ?? string.Empty);
        }
        catch
        {
            return new CoreBreachResult(false, false, 0, Array.Empty<string>(), Array.Empty<CoreBreachSource>(), "invalid_response", string.Empty);
        }
    }

    /// <summary>
    /// Crash recovery: asks netmode-core to clean up leftover tunnel routes /
    /// session marker from a crashed run. Safe to call when nothing is
    /// leftover. Runs the bundled engine once with --recover.
    /// </summary>
    public static bool RecoverSystemState()
    {
        try
        {
            string exe = CoreExePath;
            if (!File.Exists(exe))
            {
                return false;
            }
            var info = new ProcessStartInfo
            {
                FileName = exe,
                WorkingDirectory = AppContext.BaseDirectory,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            info.ArgumentList.Add("--recover");
            using Process? process = Process.Start(info);
            if (process == null)
            {
                return false;
            }
            string output = process.StandardOutput.ReadToEnd();
            if (!process.WaitForExit(8000))
            {
                try { process.Kill(); } catch { }
                return false;
            }
            return output.Contains("\"recovered\":true", StringComparison.OrdinalIgnoreCase);
        }
        catch
        {
            return false;
        }
    }

    public static string CoreExePath => Path.Combine(AppContext.BaseDirectory, "netmode-core.exe");

    public bool IsRunning
    {
        get
        {
            lock (_gate)
            {
                try
                {
                    return _process != null && !_process.HasExited;
                }
                catch
                {
                    return false;
                }
            }
        }
    }

    /// <summary>
    /// Kills orphaned netmode-core.exe processes left behind by a crashed NetMode
    /// run. Only processes started from this exact install folder are touched.
    /// </summary>
    public static void KillStaleCores()
    {
        try
        {
            string corePath = Path.GetFullPath(CoreExePath);
            foreach (Process process in Process.GetProcessesByName("netmode-core"))
            {
                try
                {
                    string? file = process.MainModule?.FileName;
                    if (!string.IsNullOrEmpty(file) && string.Equals(Path.GetFullPath(file!), corePath, StringComparison.OrdinalIgnoreCase))
                    {
                        process.Kill();
                        process.WaitForExit(1500);
                    }
                }
                catch
                {
                    // Process already gone or not inspectable: ignore.
                }
                finally
                {
                    process.Dispose();
                }
            }
        }
        catch
        {
            // Best effort only.
        }
    }

    /// <summary>
    /// Starts netmode-core.exe with the selected mode and waits until the local
    /// proxy is listening on 127.0.0.1:&lt;port&gt;.
    /// </summary>
    public CoreStartResult Start(AppConfig config, int port, bool tunnel = false)
    {
        Stop();
        lock (_gate)
        {
            _log.Clear();
            _controlPort = 0;
            _controlToken = null;
        }

        string exe = CoreExePath;
        if (!File.Exists(exe))
        {
            return new CoreStartResult(false, "netmode-core.exe was not found next to NetMode.exe. Reinstall NetMode.");
        }

        if (!tunnel && IsPortListening(port))
        {
            return new CoreStartResult(false, $"Port {port} is already in use. Pick another local proxy port in the menu.");
        }

        try
        {
            var startInfo = new ProcessStartInfo
            {
                FileName = exe,
                WorkingDirectory = AppContext.BaseDirectory,
                UseShellExecute = false,
                CreateNoWindow = true,
                WindowStyle = ProcessWindowStyle.Hidden,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            startInfo.ArgumentList.Add("--mode");
            startInfo.ArgumentList.Add(config.Mode);
            startInfo.ArgumentList.Add("--listen");
            startInfo.ArgumentList.Add("127.0.0.1:" + port);
            startInfo.ArgumentList.Add("--doh-url");
            startInfo.ArgumentList.Add(config.DoHUrl);
            startInfo.ArgumentList.Add("--split-size");
            startInfo.ArgumentList.Add(config.SplitSize.ToString());
            startInfo.ArgumentList.Add("--split-delay-ms");
            startInfo.ArgumentList.Add(config.SplitDelayMs.ToString());
            startInfo.ArgumentList.Add("--auto-dns=" + (config.AutoDNS ? "true" : "false"));
            startInfo.ArgumentList.Add("--random-split=" + (config.RandomSplit ? "true" : "false"));
            startInfo.ArgumentList.Add("--adblock=" + (config.AdBlock ? "true" : "false"));
            AdBlockCategoriesConfig categories = config.AdBlockCategories ?? new AdBlockCategoriesConfig();
            startInfo.ArgumentList.Add("--adblock-ads=" + (categories.Ads ? "true" : "false"));
            startInfo.ArgumentList.Add("--adblock-tracking=" + (categories.Tracking ? "true" : "false"));
            startInfo.ArgumentList.Add("--adblock-malware=" + (categories.Malware ? "true" : "false"));
            if (config.AdBlockAllowlist.Count > 0)
            {
                startInfo.ArgumentList.Add("--adblock-allow");
                startInfo.ArgumentList.Add(string.Join(",", config.AdBlockAllowlist));
            }
            if (config.AdBlockBlocklist.Count > 0)
            {
                startInfo.ArgumentList.Add("--adblock-block");
                startInfo.ArgumentList.Add(string.Join(",", config.AdBlockBlocklist));
            }

            startInfo.ArgumentList.Add("--no-update-check");
            if (tunnel)
            {
                startInfo.ArgumentList.Add("--tunnel");
                // Exit with code 3 instead of silently running as a proxy when
                // wintun.dll is missing or the tunnel setup fails.
                startInfo.Environment["NETMODE_TUNNEL_STRICT"] = "1";
            }

            var process = new Process
            {
                StartInfo = startInfo,
                EnableRaisingEvents = true,
            };
            process.OutputDataReceived += (_, e) =>
            {
                if (e.Data != null)
                {
                    AppendLog(e.Data);
                }
            };
            process.ErrorDataReceived += (_, e) =>
            {
                if (e.Data != null)
                {
                    AppendLog(e.Data);
                }
            };

            process.Start();
            process.BeginOutputReadLine();
            process.BeginErrorReadLine();
            lock (_gate)
            {
                _process = process;
            }

            DateTime deadline = DateTime.UtcNow + TimeSpan.FromSeconds(tunnel ? 1.5 : 8);
            while (DateTime.UtcNow < deadline)
            {
                bool exited;
                int exitCode = 0;
                try
                {
                    exited = process.HasExited;
                    if (exited)
                    {
                        exitCode = process.ExitCode;
                    }
                }
                catch
                {
                    exited = true;
                }

                if (exited)
                {
                    try
                    {
                        // Let the redirected output streams flush before reading the log.
                        process.WaitForExit(1500);
                    }
                    catch
                    {
                        // Ignore.
                    }

                    string detail = LastLogLine();
                    Stop();
                    string message = tunnel
                        ? $"The NetMode full-device tunnel stopped unexpectedly (exit code {exitCode})."
                        : $"The NetMode proxy engine stopped unexpectedly (exit code {exitCode}).";
                    if (detail.Length > 0)
                    {
                        message += " " + detail;
                    }

                    return new CoreStartResult(false, message);
                }

                if (tunnel)
                {
                    // The tunnel has no local listening port; staying alive past
                    // the adapter setup window means it is running.
                    Thread.Sleep(70);
                    continue;
                }

                if (IsPortListening(port))
                {
                    return new CoreStartResult(true, null);
                }

                Thread.Sleep(70);
            }

            if (tunnel)
            {
                return new CoreStartResult(true, null);
            }

            Stop();
            return new CoreStartResult(false, $"The local proxy did not start listening on 127.0.0.1:{port} in time.");
        }
        catch (Exception ex)
        {
            Stop();
            return new CoreStartResult(false, "Could not start netmode-core.exe: " + ex.Message);
        }
    }

    /// <summary>Stops the proxy engine (kills the whole process tree, waits, disposes).</summary>
    public void Stop()
    {
        Process? process;
        lock (_gate)
        {
            process = _process;
            _process = null;
            _controlPort = 0;
            _controlToken = null;
        }

        if (process == null)
        {
            return;
        }

        try
        {
            if (!process.HasExited)
            {
                try
                {
                    process.Kill(entireProcessTree: true);
                }
                catch
                {
                    // Ignore.
                }

                try
                {
                    process.WaitForExit(3000);
                }
                catch
                {
                    // Ignore.
                }
            }
        }
        catch
        {
            // Ignore.
        }

        try
        {
            process.Dispose();
        }
        catch
        {
            // Ignore.
        }
    }

    public void Dispose()
    {
        Stop();
    }

    private void AppendLog(string line)
    {
        if (line.StartsWith(ControlPrefix, StringComparison.Ordinal))
        {
            try
            {
                CoreControlPayload? control = JsonSerializer.Deserialize<CoreControlPayload>(line[ControlPrefix.Length..]);
                if (control != null && control.Port > 0 && !string.IsNullOrEmpty(control.Token))
                {
                    lock (_gate)
                    {
                        _controlPort = control.Port;
                        _controlToken = control.Token;
                    }
                }
            }
            catch
            {
                // A malformed control line must never break the log stream.
            }

            return;
        }

        if (line.StartsWith(StatusPrefix, StringComparison.Ordinal))
        {
            try
            {
                CoreStatusPayload? payload = JsonSerializer.Deserialize<CoreStatusPayload>(line[StatusPrefix.Length..]);
                if (payload != null)
                {
                    CoreStats? stats = null;
                    if (payload.Stats != null)
                    {
                        stats = new CoreStats(
                            payload.Stats.TotalQueries,
                            payload.Stats.BlockedAds,
                            payload.Stats.AllowedByException,
                            payload.Stats.RttSamplesMs ?? Array.Empty<long>(),
                            payload.Stats.BlockedSamples ?? Array.Empty<long>(),
                            payload.Stats.BucketMs,
                            payload.Stats.MemoryOnly);
                    }

                    StatusUpdated?.Invoke(new CoreStatus(
                        payload.Auto,
                        payload.Name ?? string.Empty,
                        payload.Url ?? string.Empty,
                        payload.RttMs,
                        payload.Blocked,
                        payload.Mode ?? string.Empty,
                        payload.RandomSplit,
                        payload.AdBlock,
                        payload.AdBlockProbe,
                        payload.AdBlockAllowlist ?? Array.Empty<string>(),
                        stats,
                        payload.AdBlockCategories?.Ads ?? true,
                        payload.AdBlockCategories?.Tracking ?? true,
                        payload.AdBlockCategories?.Malware ?? true,
                        payload.AdBlockBlocklist ?? Array.Empty<string>()));
                }
            }
            catch
            {
                // A malformed status line must never break the log stream.
            }

            return;
        }

        lock (_gate)
        {
            if (_log.Length > 4000)
            {
                _log.Remove(0, _log.Length - 2000);
            }

            _log.AppendLine(line);
        }
    }

    private string LastLogLine()
    {
        lock (_gate)
        {
            string[] lines = _log.ToString().Split('\n', StringSplitOptions.RemoveEmptyEntries);
            for (int i = lines.Length - 1; i >= 0; i--)
            {
                string text = lines[i].Trim();
                if (text.Length == 0)
                {
                    continue;
                }

                return text.Length > 220 ? text[..220] + "..." : text;
            }

            return string.Empty;
        }
    }

    private static bool IsPortListening(int port)
    {
        try
        {
            IPGlobalProperties properties = IPGlobalProperties.GetIPGlobalProperties();
            foreach (IPEndPoint endpoint in properties.GetActiveTcpListeners())
            {
                if (endpoint.Port != port)
                {
                    continue;
                }

                IPAddress address = endpoint.Address;
                if (address.Equals(IPAddress.Loopback)
                    || address.Equals(IPAddress.Any)
                    || address.Equals(IPAddress.IPv6Loopback)
                    || address.Equals(IPAddress.IPv6Any))
                {
                    return true;
                }
            }
        }
        catch
        {
            // If the table cannot be read, fall back to waiting on the process.
        }

        return false;
    }
}

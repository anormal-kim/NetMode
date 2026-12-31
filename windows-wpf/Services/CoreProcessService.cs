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
    CoreStats? Stats = null);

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
    [JsonPropertyName("stats")] public CoreStatsPayload? Stats { get; set; }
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
            if (config.AdBlockAllowlist.Count > 0)
            {
                startInfo.ArgumentList.Add("--adblock-allow");
                startInfo.ArgumentList.Add(string.Join(",", config.AdBlockAllowlist));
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
                        stats));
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

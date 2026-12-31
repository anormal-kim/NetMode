using System;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.NetworkInformation;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;
using System.Threading;
using NetMode.Models;

namespace NetMode.Services;

public sealed record CoreStartResult(bool Ok, string? Error);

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
    bool AdBlockProbe = false);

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

    /// <summary>Raised on a background thread whenever the engine prints a status line.</summary>
    public event Action<CoreStatus>? StatusUpdated;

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
        if (line.StartsWith(StatusPrefix, StringComparison.Ordinal))
        {
            try
            {
                CoreStatusPayload? payload = JsonSerializer.Deserialize<CoreStatusPayload>(line[StatusPrefix.Length..]);
                if (payload != null)
                {
                    StatusUpdated?.Invoke(new CoreStatus(
                        payload.Auto,
                        payload.Name ?? string.Empty,
                        payload.Url ?? string.Empty,
                        payload.RttMs,
                        payload.Blocked,
                        payload.Mode ?? string.Empty,
                        payload.RandomSplit,
                        payload.AdBlock,
                        payload.AdBlockProbe));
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

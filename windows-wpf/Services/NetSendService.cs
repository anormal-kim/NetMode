using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net.Http;
using System.Text;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

namespace NetMode.Services;

/// <summary>A device discovered on the local network by NetSend.</summary>
public sealed class NetSendPeer
{
    public string Name { get; set; } = string.Empty;
    public string Os { get; set; } = string.Empty;
    public string Ip { get; set; } = string.Empty;
    public int Port { get; set; }
    public string InstanceId { get; set; } = string.Empty;
    public string Source { get; set; } = "lan";
    public string Key { get; set; } = string.Empty;
    public long LastSeen { get; set; }
}

/// <summary>Receiver-side offer / progress snapshot.</summary>
public sealed class NetSendOfferView
{
    public string Id { get; set; } = string.Empty;
    public string Kind { get; set; } = "file";
    public string FromName { get; set; } = string.Empty;
    public string FromOs { get; set; } = string.Empty;
    public string FileName { get; set; } = string.Empty;
    public long Size { get; set; }
    public int Chars { get; set; }
    public long Bytes { get; set; }
    public double Percent { get; set; }
    public long SpeedBps { get; set; }
    public string Pin { get; set; } = string.Empty;
    public string State { get; set; } = string.Empty;
    public long ExpiresAt { get; set; }
    public string? Text { get; set; }
    public string? SafeUrl { get; set; }
    public string? SavedPath { get; set; }
    public string? Error { get; set; }
}

/// <summary>Sender-side transfer snapshot.</summary>
public sealed class NetSendOutgoingView
{
    public string Id { get; set; } = string.Empty;
    public string Kind { get; set; } = "file";
    public string PeerName { get; set; } = string.Empty;
    public string Target { get; set; } = string.Empty;
    public string FileName { get; set; } = string.Empty;
    public long Size { get; set; }
    public int Chars { get; set; }
    public long Bytes { get; set; }
    public double Percent { get; set; }
    public long SpeedBps { get; set; }
    public string Pin { get; set; } = string.Empty;
    public string State { get; set; } = string.Empty;
    public string? Text { get; set; }
    public string? SafeUrl { get; set; }
    public string? Error { get; set; }
    public long StartedAt { get; set; }
}

public sealed class NetSendReceivedView
{
    public string FileName { get; set; } = string.Empty;
    public string Path { get; set; } = string.Empty;
    public long Size { get; set; }
    public long At { get; set; }
}

/// <summary>Full NetSend status snapshot returned by the local daemon.</summary>
public sealed class NetSendStatus
{
    public bool Ok { get; set; }
    public bool Running { get; set; }
    public string DeviceName { get; set; } = string.Empty;
    public string Os { get; set; } = string.Empty;
    public string Version { get; set; } = string.Empty;
    public string InstanceId { get; set; } = string.Empty;
    public int Port { get; set; }
    public int DiscoveryPort { get; set; }
    public bool Discovery { get; set; }
    public int DefaultPort { get; set; }
    public int TimeoutSec { get; set; }
    public List<string> Addresses { get; set; } = new();
    public string DownloadDir { get; set; } = string.Empty;
    public List<NetSendPeer> Peers { get; set; } = new();
    public NetSendOfferView? Incoming { get; set; }
    public NetSendOutgoingView? Outgoing { get; set; }
    public NetSendReceivedView? LastReceived { get; set; }
    public string? Error { get; set; }
}

/// <summary>One breach source from the LeakCheck result.</summary>
public sealed class BreachWatchSource
{
    public string Name { get; set; } = string.Empty;
    public string Date { get; set; } = string.Empty;
}

public sealed class BreachWatchAlert
{
    public int Found { get; set; }
    public int Previous { get; set; }
    public int NewCount { get; set; }
    public List<BreachWatchSource> Sources { get; set; } = new();
    public long At { get; set; }
}

/// <summary>Daily email breach watch state (#13).</summary>
public sealed class BreachWatchStatus
{
    public bool Ok { get; set; }
    public bool Registered { get; set; }
    public bool Enabled { get; set; }
    public string Email { get; set; } = string.Empty;
    public long LastChecked { get; set; }
    public long LastAttempt { get; set; }
    public int LastFound { get; set; }
    public int LastSources { get; set; }
    public long NextCheckAt { get; set; }
    public bool Due { get; set; }
    public int IntervalHours { get; set; }
    public BreachWatchAlert? Alert { get; set; }
    public string Attribution { get; set; } = "Powered by LeakCheck";
    public string AttributionUrl { get; set; } = "https://leakcheck.io";
}

/// <summary>Outcome of a BreachWatchCheckIfDue call.</summary>
public sealed class BreachWatchCheck
{
    public bool Ok { get; set; }
    public bool Checked { get; set; }
    public string? Reason { get; set; }
    public bool Alert { get; set; }
    public int Found { get; set; }
    public int Previous { get; set; }
    public string? Error { get; set; }
}

/// <summary>Small action response {"ok":bool,"error":"..."}.</summary>
public sealed class CoreActionResponse
{
    public bool Ok { get; set; }
    public string? Error { get; set; }
}

/// <summary>
/// Launches and talks to the always-on local NetSend + breach-watch daemon
/// (netmode-core.exe --netsend-daemon). The daemon listens on 127.0.0.1 with a
/// random per-run token printed on its stdout CONTROL line, owns the UDP
/// discovery beacon (53318), the encrypted transfer listener (53319), the
/// daily breach-watch state file and its 24-hour check loop. Nothing leaves
/// this machine except NetSend transfers on the LAN and, only when the user
/// enabled the breach watch, the SHA-256 email hash sent to LeakCheck.
/// </summary>
public sealed class NetSendService : IDisposable
{
    private const string ControlPrefix = "[NetMode] CONTROL ";
    private const string ControlTokenHeader = "X-NetMode-Token";

    private static readonly JsonSerializerOptions JsonOptions = new()
    {
        PropertyNameCaseInsensitive = true,
    };

    private readonly HttpClient _http = new() { Timeout = TimeSpan.FromSeconds(4) };
    private readonly HttpClient _longHttp = new() { Timeout = TimeSpan.FromSeconds(30) };
    private readonly SemaphoreSlim _startLock = new(1, 1);
    private Process? _process;
    private volatile int _port;
    private string? _token;

    public bool IsRunning => _port > 0 && !string.IsNullOrEmpty(_token);

    /// <summary>Raised when the daemon exits unexpectedly.</summary>
    public event Action? Exited;

    /// <summary>
    /// Starts netmode-core.exe --netsend-daemon once and waits until it prints
    /// its loopback control endpoint. Safe to call repeatedly.
    /// </summary>
    public async Task<bool> EnsureStartedAsync()
    {
        if (IsRunning)
        {
            return true;
        }
        await _startLock.WaitAsync().ConfigureAwait(false);
        try
        {
            if (IsRunning)
            {
                return true;
            }
            string exe = CoreProcessService.CoreExePath;
            if (!File.Exists(exe))
            {
                return false;
            }
            string downloadDir = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), "Downloads", "NetSend");
            string dataDir = Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "NetMode");
            var startInfo = new ProcessStartInfo
            {
                FileName = exe,
                WorkingDirectory = AppContext.BaseDirectory,
                UseShellExecute = false,
                CreateNoWindow = true,
                RedirectStandardOutput = true,
                RedirectStandardError = true,
            };
            startInfo.ArgumentList.Add("--netsend-daemon");
            startInfo.ArgumentList.Add("--device-name");
            startInfo.ArgumentList.Add(Environment.MachineName);
            startInfo.ArgumentList.Add("--os");
            startInfo.ArgumentList.Add("windows");
            startInfo.ArgumentList.Add("--download-dir");
            startInfo.ArgumentList.Add(downloadDir);
            startInfo.ArgumentList.Add("--data-dir");
            startInfo.ArgumentList.Add(dataDir);

            var ready = new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
            var process = new Process { StartInfo = startInfo, EnableRaisingEvents = true };
            process.OutputDataReceived += (_, e) =>
            {
                if (e.Data == null || !e.Data.StartsWith(ControlPrefix, StringComparison.Ordinal))
                {
                    return;
                }
                try
                {
                    using JsonDocument doc = JsonDocument.Parse(e.Data[ControlPrefix.Length..]);
                    JsonElement root = doc.RootElement;
                    if (root.TryGetProperty("port", out JsonElement portEl) &&
                        root.TryGetProperty("token", out JsonElement tokenEl))
                    {
                        int port = portEl.GetInt32();
                        string token = tokenEl.GetString() ?? string.Empty;
                        if (port > 0 && token.Length > 0)
                        {
                            _token = token;
                            _port = port;
                            ready.TrySetResult(true);
                        }
                    }
                }
                catch
                {
                    // A malformed control line must never break the app.
                }
            };
            process.ErrorDataReceived += (_, _) => { };
            process.Exited += (_, _) =>
            {
                if (ReferenceEquals(_process, process))
                {
                    _port = 0;
                    _token = null;
                    Exited?.Invoke();
                }
            };
            if (!process.Start())
            {
                process.Dispose();
                return false;
            }
            _process = process;
            process.BeginOutputReadLine();
            process.BeginErrorReadLine();
            using var cts = new CancellationTokenSource(TimeSpan.FromSeconds(8));
            using (cts.Token.Register(() => ready.TrySetResult(false)))
            {
                await ready.Task.ConfigureAwait(false);
            }
            return IsRunning;
        }
        catch
        {
            return false;
        }
        finally
        {
            _startLock.Release();
        }
    }

    /// <summary>Stops the daemon process (used on app exit).</summary>
    public void Stop()
    {
        Process? process = _process;
        _process = null;
        _port = 0;
        _token = null;
        if (process == null)
        {
            return;
        }
        try
        {
            if (!process.HasExited)
            {
                process.Kill(entireProcessTree: true);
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
        _http.Dispose();
        _longHttp.Dispose();
        _startLock.Dispose();
    }

    private async Task<string?> RequestAsync(HttpMethod method, string path, string? jsonBody = null, bool longTimeout = false)
    {
        if (!IsRunning)
        {
            return null;
        }
        int port = _port;
        string token = _token!;
        try
        {
            using var request = new HttpRequestMessage(method, "http://127.0.0.1:" + port + path);
            request.Headers.TryAddWithoutValidation(ControlTokenHeader, token);
            if (jsonBody != null)
            {
                request.Content = new StringContent(jsonBody, Encoding.UTF8, "application/json");
            }
            HttpClient client = longTimeout ? _longHttp : _http;
            using HttpResponseMessage response = await client.SendAsync(request).ConfigureAwait(false);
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

    private static T? Deserialize<T>(string? raw) where T : class
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }
        try
        {
            return JsonSerializer.Deserialize<T>(raw, JsonOptions);
        }
        catch
        {
            return null;
        }
    }

    public async Task<NetSendStatus?> GetStatusAsync()
    {
        return Deserialize<NetSendStatus>(await RequestAsync(HttpMethod.Get, "/netsend/status").ConfigureAwait(false));
    }

    public Task<string?> SendFileAsync(string target, string path)
    {
        string body = JsonSerializer.Serialize(new { target, path });
        return RequestAsync(HttpMethod.Post, "/netsend/send", body);
    }

    public Task<string?> SendTextAsync(string target, string text)
    {
        string body = JsonSerializer.Serialize(new { target, text });
        return RequestAsync(HttpMethod.Post, "/netsend/send-text", body);
    }

    public Task<string?> RespondAsync(bool accept)
    {
        string body = JsonSerializer.Serialize(new { accept });
        return RequestAsync(HttpMethod.Post, "/netsend/respond", body);
    }

    public Task<string?> CancelAsync()
    {
        return RequestAsync(HttpMethod.Post, "/netsend/cancel", "{}");
    }

    public Task<string?> RefreshAsync()
    {
        return RequestAsync(HttpMethod.Post, "/netsend/refresh", "{}");
    }

    public Task<string?> ClearFinishedAsync()
    {
        return RequestAsync(HttpMethod.Post, "/netsend/clear", "{}");
    }

    public async Task<CoreActionResponse?> ParseActionAsync(Task<string?> pending)
    {
        return Deserialize<CoreActionResponse>(await pending.ConfigureAwait(false));
    }

    // ---- Daily email breach watch (#13) ----------------------------------

    public async Task<BreachWatchStatus?> GetBreachWatchAsync()
    {
        return Deserialize<BreachWatchStatus>(await RequestAsync(HttpMethod.Get, "/breach-watch/status").ConfigureAwait(false));
    }

    public async Task<BreachWatchStatus?> RegisterBreachWatchAsync(string email, bool enabled)
    {
        string body = JsonSerializer.Serialize(new { email, enabled });
        return Deserialize<BreachWatchStatus>(
            await RequestAsync(HttpMethod.Post, "/breach-watch/register", body).ConfigureAwait(false));
    }

    public async Task<BreachWatchStatus?> SetBreachWatchEnabledAsync(bool enabled)
    {
        string body = JsonSerializer.Serialize(new { enabled });
        return Deserialize<BreachWatchStatus>(
            await RequestAsync(HttpMethod.Post, "/breach-watch/enabled", body).ConfigureAwait(false));
    }

    public async Task<BreachWatchStatus?> RemoveBreachWatchAsync()
    {
        return Deserialize<BreachWatchStatus>(
            await RequestAsync(HttpMethod.Post, "/breach-watch/remove", "{}").ConfigureAwait(false));
    }

    public async Task<BreachWatchCheck?> CheckBreachWatchAsync()
    {
        return Deserialize<BreachWatchCheck>(
            await RequestAsync(HttpMethod.Post, "/breach-watch/check", "{}", longTimeout: true).ConfigureAwait(false));
    }

    public async Task<BreachWatchStatus?> AckBreachWatchAsync()
    {
        return Deserialize<BreachWatchStatus>(
            await RequestAsync(HttpMethod.Post, "/breach-watch/ack", "{}").ConfigureAwait(false));
    }
}

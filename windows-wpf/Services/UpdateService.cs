using System;
using System.Diagnostics;
using System.IO;
using System.Net;
using System.Net.Http;
using System.Reflection;
using System.Text.Json;
using System.Threading;
using System.Threading.Tasks;

using Localization = NetMode.Services.Localization;

namespace NetMode.Services;

public enum UpdateStatus
{
    Idle,
    Checking,
    Available,
    UpToDate,
    NoRelease,
    Error,
}

public sealed record UpdateResult(
    UpdateStatus Status,
    string? Latest,
    string? ReleaseUrl,
    string? Message,
    string? SetupUrl = null,
    string? SetupSha256 = null);

/// <summary>Outcome of downloading (and verifying) the update installer.</summary>
public enum InstallerDownloadStatus
{
    Ok,
    InvalidUrl,
    DownloadFailed,
    TooSmall,
    MissingExpectedChecksum,
    ChecksumMismatch,
}

/// <summary>
/// Result of <see cref="UpdateService.DownloadInstallerAsync"/>. Path is set
/// only for Ok; on every failure the partially/fully downloaded file has
/// already been deleted and must never be executed.
/// </summary>
public sealed record InstallerDownloadResult(InstallerDownloadStatus Status, string? Path = null);

/// <summary>
/// GitHub Releases update check for the WPF app. The only URL it will ever open
/// in a browser is under https://github.com/anormal-kim/NetMode/.
/// </summary>
public static class UpdateService
{
    /// <summary>
    /// Derived from the assembly version (set by NetMode.Wpf.csproj) so the
    /// Windows version can never drift out of sync with the release again.
    /// Falls back to v0.5.7 when version metadata is unavailable.
    /// </summary>
    public static readonly string CurrentVersion = ResolveCurrentVersion();

    public const string ReleaseApiUrl = "https://api.github.com/repos/anormal-kim/NetMode/releases/latest";
    public const string ReleasesUrl = "https://github.com/anormal-kim/NetMode/releases";
    public const string RepoUrl = "https://github.com/anormal-kim/NetMode";
    private const string AllowedReleasePrefix = "https://github.com/anormal-kim/NetMode/";
    private const string AllowedDownloadPrefix = "https://github.com/anormal-kim/NetMode/releases/download/";
    private const string InstallerAssetName = "NetMode-Setup.exe";

    private static string ResolveCurrentVersion()
    {
        try
        {
            Version? version = Assembly.GetExecutingAssembly().GetName().Version;
            if (version != null && version.Major > 0)
            {
                return "v" + version.Major + "." + version.Minor + "." + Math.Max(version.Build, 0);
            }
        }
        catch
        {
            // Fall through to the compile-time fallback below.
        }

        return "v0.5.7";
    }

    private static readonly HttpClient Http = CreateClient();

    private static HttpClient CreateClient()
    {
        // UseProxy=false: the update check must work independently of NetMode's own proxy.
        var handler = new SocketsHttpHandler
        {
            UseProxy = false,
            AllowAutoRedirect = true,
        };
        var client = new HttpClient(handler)
        {
            Timeout = TimeSpan.FromSeconds(8),
        };
        return client;
    }

    public static async Task<UpdateResult> CheckAsync(CancellationToken cancellationToken = default)
    {
        try
        {
            using var request = new HttpRequestMessage(HttpMethod.Get, ReleaseApiUrl);
            request.Headers.TryAddWithoutValidation("Accept", "application/vnd.github+json");
            request.Headers.TryAddWithoutValidation("User-Agent", "NetMode/" + CurrentVersion);
            request.Headers.TryAddWithoutValidation("X-GitHub-Api-Version", "2022-11-28");

            using HttpResponseMessage response = await Http
                .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
                .ConfigureAwait(false);

            if (response.StatusCode == HttpStatusCode.NotFound)
            {
                return new UpdateResult(UpdateStatus.NoRelease, null, null, null);
            }

            if (!response.IsSuccessStatusCode)
            {
                return new UpdateResult(
                    UpdateStatus.Error,
                    null,
                    null,
                    "GitHub API returned HTTP " + (int)response.StatusCode + ".");
            }

            await using var stream = await response.Content.ReadAsStreamAsync(cancellationToken).ConfigureAwait(false);
            using JsonDocument document = await JsonDocument
                .ParseAsync(stream, cancellationToken: cancellationToken)
                .ConfigureAwait(false);

            string? tag = null;
            string? htmlUrl = null;
            string? setupUrl = null;
            string? setupDigest = null;
            string? releaseBody = null;
            if (document.RootElement.ValueKind == JsonValueKind.Object)
            {
                if (document.RootElement.TryGetProperty("body", out JsonElement bodyElement)
                    && bodyElement.ValueKind == JsonValueKind.String)
                {
                    releaseBody = bodyElement.GetString();
                }

                if (document.RootElement.TryGetProperty("tag_name", out JsonElement tagElement)
                    && tagElement.ValueKind == JsonValueKind.String)
                {
                    tag = tagElement.GetString()?.Trim();
                }

                if (document.RootElement.TryGetProperty("html_url", out JsonElement urlElement)
                    && urlElement.ValueKind == JsonValueKind.String)
                {
                    htmlUrl = urlElement.GetString()?.Trim();
                }

                if (document.RootElement.TryGetProperty("assets", out JsonElement assetsElement)
                    && assetsElement.ValueKind == JsonValueKind.Array)
                {
                    foreach (JsonElement asset in assetsElement.EnumerateArray())
                    {
                        if (asset.ValueKind != JsonValueKind.Object)
                        {
                            continue;
                        }

                        string? name = asset.TryGetProperty("name", out JsonElement nameElement)
                            && nameElement.ValueKind == JsonValueKind.String
                            ? nameElement.GetString()
                            : null;
                        string? url = asset.TryGetProperty("browser_download_url", out JsonElement downloadElement)
                            && downloadElement.ValueKind == JsonValueKind.String
                            ? downloadElement.GetString()?.Trim()
                            : null;
                        if (string.Equals(name, InstallerAssetName, StringComparison.OrdinalIgnoreCase)
                            && IsAllowedDownloadUrl(url))
                        {
                            setupUrl = url;
                            // GitHub's asset "digest" field is the primary
                            // trusted checksum ("sha256:<64 hex>"); the
                            // release body is only a fallback.
                            setupDigest = asset.TryGetProperty("digest", out JsonElement digestElement)
                                && digestElement.ValueKind == JsonValueKind.String
                                ? digestElement.GetString()
                                : null;
                            break;
                        }
                    }
                }
            }

            if (string.IsNullOrEmpty(tag))
            {
                return new UpdateResult(UpdateStatus.Error, null, null, "The release response had no version tag.");
            }

            if (CompareVersions(tag!, CurrentVersion) > 0)
            {
                // Expected SHA-256 for the installer: asset digest first, then
                // a checksum line in the release body naming the exact asset.
                string? expectedSha256 = UpdateIntegrity.ParseAssetDigest(setupDigest)
                    ?? UpdateIntegrity.ParseChecksumFromReleaseBody(releaseBody, InstallerAssetName);
                return new UpdateResult(UpdateStatus.Available, tag, htmlUrl, null, setupUrl, expectedSha256);
            }

            return new UpdateResult(UpdateStatus.UpToDate, tag, htmlUrl, null);
        }
        catch
        {
            return new UpdateResult(
                UpdateStatus.Error,
                null,
                null,
                "Could not reach GitHub. Check your connection and try again.");
        }
    }

    public static string StatusLabel(UpdateResult result)
    {
        switch (result.Status)
        {
            case UpdateStatus.Checking:
                return Localization.T("Checking GitHub releases...");
            case UpdateStatus.Available:
                return Localization.F("Update available: {0}", result.Latest ?? string.Empty);
            case UpdateStatus.UpToDate:
                return result.Latest == null ? Localization.T("Up to date.") : Localization.F("Up to date ({0}).", result.Latest);
            case UpdateStatus.NoRelease:
                return Localization.T("No published release yet.");
            case UpdateStatus.Error:
                return string.IsNullOrEmpty(result.Message) ? Localization.T("Could not check for updates.") : result.Message!;
            default:
                return Localization.T("Not checked yet.");
        }
    }

    /// <summary>
    /// Only HTTPS URLs inside the NetMode GitHub area may ever be opened,
    /// plus the bare repository home and releases page.
    /// </summary>
    public static bool IsAllowedUrl(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return false;
        }

        string url = raw.Trim();
        if (url == RepoUrl || url == ReleasesUrl)
        {
            return true;
        }

        if (!url.StartsWith(AllowedReleasePrefix, StringComparison.Ordinal))
        {
            return false;
        }

        if (!Uri.TryCreate(url, UriKind.Absolute, out Uri? uri))
        {
            return false;
        }

        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (!string.Equals(uri.Host, "github.com", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (!string.IsNullOrEmpty(uri.UserInfo))
        {
            return false;
        }

        string path = uri.AbsolutePath;
        if (!path.StartsWith("/anormal-kim/NetMode/", StringComparison.Ordinal))
        {
            return false;
        }

        if (path.Contains("..", StringComparison.Ordinal))
        {
            return false;
        }

        return true;
    }

    /// <summary>
    /// Only HTTPS GitHub release download URLs for this repository may be
    /// downloaded and run as the NetMode installer.
    /// </summary>
    public static bool IsAllowedDownloadUrl(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return false;
        }

        string url = raw.Trim();
        if (!url.StartsWith(AllowedDownloadPrefix, StringComparison.Ordinal))
        {
            return false;
        }

        if (!Uri.TryCreate(url, UriKind.Absolute, out Uri? uri))
        {
            return false;
        }

        if (!string.Equals(uri.Scheme, Uri.UriSchemeHttps, StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (!string.Equals(uri.Host, "github.com", StringComparison.OrdinalIgnoreCase))
        {
            return false;
        }

        if (!string.IsNullOrEmpty(uri.UserInfo) || uri.AbsolutePath.Contains("..", StringComparison.Ordinal))
        {
            return false;
        }

        return uri.AbsolutePath.StartsWith("/anormal-kim/NetMode/releases/download/", StringComparison.Ordinal);
    }

    /// <summary>
    /// Downloads the allowlisted installer to the temp folder and verifies its
    /// SHA-256 checksum BEFORE it can be executed. The expected digest must be
    /// present (from the GitHub release asset digest or release body); when it
    /// is missing, the download fails, the file is too small or the checksum
    /// does not match, the downloaded file is deleted and the status explains
    /// why. Nothing is ever launched from here.
    /// </summary>
    public static async Task<InstallerDownloadResult> DownloadInstallerAsync(
        string? url,
        string? expectedSha256,
        CancellationToken cancellationToken = default)
    {
        if (!IsAllowedDownloadUrl(url))
        {
            return new InstallerDownloadResult(InstallerDownloadStatus.InvalidUrl);
        }

        string? expected = UpdateIntegrity.NormalizeSha256Hex(expectedSha256);
        if (expected == null)
        {
            // No published checksum: refuse to download or run anything.
            return new InstallerDownloadResult(InstallerDownloadStatus.MissingExpectedChecksum);
        }

        string target = Path.Combine(
            Path.GetTempPath(),
            "NetMode-Setup-" + CurrentVersion.TrimStart('v') + ".exe");
        try
        {
            using var handler = new SocketsHttpHandler
            {
                UseProxy = false,
                AllowAutoRedirect = true,
            };
            using var client = new HttpClient(handler)
            {
                Timeout = TimeSpan.FromMinutes(3),
            };
            using var request = new HttpRequestMessage(HttpMethod.Get, url!.Trim());
            request.Headers.TryAddWithoutValidation("User-Agent", "NetMode/" + CurrentVersion);
            using HttpResponseMessage response = await client
                .SendAsync(request, HttpCompletionOption.ResponseHeadersRead, cancellationToken)
                .ConfigureAwait(false);
            if (!response.IsSuccessStatusCode)
            {
                return new InstallerDownloadResult(InstallerDownloadStatus.DownloadFailed);
            }

            await using (Stream input = await response.Content.ReadAsStreamAsync(cancellationToken).ConfigureAwait(false))
            await using (var output = new FileStream(target, FileMode.Create, FileAccess.Write, FileShare.None, 81920, true))
            {
                await input.CopyToAsync(output, cancellationToken).ConfigureAwait(false);
            }

            var info = new FileInfo(target);
            if (!info.Exists || info.Length < 1024 * 1024)
            {
                TryDeleteFile(target);
                return new InstallerDownloadResult(InstallerDownloadStatus.TooSmall);
            }

            // Verify the SHA-256 of what was actually written to disk, before
            // the file is ever handed to the launcher.
            if (!UpdateIntegrity.VerifyFileSha256(target, expected))
            {
                TryDeleteFile(target);
                return new InstallerDownloadResult(InstallerDownloadStatus.ChecksumMismatch);
            }

            return new InstallerDownloadResult(InstallerDownloadStatus.Ok, target);
        }
        catch
        {
            TryDeleteFile(target);
            return new InstallerDownloadResult(InstallerDownloadStatus.DownloadFailed);
        }
    }

    private static void TryDeleteFile(string path)
    {
        try
        {
            if (File.Exists(path))
            {
                File.Delete(path);
            }
        }
        catch
        {
            // Best effort: the caller never executes a failed download anyway.
        }
    }

    public static bool OpenInBrowser(string url)
    {
        if (!IsAllowedUrl(url))
        {
            return false;
        }

        try
        {
            Process.Start(new ProcessStartInfo(url) { UseShellExecute = true });
            return true;
        }
        catch
        {
            return false;
        }
    }

    // ---------------------------------------------------------------------
    // Semantic version parsing and comparison (same rules as core/update.go)
    // ---------------------------------------------------------------------

    private readonly record struct SemVer(int Major, int Minor, int Patch, string[] Pre);

    private static bool TryParseSemVer(string? raw, out SemVer version)
    {
        version = default;
        if (raw == null)
        {
            return false;
        }

        string s = raw.Trim();
        if (s.Length > 0 && (s[0] == 'v' || s[0] == 'V'))
        {
            s = s[1..];
        }

        if (s.Length == 0)
        {
            return false;
        }

        int plus = s.IndexOf('+');
        if (plus >= 0)
        {
            s = s[..plus];
            if (s.Length == 0)
            {
                return false;
            }
        }

        string[] pre = Array.Empty<string>();
        int dash = s.IndexOf('-');
        if (dash >= 0)
        {
            string prePart = s[(dash + 1)..];
            s = s[..dash];
            if (prePart.Length == 0)
            {
                return false;
            }

            pre = prePart.Split('.');
            foreach (string id in pre)
            {
                if (id.Length == 0)
                {
                    return false;
                }
            }
        }

        string[] parts = s.Split('.');
        if (parts.Length < 1 || parts.Length > 3)
        {
            return false;
        }

        var numbers = new int[3];
        for (int i = 0; i < parts.Length; i++)
        {
            string part = parts[i];
            if (part.Length == 0)
            {
                return false;
            }

            foreach (char ch in part)
            {
                if (ch < '0' || ch > '9')
                {
                    return false;
                }
            }

            if (!int.TryParse(part, out numbers[i]))
            {
                return false;
            }
        }

        version = new SemVer(numbers[0], numbers[1], numbers[2], pre);
        return true;
    }

    private static int CompareVersions(string a, string b)
    {
        if (!TryParseSemVer(a, out SemVer pa) || !TryParseSemVer(b, out SemVer pb))
        {
            return 0;
        }

        int c = pa.Major.CompareTo(pb.Major);
        if (c != 0)
        {
            return Math.Sign(c);
        }

        c = pa.Minor.CompareTo(pb.Minor);
        if (c != 0)
        {
            return Math.Sign(c);
        }

        c = pa.Patch.CompareTo(pb.Patch);
        if (c != 0)
        {
            return Math.Sign(c);
        }

        bool aHasPre = pa.Pre.Length > 0;
        bool bHasPre = pb.Pre.Length > 0;
        if (!aHasPre && !bHasPre)
        {
            return 0;
        }

        if (!aHasPre)
        {
            return 1;
        }

        if (!bHasPre)
        {
            return -1;
        }

        int count = Math.Min(pa.Pre.Length, pb.Pre.Length);
        for (int i = 0; i < count; i++)
        {
            c = ComparePreIdentifier(pa.Pre[i], pb.Pre[i]);
            if (c != 0)
            {
                return c;
            }
        }

        return pa.Pre.Length.CompareTo(pb.Pre.Length);
    }

    private static int ComparePreIdentifier(string a, string b)
    {
        bool aNumeric = IsNumeric(a);
        bool bNumeric = IsNumeric(b);
        if (aNumeric && bNumeric)
        {
            if (long.TryParse(a, out long x) && long.TryParse(b, out long y))
            {
                return x.CompareTo(y);
            }

            return string.CompareOrdinal(a, b);
        }

        if (aNumeric)
        {
            return -1;
        }

        if (bNumeric)
        {
            return 1;
        }

        return Math.Sign(string.CompareOrdinal(a, b));
    }

    private static bool IsNumeric(string s)
    {
        if (s.Length == 0)
        {
            return false;
        }

        foreach (char ch in s)
        {
            if (ch < '0' || ch > '9')
            {
                return false;
            }
        }

        return true;
    }
}

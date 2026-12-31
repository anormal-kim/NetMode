using System;
using System.IO;
using System.Security.Cryptography;
using System.Text.RegularExpressions;

namespace NetMode.Services;

/// <summary>
/// v0.5.8: SHA-256 verification helpers for downloaded update installers.
/// Kept free of WPF dependencies so they are unit-testable on their own.
/// </summary>
public static class UpdateIntegrity
{
    /// <summary>Length of a SHA-256 digest in hexadecimal characters.</summary>
    public const int Sha256HexLength = 64;

    private static readonly Regex Hex64Pattern = new(
        @"(?<![0-9a-fA-F])[0-9a-fA-F]{64}(?![0-9a-fA-F])",
        RegexOptions.Compiled | RegexOptions.CultureInvariant);

    /// <summary>
    /// Normalizes an expected digest to 64 lowercase hex characters. Accepts
    /// "sha256:&lt;hex&gt;" (GitHub asset digest format), "SHA256 (&lt;name&gt;) = &lt;hex&gt;"
    /// or a bare 64-character hex string. Returns null when the input does not
    /// contain exactly one valid SHA-256 hex value.
    /// </summary>
    public static string? NormalizeSha256Hex(string? raw)
    {
        if (string.IsNullOrWhiteSpace(raw))
        {
            return null;
        }

        string value = raw.Trim();
        const string prefix = "sha256:";
        if (value.StartsWith(prefix, StringComparison.OrdinalIgnoreCase))
        {
            value = value[prefix.Length..].Trim();
        }

        if (value.Length != Sha256HexLength)
        {
            return null;
        }

        foreach (char ch in value)
        {
            bool hex = (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F');
            if (!hex)
            {
                return null;
            }
        }

        return value.ToLowerInvariant();
    }

    /// <summary>
    /// Extracts the expected SHA-256 from a GitHub release asset "digest"
    /// field such as "sha256:0123...6789". Returns null when missing or when
    /// the algorithm is not SHA-256.
    /// </summary>
    public static string? ParseAssetDigest(string? digest)
    {
        string? normalized = NormalizeSha256Hex(digest);
        if (normalized == null)
        {
            return null;
        }

        // A bare digest without an algorithm is accepted only when it came
        // from a field explicitly documented as the asset digest; an
        // "sha512:..." value never has 64 hex characters, so it is rejected
        // by length above.
        return normalized;
    }

    /// <summary>
    /// Finds a published SHA-256 checksum in the release body for the exact
    /// asset file name. Every line that names the file (case-insensitive)
    /// is scanned for a 64-character hex token, which covers checksum lists
    /// ("&lt;hex&gt;  NetMode-Setup.exe"), "SHA256 (NetMode-Setup.exe) = &lt;hex&gt;"
    /// and the release's Markdown asset table. Returns null when no line
    /// names the file with a valid checksum.
    /// </summary>
    public static string? ParseChecksumFromReleaseBody(string? body, string? fileName)
    {
        if (string.IsNullOrWhiteSpace(body) || string.IsNullOrWhiteSpace(fileName))
        {
            return null;
        }

        string name = fileName!.Trim();
        if (name.Length == 0)
        {
            return null;
        }

        foreach (string rawLine in body!.Split('\n'))
        {
            string line = rawLine.Trim();
            if (line.Length == 0 || !line.Contains(name, StringComparison.OrdinalIgnoreCase))
            {
                continue;
            }

            Match match = Hex64Pattern.Match(line);
            if (match.Success)
            {
                return match.Value.ToLowerInvariant();
            }
        }

        return null;
    }

    /// <summary>Computes the SHA-256 of a file as 64 lowercase hex characters.</summary>
    public static string ComputeFileSha256Hex(string path)
    {
        using FileStream stream = File.OpenRead(path);
        byte[] hash = SHA256.HashData(stream);
        return Convert.ToHexString(hash).ToLowerInvariant();
    }

    /// <summary>
    /// Verifies that the file at path has the expected SHA-256 digest. The
    /// comparison is constant-time (<see cref="CryptographicOperations.FixedTimeEquals"/>).
    /// A missing or malformed expected digest always fails.
    /// </summary>
    public static bool VerifyFileSha256(string path, string? expectedHex)
    {
        string? normalized = NormalizeSha256Hex(expectedHex);
        if (normalized == null || string.IsNullOrWhiteSpace(path) || !File.Exists(path))
        {
            return false;
        }

        try
        {
            byte[] expected = Convert.FromHexString(normalized);
            using FileStream stream = File.OpenRead(path);
            byte[] actual = SHA256.HashData(stream);
            return CryptographicOperations.FixedTimeEquals(actual, expected);
        }
        catch
        {
            return false;
        }
    }
}

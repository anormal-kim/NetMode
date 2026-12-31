using System;
using System.Collections.Generic;
using System.Net;
using System.Text.RegularExpressions;

namespace NetMode.Models;

/// <summary>
/// Rules for the user's ad-block exceptions ("Allowed sites"). Mirrors
/// core.NormalizeAllowDomain in the Go engine: lowercases the input, strips a
/// scheme, path, port and leading "*."/"." and rejects anything that is not a
/// usable domain name. Allowing example.com also allows sub.example.com.
/// </summary>
public static class AdBlockAllowlist
{
    private static readonly Regex LabelPattern = new("^[a-z0-9_-]{1,63}$", RegexOptions.Compiled);

    /// <summary>Canonical host ("example.com") or null when raw is not usable.</summary>
    public static string? NormalizeDomain(string? raw)
    {
        string s = (raw ?? string.Empty).Trim().ToLowerInvariant();
        if (s.Length == 0)
        {
            return null;
        }

        if (s.Contains("://", StringComparison.Ordinal))
        {
            if (!Uri.TryCreate(s, UriKind.Absolute, out Uri? uri) || string.IsNullOrEmpty(uri.Host))
            {
                return null;
            }

            s = uri.Host.ToLowerInvariant();
        }

        int cut = s.IndexOfAny(new[] { '/', '?', '#' });
        if (cut >= 0)
        {
            s = s[..cut];
        }

        int colon = s.LastIndexOf(':');
        if (colon >= 0 && s.IndexOf(':') == colon && colon + 1 < s.Length)
        {
            bool digits = true;
            for (int i = colon + 1; i < s.Length; i++)
            {
                if (!char.IsDigit(s[i]))
                {
                    digits = false;
                    break;
                }
            }

            if (digits)
            {
                s = s[..colon];
            }
        }

        if (s.StartsWith("*.", StringComparison.Ordinal))
        {
            s = s[2..];
        }

        s = s.TrimStart('.').Trim('[', ']').TrimEnd('.');
        if (s.Length == 0 || s.Length > 253 || s.Contains("..", StringComparison.Ordinal))
        {
            return null;
        }

        if (IPAddress.TryParse(s, out _))
        {
            return null;
        }

        string[] labels = s.Split('.');
        if (labels.Length < 2)
        {
            return null;
        }

        foreach (string label in labels)
        {
            if (!LabelPattern.IsMatch(label))
            {
                return null;
            }
        }

        return s;
    }

    /// <summary>True when host equals parent or is a subdomain of it.</summary>
    public static bool Covers(string parent, string host) =>
        host.Equals(parent, StringComparison.Ordinal)
        || host.EndsWith("." + parent, StringComparison.Ordinal);

    /// <summary>
    /// Normalizes a list: invalid entries are dropped, duplicates removed and
    /// entries already covered by a shorter parent entry omitted. Sorted.
    /// </summary>
    public static List<string> Normalize(IEnumerable<string>? domains)
    {
        var set = new SortedSet<string>(StringComparer.Ordinal);
        if (domains != null)
        {
            foreach (string raw in domains)
            {
                string? normalized = NormalizeDomain(raw);
                if (normalized != null)
                {
                    set.Add(normalized);
                }
            }
        }

        var result = new List<string>();
        foreach (string domain in set)
        {
            bool covered = false;
            string current = domain;
            while (true)
            {
                int dot = current.IndexOf('.');
                if (dot < 0 || dot + 1 >= current.Length || !current[(dot + 1)..].Contains('.'))
                {
                    break;
                }

                current = current[(dot + 1)..];
                if (set.Contains(current))
                {
                    covered = true;
                    break;
                }
            }

            if (!covered)
            {
                result.Add(domain);
            }
        }

        return result;
    }

    /// <summary>
    /// Adds one domain to the list. Returns true when the list changed: an
    /// entry already covered by an existing entry is ignored, and a new parent
    /// entry replaces the covered children.
    /// </summary>
    public static bool TryAdd(List<string> list, string? raw)
    {
        string? normalized = NormalizeDomain(raw);
        if (normalized == null)
        {
            return false;
        }

        foreach (string existing in list)
        {
            if (Covers(existing, normalized))
            {
                return false;
            }
        }

        list.RemoveAll(existing => Covers(normalized, existing));
        list.Add(normalized);
        list.Sort(StringComparer.Ordinal);
        return true;
    }
}

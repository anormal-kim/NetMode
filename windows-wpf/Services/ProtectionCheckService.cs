using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Linq;

namespace NetMode.Services;

public enum ProtectionStatus
{
    Pass,
    Warn,
    Fail,
}

/// <summary>One scored line of the one-tap protection self-check (25 points each).</summary>
public sealed record ProtectionItem(
    string Title,
    string Detail,
    ProtectionStatus Status,
    int Points,
    int MaxPoints = ProtectionCheckService.PointsPerCheck);

public sealed record ProtectionReport(IReadOnlyList<ProtectionItem> Items)
{
    public int Score => Items.Sum(item => item.Points);

    public int MaxScore => Items.Sum(item => item.MaxPoints);
}

/// <summary>Live state read from the main window right before a check run.</summary>
public sealed class ProtectionCheckInput
{
    public bool Connected { get; init; }

    public bool ActiveTunnel { get; init; }

    public string Mode { get; init; } = "doh";

    public bool RandomSplit { get; init; } = true;

    public bool AdBlock { get; init; } = true;

    public CoreStatus? CoreStatus { get; init; }
}

/// <summary>
/// One-tap protection self-check: four honest checks worth 25 points each.
///
///  1. Encrypted DNS (DoH): the live engine status reports an active DoH
///     resolver with a measured round-trip time (the engine re-races every
///     second while connected).
///  2. SNI protection: SNI Split or ECH mode is active (DoH mode encrypts DNS
///     only, so it scores no points here), including the random split state.
///  3. Ad &amp; tracker blocking: the toggle is on and the embedded blocklist
///     covers a known ad domain. The probe runs a local-only check of the
///     bundled core binary (no network traffic).
///  4. Leak &amp; tunnel scope: full-device tunnel 25, system proxy fallback 15,
///     disconnected 0. Never inflated.
/// </summary>
public static class ProtectionCheckService
{
    public const int PointsPerCheck = 25;
    public const string AdProbeDomain = "doubleclick.net";
    private const string ModeSplit = "split";
    private const string ModeEch = "ech";

    /// <summary>
    /// Runs the bundled core binary's local <c>--adblock-probe</c> against the
    /// probe ad domain. Exit code 0 means the embedded blocklist covers it,
    /// 1 means it does not, and null means the probe could not run.
    /// </summary>
    public static bool? ProbeEmbeddedAdBlock()
    {
        try
        {
            string exe = CoreProcessService.CoreExePath;
            if (!File.Exists(exe))
            {
                return null;
            }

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
            startInfo.ArgumentList.Add("--adblock-probe");
            startInfo.ArgumentList.Add(AdProbeDomain);
            using Process? process = Process.Start(startInfo);
            if (process == null)
            {
                return null;
            }

            process.StandardOutput.ReadToEnd();
            process.StandardError.ReadToEnd();
            if (!process.WaitForExit(4000))
            {
                try
                {
                    process.Kill();
                }
                catch
                {
                    // Ignore a process that already exited.
                }

                return null;
            }

            return process.ExitCode == 0;
        }
        catch
        {
            return null;
        }
    }

    public static ProtectionReport Evaluate(ProtectionCheckInput input, bool embeddedAdBlockHit)
    {
        var items = new List<ProtectionItem>(4);
        CoreStatus? status = input.CoreStatus;

        // 1. Encrypted DNS (DoH): live resolver + measured RTT from the engine.
        if (!input.Connected)
        {
            items.Add(new ProtectionItem(
                Localization.T("Encrypted DNS (DoH)"),
                Localization.T("Not connected"),
                ProtectionStatus.Fail,
                0));
        }
        else if (status != null && !string.IsNullOrEmpty(status.Url) && status.RttMs >= 0)
        {
            string name = string.IsNullOrWhiteSpace(status.Name) ? "Auto" : status.Name;
            items.Add(new ProtectionItem(
                Localization.T("Encrypted DNS (DoH)"),
                Localization.F("{0} answered · {1} ms", name, status.RttMs),
                ProtectionStatus.Pass,
                PointsPerCheck));
        }
        else
        {
            items.Add(new ProtectionItem(
                Localization.T("Encrypted DNS (DoH)"),
                Localization.T("DoH lookup failed"),
                ProtectionStatus.Fail,
                0));
        }

        // 2. SNI protection (Split / ECH) + random split state. The selected
        // mode only protects traffic while the engine is actually connected.
        string mode = (input.Mode ?? string.Empty).Trim().ToLowerInvariant();
        if (!input.Connected)
        {
            items.Add(new ProtectionItem(
                Localization.T("SNI protection (Split / ECH)"),
                Localization.T("Not connected — SNI protection is off"),
                ProtectionStatus.Fail,
                0));
        }
        else if (mode == ModeSplit)
        {
            string random = Localization.T(input.RandomSplit ? "on" : "off");
            items.Add(new ProtectionItem(
                Localization.T("SNI protection (Split / ECH)"),
                Localization.F("SNI Split on · random split {0}", random),
                ProtectionStatus.Pass,
                PointsPerCheck));
        }
        else if (mode == ModeEch)
        {
            items.Add(new ProtectionItem(
                Localization.T("SNI protection (Split / ECH)"),
                Localization.T("ECH check on"),
                ProtectionStatus.Pass,
                PointsPerCheck));
        }
        else
        {
            items.Add(new ProtectionItem(
                Localization.T("SNI protection (Split / ECH)"),
                Localization.T("DoH mode encrypts DNS only — pick SNI Split or ECH"),
                ProtectionStatus.Warn,
                0));
        }

        // 3. Ad & tracker blocking: active only while connected, then toggle on
        // + embedded blocklist hit.
        if (!input.Connected)
        {
            items.Add(new ProtectionItem(
                Localization.T("Ad & tracker blocking"),
                Localization.T("Not connected — ad blocking is off"),
                ProtectionStatus.Fail,
                0));
        }
        else
        {
            bool adOn = status != null ? status.AdBlock : input.AdBlock;
            if (!adOn)
            {
                items.Add(new ProtectionItem(
                    Localization.T("Ad & tracker blocking"),
                    Localization.T("Turned off"),
                    ProtectionStatus.Fail,
                    0));
            }
            else if (embeddedAdBlockHit)
            {
                items.Add(new ProtectionItem(
                    Localization.T("Ad & tracker blocking"),
                    Localization.F("{0} blocked locally", AdProbeDomain),
                    ProtectionStatus.Pass,
                    PointsPerCheck));
            }
            else
            {
                items.Add(new ProtectionItem(
                    Localization.T("Ad & tracker blocking"),
                    Localization.F("Blocklist did not match {0}", AdProbeDomain),
                    ProtectionStatus.Warn,
                    0));
            }
        }

        // 4. Leak & tunnel scope: honest points by actual protection scope.
        if (input.Connected && input.ActiveTunnel)
        {
            items.Add(new ProtectionItem(
                Localization.T("Leak & tunnel scope"),
                Localization.T("Full-device tunnel — every app, game and QUIC is covered"),
                ProtectionStatus.Pass,
                PointsPerCheck));
        }
        else if (input.Connected)
        {
            items.Add(new ProtectionItem(
                Localization.T("Leak & tunnel scope"),
                Localization.T("Proxy fallback — only apps that use the proxy are covered"),
                ProtectionStatus.Warn,
                15));
        }
        else
        {
            items.Add(new ProtectionItem(
                Localization.T("Leak & tunnel scope"),
                Localization.T("Not connected — traffic is not protected"),
                ProtectionStatus.Fail,
                0));
        }

        return new ProtectionReport(items);
    }
}

using System;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Security.Principal;

namespace NetMode.Services;

/// <summary>Outcome of asking Windows to restart NetMode with Administrator permission.</summary>
public enum ElevationStartResult
{
    Started,
    Cancelled,
    Failed,
}

/// <summary>
/// Administrator-permission helper for the WPF app. NetMode starts as the
/// signed-in user (asInvoker) so it always opens even when permission is
/// declined; when the user picks "Allow (full protection)" in the in-app
/// dialog, NetMode restarts itself elevated through the standard Windows UAC
/// prompt (UseShellExecute + Verb="runas").
/// </summary>
public static class ElevationService
{
    /// <summary>Win32 ERROR_CANCELLED, raised when the user closes the UAC prompt.</summary>
    public const int ErrorCancelled = 1223;

    /// <summary>Name of the official Wintun library bundled next to NetMode.exe.</summary>
    public const string WintunDllName = "wintun.dll";

    /// <summary>True when the current process already runs as Administrator.</summary>
    public static bool IsElevated()
    {
        try
        {
            using WindowsIdentity identity = WindowsIdentity.GetCurrent();
            var principal = new WindowsPrincipal(identity);
            return principal.IsInRole(WindowsBuiltInRole.Administrator);
        }
        catch
        {
            return false;
        }
    }

    /// <summary>True when the bundled official wintun.dll sits next to NetMode.exe / netmode-core.exe.</summary>
    public static bool HasBundledWintun()
    {
        try
        {
            string baseDir = AppContext.BaseDirectory;
            if (string.IsNullOrEmpty(baseDir))
            {
                return false;
            }

            return File.Exists(Path.Combine(baseDir, WintunDllName));
        }
        catch
        {
            return false;
        }
    }

    /// <summary>True when the full-device Wintun tunnel can run right now.</summary>
    public static bool CanUseFullDeviceTunnel()
    {
        return HasBundledWintun() && IsElevated();
    }

    /// <summary>
    /// Builds the start info that restarts NetMode.exe with Administrator
    /// permission. Windows shows the UAC prompt because of Verb="runas".
    /// </summary>
    public static ProcessStartInfo CreateElevatedRestartInfo(string exePath)
    {
        if (string.IsNullOrWhiteSpace(exePath))
        {
            throw new ArgumentException("Executable path is required.", nameof(exePath));
        }

        string fileName = Path.GetFullPath(exePath);
        string? directory = Path.GetDirectoryName(fileName);
        var info = new ProcessStartInfo
        {
            FileName = fileName,
            UseShellExecute = true,
            Verb = "runas",
        };
        if (!string.IsNullOrEmpty(directory))
        {
            info.WorkingDirectory = directory;
        }

        return info;
    }

    /// <summary>
    /// Starts the elevated copy of NetMode. Returns Started when Windows
    /// launched it, Cancelled when the user closed the UAC prompt, and Failed
    /// for any other error. Never throws.
    /// </summary>
    public static ElevationStartResult StartElevated(string exePath)
    {
        try
        {
            using Process? process = Process.Start(CreateElevatedRestartInfo(exePath));
            return process == null ? ElevationStartResult.Failed : ElevationStartResult.Started;
        }
        catch (Win32Exception ex) when (ex.NativeErrorCode == ErrorCancelled)
        {
            return ElevationStartResult.Cancelled;
        }
        catch
        {
            return ElevationStartResult.Failed;
        }
    }
}

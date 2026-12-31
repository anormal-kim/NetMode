import Foundation
import Combine
import Network

// MARK: - Configuration

struct AppConfig: Codable, Equatable {
    var schema: Int = 1
    var mode: String = "doh"
    var dohURL: String = "https://cloudflare-dns.com/dns-query"
    var splitSize: Int = 2
    var splitDelayMs: Int = 1
    var proxyPort: Int = 8080
    var themeMode: String = "light"
    var autoUpdateCheck: Bool = true
    var welcomeCompleted: Bool = false
    var systemProxyEnabled: Bool = true

    enum CodingKeys: String, CodingKey {
        case schema, mode
        case dohURL = "doh_url"
        case splitSize = "split_size"
        case splitDelayMs = "split_delay_ms"
        case proxyPort = "proxy_port"
        case themeMode = "theme_mode"
        case autoUpdateCheck = "auto_update_check"
        case welcomeCompleted = "welcome_completed"
        case systemProxyEnabled = "system_proxy_enabled"
    }

    init() {}

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        schema = try c.decodeIfPresent(Int.self, forKey: .schema) ?? 1
        mode = AppConfig.normalizeMode(try c.decodeIfPresent(String.self, forKey: .mode))
        dohURL = try c.decodeIfPresent(String.self, forKey: .dohURL) ?? "https://cloudflare-dns.com/dns-query"
        splitSize = min(64, max(2, try c.decodeIfPresent(Int.self, forKey: .splitSize) ?? 2))
        splitDelayMs = min(1000, max(0, try c.decodeIfPresent(Int.self, forKey: .splitDelayMs) ?? 1))
        proxyPort = min(65535, max(1024, try c.decodeIfPresent(Int.self, forKey: .proxyPort) ?? 8080))
        themeMode = AppConfig.normalizeTheme(try c.decodeIfPresent(String.self, forKey: .themeMode))
        autoUpdateCheck = try c.decodeIfPresent(Bool.self, forKey: .autoUpdateCheck) ?? true
        welcomeCompleted = try c.decodeIfPresent(Bool.self, forKey: .welcomeCompleted) ?? false
        systemProxyEnabled = try c.decodeIfPresent(Bool.self, forKey: .systemProxyEnabled) ?? true
    }

    static func normalizeMode(_ raw: String?) -> String {
        switch (raw ?? "").lowercased() {
        case "split": return "split"
        case "ech": return "ech"
        default: return "doh"
        }
    }

    static func normalizeTheme(_ raw: String?) -> String {
        switch (raw ?? "").lowercased() {
        case "dark": return "dark"
        case "system": return "system"
        default: return "light"
        }
    }

    static func modeLabel(_ mode: String) -> String {
        switch normalizeMode(mode) {
        case "split": return "SNI Split"
        case "ech": return "ECH"
        default: return "DoH"
        }
    }
}

enum ConfigStore {
    static var directory: URL {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
            ?? URL(fileURLWithPath: NSHomeDirectory()).appendingPathComponent("Library/Application Support")
        return base.appendingPathComponent("NetMode", isDirectory: true)
    }

    static var configURL: URL { directory.appendingPathComponent("config.json") }

    static func load() -> AppConfig {
        guard let data = try? Data(contentsOf: configURL),
              let decoded = try? JSONDecoder().decode(AppConfig.self, from: data) else {
            return AppConfig()
        }
        return decoded
    }

    static func save(_ config: AppConfig) {
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.prettyPrinted, .sortedKeys]
            try encoder.encode(config).write(to: configURL, options: .atomic)
        } catch {
            // Settings persistence must never break the app.
        }
    }
}

// MARK: - Command runner

@discardableResult
func runCommand(_ path: String, _ arguments: [String]) -> (status: Int32, output: String) {
    let process = Process()
    process.executableURL = URL(fileURLWithPath: path)
    process.arguments = arguments
    let pipe = Pipe()
    process.standardOutput = pipe
    process.standardError = pipe
    do {
        try process.run()
    } catch {
        return (-1, "")
    }
    let data = pipe.fileHandleForReading.readDataToEndOfFile()
    process.waitUntilExit()
    return (process.terminationStatus, String(data: data, encoding: .utf8) ?? "")
}

// MARK: - System proxy (networksetup) with crash-recovery backup

struct ProxyServiceBackup: Codable {
    var service: String
    var webEnabled: Bool
    var webServer: String
    var webPort: Int
    var secureEnabled: Bool
    var secureServer: String
    var securePort: Int
}

enum SystemProxyManager {
    static let networksetup = "/usr/sbin/networksetup"

    static var backupURL: URL {
        ConfigStore.directory.appendingPathComponent("proxy-backup.json")
    }

    static func enabledServices() -> [String] {
        let result = runCommand(networksetup, ["-listallnetworkservices"])
        let lines = result.output.split(separator: "\n").map { String($0) }
        return lines.dropFirst().filter { !$0.hasPrefix("*") && !$0.trimmingCharacters(in: .whitespaces).isEmpty }
    }

    private static func parseProxy(_ output: String) -> (enabled: Bool, server: String, port: Int) {
        var enabled = false
        var server = ""
        var port = 0
        for line in output.split(separator: "\n") {
            let parts = line.split(separator: ":", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
            guard parts.count == 2 else { continue }
            switch parts[0] {
            case "Enabled": enabled = parts[1].lowercased() == "yes"
            case "Server": server = parts[1]
            case "Port": port = Int(parts[1]) ?? 0
            default: break
            }
        }
        return (enabled, server, port)
    }

    static func apply(port: Int) -> Bool {
        let services = enabledServices()
        if services.isEmpty {
            return false
        }
        var backups: [ProxyServiceBackup] = []
        for service in services {
            let web = parseProxy(runCommand(networksetup, ["-getwebproxy", service]).output)
            let secure = parseProxy(runCommand(networksetup, ["-getsecurewebproxy", service]).output)
            backups.append(ProxyServiceBackup(
                service: service,
                webEnabled: web.enabled,
                webServer: web.server,
                webPort: web.port,
                secureEnabled: secure.enabled,
                secureServer: secure.server,
                securePort: secure.port
            ))
        }
        do {
            try FileManager.default.createDirectory(at: ConfigStore.directory, withIntermediateDirectories: true)
            let encoder = JSONEncoder()
            encoder.outputFormatting = [.prettyPrinted]
            try encoder.encode(backups).write(to: backupURL, options: .atomic)
        } catch {
            return false
        }
        var ok = true
        for service in services {
            let portText = String(port)
            ok = ok && runCommand(networksetup, ["-setwebproxy", service, "127.0.0.1", portText]).status == 0
            ok = ok && runCommand(networksetup, ["-setsecurewebproxy", service, "127.0.0.1", portText]).status == 0
            ok = ok && runCommand(networksetup, ["-setwebproxystate", service, "on"]).status == 0
            ok = ok && runCommand(networksetup, ["-setsecurewebproxystate", service, "on"]).status == 0
        }
        return ok
    }

    static func restore() {
        guard let data = try? Data(contentsOf: backupURL),
              let backups = try? JSONDecoder().decode([ProxyServiceBackup].self, from: data) else {
            return
        }
        for backup in backups {
            let service = backup.service
            if backup.webEnabled, backup.webPort > 0, !backup.webServer.isEmpty {
                _ = runCommand(networksetup, ["-setwebproxy", service, backup.webServer, String(backup.webPort)])
                _ = runCommand(networksetup, ["-setwebproxystate", service, "on"])
            } else {
                _ = runCommand(networksetup, ["-setwebproxystate", service, "off"])
            }
            if backup.secureEnabled, backup.securePort > 0, !backup.secureServer.isEmpty {
                _ = runCommand(networksetup, ["-setsecurewebproxy", service, backup.secureServer, String(backup.securePort)])
                _ = runCommand(networksetup, ["-setsecurewebproxystate", service, "on"])
            } else {
                _ = runCommand(networksetup, ["-setsecurewebproxystate", service, "off"])
            }
            if !backup.webEnabled, backup.webPort > 0, !backup.webServer.isEmpty {
                _ = runCommand(networksetup, ["-setwebproxy", service, backup.webServer, String(backup.webPort)])
                _ = runCommand(networksetup, ["-setwebproxystate", service, "off"])
            }
            if !backup.secureEnabled, backup.securePort > 0, !backup.secureServer.isEmpty {
                _ = runCommand(networksetup, ["-setsecurewebproxy", service, backup.secureServer, String(backup.securePort)])
                _ = runCommand(networksetup, ["-setsecurewebproxystate", service, "off"])
            }
        }
        try? FileManager.default.removeItem(at: backupURL)
    }

    /// If a previous run crashed while the system proxy was pointed at
    /// NetMode, the backup file is still on disk: restore it now.
    static func recoverFromCrashIfNeeded() {
        if FileManager.default.fileExists(atPath: backupURL.path) {
            restore()
        }
    }
}

// MARK: - Updates

struct ReleaseAsset: Decodable {
    let name: String
    let browser_download_url: String
}

struct LatestRelease: Decodable {
    let tag_name: String
    let html_url: String
    let assets: [ReleaseAsset]?
}

struct UpdateInfo: Equatable {
    var latest: String
    var releaseURL: String
    var updateAvailable: Bool
}

enum UpdateService {
    static let currentVersion = "v0.4.4"
    static let releasesPage = "https://github.com/anormal-kim/NetMode/releases"
    static let apiURL = URL(string: "https://api.github.com/repos/anormal-kim/NetMode/releases/latest")!

    static func isAllowedURL(_ raw: String?) -> Bool {
        guard let raw = raw?.trimmingCharacters(in: .whitespacesAndNewlines),
              let url = URL(string: raw),
              url.scheme?.lowercased() == "https",
              url.host?.lowercased() == "github.com" else {
            return false
        }
        return url.path.hasPrefix("/anormal-kim/NetMode/")
    }

    static func check(completion: @escaping (Result<UpdateInfo, Error>) -> Void) {
        var request = URLRequest(url: apiURL, timeoutInterval: 8)
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue("NetMode-macOS/\(currentVersion)", forHTTPHeaderField: "User-Agent")
        request.setValue("2022-11-28", forHTTPHeaderField: "X-GitHub-Api-Version")
        URLSession.shared.dataTask(with: request) { data, response, error in
            if let error = error {
                DispatchQueue.main.async { completion(.failure(error)) }
                return
            }
            guard let data = data, let release = try? JSONDecoder().decode(LatestRelease.self, from: data) else {
                DispatchQueue.main.async { completion(.failure(NSError(domain: "NetMode", code: 1))) }
                return
            }
            let info = UpdateInfo(
                latest: release.tag_name,
                releaseURL: release.html_url,
                updateAvailable: compareVersions(release.tag_name, currentVersion) > 0
            )
            DispatchQueue.main.async { completion(.success(info)) }
        }.resume()
    }

    static func compareVersions(_ a: String, _ b: String) -> Int {
        func parts(_ value: String) -> [Int] {
            let trimmed = value.trimmingCharacters(in: CharacterSet(charactersIn: "vV"))
            let core = trimmed.split(separator: "-").first.map(String.init) ?? trimmed
            return core.split(separator: ".").map { Int($0) ?? 0 }
        }
        let pa = parts(a)
        let pb = parts(b)
        for i in 0..<max(pa.count, pb.count) {
            let x = i < pa.count ? pa[i] : 0
            let y = i < pb.count ? pb[i] : 0
            if x != y { return x < y ? -1 : 1 }
        }
        return 0
    }
}

// MARK: - Engine

final class NetModeEngine: ObservableObject {
    enum Phase: Equatable {
        case disconnected
        case connecting
        case connected
        case error(String)
    }

    @Published var config: AppConfig
    @Published var phase: Phase = .disconnected
    @Published var connectedAt: Date?
    @Published var latencyMs: Int?
    @Published var pendingUpdate: UpdateInfo?
    @Published var updateStatus: String = "Not checked yet."

    private var coreProcess: Process?
    private var latencyTimer: Timer?
    private var autoUpdateWork: DispatchWorkItem?
    private var proxyApplied = false

    init() {
        config = ConfigStore.load()
        SystemProxyManager.recoverFromCrashIfNeeded()
    }

    func saveConfig() {
        ConfigStore.save(config)
    }

    var isConnected: Bool { phase == .connected }
    var isBusy: Bool { phase == .connecting }

    private var coreURL: URL? {
        if let helper = Bundle.main.url(forAuxiliaryExecutable: "netmode-core") {
            return helper
        }
        let adjacent = Bundle.main.bundleURL
            .appendingPathComponent("Contents/MacOS/netmode-core")
        return FileManager.default.isExecutableFile(atPath: adjacent.path) ? adjacent : nil
    }

    func connect() {
        if phase == .connecting || phase == .connected { return }
        phase = .connecting
        stopCore()
        if proxyApplied {
            SystemProxyManager.restore()
            proxyApplied = false
        }
        guard let executable = coreURL else {
            phase = .error("netmode-core was not found inside NetMode.app. Rebuild the app with macos/build-app.sh.")
            return
        }
        let process = Process()
        process.executableURL = executable
        process.arguments = [
            "--mode", config.mode,
            "--listen", "127.0.0.1:\(config.proxyPort)",
            "--doh-url", config.dohURL,
            "--split-size", String(config.splitSize),
            "--split-delay-ms", String(config.splitDelayMs),
            "--no-update-check",
        ]
        process.standardOutput = FileHandle.nullDevice
        process.standardError = FileHandle.nullDevice
        do {
            try process.run()
        } catch {
            phase = .error("Could not start the proxy engine: \(error.localizedDescription)")
            return
        }
        coreProcess = process

        DispatchQueue.global().asyncAfter(deadline: .now() + 0.35) { [weak self] in
            guard let self = self else { return }
            if !process.isRunning {
                DispatchQueue.main.async {
                    self.phase = .error("The proxy engine stopped right away. Check the local port \(String(self.config.proxyPort)).")
                }
                return
            }
            var proxyError: String?
            if self.config.systemProxyEnabled && !SystemProxyManager.apply(port: self.config.proxyPort) {
                proxyError = "The system proxy could not be set. Allow Terminal to change network settings if macOS asks."
            }
            DispatchQueue.main.async {
                self.proxyApplied = self.config.systemProxyEnabled && proxyError == nil
                self.connectedAt = Date()
                self.phase = .connected
                self.startLatencyTimer()
                if let message = proxyError {
                    self.phase = .error(message)
                }
            }
        }
    }

    func disconnect(showMessage: Bool = false) {
        stopLatencyTimer()
        stopCore()
        if proxyApplied || FileManager.default.fileExists(atPath: SystemProxyManager.backupURL.path) {
            SystemProxyManager.restore()
        }
        proxyApplied = false
        connectedAt = nil
        latencyMs = nil
        if !showMessage {
            phase = .disconnected
        }
    }

    /// Called on app termination: stop the engine and restore the original proxy.
    func shutdownCleanly() {
        disconnect()
    }

    private func stopCore() {
        if let process = coreProcess {
            if process.isRunning {
                process.terminate()
                process.waitUntilExit()
            }
            coreProcess = nil
        }
    }

    // MARK: Latency

    private func startLatencyTimer() {
        stopLatencyTimer()
        let timer = Timer.scheduledTimer(withTimeInterval: 20, repeats: true) { [weak self] _ in
            self?.measureLatency()
        }
        latencyTimer = timer
        measureLatency()
    }

    private func stopLatencyTimer() {
        latencyTimer?.invalidate()
        latencyTimer = nil
    }

    func measureLatency() {
        guard phase == .connected else { return }
        let port = config.proxyPort
        DispatchQueue.global().async { [weak self] in
            let configuration = URLSessionConfiguration.ephemeral
            configuration.timeoutIntervalForRequest = 4
            configuration.timeoutIntervalForResource = 4
            configuration.connectionProxyDictionary = [
                "HTTPSEnable": 1,
                "HTTPSProxy": "127.0.0.1",
                "HTTPSPort": port,
                "HTTPEnable": 1,
                "HTTPProxy": "127.0.0.1",
                "HTTPPort": port,
            ]
            let session = URLSession(configuration: configuration)
            var request = URLRequest(url: URL(string: "https://cp.cloudflare.com/generate_204")!)
            request.httpMethod = "GET"
            let started = Date()
            let task = session.dataTask(with: request) { _, response, error in
                defer { session.finishTasksAndInvalidate() }
                guard error == nil, let http = response as? HTTPURLResponse, (200...399).contains(http.statusCode) else {
                    DispatchQueue.main.async { self?.latencyMs = nil }
                    return
                }
                let ms = Int(Date().timeIntervalSince(started) * 1000)
                DispatchQueue.main.async { self?.latencyMs = ms }
            }
            task.resume()
        }
    }

    // MARK: Updates

    func scheduleAutoUpdateCheck() {
        autoUpdateWork?.cancel()
        guard config.autoUpdateCheck else { return }
        let work = DispatchWorkItem { [weak self] in
            self?.checkForUpdate(silent: true)
        }
        autoUpdateWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5, execute: work)
    }

    func checkForUpdate(silent: Bool) {
        updateStatus = "Checking GitHub..."
        UpdateService.check { [weak self] result in
            guard let self = self else { return }
            switch result {
            case .success(let info):
                if info.updateAvailable {
                    self.updateStatus = "Update available: \(info.latest)"
                    self.pendingUpdate = info
                } else {
                    self.updateStatus = "Up to date (\(info.latest))."
                }
            case .failure:
                if !silent {
                    self.updateStatus = "Could not check for updates."
                } else {
                    self.updateStatus = "Not checked yet."
                }
            }
        }
    }
}

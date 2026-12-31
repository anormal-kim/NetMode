import SwiftUI
import AppKit

// MARK: - Shared runtime

final class NetModeRuntime {
    static let shared = NetModeRuntime()
    let engine = NetModeEngine()
    private init() {}
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationWillTerminate(_ notification: Notification) {
        NetModeRuntime.shared.engine.shutdownCleanly()
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        false
    }
}

extension UpdateInfo: Identifiable {
    var id: String { latest }
}

// MARK: - Palette

extension Color {
    init(hex: UInt32, alpha: Double = 1.0) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255.0,
            green: Double((hex >> 8) & 0xFF) / 255.0,
            blue: Double(hex & 0xFF) / 255.0,
            opacity: alpha
        )
    }
}

struct Palette {
    let dark: Bool

    var skyTop: Color { Color(hex: dark ? 0x0D1B2A : 0xB5DCFF) }
    var skyMid: Color { Color(hex: dark ? 0x101F30 : 0xA8D6FF) }
    var skyBottom: Color { Color(hex: dark ? 0x13263A : 0x8EC5FA) }
    var ink: Color { Color(hex: dark ? 0xE8F1FA : 0x0D1E52) }
    var secondary: Color { Color(hex: dark ? 0x9FB6CE : 0x3F5590) }
    var muted: Color { Color(hex: dark ? 0x9FB6CE : 0x4A5D8C) }
    var accent: Color { Color(hex: dark ? 0x2CE59B : 0x102A7C) }
    var accentText: Color { Color(hex: dark ? 0x06231A : 0xFFFFFF) }
    var mint: Color { Color(hex: dark ? 0x2CE59B : 0x3DF56D) }
    var onSky: Color { Color(hex: dark ? 0xE8F1FA : 0xFFFFFF) }
    var link: Color { Color(hex: dark ? 0x7CD8FF : 0x1A4BB5) }
    var card: Color { Color(hex: dark ? 0x15293D : 0xFAFDFF) }
    var cardBorder: Color { Color(hex: dark ? 0x1F3A52 : 0xFFFFFF) }
    var sheet: Color { Color(hex: dark ? 0x101F31 : 0xF4F9FF) }
    var input: Color { Color(hex: dark ? 0x0F2032 : 0xFFFFFF) }
    var inputBorder: Color { Color(hex: dark ? 0x3A5876 : 0x2E102A7C) }
    var chipIdle: Color { Color(hex: dark ? 0x16293C : 0xF1F5FB) }
    var chipSelected: Color { dark ? Color(hex: 0x2CE59B, alpha: 0.2) : Color(hex: 0x3DF56D, alpha: 0.16) }
    var note: Color { Color(hex: dark ? 0x153A33 : 0xD9F7E5) }
    var noteInk: Color { Color(hex: dark ? 0xA7F3D0 : 0x0A3A26) }
    var divider: Color { Color(hex: dark ? 0x33415A73 : 0x80FFFFFF) }
    var pill: Color { dark ? Color(hex: 0x1B3A55, alpha: 0.5) : Color(white: 1, opacity: 0.18) }

    var background: LinearGradient {
        LinearGradient(
            colors: [skyTop, skyMid, skyBottom],
            startPoint: .top,
            endPoint: .bottom
        )
    }

    static func resolve(themeMode: String, system: ColorScheme) -> Palette {
        switch AppConfig.normalizeTheme(themeMode) {
        case "dark": return Palette(dark: true)
        case "system": return Palette(dark: system == .dark)
        default: return Palette(dark: false)
        }
    }
}

// MARK: - App entry

@main
struct NetModeApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) var appDelegate
    @StateObject private var engine = NetModeRuntime.shared.engine

    var body: some Scene {
        WindowGroup("NetMode") {
            RootView(engine: engine)
                .frame(minWidth: 460, minHeight: 580)
        }
        .windowStyle(.hiddenTitleBar)
        .defaultSize(width: 1040, height: 660)

        MenuBarExtra {
            MenuBarContent(engine: engine)
        } label: {
            Image(systemName: "shield.lefthalf.filled")
        }
        .menuBarExtraStyle(.menu)
    }
}

struct MenuBarContent: View {
    @ObservedObject var engine: NetModeEngine

    var body: some View {
        Button(engine.isConnected ? "Disconnect" : "Connect") {
            if engine.isConnected || engine.phase == .connecting {
                engine.disconnect()
            } else {
                engine.connect()
            }
        }
        Menu("Mode: \(AppConfig.modeLabel(engine.config.mode))") {
            Button("DoH — Private DNS") { selectMode("doh") }
            Button("SNI Split — Hides the site name") { selectMode("split") }
            Button("ECH — Checks the handshake") { selectMode("ech") }
        }
        Divider()
        Button("Open NetMode") {
            NSApp.activate(ignoringOtherApps: true)
            if let window = NSApp.windows.first {
                window.makeKeyAndOrderFront(nil)
            }
        }
        Divider()
        Button("Quit NetMode") {
            NSApp.terminate(nil)
        }
    }

    private func selectMode(_ mode: String) {
        engine.config.mode = mode
        engine.saveConfig()
        if engine.isConnected {
            engine.disconnect()
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { engine.connect() }
        }
    }
}

// MARK: - Main window

struct RootView: View {
    @ObservedObject var engine: NetModeEngine
    @Environment(\.colorScheme) private var systemScheme
    @State private var showMenu = false
    @State private var advancedExpanded = false
    @State private var scheduledAutoUpdate = false

    private var palette: Palette {
        Palette.resolve(themeMode: engine.config.themeMode, system: systemScheme)
    }

    var body: some View {
        ZStack {
            if engine.config.welcomeCompleted {
                mainLayer
            } else {
                welcomeLayer
            }
            if showMenu {
                menuLayer
            }
        }
        .preferredColorScheme(colorSchemeOverride)
        .onAppear {
            if !scheduledAutoUpdate {
                scheduledAutoUpdate = true
                engine.scheduleAutoUpdateCheck()
            }
        }
        .alert(item: $engine.pendingUpdate) { info in
            Alert(
                title: Text("NetMode \(info.latest) is ready"),
                message: Text("A newer version is available on GitHub. Open the download page to get it?"),
                primaryButton: .default(Text("Update now")) {
                    if UpdateService.isAllowedURL(info.releaseURL),
                       let url = URL(string: info.releaseURL) {
                        NSWorkspace.shared.open(url)
                    }
                },
                secondaryButton: .cancel(Text("Later"))
            )
        }
    }

    private var colorSchemeOverride: ColorScheme? {
        switch AppConfig.normalizeTheme(engine.config.themeMode) {
        case "dark": return .dark
        case "light": return .light
        default: return nil
        }
    }

    // MARK: Main layer

    private var mainLayer: some View {
        ZStack {
            palette.background.ignoresSafeArea()
            VStack(spacing: 0) {
                Image(systemName: "lock.shield.fill")
                    .font(.system(size: 40))
                    .foregroundColor(palette.onSky)
                    .padding(.top, 28)
                Text("NET. Mode")
                    .font(.system(size: 17, weight: .bold))
                    .tracking(2.2)
                    .foregroundColor(palette.onSky)
                    .padding(.top, 6)

                Spacer(minLength: 8)
                ScrollView {
                    VStack(spacing: 14) {
                        statusArea
                        connectButton
                        modePicker
                        timerPill
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 10)
                }
                Spacer(minLength: 0)

                Divider().overlay(palette.divider)
                HStack(spacing: 0) {
                    navButton(title: "home", icon: "house.fill", active: !showMenu) {
                        showMenu = false
                    }
                    navButton(title: "menu", icon: "line.3.horizontal", active: showMenu) {
                        advancedExpanded = false
                        showMenu = true
                    }
                }
                .frame(height: 66)
            }
        }
    }

    private var statusArea: some View {
        VStack(spacing: 5) {
            Text(statusTitle)
                .font(.system(size: 22, weight: .bold))
                .foregroundColor(palette.ink)
            Text("Local proxy · 127.0.0.1:\(engine.config.proxyPort)")
                .font(.system(size: 13, weight: .semibold))
                .foregroundColor(palette.ink.opacity(engine.isConnected ? 0.72 : 0))
        }
    }

    private var statusTitle: String {
        switch engine.phase {
        case .connected: return "Connected · \(AppConfig.modeLabel(engine.config.mode))"
        case .connecting: return "Connecting..."
        case .error(let message): return message
        default: return "Not connected..."
        }
    }

    private var connectButton: some View {
        Button {
            if engine.isConnected || engine.phase == .connecting {
                engine.disconnect()
            } else {
                engine.connect()
            }
        } label: {
            ZStack {
                Circle()
                    .fill(engine.isConnected
                          ? palette.mint.opacity(0.24)
                          : Color.white.opacity(palette.dark ? 0.08 : 0.34))
                    .frame(width: 206, height: 206)
                Circle()
                    .stroke(engine.isConnected ? palette.mint : palette.ink.opacity(0.32), lineWidth: engine.isConnected ? 3 : 1.6)
                    .frame(width: 166, height: 166)
                VStack(spacing: 6) {
                    Image(systemName: "lock.shield.fill")
                        .font(.system(size: 44))
                        .foregroundColor(palette.mint)
                    Text(connectLabel)
                        .font(.system(size: 22, weight: .bold))
                        .foregroundColor(engine.isConnected ? (palette.dark ? palette.onSky : Color(hex: 0x0A3A26)) : palette.ink)
                }
            }
        }
        .buttonStyle(.plain)
        .disabled(engine.phase == .connecting)
    }

    private var connectLabel: String {
        switch engine.phase {
        case .connected: return "Connected"
        case .connecting: return "Connecting..."
        default: return "Connect"
        }
    }

    private var modePicker: some View {
        Menu {
            Button("DoH — Private DNS (recommended)") { selectMode("doh") }
            Button("SNI Split — Hides the site name") { selectMode("split") }
            Button("ECH — Checks the handshake") { selectMode("ech") }
        } label: {
            HStack(spacing: 8) {
                Text(AppConfig.modeLabel(engine.config.mode))
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundColor(palette.onSky)
                Image(systemName: "chevron.down")
                    .font(.system(size: 11, weight: .bold))
                    .foregroundColor(palette.onSky)
            }
            .padding(.horizontal, 20)
            .padding(.vertical, 10)
            .background(Capsule().fill(palette.pill))
            .overlay(Capsule().stroke(palette.onSky.opacity(0.5), lineWidth: 1))
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .disabled(engine.phase == .connecting)
    }

    private var timerPill: some View {
        Group {
            if engine.isConnected {
                TimelineView(.periodic(from: .now, by: 0.5)) { context in
                    HStack(spacing: 10) {
                        Circle().fill(palette.mint).frame(width: 8, height: 8)
                        Text(elapsedText(now: context.date))
                            .font(.system(size: 14, weight: .semibold).monospacedDigit())
                            .foregroundColor(palette.onSky)
                        Text(engine.latencyMs.map { "· \($0) ms" } ?? "· -- ms")
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundColor(palette.onSky)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .background(Capsule().fill(palette.pill))
                }
            } else {
                Color.clear.frame(height: 32)
            }
        }
    }

    private func elapsedText(now: Date) -> String {
        let elapsed = max(0, Int(now.timeIntervalSince(engine.connectedAt ?? now)))
        return String(format: "%02d:%02d:%02d", elapsed / 3600, (elapsed % 3600) / 60, elapsed % 60)
    }

    private func selectMode(_ mode: String) {
        if engine.config.mode == mode { return }
        engine.config.mode = mode
        engine.saveConfig()
        if engine.isConnected {
            engine.disconnect()
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { engine.connect() }
        }
    }

    private func navButton(title: String, icon: String, active: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            VStack(spacing: 3) {
                Image(systemName: icon).font(.system(size: 18, weight: .semibold))
                Text(title).font(.system(size: 12, weight: .semibold))
            }
            .foregroundColor(palette.onSky)
            .frame(maxWidth: .infinity)
            .frame(height: 54)
            .background(
                RoundedRectangle(cornerRadius: 16)
                    .fill(active ? (palette.dark ? palette.mint.opacity(0.18) : Color.white.opacity(0.18)) : Color.clear)
            )
            .padding(.horizontal, 10)
        }
        .buttonStyle(.plain)
    }

    // MARK: Welcome layer

    private var welcomeLayer: some View {
        VStack(spacing: 0) {
            Spacer()
            Image(systemName: "lock.shield.fill")
                .font(.system(size: 92))
                .foregroundColor(Color(hex: 0x3DF56D))
            Text("Welcome to Net. MODE")
                .font(.system(size: 34, weight: .heavy))
                .foregroundColor(Color(hex: 0x0B0F19))
                .padding(.top, 22)
            Text("Private DNS and safer connections, one simple button.")
                .font(.system(size: 15))
                .foregroundColor(Color(hex: 0x4A5D8C))
                .padding(.top, 10)
            Spacer()
            Button("Let's Go") {
                engine.config.welcomeCompleted = true
                engine.saveConfig()
            }
            .font(.system(size: 22, weight: .bold))
            .foregroundColor(.white)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 18)
            .background(RoundedRectangle(cornerRadius: 12).fill(Color(hex: 0x102A7C)))
            .padding(.horizontal, 40)
            .padding(.bottom, 36)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color.white)
    }

    // MARK: Menu drawer

    private var menuLayer: some View {
        ZStack(alignment: .trailing) {
            Color.black.opacity(palette.dark ? 0.55 : 0.28)
                .ignoresSafeArea()
                .onTapGesture { showMenu = false }
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("NET. MODE").font(.system(size: 11, weight: .bold)).foregroundColor(palette.accent)
                            Text("Menu").font(.system(size: 26, weight: .heavy)).foregroundColor(palette.ink)
                        }
                        Spacer()
                        Button {
                            showMenu = false
                        } label: {
                            Image(systemName: "xmark")
                                .font(.system(size: 13, weight: .bold))
                                .foregroundColor(palette.ink)
                                .frame(width: 34, height: 34)
                                .background(Circle().fill(palette.input))
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(.top, 18)

                    appearanceCard
                    updatesCard
                    aboutCard
                    advancedCard
                }
                .padding(.horizontal, 18)
                .padding(.bottom, 24)
            }
            .frame(width: 400)
            .background(palette.sheet.ignoresSafeArea())
            .overlay(Rectangle().fill(palette.divider).frame(width: 1), alignment: .leading)
        }
    }

    private var appearanceCard: some View {
        card("APPEARANCE") {
            Text("Theme").font(.system(size: 14, weight: .semibold)).foregroundColor(palette.ink)
            HStack(spacing: 8) {
                themeButton("Light", "light")
                themeButton("Dark", "dark")
                themeButton("System", "system")
            }
            Text("Light keeps the classic sky-blue look. Dark uses a calm sky-night palette. System follows your Mac.")
                .font(.system(size: 12)).foregroundColor(palette.muted).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func themeButton(_ title: String, _ mode: String) -> some View {
        let selected = AppConfig.normalizeTheme(engine.config.themeMode) == mode
        return Button {
            engine.config.themeMode = mode
            engine.saveConfig()
        } label: {
            Text(title)
                .font(.system(size: 13, weight: .bold))
                .foregroundColor(palette.ink)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 9)
                .background(RoundedRectangle(cornerRadius: 11).fill(selected ? palette.chipSelected : palette.chipIdle))
                .overlay(RoundedRectangle(cornerRadius: 11).stroke(selected ? palette.mint : palette.inputBorder, lineWidth: 1))
        }
        .buttonStyle(.plain)
    }

    private var updatesCard: some View {
        card("UPDATES") {
            Toggle("Auto-check updates on launch", isOn: Binding(
                get: { engine.config.autoUpdateCheck },
                set: { engine.config.autoUpdateCheck = $0; engine.saveConfig() }
            ))
            .toggleStyle(.switch)
            .font(.system(size: 13, weight: .semibold))
            .foregroundColor(palette.ink)

            Text("Checks quietly when NetMode opens and only speaks up when a new version is ready.")
                .font(.system(size: 12)).foregroundColor(palette.muted).fixedSize(horizontal: false, vertical: true)

            HStack {
                VStack(alignment: .leading, spacing: 3) {
                    Text("GitHub release check").font(.system(size: 13.5, weight: .semibold)).foregroundColor(palette.ink)
                    Text(engine.updateStatus).font(.system(size: 12)).foregroundColor(palette.muted)
                }
                Spacer()
                Button("Check for updates") {
                    engine.checkForUpdate(silent: false)
                }
                .font(.system(size: 12.5, weight: .semibold))
                .padding(.horizontal, 12).padding(.vertical, 7)
                .background(RoundedRectangle(cornerRadius: 10).fill(palette.input))
                .overlay(RoundedRectangle(cornerRadius: 10).stroke(palette.inputBorder, lineWidth: 1))
                .foregroundColor(palette.ink)
                .buttonStyle(.plain)
            }

            Button("Open Releases ↗") {
                if let url = URL(string: UpdateService.releasesPage) {
                    NSWorkspace.shared.open(url)
                }
            }
            .buttonStyle(.plain)
            .font(.system(size: 13, weight: .semibold))
            .foregroundColor(palette.link)
        }
    }

    private var aboutCard: some View {
        card("ABOUT") {
            Text("Version \(UpdateService.currentVersion)")
                .font(.system(size: 14, weight: .bold)).foregroundColor(palette.ink)
            Text("No logs, no telemetry. Settings stay on this Mac. The system proxy is restored automatically when you disconnect or quit.")
                .font(.system(size: 12)).foregroundColor(palette.muted).fixedSize(horizontal: false, vertical: true)
            HStack {
                Button("Reset Welcome Screen") {
                    engine.config.welcomeCompleted = false
                    engine.saveConfig()
                    showMenu = false
                }
                .buttonStyle(.plain).font(.system(size: 12.5, weight: .semibold)).foregroundColor(palette.ink)
                Spacer()
                Button("GitHub repository ↗") {
                    if let url = URL(string: "https://github.com/anormal-kim/NetMode") {
                        NSWorkspace.shared.open(url)
                    }
                }
                .buttonStyle(.plain).font(.system(size: 12.5, weight: .semibold)).foregroundColor(palette.link)
            }
        }
    }

    private var advancedCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeInOut(duration: 0.18)) { advancedExpanded.toggle() }
            } label: {
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Advanced options").font(.system(size: 14, weight: .semibold)).foregroundColor(palette.ink)
                        Text("Custom DNS server, split pieces, local port, diagnostics")
                            .font(.system(size: 12)).foregroundColor(palette.muted)
                    }
                    Spacer()
                    Image(systemName: "chevron.down")
                        .rotationEffect(.degrees(advancedExpanded ? 180 : 0))
                        .foregroundColor(palette.ink)
                        .font(.system(size: 12, weight: .bold))
                }
                .padding(16)
                .background(RoundedRectangle(cornerRadius: 18).fill(palette.card))
                .overlay(RoundedRectangle(cornerRadius: 18).stroke(palette.cardBorder, lineWidth: 1))
            }
            .buttonStyle(.plain)

            if advancedExpanded {
                VStack(alignment: .leading, spacing: 10) {
                    Text("ADVANCED").font(.system(size: 11, weight: .bold)).foregroundColor(palette.secondary)
                    labeledField("DoH server URL", text: Binding(
                        get: { engine.config.dohURL },
                        set: { engine.config.dohURL = $0 }
                    ))
                    Text("The DNS-over-HTTPS server used to look up website addresses. The default works everywhere.")
                        .font(.system(size: 11.5)).foregroundColor(palette.muted)
                    Stepper("SNI split pieces: \(engine.config.splitSize)", value: Binding(
                        get: { engine.config.splitSize },
                        set: { engine.config.splitSize = min(64, max(2, $0)) }
                    ), in: 2...64)
                    .foregroundColor(palette.ink)
                    Stepper("Split delay: \(engine.config.splitDelayMs) ms", value: Binding(
                        get: { engine.config.splitDelayMs },
                        set: { engine.config.splitDelayMs = min(1000, max(0, $0)) }
                    ), in: 0...1000, step: 1)
                    .foregroundColor(palette.ink)
                    Stepper("Local port (127.0.0.1): \(engine.config.proxyPort)", value: Binding(
                        get: { engine.config.proxyPort },
                        set: { engine.config.proxyPort = min(65535, max(1024, $0)) }
                    ), in: 1024...65535, step: 1)
                    .foregroundColor(palette.ink)
                    Toggle("Apply to all browsers & supported apps (system proxy)", isOn: Binding(
                        get: { engine.config.systemProxyEnabled },
                        set: { engine.config.systemProxyEnabled = $0 }
                    ))
                    .toggleStyle(.switch)
                    .font(.system(size: 12.5, weight: .semibold))
                    .foregroundColor(palette.ink)
                    Text("Loopback only — the proxy listens on 127.0.0.1 and is never exposed to your local network. Scope: browsers and apps that honour the macOS system proxy. Games and apps that ignore it bypass NetMode.")
                        .font(.system(size: 11.5)).foregroundColor(palette.muted).fixedSize(horizontal: false, vertical: true)
                    Button("Save changes") {
                        engine.config.dohURL = validateDoh(engine.config.dohURL)
                        engine.saveConfig()
                        if engine.isConnected {
                            engine.disconnect()
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { engine.connect() }
                        }
                    }
                    .font(.system(size: 13, weight: .bold))
                    .foregroundColor(palette.accentText)
                    .padding(.horizontal, 16).padding(.vertical, 9)
                    .background(RoundedRectangle(cornerRadius: 11).fill(palette.accent))
                    .buttonStyle(.plain)
                }
                .padding(16)
                .background(RoundedRectangle(cornerRadius: 18).fill(palette.card))
                .overlay(RoundedRectangle(cornerRadius: 18).stroke(palette.cardBorder, lineWidth: 1))
                .padding(.top, 8)
            }
        }
    }

    private func labeledField(_ label: String, text: Binding<String>) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.system(size: 13, weight: .semibold)).foregroundColor(palette.ink)
            TextField("", text: text)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .foregroundColor(palette.ink)
                .padding(.horizontal, 11).padding(.vertical, 8)
                .background(RoundedRectangle(cornerRadius: 10).fill(palette.input))
                .overlay(RoundedRectangle(cornerRadius: 10).stroke(palette.inputBorder, lineWidth: 1))
        }
    }

    private func validateDoh(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if let url = URL(string: trimmed), let scheme = url.scheme?.lowercased(),
           (scheme == "https" || scheme == "http"), !(url.host ?? "").isEmpty {
            return trimmed
        }
        return "https://cloudflare-dns.com/dns-query"
    }

    private func card<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.system(size: 11, weight: .bold)).foregroundColor(palette.secondary)
            content()
        }
        .padding(16)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: 20).fill(palette.card))
        .overlay(RoundedRectangle(cornerRadius: 20).stroke(palette.cardBorder, lineWidth: 1))
    }
}

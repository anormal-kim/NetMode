using System;
using System.Collections.Generic;
using System.Globalization;
using System.Runtime.CompilerServices;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Controls.Primitives;

namespace NetMode.Services;

/// <summary>
/// Lightweight English / 한국어 / 日本語 localization for the WPF app.
/// Strings are keyed by their English source text (gettext style): the
/// dictionary holds the Korean and Japanese translations and English falls
/// back to the key itself. The OS UI language is followed for "system",
/// otherwise the user's explicit choice (en / ko / ja) wins.
/// </summary>
public static class Localization
{
    public const string SystemLanguage = "system";
    public const string English = "en";
    public const string Korean = "ko";
    public const string Japanese = "ja";

    public static string Current { get; private set; } = English;

    private static readonly Dictionary<string, string> Ko = new(StringComparer.Ordinal);
    private static readonly Dictionary<string, string> Ja = new(StringComparer.Ordinal);

    private sealed class OriginalTexts
    {
        public string? Text;
        public string? Content;
        public string? ToolTip;
    }

    private static readonly ConditionalWeakTable<DependencyObject, OriginalTexts> Originals = new();

    // Named elements whose text is set dynamically in code and must not be
    // overwritten by the static tree pass.
    private static readonly HashSet<string> DynamicNames = new(StringComparer.Ordinal)
    {
        "StatusText", "StatusSubText", "ConnectLabel", "UpdateStatusText",
        "SaveStatusText", "ToastText", "AboutVersionText", "TimerText",
        "LatencyText", "ModeCurrentText", "DnsLiveStatusText",
        "AdBlockStatusText", "LangStepTitle", "LangStepSubtitle",
        "LangContinueButton", "NavHomeLabel", "NavMenuLabel", "NavNetSendLabel",
        "StatsSummaryText", "AllowlistSummaryText",
        "BlockedLogSummaryText", "BlocklistSummaryText", "BlocklistUpdateSummaryText",
    };

    static Localization()
    {
        Add("Connect", "연결", "接続");
        Add("Connecting...", "연결 중...", "接続中...");
        Add("Connected", "연결됨", "接続済み");
        Add("Disconnect", "연결 해제", "切断");
        Add("SNI Split", "SNI 분할", "SNI分割");
        Add("Private DNS lookups (recommended)", "비공개 DNS 조회 (권장)", "プライベートDNS検索（推奨）");
        Add("Hides the site name while connecting", "연결 중 사이트 이름 숨김", "接続中にサイト名を隠します");
        Add("Checks for encrypted handshakes", "암호화된 핸드셰이크 확인", "暗号化されたハンドシェイクを確認");
        Add("Not connected...", "연결 안 됨...", "未接続...");
        Add("home", "홈", "ホーム");
        Add("menu", "메뉴", "メニュー");
        Add("Menu", "메뉴", "メニュー");
        Add("Close menu", "메뉴 닫기", "メニューを閉じる");
        Add("APPEARANCE", "화면", "外観");
        Add("Theme", "테마", "テーマ");
        Add("Light", "라이트", "ライト");
        Add("Dark", "다크", "ダーク");
        Add("System", "시스템", "システム");
        Add("Light keeps the classic sky-blue look. Dark uses a calm sky-night palette. System follows Windows.",
            "라이트는 클래식 하늘색, 다크는 차분한 밤하늘 팔레트입니다. 시스템은 Windows 설정을 따릅니다.",
            "ライトは定番のスカイブルー、ダークは落ち着いた夜空の配色です。システムはWindowsの設定に従います。");
        Add("Language", "언어", "言語");
        Add("English", "English", "English");
        Add("한국어", "한국어", "한국어");
        Add("日本語", "日本語", "日本語");
        Add("Follow Windows (System), or pick English, 한국어 or 日本語. Changes apply immediately everywhere.",
            "Windows 설정을 따르거나(System) English · 한국어 · 日本語 중에서 고르세요. 앱 전체에 바로 적용됩니다.",
            "Windowsの設定に従う（システム）か、English・한국어・日本語から選択できます。アプリ全体にすぐ反映されます。");
        Add("UPDATES", "업데이트", "アップデート");
        Add("Auto-check updates on launch", "실행 시 자동 업데이트 확인", "起動時に自動でアップデート確認");
        Add("Checks quietly when NetMode opens and only speaks up when a new version is ready.",
            "NetMode를 열 때 조용히 확인하고 새 버전이 준비됐을 때만 알려 줍니다.",
            "NetModeを開いたときに静かに確認し、新しいバージョンがあるときだけ知らせます。");
        Add("GitHub release check", "GitHub 릴리스 확인", "GitHubリリース確認");
        Add("Not checked yet.", "아직 확인하지 않았습니다.", "まだ確認していません。");
        Add("Check for updates", "업데이트 확인", "アップデートを確認");
        Add("Open Releases", "릴리스 열기", "リリースを開く");
        Add("ABOUT", "정보", "情報");
        Add("Version", "버전", "バージョン");
        Add("Privacy", "개인정보", "プライバシー");
        Add("No browsing logs are saved to disk. Only your app settings are stored, in your user config folder.",
            "브라우징 로그는 디스크에 저장되지 않습니다. 앱 설정만 사용자 설정 폴더에 저장됩니다.",
            "閲覧ログはディスクに保存されません。アプリ設定のみがユーザー設定フォルダーに保存されます。");
        Add("Reset Welcome Screen", "시작 화면 초기화", "ウェルカム画面をリセット");
        Add("GitHub repository", "GitHub 저장소", "GitHubリポジトリ");
        Add("Advanced options", "고급 옵션", "詳細オプション");
        Add("Ad blocking, tunnel or proxy mode, custom DNS server, split pieces, local port, diagnostics",
            "광고 차단, 터널·프록시 모드, 사용자 지정 DNS 서버, 분할 조각, 로컬 포트, 진단",
            "広告ブロック、トンネル・プロキシモード、カスタムDNSサーバー、分割数、ローカルポート、診断");
        Add("ADVANCED", "고급", "詳細");

        // Real-time DNS switching + DoH URL
        Add("Real-time DNS switching", "실시간 DNS 전환", "リアルタイムDNS切替");
        Add("On: picks the fastest DoH resolver (Cloudflare · Google · Quad9) in real time. Off: uses the DoH server URL below.",
            "켜짐: 가장 빠른 DoH 해석기(Cloudflare · Google · Quad9)를 실시간으로 고릅니다. 꺼짐: 아래 DoH 서버 URL을 사용합니다.",
            "オン：最速のDoHリゾルバー（Cloudflare · Google · Quad9）をリアルタイムに選びます。オフ：下のDoHサーバーURLを使用します。");
        Add("● Live · {0} · {1} ms", "● 실시간 · {0} · {1} ms", "● ライブ · {0} · {1} ms");
        Add("● Live · {0}", "● 실시간 · {0}", "● ライブ · {0}");
        Add("Finding the fastest resolver…", "가장 빠른 해석기를 찾는 중…", "最速のリゾルバーを探しています…");
        Add("Picks the fastest resolver when connected", "연결하면 가장 빠른 해석기를 고릅니다", "接続すると最速のリゾルバーを選びます");
        Add("DoH server URL", "DoH 서버 URL", "DoHサーバーURL");
        Add("DoH server (live)", "DoH 서버 (실시간)", "DoHサーバー（ライブ）");
        Add("The DNS-over-HTTPS server used to look up website addresses. The default works everywhere.",
            "웹사이트 주소를 조회하는 DNS-over-HTTPS 서버입니다. 기본값은 어디서나 작동합니다.",
            "ウェブサイトのアドレスを調べるDNS-over-HTTPSサーバーです。既定値はどこでも動作します。");
        Add("This is the resolver that answered fastest right now; it updates live while connected. Turn the switch off to pin your own DoH server.",
            "지금 가장 빠르게 응답한 해석기이며 연결 중 실시간으로 바뀝니다. 직접 DoH 서버를 고정하려면 스위치를 끄세요.",
            "今もっとも速く応答したリゾルバーで、接続中はライブに切り替わります。独自のDoHサーバーを固定するにはスイッチをオフにしてください。");

        // Random split pattern
        Add("Random split pattern", "무작위 분할 패턴", "ランダム分割パターン");
        Add("Vary the TLS split size and timing on every connection (split mode only).",
            "연결할 때마다 TLS 분할 크기와 타이밍을 바꿉니다(분할 모드 전용).",
            "接続のたびにTLS分割サイズとタイミングを変えます（分割モードのみ）。");

        // Ad & tracker blocking
        Add("Ad & tracker blocking", "광고 및 추적 차단", "広告・トラッカー遮断");
        Add("Blocks ad, tracker, malware and scam domains using NetMode's own engine and the ShadowWhisperer blocklist (Unlicense / public domain). On by default.",
            "NetMode 자체 엔진과 ShadowWhisperer 차단 목록(Unlicense / 퍼블릭 도메인)으로 광고·추적·악성코드·사기 도메인을 차단합니다. 기본값 켜짐.",
            "NetMode独自のエンジンとShadowWhispererブロックリスト（Unlicense／パブリックドメイン）で広告・トラッカー・マルウェア・詐欺ドメインを遮断します。既定はオン。");
        Add("Blocked: {0}", "차단됨: {0}", "遮断済み: {0}");
        Add("Blocks ads and trackers while connected", "연결하면 광고와 추적을 차단합니다", "接続中は広告とトラッカーを遮断します");

        // Split + tunnel + system proxy
        Add("SNI split pieces", "SNI 분할 조각", "SNI分割ピース");
        Add("Split delay (ms)", "분할 지연 (ms)", "分割遅延 (ms)");
        Add("Pause between split pieces. 1 ms keeps pages snappy; raise it only if a network needs it (0-1000).",
            "분할 조각 사이의 멈춤 시간입니다. 1 ms면 빠르고, 네트워크가 필요로 할 때만 올리세요(0-1000).",
            "分割ピース間の待ち時間です。1 msで軽快に動き、ネットワークが必要とする場合のみ上げてください（0-1000）。");
        Add("Local proxy port", "로컬 프록시 포트", "ローカルプロキシポート");
        Add("Full-device tunnel (Wintun)", "전체 기기 터널 (Wintun)", "フルデバイストンネル（Wintun）");
        Add("Routes all apps, games and QUIC through the NetMode TUN engine with DoH DNS 10.0.0.2 (IPv4 + IPv6). Wintun is bundled with NetMode and Administrator permission unlocks full-device protection; NetMode asks once on launch and falls back to the Windows system HTTP proxy in Browser-only mode.",
            "모든 앱·게임·QUIC을 DoH DNS 10.0.0.2(IPv4 + IPv6)가 있는 NetMode TUN 엔진으로 보냅니다. Wintun은 NetMode에 포함되어 있으며 관리자 권한으로 전체 기기 보호가 켜집니다. 실행 시 한 번 묻고, 브라우저 전용 모드에서는 Windows 시스템 HTTP 프록시로 전환합니다.",
            "すべてのアプリ・ゲーム・QUICをDoH DNS 10.0.0.2（IPv4 + IPv6）付きのNetMode TUNエンジンを通します。WintunはNetModeに同梱され、管理者権限でフルデバイス保護が有効になります。起動時に一度確認し、ブラウザーのみモードではWindowsシステムHTTPプロキシに切り替わります。");
        Add("Apply to all browsers & supported apps", "모든 브라우저 및 지원 앱에 적용", "すべてのブラウザーと対応アプリに適用");
        Add("While connected, NetMode sets the Windows system proxy to 127.0.0.1:<port> and restores your original proxy automatically when you disconnect or exit.",
            "연결 중에는 Windows 시스템 프록시를 127.0.0.1:<port>로 설정하고, 연결을 끊거나 종료하면 원래 프록시를 자동으로 복원합니다.",
            "接続中はWindowsのシステムプロキシを 127.0.0.1:<port> に設定し、切断または終了時に元のプロキシを自動で復元します。");
        Add("Loopback only — the proxy listens on 127.0.0.1 and is never exposed to your local network.",
            "루프백 전용 — 프록시는 127.0.0.1에서만 수신하며 로컬 네트워크에 노출되지 않습니다.",
            "ループバック専用 — プロキシは127.0.0.1のみで待ち受け、ローカルネットワークには公開されません。");
        Add("Scope: the full-device tunnel covers every IPv4/IPv6 TCP and UDP flow (games, QUIC and voice included) and resolves DNS over DoH when Administrator permission is allowed; the official wintun.dll is bundled with NetMode. In Browser-only mode, NetMode uses the Windows system proxy, which covers browsers and apps that honour WinINET.",
            "범위: 전체 기기 터널은 모든 IPv4/IPv6 TCP·UDP 흐름(게임·QUIC·음성 포함)을 다루고 관리자 권한이 허용되면 DNS를 DoH로 해석합니다. 공식 wintun.dll은 NetMode에 포함되어 있습니다. 브라우저 전용 모드에서는 Windows 시스템 프록시를 사용해 브라우저와 WinINET을 따르는 앱을 보호합니다.",
            "範囲：フルデバイストンネルはすべてのIPv4/IPv6 TCP・UDP通信（ゲーム・QUIC・音声を含む）を扱い、管理者権限が許可されるとDNSをDoHで解決します。公式のwintun.dllはNetModeに同梱されています。ブラウザーのみモードではWindowsシステムプロキシを使用し、ブラウザーとWinINETに従うアプリを保護します。");
        Add("Save changes", "변경 사항 저장", "変更を保存");
        Add("STARTUP", "시작", "スタートアップ");
        Add("Start minimized to tray", "트레이로 최소화하여 시작", "トレイに最小化して起動");
        Add("NetMode starts in the system tray without opening the window. Click the tray icon at any time to open it.",
            "NetMode는 창을 열지 않고 시스템 트레이에서 시작합니다. 트레이 아이콘을 클릭하면 언제든 열 수 있습니다.",
            "NetModeはウインドウを開かずシステムトレイで起動します。トレイアイコンをクリックすればいつでも開けます。");
        Add("Minimize", "최소화", "最小化");
        Add("Close", "닫기", "閉じる");

        // Dynamic status copy
        Add("Full-device tunnel · DNS 10.0.0.2", "전체 기기 터널 · DNS 10.0.0.2", "フルデバイストンネル · DNS 10.0.0.2");
        Add("System HTTP proxy (full-device tunnel unavailable) · 127.0.0.1:", "시스템 HTTP 프록시 (전체 터널 사용 불가) · 127.0.0.1:", "システムHTTPプロキシ（フルデバイストンネル不可） · 127.0.0.1:");
        Add("Local proxy · 127.0.0.1:", "로컬 프록시 · 127.0.0.1:", "ローカルプロキシ · 127.0.0.1:");
        Add(" · System proxy on", " · 시스템 프록시 켜짐", " · システムプロキシオン");
        Add("Administrator permission was cancelled. Continuing in Browser-only mode.",
            "관리자 권한 요청이 취소되었습니다. 브라우저 전용 모드로 계속합니다.",
            "管理者権限の要求がキャンセルされました。ブラウザーのみモードで続行します。");
        Add("Could not request Administrator permission. Continuing in Browser-only mode.",
            "관리자 권한을 요청하지 못했습니다. 브라우저 전용 모드로 계속합니다.",
            "管理者権限を要求できませんでした。ブラウザーのみモードで続行します。");
        Add("Browser-only mode: browsers and proxy-aware apps use the Windows system proxy.",
            "브라우저 전용 모드: 브라우저와 프록시 지원 앱이 Windows 시스템 프록시를 사용합니다.",
            "ブラウザーのみモード：ブラウザーとプロキシ対応アプリはWindowsシステムプロキシを使用します。");
        Add("Full-device tunnel could not start; using the Windows system HTTP proxy mode.",
            "전체 기기 터널을 시작하지 못해 Windows 시스템 HTTP 프록시 모드를 사용합니다.",
            "フルデバイストンネルを開始できなかったため、WindowsシステムHTTPプロキシモードを使用します。");
        Add("Could not start the local proxy.", "로컬 프록시를 시작하지 못했습니다.", "ローカルプロキシを開始できませんでした。");
        Add("Could not restart the local proxy.", "로컬 프록시를 다시 시작하지 못했습니다.", "ローカルプロキシを再起動できませんでした。");
        Add("Could not enable the Windows system proxy: ", "Windows 시스템 프록시를 켜지 못했습니다: ", "Windowsシステムプロキシを有効にできませんでした：");
        Add("unknown error", "알 수 없는 오류", "不明なエラー");
        Add("Enter a valid DoH URL that starts with https:// or http://.", "https:// 또는 http://로 시작하는 올바른 DoH URL을 입력하세요.", "https:// または http:// で始まる有効なDoH URLを入力してください。");
        Add("SNI split size must be a whole number between {0} and {1}.", "SNI 분할 크기는 {0}에서 {1} 사이의 정수여야 합니다.", "SNI分割サイズは{0}から{1}の整数で指定してください。");
        Add("Split delay must be a whole number between {0} and {1} ms.", "분할 지연은 {0}에서 {1} ms 사이의 정수여야 합니다.", "分割遅延は{0}から{1} msの整数で指定してください。");
        Add("Port must be a whole number between 1 and 65535.", "포트는 1에서 65535 사이의 정수여야 합니다.", "ポートは1から65535の整数で指定してください。");
        Add("Saved.", "저장되었습니다.", "保存しました。");
        Add("Saved and applied.", "저장하고 적용했습니다.", "保存して適用しました。");
        Add("Could not start the installer. Opening the release page instead.", "설치 프로그램을 시작하지 못해 릴리스 페이지를 엽니다.", "インストーラーを開始できなかったため、リリースページを開きます。");
        // v0.5.8: SHA-256 installer verification messages
        Add("The update could not be verified because no SHA-256 checksum was published for it, so it was not run. Opening the release page instead.",
            "업데이트 파일의 SHA-256 체크섬이 게시되어 있지 않아 확인할 수 없으므로 실행하지 않았어요. 대신 릴리스 페이지를 엽니다.",
            "SHA-256 チェックサムが公開されていないため更新ファイルを確認できず、実行しませんでした。代わりにリリースページを開きます。");
        Add("The update file failed its SHA-256 checksum verification and was deleted. It was not run. Opening the release page instead.",
            "업데이트 파일이 SHA-256 체크섬 확인을 통과하지 못해 삭제했고 실행하지 않았어요. 대신 릴리스 페이지를 엽니다.",
            "更新ファイルは SHA-256 チェックサムの検証に失敗したため削除し、実行しませんでした。代わりにリリースページを開きます。");
        Add("The update download was incomplete or failed, so it was not run. Opening the release page instead.",
            "업데이트 다운로드가 불완전하거나 실패해서 실행하지 않았어요. 대신 릴리스 페이지를 엽니다.",
            "更新のダウンロードが不完全か失敗したため実行しませんでした。代わりにリリースページを開きます。");
        Add("A new version of NetMode is available ({0}).\nYou are currently running {1}.\n\nOpen the download page now?",
            "새 NetMode 버전({0})이 있습니다.\n현재 실행 중인 버전은 {1}입니다.\n\n지금 다운로드 페이지를 열까요?",
            "新しいNetMode（{0}）が利用可能です。\n現在実行中のバージョンは{1}です。\n\n今すぐダウンロードページを開きますか？");
        Add("NetMode Update Available", "NetMode 업데이트 가능", "NetModeアップデートあり");

        // Update prompt window / elevation prompt / tray / updater messages
        Add("NetMode Update", "NetMode 업데이트", "NetModeアップデート");
        Add("Update now", "지금 업데이트", "今すぐアップデート");
        Add("Later", "나중에", "あとで");
        Add("A newer version is available. NetMode will download the official installer from GitHub, verify it, and install the update.",
            "새 버전이 있습니다. NetMode가 GitHub에서 공식 설치 프로그램을 내려받아 확인한 뒤 업데이트를 설치합니다.",
            "新しいバージョンがあります。NetModeがGitHubから公式インストーラーをダウンロードして確認し、アップデートをインストールします。");
        Add("Administrator Permission", "관리자 권한", "管理者権限");
        Add("NET. Mode needs Administrator permission to protect your entire internet connection (all apps, games, and UDP).",
            "NET. Mode가 모든 인터넷 연결(모든 앱·게임·UDP)을 보호하려면 관리자 권한이 필요합니다.",
            "NET. Modeがすべてのインターネット接続（すべてのアプリ・ゲーム・UDP）を保護するには管理者権限が必要です。");
        Add("Browser only", "브라우저 전용", "ブラウザーのみ");
        Add("Allow (full protection)", "허용 (전체 보호)", "許可（フル保護）");
        Add("Open NetMode", "NetMode 열기", "NetModeを開く");
        Add("Exit", "종료", "終了");
        Add("NetMode - Connected ({0})", "NetMode - 연결됨 ({0})", "NetMode - 接続済み（{0}）");
        Add("NetMode - Not connected", "NetMode - 연결 안 됨", "NetMode - 未接続");
        Add("Checking GitHub releases...", "GitHub 릴리스 확인 중...", "GitHubリリースを確認中...");
        Add("Update available: {0}", "업데이트 가능: {0}", "アップデートあり: {0}");
        Add("Up to date.", "최신 상태입니다.", "最新です。");
        Add("Up to date ({0}).", "최신 상태 ({0}).", "最新です（{0}）。");
        Add("No published release yet.", "아직 게시된 릴리스가 없습니다.", "まだ公開されたリリースがありません。");
        Add("Could not check for updates.", "업데이트를 확인하지 못했습니다.", "アップデートを確認できませんでした。");
        Add("Could not reach GitHub. Check your connection and try again.", "GitHub에 연결하지 못했습니다. 연결을 확인하고 다시 시도하세요.", "GitHubに接続できませんでした。接続を確認して再試行してください。");
        Add("GitHub API returned HTTP {0}.", "GitHub API가 HTTP {0}을(를) 반환했습니다.", "GitHub APIがHTTP {0}を返しました。");
        Add("The release response had no version tag.", "릴리스 응답에 버전 태그가 없습니다.", "リリース応答にバージョンタグがありません。");
        Add("NetMode is still running in the system tray. Right-click the icon and choose Exit to quit.",
            "NetMode가 시스템 트레이에서 계속 실행 중입니다. 아이콘을 오른쪽 클릭하고 종료를 선택하세요.",
            "NetModeはシステムトレイで実行中です。アイコンを右クリックして終了を選んでください。");
        Add("NetMode {0} is ready", "NetMode {0} 준비 완료", "NetMode {0} の準備ができました");
        Add("A newer version is available. NetMode will download the official installer from GitHub, then close and run the setup so the update finishes on its own. Your settings stay as they are.",
            "새 버전이 있습니다. NetMode가 GitHub에서 공식 설치 프로그램을 내려받은 뒤 종료하고 설치를 실행해 업데이트를 자동으로 마칩니다. 설정은 그대로 유지됩니다.",
            "新しいバージョンがあります。NetModeがGitHubから公式インストーラーをダウンロードし、終了してセットアップを実行するため、アップデートは自動で完了します。設定はそのままです。");

        // Protection self-check (v0.5.4)
        Add("PROTECTION", "보호", "保護");
        Add("Quick live check of your protection right now", "지금 내 보호 상태를 빠르게 점검합니다", "現在の保護状態をすばやく確認します");
        Add("Check protection", "보호 상태 점검", "保護をチェック");
        Add("Protection check", "보호 상태 점검", "保護チェック");
        Add("Checking…", "점검 중…", "確認中…");
        Add("PASS", "통과", "合格");
        Add("WARN", "주의", "注意");
        Add("FAIL", "실패", "不合格");
        Add("Encrypted DNS (DoH)", "암호화 DNS (DoH)", "暗号化DNS（DoH）");
        Add("{0} answered · {1} ms", "{0} 응답 · {1} ms", "{0} が応答 · {1} ms");
        Add("{0} answered", "{0} 응답", "{0} が応答");
        Add("DoH lookup failed", "DoH 조회에 실패했습니다", "DoH検索に失敗しました");
        Add("Not connected", "연결 안 됨", "未接続");
        Add("SNI protection (Split / ECH)", "SNI 보호 (분할 / ECH)", "SNI保護（分割 / ECH）");
        Add("SNI Split on · random split {0}", "SNI 분할 켜짐 · 무작위 분할 {0}", "SNI分割オン · ランダム分割 {0}");
        Add("ECH check on", "ECH 확인 켜짐", "ECHチェック オン");
        Add("DoH mode encrypts DNS only — pick SNI Split or ECH", "DoH 모드는 DNS만 암호화합니다 — SNI 분할이나 ECH를 고르세요", "DoHモードはDNSのみ暗号化 — SNI分割かECHを選んでください");
        Add("on", "켜짐", "オン");
        Add("off", "꺼짐", "オフ");
        Add("{0} blocked locally", "{0} 로컬 차단 확인", "{0} をローカルで遮断確認");
        Add("Turned off", "꺼져 있음", "オフ");
        Add("Blocklist did not match {0}", "차단 목록에서 {0}을(를) 찾지 못했습니다", "ブロックリストが {0} に一致しません");
        Add("DNS blocking blocks separate ad/tracker domains, not same-domain/first-party page overlays.",
            "DNS 차단은 별도의 광고·추적 도메인을 막으며, 같은 도메인의 페이지 자체 광고(퍼스트파티 오버레이)는 막지 않습니다.",
            "DNS遮断は別ドメインの広告・トラッカーを遮断し、同一ドメインのページ内広告（ファーストパーティ）は遮断しません。");
        Add("Leak & tunnel scope", "유출 및 터널 범위", "漏洩とトンネルの範囲");
        Add("Full-device tunnel — every app, game and QUIC is covered", "전체 기기 터널 — 모든 앱·게임·QUIC 보호", "フルデバイストンネル — すべてのアプリ・ゲーム・QUICを保護");
        Add("Proxy fallback — only apps that use the proxy are covered", "프록시 대체 — 프록시를 쓰는 앱만 보호", "プロキシ代替 — プロキシ対応アプリのみ保護");
        Add("Not connected — traffic is not protected", "연결 안 됨 — 트래픽이 보호되지 않습니다", "未接続 — 通信は保護されていません");
        Add("Not connected — SNI protection is off", "연결 안 됨 — SNI 보호가 꺼져 있습니다", "未接続 — SNI保護はオフです");
        Add("Not connected — ad blocking is off", "연결 안 됨 — 광고 차단이 꺼져 있습니다", "未接続 — 広告ブロックはオフです");
        Add("Re-check", "다시 점검", "再チェック");

        // Live stats mini graph (v0.5.5)
        Add("Live stats", "실시간 통계", "ライブ統計");
        Add("This session at a glance", "이번 연결 한눈에 보기", "このセッションの概要");
        Add("Total DNS", "총 DNS", "総DNS");
        Add("Ads Blocked", "차단된 광고", "ブロックした広告");
        Add("Allowed Exceptions", "예외 허용", "例外で許可");
        Add("DNS response time (ms)", "DNS 응답 시간(ms)", "DNS 応答時間 (ms)");
        Add("{0} ms", "{0} ms", "{0} ms");
        Add("— ms", "— ms", "— ms");
        Add("Ads blocked (last 2 min)", "광고 차단 (최근 2분)", "ブロックした広告（直近2分）");
        Add("{0} blocked", "{0}개 차단", "{0}件ブロック");
        Add("None", "없음", "なし");
        Add("Kept in memory only · zero browsing history saved", "메모리에만 저장 · 방문 기록은 하나도 저장하지 않아요", "メモリ内のみ · 閲覧履歴は一切保存しません");
        Add("Not connected — connect to collect live stats", "연결되지 않음 — 연결하면 실시간 통계가 쌓여요", "未接続 — 接続するとライブ統計が貯まります");
        Add("DNS — · ads — · — ms", "DNS — · 광고 — · — ms", "DNS — · 広告 — · — ms");
        Add("DNS {0} · ads {1} · {2}", "DNS {0} · 광고 {1} · {2}", "DNS {0} · 広告 {1} · {2}");

        // Ad-block allowlist (v0.5.5)
        Add("Allowed sites", "허용 사이트", "許可するサイト");
        Add("Allowed sites (ad-block exceptions)", "허용 사이트 (광고 차단 예외)", "許可するサイト（広告ブロック例外）");
        Add("Sites here are never blocked by ad blocking, so a game or page that breaks can be fixed site by site. Subdomains are covered too.",
            "이 목록의 사이트는 광고 차단에서 제외돼요. 광고 차단 때문에 게임이나 페이지가 안 될 때 사이트별로 풀 수 있어요. 하위 도메인까지 함께 허용됩니다.",
            "ここに追加したサイトは広告ブロックの対象外になります。ゲームやページが動かないときにサイトごとに解除できます。サブドメインも対象です。");
        Add("These domains skip ad blocking. Subdomains like sub.example.com are allowed too.",
            "이 도메인들은 광고 차단을 건너뛰어요. sub.example.com 같은 하위 도메인도 허용됩니다.",
            "これらのドメインは広告ブロックをスキップします。sub.example.com などのサブドメインも許可されます。");
        Add("Allow", "허용", "許可");
        Add("Remove", "삭제", "削除");
        Add("No allowed sites yet", "아직 허용한 사이트가 없어요", "許可したサイトはまだありません");
        Add("{0} allowed", "{0}개 허용", "{0}件を許可");
        Add("1 site", "1개 사이트", "1件のサイト");
        Add("{0} sites", "{0}개 사이트", "{0}件のサイト");
        Add("Enter a domain like example.com", "example.com 같은 도메인을 입력해 주세요", "example.com のようなドメインを入力してください");
        Add("Already allowed", "이미 허용된 사이트예요", "すでに許可されています");
        Add("Applied right away · no reconnect needed", "바로 적용돼요 · 다시 연결할 필요 없음", "すぐに反映 · 再接続は不要です");
        Add("Done", "완료", "完了");

        // v0.5.6: categories, My Blocklist, recent blocks, list updates
        Add("Ads category", "광고 분류", "広告カテゴリ");
        Add("Tracking category", "추적 분류", "トラッキングカテゴリ");
        Add("Malware & Scam category", "악성코드·사기 분류", "マルウェア・詐欺カテゴリ");
        Add("Ads", "광고", "広告");
        Add("Tracking", "추적", "トラッキング");
        Add("Malware & Scam", "악성코드·사기", "マルウェア・詐欺");
        Add("Pick which built-in categories are blocked. Each list is the ShadowWhisperer blocklist (Unlicense / public domain) and changes apply immediately.",
            "차단할 기본 분류를 고릅니다. 모두 ShadowWhisperer 차단 목록(Unlicense / 퍼블릭 도메인)이며 바꾸면 바로 적용됩니다.",
            "遮断する基本カテゴリを選びます。各リストはShadowWhispererリスト（Unlicense／パブリックドメイン）で、変更はすぐに反映されます。");
        Add("Recent blocks", "최근 차단 기록", "最近のブロック");
        Add("See what was blocked · tap Allow to unblock", "무엇이 차단됐는지 보고 한 번에 허용", "何がブロックされたか確認・許可はワンタップ");
        Add("{0} blocked this session · kept in memory only", "이번 연결에서 {0}개 차단 · 메모리에만 저장", "このセッションで {0} 件ブロック · メモリのみ");
        Add("Newest first · cleared when you disconnect", "최신순 · 연결을 끊으면 지워져요", "新しい順 · 切断すると消えます");
        Add("Not connected — connect to see blocked domains", "연결 안 됨 — 연결하면 차단 기록이 보여요", "未接続 — 接続するとブロック履歴が表示されます");
        Add("{0} of the last {1} blocks shown", "최근 {1}개 중 {0}개 표시", "直近{1}件のうち {0} 件を表示");
        Add("Nothing blocked yet", "아직 차단된 기록이 없어요", "まだブロックされたものはありません");
        Add("Kept in memory only · never written to disk", "메모리에만 보관 · 디스크에 저장하지 않아요", "メモリ内のみ · ディスクには保存しません");
        Add("{0} · via CNAME → {1}", "{0} · CNAME 경유 → {1}", "{0} · CNAME経由 → {1}");
        Add("Allowed", "허용됨", "許可済み");
        Add("My Blocklist", "내 차단 목록", "マイブロックリスト");
        Add("These domains are always blocked. Subdomains like sub.example.com are blocked too.",
            "이 도메인들은 항상 차단됩니다. sub.example.com 같은 하위 도메인도 함께 차단돼요.",
            "このドメインは常に遮断されます。sub.example.com のようなサブドメインも対象です。");
        Add("Block", "차단", "遮断");
        Add("Already blocked", "이미 차단된 도메인이에요", "すでに遮断されています");
        Add("No custom blocks yet", "아직 추가한 차단 도메인이 없어요", "カスタム遮断はまだありません");
        Add("Domains you add here are always blocked on top of the categories. Subdomains are covered too. Applied right away — no reconnect needed.",
            "여기에 추가한 도메인은 분류와 별개로 항상 차단됩니다. 하위 도메인도 함께 차단되며 다시 연결할 필요 없이 바로 적용돼요.",
            "ここに追加したドメインはカテゴリとは別に常に遮断されます。サブドメインも対象で、再接続なしですぐ反映されます。");
        Add("Check blocklist updates", "차단 목록 업데이트 확인", "ブロックリスト更新を確認");
        Add("Bundled list · tap to check for updates", "기본 내장 목록 · 눌러서 업데이트 확인", "同梱リスト · タップして更新確認");
        Add("Bundled list · {0} domains", "기본 내장 목록 · {0}개 도메인", "同梱リスト · {0} ドメイン");
        Add("Updated {0} · {1} domains", "{0} 업데이트 · {1}개 도메인", "{0} 更新 · {1} ドメイン");
        Add("Updated · {0} domains", "업데이트됨 · {0}개 도메인", "更新済み · {0} ドメイン");
        Add("Downloads the latest ShadowWhisperer lists (Unlicense) and saves them on this device. Offline or on any error the bundled list keeps working.",
            "최신 ShadowWhisperer 목록(Unlicense)을 내려받아 이 기기에 저장합니다. 오프라인이거나 실패하면 기본 내장 목록으로 계속 작동해요.",
            "最新のShadowWhispererリスト（Unlicense）を取得して端末に保存します。オフラインや失敗時は同梱リストでそのまま動作します。");
        Add("Checking for list updates…", "차단 목록 업데이트 확인 중…", "リストの更新を確認中…");
        Add("Blocklist updated", "차단 목록을 업데이트했어요", "ブロックリストを更新しました");
        Add("Couldn't check · using the current list", "확인하지 못했어요 · 현재 목록으로 계속해요", "確認できませんでした · 現在のリストで続行します");
        Add("Connect first to check for list updates", "목록 업데이트를 확인하려면 먼저 연결하세요", "リスト更新の確認には先に接続してください");

        // v0.5.7: email breach check (LeakCheck Public API) + category lock + battery prompt
        Add("Email breach check", "이메일 유출 확인", "メール漏洩チェック");
        Add("Check if your email was exposed in a data breach", "내 이메일이 데이터 유출에 노출됐는지 확인", "メールがデータ漏洩に含まれていないか確認");
        Add("See whether this email address appears in known data breaches.",
            "이 이메일 주소가 알려진 데이터 유출에 포함됐는지 확인합니다.",
            "このメールアドレスが既知のデータ漏洩に含まれているか確認します。");
        Add("Your email is hashed locally (SHA-256) before lookup; only the hash is sent to LeakCheck. If you register it for daily alerts, the address is saved on this device only.",
            "이메일은 조회 전에 기기에서 SHA-256으로 해시되며, LeakCheck에는 해시만 전송돼요. 매일 자동 알림으로 등록하면 표시용 이메일 주소는 이 기기에만 저장돼요.",
            "メールは照会前に端末内で SHA-256 でハッシュ化され、LeakCheck にはハッシュのみ送信されます。毎日の自動通知に登録すると、表示用のメールアドレスはこの端末にのみ保存されます。");
        Add("Check", "확인", "確認");
        Add("Checking LeakCheck…", "LeakCheck 확인 중…", "LeakCheck を確認中…");
        Add("No breaches found", "유출된 기록이 없어요", "漏洩は見つかりませんでした");
        Add("This email address was not found in the LeakCheck breach dataset.",
            "이 이메일 주소는 LeakCheck 유출 데이터에서 찾지 못했어요.",
            "このメールアドレスは LeakCheck の漏洩データに見つかりませんでした。");
        Add("{0} breaches found", "유출 {0}건 발견", "{0} 件の漏洩が見つかりました");
        Add("Exposed data", "노출된 정보", "漏洩した情報");
        Add("Breached sites", "유출된 사이트", "漏洩したサイト");
        Add("Showing the first {0} of {1} sources", "전체 {1}건 중 처음 {0}건 표시", "全 {1} 件のうち最初の {0} 件を表示");
        Add("Enter a valid email address.", "올바른 이메일 주소를 입력해 주세요.", "有効なメールアドレスを入力してください。");
        Add("Too many requests. Wait a moment and try again.",
            "요청이 너무 많아요. 잠시 뒤에 다시 시도해 주세요.",
            "リクエストが多すぎます。少し待ってからもう一度お試しください。");
        Add("Could not reach LeakCheck. Check your connection and try again.",
            "LeakCheck에 연결하지 못했어요. 인터넷 연결을 확인하고 다시 시도해 주세요.",
            "LeakCheck に接続できませんでした。インターネット接続を確認してもう一度お試しください。");
        Add("The request to LeakCheck timed out. Try again.",
            "LeakCheck 요청 시간이 초과됐어요. 다시 시도해 주세요.",
            "LeakCheck へのリクエストがタイムアウトしました。もう一度お試しください。");
        Add("LeakCheck is having trouble right now. Try again later.",
            "LeakCheck가 지금 응답에 어려움을 겪고 있어요. 잠시 뒤에 다시 시도해 주세요.",
            "LeakCheck が現在応答しにくい状態です。しばらくしてからもう一度お試しください。");
        Add("LeakCheck returned an unexpected response.",
            "LeakCheck가 예상하지 못한 응답을 보냈어요.",
            "LeakCheck から予期しない応答が返りました。");
        Add("Turn on Ad & tracker blocking to use category settings",
            "분류 설정을 사용하려면 광고·추적 차단을 켜세요",
            "カテゴリ設定を使うには広告・トラッキングブロックをオンにしてください");
        // v0.6.0: NetSend + daily email breach watch
        Add("NetSend", "NetSend", "NetSend");
        Add("Send files, text and links over your local network", "같은 네트워크에서 파일과 글자, 링크를 바로 보내세요", "同じネットワークでファイルやテキスト、リンクを直接送れます");
        Add("Scan", "검색", "スキャン");
        Add("Ready", "준비됨", "準備完了");
        Add("THIS DEVICE", "이 기기", "この端末");
        Add("NEARBY DEVICES", "근처 기기", "近くの端末");
        Add("No devices found yet", "아직 찾은 기기가 없어요", "まだ端末が見つかりません");
        Add("Connect both devices to the same Wi-Fi, or type a direct IP such as 192.168.0.10 below. Works over WireGuard VPN too.", "두 기기를 같은 Wi-Fi에 연결하거나 아래에 192.168.0.10 같은 직접 IP를 입력하세요. WireGuard VPN에서도 됩니다.", "2台を同じWi-Fiにつなぐか、下に192.168.0.10のような直接IPを入力してください。WireGuard VPNでも使えます。");
        Add("DIRECT IP", "직접 IP", "直接IP");
        Add("File", "파일", "ファイル");
        Add("Text · Link", "글자 · 링크", "テキスト・リンク");
        Add("Choose a file", "파일 선택", "ファイルを選ぶ");
        Add("Send file", "파일 보내기", "ファイルを送る");
        Add("Send text", "글자 보내기", "テキストを送る");
        Add("SECURITY CODE", "보안 코드", "セキュリティコード");
        Add("Incoming file", "파일이 도착했어요", "ファイルが届きました");
        Add("Incoming text", "글자가 도착했어요", "テキストが届きました");
        Add("Check that the other device shows this same 6-digit code.", "상대 기기에도 같은 6자리 코드가 뜨는지 확인하세요.", "相手の端末にも同じ6桁のコードが表示されているか確認してください。");
        Add("Nothing is received until you accept.", "수락하기 전에는 아무 내용도 받지 않아요.", "承認するまで内容は受信されません。");
        Add("Accept", "수락", "承認");
        Add("Reject", "거절", "拒否");
        Add("Security code", "보안 코드", "セキュリティコード");
        Add("Waiting for the other device…", "상대 기기의 응답을 기다리는 중…", "相手の端末からの応答を待っています…");
        Add("The other device must show this same code.", "상대 기기에도 이 코드가 보여야 합니다.", "相手の端末にもこのコードが表示されている必要があります。");
        Add("Copied to clipboard", "클립보드에 복사했어요", "クリップボードにコピーしました");
        Add("Select a device or type a direct IP first.", "먼저 기기를 고르거나 직접 IP를 입력하세요.", "先に端末を選ぶか直接IPを入力してください。");
        Add("Choose a file to send first.", "먼저 보낼 파일을 선택하세요.", "先に送るファイルを選んでください。");
        Add("Type something to send first.", "먼저 보낼 글자를 입력하세요.", "先に送るテキストを入力してください。");
        Add("Declined on the other device", "상대 기기에서 거절했어요", "相手が拒否しました");
        Add("Declined", "거절했어요", "拒否しました");
        Add("Cancelled", "취소했어요", "キャンセルしました");
        Add("Timed out — nothing was transferred", "시간이 초과돼 아무것도 전송되지 않았어요", "タイムアウトしました — 何も送信されていません");
        Add("Transfer failed", "전송에 실패했어요", "送信に失敗しました");
        Add("Sent", "보냈어요", "送信しました");
        Add("Received", "받았어요", "受信しました");
        Add("Saved to {0}", "{0}에 저장했어요", "{0} に保存しました");
        Add("Copy", "복사", "コピー");
        Add("Open link", "링크 열기", "リンクを開く");
        Add("Dismiss", "닫기", "閉じる");
        Add("Preparing…", "준비 중…", "準備中…");
        Add("Connecting…", "연결 중…", "接続中…");
        Add("Cancel", "취소", "キャンセル");
        Add("LAN", "LAN", "LAN");
        Add("No network address", "네트워크 주소 없음", "ネットワークアドレスなし");
        Add("Windows", "Windows", "Windows");
        Add("Android", "Android", "Android");
        Add("Linux", "Linux", "Linux");
        Add("macOS", "macOS", "macOS");
        Add("Device", "기기", "端末");
        Add("{0} wants to send", "{0} 님이 보내려고 해요", "{0} さんが送信しようとしています");
        Add("Text · {0} characters", "글자 · {0}자", "テキスト · {0}文字");
        Add("Respond within {0} seconds", "{0}초 안에 응답하세요", "{0}秒以内に応答してください");
        Add("The other device is busy with another transfer", "상대 기기가 다른 전송 중이에요", "相手の端末は別の送信の最中です");
        Add("Daily automatic alert", "매일 자동 알림", "毎日の自動通知");
        Add("Checks once every 24 hours and alerts only when new breaches appear. Only a SHA-256 hash is sent to LeakCheck.", "24시간마다 한 번 확인하고 새 유출이 늘었을 때만 알려요. LeakCheck에는 SHA-256 해시만 전송됩니다.", "24時間ごとに1回確認し、新しい漏洩が増えたときだけ通知します。LeakCheckにはSHA-256ハッシュだけが送信されます。");
        Add("Register", "등록", "登録");
        Add("Remove", "해제", "解除");
        Add("Monitoring {0}", "{0} 모니터링 중", "{0} を監視中");
        Add("Last checked: {0} · {1} breaches", "마지막 확인: {0} · 유출 {1}건", "前回の確認: {0} · 漏洩 {1}件");
        Add("Not checked yet", "아직 확인 안 함", "まだ確認していません");
        Add("Next check: {0}", "다음 확인: {0}", "次の確認: {0}");
        Add("New breach found", "새 유출을 발견했어요", "新しい漏洩が見つかりました");
        Add("{0}: {1} → {2} breaches (+{3})", "{0}: 유출 {1}건 → {2}건 (+{3}건)", "{0}: 漏洩 {1}件 → {2}件 (+{3}件)");
        Add("Type an email and tap Register to monitor it daily.", "이메일을 입력하고 등록을 누르면 매일 확인해요.", "メールアドレスを入力して登録すると毎日確認します。");
        Add("Registered — turn on the switch to check every day.", "등록됐어요 — 매일 확인하려면 스위치를 켜세요.", "登録しました — 毎日確認するにはスイッチをオンにしてください。");
        Add("New breach found for {0}: {1} → {2} breaches", "{0}에서 새 유출을 발견했어요: {1}건 → {2}건", "{0} で新しい漏洩: {1}件 → {2}件");
        Add("Open NetMode to see details.", "NetMode를 열어 자세히 보세요.", "NetModeを開いて詳細を確認してください。");
        Add("Check now", "지금 확인", "今すぐ確認");
        Add("Enter an email address first.", "먼저 이메일 주소를 입력하세요.", "先にメールアドレスを入力してください。");
    }


    private static void Add(string en, string ko, string ja)
    {
        Ko[en] = ko;
        Ja[en] = ja;
    }

    public static string NormalizePreference(string? raw)
    {
        string value = (raw ?? string.Empty).Trim().ToLowerInvariant();
        return value is English or Korean or Japanese ? value : SystemLanguage;
    }

    /// <summary>Resolves a preference ("system" follows Windows) to en / ko / ja.</summary>
    public static string ResolveCulture(string? preference)
    {
        string pref = NormalizePreference(preference);
        if (pref != SystemLanguage)
        {
            return pref;
        }

        string two = CultureInfo.CurrentUICulture.TwoLetterISOLanguageName.ToLowerInvariant();
        return two is Korean or Japanese ? two : English;
    }

    public static void SetPreference(string? preference)
    {
        Current = ResolveCulture(preference);
    }

    public static string T(string en)
    {
        if (Current == Korean && Ko.TryGetValue(en, out string? ko))
        {
            return ko;
        }

        if (Current == Japanese && Ja.TryGetValue(en, out string? ja))
        {
            return ja;
        }

        return en;
    }

    public static string F(string enFormat, params object[] args)
    {
        return string.Format(CultureInfo.InvariantCulture, T(enFormat), args);
    }

    /// <summary>
    /// Translates every static TextBlock / Button / CheckBox content and
    /// tooltip in the logical tree of <paramref name="root"/>. Dynamic text
    /// owned by code is skipped (see DynamicNames) and refreshed separately.
    /// Safe to call repeatedly when switching languages.
    /// </summary>
    public static void ApplyTo(DependencyObject? root)
    {
        if (root == null)
        {
            return;
        }

        var visited = new HashSet<DependencyObject>();
        Walk(root, visited);
    }

    private static void Walk(DependencyObject node, HashSet<DependencyObject> visited)
    {
        if (!visited.Add(node))
        {
            return;
        }

        if (node is TextBlock textBlock)
        {
            if (!DynamicNames.Contains(textBlock.Name) && textBlock.Inlines.Count == 0 && !string.IsNullOrEmpty(textBlock.Text))
            {
                OriginalTexts originals = Originals.GetOrCreateValue(textBlock);
                originals.Text ??= textBlock.Text;
                string translated = T(originals.Text);
                if (!string.Equals(textBlock.Text, translated, StringComparison.Ordinal))
                {
                    textBlock.Text = translated;
                }
            }
        }
        else if (node is ButtonBase button)
        {
            if (button.Name.Length == 0 || !DynamicNames.Contains(button.Name))
            {
                if (button.Content is string content && content.Length > 0)
                {
                    OriginalTexts originals = Originals.GetOrCreateValue(button);
                    originals.Content ??= content;
                    string translated = T(originals.Content);
                    if (!string.Equals(button.Content as string, translated, StringComparison.Ordinal))
                    {
                        button.Content = translated;
                    }
                }
            }
        }

        if (node is FrameworkElement element && element.ToolTip is string tip && tip.Length > 0)
        {
            OriginalTexts originals = Originals.GetOrCreateValue(element);
            originals.ToolTip ??= tip;
            string translated = T(originals.ToolTip);
            if (!string.Equals(element.ToolTip as string, translated, StringComparison.Ordinal))
            {
                element.ToolTip = translated;
            }
        }

        if (node is Window window && !string.IsNullOrEmpty(window.Title) && window.Title != "NetMode")
        {
            OriginalTexts originals = Originals.GetOrCreateValue(window);
            originals.Text ??= window.Title;
            window.Title = T(originals.Text);
        }

        foreach (object child in System.Windows.LogicalTreeHelper.GetChildren(node))
        {
            if (child is DependencyObject dependencyObject)
            {
                Walk(dependencyObject, visited);
            }
        }

        if (node is ContentControl contentControl && contentControl.Content is DependencyObject contentObject)
        {
            Walk(contentObject, visited);
        }
    }
}

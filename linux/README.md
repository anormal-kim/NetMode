# NetMode for Linux

NetMode's Go core is a self-contained static binary for Linux (`amd64` and
`arm64`). This folder adds a native GTK 3 desktop app and a Debian/Ubuntu
`.deb` package with:

- `/usr/local/bin/netmode-gui` — the native **GTK 3 desktop GUI** (Python 3 +
  PyGObject, Cairo drawing, zero Chromium wrapper). It shows the NetMode
  welcome screen, the animated signature line, the circular Connect button,
  the 3-mode pill, the live timer and the menu drawer, and it drives the
  bundled engine and GNOME proxy helper for you.
- `/usr/local/bin/netmode` — the NetMode CLI proxy engine
  (`--mode doh|split|ech`, `--listen 127.0.0.1:8080`, `--doh-url`,
  `--split-size`, `--split-delay-ms`, `--tunnel`, `--check <domain>`,
  `--version`, `--help`)
- `/usr/local/bin/netmode-proxy` — toggles the GNOME desktop HTTP/HTTPS proxy
  to `127.0.0.1:<port>` (`on`/`off`/`toggle`/`status`) and restores the
  previous settings from `~/.config/netmode/proxy-backup`
- `/usr/lib/systemd/user/netmode.service` — systemd **user** service template
- `/usr/share/applications/netmode.desktop` — desktop entry
  (`Exec=/usr/local/bin/netmode-gui`, `Terminal=false`, `Icon=netmode`)
- `/usr/share/icons/hicolor/256x256/apps/netmode.png` — application icon
- `/usr/share/netmode/assets/` — `welcome-illustration.png`, `logo-mark.png`
  and `icon-256.png` used by the desktop app

Defaults match every other platform: mode `doh`, DoH server
`https://cloudflare-dns.com/dns-query`, local proxy `127.0.0.1:8080`, SNI split
2 pieces, 1 ms delay. Settings live in `~/.config/netmode/config.json`. No
logs, no telemetry, no telemetry endpoints.

## Build

```bash
./linux/build-deb.sh            # netmode_0.6.1_amd64.deb + netmode_0.6.1_arm64.deb
./linux/build-deb.sh amd64      # one architecture only
```

Output goes to `linux/dist/`. Inspect a package with:

```bash
dpkg-deb --info linux/dist/netmode_0.6.1_amd64.deb
dpkg-deb --contents linux/dist/netmode_0.6.1_amd64.deb
```

## Install

```bash
sudo dpkg -i netmode_0.6.1_amd64.deb     # or arm64 on ARM machines
netmode --version
```

The `.deb` recommends the standard desktop packages the GUI uses:
`python3`, `python3-gi`, `python3-gi-cairo`, `gir1.2-gtk-3.0`,
`gir1.2-pangocairo-1.0`, `python3-cairo`, `iproute2` and `fonts-noto-cjk`. They
ship with Ubuntu and Debian GNOME desktops; on a minimal system install them
with:

```bash
sudo apt install python3-gi python3-gi-cairo gir1.2-gtk-3.0 gir1.2-pangocairo-1.0 python3-cairo fonts-noto-cjk
```

`fonts-noto-cjk` supplies the Korean / Japanese / Chinese glyphs the GUI needs.
Without any CJK font, GTK/Pango can only draw hex boxes (for example `d5AC`)
in place of Korean and Japanese text. `gir1.2-pangocairo-1.0` is the PangoCairo
binding the GUI uses to draw the **Connect** button label with full CJK
fallback. `sudo apt install ./netmode_0.6.1_amd64.deb` pulls in the recommended
packages, including the font; a plain `dpkg -i` skips recommendations, so
install them with the command above if you used `dpkg -i`.

### WSL (Ubuntu) note

On WSL, make sure the desktop dependencies and the `fonts-noto-cjk` font from
the hint above are installed
(they are recommended by the `.deb` but not pulled in by a minimal WSL image)
and that WSLg is available for the GTK 3 window. The full-device tunnel also
needs the `ip` command (`sudo apt install iproute2`) and root or
`CAP_NET_ADMIN`; without them NetMode falls back to the GNOME/HTTP proxy mode
and reports that in the status line. The **Allow (full protection)** button in
the Administrator Permission dialog uses `pkexec` (install `pkexec`/polkit if
your WSL image lacks it). You can also run `sudo netmode-gui` directly when
you want the full-device tunnel on WSL, or use `netmode --tunnel` from a
terminal.

## Desktop app (GUI)

Start **NetMode** from your application menu, or run:

```bash
netmode-gui
```

The app opens on the welcome screen the first time. Press **Let's Go**, pick a
mode (`DoH`, `SNI Split` or `ECH`) and press the big circular **Connect**
button. While connected you get a live timer with a latency reading in ms, and
the signature line above the logo flows as a mint dashed stream.

- **Theme** — `Light` (classic sky blue), `Dark` (sky-night palette) or
  `System` (follows the GNOME desktop colour scheme).
- **Menu** (bottom bar) — Theme, `Auto-check updates on launch`, `Check for
  updates`, `Open Releases`, `Reset Welcome Screen`, About, and the collapsed
  **Advanced options**: DoH server URL, SNI split pieces, split delay, local
  port and the GNOME system proxy toggle. Press **Save changes** to apply;
  if you are connected the app reconnects with the new settings.
- **Full-device tunnel (TUN)** — enabled by default in the collapsed
  **Advanced options**. The GUI starts `netmode --tunnel`, which opens
  `/dev/net/tun` (`IFF_TUN | IFF_NO_PI`), hands it to the NetMode userspace
  engine (all TCP/UDP flows + DNS via cached DoH) and routes the device with
  policy rules while keeping NetMode's own sockets on the physical interface
  via `SO_MARK`. It needs root or `CAP_NET_ADMIN`; `/etc/resolv.conf` and the
  policy rules are saved atomically and restored on disconnect, `SIGINT`,
  `SIGTERM`, or the next launch after a crash.
- **Administrator Permission dialog** — once per session after the Welcome
  screen, when the tunnel is enabled and NetMode does not have
  root/`CAP_NET_ADMIN`, the app shows a themed **Administrator Permission**
  dialog (`NET. Mode needs Administrator permission to protect your entire
  internet connection (all apps, games, and UDP).`). **Browser only** keeps
  NetMode running in the GNOME/system HTTP proxy mode; **Allow (full
  protection)** relaunches `netmode-gui` through `pkexec` (preserving
  `DISPLAY`, `WAYLAND_DISPLAY`, `XAUTHORITY`, `DBUS_SESSION_BUS_ADDRESS`,
  `XDG_RUNTIME_DIR` and `HOME` where set). If the prompt is cancelled or
  `pkexec`/a polkit agent is unavailable (for example on a minimal WSL
  image), NetMode stays open cleanly in Browser-only mode and shows a short
  status note. Without privileges the CLI and GUI also fall back to the
  system HTTP proxy mode and say so in the status line.
- **System proxy** — when enabled, the app calls
  `netmode-proxy on <port>` on connect and `netmode-proxy off` on disconnect,
  quit, `SIGINT` or `SIGTERM`. A leftover backup in
  `~/.config/netmode/proxy-backup` (for example after a crash) is restored on
  the next launch.
- **Single instance** — a lock file in `~/.config/netmode/gui.lock` keeps a
  second copy from starting, and the engine child process is stopped cleanly
  when the window closes.
- **No display / no GTK** — in a headless terminal the app exits with a short
  message and points you to the `netmode` CLI below.

## CLI fallback

Run the proxy in the foreground:

```bash
netmode --mode doh --listen 127.0.0.1:8080
# or in another terminal:
curl -x http://127.0.0.1:8080 https://example.com
```

Run it as a per-user service and point GNOME apps at it:

```bash
systemctl --user daemon-reload
systemctl --user enable --now netmode.service
netmode-proxy on 8080        # save current GNOME proxy, then enable 127.0.0.1:8080
netmode-proxy status
netmode-proxy off            # restore the saved GNOME proxy settings
```

To change mode, port or DoH server permanently, edit `ExecStart` in
`~/.config/systemd/user/netmode.service` (copy of the template) and run
`systemctl --user restart netmode.service`.

Scope, honestly: the GNOME proxy helper only affects apps that follow the
GNOME/system proxy setting. Command-line tools need `http_proxy`/`https_proxy`
set to `http://127.0.0.1:8080` (or use `curl -x`). Apps that ignore proxies,
games and raw sockets connect directly.

## Uninstall

```bash
netmode-proxy off                  # restore GNOME proxy settings first
systemctl --user disable --now netmode.service || true
sudo dpkg -r netmode
```

## Automated builds

`.github/workflows/linux-build.yml` builds the `.deb` packages and the
`tar.gz` archives on `ubuntu-latest` and uploads them as artifacts.

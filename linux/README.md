# NetMode for Linux

NetMode's Go core is a self-contained static binary for Linux (`amd64` and
`arm64`). This folder adds a Debian/Ubuntu `.deb` package with:

- `/usr/local/bin/netmode` — the NetMode CLI proxy engine
  (`--mode doh|split|ech`, `--listen 127.0.0.1:8080`, `--doh-url`,
  `--split-size`, `--split-delay-ms`, `--check <domain>`, `--version`, `--help`)
- `/usr/local/bin/netmode-proxy` — toggles the GNOME desktop HTTP/HTTPS proxy
  to `127.0.0.1:<port>` (`on`/`off`/`toggle`/`status`) and restores the
  previous settings from `~/.config/netmode/proxy-backup`
- `/usr/lib/systemd/user/netmode.service` — systemd **user** service template
- `/usr/share/applications/netmode.desktop` — desktop entry
- `/usr/share/icons/hicolor/256x256/apps/netmode.png` — application icon

Defaults match every other platform: mode `doh`, DoH server
`https://cloudflare-dns.com/dns-query`, local proxy `127.0.0.1:8080`, SNI split
2 pieces, 1 ms delay. No logs, no telemetry, no telemetry endpoints.

## Build

```bash
./linux/build-deb.sh            # netmode_0.4.3_amd64.deb + netmode_0.4.3_arm64.deb
./linux/build-deb.sh amd64      # one architecture only
```

Output goes to `linux/dist/`. Inspect a package with:

```bash
dpkg-deb --info linux/dist/netmode_0.4.3_amd64.deb
dpkg-deb --contents linux/dist/netmode_0.4.3_amd64.deb
```

## Install

```bash
sudo dpkg -i netmode_0.4.3_amd64.deb     # or arm64 on ARM machines
netmode --version
```

## Usage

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

`downloads/NetMode-linux-workflow.yml` is a GitHub Actions workflow that builds
the `.deb` packages and a `tar.gz` of the binaries on `ubuntu-latest` and
uploads them as artifacts. Upload it from the GitHub web UI (the connected
GitHub token cannot push `.github/workflows/*`).

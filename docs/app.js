/* ==========================================================================
   NetMode — official site script
   - Live GitHub Releases lookup with a static v0.3.1 fallback
   - Copyable SHA-256 checksum
   - Interactive Connect / Disconnect demo with the signature arch -> mint line
   - Header scroll state, scroll-spy, and scroll reveal
   No dependencies. No trackers. No cookies.
   ========================================================================== */

(() => {
  'use strict';

  const REPO = 'anormal-kim/NetMode';
  const API_URL = `https://api.github.com/repos/${REPO}/releases/latest`;

  // Static fallback so the page works offline and when the API is rate-limited.
  const FALLBACK = {
    version: 'v0.3.1',
    size: 50621133,
    sha256: 'e4c2e06049dd0781facf3efb06d80e98fa3f321d4b5501a31c7b024ff69e7bbc',
    url: `https://github.com/${REPO}/releases/download/v0.3.1/NetMode-Setup.exe`,
    name: 'NetMode v0.3.1',
    publishedAt: '2026-12-30T08:29:46Z',
  };

  const release = { ...FALLBACK };

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  const reduceMotion = window.matchMedia
    ? window.matchMedia('(prefers-reduced-motion: reduce)')
    : { matches: false };

  /* ------------------------------------------------------------------
     GitHub Releases integration
     ------------------------------------------------------------------ */

  function formatSize(bytes) {
    if (!Number.isFinite(bytes) || bytes <= 0) return '';
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  }

  function compareVersions(a, b) {
    const parse = (v) => String(v).replace(/^v/i, '').split(/[.-]/).map((n) => parseInt(n, 10) || 0);
    const pa = parse(a);
    const pb = parse(b);
    const len = Math.max(pa.length, pb.length);
    for (let i = 0; i < len; i += 1) {
      const diff = (pa[i] || 0) - (pb[i] || 0);
      if (diff !== 0) return diff;
    }
    return 0;
  }

  function isSafeReleaseUrl(raw) {
    try {
      const url = new URL(raw);
      return (
        url.protocol === 'https:' &&
        url.hostname === 'github.com' &&
        url.pathname.toLowerCase().startsWith(`/${REPO.toLowerCase()}/`)
      );
    } catch (_) {
      return false;
    }
  }

  function normalizeRelease(api) {
    if (!api || typeof api !== 'object' || api.draft || api.prerelease) return null;
    const tag = String(api.tag_name || '').trim();
    if (!/^v\d+(\.\d+)*([-.][0-9A-Za-z.-]+)?$/.test(tag)) return null;

    const assets = Array.isArray(api.assets) ? api.assets : [];
    const setup =
      assets.find((a) => a && typeof a.name === 'string' && /^NetMode-Setup\.exe$/i.test(a.name)) ||
      assets.find((a) => a && typeof a.name === 'string' && /\.exe$/i.test(a.name));
    if (!setup || !isSafeReleaseUrl(setup.browser_download_url)) return null;

    let sha256 = '';
    if (typeof setup.digest === 'string' && /^sha256:[0-9a-f]{64}$/i.test(setup.digest)) {
      sha256 = setup.digest.slice('sha256:'.length).toLowerCase();
    } else if (tag === FALLBACK.version) {
      sha256 = FALLBACK.sha256;
    }

    return {
      version: tag,
      size: Number(setup.size) || 0,
      sha256,
      url: setup.browser_download_url,
      name: typeof api.name === 'string' && api.name.trim() ? api.name.trim() : tag,
      publishedAt: typeof api.published_at === 'string' ? api.published_at : '',
    };
  }

  function applyRelease(rel) {
    release.version = rel.version;
    release.url = rel.url;
    release.name = rel.name || rel.version;
    if (rel.size > 0) release.size = rel.size;
    if (rel.sha256) release.sha256 = rel.sha256;
    if (rel.publishedAt) release.publishedAt = rel.publishedAt;

    $$('[data-version]').forEach((el) => { el.textContent = release.version; });

    const sizeText = formatSize(release.size);
    if (sizeText) $$('[data-size]').forEach((el) => { el.textContent = sizeText; });

    $$('[data-download]').forEach((a) => { a.href = release.url; });

    const hasSha = Boolean(rel.sha256);
    $$('[data-sha]').forEach((el) => {
      el.textContent = hasSha ? release.sha256 : 'Not published yet';
    });
    $$('[data-copy]').forEach((btn) => {
      btn.disabled = !hasSha;
      btn.setAttribute(
        'aria-label',
        hasSha ? `Copy SHA-256 checksum of ${release.version}` : 'No checksum published yet'
      );
    });
  }

  function prependReleaseNote(rel) {
    const list = $('#release-list');
    if (!list || compareVersions(rel.version, FALLBACK.version) <= 0) return;
    if ($(`[data-release="${rel.version}"]`, list)) return;

    $$('[data-latest-badge]', list).forEach((badge) => badge.remove());

    const article = document.createElement('article');
    article.className = 'release in';
    article.dataset.release = rel.version;

    const meta = document.createElement('div');
    meta.className = 'release-meta';
    const tag = document.createElement('span');
    tag.className = 'release-tag';
    tag.textContent = rel.version;
    const badge = document.createElement('span');
    badge.className = 'release-badge';
    badge.textContent = 'Latest';
    meta.append(tag, badge);
    if (rel.publishedAt) {
      const date = new Date(rel.publishedAt);
      if (!Number.isNaN(date.getTime())) {
        const time = document.createElement('time');
        const iso = date.toISOString().slice(0, 10);
        time.dateTime = iso;
        time.textContent = iso;
        meta.append(time);
      }
    }

    const body = document.createElement('div');
    body.className = 'release-body';
    const heading = document.createElement('h3');
    heading.textContent = rel.name.replace(/^NetMode\s+/i, '') || rel.version;
    const text = document.createElement('p');
    text.textContent = 'New release published on GitHub. See the release notes for details.';
    body.append(heading, text);

    const link = document.createElement('a');
    link.className = 'release-link';
    link.href = `https://github.com/${REPO}/releases/tag/${encodeURIComponent(rel.version)}`;
    link.target = '_blank';
    link.rel = 'noopener';
    link.textContent = 'Release notes';

    article.append(meta, body, link);
    list.prepend(article);
  }

  async function loadLatestRelease() {
    if (typeof fetch !== 'function') return;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 6000);
    try {
      const res = await fetch(API_URL, {
        headers: { Accept: 'application/vnd.github+json' },
        signal: controller.signal,
        cache: 'no-store',
      });
      if (!res.ok) return;
      const rel = normalizeRelease(await res.json());
      if (!rel) return;
      if (compareVersions(rel.version, FALLBACK.version) >= 0) {
        applyRelease(rel);
        prependReleaseNote(rel);
      }
    } catch (_) {
      /* Offline or rate-limited — the static v0.3.1 fallback stays in place. */
    } finally {
      clearTimeout(timer);
    }
  }

  /* ------------------------------------------------------------------
     Copy SHA-256 checksum
     ------------------------------------------------------------------ */

  async function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch (_) { /* fall through to legacy path */ }
    }
    try {
      const area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', '');
      area.style.position = 'fixed';
      area.style.top = '0';
      area.style.left = '0';
      area.style.opacity = '0';
      document.body.appendChild(area);
      area.select();
      const ok = document.execCommand('copy');
      area.remove();
      return ok;
    } catch (_) {
      return false;
    }
  }

  function initCopy() {
    const live = $('#copy-live');
    $$('[data-copy]').forEach((btn) => {
      let resetTimer = 0;
      const label = $('.copy-label', btn);
      btn.addEventListener('click', async () => {
        if (!release.sha256) return;
        const ok = await copyText(release.sha256);
        btn.classList.toggle('copied', ok);
        if (label) label.textContent = ok ? 'Copied!' : 'Ctrl+C';
        if (live) {
          live.textContent = ok
            ? 'SHA-256 checksum copied to clipboard.'
            : 'Copy failed. Select the checksum and copy it manually.';
        }
        clearTimeout(resetTimer);
        resetTimer = setTimeout(() => {
          btn.classList.remove('copied');
          if (label) label.textContent = 'Copy';
          if (live) live.textContent = '';
        }, 1800);
      });
    });
  }

  /* ------------------------------------------------------------------
     Interactive demo: arch -> flat glowing mint dashed line + timer
     Geometry mirrors the WPF app (560 x 262 scene, arch height 152).
     ------------------------------------------------------------------ */

  const GEO = { W: 560, YB: 238, CX: 280, R: 84, H: 152, S: 46, K: 0.5523 };
  const ARCH_LIFT = 1;
  const FLAT_LIFT = 0;
  const MORPH_MS = 620;
  const MODE_LABEL = { doh: 'DoH', split: 'SNI Split', ech: 'ECH' };

  function linePath(lift) {
    const { W, YB, CX, R, H, S, K } = GEO;
    const xl = CX - R;
    const xr = CX + R;
    const n = (v) => String(Math.round(v * 100) / 100);
    const Y = (h) => n(YB - lift * h);
    return [
      'M 0', Y(0),
      'L', n(xl - S), Y(0),
      'C', n(xl - S * 0.45), Y(0), n(xl), Y(S * 0.45), n(xl), Y(S),
      'L', n(xl), Y(H - R),
      'C', n(xl), Y(H - R + R * K), n(CX - R * K), Y(H), n(CX), Y(H),
      'C', n(CX + R * K), Y(H), n(xr), Y(H - R + R * K), n(xr), Y(H - R),
      'L', n(xr), Y(S),
      'C', n(xr), Y(S * 0.45), n(xr + S * 0.45), Y(0), n(xr + S), Y(0),
      'L', n(W), Y(0),
    ].join(' ');
  }

  // cubic-bezier(0.65, 0, 0.35, 1) — the app's morph curve.
  function cubicBezier(x1, y1, x2, y2) {
    const cx = 3 * x1;
    const bx = 3 * (x2 - x1) - cx;
    const ax = 1 - cx - bx;
    const cy = 3 * y1;
    const by = 3 * (y2 - y1) - cy;
    const ay = 1 - cy - by;
    const sampleX = (t) => ((ax * t + bx) * t + cx) * t;
    const sampleY = (t) => ((ay * t + by) * t + cy) * t;
    const slopeX = (t) => (3 * ax * t + 2 * bx) * t + cx;
    return (x) => {
      if (x <= 0) return 0;
      if (x >= 1) return 1;
      let t = x;
      for (let i = 0; i < 6; i += 1) {
        const d = sampleX(t) - x;
        if (Math.abs(d) < 1e-5) break;
        const s = slopeX(t);
        if (Math.abs(s) < 1e-6) break;
        t -= d / s;
      }
      t = Math.min(1, Math.max(0, t));
      return sampleY(t);
    };
  }
  const easeMorph = cubicBezier(0.65, 0, 0.35, 1);

  function initDemo() {
    const demo = $('#demo');
    if (!demo) return;

    const line = $('#demoLine');
    const glow = $('#demoGlow');
    const connectBtn = $('#demo-connect');
    const title = $('#demo-status-title');
    const timerEl = $('#demo-timer');
    const modeButtons = $$('.demo-mode', demo);

    let state = 'disconnected';
    let mode = 'doh';
    let lift = ARCH_LIFT;
    let morphRaf = 0;
    let connectingTimer = 0;
    let tickTimer = 0;
    let startedAt = 0;

    const drawLine = () => {
      const d = linePath(lift);
      if (line) line.setAttribute('d', d);
      if (glow) glow.setAttribute('d', d);
    };

    const animateLift = (target) => {
      if (reduceMotion.matches) {
        lift = target;
        drawLine();
        return;
      }
      cancelAnimationFrame(morphRaf);
      const from = lift;
      const start = performance.now();
      const step = (now) => {
        const k = Math.min(1, (now - start) / MORPH_MS);
        lift = from + (target - from) * easeMorph(k);
        drawLine();
        if (k < 1) morphRaf = requestAnimationFrame(step);
      };
      morphRaf = requestAnimationFrame(step);
    };

    const formatElapsed = (ms) => {
      const total = Math.max(0, Math.floor(ms / 1000));
      const h = String(Math.floor(total / 3600)).padStart(2, '0');
      const m = String(Math.floor((total % 3600) / 60)).padStart(2, '0');
      const s = String(total % 60).padStart(2, '0');
      return `${h}:${m}:${s}`;
    };

    const paintTimer = () => {
      if (!timerEl) return;
      timerEl.textContent = formatElapsed(state === 'connected' ? Date.now() - startedAt : 0);
    };

    const stopTimer = () => {
      clearInterval(tickTimer);
      tickTimer = 0;
    };

    const startTimer = () => {
      stopTimer();
      startedAt = Date.now();
      paintTimer();
      tickTimer = window.setInterval(paintTimer, 250);
    };

    const flashTitle = () => {
      if (!title) return;
      title.classList.remove('swap');
      void title.offsetWidth; /* restart the animation */
      title.classList.add('swap');
    };

    const render = () => {
      demo.dataset.state = state;
      demo.dataset.mode = mode;
      if (title) {
        if (state === 'connected') title.textContent = `Connected · ${MODE_LABEL[mode]}`;
        else if (state === 'connecting') title.textContent = 'Connecting...';
        else title.textContent = 'Not connected...';
      }
      if (connectBtn) {
        connectBtn.setAttribute('aria-label', state === 'connected' ? 'Disconnect demo' : 'Connect demo');
      }
      modeButtons.forEach((b) => {
        const on = b.dataset.mode === mode;
        b.classList.toggle('is-active', on);
        b.setAttribute('aria-pressed', on ? 'true' : 'false');
      });
    };

    const setMode = (next) => {
      if (!MODE_LABEL[next] || next === mode) return;
      mode = next;
      render();
      flashTitle();
    };

    const disconnect = () => {
      clearTimeout(connectingTimer);
      stopTimer();
      state = 'disconnected';
      paintTimer();
      animateLift(ARCH_LIFT);
      render();
      flashTitle();
    };

    const connect = () => {
      if (state !== 'disconnected') return;
      state = 'connecting';
      render();
      flashTitle();
      animateLift(FLAT_LIFT);
      clearTimeout(connectingTimer);
      connectingTimer = window.setTimeout(() => {
        if (state !== 'connecting') return;
        state = 'connected';
        startTimer();
        render();
        flashTitle();
      }, 700);
    };

    if (connectBtn) {
      connectBtn.addEventListener('click', () => {
        if (state === 'disconnected') connect();
        else disconnect();
      });
    }

    modeButtons.forEach((b) => {
      b.addEventListener('click', () => setMode(b.dataset.mode));
    });

    drawLine();
    paintTimer();
    render();
  }

  /* ------------------------------------------------------------------
     Header state, scroll-spy, reveal
     ------------------------------------------------------------------ */

  function initHeader() {
    const header = $('#site-header');
    if (!header) return;
    const onScroll = () => header.classList.toggle('scrolled', window.scrollY > 8);
    onScroll();
    window.addEventListener('scroll', onScroll, { passive: true });
  }

  function initScrollSpy() {
    const links = $$('.nav a[data-nav]');
    if (!links.length) return;
    const pairs = links
      .map((link) => ({ link, section: document.getElementById(link.dataset.nav) }))
      .filter((p) => p.section);
    if (!pairs.length) return;

    let ticking = false;
    const update = () => {
      ticking = false;
      const probe = window.scrollY + window.innerHeight * 0.35;
      let current = null;
      let bestTop = -Infinity;
      pairs.forEach((p) => {
        const top = p.section.getBoundingClientRect().top + window.scrollY;
        if (top <= probe && top > bestTop) {
          bestTop = top;
          current = p;
        }
      });
      pairs.forEach((p) => {
        const on = current === p;
        p.link.classList.toggle('active', on);
        if (on) p.link.setAttribute('aria-current', 'location');
        else p.link.removeAttribute('aria-current');
      });
    };
    const onScroll = () => {
      if (ticking) return;
      ticking = true;
      requestAnimationFrame(update);
    };
    update();
    window.addEventListener('scroll', onScroll, { passive: true });
    window.addEventListener('resize', onScroll);
  }

  function initReveal() {
    const items = $$('.reveal');
    if (!items.length) return;
    if (reduceMotion.matches || !('IntersectionObserver' in window)) {
      items.forEach((el) => el.classList.add('in'));
      document.documentElement.classList.remove('js-animate');
      return;
    }
    const io = new IntersectionObserver((entries, observer) => {
      entries.forEach((entry) => {
        if (!entry.isIntersecting) return;
        entry.target.classList.add('in');
        observer.unobserve(entry.target);
      });
    }, { rootMargin: '0px 0px -6% 0px', threshold: 0.08 });
    items.forEach((el) => io.observe(el));
  }

  /* ------------------------------------------------------------------
     Boot
     ------------------------------------------------------------------ */

  initCopy();
  initDemo();
  initHeader();
  initScrollSpy();
  initReveal();
  loadLatestRelease();
})();

/* ==========================================================================
   NetMode — official site script (v0.5.8 redesign)
   - Korean / English switch: defaults to the browser language, remembers the
     choice in localStorage (no cookies, no trackers)
   - Visitor OS detection: highlights the matching download card and points the
     hero button at the right asset
   - Live GitHub Releases lookup for platform assets with a static v0.6.1
     fallback
   - Copyable SHA-256 checksums, one per asset
   - Header scroll state
   No dependencies. No trackers. No cookies.
   ========================================================================== */

(() => {
  'use strict';

  const REPO = 'anormal-kim/NetMode';
  const API_URL = `https://api.github.com/repos/${REPO}/releases/latest`;
  const RELEASES_URL = `https://github.com/${REPO}/releases/latest`;
  const LANG_KEY = 'netmode-lang';

  // Static fallback so the page works offline and when the API is rate-limited.
  const FALLBACK = {
    version: 'v0.6.1',
    name: 'NetMode v0.6.1',
    publishedAt: '2027-01-01T12:33:08Z',
    windows: {
      size: 52856339,
      sha256: '9362a3e79a3fa6f29188fb4cae54754bde767078cea0177f971c7198c82da47b',
      url: `https://github.com/${REPO}/releases/download/v0.6.1/NetMode-Setup.exe`,
    },
    android: {
      size: 27524768,
      sha256: 'ea91d5b145eb7c220e29527adb08c52824566addd7fa53527c953f16fa4ed494',
      url: `https://github.com/${REPO}/releases/download/v0.6.1/NetMode.apk`,
    },
    'linux-amd64': {
      size: 5179436,
      sha256: '7de84f46503923cbecfe1a4feab0942df83f6438e1956bc4f57176b7ee28349b',
      url: `https://github.com/${REPO}/releases/download/v0.6.1/netmode_0.6.1_amd64.deb`,
    },
    'linux-arm64': {
      size: 4739228,
      sha256: 'ae222852d5f006848d208e7c71b0f2b58004a16ed5fa5f49ab7d835d6fa59873',
      url: `https://github.com/${REPO}/releases/download/v0.6.1/netmode_0.6.1_arm64.deb`,
    },
  };

  const PLATFORMS = ['windows', 'android', 'linux-amd64', 'linux-arm64'];
  const ASSET_PATTERNS = {
    windows: /^NetMode-Setup\.exe$/i,
    android: /^NetMode\.apk$/i,
    'linux-amd64': /^netmode_.*_amd64\.deb$/i,
    'linux-arm64': /^netmode_.*_arm64\.deb$/i,
  };
  const ASSET_NAMES = {
    windows: 'NetMode-Setup.exe',
    android: 'NetMode.apk',
    'linux-amd64': 'netmode amd64 .deb',
    'linux-arm64': 'netmode arm64 .deb',
  };

  const PAGE_META = {
    home: {
      ko: {
        title: 'NetMode — 광고와 추적을 막고, DNS를 암호화해요',
        description: 'NetMode는 광고와 추적기를 막고 DNS를 암호화하는 무료 오픈소스 앱이에요. Windows, Android, Linux에서 계정 없이 버튼 하나로 시작하세요.',
      },
      en: {
        title: 'NetMode — Block ads and trackers. Encrypt your DNS.',
        description: 'NetMode is a free, open-source app that blocks ads and trackers and encrypts your DNS. Start with one button — no account needed — on Windows, Android and Linux.',
      },
    },
    changelog: {
      ko: {
        title: '변경 내역 — NetMode',
        description: 'NetMode의 버전별 변경 내역과 릴리스 노트.',
      },
      en: {
        title: 'Changelog — NetMode',
        description: 'Version history and release notes for NetMode.',
      },
    },
  };

  const SMART_LABELS = {
    ko: {
      windows: 'Windows용 다운로드',
      android: 'Android용 다운로드',
      linux: 'Linux용 .deb 다운로드',
      none: '내 기기에 맞게 다운로드',
    },
    en: {
      windows: 'Download for Windows',
      android: 'Download for Android',
      linux: 'Download for Linux (.deb)',
      none: 'Download for your device',
    },
  };

  const HINTS = {
    ko: {
      windows: 'Windows 기기로 접속하셨어요 — 아래 Windows 버튼을 눌러 주세요.',
      android: 'Android 기기로 접속하셨어요 — 아래 Android 버튼을 눌러 주세요.',
      linux: 'Linux 기기로 접속하셨어요 — 아래 Linux 버튼을 눌러 주세요.',
    },
    en: {
      windows: "You're on Windows — use the Windows button below.",
      android: "You're on Android — use the Android button below.",
      linux: "You're on Linux — use the Linux button below.",
    },
  };

  const COPY_TEXT = {
    ko: {
      copy: '복사',
      copied: '복사됨!',
      failed: 'Ctrl+C',
      aria: 'SHA-256 복사:',
      liveOk: (name) => `${name}의 SHA-256 해시를 복사했어요.`,
      liveFail: '복사하지 못했어요. 해시를 직접 선택해서 복사해 주세요.',
      none: '아직 게시된 해시가 없어요',
    },
    en: {
      copy: 'Copy',
      copied: 'Copied!',
      failed: 'Ctrl+C',
      aria: 'Copy SHA-256 of',
      liveOk: (name) => `SHA-256 checksum of ${name} copied to clipboard.`,
      liveFail: 'Copy failed. Select the checksum and copy it manually.',
      none: 'No checksum published yet',
    },
  };

  let lang = 'en';
  let os = '';

  const release = {
    version: FALLBACK.version,
    name: FALLBACK.name,
    publishedAt: FALLBACK.publishedAt,
    windows: { ...FALLBACK.windows, version: FALLBACK.version },
    android: { ...FALLBACK.android, version: FALLBACK.version },
    'linux-amd64': { ...FALLBACK['linux-amd64'], version: FALLBACK.version },
    'linux-arm64': { ...FALLBACK['linux-arm64'], version: FALLBACK.version },
  };

  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

  /* ------------------------------------------------------------------
     Language (Korean / English)
     ------------------------------------------------------------------ */

  function readStoredLang() {
    try {
      const value = localStorage.getItem(LANG_KEY);
      return value === 'ko' || value === 'en' ? value : null;
    } catch (_) {
      return null;
    }
  }

  function detectLang() {
    const stored = readStoredLang();
    if (stored) return stored;
    const nav = String(navigator.language || '').toLowerCase();
    return nav.indexOf('ko') === 0 ? 'ko' : 'en';
  }

  function setMeta(attr, key, value) {
    const el = document.head.querySelector(`meta[${attr}="${key}"]`);
    if (el) el.setAttribute('content', value);
  }

  function applyLang(next) {
    lang = next === 'ko' ? 'ko' : 'en';
    document.documentElement.dataset.lang = lang;
    document.documentElement.lang = lang;

    $$('[data-lang-btn]').forEach((btn) => {
      btn.setAttribute('aria-pressed', btn.getAttribute('data-lang-btn') === lang ? 'true' : 'false');
    });

    const page = document.body.dataset.page || 'home';
    const meta = PAGE_META[page] && PAGE_META[page][lang];
    if (meta) {
      document.title = meta.title;
      setMeta('name', 'description', meta.description);
      setMeta('property', 'og:title', meta.title);
      setMeta('property', 'og:description', meta.description);
      setMeta('name', 'twitter:title', meta.title);
      setMeta('name', 'twitter:description', meta.description);
    }

    $$('img[data-alt-ko]').forEach((img) => {
      img.alt = lang === 'ko' ? img.getAttribute('data-alt-ko') : img.getAttribute('data-alt-en');
    });

    updateSmartDownload();
    updateDetectedHint();
    updateCopyLabels();
  }

  function initLangToggle() {
    $$('[data-lang-btn]').forEach((btn) => {
      btn.addEventListener('click', () => {
        const next = btn.getAttribute('data-lang-btn');
        applyLang(next);
        try { localStorage.setItem(LANG_KEY, lang); } catch (_) { /* private mode */ }
      });
    });
  }

  /* ------------------------------------------------------------------
     Visitor OS detection
     ------------------------------------------------------------------ */

  function detectOS() {
    const ua = String(navigator.userAgent || '');
    const uaData = navigator.userAgentData;
    const platform = String((uaData && uaData.platform) || navigator.platform || '');
    if (/android/i.test(ua)) return 'android';
    if (/windows|win32|win64|wow64/i.test(ua) || /^win/i.test(platform)) return 'windows';
    if (/linux|x11/i.test(ua) || /linux/i.test(platform)) return 'linux';
    return '';
  }

  function applyOS(next) {
    os = next || '';
    document.documentElement.dataset.visitorOs = os;
    $$('.dl-card[data-os]').forEach((card) => {
      card.classList.toggle('is-detected', card.getAttribute('data-os') === os);
    });
    updateSmartDownload();
    updateDetectedHint();
  }

  function updateSmartDownload() {
    const btn = $('#smart-download');
    if (!btn) return;
    const label = $('[data-smart-label]', btn);
    const target = os === 'windows' ? 'windows' : os === 'android' ? 'android' : os === 'linux' ? 'linux-amd64' : '';
    if (target && release[target] && release[target].url) {
      btn.setAttribute('href', release[target].url);
      btn.dataset.target = target;
      if (label) label.textContent = SMART_LABELS[lang][os];
    } else {
      btn.setAttribute('href', '#download');
      delete btn.dataset.target;
      if (label) label.textContent = SMART_LABELS[lang].none;
    }
  }

  function updateDetectedHint() {
    const hint = $('[data-detected-hint]');
    if (!hint) return;
    const text = HINTS[lang][os];
    if (text) {
      hint.textContent = text;
      hint.hidden = false;
    } else {
      hint.textContent = '';
      hint.hidden = true;
    }
  }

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

  function assetFrom(assets, platform, tag) {
    const pattern = ASSET_PATTERNS[platform];
    const asset = assets.find((a) => a && typeof a.name === 'string' && pattern.test(a.name));
    if (!asset || !isSafeReleaseUrl(asset.browser_download_url)) return null;

    let sha256 = '';
    if (typeof asset.digest === 'string' && /^sha256:[0-9a-f]{64}$/i.test(asset.digest)) {
      sha256 = asset.digest.slice('sha256:'.length).toLowerCase();
    } else if (tag === FALLBACK.version) {
      sha256 = FALLBACK[platform].sha256;
    }

    return {
      version: tag,
      size: Number(asset.size) || 0,
      sha256,
      url: asset.browser_download_url,
    };
  }

  function normalizeRelease(api) {
    if (!api || typeof api !== 'object' || api.draft || api.prerelease) return null;
    const tag = String(api.tag_name || '').trim();
    if (!/^v\d+(\.\d+)*([-.][0-9A-Za-z.-]+)?$/.test(tag)) return null;

    const assets = Array.isArray(api.assets) ? api.assets : [];
    const windows = assetFrom(assets, 'windows', tag);
    const android = assetFrom(assets, 'android', tag);
    const linuxAmd64 = assetFrom(assets, 'linux-amd64', tag);
    const linuxArm64 = assetFrom(assets, 'linux-arm64', tag);
    if (!windows && !android && !linuxAmd64 && !linuxArm64) return null;

    return {
      version: tag,
      name: typeof api.name === 'string' && api.name.trim() ? api.name.trim() : tag,
      publishedAt: typeof api.published_at === 'string' ? api.published_at : '',
      windows,
      android,
      'linux-amd64': linuxAmd64,
      'linux-arm64': linuxArm64,
    };
  }

  function applyPlatform(platform, data) {
    // Without a matching asset the button keeps working via the Releases page.
    $$(`[data-download-${platform}]`).forEach((a) => { a.href = data ? data.url : RELEASES_URL; });
    if (!data) return;

    if (data.version) {
      $$(`[data-version-${platform}]`).forEach((el) => { el.textContent = data.version; });
    }

    const sizeText = formatSize(data.size);
    if (sizeText) $$(`[data-size-${platform}]`).forEach((el) => { el.textContent = sizeText; });

    const hasSha = Boolean(data.sha256);
    $$(`[data-sha-${platform}]`).forEach((el) => {
      el.textContent = hasSha ? data.sha256 : 'Not published yet';
    });
    $$(`[data-copy="${platform}"]`).forEach((btn) => {
      btn.disabled = !hasSha;
    });
  }

  function applyRelease(rel) {
    release.version = rel.version;
    release.name = rel.name || rel.version;
    if (rel.publishedAt) release.publishedAt = rel.publishedAt;

    $$('[data-version]').forEach((el) => { el.textContent = release.version; });

    PLATFORMS.forEach((platform) => {
      if (rel[platform]) release[platform] = { ...rel[platform] };
      applyPlatform(platform, rel[platform] || null);
    });

    updateSmartDownload();
    updateCopyLabels();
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
      if (compareVersions(rel.version, FALLBACK.version) >= 0) applyRelease(rel);
    } catch (_) {
      /* Offline or rate-limited — the static v0.6.1 fallback stays in place. */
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

  function updateCopyLabels() {
    const ct = COPY_TEXT[lang];
    $$('[data-copy]').forEach((btn) => {
      const platform = btn.getAttribute('data-copy');
      const label = $('.copy-label', btn);
      if (label && !btn.classList.contains('copied')) label.textContent = ct.copy;
      const hasSha = Boolean(release[platform] && release[platform].sha256);
      btn.setAttribute('aria-label', hasSha ? `${ct.aria} ${ASSET_NAMES[platform]}` : ct.none);
    });
  }

  function initCopy() {
    const live = $('#copy-live');
    $$('[data-copy]').forEach((btn) => {
      const platform = btn.getAttribute('data-copy');
      const label = $('.copy-label', btn);
      let resetTimer = 0;
      btn.addEventListener('click', async () => {
        const entry = release[platform];
        if (!entry || !entry.sha256) return;
        const ct = COPY_TEXT[lang];
        const ok = await copyText(entry.sha256);
        btn.classList.toggle('copied', ok);
        if (label) label.textContent = ok ? ct.copied : ct.failed;
        if (live) live.textContent = ok ? ct.liveOk(ASSET_NAMES[platform]) : ct.liveFail;
        clearTimeout(resetTimer);
        resetTimer = setTimeout(() => {
          btn.classList.remove('copied');
          if (label) label.textContent = COPY_TEXT[lang].copy;
          if (live) live.textContent = '';
        }, 1800);
      });
    });
  }

  /* ------------------------------------------------------------------
     Header state
     ------------------------------------------------------------------ */

  function initHeader() {
    const header = $('#site-header');
    if (!header) return;
    const onScroll = () => header.classList.toggle('scrolled', window.scrollY > 8);
    onScroll();
    window.addEventListener('scroll', onScroll, { passive: true });
  }

  /* ------------------------------------------------------------------
     Boot
     ------------------------------------------------------------------ */

  initCopy();
  initHeader();
  initLangToggle();
  applyLang(detectLang());
  applyOS(detectOS());
  loadLatestRelease();
})();

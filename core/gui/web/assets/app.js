/* NetMode desktop UI logic: state sync, signature line morph, settings, updates. */
(() => {
  'use strict';

  const TOKEN = new URLSearchParams(location.search).get('token') || '';
  const RELEASES_URL = 'https://github.com/anormal-kim/NetMode/releases';
  const REPO_URL = 'https://github.com/anormal-kim/NetMode';
  const MODE_LABELS = { doh: 'DoH', split: 'SNI Split', ech: 'ECH' };
  const MODES = ['doh', 'split', 'ech'];

  const $ = (id) => document.getElementById(id);

  const els = {
    welcome: $('welcome'),
    letsGo: $('lets-go'),
    app: $('app'),
    connectBtn: $('connect-btn'),
    modeSelect: $('mode-select'),
    modeButton: $('mode-button'),
    modeCurrent: $('mode-current'),
    modeList: $('mode-list'),
    modeOptions: Array.from(document.querySelectorAll('.mode-option')),
    timerValue: $('timer-value'),
    lineSvg: $('line-svg'),
    statusLine: $('status-line'),
    lineGlow: $('line-glow'),
    statusText: $('status-text'),
    statusSub: $('status-sub'),
    statusAddr: $('status-addr'),
    navHome: $('nav-home'),
    navMenu: $('nav-menu'),
    menuOverlay: $('menu-overlay'),
    menuPanel: $('menu-panel'),
    menuClose: $('menu-close'),
    inputDoh: $('input-doh'),
    inputSplit: $('input-split'),
    inputPort: $('input-port'),
    stepperBtns: Array.from(document.querySelectorAll('.stepper-btn')),
    saveBtn: $('save-settings'),
    saveStatus: $('save-status'),
    updateStatus: $('update-status'),
    checkUpdateBtn: $('check-update'),
    openReleases: $('open-releases'),
    openRepo: $('open-repo'),
    resetWelcome: $('reset-welcome'),
    aboutVersion: $('about-version'),
    updateModal: $('update-modal'),
    updateLatest: $('update-latest'),
    updateCurrent: $('update-current'),
    updateDownload: $('update-download'),
    updateLater: $('update-later'),
    toast: $('toast'),
  };

  let state = null;
  let busy = null; // 'connecting' | 'disconnecting' | 'switching' | null
  let dismissedUpdate = false;
  let updateModalOpen = false;
  let checkingUpdate = false;
  let checkPollTimer = null;
  let toastTimer = null;

  // ---------------------------------------------------------------------------
  // API helper (every call carries the per-session token header)
  // ---------------------------------------------------------------------------
  async function api(path, { method = 'GET', body } = {}) {
    const headers = { 'X-NetMode-Token': TOKEN };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    let res;
    try {
      res = await fetch(path, {
        method,
        headers,
        body: body !== undefined ? JSON.stringify(body) : undefined,
        cache: 'no-store',
      });
    } catch (err) {
      throw new Error('NetMode is not responding. Restart the app window and try again.');
    }
    let data = null;
    try {
      data = await res.json();
    } catch (err) {
      data = null;
    }
    if (!res.ok) {
      const msg = data && data.error ? data.error : `Request failed (${res.status})`;
      const e = new Error(msg);
      e.status = res.status;
      throw e;
    }
    return data;
  }

  // ---------------------------------------------------------------------------
  // Toast
  // ---------------------------------------------------------------------------
  function toast(message) {
    if (!message) return;
    window.clearTimeout(toastTimer);
    els.toast.textContent = message;
    els.toast.hidden = false;
    toastTimer = window.setTimeout(() => {
      els.toast.hidden = true;
    }, 4200);
  }

  // ---------------------------------------------------------------------------
  // Signature line: arch (disconnected) <-> flat flowing line (connected)
  // ---------------------------------------------------------------------------
  const GEO = { W: 560, YB: 238, CX: 280, R: 84, H: 152, S: 46, K: 0.5523 };

  function pathAt(lift) {
    const { W, YB, CX, R, H, S, K } = GEO;
    const XL = CX - R;
    const XR = CX + R;
    const x = (v) => v.toFixed(2);
    const y = (h) => (YB - lift * h).toFixed(2);
    return [
      `M 0 ${y(0)}`,
      `L ${x(XL - S)} ${y(0)}`,
      `C ${x(XL - S * 0.45)} ${y(0)} ${x(XL)} ${y(S * 0.45)} ${x(XL)} ${y(S)}`,
      `L ${x(XL)} ${y(H - R)}`,
      `C ${x(XL)} ${y(H - R + R * K)} ${x(CX - R * K)} ${y(H)} ${x(CX)} ${y(H)}`,
      `C ${x(CX + R * K)} ${y(H)} ${x(XR)} ${y(H - R + R * K)} ${x(XR)} ${y(H - R)}`,
      `L ${x(XR)} ${y(S)}`,
      `C ${x(XR)} ${y(S * 0.45)} ${x(XR + S * 0.45)} ${y(0)} ${x(XR + S)} ${y(0)}`,
      `L ${x(W)} ${y(0)}`,
    ].join(' ');
  }

  // Cubic-bezier easing solver (same curve the CSS uses for the UI chrome).
  function cubicBezier(x1, y1, x2, y2) {
    const cx = 3 * x1;
    const bx = 3 * (x2 - x1) - cx;
    const ax = 1 - cx - bx;
    const cy = 3 * y1;
    const by = 3 * (y2 - y1) - cy;
    const ay = 1 - cy - by;
    const sampleX = (t) => ((ax * t + bx) * t + cx) * t;
    const sampleY = (t) => ((ay * t + by) * t + cy) * t;
    const sampleDX = (t) => (3 * ax * t + 2 * bx) * t + cx;
    const solveX = (p) => {
      let t = p;
      for (let i = 0; i < 8; i += 1) {
        const err = sampleX(t) - p;
        if (Math.abs(err) < 1e-6) return t;
        const d = sampleDX(t);
        if (Math.abs(d) < 1e-6) break;
        t -= err / d;
      }
      let lo = 0;
      let hi = 1;
      t = p;
      for (let i = 0; i < 24; i += 1) {
        const v = sampleX(t);
        if (Math.abs(v - p) < 1e-6) break;
        if (v < p) lo = t;
        else hi = t;
        t = (lo + hi) / 2;
      }
      return t;
    };
    return (p) => {
      if (p <= 0) return 0;
      if (p >= 1) return 1;
      return sampleY(solveX(p));
    };
  }

  const MORPH_MS = 620;
  const easeMorph = cubicBezier(0.65, 0, 0.35, 1);
  let lift = 1; // 1 = arch above the baseline, 0 = flat straight line
  let liftTarget = 1;
  let liftRaf = null;

  function applyLift() {
    const d = pathAt(lift);
    els.statusLine.setAttribute('d', d);
    els.lineGlow.setAttribute('d', d);
  }

  function setLiftTarget(target, animate = true) {
    if (target === liftTarget && liftRaf === null && Math.abs(lift - target) < 1e-4) return;
    liftTarget = target;
    if (liftRaf !== null) {
      cancelAnimationFrame(liftRaf);
      liftRaf = null;
    }
    if (!animate) {
      lift = target;
      applyLift();
      return;
    }
    const from = lift;
    const start = performance.now();
    const step = (now) => {
      const p = Math.min(1, (now - start) / MORPH_MS);
      lift = from + (target - from) * easeMorph(p);
      applyLift();
      if (p < 1) {
        liftRaf = requestAnimationFrame(step);
      } else {
        liftRaf = null;
        lift = target;
      }
    };
    liftRaf = requestAnimationFrame(step);
  }

  // ---------------------------------------------------------------------------
  // Live connection timer
  // ---------------------------------------------------------------------------
  let connectedAt = 0;
  let timerId = null;

  function paintTimer() {
    const secs = Math.max(0, Math.floor((Date.now() - connectedAt) / 1000));
    const h = String(Math.floor(secs / 3600)).padStart(2, '0');
    const m = String(Math.floor((secs % 3600) / 60)).padStart(2, '0');
    const s = String(secs % 60).padStart(2, '0');
    els.timerValue.textContent = `${h}:${m}:${s}`;
  }

  function syncTimer(connected) {
    if (connected) {
      if (!connectedAt) connectedAt = Date.now();
      if (!timerId) timerId = window.setInterval(paintTimer, 250);
      paintTimer();
    } else {
      connectedAt = 0;
      if (timerId) {
        window.clearInterval(timerId);
        timerId = null;
      }
      els.timerValue.textContent = '00:00:00';
    }
  }

  // ---------------------------------------------------------------------------
  // Render
  // ---------------------------------------------------------------------------
  function updateStatusLabel(u) {
    if (!u) return 'Not checked yet.';
    switch (u.status) {
      case 'checking':
        return 'Checking GitHub releases...';
      case 'available':
        return `Update available: ${u.latest}`;
      case 'uptodate':
        return `Up to date${u.latest ? ` (${u.latest})` : ''}.`;
      case 'none':
        return 'No published release yet.';
      case 'error':
        return u.message || 'Could not check for updates.';
      default:
        return 'Not checked yet.';
    }
  }

  function render() {
    if (!state) return;
    const connected = !!state.connected;
    let visualState = connected ? 'connected' : 'disconnected';
    if (busy === 'connecting' && !connected) visualState = 'connecting';
    if (busy === 'disconnecting' && connected) visualState = 'connected';

    els.app.dataset.state = visualState;

    // Signature line: flat & flowing when connected (or connecting), arch otherwise.
    setLiftTarget(visualState === 'connected' || visualState === 'connecting' ? 0 : 1);

    // Connect button labels / accessibility
    els.connectBtn.setAttribute('aria-pressed', connected ? 'true' : 'false');
    els.connectBtn.setAttribute('aria-label', connected ? 'Disconnect' : 'Connect');

    // Status copy
    if (visualState === 'connecting') {
      els.statusText.textContent = 'Connecting...';
    } else if (connected) {
      els.statusText.textContent = `Connected \u00B7 ${MODE_LABELS[state.mode] || state.mode}`;
    } else {
      els.statusText.textContent = 'Not connected...';
    }
    els.statusAddr.textContent = state.listen_addr;

    syncTimer(connected);

    // Mode selector
    const mode = MODES.includes(state.mode) ? state.mode : 'doh';
    els.modeCurrent.textContent = MODE_LABELS[mode];
    els.modeOptions.forEach((opt) => {
      opt.setAttribute('aria-selected', opt.dataset.mode === mode ? 'true' : 'false');
    });

    // About / updates
    els.aboutVersion.textContent = state.version;
    if (!checkingUpdate) els.updateStatus.textContent = updateStatusLabel(state.update);

    // Update modal auto-show
    const u = state.update;
    const shouldShow = !!u && u.status === 'available' && !dismissedUpdate;
    if (shouldShow) {
      if (els.updateModal.hidden || !updateModalOpen) {
        els.updateLatest.textContent = u.latest || 'new';
        els.updateCurrent.textContent = state.version;
        els.updateModal.hidden = false;
        updateModalOpen = true;
      }
    } else if (updateModalOpen) {
      els.updateModal.hidden = true;
      updateModalOpen = false;
    }

    // Schedule a state refresh while a background check is still running.
    if (u && u.status === 'checking' && !checkPollTimer) {
      checkPollTimer = window.setTimeout(async () => {
        checkPollTimer = null;
        try {
          state = await api('/api/state');
        } catch (err) {
          /* keep the last state */
        }
        render();
      }, 1200);
    }
  }

  // ---------------------------------------------------------------------------
  // Welcome flow
  // ---------------------------------------------------------------------------
  function showWelcome() {
    els.app.hidden = true;
    els.welcome.hidden = false;
    els.welcome.classList.remove('is-leaving');
  }

  function enterApp() {
    els.welcome.classList.add('is-leaving');
    window.setTimeout(() => {
      els.welcome.hidden = true;
      els.welcome.classList.remove('is-leaving');
      els.app.hidden = false;
    }, 280);
  }

  els.letsGo.addEventListener('click', async () => {
    els.letsGo.disabled = true;
    try {
      state = await api('/api/welcome/done', { method: 'POST' });
    } catch (err) {
      toast(err.message);
      els.letsGo.disabled = false;
      return;
    }
    els.letsGo.disabled = false;
    enterApp();
    render();
  });

  // ---------------------------------------------------------------------------
  // Connect / disconnect
  // ---------------------------------------------------------------------------
  els.connectBtn.addEventListener('click', async () => {
    if (busy || !state) return;
    if (state.connected) {
      busy = 'disconnecting';
      els.connectBtn.disabled = true;
      render();
      try {
        state = await api('/api/disconnect', { method: 'POST' });
      } catch (err) {
        toast(err.message);
        try {
          state = await api('/api/state');
        } catch (e2) {
          /* ignore */
        }
      }
      busy = null;
      els.connectBtn.disabled = false;
      render();
      return;
    }

    busy = 'connecting';
    els.connectBtn.disabled = true;
    render(); // line starts flattening immediately for feedback
    try {
      state = await api('/api/connect', { method: 'POST' });
    } catch (err) {
      toast(err.message);
      try {
        state = await api('/api/state');
      } catch (e2) {
        /* ignore */
      }
    }
    busy = null;
    els.connectBtn.disabled = false;
    render();
  });

  // ---------------------------------------------------------------------------
  // Mode selector (custom frosted dropdown)
  // ---------------------------------------------------------------------------
  function setModeListOpen(open) {
    if (open) {
      // Open upward when the list would not fit between the button and the
      // bottom navigation bar.
      const btn = els.modeButton.getBoundingClientRect();
      const nav = document.querySelector('.bottom-nav').getBoundingClientRect();
      const listHeight = els.modeList.offsetHeight || 190;
      const spaceBelow = (nav.height ? nav.top : window.innerHeight) - btn.bottom - 12;
      els.modeSelect.classList.toggle('opens-up', spaceBelow < listHeight);
    }
    els.modeSelect.classList.toggle('is-open', open);
    els.modeButton.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (open) {
      const selected = els.modeOptions.find((o) => o.dataset.mode === (state && state.mode));
      if (selected) window.setTimeout(() => selected.focus(), 30);
    }
  }

  els.modeButton.addEventListener('click', () => {
    setModeListOpen(!els.modeSelect.classList.contains('is-open'));
  });

  els.modeButton.addEventListener('keydown', (ev) => {
    if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
      ev.preventDefault();
      setModeListOpen(true);
    }
  });

  document.addEventListener('pointerdown', (ev) => {
    if (!els.modeSelect.contains(ev.target)) setModeListOpen(false);
  });

  async function chooseMode(mode) {
    setModeListOpen(false);
    if (busy || !state || state.mode === mode) return;
    busy = 'switching';
    try {
      state = await api('/api/mode', { method: 'POST', body: { mode } });
    } catch (err) {
      toast(err.message);
      try {
        state = await api('/api/state');
      } catch (e2) {
        /* ignore */
      }
    }
    busy = null;
    render();
    if (state && state.last_error) toast(state.last_error);
  }

  els.modeOptions.forEach((opt, idx) => {
    opt.addEventListener('click', () => chooseMode(opt.dataset.mode));
    opt.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' || ev.key === ' ') {
        ev.preventDefault();
        chooseMode(opt.dataset.mode);
      } else if (ev.key === 'ArrowDown') {
        ev.preventDefault();
        els.modeOptions[(idx + 1) % els.modeOptions.length].focus();
      } else if (ev.key === 'ArrowUp') {
        ev.preventDefault();
        els.modeOptions[(idx - 1 + els.modeOptions.length) % els.modeOptions.length].focus();
      } else if (ev.key === 'Escape' || ev.key === 'Tab') {
        setModeListOpen(false);
        els.modeButton.focus();
      }
    });
  });

  // ---------------------------------------------------------------------------
  // Menu sheet
  // ---------------------------------------------------------------------------
  function fillSettingsForm() {
    if (!state) return;
    els.inputDoh.value = state.settings.doh_url;
    els.inputSplit.value = state.settings.split_size;
    els.inputPort.value = state.settings.proxy_port;
    [els.inputDoh, els.inputSplit, els.inputPort].forEach((i) => i.classList.remove('invalid'));
    els.saveStatus.textContent = '';
    els.saveStatus.classList.remove('is-error');
    els.saveBtn.disabled = true;
  }

  function formValues() {
    return {
      doh_url: els.inputDoh.value.trim(),
      split_size: Number(els.inputSplit.value),
      proxy_port: Number(els.inputPort.value),
    };
  }

  function formDirty() {
    if (!state) return false;
    const v = formValues();
    const s = state.settings;
    return v.doh_url !== s.doh_url || v.split_size !== s.split_size || v.proxy_port !== s.proxy_port;
  }

  function openMenu() {
    fillSettingsForm();
    els.menuPanel.classList.add('is-open');
    els.menuOverlay.classList.add('is-open');
    els.menuPanel.setAttribute('aria-hidden', 'false');
    els.navMenu.setAttribute('aria-expanded', 'true');
    els.navMenu.classList.add('is-active');
    els.navHome.classList.remove('is-active');
    els.navHome.removeAttribute('aria-current');
    window.setTimeout(() => els.menuClose.focus(), 220);
  }

  function closeMenu(restoreFocus = true) {
    if (!els.menuPanel.classList.contains('is-open')) return;
    els.menuPanel.classList.remove('is-open');
    els.menuOverlay.classList.remove('is-open');
    els.menuPanel.setAttribute('aria-hidden', 'true');
    els.navMenu.setAttribute('aria-expanded', 'false');
    els.navMenu.classList.remove('is-active');
    els.navHome.classList.add('is-active');
    els.navHome.setAttribute('aria-current', 'page');
    if (restoreFocus) els.navHome.focus();
  }

  els.navMenu.addEventListener('click', openMenu);
  els.navHome.addEventListener('click', () => closeMenu());
  els.menuClose.addEventListener('click', () => closeMenu());
  els.menuOverlay.addEventListener('click', () => closeMenu());

  // Settings inputs
  [els.inputDoh, els.inputSplit, els.inputPort].forEach((input) => {
    input.addEventListener('input', () => {
      input.classList.remove('invalid');
      els.saveStatus.textContent = '';
      els.saveStatus.classList.remove('is-error');
      els.saveBtn.disabled = !formDirty();
    });
  });

  els.stepperBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const input = $(btn.dataset.target);
      const step = Number(btn.dataset.step);
      const min = Number(input.min);
      const max = Number(input.max);
      const cur = Number(input.value) || min;
      const next = Math.min(max, Math.max(min, cur + step));
      input.value = String(next);
      input.classList.remove('invalid');
      els.saveStatus.textContent = '';
      els.saveStatus.classList.remove('is-error');
      els.saveBtn.disabled = !formDirty();
    });
  });

  function markInvalid(input, message) {
    input.classList.add('invalid');
    input.focus();
    els.saveStatus.textContent = message;
    els.saveStatus.classList.add('is-error');
  }

  els.saveBtn.addEventListener('click', async () => {
    const body = formValues();
    [els.inputDoh, els.inputSplit, els.inputPort].forEach((i) => i.classList.remove('invalid'));
    if (!body.doh_url || !/^https?:\/\/[^\s/]+/i.test(body.doh_url)) {
      markInvalid(els.inputDoh, 'Enter a valid https:// DoH URL.');
      return;
    }
    if (!Number.isInteger(body.split_size) || body.split_size < 2 || body.split_size > 64) {
      markInvalid(els.inputSplit, 'Split size must be between 2 and 64.');
      return;
    }
    if (!Number.isInteger(body.proxy_port) || body.proxy_port < 1 || body.proxy_port > 65535) {
      markInvalid(els.inputPort, 'Port must be between 1 and 65535.');
      return;
    }

    els.saveBtn.disabled = true;
    try {
      state = await api('/api/settings', { method: 'POST', body });
      els.saveStatus.textContent = 'Saved';
      els.saveStatus.classList.remove('is-error');
      render();
      if (state.last_error) toast(state.last_error);
    } catch (err) {
      els.saveStatus.textContent = err.message;
      els.saveStatus.classList.add('is-error');
      els.saveBtn.disabled = false;
    }
  });

  // Update check button
  els.checkUpdateBtn.addEventListener('click', async () => {
    if (checkingUpdate) return;
    checkingUpdate = true;
    els.checkUpdateBtn.disabled = true;
    els.updateStatus.textContent = 'Checking GitHub releases...';
    try {
      state = await api('/api/check-update', { method: 'POST' });
      dismissedUpdate = false;
    } catch (err) {
      els.updateStatus.textContent = err.message;
    }
    checkingUpdate = false;
    els.checkUpdateBtn.disabled = false;
    render();
  });

  function safeOpen(url, fallback) {
    const allowed = typeof url === 'string' && url.startsWith('https://github.com/anormal-kim/NetMode/');
    window.open(allowed ? url : fallback, '_blank', 'noopener,noreferrer');
  }

  els.openReleases.addEventListener('click', () => safeOpen(RELEASES_URL, RELEASES_URL));
  els.openRepo.addEventListener('click', () => safeOpen(REPO_URL, RELEASES_URL));

  // Reset welcome screen
  els.resetWelcome.addEventListener('click', async () => {
    try {
      state = await api('/api/welcome/reset', { method: 'POST' });
    } catch (err) {
      toast(err.message);
      return;
    }
    closeMenu(false);
    setModeListOpen(false);
    showWelcome();
  });

  // Update modal
  els.updateDownload.addEventListener('click', () => {
    dismissedUpdate = true;
    safeOpen(state && state.update ? state.update.url : '', RELEASES_URL);
    els.updateModal.hidden = true;
    updateModalOpen = false;
  });

  els.updateLater.addEventListener('click', () => {
    dismissedUpdate = true;
    els.updateModal.hidden = true;
    updateModalOpen = false;
  });

  // Global keyboard shortcuts
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') {
      if (updateModalOpen) {
        dismissedUpdate = true;
        els.updateModal.hidden = true;
        updateModalOpen = false;
      } else if (els.modeSelect.classList.contains('is-open')) {
        setModeListOpen(false);
        els.modeButton.focus();
      } else if (els.menuPanel.classList.contains('is-open')) {
        closeMenu();
      }
    }
  });

  // ---------------------------------------------------------------------------
  // Heartbeats: the desktop launcher waits for the page to say goodbye
  // ---------------------------------------------------------------------------
  function ping() {
    fetch('/api/ping', { method: 'POST', headers: { 'X-NetMode-Token': TOKEN }, cache: 'no-store' }).catch(() => {});
  }

  window.addEventListener('pagehide', () => {
    try {
      navigator.sendBeacon(`/api/bye?token=${encodeURIComponent(TOKEN)}`);
    } catch (err) {
      /* ignore */
    }
  });

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') ping();
  });

  // ---------------------------------------------------------------------------
  // Boot
  // ---------------------------------------------------------------------------
  async function init() {
    if (!TOKEN) {
      document.body.classList.remove('booting');
      els.welcome.hidden = true;
      els.app.hidden = false;
      els.statusText.textContent = 'Session expired';
      els.statusSub.hidden = true;
      els.connectBtn.disabled = true;
      return;
    }
    applyLift();
    ping();
    window.setInterval(ping, 2000);

    try {
      state = await api('/api/state');
    } catch (err) {
      document.body.classList.remove('booting');
      els.welcome.hidden = true;
      els.app.hidden = false;
      els.statusText.textContent = 'Unable to reach NetMode';
      els.statusSub.hidden = true;
      els.connectBtn.disabled = true;
      toast(err.message);
      return;
    }

    document.body.classList.remove('booting');
    if (state.welcome_completed) {
      els.welcome.hidden = true;
      els.app.hidden = false;
    } else {
      els.app.hidden = true;
      els.welcome.hidden = false;
    }
    render();
  }

  init();
})();

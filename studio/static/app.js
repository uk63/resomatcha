(() => {
  'use strict';

  const state = {
    meta: null,
    profiles: [],
    captureSource: 'alsa', // 'alsa' | 'wav'
    captureMode: 'guided', // 'guided' | 'classic'
    selectedFiles: [],
    live: null,
    suggestedChannel: null,
    classicTimerId: null,
    autoRunning: false,
    autoAbort: false,
    generation: 0,
    statusSeq: 0,
    statusRefreshPromise: null,
    liveOperationMessage: '',
    liveOperationTone: '',
    liveHostMessage: '',
    liveNetworkMessage: '',
    classicStopping: false,
    pipedalKnownIntegrated: false,
    roleFilter: 'ALL',
    instFilter: 'ALL',
    search: '',
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  async function apiJson(url, opts = {}) {
    const sessionAction = opts.method === 'POST' && url.startsWith('/api/live/') &&
      !['/api/live/session/start', '/api/live/level-check'].includes(url);
    const id = state.live?.session_id;
    if (sessionAction) {
      if (!id) throw new Error('No active session');
      opts.headers = { ...opts.headers, 'X-ResoMatcha-Session': id };
    }
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (sessionAction && id !== state.live?.session_id) throw new Error('Session changed');
    if (!res.ok) {
      const message = typeof data?.error === 'string' && !data.error.startsWith('Internal server error:')
        ? data.error : `HTTP ${res.status}`;
      const err = new Error(message);
      err.details = data?.details;
      throw err;
    }
    return data;
  }

  function escapeHtml(s) {
    return String(s ?? '')
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }

  function fmtBytes(n) {
    if (n == null) return '-';
    if (n < 1024) return `${n} B`;
    if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
    return `${(n / (1024 * 1024)).toFixed(2)} MB`;
  }

  function fmtDate(iso) {
    if (!iso) return '-';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString([], { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
  }

  function fmtClock(sec) {
    const s = Math.max(0, Math.floor(sec || 0));
    const mm = String(Math.floor(s / 60)).padStart(2, '0');
    const ss = String(s % 60).padStart(2, '0');
    return `${mm}:${ss}`;
  }

  function metricCard(label, val, tone = '') {
    return `<div class="metric"><div class="metric-label">${escapeHtml(label)}</div><div class="metric-val ${tone}">${escapeHtml(val)}</div></div>`;
  }

  // ---------------- Tabs ----------------
  function switchTab(tabId) {
    $$('.tab').forEach((b) => {
      const on = b.dataset.tab === tabId;
      b.classList.toggle('active', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    $$('.panel').forEach((p) => p.classList.toggle('active', p.id === `tab-${tabId}`));
    if (tabId === 'capture') {
      maybeRefreshLiveStatus();
    }
  }
  $$('.tab').forEach((btn) => btn.addEventListener('click', () => switchTab(btn.dataset.tab)));

  // ---------------- Init Meta & Live Status ----------------
  function populateDiChannels(count, selected) {
    const sel = $('#alsaDiChannel');
    const prev = selected != null ? String(selected) : sel.value;
    sel.innerHTML = '';
    for (let ch = 1; ch <= count; ch++) {
      sel.appendChild(new Option(`Ch ${ch}`, String(ch)));
    }
    sel.value = Number(prev) >= 1 && Number(prev) <= count ? String(prev) : '1';
  }

  function updateCollapsibleSummaries() {
    const capSum = $('#capParamsSummary');
    if (capSum) {
      const nm = $('#capName').value.trim() || 'Untitled';
      const inst = currentInstrument();
      const instLbl = inst ? inst.label : '';
      capSum.innerHTML = `<span>${escapeHtml(nm)}</span><span>${escapeHtml($('#capRole').value)}</span>${instLbl ? `<span>${escapeHtml(instLbl)}</span>` : ''}`;
    }
    const alsaSum = $('#alsaSettingsSummary');
    if (alsaSum) {
      const dev = selectedAlsaDevice() || '-';
      alsaSum.innerHTML = `<span>${escapeHtml(dev)}</span><span>${escapeHtml($('#alsaChannels').value)}ch</span><span>DI Ch ${escapeHtml($('#alsaDiChannel').value)}</span>`;
    }
  }

  async function loadMeta() {
    const meta = await apiJson('/api/meta');
    state.meta = meta;
    if (!state.live && typeof meta.pipedal_integration === 'boolean') {
      state.pipedalKnownIntegrated = meta.pipedal_integration;
      updateEditRefNote();
    }
    $('#versionTag').textContent = `v${meta.version}`;
    $('#libPath').textContent = meta.library_dir;
    $('#libPath').title = meta.library_dir;

    const instSel = $('#capInstrument');
    const instFilt = $('#instFilter');
    instSel.innerHTML = '';
    instFilt.innerHTML = '<option value="ALL">All Instruments</option>';
    meta.instruments.forEach((inst) => {
      instSel.appendChild(new Option(`${inst.id}: ${inst.label} (${inst.position_count} pos)`, String(inst.id)));
      instFilt.appendChild(new Option(inst.label, String(inst.id)));
    });

    const pickSel = $('#capPickup');
    pickSel.innerHTML = '';
    meta.pickups.forEach((p) => pickSel.appendChild(new Option(`${p.id}: ${p.label}`, String(p.id))));

    const chSel = $('#capChannel');
    chSel.innerHTML = '<option value="0">Auto</option>';
    for (let ch = 1; ch <= 16; ch++) chSel.appendChild(new Option(`Ch ${ch}`, String(ch)));

    populateDiChannels(2, 1);
    updateCaptureConstraints();
    renderFretboard();
  }

  function selectedAlsaDevice() {
    const sel = $('#alsaDevice');
    if (sel.value === '__custom__') {
      return $('#alsaDeviceCustom').value.trim();
    }
    return sel.value.trim();
  }

  function syncAlsaDeviceCustomUI() {
    const isCustom = $('#alsaDevice').value === '__custom__';
    $('#alsaDeviceCustom').classList.toggle('hidden', !isCustom);
  }

  async function loadAlsaDevices(preserveSelection = true) {
    const sel = $('#alsaDevice');
    const prevVal = preserveSelection ? sel.value : '';
    try {
      const data = await apiJson('/api/live/devices');
      const devices = data.devices || [];
      const defDev = data.default || 'hw:0,0';
      sel.innerHTML = '';
      devices.forEach((d) => {
        sel.appendChild(new Option(d.label, d.id));
      });
      if (!devices.some((d) => d.id === defDev)) {
        sel.appendChild(new Option(`${defDev} (default / not detected)`, defDev));
      }
      sel.appendChild(new Option('Custom...', '__custom__'));

      if (prevVal && Array.from(sel.options).some((o) => o.value === prevVal)) {
        sel.value = prevVal;
      } else if (devices.some((d) => d.id === defDev)) {
        sel.value = defDev;
      } else if (devices.length > 0) {
        sel.value = devices[0].id;
      } else {
        sel.value = defDev;
      }
      syncAlsaDeviceCustomUI();
      return devices;
    } catch (_) {
      if (!sel.options.length) {
        sel.appendChild(new Option('hw:0,0', 'hw:0,0'));
        sel.appendChild(new Option('Custom...', '__custom__'));
        sel.value = 'hw:0,0';
      }
      syncAlsaDeviceCustomUI();
      return [];
    }
  }

  function updateEditRefNote() {
    const note = $('#editRefNote');
    if (!note) return;
    note.textContent = state.pipedalKnownIntegrated
      ? 'If you rename, move, or delete this profile, select a profile again in any PiPedal presets or snapshots that use it.'
      : 'Renaming, moving, or deleting this profile may break references in saved presets or projects that use it.';
  }

  function renderPiPedalBadge(pipedalState, titleText) {
    const badge = $('#pipedalBadge');
    if (!badge) return;
    const views = {
      active: ['PiPedal: Active', 'badge badge-target'],
      inactive: ['PiPedal: Stopped', 'badge badge-muted'],
      paused: ['PiPedal: Paused', 'badge badge-warn'],
      unknown: ['PiPedal: Unknown', 'badge badge-warn'],
      resume_failed: ['PiPedal: Resume Failed', 'badge badge-err'],
      recovery_error: ['PiPedal: Recovery Error', 'badge badge-err'],
    };
    if (!pipedalState || pipedalState === 'unavailable') {
      badge.textContent = '';
      badge.className = 'badge badge-muted hidden';
      badge.title = 'PiPedal status';
      return;
    }
    const [label, cls] = views[pipedalState] || ['PiPedal: Unknown', 'badge badge-warn'];
    badge.textContent = label;
    badge.className = cls;
    badge.title = titleText || 'PiPedal status';
  }

  function shouldAutoRefreshLiveStatus() {
    if (!state.meta || state.autoRunning) return false;
    if (state.live?.active) {
      // After an unconfirmed Stop, let a tab/visibility change resync without resending it.
      if (state.live.mode === 'classic' && state.liveNetworkMessage && !state.classicStopping) return true;
      if (state.live.status === 'recording' || state.live.status === 'preparing' || state.live.classic?.recording) {
        return false;
      }
    }
    const pill = $('#countdownPill');
    if (pill && !pill.classList.contains('hidden')) return false;
    return true;
  }

  function maybeRefreshLiveStatus() {
    if (!shouldAutoRefreshLiveStatus()) return Promise.resolve();
    if (state.statusRefreshPromise) return state.statusRefreshPromise;
    return refreshLiveStatus();
  }

  function standaloneReady(live) {
    return live?.pipedal_integration === false && live.pipedal_state === 'unavailable' &&
      live.pipedal_active === false && live.pipedal_paused === false && live.recovery_pending === false &&
      live.recovery_error == null && live.resume_error == null && live.pipedal_error == null;
  }

  async function refreshLiveStatus(opts = {}) {
    const seq = (state.statusSeq = (state.statusSeq || 0) + 1);
    const generation = state.generation;
    const req = (async () => {
      try {
        const live = await apiJson('/api/live/status');
        if (seq !== state.statusSeq || state.generation !== generation) return { result: 'stale' };
        const sessionOnly = live?.active && !state.pipedalKnownIntegrated &&
          live.pipedal_integration === undefined && live.pipedal_state === undefined;
        if (typeof live?.active !== 'boolean' || (!sessionOnly && (
          typeof live.pipedal_integration !== 'boolean' ||
          !['active', 'inactive', 'paused', 'unknown', 'resume_failed', 'recovery_error', 'unavailable'].includes(live.pipedal_state) ||
          (!live.pipedal_integration && !['unavailable', 'recovery_error'].includes(live.pipedal_state))
        ))) throw new Error('Invalid Studio status');
        if (live.active && (!live.session_id || !live.alsa || !['classic', 'guided'].includes(live.mode) ||
            (live.mode === 'classic' && typeof live.classic?.recording !== 'boolean'))) {
          throw new Error('Invalid Studio session');
        }
        // A status response alone must not silently disable an established integration.
        if (live.pipedal_integration === false && (state.pipedalKnownIntegrated ||
            state.meta?.pipedal_integration === true ||
            (live.pipedal_state !== 'recovery_error' && !standaloneReady(live)))) {
          throw new Error('Invalid standalone status');
        }
        if (opts.beforeStart && !live.active && live.pipedal_integration && (
            typeof live.pipedal_active !== 'boolean' || live.pipedal_paused !== false ||
            typeof live.recovery_pending !== 'boolean' ||
            ['paused', 'unavailable'].includes(live.pipedal_state) ||
            (['active', 'inactive'].includes(live.pipedal_state) && (
              live.pipedal_active !== (live.pipedal_state === 'active') || live.recovery_pending ||
              live.resume_error != null || live.recovery_error != null || live.pipedal_error != null)))) {
          throw new Error('Invalid PiPedal status');
        }
        applyLiveState(live, { preserveStatus: Boolean(opts.preserveStatus) });
        return { result: 'ok', live };
      } catch (_) {
        if (seq !== state.statusSeq || state.generation !== generation) return { result: 'stale' };
        const shouldWarnBadge = state.pipedalKnownIntegrated || state.meta?.pipedal_integration === true;
        const netMsg = shouldWarnBadge
          ? 'Unable to reach Studio to check PiPedal status.'
          : 'Unable to reach Studio.';
        if (shouldWarnBadge) {
          renderPiPedalBadge('unknown', netMsg);
        }
        state.liveNetworkMessage = netMsg;
        renderLiveStatus();
        return { result: 'failed' };
      } finally {
        if (state.statusRefreshPromise === req) {
          state.statusRefreshPromise = null;
        }
      }
    })();
    state.statusRefreshPromise = req;
    return req;
  }

  function applyLiveState(live, opts = {}) {
    if (!live) return;
    if (opts.fromMutation) {
      state.statusSeq = (state.statusSeq || 0) + 1;
    }
    const previous = state.live;
    if (previous?.session_id !== live?.session_id) {
      state.generation = (state.generation || 0) + 1;
      state.autoRunning = false;
    }
    state.live = live;
    if (typeof live.pipedal_integration === 'boolean') {
      state.pipedalKnownIntegrated = live.pipedal_integration;
    }
    const ppState = live.pipedal_state || 'unavailable';
    const ppErr = live.pipedal_error || live.resume_error || live.recovery_error || '';
    renderPiPedalBadge(ppState, ppErr || 'PiPedal status');
    updateEditRefNote();

    let hostErr = '';
    if (ppState === 'resume_failed') {
      hostErr = live.resume_error || ppErr || 'Failed to restart PiPedal.';
    } else if (ppState === 'recovery_error') {
      hostErr = live.recovery_error || ppErr || 'Audio recovery marker error. Check Studio logs.';
    } else if (ppState === 'unknown') {
      hostErr = ppErr || 'Unable to determine PiPedal status.';
    }

    state.liveNetworkMessage = '';
    state.liveHostMessage = hostErr;
    if (hostErr && state.liveOperationMessage === hostErr) {
      state.liveOperationMessage = '';
      state.liveOperationTone = '';
    }
    renderLiveStatus();

    if (!previous && !live.active && live.defaults) {
      const devSel = $('#alsaDevice');
      if (!devSel.dataset.dirty && Array.from(devSel.options).some((o) => o.value === live.defaults.device)) {
        devSel.value = live.defaults.device;
        syncAlsaDeviceCustomUI();
      }
      $('#alsaRate').value = String(live.defaults.rate);
      $('#alsaFormat').value = live.defaults.format;
      $('#alsaChannels').value = String(live.defaults.alsa_channels);
      populateDiChannels(live.defaults.alsa_channels, live.defaults.di_channel);
    }

    const active = !!live.active;
    updateCollapsibleSummaries();
    $('#liveStateBadge').textContent = active ? `${live.mode.toUpperCase()} · ${live.status}` : 'Idle';
    $('#btnStartSession').classList.toggle('hidden', active);
    const cancelBtn = $('#btnCancelSession');
    cancelBtn.classList.toggle('hidden', !active);
    cancelBtn.textContent = (active && live.pipedal_paused) ? 'Cancel & Resume PiPedal' : 'Cancel';

    // Lock instrument/mode/ALSA device while a session is active
    ['capInstrument', 'capNoise', 'alsaDevice', 'alsaDeviceCustom', 'btnRefreshDevices', 'alsaFormat', 'alsaRate', 'alsaChannels', 'alsaDiChannel'].forEach((id) => {
      const el = $(`#${id}`);
      if (el) el.disabled = active;
    });

    if (active) {
      if (previous?.session_id !== live.session_id) {
        state.captureSource = 'alsa';
        $$('#capSourceGroup .seg').forEach(b => b.classList.toggle('active', b.dataset.source === 'alsa'));
        const a = live.alsa;
        const fields = {
          capName: live.name, capRole: live.role, capPickup: live.pickup,
          capSubdir: live.subdir, capNoise: live.noise, capInstrument: live.instrument,
          alsaRate: a.rate, alsaFormat: a.format, alsaChannels: a.alsa_channels,
          alsaNoteDur: live.note_duration_s,
        };
        for (const [id, value] of Object.entries(fields)) {
          const el = document.getElementById(id);
          if (el.tagName === 'SELECT' && !Array.from(el.options).some(o => o.value === String(value)))
            el.add(new Option(String(value), String(value)));
          el.value = String(value);
        }
        $('#capReference').checked = live.reference;
        $('#alsaDevice').value = Array.from($('#alsaDevice').options).some(o => o.value === a.device)
          ? a.device : '__custom__';
        $('#alsaDeviceCustom').value = a.device;
        syncAlsaDeviceCustomUI();
        populateDiChannels(a.alsa_channels, a.di_channel);
      }
      state.captureMode = live.mode;
      $$('#capModeGroup .seg').forEach((b) => b.classList.toggle('active', b.dataset.mode === live.mode));
    }

    $$('#capSourceGroup .seg, #capModeGroup .seg').forEach(b => { b.disabled = active; });
    updateCaptureConstraints();
    updateCollapsibleSummaries();
    const guidedBox = $('#guidedLiveBox');
    const classicBox = $('#classicLiveBox');
    guidedBox.classList.toggle('hidden', !(active && live.mode === 'guided'));
    classicBox.classList.toggle('hidden', !(active && live.mode === 'classic'));

    if (active && live.mode === 'guided') {
      const pos = live.positions[live.current_position - 1];
      const pct = Math.round((live.completed_count / live.position_count) * 100);
      $('#guidedProgress').textContent = `${live.completed_count} / ${live.position_count} completed (${pct}%)`;
      $('#guidedProgressBar').style.width = `${pct}%`;
      if (pos) {
        const fretLbl = pos.fret === 0 ? 'Open' : `Fret ${pos.fret}`;
        $('#guidedTargetLabel').innerHTML = `<span>#${pos.index}</span><span>String ${pos.string} / ${fretLbl}</span><span class="note-primary">${escapeHtml(pos.note)}</span><span class="note-sub">${pos.hz.toFixed(2)} Hz</span>`;
      }
      $('#btnSaveLive').disabled = !live.ready_to_save;
      renderLastTake(live.last_take);
    }

    if (active && live.mode === 'classic') {
      const c = live.classic || {};
      if (c.error && !(opts.preserveStatus && state.liveOperationMessage)) {
        setLiveStatus(c.error, 'err');
      }
      $('#classicTimer').textContent = `${fmtClock(c.elapsed_s)} / 01:20`;
      $('#classicRecState').textContent = c.recording ? 'RECORDING' : (c.has_take ? 'Recorded' : 'Ready');
      $('#classicRecState').className = `badge ${c.recording ? 'badge-err' : (c.has_take ? 'badge-target' : 'badge-muted')}`;
      $('#btnClassicStart').disabled = !!c.recording;
      $('#btnClassicStop').disabled = state.classicStopping || !c.recording;
      $('#btnSaveClassic').disabled = !live.ready_to_save;
      renderClassicStats(c.stats);
      syncClassicTimer(!!c.recording, c.elapsed_s || 0);
    } else {
      syncClassicTimer(false, 0);
    }

    renderFretboard();
  }

  function syncClassicTimer(running, baseElapsed) {
    if (state.classicTimerId) {
      clearInterval(state.classicTimerId);
      state.classicTimerId = null;
    }
    if (!running) return;
    const t0 = Date.now() - baseElapsed * 1000;
    state.classicTimerId = setInterval(() => {
      const elapsed = Math.min(80, (Date.now() - t0) / 1000);
      $('#classicTimer').textContent = `${fmtClock(elapsed)} / 01:20`;
      if (elapsed >= 80) {
        clearInterval(state.classicTimerId);
        state.classicTimerId = null;
        refreshLiveStatus();
      }
    }, 250);
  }

  function renderLastTake(take) {
    const box = $('#lastTakeBox');
    if (!take) {
      box.classList.add('hidden');
      return;
    }
    box.className = `take-box ${take.ok ? 'ok' : 'err'}`;
    const det = take.detected_note ? `${take.detected_note} (MIDI ${take.detected_midi})` : 'None';
    const exp = `${take.expected_note} (MIDI ${take.expected_midi})`;
    const snr = take.snr_db > -120 ? `${take.snr_db.toFixed(1)} dB` : '-';
    const noise = take.noise_db > -120 ? `${take.noise_db.toFixed(1)} dB` : '-';
    const band = take.band_end > 0 ? `${Math.round(take.band_end)} Hz` : '-';
    box.innerHTML = `
      <div><strong>Pos #${take.position}: ${take.ok ? 'PASS' : escapeHtml(take.error_label)}</strong></div>
      <div class="telemetry-row">
        ${metricCard('Detected', det, take.ok ? 'ok' : 'err')}
        ${metricCard('Expected', exp)}
        ${metricCard('Peak', `${take.peak_db.toFixed(1)} dBFS`, take.peak_db > -0.5 ? 'err' : 'ok')}
        ${metricCard('Noise / SNR', `${noise} / ${snr}`)}
        ${metricCard('Band End', band)}
      </div>
    `;
  }

  function renderClassicStats(stats) {
    const box = $('#classicStatsBox');
    if (!stats) {
      box.classList.add('hidden');
      return;
    }
    box.className = `take-box ${stats.clipping ? 'err' : 'ok'}`;
    box.innerHTML = `
      <div class="telemetry-row">
        ${metricCard('Duration', `${stats.duration_s} s`)}
        ${metricCard('DI Ch', `Ch ${stats.di_channel}`)}
        ${metricCard('Peak', stats.peak_dbfs != null ? `${stats.peak_dbfs} dBFS` : '-', stats.clipping ? 'err' : 'ok')}
        ${metricCard('Rate', `${stats.sample_rate} Hz`)}
      </div>
    `;
  }

  // ---------------- Capture Tab Controls ----------------
  function currentInstrument() {
    if (!state.meta) return null;
    const id = Number($('#capInstrument').value || 0);
    return state.meta.instruments.find((i) => i.id === id) || state.meta.instruments[0];
  }

  function updateCaptureConstraints() {
    const inst = currentInstrument();
    if (!inst) return;
    const noise = Number($('#capNoise').value || 0);
    const refAllowed = state.captureMode === 'classic' && inst.id === 0 && noise === 0 &&
      (state.captureSource === 'wav' || $('#alsaRate').value === '48000');
    const refEl = $('#capReference');
    if (!refAllowed) refEl.checked = false;
    refEl.disabled = !refAllowed;

    $('#alsaPanel').classList.toggle('hidden', state.captureSource !== 'alsa');
    $('#wavPanel').classList.toggle('hidden', state.captureSource !== 'wav');

    const req = $('#wavRequirement');
    if (state.captureMode === 'classic') {
      req.textContent = 'Classic: 1 WAV file (2–80s, 44.1/48 kHz, PCM or Float)';
    } else {
      req.textContent = `Guided (${inst.label}): ${inst.position_count} WAV files in low-to-high string order (2–3s each)`;
    }
  }

  function renderFretboard() {
    const inst = currentInstrument();
    if (!inst) return;
    $('#fretMeta').innerHTML = `<span>${inst.strings} strings</span><span>Frets 0–${inst.frets - 1}</span><span>${inst.position_count} positions</span><span>≥${inst.start_hz} Hz</span>`;

    const liveGuided = state.live && state.live.active && state.live.mode === 'guided' && state.live.instrument === inst.id;
    const livePosMap = new Map();
    if (liveGuided) {
      state.live.positions.forEach((p) => livePosMap.set(p.index, p));
    }
    const curPos = liveGuided ? state.live.current_position : -1;

    const strings = inst.strings;
    const frets = inst.frets;
    const padL = 68, padR = 2, padT = 47, padB = 23;
    const fretW = 44;
    const strGap = 44;
    const width = padL + (frets - 0.5) * fretW + padR;
    const height = padT + (strings - 1) * strGap + padB;

    const parts = [];
    parts.push(`<svg role="group" aria-label="Fretboard" style="min-width:${width}px;max-width:${width * 1.5}px" viewBox="0 0 ${width} ${height}" xmlns="http://www.w3.org/2000/svg">`);
    parts.push(`<rect x="${padL + fretW * 0.5}" y="${padT - 20}" width="${(frets - 1) * fretW}" height="${(strings - 1) * strGap + 40}" rx="4" fill="var(--wood)" stroke="var(--fret)"/>`);
    parts.push(`<line x1="${padL + fretW * 0.5}" y1="${padT - 20}" x2="${padL + fretW * 0.5}" y2="${padT + (strings - 1) * strGap + 20}" stroke="var(--nut)" stroke-width="3"/>`);

    for (let f = 0; f < frets; f++) {
      const cx = padL + f * fretW;
      parts.push(`<text x="${cx}" y="18" text-anchor="middle" fill="var(--text-muted)" font-size="12" font-family="ui-monospace,monospace">${f === 0 ? 'OPEN' : `F${f}`}</text>`);
      if (f > 0) {
        const xWire = padL + (f + 0.5) * fretW;
        parts.push(`<line x1="${xWire}" y1="${padT - 20}" x2="${xWire}" y2="${padT + (strings - 1) * strGap + 20}" stroke="var(--fret)" stroke-width="1.5"/>`);
      }
      if ([3, 5, 7].includes(f)) {
        const midY = padT + (Math.floor(strings / 2) - 0.5) * strGap;
        parts.push(`<circle cx="${cx}" cy="${midY}" r="4" fill="var(--inlay)"/>`);
      }
    }

    for (let sIdx = 0; sIdx < strings; sIdx++) {
      const y = padT + (strings - 1 - sIdx) * strGap;
      const gauge = 1.0 + (strings - sIdx) * 0.25;
      const strNum = strings - sIdx;
      parts.push(`<text x="4" y="${y + 4}" fill="var(--text-muted)" font-size="11" font-family="ui-monospace,monospace">S${strNum} ${inst.open_notes[sIdx]}</text>`);
      parts.push(`<line x1="${padL - 20}" y1="${y}" x2="${width - padR}" y2="${y}" stroke="var(--wire)" stroke-width="${gauge.toFixed(2)}"/>`);
    }

    inst.positions.forEach((pos) => {
      const sIdx = strings - pos.string;
      const y = padT + (strings - 1 - sIdx) * strGap;
      const cx = padL + pos.fret * fretW;
      const lp = livePosMap.get(pos.index);
      const st = lp ? lp.status : 'pending';
      const isCur = pos.index === curPos;

      let fill = 'var(--surface-2)';
      let stroke = 'var(--marker)';
      let sw = '1.3';
      let txtFill = 'var(--text)';
      if (st === 'ok') { fill = 'var(--ok-dim)'; stroke = 'var(--ok)'; }
      else if (st === 'retry') { fill = 'var(--err-dim)'; stroke = 'var(--err)'; }
      else if (st === 'skipped') { fill = 'var(--warn-dim)'; stroke = 'var(--warn)'; }
      if (isCur) { fill = 'var(--accent)'; stroke = 'var(--accent-hover)'; sw = '2'; txtFill = 'var(--accent-ink)'; }

      parts.push(
        `<g class="fret-dot" data-idx="${pos.index}" data-string="${pos.string}" data-fret="${pos.fret}" data-note="${pos.note}" data-hz="${pos.hz}" role="button" tabindex="${(curPos > 0 ? isCur : pos === inst.positions[0]) ? 0 : -1}" aria-label="String ${pos.string}, fret ${pos.fret}, ${pos.note}, ${isCur ? 'target' : st}">` +
        `<rect x="${cx - fretW/2}" y="${y - strGap/2}" width="${fretW}" height="${strGap}" fill="transparent"/>` +
        (isCur ? `<circle cx="${cx}" cy="${y}" r="19" fill="none" stroke="var(--accent)" stroke-opacity="0.55" stroke-width="1.8"/>` : '') +
        `<circle cx="${cx}" cy="${y}" class="note-disc" r="16" fill="${fill}" stroke="${stroke}" stroke-width="${sw}"/>` +
        `<text x="${cx}" y="${y + 3.5}" text-anchor="middle" fill="${txtFill}" font-size="12" font-weight="${isCur ? '700' : '500'}" font-family="ui-monospace,monospace">${pos.note}</text>` +
        `</g>`
      );
    });

    parts.push('</svg>');
    const board = $('#fretboardWrap');
    const focused = board.contains(document.activeElement) ? document.activeElement.dataset.idx : null;
    board.innerHTML = parts.join('');
    const dots = $$('#fretboardWrap .fret-dot');
    const readout = $('#posReadout');
    const describe = g => {
      const d = g.dataset;
      readout.textContent = `#${d.idx}  String ${d.string} · Fret ${d.fret} · ${d.note} (${d.hz} Hz)`;
    };
    const current = dots.find(g => Number(g.dataset.idx) === curPos);
    if (current) {
      describe(current);
      const box = board.getBoundingClientRect();
      const dot = current.getBoundingClientRect();
      if (dot.left < box.left || dot.right > box.right)
        board.scrollLeft += (dot.left + dot.right - box.left - box.right) / 2;
    } else {
      readout.textContent = 'Select a note to see its position and frequency.';
    }
    dots.forEach((g) => {
      const idx = Number(g.dataset.idx);
      g.addEventListener('pointermove', event => {
        if (event.pointerType === 'mouse' && (event.movementX || event.movementY)) describe(g);
      });
      g.addEventListener('focus', () => {
        dots.forEach(dot => dot.tabIndex = dot === g ? 0 : -1);
        describe(g);
      });
      g.addEventListener('keydown', event => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          if (!event.repeat) g.dispatchEvent(new MouseEvent('click'));
          return;
        }
        const delta = {ArrowLeft:[0,-1], ArrowRight:[0,1], ArrowUp:[-1,0], ArrowDown:[1,0]}[event.key];
        if (!delta) return;
        event.preventDefault();
        dots.find(d => Number(d.dataset.string) === Number(g.dataset.string) + delta[0] &&
          Number(d.dataset.fret) === Number(g.dataset.fret) + delta[1])?.focus();
      });
      g.addEventListener('click', async () => {
        describe(g);
        if (liveGuided && state.live?.active && state.live.instrument === inst.id) {
          try {
            const next = await apiJson('/api/live/session/select', {
              method: 'POST',
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify({ position: idx }),
            });
            applyLiveState(next, { fromMutation: true });
          } catch (err) {
            setLiveStatus(err.message, 'err');
          }
        }
      });
    });

    if (focused != null) dots.find(g => g.dataset.idx === focused)?.focus({preventScroll:true});
    const tbody = $('#posTable tbody');
    tbody.innerHTML = inst.positions
      .map((p) => {
        const lp = livePosMap.get(p.index);
        const st = lp ? lp.status : 'pending';
        const isCur = p.index === curPos;
        const badgeCls = st === 'ok' ? 'badge-target' : st === 'retry' ? 'badge-err' : st === 'skipped' ? 'badge-warn' : 'badge-muted';
        return `<tr class="${isCur ? 'pos-row-active' : ''}"><td>${p.index}</td><td>${p.string}</td><td>${p.fret}</td><td>${escapeHtml(p.note)}</td><td>${p.hz.toFixed(2)}</td><td><span class="badge ${badgeCls}">${isCur ? 'TARGET' : st.toUpperCase()}</span></td></tr>`;
      })
      .join('');
  }

  function renderLiveStatus() {
    const el = $('#liveStatus');
    const op = state.liveOperationMessage;
    const host = state.liveHostMessage;
    const net = state.liveNetworkMessage;
    const messages = [op, host, net].filter(Boolean);
    el.textContent = [...new Set(messages)].join(' · ');
    el.className = `status-inline ${host || net ? 'err' : state.liveOperationTone || ''}`;
  }

  function setLiveStatus(msg, tone = '') {
    state.liveOperationMessage = msg;
    state.liveOperationTone = tone;
    renderLiveStatus();
  }

  $$('#capSourceGroup .seg').forEach((btn) => {
    btn.addEventListener('click', () => {
      state.captureSource = btn.dataset.source;
      $$('#capSourceGroup .seg').forEach((b) => b.classList.toggle('active', b === btn));
      updateCaptureConstraints();
    });
  });

  $$('#capModeGroup .seg').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (state.live && state.live.active) return;
      state.captureMode = btn.dataset.mode;
      $$('#capModeGroup .seg').forEach((b) => b.classList.toggle('active', b === btn));
      updateCaptureConstraints();
    });
  });

  $('#capInstrument').addEventListener('change', () => { updateCaptureConstraints(); document.getElementById("fretboardWrap").scrollLeft = 0; renderFretboard(); });
  $('#alsaRate').addEventListener('change', updateCaptureConstraints);
  $('#capNoise').addEventListener('change', updateCaptureConstraints);
  $('#alsaDevice').addEventListener('change', () => {
    $('#alsaDevice').dataset.dirty = '1';
    syncAlsaDeviceCustomUI();
    if ($('#alsaDevice').value === '__custom__') {
      $('#alsaDeviceCustom').focus();
    }
  });
  $('#btnRefreshDevices').addEventListener('click', async () => {
    $('#btnRefreshDevices').disabled = true;
    const devs = await loadAlsaDevices(true);
    setLiveStatus(devs.length ? `Detected ${devs.length} ALSA capture device(s).` : 'No ALSA capture devices detected.', devs.length ? 'ok' : '');
    $('#btnRefreshDevices').disabled = false;
  });
  $('#alsaChannels').addEventListener('change', () => {
    populateDiChannels(Number($('#alsaChannels').value || 2));
  });

  function alsaPayload() {
    return {
      device: selectedAlsaDevice(),
      rate: Number($('#alsaRate').value),
      format: $('#alsaFormat').value,
      alsa_channels: Number($('#alsaChannels').value),
      di_channel: Number($('#alsaDiChannel').value),
    };
  }

  // --- Level Check ---
  $('#btnLevelCheck').addEventListener('click', async () => {
    $('#btnLevelCheck').disabled = true;
    setLiveStatus('Recording 2s level check (play a chord or single note)...');
    try {
      const data = await apiJson('/api/live/level-check', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...alsaPayload(), duration_s: 2 }),
      });
      const di = data.di_channel_stats;
      const diStr = di ? `DI Ch ${di.channel}: ${di.peak_dbfs} dBFS${di.clipping ? ' (CLIPPING!)' : ''}` : 'DI ch N/A';
      const sug = data.suggested_channel ? ` · Loudest: Ch ${data.suggested_channel}` : '';
      $('#levelSummary').textContent = `${diStr}${sug}`;
      state.suggestedChannel = data.suggested_channel;
      $('#btnUseSuggestedCh').classList.toggle('hidden', !data.suggested_channel || data.suggested_channel === data.alsa.di_channel);

      $('#levelBars').innerHTML = data.per_channel
        .map((c) => {
          const pct = Math.max(0, Math.min(100, ((c.peak_dbfs + 72) / 72) * 100));
          const isDi = c.channel === data.alsa.di_channel;
          const cls = c.clipping ? 'clip' : (c.peak_dbfs > -30 ? 'ok' : '');
          const valText = c.clipping ? 'CLIP' : `${c.peak_dbfs.toFixed(1)} dB`;
          return `<div class="lvl-row ${isDi ? 'di' : ''}"><span>Ch ${c.channel}${isDi ? '*' : ''}</span><div class="lvl-track"><div class="lvl-fill ${cls}" style="width:${pct.toFixed(1)}%"></div></div><span class="lvl-val ${c.clipping ? 'clip' : ''}">${valText}</span></div>`;
        })
        .join('');
      $('#levelMeterBox').classList.remove('hidden');
      state.liveHostMessage = data.resume_error || '';
      setLiveStatus(di && di.clipping ? 'Input clipping detected — lower input gain / output level.' : 'Level check complete.', di && di.clipping ? 'err' : 'ok');
      await refreshLiveStatus({ preserveStatus: true });
    } catch (err) {
      let message = err.message;
      const resume = err.details?.resume_error;
      if (typeof resume === 'string' && resume) {
        // LevelCheck also appends this structured error to the operation message.
        const suffix = err.details.pipedal_resumed ? ` (${resume})` : ` (and failed to restart PiPedal: ${resume})`;
        if (message.endsWith(suffix)) message = message.slice(0, -suffix.length);
        state.liveHostMessage = resume.length <= 160 && !/[/\\\r\n]|sudoers|Internal server error:/i.test(resume)
          ? resume : 'Failed to restart PiPedal.';
      }
      setLiveStatus(message, 'err');
      await refreshLiveStatus({ preserveStatus: true });
    } finally {
      $('#btnLevelCheck').disabled = false;
    }
  });

  $('#btnUseSuggestedCh').addEventListener('click', () => {
    if (state.suggestedChannel) {
      $('#alsaDiChannel').value = String(state.suggestedChannel);
      $('#btnUseSuggestedCh').classList.add('hidden');
      updateCollapsibleSummaries();
    }
  });
  $('#btnCloseLevelMeter').addEventListener('click', () => {
    $('#levelMeterBox').classList.add('hidden');
  });
  ['capName', 'capRole', 'capInstrument', 'alsaDevice', 'alsaDeviceCustom', 'alsaChannels', 'alsaDiChannel'].forEach((id) => {
    const el = $(`#${id}`);
    if (el) el.addEventListener(el.tagName === 'INPUT' ? 'input' : 'change', updateCollapsibleSummaries);
  });

  // --- Start / Cancel Session ---
  $('#btnStartSession').addEventListener('click', async () => {
    if ($('#btnStartSession').disabled || state.live?.active) return;
    $('#btnStartSession').disabled = true;
    try {
      setLiveStatus('');
      if (state.pipedalKnownIntegrated || state.meta?.pipedal_integration === true ||
          !state.meta || !state.live || state.liveNetworkMessage || state.live.pipedal_state === 'recovery_error' ||
          (state.meta.pipedal_integration === false && !standaloneReady(state.live))) {
        const { result, live } = await refreshLiveStatus({ beforeStart: true });
        if (result !== 'ok' || live !== state.live || live.active) return;
        // The server can clear a valid pending marker once the host is running again.
        const recovered = live.recovery_pending === true &&
          ['resume_failed', 'recovery_error'].includes(live.pipedal_state);
        if (live.pipedal_integration && live.pipedal_active === true && (live.pipedal_state === 'active' || recovered)) {
          const ok = window.confirm('Pause PiPedal for direct ALSA recording? It will restart when you finish or cancel.');
          if (!ok) return;
        } else if (!standaloneReady(live) && live.pipedal_state !== 'inactive') {
          return;
        }
      }
      setLiveStatus('Starting session & acquiring ALSA device...', '');
      const data = await apiJson('/api/live/session/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ...alsaPayload(),
          mode: state.captureMode,
          instrument: Number($('#capInstrument').value),
          pickup: Number($('#capPickup').value),
          role: $('#capRole').value,
          noise: Number($('#capNoise').value),
          name: $('#capName').value.trim(),
          subdir: $('#capSubdir').value.trim(),
          reference: $('#capReference').checked,
          note_duration_s: Number($('#alsaNoteDur').value),
        }),
      });
      applyLiveState(data, { fromMutation: true });
      $('#captureParamsDetails').open = false;
      $('#alsaSettingsDetails').open = false;
      $('#levelMeterBox').classList.add('hidden');
      setLiveStatus('Session active. Ready to record.', 'ok');
    } catch (err) {
      setLiveStatus(err.message, 'err');
      await refreshLiveStatus({ preserveStatus: true });
    } finally {
      $('#btnStartSession').disabled = false;
    }
  });

  function stopAutoGuided() {
    state.autoRunning = false;
    state.autoAbort = true;
    const btn = $('#btnAutoRecord');
    if (btn) {
      btn.textContent = 'Start Auto';
      btn.className = 'btn btn-primary';
    }
  }

  $('#btnCancelSession').addEventListener('click', async () => {
    const wasPaused = !!state.live?.pipedal_paused;
    state.generation++;
    stopAutoGuided();
    $('#btnCancelSession').disabled = true;
    setLiveStatus(wasPaused ? 'Canceling session & resuming PiPedal...' : 'Canceling session...', '');
    try {
      const res = await apiJson('/api/live/session/cancel', { method: 'POST' });
      applyLiveState(res.state, { fromMutation: true, preserveStatus: true });
      $('#captureParamsDetails').open = true;
      $('#alsaSettingsDetails').open = true;
      if (res.resume_error) {
        state.liveHostMessage = res.resume_error;
        setLiveStatus('Session canceled.', 'ok');
      } else {
        setLiveStatus(res.pipedal_resumed ? 'Session canceled. PiPedal resumed.' : 'Session canceled.', 'ok');
      }
    } catch (err) {
      setLiveStatus(err.message, 'err');
      await refreshLiveStatus({ preserveStatus: true });
    } finally {
      $('#btnCancelSession').disabled = false;
    }
  });

  // --- Guided Record / Auto / Retry / Skip ---
  async function runCountdown(seconds, isAborted = null) {
    const pill = $('#countdownPill');
    pill.classList.remove('hidden', 'rec');
    for (let s = seconds; s >= 1; s--) {
      if (isAborted && isAborted()) return false;
      pill.textContent = String(s);
      for (let tick = 0; tick < 10; tick++) {
        if (isAborted && isAborted()) return false;
        await new Promise((r) => setTimeout(r, 100));
      }
    }
    if (isAborted && isAborted()) return false;
    pill.textContent = 'REC';
    pill.classList.add('rec');
    return true;
  }

  async function recordSingleGuidedNote() {
    const pill = $('#countdownPill');
    pill.classList.remove('hidden');
    pill.classList.add('rec');
    pill.textContent = 'REC';
    setLiveStatus('Recording note via ALSA...');
    const next = await apiJson('/api/live/guided/record', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ note_duration_s: Number($('#alsaNoteDur').value || 3) }),
    });
    applyLiveState(next, { fromMutation: true });
    return next;
  }

  $('#btnAutoRecord').addEventListener('click', async () => {
    if (state.autoRunning) {
      state.generation++;
      stopAutoGuided();
      setLiveStatus('Auto capture paused.');
      return;
    }
    if (!state.live || !state.live.active || state.live.mode !== 'guided') return;
    if (state.live.ready_to_save) {
      setLiveStatus('All positions already completed. Click Save Profile.', 'ok');
      return;
    }

    const generation = ++state.generation;
    const id = state.live.session_id;
    state.autoRunning = true;
    state.autoAbort = false;
    const autoBtn = $('#btnAutoRecord');
    autoBtn.textContent = 'Pause Auto';
    autoBtn.className = 'btn btn-danger';
    ['btnRecordNote', 'btnRetryPrev', 'btnSkipPos'].forEach((id) => { $(`#${id}`).disabled = true; });

    try {
      while (generation === state.generation && state.autoRunning && !state.autoAbort && state.live && state.live.active && state.live.mode === 'guided' && !state.live.ready_to_save) {
        const waitSec = Math.max(1, Number($('#autoWaitSec').value || 5));
        const pos = state.live.positions[state.live.current_position - 1];
        const posDesc = pos ? `Pos #${pos.index} (S${pos.string} F${pos.fret} ${pos.note})` : `Pos #${state.live.current_position}`;
        setLiveStatus(`Auto: ${posDesc} — recording in ${waitSec}s...`);

        const ok = await runCountdown(waitSec, () => generation !== state.generation || !state.autoRunning || state.autoAbort);
        if (!ok || generation !== state.generation || state.live?.session_id !== id) break;

        const next = await recordSingleGuidedNote();
        if (generation !== state.generation) break;
        const t = next.last_take;
        if (next.ready_to_save) {
          setLiveStatus('All positions completed! Enter Profile Name and click Save Profile.', 'ok');
          break;
        }
        if (t && t.ok) {
          setLiveStatus(`Pos #${t.position} PASS (${t.detected_note}) → next: #${next.current_position}`, 'ok');
        } else {
          setLiveStatus(`Pos #${t?.position ?? ''} retry (${t?.error_label ?? 'error'}) → retrying same position`, 'err');
        }
      }
    } catch (err) {
      setLiveStatus(err.message, 'err');
    } finally {
      if (generation !== state.generation && state.autoRunning) return;
      stopAutoGuided();
      $('#countdownPill').classList.add('hidden');
      $('#countdownPill').classList.remove('rec');
      ['btnRecordNote', 'btnRetryPrev', 'btnSkipPos'].forEach((id) => { $(`#${id}`).disabled = false; });
    }
  });

  $('#btnRecordNote').addEventListener('click', async () => {
    if (state.autoRunning) return;
    $('#btnRecordNote').disabled = true;
    $('#btnAutoRecord').disabled = true;
    const waitSec = Math.max(1, Number($('#autoWaitSec').value || 5));
    try {
      setLiveStatus(`Recording in ${waitSec}s...`);
      const id = state.live?.session_id;
      const generation = ++state.generation;
      const aborted = () => generation !== state.generation || !id || state.live?.session_id !== id;
      if (!await runCountdown(waitSec, aborted) || aborted()) return;
      const next = await recordSingleGuidedNote();
      if (aborted()) return;
      const t = next.last_take;
      setLiveStatus(t && t.ok ? `Pos #${t.position} PASS (${t.detected_note}).` : `Pos #${t?.position ?? ''} retry needed: ${t?.error_label ?? ''}`, t && t.ok ? 'ok' : 'err');
    } catch (err) {
      setLiveStatus(err.message, 'err');
    } finally {
      $('#countdownPill').classList.add('hidden');
      $('#countdownPill').classList.remove('rec');
      $('#btnRecordNote').disabled = false;
      $('#btnAutoRecord').disabled = false;
    }
  });

  $('#btnRetryPrev').addEventListener('click', async () => {
    try {
      const next = await apiJson('/api/live/guided/retry-prev', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
      applyLiveState(next, { fromMutation: true });
      setLiveStatus(`Ready to retry position #${next.current_position}.`);
    } catch (err) {
      setLiveStatus(err.message, 'err');
    }
  });

  $('#btnSkipPos').addEventListener('click', async () => {
    try {
      const next = await apiJson('/api/live/guided/skip', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
      applyLiveState(next, { fromMutation: true });
      setLiveStatus(`Skipped to position #${next.current_position}.`);
    } catch (err) {
      setLiveStatus(err.message, 'err');
    }
  });

  // --- Classic Start / Stop ---
  $('#btnClassicStart').addEventListener('click', async () => {
    try {
      const next = await apiJson('/api/live/classic/start', { method: 'POST' });
      applyLiveState(next, { fromMutation: true });
      setLiveStatus('Recording Classic capture (up to 80s)... Play single notes across the fretboard.');
    } catch (err) {
      setLiveStatus(err.message, 'err');
    }
  });

  $('#btnClassicStop').addEventListener('click', async () => {
    if (state.classicStopping || !state.live?.classic?.recording) return;
    state.classicStopping = true;
    $('#btnClassicStop').disabled = true;
    try {
      const next = await apiJson('/api/live/classic/stop', { method: 'POST' });
      if (next?.session_id !== state.live?.session_id || next?.classic?.recording !== false) {
        throw new Error('Unable to confirm recording stopped.');
      }
      applyLiveState(next, { fromMutation: true });
      setLiveStatus('Recording stopped. Click Save Profile to analyze & save.', 'ok');
    } catch (err) {
      setLiveStatus(err.message, 'err');
      await refreshLiveStatus({ preserveStatus: true });
    } finally {
      state.classicStopping = false;
      $('#btnClassicStop').disabled = !(state.live?.active && state.live.mode === 'classic' && state.live.classic?.recording);
    }
  });

  // --- Save Live Session (Guided or Classic) ---
  async function saveLiveSession() {
    const name = $('#capName').value.trim();
    if (!name) {
      $('#captureParamsDetails').open = true;
      $('#capName').focus();
      setLiveStatus('Enter a profile name.', 'err');
      return;
    }
    const wasPaused = !!state.live?.pipedal_paused;
    $('#btnSaveLive').disabled = true;
    $('#btnSaveClassic').disabled = true;
    setLiveStatus(wasPaused ? 'Building profile & resuming PiPedal...' : 'Building profile...', '');
    try {
      const data = await apiJson('/api/live/session/save', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          name,
          role: $('#capRole').value,
          pickup: Number($('#capPickup').value),
          subdir: $('#capSubdir').value.trim(),
          reference: $('#capReference').checked,
        }),
      });
      const cap = data.capture || {};
      $('#capSavedPath').textContent = data.path;
      const metrics = [
        metricCard('Valid Notes', cap.valid_notes ?? '-'),
        metricCard('Unique MIDI', cap.unique_midi_notes ?? '-'),
        metricCard('Quality', cap.quality != null ? `${cap.quality}%` : '-'),
        metricCard('Band End', cap.band_end != null ? `${Math.round(cap.band_end)} Hz` : '-'),
      ];
      if (data.pipedal_was_paused || data.pipedal_resumed || data.resume_error) {
        const pipedalVal = data.resume_error
          ? (data.pipedal_resumed ? 'Resumed (Marker Error)' : 'Resume Failed')
          : (data.pipedal_resumed ? 'Resumed' : 'Unchanged');
        metrics.push(metricCard('PiPedal', pipedalVal, data.resume_error ? 'err' : 'ok'));
      }
      $('#capTelemetry').innerHTML = metrics.join('');
      $('#capLog').textContent = [data.stdout, data.stderr].filter(Boolean).join('\n') || '(no output)';
      $('#capResult').classList.remove('hidden');
      $('#captureParamsDetails').open = true;
      $('#alsaSettingsDetails').open = true;
      if (data.state) {
        applyLiveState(data.state, { fromMutation: true, preserveStatus: true });
      } else {
        await refreshLiveStatus({ preserveStatus: true });
      }
      if (data.resume_error) state.liveHostMessage = data.resume_error;
      setLiveStatus(`Saved ${data.path}`, 'ok');
      await loadProfiles().catch(() => {
        state.liveNetworkMessage = 'Unable to refresh the profile list.';
        renderLiveStatus();
      });
    } catch (err) {
      setLiveStatus(err.message, 'err');
      await refreshLiveStatus({ preserveStatus: true });
    } finally {
      const canSave = Boolean(state.live && state.live.active && state.live.ready_to_save);
      $('#btnSaveLive').disabled = !canSave;
      $('#btnSaveClassic').disabled = !canSave;
    }
  }

  $('#btnSaveLive').addEventListener('click', saveLiveSession);
  $('#btnSaveClassic').addEventListener('click', saveLiveSession);

  // ---------------- Offline WAV Upload ----------------
  function renderSelectedFiles() {
    const list = $('#wavFileList');
    if (!state.selectedFiles.length) { list.innerHTML = ''; return; }
    list.innerHTML = state.selectedFiles
      .map((f, i) => `<div class="file-chip"><span>#${i + 1} ${escapeHtml(f.name)}</span><span>${fmtBytes(f.size)}</span></div>`)
      .join('');
  }
  function setFiles(fileList) {
    const arr = Array.from(fileList || []).filter((f) => f.name.toLowerCase().endsWith('.wav'));
    state.selectedFiles = state.captureMode === 'classic' ? arr.slice(0, 1) : arr;
    renderSelectedFiles();
  }
  const dropzone = $('#wavDropzone');
  const wavInput = $('#wavInput');
  dropzone.addEventListener('click', () => wavInput.click());
  dropzone.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); wavInput.click(); } });
  wavInput.addEventListener('change', () => setFiles(wavInput.files));
  dropzone.addEventListener('dragover', (e) => { e.preventDefault(); dropzone.classList.add('dragover'); });
  dropzone.addEventListener('dragleave', () => dropzone.classList.remove('dragover'));
  dropzone.addEventListener('drop', (e) => { e.preventDefault(); dropzone.classList.remove('dragover'); setFiles(e.dataTransfer.files); });
  $('#btnClearWav').addEventListener('click', () => { state.selectedFiles = []; wavInput.value = ''; renderSelectedFiles(); });

  $('#btnRunCapture').addEventListener('click', async () => {
    const status = $('#capStatus');
    const name = $('#capName').value.trim();
    if (!name) { status.className = 'status-inline err'; status.textContent = 'Enter a profile name.'; return; }
    if (!state.selectedFiles.length) { status.className = 'status-inline err'; status.textContent = 'Choose a WAV file.'; return; }

    const fd = new FormData();
    fd.append('mode', state.captureMode);
    fd.append('name', name);
    fd.append('role', $('#capRole').value);
    fd.append('instrument', $('#capInstrument').value);
    fd.append('pickup', $('#capPickup').value);
    fd.append('noise', $('#capNoise').value);
    fd.append('channel', $('#capChannel').value);
    fd.append('subdir', $('#capSubdir').value.trim());
    fd.append('reference', $('#capReference').checked ? '1' : '0');
    state.selectedFiles.forEach((f) => fd.append('files', f, f.name));

    $('#btnRunCapture').disabled = true;
    status.className = 'status-inline';
    status.textContent = 'Capturing profile...';
    try {
      const data = await apiJson('/api/capture', { method: 'POST', body: fd });
      status.className = 'status-inline ok';
      status.textContent = 'Saved successfully.';
      const cap = data.capture || {};
      const st = data.audio_stats || {};
      $('#capSavedPath').textContent = data.path;
      $('#capTelemetry').innerHTML = [
        metricCard('Peak', st.peak_dbfs != null ? `${st.peak_dbfs} dBFS` : '-', st.peak_dbfs > -0.5 ? 'warn' : 'ok'),
        metricCard('Est. SNR', st.estimated_snr_db != null ? `${st.estimated_snr_db} dB` : '-'),
        metricCard('Valid Notes', cap.valid_notes ?? '-'),
        metricCard('Unique MIDI', cap.unique_midi_notes ?? '-'),
        metricCard('Quality', cap.quality != null ? `${cap.quality}%` : '-'),
        metricCard('Band End', cap.band_end != null ? `${Math.round(cap.band_end)} Hz` : '-'),
      ].join('');
      $('#capLog').textContent = [data.stdout, data.stderr].filter(Boolean).join('\n') || '(no output)';
      $('#capResult').classList.remove('hidden');
      await loadProfiles();
    } catch (err) {
      status.className = 'status-inline err';
      status.textContent = err.message;
    } finally {
      $('#btnRunCapture').disabled = false;
    }
  });

  // ---------------- Library Tab ----------------
  async function loadProfiles() {
    const data = await apiJson('/api/profiles');
    state.profiles = data.profiles || [];
    $('#libCount').textContent = String(state.profiles.length);
    renderLibraryTable();
    populateInspectSelectors();
  }

  function showLibBanner(msg, tone = 'ok') {
    const el = $('#libMessage');
    el.textContent = msg;
    el.className = `banner ${tone}`;
    el.classList.remove('hidden');
  }

  function renderLibraryTable() {
    const q = state.search.trim().toLowerCase();
    const filtered = state.profiles.filter((p) => {
      if (state.roleFilter !== 'ALL' && p.role !== state.roleFilter) return false;
      if (state.instFilter !== 'ALL') {
        const cm = p.capture_metadata;
        if (!cm || String(cm.instrument) !== state.instFilter) return false;
      }
      if (q) {
        const hay = [
          p.name, p.path, p.format, p.role,
          p.capture_metadata?.instrument_label,
          p.capture_metadata?.pickup_label,
          p.capture_metadata?.method_label,
        ].join(' ').toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    const tbody = $('#libTableBody');
    if (!filtered.length) {
      tbody.innerHTML = '<tr><td colspan="6" class="empty-state">No profiles match the current filter.</td></tr>';
      return;
    }

    tbody.innerHTML = filtered.map((p) => {
      const roleCls = p.role === 'Source' ? 'badge-source' : p.role === 'Target' ? 'badge-target' : 'badge-muted';
      const cm = p.capture_metadata;
      const badges = [`<span class="badge">${escapeHtml(p.format)}</span>`];
      if (cm) {
        badges.push(`<span class="badge">${escapeHtml(cm.instrument_label)}</span>`);
        if (cm.pickup > 0) badges.push(`<span class="badge">${escapeHtml(cm.pickup_label)}</span>`);
        badges.push(`<span class="badge badge-muted">${escapeHtml(cm.method_label)}</span>`);
        badges.push(`<span class="badge badge-muted">${Math.round(cm.rate / 100) / 10}kHz</span>`);
        if (cm.noise > 0) badges.push(`<span class="badge badge-warn">Noise ${cm.noise}dB</span>`);
      }
      const obsStr = p.observations != null ? `${p.observations} obs` : '-';
      const posStr = p.positions ? ` / ${p.positions} pos` : '';
      const binsStr = p.bins != null ? `${p.bins} bins` : '-';

      return `
        <tr>
          <td><span class="badge ${roleCls}">${escapeHtml(p.role)}</span></td>
          <td><div class="prof-name">${escapeHtml(p.name)}</div><div class="prof-path">${escapeHtml(p.path)}</div></td>
          <td><div class="badge-row">${badges.join('')}</div></td>
          <td class="mono-meta num">${escapeHtml(obsStr + posStr)}<br>${escapeHtml(binsStr)}</td>
          <td class="mono-meta num">${fmtBytes(p.size_bytes)}<br>${fmtDate(p.mtime)}</td>
          <td class="act">
            <div class="row-actions">
              <button type="button" class="btn btn-ghost btn-sm" title="Load into Inspect as Source" data-use-source="${escapeHtml(p.path)}">Inspect S</button>
              <button type="button" class="btn btn-ghost btn-sm" title="Load into Inspect as Target" data-use-target="${escapeHtml(p.path)}">Inspect T</button>
              <button type="button" class="btn btn-secondary btn-sm" data-edit-path="${escapeHtml(p.path)}" data-edit-name="${escapeHtml(p.name)}" data-edit-role="${escapeHtml(p.role)}">Edit</button>
            </div>
          </td>
        </tr>`;
    }).join('');

    $$('[data-use-source]').forEach((btn) => btn.addEventListener('click', () => { $('#insSource').value = btn.dataset.useSource; checkInspectSettings(); switchTab('inspect'); }));
    $$('[data-use-target]').forEach((btn) => btn.addEventListener('click', () => { $('#insTarget').value = btn.dataset.useTarget; checkInspectSettings(); switchTab('inspect'); }));
    $$('[data-edit-path]').forEach((btn) => btn.addEventListener('click', () => openEditModal(btn.dataset.editPath, btn.dataset.editName, btn.dataset.editRole)));
  }

  $('#libSearch').addEventListener('input', (e) => { state.search = e.target.value; renderLibraryTable(); });
  $$('#roleFilter .pill').forEach((btn) => btn.addEventListener('click', () => {
    state.roleFilter = btn.dataset.role;
    $$('#roleFilter .pill').forEach((b) => b.classList.toggle('active', b === btn));
    renderLibraryTable();
  }));
  $('#instFilter').addEventListener('change', (e) => { state.instFilter = e.target.value; renderLibraryTable(); });
  $('#btnRefreshLib').addEventListener('click', async () => {
    try { await loadProfiles(); showLibBanner(`Library refreshed (${state.profiles.length} profiles).`, 'ok'); }
    catch (err) { showLibBanner(err.message, 'err'); }
  });
  $('#btnPackLib').addEventListener('click', () => { window.location.href = '/api/library/pack'; });

  // ---------------- Modals ----------------
  function openModal(id) { $('#modalBackdrop').classList.remove('hidden'); $$('.modal').forEach((m) => m.classList.toggle('hidden', m.id !== id)); }
  function closeModals() { resetImport(); $('#modalBackdrop').classList.add('hidden'); $$('.modal').forEach((m) => m.classList.add('hidden')); }
  $$('[data-close]').forEach((b) => b.addEventListener('click', closeModals));
  $('#modalBackdrop').addEventListener('click', (e) => { if (e.target === $('#modalBackdrop')) closeModals(); });

  const importFiles = $('#importFiles'), importRole = $('#importRole');
  const importLog = $('#importResult'), importList = $('#importList'), importButton = $('#btnImport');
  let importPreview = false, importRequest = 0;

  function resetImport(clearFiles = true) {
    ++importRequest;
    if (clearFiles) {
      importFiles.value = '';
      importRole.value = 'Source';
    }
    importPreview = false;
    importList.replaceChildren();
    importList.classList.add('hidden');
    importLog.classList.add('hidden');
    importButton.textContent = 'Preview';
    importFiles.disabled = importRole.disabled = importButton.disabled = false;
  }

  function showImportPreview(result) {
    const counts = `Source ${result.source} · Target ${result.target} · Duplicates ${result.duplicates}`;
    importLog.textContent = result.items.length
      ? `${counts}\nUnsupported profiles ${result.unsupported} · Skipped ${result.skipped}`
      : `No compatible profiles found.\n${result.unsupported} unsupported profile file${result.unsupported === 1 ? '' : 's'}.\n${result.skipped} other file${result.skipped === 1 ? '' : 's'} skipped.`;
    importList.replaceChildren();
    const byName = new Intl.Collator('ja', { numeric: true, sensitivity: 'accent' });
    const fileName = item => item.name.slice(item.name.lastIndexOf('/') + 1);
    const items = [...result.items].sort((a, b) =>
      byName.compare(fileName(a), fileName(b)) ||
      byName.compare(a.path, b.path) || byName.compare(a.name, b.name));
    for (const item of items) {
      const label = document.createElement('label');
      label.className = 'merge-item';
      const check = document.createElement('input');
      check.type = 'checkbox';
      check.value = item.id;
      check.disabled = item.duplicate;
      const text = document.createElement('span');
      text.textContent = `${item.name} → ${item.path} (${item.format})${item.duplicate ? ' · Duplicate' : ''}`;
      label.append(check, text);
      importList.appendChild(label);
    }
    importList.classList.toggle('hidden', !result.items.length);
    importPreview = true;
    importButton.textContent = 'Import selected';
    importButton.disabled = true;
  }

  $('#btnOpenImport').addEventListener('click', () => { resetImport(); openModal('modalImport'); });
  importFiles.addEventListener('change', () => {
    resetImport(false);
  });
  importRole.addEventListener('change', () => resetImport(false));
  importList.addEventListener('change', () => {
    importButton.disabled = !importList.querySelector('input:checked');
  });

  importButton.addEventListener('click', async () => {
    const files = Array.from(importFiles.files);
    const zip = files.some(f => /\.zip$/i.test(f.name));
    let error = '';
    if (!files.length || files.some(f => !/\.(gtprofile|txt|zip)$/i.test(f.name))) error = 'Choose profile files or one ZIP archive.';
    else if (zip && files.length !== 1) error = 'Choose one ZIP archive at a time.';
    else if (files.length > 256) error = 'Select up to 256 files. For more profiles, use one ZIP archive.';
    else if (!zip && files.some(f => f.size > 64 * 1024 * 1024)) error = 'Each profile must be at most 64 MiB.';
    else if (files.reduce((sum, f) => sum + f.size, 0) > 128 * 1024 * 1024) error = 'Upload exceeds 128 MiB.';
    if (error) {
      importLog.textContent = error;
      importLog.className = 'modal-log err';
      return;
    }
    const request = ++importRequest;
    const fd = new FormData();
    for (const f of importFiles.files) fd.append('file', f, f.name);
    fd.append('role', importRole.value);
    if (importPreview) {
      fd.append('selected', JSON.stringify($$('#importList input:checked').map(cb => cb.value)));
      $$('#importList input').forEach(cb => { cb.disabled = true; });
    }
    importFiles.disabled = importRole.disabled = importButton.disabled = true;
    importLog.className = 'modal-log';
    importLog.textContent = importPreview ? 'Importing…' : 'Checking profiles…';
    try {
      const result = await apiJson('/api/profiles/import', { method: 'POST', body: fd });
      if (result.imported) {
        if (request === importRequest) {
          resetImport();
          importLog.textContent = `Imported ${result.imported} profile${result.imported === 1 ? '' : 's'}.`;
          importLog.className = 'modal-log ok';
        }
        await loadProfiles().catch(() => showLibBanner('Import complete. Refresh the library.', 'err'));
      } else if (request === importRequest) {
        showImportPreview(result);
      }
    } catch (err) {
      if (request !== importRequest) return;
      resetImport(false);
      importLog.className = 'modal-log err';
      importLog.textContent = err.message;
    } finally {
      if (request === importRequest) importFiles.disabled = importRole.disabled = false;
    }
  });

  $('#btnOpenMerge').addEventListener('click', () => {
    $('#mergeName').value = ''; $('#mergeSubdir').value = ''; $('#mergeResult').classList.add('hidden');
    $('#mergeProfileList').innerHTML = state.profiles
      .map((p) => `<label class="merge-item"><input type="checkbox" value="${escapeHtml(p.path)}"><span><strong>${escapeHtml(p.name)}</strong> <small class="muted">(${escapeHtml(p.format)} · ${escapeHtml(p.path)})</small></span></label>`)
      .join('') || '<div class="muted">No profiles available.</div>';
    openModal('modalMerge');
  });
  $('#btnSubmitMerge').addEventListener('click', async () => {
    const sources = $$('#mergeProfileList input:checked').map((cb) => cb.value);
    const outName = $('#mergeName').value.trim();
    const log = $('#mergeResult');
    if (sources.length < 2 || !outName) { log.textContent = 'Select at least two profiles and enter an output name.'; log.className = 'modal-log err'; return; }
    $('#btnSubmitMerge').disabled = true;
    try {
      const res = await apiJson('/api/profiles/merge', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mode: $('#mergeMode').value, sources, output_name: outName, role: $('#mergeRole').value, subdir: $('#mergeSubdir').value.trim() }),
      });
      log.textContent = `${res.message}\nSaved: ${res.path}`;
      log.className = 'modal-log ok';
      await loadProfiles();
    } catch (err) { log.textContent = err.message; log.className = 'modal-log err'; }
    finally { $('#btnSubmitMerge').disabled = false; }
  });

  $('#btnOpenUnpack').addEventListener('click', () => { $('#unpackZipInput').value = ''; $('#unpackSubdir').value = ''; $('#unpackResult').classList.add('hidden'); openModal('modalUnpack'); });
  $('#btnSubmitUnpack').addEventListener('click', async () => {
    const f = $('#unpackZipInput').files[0];
    const log = $('#unpackResult');
    if (!f) { log.textContent = 'Choose a backup ZIP.'; log.className = 'modal-log err'; return; }
    const fd = new FormData(); fd.append('file', f, f.name); fd.append('target_subdir', $('#unpackSubdir').value.trim());
    $('#btnSubmitUnpack').disabled = true;
    try {
      const res = await apiJson('/api/library/unpack', { method: 'POST', body: fd });
      log.textContent = `${res.message}\nRestored to: ${res.target_dir}`;
      log.className = 'modal-log ok';
      await loadProfiles();
    } catch (err) { log.textContent = err.message; log.className = 'modal-log err'; }
    finally { $('#btnSubmitUnpack').disabled = false; }
  });

  let editTarget = { path: '', name: '', role: '' };
  function openEditModal(path, name, role) {
    editTarget = { path, name, role };
    updateEditRefNote();
    $('#editCurrentPath').textContent = path;
    $('#editNameInput').value = name;
    const otherOpt = $('#editRoleOtherOpt');
    otherOpt.hidden = role !== 'Other';
    otherOpt.disabled = role !== 'Other';
    $('#editRoleSelect').value = (role === 'Source' || role === 'Target') ? role : 'Other';
    $('#editDeleteConfirm').classList.add('hidden');
    $('#editResult').classList.add('hidden');
    openModal('modalEdit');
    setTimeout(() => { $('#editNameInput').focus(); $('#editNameInput').select(); }, 20);
  }
  async function submitEdit() {
    const newName = $('#editNameInput').value.trim();
    const newRole = $('#editRoleSelect').value;
    const log = $('#editResult');
    if (!newName) { log.textContent = 'Enter a profile name.'; log.className = 'modal-log err'; return; }
    $('#btnSubmitEdit').disabled = true;
    $('#btnAskEditDelete').disabled = true;
    const origPath = editTarget.path;
    let curPath = origPath;
    let changed = false;
    try {
      if (newName !== editTarget.name) {
        const res = await apiJson('/api/profiles/rename', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ path: curPath, new_name: newName }),
        });
        curPath = res.path;
        if (!res.unchanged) changed = true;
      }
      if (newRole !== editTarget.role && (newRole === 'Source' || newRole === 'Target')) {
        const res = await apiJson('/api/profiles/move-role', {
          method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ path: curPath, role: newRole }),
        });
        curPath = res.path;
        if (!res.unchanged) changed = true;
      }
      const prevS = $('#insSource').value, prevT = $('#insTarget').value;
      await loadProfiles();
      if (prevS === origPath) $('#insSource').value = curPath;
      if (prevT === origPath) $('#insTarget').value = curPath;
      checkInspectSettings();
      closeModals();
      showLibBanner(changed ? `Updated: ${curPath}` : 'No changes.', 'ok');
    } catch (err) {
      if (curPath !== origPath) {
        editTarget.path = curPath;
        editTarget.name = newName;
        $('#editCurrentPath').textContent = curPath;
        await loadProfiles();
      }
      log.textContent = err.message;
      log.className = 'modal-log err';
    } finally {
      $('#btnSubmitEdit').disabled = false;
      $('#btnAskEditDelete').disabled = false;
    }
  }
  $('#btnSubmitEdit').addEventListener('click', submitEdit);
  $('#editNameInput').addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.isComposing && e.keyCode !== 229) {
      e.preventDefault();
      submitEdit();
    }
  });
  $('#btnAskEditDelete').addEventListener('click', () => {
    $('#editDeleteConfirm').classList.remove('hidden');
  });
  $('#btnCancelEditDelete').addEventListener('click', () => {
    $('#editDeleteConfirm').classList.add('hidden');
  });
  $('#btnConfirmEditDelete').addEventListener('click', async () => {
    const log = $('#editResult');
    $('#btnConfirmEditDelete').disabled = true;
    $('#btnSubmitEdit').disabled = true;
    try {
      const res = await apiJson('/api/profiles/delete', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ path: editTarget.path }),
      });
      await loadProfiles();
      closeModals();
      showLibBanner(`Deleted ${res.path}`, 'ok');
    } catch (err) {
      log.textContent = err.message;
      log.className = 'modal-log err';
    } finally {
      $('#btnConfirmEditDelete').disabled = false;
      $('#btnSubmitEdit').disabled = false;
    }
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && !$('#modalBackdrop').classList.contains('hidden')) {
      closeModals();
    }
  });

  // ---------------- Inspect Tab ----------------
  function populateInspectSelectors() {
    const sSel = $('#insSource'), tSel = $('#insTarget');
    const prevS = sSel.value, prevT = tSel.value;
    sSel.innerHTML = ''; tSel.innerHTML = '';
    state.profiles.forEach((p) => {
      const label = `[${p.role}] ${p.name} (${p.format})`;
      sSel.appendChild(new Option(label, p.path));
      tSel.appendChild(new Option(label, p.path));
    });
    if (prevS && state.profiles.some((p) => p.path === prevS)) sSel.value = prevS;
    else { const fs = state.profiles.find((p) => p.role === 'Source') || state.profiles[0]; if (fs) sSel.value = fs.path; }
    if (prevT && state.profiles.some((p) => p.path === prevT)) tSel.value = prevT;
    else { const ft = state.profiles.find((p) => p.role === 'Target') || state.profiles[1] || state.profiles[0]; if (ft) tSel.value = ft.path; }
    checkInspectSettings();
  }

  $('#insWeight').addEventListener('input', (e) => { $('#insWeightVal').textContent = `${e.target.value}%`; });
  $('#insMaxCorr').addEventListener('input', (e) => { $('#insMaxCorrVal').textContent = `${e.target.value} dB`; });
  $('#insRegFloor').addEventListener('input', (e) => { $('#insRegFloorVal').textContent = `${e.target.value} dB`; });
  $('#insAlgo').addEventListener('change', () => {
    const reference = $('#insAlgo').value === 'reference';
    $('#insRate').disabled = reference;
    if (reference) $('#insRate').value = '48000';
    const isReg = $('#insAlgo').value === 'regularized';
    $('#regFloorField').style.opacity = isReg ? '1' : '0.45';
    $('#insRegFloor').disabled = !isReg;
  });
  $('#insAlgo').dispatchEvent(new Event('change'));
  $('#btnSwapPair').addEventListener('click', () => { const s = $('#insSource').value; $('#insSource').value = $('#insTarget').value; $('#insTarget').value = s; checkInspectSettings(); });

  function renderResponseGraph(curve) {
    const wrap = $('#responseGraphWrap');
    if (!curve || !curve.length) {
      wrap.innerHTML = '<div class="empty-state">No frequency response curve available (Gain Safety rejected).</div>';
      return;
    }
    const W = 760, H = 290, padL = 44, padR = 16, padT = 16, padB = 28;
    const plotW = W - padL - padR, plotH = H - padT - padB;
    const fMin = 20, fMax = 20000, dbMin = -36, dbMax = 24;
    const xOf = (hz) => padL + (Math.log10(Math.max(fMin, Math.min(fMax, hz)) / fMin) / Math.log10(fMax / fMin)) * plotW;
    const yOf = (db) => padT + ((dbMax - Math.max(dbMin, Math.min(dbMax, db))) / (dbMax - dbMin)) * plotH;
    const gridFreqs = [20, 50, 100, 200, 500, 1000, 2000, 5000, 10000, 20000];
    const gridDbs = [-36, -24, -12, 0, 12, 24];
    const pts = curve.map((p) => [xOf(p.hz), yOf(p.db)]);
    const poly = pts.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(' ');
    const yZero = yOf(0).toFixed(1);
    const areaPath = `M ${pts[0][0].toFixed(1)} ${yZero} ` + pts.map(([x, y]) => `L ${x.toFixed(1)} ${y.toFixed(1)}`).join(' ') + ` L ${pts[pts.length - 1][0].toFixed(1)} ${yZero} Z`;

    const svg = [
      `<svg id="respSvg" viewBox="0 0 ${W} ${H}" xmlns="http://www.w3.org/2000/svg">`,
      `<rect x="${padL}" y="${padT}" width="${plotW}" height="${plotH}" fill="var(--bg)" stroke="var(--border)"/>`,
    ];
    gridDbs.forEach((db) => {
      const y = yOf(db).toFixed(1);
      const zero = db === 0;
      svg.push(`<line x1="${padL}" y1="${y}" x2="${padL + plotW}" y2="${y}" stroke="${zero ? 'var(--marker)' : 'var(--border)'}" stroke-width="${zero ? 1.3 : 1}"/>`);
      svg.push(`<text x="${padL - 6}" y="${Number(y) + 3.5}" text-anchor="end" fill="var(--text-muted)" font-size="10" font-family="ui-monospace,monospace">${db > 0 ? `+${db}` : db}</text>`);
    });
    gridFreqs.forEach((f) => {
      const x = xOf(f).toFixed(1);
      svg.push(`<line x1="${x}" y1="${padT}" x2="${x}" y2="${padT + plotH}" stroke="var(--border)" stroke-width="1"/>`);
      svg.push(`<text x="${x}" y="${H - 8}" text-anchor="middle" fill="var(--text-muted)" font-size="10" font-family="ui-monospace,monospace">${f >= 1000 ? `${f / 1000}k` : f}</text>`);
    });
    svg.push(`<path d="${areaPath}" fill="var(--accent-dim)"/>`);
    svg.push(`<polyline points="${poly}" fill="none" stroke="var(--accent-hover)" stroke-width="2" stroke-linejoin="round"/>`);
    svg.push(`<line id="crossX" x1="${padL}" y1="${padT}" x2="${padL}" y2="${padT + plotH}" stroke="var(--accent)" stroke-dasharray="3,3" visibility="hidden"/>`);
    svg.push(`<circle id="crossDot" cx="${padL}" cy="${yZero}" r="4" fill="var(--accent-hover)" stroke="var(--bg)" stroke-width="1.5" visibility="hidden"/>`);
    svg.push('</svg>');
    wrap.innerHTML = svg.join('');

    const svgEl = $('#respSvg'), crossX = $('#crossX'), crossDot = $('#crossDot'), hoverTxt = $('#graphHover');
    svgEl.addEventListener('pointermove', (e) => {
      const rect = svgEl.getBoundingClientRect();
      const sx = ((e.clientX - rect.left) / rect.width) * W;
      if (sx < padL || sx > padL + plotW) return;
      const idx = Math.max(0, Math.min(curve.length - 1, Math.round(((sx - padL) / plotW) * (curve.length - 1))));
      const pt = curve[idx];
      const cx = xOf(pt.hz).toFixed(1), cy = yOf(pt.db).toFixed(1);
      crossX.setAttribute('x1', cx); crossX.setAttribute('x2', cx); crossX.setAttribute('visibility', 'visible');
      crossDot.setAttribute('cx', cx); crossDot.setAttribute('cy', cy); crossDot.setAttribute('visibility', 'visible');
      hoverTxt.textContent = `${pt.hz >= 1000 ? `${(pt.hz / 1000).toFixed(2)} kHz` : `${pt.hz.toFixed(1)} Hz`}  →  ${pt.db >= 0 ? '+' : ''}${pt.db.toFixed(2)} dB`;
    });
    svgEl.addEventListener('pointerleave', () => {
      crossX.setAttribute('visibility', 'hidden'); crossDot.setAttribute('visibility', 'hidden');
      hoverTxt.textContent = 'Move pointer over graph for dB readout';
    });
  }

  function renderQuality(quality) {
    const sec = $('#qualitySection'), grid = $('#qualityGrid');
    const cards = [];
    [['Source', quality?.source], ['Target', quality?.target]].forEach(([label, q]) => {
      if (!q) return;
      const cells = q.positions.map((pos) => {
        const pct = Math.round(pos.measured_coverage_100_8000 * 100);
        const bg = pct >= 80 ? 'var(--ok-dim)' : pct >= 55 ? 'var(--warn-dim)' : 'var(--err-dim)';
        return `<div class="q-cell ${pos.recommended ? 'rec' : ''}" style="background:${bg}" title="Pos #${pos.position} S${pos.string}F${pos.fret} (${pos.note}): ${pct}% cov, ${pos.observations} obs">${pos.note}<br>${pct}%</div>`;
      }).join('');
      cards.push(`
        <div class="quality-card">
          <div class="quality-card-head"><span>${label} Positional Quality</span><span class="mono-meta">Rec retake: ${q.recommended_position ? `#${q.recommended_position}` : 'None'}</span></div>
          <div class="mono-meta">Avg cov: ${(q.avg_coverage_100_8000 * 100).toFixed(1)}% · Min: ${(q.min_coverage_100_8000 * 100).toFixed(1)}% · Obs: ${q.total_observations}</div>
          <div class="q-matrix">${cells}</div>
        </div>`);
    });
    if (cards.length) { grid.innerHTML = cards.join(''); sec.classList.remove('hidden'); }
    else sec.classList.add('hidden');
  }

  const exportIR = $('#btnExportIR');
  let inspection = null;

  function inspectSettings() {
    return JSON.stringify({
      source: $('#insSource').value, target: $('#insTarget').value,
      algorithm: $('#insAlgo').value, rate: Number($('#insRate').value),
      profile_gain: $('#insProfileGain').checked, mix_mode: $('#insMixMode').value,
      weight: Number($('#insWeight').value), max_correction: Number($('#insMaxCorr').value),
      confidence: $('#insConfidence').checked, equal_positions: $('#insEqualPos').checked,
      regularization_floor: Number($('#insRegFloor').value), gain_safety: $('#insSafety').value,
    });
  }

  function checkInspectSettings() {
    if (inspection && inspection.body !== inspectSettings()) {
      inspection = null;
      exportIR.disabled = true;
      $('#insStatus').className = 'status-inline';
      $('#insStatus').textContent = 'Settings changed. Generate again to export.';
    }
  }

  for (const event of ['input', 'change']) {
    $('.inspect-controls').addEventListener(event, checkInspectSettings);
  }

  exportIR.addEventListener('click', (event) => {
    checkInspectSettings();
    if (!inspection?.file || event.detail > 1) return;
    const file = inspection.file;
    const bytes = Uint8Array.from(atob(file.wav_base64), c => c.charCodeAt(0));
    const link = document.createElement('a');
    link.download = file.filename;
    link.href = URL.createObjectURL(new Blob([bytes], { type: file.mime_type }));
    document.body.appendChild(link);
    try { link.click(); }
    finally {
      link.remove();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
    }
  });

  function inspectGainSafetyCard(ir) {
    if (ir.gain_safety_policy === 'raw') {
      return metricCard('Gain Safety', 'RAW (Unchecked)', 'warn');
    }
    const trim = ir.safety_trim_db ?? 0;
    if (trim < 0) {
      const amount = trim > -0.01 ? String(trim) : trim.toFixed(2);
      return metricCard('Gain Safety', `Trim ${amount} dB`, 'warn');
    }
    return metricCard('Gain Safety', 'PASS (0 dB)', 'ok');
  }

  $('#btnRunInspect').addEventListener('click', async () => {
    const run = $('#btnRunInspect');
    if (run.disabled) return;
    inspection = null;
    exportIR.disabled = true;
    const status = $('#insStatus'), notice = $('#insNotice');
    notice.classList.add('hidden');
    if (!$('#insSource').value || !$('#insTarget').value) { status.className = 'status-inline err'; status.textContent = 'Select a Source and a Target profile.'; return; }
    const request = { body: inspectSettings() };
    inspection = request;
    run.disabled = true; status.className = 'status-inline'; status.textContent = 'Generating IR...';
    try {
      const data = await apiJson('/api/inspect', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: request.body,
      });
      checkInspectSettings();
      if (inspection !== request) return;
      const ir = data.ir || {};
      if (ir.gain_safety_rejected) {
        renderResponseGraph([]);
        $('#insTelemetry').innerHTML = [metricCard('Gain Safety', 'REJECTED', 'err'), metricCard('Policy', ir.gain_safety_policy || 'reject')].join('');
        notice.textContent = ir.reject_reason || 'IR rejected by Gain Safety.';
        notice.className = 'banner err'; notice.classList.remove('hidden');
      } else {
        renderResponseGraph(data.curve);
        $('#insTelemetry').innerHTML = [
          metricCard('IR Length', `${ir.taps ?? '-'} taps`),
          metricCard('L1 Norm', ir.l1_norm != null ? ir.l1_norm.toFixed(4) : '-'),
          metricCard('Peak Tap', ir.peak_tap != null ? ir.peak_tap.toFixed(4) : '-'),
          metricCard('Trunc Error', ir.max_truncation_error_db != null ? `${ir.max_truncation_error_db.toFixed(2)} dB` : '-'),
          inspectGainSafetyCard(ir),
        ].join('');
        if (ir.max_correction_note) { notice.textContent = ir.max_correction_note; notice.className = 'banner warn'; notice.classList.remove('hidden'); }
      }
      renderQuality(data.quality);
      if (!ir.gain_safety_rejected && data.export?.wav_base64) {
        request.file = data.export;
        exportIR.disabled = false;
      }
      status.className = ir.gain_safety_rejected ? 'status-inline err' : 'status-inline ok';
      status.textContent = ir.gain_safety_rejected ? 'IR rejected.' : 'Updated.';
    } catch (err) {
      if (inspection !== request) return;
      inspection = null;
      status.className = 'status-inline err'; status.textContent = err.message;
    } finally { run.disabled = false; }
  });

  // ---------------- Boot ----------------
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      maybeRefreshLiveStatus();
    }
  });

  (async () => {
    try {
      await loadMeta();
      await loadAlsaDevices(false);
      await Promise.all([loadProfiles(), refreshLiveStatus()]);
    } catch (err) {
      showLibBanner(`Initialization error: ${err.message}`, 'err');
    }
  })();
})();

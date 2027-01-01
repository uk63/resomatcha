// Focused state restoration test with a minimal DOM. Run with node tests/studio_ui.cjs.
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const source = fs.readFileSync(__dirname+'/../studio/static/app.js','utf8');
const html = fs.readFileSync(__dirname+'/../studio/static/index.html','utf8');
const closeButtons = html.match(/<button [^>]*class="btn-icon" data-close[^>]*>.*?<\/button>/g);
assert.equal(closeButtons.length, 4);
assert.equal(new Set(closeButtons).size, 1);
assert.match(closeButtons[0], /aria-label="Close"/);
const channels = html.match(/<select id="alsaChannels">([\s\S]*?)<\/select>/)[1];
assert.deepEqual(channels.match(/value="\d+" selected/g), ['value="2" selected']);
// Initial HTML must hide PiPedal badge (no flash on standalone) and use generic labels.
assert.match(html, /class="badge badge-muted hidden" id="pipedalBadge"[^>]*><\/span>/);
assert.doesNotMatch(html, /pipedald:/);
assert.match(html, /id="btnCancelSession"[^>]*>Cancel<\/button>/);
assert.match(html, /id="editRefNote">[^<]*saved presets or projects/);
assert.doesNotMatch(html, /id="editRefNote">[^<]*PiPedal/);
const elements = {};
function element(id) {
  assert.ok(html.includes('id="'+id+'"'), id);
  return elements[id] ??= {
    value:'', options:[], style:{}, className:'', textContent:'', title:'',
    classList:{
      set:new Set(),
      toggle(c, force){ if (force===undefined) { if (this.set.has(c)) this.set.delete(c); else this.set.add(c); } else if (force) this.set.add(c); else this.set.delete(c); },
      add(c){ this.set.add(c); },
      remove(c){ this.set.delete(c); },
      contains(c){ return this.set.has(c); }
    },
    dataset:{},
    appendChild(x){this.options.push(x)}, add(x){this.options.push(x)}
  };
}
const noop=()=>{};
const ctx={state:{live:null,generation:0,statusSeq:0,statusRefreshPromise:null,pipedalKnownIntegrated:false,meta:{}},document:{getElementById:element}, $:s=>element(s.slice(1)), $$:()=>[],
  Option:class {constructor(label,value){this.value=value}},
  currentInstrument:()=>({id:Number(element('capInstrument').value),position_count:45}),
  fmtClock:s=>`00:0${Math.floor(s||0)}`, renderClassicStats:noop,
  renderLastTake:noop,renderFretboard:noop,syncClassicTimer:noop,updateCollapsibleSummaries:noop};
for (const name of ['standaloneReady','renderLiveStatus','setLiveStatus','updateEditRefNote','renderPiPedalBadge','shouldAutoRefreshLiveStatus','maybeRefreshLiveStatus','refreshLiveStatus','applyLiveState','populateDiChannels','syncAlsaDeviceCustomUI','updateCaptureConstraints']) {
  const start=source.indexOf('  function '+name+'(') !== -1 ? source.indexOf('  function '+name+'(') : source.indexOf('  async function '+name+'(');
  assert.ok(start>=0, name);
  vm.runInNewContext(source.slice(start,source.indexOf('\n  }',start)+4),ctx);
}
const live={session_id:'session', active:true, instrument:8, name:'Bass', pickup:3, role:'Target',
  subdir:'Live',noise:18, mode:'guided',positions:[],position_count:45,current_position:1,
  completed_count:0,note_duration_s:2,pipedal_integration:true,pipedal_state:'paused',pipedal_paused:true,
  alsa:{device:'hw:8,0',format:'S32_LE',rate:48000,alsa_channels:4,di_channel:3}};
ctx.applyLiveState({active:false,pipedal_integration:false,pipedal_state:'unavailable',defaults:{alsa_channels:8,di_channel:5,rate:48000,format:'S32_LE'}});
assert.equal(element('alsaChannels').value, '8');
assert.equal(element('alsaDiChannel').value, '5');
assert.match(element('pipedalBadge').className, /\bhidden\b/);
assert.equal(element('pipedalBadge').textContent, '');
assert.doesNotMatch(element('editRefNote').textContent, /PiPedal/);

// Verify all PiPedal badge states, colors, and cancel/edit wording.
for (const [ppState, integrated, wantText, wantCls, wantHidden] of [
  ['unavailable', false, '', 'badge badge-muted hidden', true],
  ['active', true, 'PiPedal: Active', 'badge badge-target', false],
  ['inactive', true, 'PiPedal: Stopped', 'badge badge-muted', false],
  ['paused', true, 'PiPedal: Paused', 'badge badge-warn', false],
  ['unknown', true, 'PiPedal: Unknown', 'badge badge-warn', false],
  ['resume_failed', true, 'PiPedal: Resume Failed', 'badge badge-err', false],
  ['recovery_error', true, 'PiPedal: Recovery Error', 'badge badge-err', false],
  ['recovery_error', false, 'PiPedal: Recovery Error', 'badge badge-err', false],
]) {
  ctx.applyLiveState({
    active: ppState === 'paused',
    mode: 'guided',
    status: ppState === 'paused' ? 'ready' : 'idle',
    session_id: ppState === 'paused' ? 's-paused' : undefined,
    positions: [],
    position_count: 36,
    current_position: 1,
    completed_count: 0,
    alsa: {device:'hw:0,0',format:'S32_LE',rate:48000,alsa_channels:2,di_channel:1},
    pipedal_integration: integrated,
    pipedal_state: ppState,
    pipedal_paused: ppState === 'paused',
    pipedal_error: ['unknown','resume_failed','recovery_error'].includes(ppState) ? `err:${ppState}` : null,
  });
  assert.equal(element('pipedalBadge').textContent, wantText, ppState);
  assert.equal(element('pipedalBadge').className, wantCls, ppState);
  assert.equal(element('pipedalBadge').className.includes('hidden'), wantHidden, ppState);
  assert.equal(element('editRefNote').textContent.includes('PiPedal'), integrated, ppState);
  if (ppState === 'paused') {
    assert.equal(element('btnCancelSession').textContent, 'Cancel & Resume PiPedal');
  }
}
// Returning to active after error clears stale error status text.
ctx.applyLiveState({active:false,pipedal_integration:true,pipedal_state:'active'});
assert.equal(element('pipedalBadge').textContent, 'PiPedal: Active');
assert.equal(element('liveStatus').textContent, '');

// Active session with originally-stopped PiPedal (or standalone) uses plain "Cancel".
ctx.applyLiveState({
  active:true, session_id:'s-stopped', mode:'classic', status:'ready',
  instrument:0, name:'G', pickup:1, role:'Source', subdir:'', noise:0, reference:false, note_duration_s:3,
  pipedal_integration:true, pipedal_state:'inactive', pipedal_paused:false,
  alsa:{device:'hw:0,0',format:'S32_LE',rate:48000,alsa_channels:2,di_channel:1},
});
assert.equal(element('btnCancelSession').textContent, 'Cancel');
assert.equal(element('pipedalBadge').textContent, 'PiPedal: Stopped');

ctx.applyLiveState(live);
assert.equal(element('btnCancelSession').textContent, 'Cancel & Resume PiPedal');
for (const [key,val] of Object.entries({capInstrument:8,capName:'Bass',capPickup:3,capRole:'Target',
  capSubdir:'Live',capNoise:18,alsaDeviceCustom:'hw:8,0',alsaChannels:4,alsaDiChannel:3,alsaNoteDur:2}))
  assert.equal(element(key).value,String(val),key);
element('capName').value='edited';
ctx.applyLiveState(live);
assert.equal(element('capName').value,'edited');
ctx.state.captureMode='classic';
element('capInstrument').value='0';
element('capNoise').value='0';
for(const rate of ['44100','48000']){
  element('alsaRate').value=rate;
  ctx.updateCaptureConstraints();
  assert.equal(element('capReference').disabled, rate==='44100');
}
console.log('Studio UI state and reference rate PASS');

// API failure when previously integrated MUST switch badge to Unknown (not keep stale Active),
// out-of-order status responses MUST NOT overwrite newer state, and operation messages MUST NOT
// be clobbered by refreshLiveStatus({ preserveStatus: true }).
assert.doesNotMatch(source, /apiJson\(['"]\/api\/live\/status['"]\)\.catch\(\(\)\s*=>\s*state\.live\)/);
(async () => {
  const localEls = {};
  const localEl = id => localEls[id] ??= {
    value:'', options:[], style:{}, className:'', textContent:'', title:'',
    classList:{
      set:new Set(),
      toggle(c, force){ if (force===undefined) { if (this.set.has(c)) this.set.delete(c); else this.set.add(c); } else if (force) this.set.add(c); else this.set.delete(c); },
      add(c){ this.set.add(c); },
      remove(c){ this.set.delete(c); },
      contains(c){ return this.set.has(c); }
    },
    dataset:{}, appendChild(){}, add(){}
  };
  localEl('countdownPill').classList.add('hidden');
  const statusCtx = {
    state:{live:null,generation:0,statusSeq:0,statusRefreshPromise:null,pipedalKnownIntegrated:false,meta:{}},
    document:{getElementById:localEl}, $:s=>localEl(s.slice(1)), $$:()=>[],
    Option:class {constructor(label,value){this.value=value}},
    currentInstrument:()=>({id:0,position_count:36}),
    fmtClock:()=>'00:00', renderClassicStats:noop, renderLastTake:noop,
    renderFretboard:noop, syncClassicTimer:noop, updateCollapsibleSummaries:noop,
  };
  for (const name of ['standaloneReady','renderLiveStatus','setLiveStatus','updateEditRefNote','renderPiPedalBadge','shouldAutoRefreshLiveStatus','maybeRefreshLiveStatus','refreshLiveStatus','applyLiveState','populateDiChannels','syncAlsaDeviceCustomUI','updateCaptureConstraints']) {
    const start=source.indexOf('  function '+name+'(') !== -1 ? source.indexOf('  function '+name+'(') : source.indexOf('  async function '+name+'(');
    vm.runInNewContext(source.slice(start,source.indexOf('\n  }',start)+4),statusCtx);
  }
  statusCtx.applyLiveState({active:false,pipedal_integration:true,pipedal_state:'active'});
  let resolvers = [];
  statusCtx.apiJson = () => new Promise((res, rej) => resolvers.push({res, rej}));
  const pSlow = statusCtx.refreshLiveStatus();
  const pFast = statusCtx.refreshLiveStatus();
  resolvers[1].res({active:false,pipedal_integration:true,pipedal_state:'inactive'});
  await pFast;
  assert.equal(localEl('pipedalBadge').textContent, 'PiPedal: Stopped');
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await pSlow;
  assert.equal(localEl('pipedalBadge').textContent, 'PiPedal: Stopped', 'stale response overwrote newer status');

  // Network failure while integrated -> badge Unknown + host error; reconnect clears host error.
  resolvers = [];
  const pFail = statusCtx.refreshLiveStatus();
  resolvers[0].rej(new Error('network error'));
  await pFail;
  assert.equal(localEl('pipedalBadge').textContent, 'PiPedal: Unknown');
  assert.equal(localEl('pipedalBadge').className, 'badge badge-warn');
  assert.match(localEl('liveStatus').textContent, /Unable to reach Studio/);
  assert.equal(Boolean(statusCtx.state.liveNetworkMessage), true);

  // Level check success message MUST survive refreshLiveStatus({ preserveStatus: true }) even right after prior error.
  statusCtx.setLiveStatus('Level check complete.', 'ok');
  resolvers = [];
  const pLvlOk = statusCtx.refreshLiveStatus({ preserveStatus: true });
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await pLvlOk;
  assert.equal(localEl('pipedalBadge').textContent, 'PiPedal: Active');
  assert.equal(localEl('liveStatus').textContent, 'Level check complete.');
  assert.equal(statusCtx.state.liveOperationTone, 'ok');

  // Clipping warning MUST survive refreshLiveStatus({ preserveStatus: true }).
  statusCtx.setLiveStatus('Input clipping detected — lower input gain / output level.', 'err');
  resolvers = [];
  const pClip = statusCtx.refreshLiveStatus({ preserveStatus: true });
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await pClip;
  assert.equal(localEl('liveStatus').textContent, 'Input clipping detected — lower input gain / output level.');

  // Operation failure + distinct PiPedal resume_failed -> BOTH messages shown.
  statusCtx.setLiveStatus('arecord failed: device busy', 'err');
  resolvers = [];
  const pDual = statusCtx.refreshLiveStatus({ preserveStatus: true });
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'resume_failed',resume_error:'Failed to restart PiPedal.'});
  await pDual;
  assert.match(localEl('liveStatus').textContent, /arecord failed: device busy/);
  assert.match(localEl('liveStatus').textContent, /Failed to restart PiPedal\./);
  assert.equal(localEl('pipedalBadge').textContent, 'PiPedal: Resume Failed');

  resolvers = [];
  const back = statusCtx.refreshLiveStatus();
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await back;
  assert.equal(localEl('liveStatus').textContent, 'arecord failed: device busy');

  // Separate host error returned twice -> NOT duplicated.
  statusCtx.setLiveStatus('Level check complete.', 'ok');
  resolvers = [];
  const pNoDup = statusCtx.refreshLiveStatus({ preserveStatus: true });
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'resume_failed',resume_error:'Failed to restart PiPedal.'});
  await pNoDup;
  assert.equal(localEl('liveStatus').textContent, 'Level check complete. · Failed to restart PiPedal.');

  // Operation failure matching exact host error becomes host-sourced so recovery clears it cleanly.
  statusCtx.setLiveStatus('Unable to determine PiPedal status.', 'err');
  resolvers = [];
  const pHostMatch = statusCtx.refreshLiveStatus({ preserveStatus: true });
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'unknown',pipedal_error:'Unable to determine PiPedal status.'});
  await pHostMatch;
  assert.equal(statusCtx.state.liveHostMessage, 'Unable to determine PiPedal status.');
  resolvers = [];
  const pRecovered = statusCtx.refreshLiveStatus();
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await pRecovered;
  assert.equal(localEl('liveStatus').textContent, '');
  assert.equal(statusCtx.state.liveHostMessage, '');

  // Network failure in standalone mode hides PiPedal badge but still reports communication error.
  statusCtx.applyLiveState({active:false,pipedal_integration:false,pipedal_state:'unavailable'});
  resolvers = [];
  const pStandaloneNet = statusCtx.refreshLiveStatus();
  resolvers[0].rej(new Error('offline'));
  await pStandaloneNet;
  assert.match(localEl('pipedalBadge').className, /\bhidden\b/);
  assert.equal(localEl('liveStatus').textContent, 'Unable to reach Studio.');
  resolvers = [];
  const pStandaloneBack = statusCtx.refreshLiveStatus();
  resolvers[0].res({active:false,pipedal_integration:false,pipedal_state:'unavailable',pipedal_active:false,pipedal_paused:false,recovery_pending:false});
  await pStandaloneBack;
  assert.equal(localEl('liveStatus').textContent, '');

  // Passive maybeRefreshLiveStatus coalesces concurrent calls and pauses during recording/countdown.
  resolvers = [];
  const c1 = statusCtx.maybeRefreshLiveStatus();
  const c2 = statusCtx.maybeRefreshLiveStatus();
  assert.equal(resolvers.length, 1, 'concurrent passive refreshes were not coalesced');
  resolvers[0].res({active:false,pipedal_integration:true,pipedal_state:'active'});
  await Promise.all([c1, c2]);

  localEl('countdownPill').classList.remove('hidden');
  resolvers = [];
  await statusCtx.maybeRefreshLiveStatus();
  assert.equal(resolvers.length, 0, 'passive refresh ran during active countdown');
  localEl('countdownPill').classList.add('hidden');

  statusCtx.applyLiveState({
    active:true, session_id:'s-rec', mode:'classic', status:'recording',
    instrument:0, name:'G', pickup:1, role:'Source', subdir:'', noise:0, reference:false, note_duration_s:3,
    pipedal_integration:true, pipedal_state:'paused', pipedal_paused:true,
    alsa:{device:'hw:0,0',format:'S32_LE',rate:48000,alsa_channels:2,di_channel:1},
    classic:{recording:true,elapsed_s:2,has_take:false}
  });
  resolvers = [];
  await statusCtx.maybeRefreshLiveStatus();
  assert.equal(resolvers.length, 0, 'passive refresh ran during active classic recording');
  console.log('Studio PiPedal states, message preservation, coalescing, and API failure UI PASS');
})().catch(error => { console.error(error); process.exitCode = 1; });

// Full-script test for tab-switch/visibilitychange refresh, ALSA input preservation,
// pre-start refresh before confirm, and Classic Stop failure handling.
(async () => {
  const nodes = new Map();
  const tabBtns = ['capture', 'library', 'inspect'].map(tab => ({
    dataset: { tab },
    classList: { set: new Set(tab === 'capture' ? ['active'] : []), toggle(c, f) { if (f) this.set.add(c); else this.set.delete(c); } },
    setAttribute() {},
    addEventListener(type, fn) { this[type] = fn; },
  }));
  function el(sel) {
    if (!nodes.has(sel)) nodes.set(sel, {
      value: '', checked: false, disabled: false, open: false, textContent: '', title: '', innerHTML: '',
      dataset: {}, style: {}, options: [], className: '',
      classList: {
        set: new Set(sel === '#countdownPill' ? ['hidden'] : []),
        add(c) { this.set.add(c); },
        remove(c) { this.set.delete(c); },
        toggle(c, f) { if (f === undefined) { if (this.set.has(c)) this.set.delete(c); else this.set.add(c); } else if (f) this.set.add(c); else this.set.delete(c); },
        contains(c) { return this.set.has(c); }
      },
      appendChild(o) { this.options.push(o); },
      add(o) { this.options.push(o); },
      contains() { return false; },
      getBoundingClientRect() { return { left: 0, right: 100 }; },
      focus() {}, select() {},
      dispatchEvent(ev) { if (this[ev.type]) this[ev.type](ev); },
      addEventListener(type, fn) { this[type] = fn; },
    });
    return nodes.get(sel);
  }
  const docListeners = {};
  const doc = {
    visibilityState: 'visible',
    querySelector: el,
    getElementById: id => el('#' + id),
    querySelectorAll: sel => sel === '.tab' ? tabBtns : [],
    addEventListener(type, fn) { docListeners[type] = fn; },
  };
  let statusCalls = 0;
  let confirmCalls = 0;
  let liveStatusPayload = {
    active: false, status: 'idle', pipedal_integration: true, pipedal_state: 'active', pipedal_active: true,
    pipedal_paused: false, recovery_pending: false,
    defaults: { device: 'hw:0,0', rate: 48000, format: 'S32_LE', alsa_channels: 2, di_channel: 1, note_duration_s: 3 },
  };
  let integrated = true;
  const standalone = {
    ...liveStatusPayload, pipedal_integration:false, pipedal_state:'unavailable',
    pipedal_active:false, pipedal_paused:false, recovery_pending:false,
    pipedal_error:null, recovery_error:null, resume_error:null,
  };
  let classicStopFails = false;
  let statusFails = false;
  let levelFails = false;
  let starts = 0, stops = 0, approve = true, response, lostStop = false;
  const idle = liveStatusPayload;
  const hostFailure = { ...idle, pipedal_state:'resume_failed', pipedal_active:false, resume_error:'Failed to restart PiPedal.' };
  const boot = () => vm.runInNewContext(source, {
    Event,
    document: doc,
    window: { confirm: () => { confirmCalls++; return approve; }, location: { href: '' } },
    Option: class { constructor(label, value) { this.label = label; this.value = value; } },
    setTimeout(fn) { return 0; },
    setInterval() { return 1; },
    clearInterval() {},
    async fetch(url, opts = {}) {
      if (url === '/api/meta') return { ok: true, json: async () => ({ version: '1.0.0', library_dir: '/lib', instruments: [{ id: 0, label: 'Guitar', strings: 6, frets: 8, position_count: 36, start_hz: 82, open_notes: ['E2','A2','D3','G3','B3','E4'], positions: [] }], pickups: [{ id: 0, label: 'Bridge' }], pipedal_integration: integrated }) };
      if (url === '/api/live/devices') return { ok: true, json: async () => ({ default: 'hw:0,0', devices: [{ id: 'hw:0,0', label: 'hw:0,0' }] }) };
      if (url === '/api/profiles') return { ok: true, json: async () => ({ profiles: [] }) };
      if (url === '/api/live/status') {
        statusCalls++;
        if (response) return response();
        if (statusFails) throw new Error('offline');
        return { ok: true, json: async () => liveStatusPayload };
      }
      if (url === '/api/live/session/start') {
        starts++;
        const body = JSON.parse(opts.body);
        liveStatusPayload = {
          active: true, session_id: 's1', mode: 'classic', status: 'ready',
          instrument: body.instrument, name: body.name, pickup: body.pickup, role: body.role,
          subdir: body.subdir, noise: body.noise, reference: body.reference, note_duration_s: body.note_duration_s,
          positions: [], position_count: 0, current_position: 1, completed_count: 0,
          pipedal_integration: integrated, pipedal_state: integrated ? 'inactive' : 'unavailable', pipedal_paused: false,
          alsa: { device: body.device, format: body.format, rate: body.rate, alsa_channels: body.alsa_channels, di_channel: body.di_channel },
          classic: { recording: false, elapsed_s: 0, has_take: false },
        };
        return { ok: true, json: async () => liveStatusPayload };
      }
      if (url === '/api/live/level-check') {
        if (levelFails) return {ok:false,status:500,json:async()=>({
          error:'arecord failed: device busy (and failed to restart PiPedal: Failed to restart PiPedal.)',
          details:{resume_error:hostFailure.resume_error,pipedal_resumed:false}
        })};
        return { ok:true, json:async () => ({di_channel_stats:{clipping:true}, per_channel:[], alsa:{di_channel:1}}) };
      }
      if (url === '/api/live/session/save') {
        liveStatusPayload = hostFailure;
        return { ok:true, json:async () => ({path:'/lib/test.gtprofile', resume_error:hostFailure.resume_error, state:hostFailure}) };
      }
      if (url === '/api/live/classic/start') {
        liveStatusPayload = {...liveStatusPayload, classic:{recording:true}};
        return {ok:true,json:async () => liveStatusPayload};
      }
      if (url === '/api/live/classic/stop') {
        stops++;
        if (lostStop) {
          liveStatusPayload = {...liveStatusPayload, ready_to_save:true, classic:{recording:false,has_take:true}};
          throw new Error('Response lost');
        }
        if (classicStopFails) return { ok: false, status: 500, json: async () => ({ error: 'arecord failed: xrun' }) };
        return { ok: true, json: async () => liveStatusPayload };
      }
      return { ok: true, json: async () => ({}) };
    },
  });
  boot();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(statusCalls, 1);
  assert.equal(el('#pipedalBadge').textContent, 'PiPedal: Active');

  // Edit ALSA rate & channels; external PiPedal stop + visibilitychange MUST update badge WITHOUT resetting ALSA inputs!
  el('#alsaRate').value = '44100';
  el('#alsaChannels').value = '8';
  liveStatusPayload = { ...liveStatusPayload, pipedal_state: 'inactive', pipedal_active: false };
  docListeners.visibilitychange();
  await new Promise(r => setImmediate(r));
  assert.equal(statusCalls, 2);
  assert.equal(el('#pipedalBadge').textContent, 'PiPedal: Stopped');
  assert.equal(el('#alsaRate').value, '44100');
  assert.equal(el('#alsaChannels').value, '8');

  // Switching to Library then back to Capture triggers refresh.
  liveStatusPayload = { ...liveStatusPayload, pipedal_state: 'active', pipedal_active: true };
  tabBtns[1].click();
  tabBtns[0].click();
  await new Promise(r => setImmediate(r));
  assert.equal(statusCalls, 3);
  assert.equal(el('#pipedalBadge').textContent, 'PiPedal: Active');

  // PiPedal stops externally right before clicking Start Session -> pre-start refresh sees inactive, so NO confirm dialog!
  liveStatusPayload = { ...liveStatusPayload, pipedal_state: 'inactive', pipedal_active: false };
  el('#btnStartSession').disabled = false;
  await el('#btnStartSession').click();
  assert.equal(confirmCalls, 0, 'confirm dialog should not appear when refreshed status is inactive');
  assert.equal(statusCalls, 4);

  assert.equal(starts, 1);
  await el('#btnClassicStart').click();
  assert.equal(el('#btnClassicStop').disabled, false);
  // Classic Stop error + status network failure preserves BOTH stop error and network failure without reverting to stale state.
  classicStopFails = true;
  statusFails = true;
  await el('#btnClassicStop').click();
  assert.match(el('#liveStatus').textContent, /arecord failed: xrun/);
  assert.match(el('#liveStatus').textContent, /Unable to reach Studio/);
  assert.equal(el('#pipedalBadge').textContent, 'PiPedal: Unknown');
  assert.equal(el('#btnClassicStop').disabled, false);
  statusFails = false;
  lostStop = true;
  await Promise.all([el('#btnClassicStop').click(), el('#btnClassicStop').click()]);
  assert.equal(stops, 2);
  assert.equal(el('#btnClassicStop').disabled, true);
  assert.doesNotMatch(el('#liveStatus').textContent, /Unable to reach Studio/);
  el('#capName').value = 'test';
  await el('#btnSaveClassic').click();
  const message = () => el('#liveStatus').textContent;
  const refresh = async payload => {
    liveStatusPayload = payload;
    docListeners.visibilitychange();
    await new Promise(r => setImmediate(r));
  };
  await refresh(hostFailure);
  assert.equal(message(), 'Saved /lib/test.gtprofile · Failed to restart PiPedal.');
  await refresh(idle);
  assert.equal(message(), 'Saved /lib/test.gtprofile');
  assert.match(el('#liveStatus').className, /ok/);
  statusFails = true;
  await refresh(idle);
  assert.match(message(), /Unable to reach Studio/);
  statusFails = false;
  await refresh(idle);
  assert.equal(message(), 'Saved /lib/test.gtprofile');
  liveStatusPayload = {...idle,pipedal_active:false,pipedal_state:'unknown'};
  await el('#btnStartSession').click();
  assert.equal(message(), 'Unable to determine PiPedal status.');
  assert.equal(starts, 1);
  await refresh(idle);
  await el('#btnLevelCheck').click();
  await refresh(idle);
  assert.match(message(), /Input clipping detected/);

  levelFails = true;
  liveStatusPayload = hostFailure;
  await el('#btnLevelCheck').click();
  assert.equal(message(), 'arecord failed: device busy · Failed to restart PiPedal.');
  await refresh(idle);
  assert.equal(message(), 'arecord failed: device busy');
  levelFails = false;

  const start = el('#btnStartSession');
  for (const active of [true,false]) {
    await refresh({...idle,pipedal_state:active?'active':'inactive',pipedal_active:active});
    statusFails = true;
    await start.click();
    assert.equal(confirmCalls, 0);
    assert.equal(starts, 1);
    assert.equal(start.disabled, false);
    statusFails = false;
  }
  for (response of [
    () => ({ok:false,status:500,json:async()=>({error:'private'})}),
    () => ({ok:true,json:async()=>JSON.parse('{')}),
    () => ({ok:true,json:async()=>({})}),
    () => ({ok:true,json:async()=>({...idle,pipedal_state:'inactive'})}),
    () => ({ok:true,json:async()=>({...idle,recovery_pending:true})}),
    () => ({ok:true,json:async()=>({...idle,pipedal_paused:undefined})}),
    () => ({ok:true,json:async()=>({...idle,pipedal_state:'inactive',pipedal_active:false,recovery_error:'pending'})}),
  ]) {
    await start.click();
    assert.doesNotMatch(message(), /private/);
  }
  response = null;
  for (const pipedal_state of ['unknown','resume_failed','recovery_error']) {
    liveStatusPayload = {...idle,pipedal_state,pipedal_active:false};
    await start.click();
  }
  assert.equal(starts, 1);
  assert.equal(confirmCalls, 0);
  let release;
  response = () => new Promise(resolve => { release = resolve; });
  const pending = start.click();
  response = null;
  await el('#btnLevelCheck').click(); // newer status request wins
  release({ok:true,json:async()=>idle});
  await pending;
  assert.equal(confirmCalls, 0);
  assert.equal(starts, 1);
  liveStatusPayload = idle;
  approve = false;
  await el('#btnLevelCheck').click();
  assert.match(message(), /Input clipping/);
  await start.click();
  assert.equal(message(), '');
  assert.equal(confirmCalls, 1);
  assert.equal(starts, 1);
  approve = true;
  await start.click();
  assert.equal(confirmCalls, 2);
  assert.equal(starts, 2);
  const otherSession = liveStatusPayload;
  await refresh(idle);
  liveStatusPayload = otherSession;
  await start.click();
  assert.equal(starts, 2);
  await refresh({...hostFailure,pipedal_active:true,recovery_pending:true});
  await start.click();
  assert.equal(confirmCalls, 3);
  assert.equal(starts, 3);
  await refresh(idle);
  liveStatusPayload = standalone;
  await start.click();
  await refresh(standalone);
  await start.click();
  assert.equal(starts, 3, 'a downgrade must not disable future preflight checks');
  assert.equal(confirmCalls, 3);

  // A genuinely standalone Studio starts without a PiPedal query or confirmation.
  integrated = false;
  boot();
  await new Promise(r => setImmediate(r));
  assert.match(el('#pipedalBadge').className, /hidden/);
  const before = statusCalls;
  await start.click();
  assert.equal(statusCalls, before);
  assert.equal(confirmCalls, 3);
  assert.equal(starts, 4);

  const marker = {...standalone,pipedal_state:'recovery_error',recovery_pending:true,
    recovery_error:'Recovery marker pending.'};
  await refresh(marker);
  await start.click();
  assert.equal(starts, 4);
  assert.equal(message(), marker.recovery_error);
  for (const invalid of [
    {pipedal_active:true}, {pipedal_paused:true}, {recovery_pending:true},
    {pipedal_active:undefined}, {pipedal_paused:undefined}, {recovery_pending:undefined},
    {recovery_error:'pending'}, {resume_error:'pending'}, {pipedal_error:'pending'},
    {pipedal_state:'inactive'}, {pipedal_integration:true},
  ]) {
    liveStatusPayload = {...standalone,...invalid};
    await start.click();
    assert.equal(starts, 4);
    assert.equal(start.disabled, false);
  }
  liveStatusPayload = standalone;
  await start.click();
  assert.equal(starts, 5, 'standalone recovery without reloading');
  assert.match(el('#pipedalBadge').className, /hidden/);
  assert.doesNotMatch(message(), /Unable|pending/);
  assert.equal(confirmCalls, 3);

  // Trigger Start synchronously, before the initial meta promise resolves.
  liveStatusPayload = standalone;
  boot();
  const early = start.click();
  await early;
  await new Promise(r => setImmediate(r));
  assert.equal(starts, 6, 'standalone startup');
  assert.equal(confirmCalls, 3);
  assert.equal(start.disabled, false);
  assert.match(el('#pipedalBadge').className, /hidden/);
  console.log('Standalone startup, marker recovery, downgrade protection and Start messages PASS');
  console.log('Studio tab/visibility refresh, ALSA preservation, pre-start check, and Classic Stop PASS');
})().catch(error => { console.error(error); process.exitCode = 1; });

// Exercise the import modal with the same two requests the server expects.
assert.doesNotMatch(html + source, /[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}]/u);
const control = id => {
  const node = element(id);
  node.classList.add = node.classList.remove = noop;
  node.addEventListener = (type, callback) => { node[type] = callback; };
  return node;
};
const files = control('importFiles'), role = control('importRole');
const log = control('importResult'), list = control('importList'), button = control('btnImport');
control('btnOpenImport');
list.replaceChildren = () => { list.options = []; };
const checks = () => list.options.map(row => row.children[0]);
list.querySelector = () => checks().find(check => check.checked);
let submitted;
Object.assign(ctx, {
  FormData: class { append(key, value) { this[key] = value; } },
  openModal: noop, loadProfiles: async () => {},
  $$: selector => checks().filter(check => !selector.endsWith(':checked') || check.checked),
  apiJson: async (url, {body}) => {
    assert.equal(url, '/api/profiles/import');
    submitted = body;
    if (body.selected) return {imported:1};
    return {source:1,target:1,duplicates:1,unsupported:3,skipped:2,items:[
      {id:'b', name:'Backup/Source/tone10.txt', path:'Source/tone10.txt', duplicate:true},
      {id:'a', name:'Backup/Target/Tone2.txt', path:'Target/Tone2.txt', format:'XT-Guitar-plain'}
    ]};
  }
});
ctx.document.createElement = () => ({append(...children) { this.children = children; }});
vm.runInNewContext(source.slice(source.indexOf('  const importFiles ='),source.indexOf("  $('#btnOpenMerge')")),ctx);
(async () => {
  element('btnOpenImport').click();
  files.files = Array(257).fill({name:'x.txt', size:1});
  await button.click();
  assert.match(log.textContent, /256/);
  files.files = [{name:'sample.zip', size:129*1024*1024}];
  await button.click();
  assert.match(log.textContent, /128 MiB/);
  files.files = [{name:'sample.zip', size:100}];
  files.change();
  await button.click();
  assert.equal(submitted.selected, undefined);
  assert.match(log.textContent, /Source 1.*Target 1.*Duplicates 1.*Unsupported profiles 3.*Skipped 2/s);
  assert.ok(button.disabled && checks()[1].disabled);
  assert.deepEqual(checks().map(c => c.value), ['a', 'b']);
  assert.match(list.options[0].children[1].textContent, /Tone2/);
  const names = ['ベース', 'ギター', '<test>'];
  const items = names.map(name => ({id:name, name, path:'Source/' + name}));
  ctx.showImportPreview({items});
  assert.deepEqual(items.map(item => item.id), names);
  assert.deepEqual(checks().map(c => c.value).filter(id => id !== '<test>'), ['ギター', 'ベース']);
  assert.ok(list.options.some(row => row.children[1].textContent.includes('<test>')));
  ctx.showImportPreview({items:[], unsupported:125, skipped:21});
  assert.match(log.textContent, /No compatible profiles found.*125 unsupported profile files.*21 other files skipped/s);
  assert.ok(button.disabled);
  role.change();
  assert.equal(list.options.length, 0);
  await button.click();
  checks()[0].checked = true;
  list.change();
  assert.equal(button.disabled, false);
  await button.click();
  assert.equal(submitted.selected, '["a"]');
  assert.equal(files.value, '');
  assert.match(log.textContent, /Imported 1/);
  console.log('Studio import preview and selection PASS');
})().catch(error => { console.error(error); process.exitCode = 1; });

// Inspect must export only the last successful, still-current response.
(async () => {
  assert.match(html, /id="btnExportIR"[^>]*disabled/);
  const nodes = {};
  const $ = key => nodes[key] ??= {
    value:'1', checked:false, disabled:key==='#btnExportIR',
    classList:{add:noop, remove:noop},
    addEventListener(type, fn) { this[type] = fn; }
  };
  const run = $('#btnRunInspect'), save = $('#btnExportIR'), form = $('.inspect-controls');
  let resolve, reject, requests = 0, clicks = 0, revoked, blob;
  const file = {filename:'ギター.wav', mime_type:'audio/wav', wav_base64:'UklGRg=='};
  const success = {ir:{gain_safety_rejected:false}, export:file};
  const sandbox = {
    $, atob, Blob, setTimeout:fn=>fn(), renderResponseGraph:noop, renderQuality:noop,
    apiJson:() => { requests++; return new Promise((ok,fail) => {resolve=ok;reject=fail;}); },
    URL:{createObjectURL:b=>{blob=b;return 'blob:ir';}, revokeObjectURL:url=>{revoked=url;}},
    document:{body:{appendChild:noop}, createElement:()=>({
      click(){clicks++;assert.equal(this.download,file.filename);}, remove:noop
    })}
  };
  vm.runInNewContext(source.slice(source.indexOf('  function escapeHtml('),source.indexOf('  // ---------------- Tabs')),sandbox);
  vm.runInNewContext(source.slice(source.indexOf('  const exportIR ='),source.indexOf('  // ---------------- Boot')),sandbox);
  const generate = async () => {
    const pending = run.click();
    assert.ok(save.disabled && run.disabled);
    resolve(success);
    await pending;
    assert.equal(save.disabled, false);
  };
  await generate();
  save.click({detail:1});
  save.click({detail:2});
  assert.equal(clicks,1);
  assert.equal(requests,1);
  assert.equal(blob.type,'audio/wav');
  assert.equal(await blob.text(),'RIFF');
  assert.equal(revoked,'blob:ir');
  for (const id of ['Source','Target','Algo','Rate','ProfileGain','MixMode','Weight','MaxCorr',
                    'Confidence','EqualPos','RegFloor','Safety']) {
    const input = $('#ins'+id);
    if (['ProfileGain','Confidence','EqualPos'].includes(id)) input.checked=true;
    else input.value='2';
    form.change();
    assert.ok(save.disabled,id);
    await generate();
  }
  const before = requests;
  const pending = run.click();
  await run.click();
  assert.equal(requests,before+1);
  $('#insWeight').value='3'; form.input();
  $('#insWeight').value='2'; form.input();
  resolve(success);
  await pending;
  assert.ok(save.disabled);
  await generate();
  $('#insSource').value='other';
  save.click({detail:0});
  assert.ok(save.disabled);
  assert.equal(clicks,1);
  await generate();
  const failed=run.click();
  reject(new Error('generation failed'));
  await failed;
  assert.ok(save.disabled);
  await generate();
  for (const [policy, trim, rejected, label, tone] of [
    ['raw', 0, false, 'RAW (Unchecked)', 'warn'],
    ['reject', 0, true, 'REJECTED', 'err'],
    ['trim', -2.5, false, 'Trim -2.50 dB', 'warn'],
    ['trim', -0.01, false, 'Trim -0.01 dB', 'warn'],
    ['trim', -0.0003, false, 'Trim -0.0003 dB', 'warn'],
    ['trim', 0, false, 'PASS (0 dB)', 'ok'],
    ['reject', 0, false, 'PASS (0 dB)', 'ok'],
  ]) {
    $('#insSafety').value = policy;
    form.change();
    const request = run.click();
    const ir = {gain_safety_policy:policy, gain_safety_rejected:rejected, safety_trim_db:trim};
    if (policy === 'raw') ir.l1_norm = 100;
    resolve({ir, export:rejected ? undefined : file});
    await request;
    const telemetry = $('#insTelemetry').innerHTML;
    assert.ok(telemetry.includes(sandbox.metricCard('Gain Safety', label, tone)), telemetry);
    assert.equal(telemetry.includes('PASS (0 dB)'), tone === 'ok');
    assert.equal(save.disabled, rejected);
    if (policy === 'raw') {
      save.click({detail:1});
      assert.equal(clicks, 2);
    }
  }
  console.log('Inspect Gain Safety labels, colors and Raw export PASS');
  console.log('Inspect settings, stale responses, double clicks, failure, rejection and Blob release PASS');
})().catch(error => { console.error(error); process.exitCode = 1; });

// Exercise the real Studio handlers with an in-memory DOM, API and clock.
const fs = require('node:fs');
const vm = require('node:vm');
const assert = require('node:assert/strict');
const source = fs.readFileSync(__dirname + '/../studio/static/app.js', 'utf8');
const nodes = new Map();
function element(selector) {
  if (!nodes.has(selector)) nodes.set(selector, {
    value: '', dataset: {}, style: {}, options: [],
    classList: { add() {}, remove() {}, toggle() {} },
    appendChild(option) { this.options.push(option); },
    dispatchEvent(event) { this[event.type](); },
    addEventListener(type, handler) { this[type] = handler; },
  });
  return nodes.get(selector);
}

const live = { active: true, mode: 'guided', positions: [], current_position: 1,
  position_count: 1, completed_count: 0, alsa: { device: 'hw:0,0', alsa_channels: 2 } };
const responses = {
  '/api/meta': { instruments: [], pickups: [] },
  '/api/live/devices': {},
  '/api/profiles': {},
  '/api/live/status': { ...live, session_id: 'A' },
  '/api/live/session/cancel': { state: { active: false } },
  '/api/live/session/start': { ...live, session_id: 'B' },
  '/api/live/guided/record': { ...live, session_id: 'B', last_take: { ok: true } },
};
const requests = [];
const timers = [];
vm.runInNewContext(source, {
  Event,
  document: { querySelector: element, getElementById: id => element('#' + id),
    querySelectorAll: () => [], addEventListener() {} },
  Option: class { constructor(label, value) { this.value = value; } },
  setTimeout(fn) { timers.push(fn); },
  async fetch(path, opts) {
    if (opts.method === 'POST') requests.push([path, opts.headers?.['X-ResoMatcha-Session']]);
    return { ok: true, json: async () => responses[path] };
  },
});

async function drainTimers() {
  while (timers.length) {
    timers.shift()();
    await new Promise(resolve => setImmediate(resolve));
  }
}

(async () => {
  await new Promise(resolve => setImmediate(resolve));
  element('#autoWaitSec').value = '1';
  const pending = element('#btnRecordNote').click();
  assert.equal(timers.length, 1, 'countdown did not start');
  await element('#btnCancelSession').click();
  await element('#btnStartSession').click();
  assert.match(element('#liveStateBadge').textContent, /GUIDED/);
  assert.equal(element('#liveStatus').className, 'status-inline ok', element('#liveStatus').textContent);
  await drainTimers();
  await pending;
  assert.deepEqual(requests, [
    ['/api/live/session/cancel', 'A'],
    ['/api/live/session/start', undefined],
  ]);
  // A fresh countdown must still record in the new session.
  const next = element('#btnRecordNote').click();
  await drainTimers();
  await next;
  assert.deepEqual(requests.slice(2), [['/api/live/guided/record', 'B']]);
  console.log('Studio countdown cancellation PASS');
})().catch(err => { console.error(err); process.exitCode = 1; });

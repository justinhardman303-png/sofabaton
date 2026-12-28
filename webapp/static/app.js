// Baton: the web app of sbx serve. One page, routed by the URL's hash;
// every change to the hub goes through the server's API, which plans it
// against what the hub holds and changes only what differs.
'use strict';

// ---------- helpers ----------

const $ = (sel, root = document) => root.querySelector(sel);

// h builds an element: h('div', {class: 'x', onclick: f}, child, ...).
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className = v;
    else if (k === 'html') el.innerHTML = v;
    else if (k === 'value') el.value = v;
    else if (k === 'checked' || k === 'disabled' || k === 'selected' || k === 'hidden') el[k] = !!v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

const clone = (v) => JSON.parse(JSON.stringify(v));
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const tidy = (s) => String(s).replace(/\s+/g, ' ').trim();
const eqi = (a, b) => String(a).toLowerCase() === String(b).toLowerCase();

class APIError extends Error {
  constructor(msg, status, detail) { super(msg); this.status = status; this.detail = detail; }
}

// api calls the server. Long operations (saving, learning, restoring)
// get a long timeout: the hub is slow, and a change cut off is worse.
async function api(method, path, body, opts = {}) {
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), opts.timeout || 60000);
  let res;
  try {
    const init = { method, signal: ctl.signal, headers: opts.background ? { 'X-Baton-Background': '1' } : {} };
    if (body !== undefined) {
      if (body instanceof Blob || typeof body === 'string') init.body = body;
      else { init.body = JSON.stringify(body); init.headers['Content-Type'] = 'application/json'; }
    }
    res = await fetch('api/' + path, init);
  } catch (e) {
    if (e.name === 'AbortError') throw new APIError('The hub took too long to answer. Check that it is on, then try again.', 0);
    throw new APIError('Cannot reach the Baton server. Is the computer running sbx serve on, and is this device on the same Wi-Fi?', 0);
  } finally {
    clearTimeout(timer);
  }
  let data = null;
  try { data = await res.json(); } catch { /* not JSON */ }
  if (!res.ok) throw new APIError((data && data.error) || `The server answered ${res.status}.`, res.status, data && data.detail);
  return data;
}

function toast(msg, err, action) {
  const t = h('div', { class: 'toast' + (err ? ' err' : '') }, msg);
  if (action) {
    t.append(h('button', { class: 'toast-act', onclick: () => { t.remove(); action.run(); } }, action.label));
  }
  $('#toasts').append(t);
  setTimeout(() => t.remove(), action ? 8000 : err ? 6000 : 2200);
}

// toastUndo says a change was made, with a button to undo it.
function toastUndo(msg) {
  toast(msg, false, { label: 'Undo', run: () => undoChange() });
}

// undoChange undoes a change of the history (the last one undoable when
// id is not given), showing what undoing it does first.
async function undoChange(id) {
  try {
    if (!id) {
      const list = await api('GET', 'history');
      const last = list.find((c) => c.undoable);
      if (!last) { toast('Nothing to undo'); return false; }
      id = last.id;
    }
    const plan = await busy('Checking what undoing it changes…', () => api('POST', `history/${encodeURIComponent(id)}/undo`, undefined, { timeout: 300000 }));
    if (!plan.changes.length) { toast('Nothing to undo: the hub is as it was before.'); return false; }
    const changes = plan.changes.filter((c) => !/^sync\b/.test(tidy(c)));
    const ok = await dialog('Undo this change?', h('div', {},
      h('p', {}, 'Undoing it changes this on the hub:'),
      h('ul', { class: 'changes' }, (changes.length ? changes : plan.changes).map((c) => h('li', {}, tidy(c))))),
    [{ label: 'Cancel', value: false }, { label: 'Undo', value: true, cls: 'primary' }]);
    if (!ok) return false;
    await busy('Undoing… (this can take a minute)', () => api('POST', `history/${encodeURIComponent(id)}/undo?apply=1`, undefined, { timeout: 1800000 }));
    invalidate();
    toast('Undone');
    route();
    return true;
  } catch (e) { invalidate(); showError(e); return false; }
}

let busyDepth = 0;
// busy shows a blocking spinner while fn runs, so nothing is tapped twice.
async function busy(msg, fn) {
  busyDepth++;
  $('#busy-msg').textContent = msg;
  $('#busy').hidden = false;
  try { return await fn(); } finally {
    if (--busyDepth === 0) $('#busy').hidden = true;
  }
}

// dialog shows a modal and resolves with the value of the button pressed
// (undefined when dismissed).
function dialog(title, body, buttons) {
  return new Promise((resolve) => {
    const d = h('dialog', {},
      h('div', { class: 'dhead' }, title),
      h('div', { class: 'dbody' }, body),
      h('div', { class: 'dfoot' }, buttons.map((b) => h('button', {
        class: 'btn ' + (b.cls || ''), type: 'button',
        onclick: () => { if (b.check && !b.check()) return; d.close(); resolve(b.value); },
      }, b.label))));
    d.addEventListener('close', () => { d.remove(); resolve(undefined); });
    d.addEventListener('cancel', () => resolve(undefined));
    document.body.append(d);
    d.showModal();
    const first = d.querySelector('input, select, textarea');
    if (first) setTimeout(() => first.focus(), 50);
  });
}

async function confirmBox(title, msg, okLabel = 'OK', danger = false) {
  return (await dialog(title, h('p', {}, msg), [
    { label: 'Cancel', value: false },
    { label: okLabel, value: true, cls: danger ? 'danger' : 'primary' },
  ])) === true;
}

async function promptBox(title, label, value = '', okLabel = 'OK') {
  const input = h('input', { value, autocapitalize: 'words' });
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); ok.click(); } });
  const body = h('div', {}, h('label', { class: 'field' }, h('span', {}, label), input));
  const p = dialog(title, body, [{ label: 'Cancel', value: null }, { label: okLabel, value: 'ok', cls: 'primary' }]);
  const ok = body.parentElement.querySelector('.dfoot .primary');
  return (await p) === 'ok' ? input.value.trim() : null;
}

function showError(e, context) {
  console.error(context || '', e);
  const msg = e instanceof APIError ? e.message : String(e.message || e);
  toast(msg, true);
}

// ---------- state ----------

const S = {
  meta: null,
  status: null,
  overview: null,
  remotes: new Map(), // entity id -> remote view, for editors' pickers
  dirty: null, // a function telling whether the open editor has unsaved changes
};

async function loadMeta() {
  if (!S.meta) S.meta = await api('GET', 'meta');
  return S.meta;
}

async function loadOverview(force) {
  if (!S.overview || force) S.overview = await api('GET', 'overview', undefined, { timeout: 45000 });
  return S.overview;
}

async function loadRemote(id, force, background) {
  if (!S.remotes.has(id) || force) {
    const r = await api('GET', `entities/${id}/remote`, undefined, { timeout: background ? 300000 : 45000, background });
    S.remotes.set(id, r);
  }
  return S.remotes.get(id);
}

function invalidate() {
  S.prefetched = false;
  S.overview = null;
  S.remotes.clear();
}

function iconFor(id, fallback) {
  const ic = S.meta && S.meta.icons.find((i) => i.id === id);
  const box = h('div', { class: 'icon' });
  if (ic && ic.path) box.innerHTML = `<svg viewBox="0 0 24 24"><path d="${ic.path}"/></svg>`;
  else box.textContent = fallback || '•';
  return box;
}

// ---------- layout ----------

function frame({ title, back, backLabel, right, tab, keepScroll }) {
  $('#title').textContent = title || 'Baton';
  document.title = title ? `${title} · Baton` : 'Baton';
  const b = $('#back');
  b.hidden = !back;
  // A tab's own page has a large title; pages opened from it, a small one.
  $('#bar').classList.toggle('root', !back);
  $('#bar').classList.remove('quiet');
  $('#app').style.removeProperty('--tint');
  $('#back-label').textContent = backLabel || 'Back';
  b.onclick = () => { if (typeof back === 'function') back(); else go(back); };
  const r = $('#bar-right');
  r.replaceChildren(...(right || []));
  for (const a of document.querySelectorAll('#tabs a')) {
    a.classList.toggle('on', a.dataset.tab === tab);
    if (a.dataset.tab === tab) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
  }
  const v = $('#view');
  v.replaceChildren();
  if (!keepScroll) window.scrollTo(0, 0);
  return v;
}

// Redraws keep the page where it was: an editor redraws on every change,
// and a row moved up or down stays under the finger (see rowTools).
function keepScroll(redraw) {
  const y = window.scrollY;
  redraw();
  window.scrollTo(0, y);
  if (S.anchor) {
    const rows = [...document.querySelectorAll('#view .row')];
    const row = rows[S.anchor.index];
    if (row) {
      window.scrollBy(0, row.getBoundingClientRect().top - S.anchor.top);
      row.classList.add('moved');
      setTimeout(() => row.classList.remove('moved'), 700);
    }
    S.anchor = null;
  }
}

// anchorRow notes where the row of a button is, and where it moves by d,
// so keepScroll can keep it under the finger.
function anchorRow(button, d) {
  const row = button.closest('.row');
  if (!row) return;
  const rows = [...document.querySelectorAll('#view .row')];
  S.anchor = { index: rows.indexOf(row) + d, top: row.getBoundingClientRect().top };
}

function skeleton(v, n = 4) {
  for (let i = 0; i < n; i++) v.append(h('div', { class: 'skeleton' }));
}

function go(hash) {
  if (location.hash === hash) route();
  else location.hash = hash;
}

function errorView(v, e, retry) {
  v.replaceChildren(
    h('div', { class: 'banner err' }, e.message || String(e)),
    h('div', { class: 'btns' },
      h('button', { class: 'btn primary', onclick: retry }, 'Try again'),
      h('a', { class: 'btn', href: '#/settings' }, 'Settings')));
}

// refreshBtn reloads everything from the hub, for changes made from
// another app.
function refreshBtn(cls = 'bar-btn') {
  return h('button', { class: cls, 'aria-label': 'Reload from the hub', title: 'Reload from the hub', onclick: async () => {
    try {
      await api('POST', 'refresh');
      invalidate();
      S.prefetched = false;
      toast('Reloading from the hub…');
      route();
    } catch (e) { showError(e); }
  } }, cls === 'bar-btn' ? svgIcon('reload') : 'Reload from the hub');
}

// prefetch loads every activity's and device's remote in the
// background, one at a time, so opening one is instant. It pauses while
// keys are being pressed, which go first.
async function prefetch(ov) {
  if (S.prefetched) return;
  S.prefetched = true;
  for (const e of [...ov.activities, ...ov.devices]) {
    if (S.remotes.has(e.id)) continue;
    while (Date.now() - (S.pressedAt || 0) < 5000) await new Promise((r) => setTimeout(r, 1000));
    try { await loadRemote(e.id, false, true); } catch { S.prefetched = false; return; }
  }
}

// ---------- routing ----------

const routes = [
  [/^#\/activities$/, viewActivities],
  [/^#\/devices$/, viewDevices],
  [/^#\/backup$/, viewBackup],
  [/^#\/settings$/, viewSettings],
  [/^#\/remote\/(\d+)$/, (m) => viewRemote(+m[1])],
  [/^#\/edit\/device\/(\d+)$/, (m) => editDevice(+m[1])],
  [/^#\/edit\/activity\/(\d+)$/, (m) => editActivity(+m[1])],
  [/^#\/new\/device$/, () => newDevice()],
  [/^#\/new\/activity$/, () => newActivity()],
  [/^#\/order\/(devices|activities)$/, (m) => viewOrder(m[1])],
];

let lastHash = location.hash;
let routing = 0;

async function route() {
  const hash = location.hash || '#/activities';
  const n = ++routing;
  for (const [re, fn] of routes) {
    const m = hash.match(re);
    if (m) {
      S.dirty = null;
      try { await fn(m); } catch (e) { if (n === routing) showError(e); }
      lastHash = location.hash;
      return;
    }
  }
  location.replace('#/activities');
}

window.addEventListener('hashchange', async () => {
  if (S.dirty && S.dirty()) {
    const target = location.hash;
    history.replaceState(null, '', lastHash);
    if (!(await confirmBox('Discard changes?', 'You have changes that are not saved to the hub yet.', 'Discard', true))) return;
    S.dirty = null;
    location.hash = target;
    return;
  }
  route();
});
window.addEventListener('beforeunload', (e) => {
  if (S.dirty && S.dirty()) { e.preventDefault(); e.returnValue = ''; }
});

// ---------- activities & devices ----------

function demoBanner(v) {
  if (S.status && S.status.demo) {
    v.append(h('div', { class: 'banner' }, 'Demo mode: a simulated hub. Try anything; changes stay in memory until the server stops.'));
  }
}

async function viewActivities() {
  const v = frame({ title: 'Activities', tab: 'activities', right: [
    refreshBtn(),
    h('button', { class: 'bar-btn', onclick: () => go('#/order/activities') }, 'Order'),
    h('button', { class: 'bar-btn add', onclick: () => go('#/new/activity'), 'aria-label': 'New activity' }, svgIcon('plus')),
  ] });
  skeleton(v);
  try {
    await loadMeta();
    const ov = await loadOverview(true);
    prefetch(ov);
    v.replaceChildren();
    demoBanner(v);
    if (!ov.activities.length) {
      v.append(h('div', { class: 'empty' }, 'No activities yet.', h('div', { class: 'btns', style: 'justify-content:center' },
        h('a', { class: 'btn primary', href: '#/new/activity' }, 'Create an activity'))));
      return;
    }
    const nowBox = h('div', { class: 'wide' });
    const cards = h('div', { class: 'tiles' });
    const cardOf = new Map();
    for (const a of ov.activities) {
      const name = a.name.trim();
      const card = h('div', { class: 'tile', style: `--tint:${tintOf(a)}` },
        sceneArt(a),
        h('a', { class: 'open', href: `#/remote/${a.id}` },
          h('span', { class: 'onbadge', hidden: true }, 'On'),
          h('span', { class: 'name' }, name)),
        h('button', { class: 'go', type: 'button', 'aria-label': `Start ${name}`, title: 'Start', onclick: () => setActivity(a, !card.classList.contains('on')) },
          svgIcon('power'), svgIcon('stop')));
      cardOf.set(a.id, card);
      cards.append(card);
    }
    const hint = h('p', { class: 'hint' }, '');
    v.append(nowBox, cards, hint);
    showNow(nowBox, ov, cardOf, hint);
  } catch (e) { errorView(v, e, viewActivities); }
}

// setActivity starts or stops an activity: as the remote does when Baton
// has the hub's MQTT broker, else by running its sequence.
async function setActivity(a, on) {
  const name = a.name.trim();
  try {
    const res = await busy(`${on ? 'Starting' : 'Stopping'} ${name}…`, () => api('POST', `activities/${a.id}/state`, { on }, { timeout: 90000 }));
    toast(`${on ? 'Started' : 'Stopped'} ${name}`);
    if (location.hash === '#/activities' || location.hash === '') setTimeout(() => { if (location.hash === '#/activities' || location.hash === '') route(); }, res.via === 'mqtt' ? 2500 : 300);
  } catch (e) { showError(e); }
}

// showNow fills the Now card: the activity on, and what its media player
// plays; and marks the activity's card.
async function showNow(box, ov, cardOf, hint) {
  let now;
  try { now = await api('GET', 'now', undefined, { background: true, timeout: 20000 }); } catch { return; }
  hint.textContent = now.mqtt
    ? 'Start and Stop work as on the remote: the hub runs the activity and knows it is on.'
    : 'Start and Stop run the activity\'s start and stop sequences on the hub.';
  for (const [id, card] of cardOf) {
    const on = now.activities.includes(id);
    card.classList.toggle('on', on);
    card.querySelector('.onbadge').hidden = !on;
    const b = card.querySelector('.go');
    b.title = on ? 'Stop' : 'Start';
    b.setAttribute('aria-label', `${b.title} ${card.querySelector('.name').textContent}`);
  }
  const act = ov.activities.find((a) => now.activities.includes(a.id));
  let play = null;
  try { play = await api('GET', 'now/playing', undefined, { background: true, timeout: 10000 }); } catch { /* none */ }
  if (!act && !(play && play.configured && /playing|paused/.test(play.state))) { box.replaceChildren(); return; }
  const playing = play && play.configured && /playing|paused/.test(play.state);
  const art = playing && play.artwork ? `api/now/artwork?t=${Date.now()}` : '';
  const kids = [];
  if (art) kids.push(h('img', { class: 'glow', src: art, alt: '' }));
  else if (act) kids.push(sceneArt(act));
  const words = h('div', { class: 'words' });
  if (act) words.append(h('div', { class: 'sub' }, 'On now'), h('div', { class: 'title' }, act.name.trim()));
  if (playing) {
    const fmt = (s) => { s = Math.round(s); const m = Math.floor(s / 60); return m >= 60 ? `${Math.floor(m / 60)}:${String(m % 60).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}` : `${m}:${String(s % 60).padStart(2, '0')}`; };
    const line2 = [play.series, play.artist, play.app].filter(Boolean).join(' · ');
    words.append(h('div', { class: 'now-play' },
      art ? h('img', { class: 'art', src: art, alt: '' }) : null,
      h('div', { class: 'grow' },
        h('div', { class: 'sub' }, `${play.player} · ${play.state === 'paused' ? 'Paused' : 'Playing'}`),
        h('div', { class: 'name' }, play.title || play.app || 'Something'),
        line2 ? h('div', { class: 'sub' }, line2) : null)));
    if (play.duration) {
      const at = Math.min(100, 100 * (play.position || 0) / play.duration);
      words.append(h('div', { class: 'progress' }, h('span', {}, fmt(play.position || 0)), h('div', { class: 'track' }, h('i', { style: `width:${at}%` })), h('span', {}, fmt(play.duration))));
    }
  }
  if (act) {
    words.append(h('div', { class: 'btns' },
      h('a', { class: 'btn lit', href: `#/remote/${act.id}` }, 'Open remote'),
      h('button', { class: 'btn glass', onclick: () => setActivity(act, false) }, 'Stop')));
  }
  box.replaceChildren(h('div', { class: 'hero', style: act ? `--tint:${tintOf(act)}` : null }, ...kids, words));
}

async function runMacro(entity, macro, msg) {
  try {
    await busy(msg + '…', () => api('POST', `entities/${entity}/press`, { macro }, { timeout: 90000 }));
    toast(msg.replace(/^Starting/, 'Started').replace(/^Stopping/, 'Stopped'));
  } catch (e) { showError(e); }
}

async function viewDevices() {
  const v = frame({ title: 'Devices', tab: 'devices', right: [
    refreshBtn(),
    h('button', { class: 'bar-btn', onclick: () => go('#/order/devices') }, 'Order'),
    h('button', { class: 'bar-btn add', onclick: () => go('#/new/device'), 'aria-label': 'New device' }, svgIcon('plus')),
  ] });
  skeleton(v);
  try {
    await loadMeta();
    const ov = await loadOverview(true);
    prefetch(ov);
    v.replaceChildren();
    demoBanner(v);
    if (!ov.devices.length) {
      v.append(h('div', { class: 'empty' }, 'No devices yet.', h('div', { class: 'btns', style: 'justify-content:center' },
        h('a', { class: 'btn primary', href: '#/new/device' }, 'Add a device'))));
      return;
    }
    v.append(h('div', { class: 'devs' }, ov.devices.map((d) => h('a', { class: 'dev', href: `#/remote/${d.id}` },
      iconFor(d.icon, d.name.slice(0, 1)),
      h('div', { class: 'grow' }, h('div', { class: 'name' }, d.name), h('div', { class: 'sub' }, [eqi(d.brand || '', d.name) ? '' : d.brand, d.kind].filter(Boolean).join(' · ')))))));
  } catch (e) { errorView(v, e, viewDevices); }
}

async function viewOrder(which) {
  const acts = which === 'activities';
  const back = acts ? '#/activities' : '#/devices';
  const v = frame({ title: acts ? 'Order activities' : 'Order devices', back, backLabel: 'Cancel', tab: which });
  skeleton(v);
  const ov = await loadOverview(true);
  const items = clone(acts ? ov.activities : ov.devices);
  const orig = items.map((i) => i.id);
  S.dirty = () => !same(items.map((i) => i.id), orig);
  const draw = () => {
    v.replaceChildren(
      h('p', { class: 'hint', style: 'margin-bottom:10px' }, 'The order the remote and the app list them in.'),
      h('div', { class: 'list' }, items.map((it, i) => h('div', { class: 'row' },
        h('div', { class: 'grow name' }, it.name),
        h('button', { class: 'iconbtn', disabled: i === 0, onclick: (e) => { anchorRow(e.currentTarget, -1); items.splice(i - 1, 0, items.splice(i, 1)[0]); keepScroll(draw); }, 'aria-label': 'Move up' }, svgIcon('up')),
        h('button', { class: 'iconbtn', disabled: i === items.length - 1, onclick: (e) => { anchorRow(e.currentTarget, 1); items.splice(i + 1, 0, items.splice(i, 1)[0]); keepScroll(draw); }, 'aria-label': 'Move down' }, svgIcon('down')),
        dragHandle(items, i, () => keepScroll(draw))))),
      h('div', { class: 'btns full' }, h('button', { class: 'btn primary', onclick: save }, 'Save order')));
  };
  const save = async () => {
    try {
      await busy('Saving the order…', () => api('POST', 'order', { activities: acts, ids: items.map((i) => i.id) }, { timeout: 120000 }));
      S.dirty = null;
      invalidate();
      toast('Order saved');
      go(back);
    } catch (e) { showError(e); }
  };
  draw();
}

// ---------- remote ----------


// bareLabel is what a key runs, without the device's name (for an
// activity's key) or the key's own after it: "Soundbar: Night (Blue)" on
// Blue is "Night".
function bareLabel(t, btn, activity) {
  const own = { 'Ch+': 'Ch Up', 'Ch-': 'Ch Down', 'Vol+': 'Vol Up', 'Vol-': 'Vol Down' }[btn] || btn;
  const s = String(t || '').replace(activity ? /^[^:]+: / : '', '');
  const m = s.match(/^(.+?)\s*\(([^()]+)\)$/);
  return m && eqi(m[2], own) ? m[1] : s;
}

const PLAIN = /^(vol(ume)?(up|down)?|mute|back|return|home(page)?|menu|ok|enter|select|play|pause|playpause|rewind|fastforward|forward|ch(annel)?(up|down)?|power(on|off)?|exit|guide)$/i;

// keyFace draws a key of the remote, with what it runs (k: short, long).
// A key with only a hold shows it. What a key plainly does (Vol+ turning
// the volume up) is not said again.
function keyFace(btn, label, cls, k, activity) {
  const press = k ? bareLabel(k.short, btn, activity) : '';
  const hold = k && k.long ? bareLabel(k.long, btn, activity) : '';
  const sub = press ? (PLAIN.test(press.replace(/[^a-z]/gi, '')) || eqi(press, btn) ? '' : press) : hold ? `Hold: ${hold}` : '';
  const lamp = cls.includes('lamp');
  return h('button', { class: `key ${cls} ${k ? '' : 'off'}`, type: 'button', 'aria-label': lamp || typeof label !== 'string' ? btn : null,
    title: k ? (k.short || '') + (k.long ? ` (hold: ${k.long})` : '') : 'Nothing bound' },
  lamp ? [h('span', { class: 'lens' }, label), h('span', { class: 'does' }, press ? h('span', {}, press) : null, hold ? h('small', {}, `Hold: ${hold}`) : null)]
    : [label || btn, sub && !cls.includes('ok') && !cls.includes('arc') ? h('small', {}, sub) : null]);
}

// layKeys lays out the remote's keys on body: key makes one, has tells
// which there are (a group with none is left out).
function layKeys(body, key, has) {
  const any = (...bs) => bs.some((b) => has(b));
  if (any('Up', 'Down', 'Left', 'Right', 'OK')) {
    body.append(h('div', { class: 'dial' },
      h('div', { class: 'arcs' }, key('Up', svgIcon('up'), 'arc'), key('Right', svgIcon('right'), 'arc'), key('Left', svgIcon('left'), 'arc'), key('Down', svgIcon('down'), 'arc')),
      key('OK', 'OK', 'ok')));
  }
  if (any('Back', 'Home', 'Menu', 'Exit', 'Guide', 'DVR')) {
    body.append(h('div', { class: 'pad' }, key('Back', svgIcon('return')), key('Home', svgIcon('home')), key('Menu', svgIcon('menu'))));
    const more = ['Exit', 'Guide', 'DVR'].filter((b) => has(b));
    if (more.length) body.append(h('div', { class: 'pad even' }, more.map((b) => key(b))));
  }
  if (any('Vol+', 'Vol-', 'Mute', 'Ch+', 'Ch-')) {
    body.append(h('div', { class: 'rocker' },
      h('div', { class: 'pill' }, key('Vol+', svgIcon('plus')), h('span', {}, 'Vol'), key('Vol-', svgIcon('minus'))),
      key('Mute', svgIcon('mute'), 'round'),
      h('div', { class: 'pill' }, key('Ch+', svgIcon('up')), h('span', {}, 'Ch'), key('Ch-', svgIcon('down')))));
  }
  if (any('Rewind', 'Play', 'Pause', 'Forward')) {
    body.append(h('div', { class: 'pad four' },
      key('Rewind', svgIcon('rewind')), key('Play', svgIcon('play')), key('Pause', svgIcon('pause')), key('Forward', svgIcon('forward'))));
  }
  const colors = ['Red', 'Green', 'Yellow', 'Blue'];
  if (any(...colors)) body.append(h('div', { class: 'pad two' }, colors.map((b) => key(b, '', `lamp ${b.toLowerCase()}`))));
  const letters = ['A', 'B', 'C'];
  if (any(...letters)) body.append(h('div', { class: 'pad one' }, letters.filter((b) => has(b)).map((b) => key(b, b, 'lamp letter'))));
  if (any('1', '2', '3', '4', '5', '6', '7', '8', '9', '0', '-', 'Enter')) {
    body.append(h('details', { class: 'more' }, h('summary', {}, 'Number pad'), h('div', { class: 'inner' },
      h('div', { class: 'pad' }, ['1', '2', '3', '4', '5', '6', '7', '8', '9', '-', '0', 'Enter'].map((b) => key(b))))));
  }
}

async function viewRemote(id) {
  const v = frame({ title: '…', back: '#/activities', backLabel: 'Back' });
  skeleton(v, 5);
  let r;
  try {
    await loadMeta();
    // What was shown before comes at once; it is read again only when
    // not loaded yet (the server keeps the hub's answers too).
    r = await loadRemote(id);
  } catch (e) { errorView(v, e, () => viewRemote(id)); return; }
  const backTo = r.activity ? '#/activities' : '#/devices';
  frame({
    title: r.name, back: backTo, backLabel: r.activity ? 'Activities' : 'Devices', tab: r.activity ? 'activities' : 'devices',
    right: [h('button', { class: 'bar-btn', onclick: () => go(`#/edit/${r.activity ? 'activity' : 'device'}/${id}`) }, 'Edit')],
  });
  const v2 = $('#view');
  const keys = new Map(r.keys.map((k) => [k.button, k]));
  // An activity's name is on its picture.
  $('#bar').classList.toggle('quiet', r.activity);
  if (r.activity) $('#app').style.setProperty('--tint', tintOf(r));

  const sendKey = async (btn, el, long) => {
    S.pressedAt = Date.now();
    el.classList.add('flash');
    const t0 = Date.now();
    try {
      await api('POST', `entities/${id}/press`, { button: btn, long }, { timeout: 30000 });
    } catch (e) { showError(e); } finally {
      setTimeout(() => el.classList.remove('flash'), Math.max(0, 140 - (Date.now() - t0)));
    }
  };

  // key makes a remote key; a key with nothing bound is shown dimmed.
  const key = (btn, label, cls = '') => {
    const k = keys.get(btn);
    const el = keyFace(btn, label, cls, k, r.activity);
    if (!k) { el.disabled = true; return el; }
    // A hold runs the long press when there is one.
    let timer = null; let held = false;
    el.addEventListener('pointerdown', () => {
      held = false;
      if (k.long) timer = setTimeout(() => { held = true; sendKey(btn, el, true); }, 550);
    });
    const cancel = () => { clearTimeout(timer); timer = null; };
    el.addEventListener('pointerup', cancel);
    el.addEventListener('pointerleave', cancel);
    el.addEventListener('click', () => { if (!held) sendKey(btn, el, !k.short); held = false; });
    el.addEventListener('contextmenu', (e) => e.preventDefault());
    return el;
  };

  const box = h('div', { class: 'remote' });
  const body = h('div', { class: 'handset' });
  const side = h('div', { class: 'side' });
  // Power: an activity starts and stops; a device runs its power keys.
  if (r.activity) {
    box.append(h('div', { class: 'hero stage' }, sceneArt(r), h('div', { class: 'words' },
      h('div', { class: 'title' }, r.name.trim()),
      h('div', { class: 'btns' },
        h('button', { class: 'btn lit', onclick: () => setActivity(r, true) }, svgIcon('power'), 'Start'),
        h('button', { class: 'btn glass', onclick: () => setActivity(r, false) }, 'Stop')))));
  } else {
    const pw = [['Power On', 'On'], ['Power', 'Power'], ['Power Off', 'Off']].filter(([b]) => keys.has(b));
    if (pw.length) body.append(h('div', { class: 'pad even' }, pw.map(([b, l]) => key(b, l, 'pw'))));
  }
  layKeys(body, key, (b) => keys.has(b));
  if (body.childNodes.length) box.append(body);
  if (!r.keys.length) {
    box.append(h('div', { class: 'banner' }, 'No keys are set up for this ' + (r.activity ? 'activity' : 'device') + ' yet. Tap Edit to assign them.'));
  }

  const macros = r.macros.filter((m) => m.id !== 198 && m.id !== 199);
  if (macros.length) {
    side.append(h('details', { class: 'more', open: true }, h('summary', {}, 'Macros'), h('div', { class: 'inner chips' },
      macros.map((m) => h('button', { class: 'btn', onclick: () => runMacro(id, m.id, `Running ${m.label}`) }, m.label)))));
  }
  if (!r.activity && r.commands.length) {
    const sendCmd = async (c, el) => {
      el.classList.add('primary');
      try { await api('POST', `entities/${id}/press`, { command: c.id }, { timeout: 30000 }); } catch (e) { showError(e); }
      setTimeout(() => el.classList.remove('primary'), 140);
    };
    side.append(h('details', { class: 'more' }, h('summary', {}, `All commands (${r.commands.length})`), h('div', { class: 'inner chips' },
      r.commands.map((c) => { const b = h('button', { class: 'btn' }, c.label); b.onclick = () => sendCmd(c, b); return b; }))));
  }
  if (r.activity && r.members.length) {
    side.append(h('h2', {}, 'Devices in this activity'), h('div', { class: 'list' }, r.members.map((d) => h('a', { class: 'row', href: `#/remote/${d.id}` },
      iconFor(d.icon, d.name.slice(0, 1)), h('div', { class: 'grow name' }, d.name), h('span', { class: 'chev' }, svgIcon('chev'))))));
  }
  if (!r.activity && r.kind === 'Bluetooth') {
    side.append(h('div', { class: 'btns' }, h('button', { class: 'btn', onclick: () => pairDevice(id, r.name) }, 'Pair again')));
  }
  if (side.childNodes.length) box.append(side);
  v2.append(box);
}

async function pairDevice(id, name) {
  try {
    await busy(`Pairing ${name}: on the device, open its Bluetooth settings and pick “Sofabaton”…`, () =>
      api('POST', `devices/${id}/pair`, {}, { timeout: 150000 }));
    toast(`${name} paired`);
  } catch (e) { showError(e); }
}

// ---------- shared editor parts ----------

function section(title, ...kids) {
  return [h('h2', {}, title), ...kids];
}

function selectEl(options, value, onchange, attrs = {}) {
  const s = h('select', attrs);
  let found = false;
  for (const o of options) {
    if (o.group) {
      const g = h('optgroup', { label: o.group });
      for (const x of o.options) {
        const opt = h('option', { value: x.value }, x.label);
        if (x.value === value) { opt.selected = true; found = true; }
        g.append(opt);
      }
      s.append(g);
    } else {
      const opt = h('option', { value: o.value }, o.label);
      if (o.value === value) { opt.selected = true; found = true; }
      s.append(opt);
    }
  }
  if (!found && value) s.append(h('option', { value, selected: true }, `${value} (missing)`));
  s.addEventListener('change', () => onchange(s.value));
  return s;
}

// lookRows are an entity's icon and color, each chosen from pictures.
function lookRows(draft) {
  const m = S.meta;
  const row = (what, field, list, show) => {
    const el = h('button', { class: 'row look', type: 'button' });
    const draw = () => {
      const cur = list.find((x) => x.id === (draft[field] || 0));
      el.replaceChildren(h('span', { class: 'grow' }, what), cur ? h('span', { class: 'val' }, cur.name) : h('span', { class: 'val' }, 'Not chosen'), cur ? show(cur) : '', h('span', { class: 'chev' }, svgIcon('chev')));
    };
    el.addEventListener('click', async () => {
      let sel = draft[field] || 0;
      const grid = h('div', { class: 'picks' }, list.map((x) => h('button', { type: 'button', class: x.id === sel ? 'on' : '', 'aria-pressed': String(x.id === sel), title: x.name, onclick: (e) => {
        sel = x.id;
        for (const b of grid.children) { const on = b === e.currentTarget; b.classList.toggle('on', on); b.setAttribute('aria-pressed', String(on)); }
      } }, show(x), h('small', {}, x.name))));
      if ((await dialog(`${what} on the remote`, grid, [{ label: 'Cancel', value: false }, { label: 'Done', value: true, cls: 'primary' }])) !== true) return;
      draft[field] = sel;
      draw();
    });
    draw();
    return el;
  };
  return [
    row('Icon', 'Icon', m.icons, (i) => iconFor(i.id, i.name.slice(0, 2))),
    row('Color', 'Color', m.colors, (c) => h('span', { class: 'swatch', style: `background:${c.rgb}` })),
  ];
}

// The kinds of step, each with its icon and color.
const STEP_LOOK = { on: 'power', off: 'power', input: 'input', cmd: 'send', wait: 'clock', fav: 'star' };

// stepMark is a step's icon, on the line that joins a sequence's steps.
function stepMark(kind) {
  return h('span', { class: `mark ${kind}` }, svgIcon(STEP_LOOK[kind]));
}

function addStep(kind, label, onclick) {
  return h('button', { class: `btn small addstep ${kind}`, onclick }, svgIcon(STEP_LOOK[kind]), label);
}

// showTab brings an editor's open tab into view on a narrow screen.
function showTab(v) {
  const seg = v.querySelector('.seg');
  const on = seg && seg.querySelector('.on');
  if (on) seg.scrollLeft = on.offsetLeft - (seg.clientWidth - on.offsetWidth) / 2;
}

// moveIn moves list[i] by d places.
function moveIn(list, i, d) {
  const j = i + d;
  if (j < 0 || j >= list.length) return;
  list.splice(j, 0, list.splice(i, 1)[0]);
}

// dragHandle lets a row of a list be dragged to another place: by touch,
// pen or mouse, the other rows making room as it goes.
function dragHandle(list, i, redraw) {
  const hnd = h('span', { class: 'drag', title: 'Drag to move', 'aria-hidden': 'true' }, svgIcon('drag'));
  hnd.addEventListener('pointerdown', (e) => {
    const row = hnd.closest('.row');
    const rows = [...row.parentElement.children].filter((x) => x.classList.contains('row'));
    if (rows.length < 2 || list.length !== rows.length) return;
    e.preventDefault();
    hnd.setPointerCapture(e.pointerId);
    const from = rows.indexOf(row);
    const rects = rows.map((r) => r.getBoundingClientRect());
    const step = from + 1 < rects.length ? rects[from + 1].top - rects[from].top : rects[from].top - rects[from - 1].top;
    const y0 = e.clientY;
    let to = from;
    row.classList.add('dragging');
    rows.forEach((r) => { if (r !== row) r.classList.add('shifting'); });
    const move = (ev) => {
      const dy = ev.clientY - y0;
      row.style.transform = `translateY(${dy}px)`;
      const mid = rects[from].top + rects[from].height / 2 + dy;
      to = from;
      rects.forEach((rc, k) => {
        // Half over a row takes its place.
        if (k < from && mid < rc.bottom) to = Math.min(to, k);
        if (k > from && mid > rc.top) to = Math.max(to, k);
      });
      rows.forEach((r, k) => {
        if (r === row) return;
        let off = 0;
        if (from < to && k > from && k <= to) off = -step;
        if (from > to && k < from && k >= to) off = step;
        r.style.transform = off ? `translateY(${off}px)` : '';
      });
    };
    const end = () => {
      hnd.removeEventListener('pointermove', move);
      rows.forEach((r) => { r.style.transform = ''; r.classList.remove('shifting', 'dragging'); });
      if (to !== from) {
        const [x] = list.splice(from, 1);
        list.splice(to, 0, x);
        redraw();
      }
    };
    hnd.addEventListener('pointermove', move);
    hnd.addEventListener('pointerup', end, { once: true });
    hnd.addEventListener('pointercancel', end, { once: true });
  });
  return hnd;
}

function rowTools(list, i, redraw, onDelete) {
  return [
    // ▲ and ▼ stay for screen readers and keyboards; touch drags.
    h('button', { class: 'iconbtn sr', disabled: i === 0, 'aria-label': 'Move up', onclick: (e) => { anchorRow(e.currentTarget, -1); moveIn(list, i, -1); redraw(); } }, svgIcon('up')),
    h('button', { class: 'iconbtn sr', disabled: i === list.length - 1, 'aria-label': 'Move down', onclick: (e) => { anchorRow(e.currentTarget, 1); moveIn(list, i, 1); redraw(); } }, svgIcon('down')),
    dragHandle(list, i, redraw),
    h('button', { class: 'iconbtn del', 'aria-label': 'Delete', onclick: () => { if (onDelete) onDelete(); else list.splice(i, 1); redraw(); } }, svgIcon('close')),
  ];
}

// review shows the plan of a change and, once confirmed, applies it.
async function review({ planPath, applyPath, body, what }) {
  let plan;
  try {
    plan = await busy('Checking what will change…', () => api('POST', planPath, body, { timeout: 120000 }));
  } catch (e) { showError(e); return null; }
  if (!plan.changes.length) {
    toast('Nothing to change: the hub already matches.');
    return { nothing: true };
  }
  const changes = plan.changes.filter((c) => !/^sync\b/.test(tidy(c)));
  const ok = await dialog(`Save ${what}?`, h('div', {},
    h('p', {}, 'These changes will be made on the hub, then sent to the remote:'),
    h('ul', { class: 'changes' }, (changes.length ? changes : plan.changes).map((c) => h('li', {}, tidy(c))))), [
    { label: 'Cancel', value: false },
    { label: 'Save to hub', value: true, cls: 'primary' },
  ]);
  if (!ok) return null;
  try {
    const res = await busy('Saving to the hub… (this can take a minute)', () => api('POST', applyPath, body, { timeout: 300000 }));
    invalidate();
    toastUndo('Saved');
    return res;
  } catch (e) {
    invalidate();
    await dialog('Could not save', h('p', {}, e.message), [{ label: 'OK', value: true, cls: 'primary' }]);
    return null;
  }
}

function yamlEditor(v, viewState, onApplyYAML) {
  const ta = h('textarea', { class: 'code', spellcheck: 'false', autocapitalize: 'off', autocorrect: 'off' });
  ta.value = viewState.yaml;
  ta.addEventListener('input', () => { viewState.yaml = ta.value; viewState.yamlDirty = true; });
  v.append(
    h('p', { class: 'hint', style: 'margin-bottom:10px' }, 'The same profile as text, in sbx\'s YAML format (docs/profiles.md). Edit anything, then use it.'),
    ta,
    h('div', { class: 'btns full' }, h('button', { class: 'btn primary', onclick: () => onApplyYAML(ta.value) }, 'Use this text')));
}

// ---------- device editor ----------

const SIGNALS = ['Code', 'Descriptor', 'Data', 'HTTP', 'Hue', 'Roku', 'Sonos'];

function signalTag(c) {
  if (c.Code) return 'IR code';
  if (c.Descriptor) return 'IR';
  if (c.Data) return c.RF ? `RF ${c.RF}` : 'Learned';
  if (c.HTTP) return 'HTTP';
  if (c.Hue) return 'Hue';
  if (c.Roku) return 'Roku';
  if (c.Sonos) return 'Sonos';
  return 'No signal';
}

// renameCommand renames a command and everything that refers to it.
function renameCommand(d, from, to) {
  for (const c of d.Commands) if (c.Name === from) c.Name = to;
  for (const k of Object.values(d.Buttons || {})) {
    if (k.Short === from) k.Short = to;
    if (k.Long === from) k.Long = to;
  }
  if (d.Power) for (const s of [...d.Power.On, ...d.Power.Off]) if (s.Command === from) s.Command = to;
  if (d.Inputs) d.Inputs = d.Inputs.map((x) => (x === from ? to : x));
  for (const m of d.Macros || []) for (const s of m.Steps) if (s.Command === from) s.Command = to;
}

// removeCommand removes a command and what refers to it, saying what
// else it changed.
function removeCommand(d, name) {
  const notes = [];
  d.Commands = d.Commands.filter((c) => c.Name !== name);
  for (const [b, k] of Object.entries(d.Buttons || {})) {
    if (k.Short === name) { delete d.Buttons[b]; notes.push(`key ${b} unassigned`); } else if (k.Long === name) { k.Long = ''; notes.push(`hold on ${b} cleared`); }
  }
  if (d.Power && [...d.Power.On, ...d.Power.Off].some((s) => s.Command === name)) {
    d.Power.On = d.Power.On.filter((s) => s.Command !== name);
    d.Power.Off = d.Power.Off.filter((s) => s.Command !== name);
    if (!d.Power.On.some((s) => s.Command) || !d.Power.Off.some((s) => s.Command)) { d.Power = null; notes.push('power setup cleared'); } else notes.push('removed from power');
  }
  if (d.Inputs && d.Inputs.includes(name)) { d.Inputs = d.Inputs.filter((x) => x !== name); notes.push('removed from inputs'); }
  for (const m of d.Macros || []) {
    const n = m.Steps.length;
    m.Steps = m.Steps.filter((s) => s.Command !== name);
    if (m.Steps.length !== n) notes.push(`removed from macro ${m.Name}`);
  }
  return notes;
}

function emptyCommand(name) {
  return { Name: name, Code: null, IR: null, Descriptor: '', Data: '', HTTP: null, Hue: null, Roku: '', Sonos: null, RF: 0, Comment: '' };
}

function emptyDevice() {
  return {
    Name: '', Brand: '', From: '', ID: 0, Icon: 0, Color: 0, Category: 0,
    IR: { Protocol: 'NEC', System: 0, Device: null, Subdevice: null },
    Bluetooth: null, Hue: null, Roku: null, Sonos: null, MQTT: false,
    Commands: [], Buttons: {}, Power: null, Inputs: null, Macros: null,
  };
}

function parseNum(s) {
  s = String(s).trim();
  if (!s) return NaN;
  return /^0x/i.test(s) ? parseInt(s, 16) : /^[0-9]+$/.test(s) ? parseInt(s, 10) : NaN;
}

// commandDialog edits one command's signal.
async function commandDialog(d, cmd, isNew) {
  const c = clone(cmd);
  const name = h('input', { value: c.Name, autocapitalize: 'words' });
  const kind = h('select', {},
    [['code', `IR code (${d.IR ? d.IR.Protocol : 'needs a protocol'})`], ['descriptor', 'IR descriptor (P:… string)'], ['data', 'Raw data (hex, as learned)'],
      ['http', 'HTTP request'], ['json', 'Other (JSON)'], ...(d.MQTT ? [['none', 'None (sent to Home Assistant over MQTT)']] : [])].map(([v, l]) => h('option', { value: v }, l)));
  kind.value = c.Code ? 'code' : c.Descriptor ? 'descriptor' : c.Data ? 'data' : c.HTTP ? 'http' : (c.Hue || c.Roku || c.Sonos) ? 'json' : d.MQTT ? 'none' : (d.IR ? 'code' : 'descriptor');
  const code = h('input', { value: c.Code ? (c.Code.Decimal ? String(c.Code.Value) : '0x' + c.Code.Value.toString(16).toUpperCase()) : '', placeholder: '0x1A or 26', inputmode: 'text' });
  const desc = h('input', { value: c.Descriptor, placeholder: 'P:NEC R:38400 D:0 S:206 F:26' });
  const data = h('textarea', {}, c.Data || '');
  const http = c.HTTP || { Method: 'GET', URL: '', Headers: null, ContentType: '', Body: '' };
  const method = h('select', {}, ['GET', 'POST', 'PUT', 'DELETE'].map((m) => h('option', { value: m }, m)));
  method.value = http.Method || 'GET';
  const url = h('input', { value: http.URL, placeholder: 'http://192.168.1.20/api', inputmode: 'url', autocapitalize: 'off' });
  const ctype = h('input', { value: http.ContentType || '', placeholder: 'application/json', autocapitalize: 'off' });
  const body = h('textarea', {}, http.Body || '');
  const other = h('textarea', {}, JSON.stringify({ Hue: c.Hue, Roku: c.Roku, Sonos: c.Sonos }, null, 2));
  const comment = h('input', { value: c.Comment || '' });
  const f = (label, el) => h('label', { class: 'field' }, h('span', {}, label), el);
  const parts = {
    code: f('Code', code), descriptor: f('Descriptor', desc), data: f('Data (hex)', data),
    http: h('div', {}, f('Method', method), f('URL', url), f('Content type', ctype), f('Body', body)),
    json: f('Fields (JSON)', other),
    none: h('p', { class: 'hint' }, 'No signal: pressing it tells Home Assistant, which acts on it.'),
  };
  const holder = h('div');
  const show = () => holder.replaceChildren(parts[kind.value]);
  kind.addEventListener('change', show);
  show();
  const err = h('p', { style: 'color:var(--danger)' });
  const check = () => {
    err.textContent = '';
    const n = name.value.trim();
    if (!n) { err.textContent = 'Give it a name.'; return false; }
    if (d.Commands.some((x) => x !== cmd && eqi(x.Name, n))) { err.textContent = `There is already a command named ${n}.`; return false; }
    for (const k of SIGNALS) c[k] = k === 'Descriptor' || k === 'Data' || k === 'Roku' ? '' : null;
    if (kind.value === 'code') {
      const v = parseNum(code.value);
      if (!(v >= 0 && v <= 0xffff)) { err.textContent = 'The code is a number, such as 0x1A or 26.'; return false; }
      if (!d.IR) { err.textContent = 'Set the device\'s IR protocol first (IR settings).'; return false; }
      c.Code = { Value: v, Decimal: !/^0x/i.test(code.value.trim()) };
    } else if (kind.value === 'descriptor') {
      if (!desc.value.trim()) { err.textContent = 'Type the descriptor.'; return false; }
      c.Descriptor = desc.value.trim();
    } else if (kind.value === 'data') {
      const hex = data.value.replace(/\s+/g, '');
      if (!/^([0-9a-f]{2})+$/i.test(hex)) { err.textContent = 'The data is hex bytes.'; return false; }
      c.Data = hex.toLowerCase();
    } else if (kind.value === 'http') {
      if (!/^https?:\/\//i.test(url.value.trim())) { err.textContent = 'The URL starts with http:// or https://.'; return false; }
      c.HTTP = { Method: method.value, URL: url.value.trim(), Headers: http.Headers, ContentType: ctype.value.trim(), Body: body.value };
    } else if (kind.value === 'json') {
      try { Object.assign(c, JSON.parse(other.value)); } catch (e) { err.textContent = 'That is not valid JSON.'; return false; }
    }
    c.Comment = comment.value;
    c.Name = n;
    return true;
  };
  const res = await dialog(isNew ? 'New command' : 'Edit command', h('div', {}, f('Name', name), f('Signal', kind), holder, f('Note', comment), err),
    [{ label: 'Cancel', value: false }, { label: isNew ? 'Add' : 'Done', value: true, cls: 'primary', check }]);
  return res ? c : null;
}

async function editDevice(id, preset) {
  const isNew = id === 0;
  const back = isNew ? '#/devices' : `#/remote/${id}`;
  const v = frame({ title: isNew ? 'New device' : 'Edit device', back, backLabel: 'Cancel', tab: 'devices' });
  skeleton(v, 6);
  let view;
  try {
    await loadMeta();
    view = preset || await api('GET', `devices/${id}/profile`, undefined, { timeout: 120000 });
  } catch (e) { errorView(v, e, () => editDevice(id, preset)); return; }
  // Power on and off are step lists; an older page's form, a command's
  // name each, is read as one step.
  const steps = (x) => (Array.isArray(x) ? x : x ? [{ Command: x, Seconds: 0, Hold: 0 }] : []);
  if (view.profile.Power) view.profile.Power = { On: steps(view.profile.Power.On), Off: steps(view.profile.Power.Off) };
  const original = clone(view.profile);
  const st = { d: clone(view.profile), yaml: view.yaml, yamlDirty: false, tab: 'basics' };
  // Inputs the hub holds with codes of their own (the Sofabaton app's, for
  // a device from its catalog): no command behind them, kept by name.
  const isCmd = (d, x) => d.Commands.some((c) => eqi(c.Name, x));
  st.own = (st.d.Inputs || []).filter((x) => !isCmd(st.d, x));
  if (!st.d.Buttons) st.d.Buttons = {};
  S.dirty = () => !same(st.d, original) || st.yamlDirty || isNew;

  const save = async () => {
    const body = st.tab === 'yaml' ? { yaml: st.yaml, prune: true } : { profile: st.d, prune: true };
    if (isNew) {
      const msg = st.d.Bluetooth ? 'Creating the device, then pairing: on the device, open its Bluetooth settings and pick “Sofabaton”…' : 'Creating the device on the hub…';
      try {
        const res = await busy(msg, () => api('POST', 'devices', body, { timeout: 300000 }));
        S.dirty = null;
        invalidate();
        toast('Device created');
        go(`#/remote/${res.id}`);
      } catch (e) { await dialog('Could not create the device', h('p', {}, e.message), [{ label: 'OK', value: 1, cls: 'primary' }]); }
      return;
    }
    const res = await review({ planPath: `devices/${id}/plan`, applyPath: `devices/${id}/apply`, body, what: st.d.Name || 'device' });
    if (res) { S.dirty = null; go(back); }
  };

  const draw = (top) => (top ? drawNow() : keepScroll(drawNow));
  const drawNow = () => {
    const d = st.d;
    const right = [h('button', { class: 'bar-btn strong', onclick: save }, isNew ? 'Create' : 'Save')];
    const vv = frame({ title: isNew ? 'New device' : d.Name || 'Edit device', back, backLabel: 'Cancel', tab: 'devices', right, keepScroll: true });
    const tabs = [['basics', 'Basics'], ['commands', 'Commands'], ['keys', 'Keys'], ['power', 'Power & inputs'], ['macros', 'Macros'], ['yaml', 'Text']];
    vv.append(h('div', { class: 'seg' }, tabs.map(([t, l]) => h('button', {
      class: st.tab === t ? 'on' : '',
      onclick: async () => {
        if (st.tab === 'yaml' && st.yamlDirty && t !== 'yaml') {
          if (!(await useYAML(st.yaml))) return;
        }
        if (t === 'yaml' && st.tab !== 'yaml') {
          try { st.yaml = (await api('POST', 'parse', { profile: d })).yaml; } catch (e) { showError(e); return; }
        }
        st.tab = t;
        draw(true);
      },
    }, l))));
    showTab(vv);
    ({ basics, commands, keys, power, macros, yaml })[st.tab](vv, d);
  };

  const useYAML = async (text) => {
    try {
      const p = await api('POST', 'parse', { yaml: text });
      st.d = p.profile;
      if (!st.d.Buttons) st.d.Buttons = {};
      st.yaml = p.yaml;
      st.yamlDirty = false;
      return true;
    } catch (e) { showError(e); return false; }
  };

  const basics = (vv, d) => {
    vv.append(...section('Device',
      h('div', { class: 'list' },
        h('div', { class: 'row' }, h('label', {}, 'Name'), h('input', { value: d.Name, placeholder: 'Living Room TV', autocapitalize: 'words', oninput: (e) => { d.Name = e.target.value; } })),
        h('div', { class: 'row' }, h('label', {}, 'Brand'), h('input', { value: d.Brand || '', placeholder: 'Optional', autocapitalize: 'words', oninput: (e) => { d.Brand = e.target.value; } })),
        h('div', { class: 'row' }, h('label', {}, 'Category'), selectEl([{ value: '0', label: 'Keep' }, ...S.meta.categories.map((c) => ({ value: String(c.id), label: c.name }))],
          String(d.Category || 0), (x) => { d.Category = +x; })),
        ...lookRows(d))));
    const kind = d.Bluetooth ? 'Bluetooth' : d.Hue ? 'Philips Hue bridge' : d.Roku ? 'Roku' : d.Sonos ? 'Sonos' : d.MQTT ? 'MQTT' : null;
    if (kind) vv.append(h('p', { class: 'hint' }, `A ${kind} device.`));
    const ir = d.IR;
    vv.append(...section('IR settings',
      h('div', { class: 'list' },
        h('div', { class: 'row' }, h('label', {}, 'Protocol'), selectEl([{ value: '', label: 'None (descriptors or learned)' }, ...S.meta.protocols.map((p) => ({ value: p, label: p }))],
          ir ? ir.Protocol : '', (x) => { d.IR = x ? { Protocol: x, System: ir ? ir.System : 0, Device: ir ? ir.Device : null, Subdevice: ir ? ir.Subdevice : null } : null; draw(); })),
        ir ? h('div', { class: 'row' }, h('label', {}, 'System'), h('input', { value: '0x' + (ir.System || 0).toString(16).toUpperCase().padStart(4, '0'), inputmode: 'text',
          onchange: (e) => { const n = parseNum(e.target.value); if (n >= 0 && n <= 0xffff) ir.System = n; else { toast('System is a number such as 0x00CE', true); e.target.value = '0x' + ir.System.toString(16).toUpperCase(); } } })) : null,
        ir ? h('div', { class: 'row' }, h('label', {}, 'Device'), h('input', { value: ir.Device == null ? '' : ir.Device, placeholder: 'Optional', inputmode: 'numeric',
          onchange: (e) => { const n = parseNum(e.target.value); ir.Device = n >= 0 && n <= 255 ? n : null; } })) : null,
        ir ? h('div', { class: 'row' }, h('label', {}, 'Subdevice'), h('input', { value: ir.Subdevice == null ? '' : ir.Subdevice, placeholder: 'Optional', inputmode: 'numeric',
          onchange: (e) => { const n = parseNum(e.target.value); ir.Subdevice = n >= 0 && n <= 255 ? n : null; } })) : null)),
    h('p', { class: 'hint' }, 'The IR protocol lets commands be given as a short code. NEC uses System; DenonK, Sony and others use Device and Subdevice.'));
    if (!isNew) {
      vv.append(...section('Danger zone', h('div', { class: 'btns' },
        h('button', { class: 'btn danger', onclick: async () => {
          if (!(await confirmBox(`Delete ${original.Name}?`, 'The device, its commands and its place in activities are deleted from the hub. This cannot be undone (unless you have a backup).', 'Delete', true))) return;
          try {
            await busy('Deleting…', () => api('DELETE', `devices/${id}`, undefined, { timeout: 120000 }));
            S.dirty = null; invalidate(); toastUndo('Deleted'); go('#/devices');
          } catch (e) { showError(e); }
        } }, 'Delete device'))));
    }
  };

  // findCodes adds commands of a code file found online to the device.
  const findCodes = async (d) => {
    const res = await irSearch(tidy(d.Brand || d.Name || ''));
    if (!res) return;
    const theirs = res.profile.Commands;
    const boxes = theirs.map((c) => h('input', { type: 'checkbox', checked: false }));
    const taken = (n) => d.Commands.some((x) => eqi(x.Name, n));
    const ok = await dialog(`Add codes from ${res.profile.Name}`, h('div', {},
      h('p', {}, 'Pick the commands to add. A name the device has already gets “(new)” after it, so you can compare them.'),
      h('div', { class: 'list checks' }, theirs.map((c, k) => h('label', { class: 'row' }, boxes[k], h('div', { class: 'grow' }, c.Name, taken(c.Name) ? h('span', { class: 'sub', style: 'color:var(--muted)' }, '  (the device has one)') : null)))),
      res.skipped.length ? h('p', { class: 'hint' }, `${res.skipped.length} of the file's codes cannot be sent by the hub and are left out.`) : null,
      h('p', { class: 'hint' }, res.credit)),
    [{ label: 'Cancel', value: false }, { label: 'Add', value: true, cls: 'primary' }]);
    if (!ok) return;
    let n = 0;
    theirs.forEach((c, k) => {
      if (!boxes[k].checked) return;
      const cmd = clone(c);
      if (taken(cmd.Name)) { let name = `${cmd.Name} (new)`; for (let j = 2; taken(name); j++) name = `${cmd.Name} (new ${j})`; cmd.Name = name; }
      d.Commands.push(cmd); n++;
    });
    if (n) toast(`Added ${n} command${n > 1 ? 's' : ''}: save, then try them from the device's remote`);
    draw();
  };

  const commands = (vv, d) => {
    const redraw = () => draw();
    vv.append(h('div', { class: 'btns', style: 'margin-top:0' },
      h('button', { class: 'btn primary small', onclick: async () => {
        const c = await commandDialog(d, emptyCommand(''), true);
        if (c) { d.Commands.push(c); redraw(); }
      } }, '+ Add command'),
      !isNew ? h('button', { class: 'btn small', onclick: () => learn(d) }, 'Learn from a remote') : null,
      d.MQTT || d.Roku || d.Sonos || d.Hue ? null : h('button', { class: 'btn small', onclick: () => findCodes(d) }, 'Find codes online…')));
    if (!d.Commands.length) { vv.append(h('div', { class: 'empty' }, 'No commands yet.')); return; }
    vv.append(h('p', { class: 'hint', style: 'margin:10px 4px' }, 'In the order the remote lists them. Tap a name to rename it; renaming keeps the keys and macros that use it.'));
    vv.append(h('div', { class: 'list steps' }, d.Commands.map((c, i) => h('div', { class: 'row cmdrow' },
      h('div', { class: 'grow' }, h('input', { value: c.Name, 'aria-label': 'Name', onchange: (e) => {
        const n = e.target.value.trim();
        if (!n || d.Commands.some((x) => x !== c && eqi(x.Name, n))) { toast(n ? `There is already a command named ${n}` : 'A command needs a name', true); e.target.value = c.Name; return; }
        renameCommand(d, c.Name, n);
      } }), h('div', { class: 'sub' }, signalTag(c))),
      !isNew ? h('button', { class: 'iconbtn', title: 'Send it now', 'aria-label': 'Send', onclick: async () => {
        try { await api('POST', `devices/${id}/test`, { profile: d, command: c.Name }, { timeout: 60000 }); toast(`Sent ${c.Name}`); } catch (e) { showError(e); }
      } }, svgIcon('play')) : null,
      h('button', { class: 'iconbtn', 'aria-label': 'Edit', onclick: async () => {
        const n = await commandDialog(d, c, false);
        if (!n) return;
        if (n.Name !== c.Name) renameCommand(d, c.Name, n.Name);
        Object.assign(d.Commands[i], n);
        redraw();
      } }, svgIcon('edit')),
      ...rowTools(d.Commands, i, redraw, () => {
        const notes = removeCommand(d, c.Name);
        if (notes.length) toast(`Removed ${c.Name}: ${notes.join(', ')}`);
      })))));
  };

  const learn = async (d) => {
    if (S.dirty()) {
      if (!(await confirmBox('Save first?', 'Learning adds the command on the hub at once. Your other unsaved changes would be lost: save them first, or discard them.', 'Discard and learn', true))) return;
    }
    const name = h('input', { placeholder: 'Netflix', autocapitalize: 'words' });
    const key = selectEl([{ value: '', label: 'No key' }, ...S.meta.buttons.map((b) => ({ value: b.name, label: b.name }))], '', () => {});
    const band = selectEl([{ value: '0', label: 'IR (most remotes)' }, { value: '433', label: 'RF 433 MHz' }, { value: '315', label: 'RF 315 MHz' }], '0', () => {});
    const f = (l, el) => h('label', { class: 'field' }, h('span', {}, l), el);
    const ok = await dialog('Learn a command', h('div', {}, f('Name', name), f('Assign to key', key), f('Signal', band),
      h('p', { class: 'hint' }, 'After you tap Start, point the other remote at the hub and press the button once, briefly.')),
    [{ label: 'Cancel', value: false }, { label: 'Start', value: true, cls: 'primary', check: () => !!name.value.trim() }]);
    if (!ok) return;
    try {
      const res = await busy('Point the other remote at the hub and press the button once…', () =>
        api('POST', `devices/${id}/learn`, { name: name.value.trim(), key: key.value, rf: +band.value }, { timeout: 150000 }));
      toast(`Learned ${name.value.trim()}` + (res.failures ? ` (after ${res.failures} retries)` : ''));
      S.dirty = null;
      invalidate();
      editDevice(id);
    } catch (e) { showError(e); }
  };

  const cmdOptions = (d, none = '— Nothing —') => [{ value: '', label: none },
    { group: 'Commands', options: d.Commands.map((c) => ({ value: c.Name, label: c.Name })) },
    ...(d.Macros && d.Macros.length ? [{ group: 'Macros', options: d.Macros.map((m) => ({ value: m.Name, label: m.Name })) }] : [])];

  const keys = (vv, d) => keyGrid(vv, d.Buttons, cmdOptions(d), false);

  const inputOptions = (d) => [
    ...(st.own.length ? [{ group: 'Inputs from the Sofabaton app', options: st.own.map((x) => ({ value: x, label: x })) }] : cmdOptions(d).slice(1, 2))];

  // tryPower runs a power sequence now, as it is in the editor: each
  // command sent as the command's Send does, each wait waited here.
  const tryPower = async (d, steps) => {
    try {
      await busy(`Running ${steps.length} step${steps.length === 1 ? '' : 's'}…`, async () => {
        for (const s of steps) {
          if (s.Command) await api('POST', `devices/${id}/test`, { profile: d, command: s.Command }, { timeout: 60000 });
          else await new Promise((r) => setTimeout(r, (s.Seconds || 1) * 1000));
        }
      });
      toast('Ran the steps');
    } catch (e) { showError(e); }
  };

  // power edits the device's power on and off: each a command, or a
  // sequence of commands and waits for a device that takes several steps.
  const power = (vv, d) => {
    const redraw = () => draw();
    const pick = (...names) => { for (const n of names) { const c = d.Commands.find((x) => eqi(x.Name, n)); if (c) return c.Name; } return d.Commands[0] ? d.Commands[0].Name : ''; };
    if (!d.Power) {
      vv.append(...section('Power',
        h('p', { class: 'hint' }, 'Not set up: activities cannot switch this device on and off.'),
        d.Commands.length ? h('div', { class: 'btns' }, h('button', { class: 'btn primary small', onclick: () => {
          d.Power = { On: [{ Command: pick('Power On', 'Power', 'On'), Seconds: 0, Hold: 0 }], Off: [{ Command: pick('Power Off', 'Power', 'Off'), Seconds: 0, Hold: 0 }] };
          redraw();
        } }, 'Set up power')) : null));
    } else {
      const seq = (title, steps) => {
        const kids = [
          h('div', { class: 'list steps' }, steps.map((s, i) => h('div', { class: 'row step' },
            stepMark(s.Command ? 'cmd' : 'wait'),
            h('div', { class: 'fields' },
              selectEl([{ value: 'cmd', label: 'Send' }, { value: 'wait', label: 'Wait' }], s.Command ? 'cmd' : 'wait', (x) => {
                if (x === 'wait') { s.Command = ''; s.Seconds = 1; s.Hold = 0; } else { s.Command = pick('Power'); s.Seconds = 0; } redraw();
              }),
              s.Command !== '' ? selectEl(cmdOptions(d).slice(1, 2), s.Command, (x) => { s.Command = x; })
                : h('input', { type: 'number', min: 1, max: 254, value: s.Seconds || 1, 'aria-label': 'Seconds', onchange: (e) => { s.Seconds = Math.max(1, Math.min(254, Math.round(+e.target.value) || 1)); e.target.value = s.Seconds; } }),
              s.Command !== '' ? null : h('span', { class: 'sub', style: 'flex:0 0 auto;align-self:center;color:var(--muted)' }, 'sec')),
            ...rowTools(steps, i, redraw)))),
          h('div', { class: 'btns' },
            addStep('cmd', 'Add command', () => { steps.push({ Command: pick('Power'), Seconds: 0, Hold: 0 }); redraw(); }),
            addStep('wait', 'Add wait', () => { steps.push({ Command: '', Seconds: 1, Hold: 0 }); redraw(); }),
            isNew ? null : h('button', { class: 'btn small', onclick: () => tryPower(d, steps) }, svgIcon('play'), 'Try')),
        ];
        if (!steps.some((x) => x.Command)) kids.push(h('p', { class: 'hint', style: 'color:var(--danger)' }, 'Add at least one command.'));
        return [h('h2', {}, title), ...kids];
      };
      vv.append(...seq('Power on', d.Power.On), ...seq('Power off', d.Power.Off),
        h('p', { class: 'hint' }, 'Activities run these to switch the device on and off. One command is enough for most devices (a device with one power toggle uses it for both); add more, with waits, for one that takes several steps, such as a projector that asks to press Power again.'),
        h('div', { class: 'btns' }, h('button', { class: 'btn link small', onclick: () => { d.Power = null; redraw(); } }, 'Remove power setup')));
    }
    const inputs = d.Inputs;
    vv.append(...section('Inputs',
      h('div', { class: 'list' },
        h('div', { class: 'row' }, h('label', {}, 'Switches inputs'), selectEl([{ value: 'keep', label: 'Leave as is' }, { value: 'yes', label: 'Yes' }, { value: 'no', label: 'No' }],
          inputs == null ? 'keep' : inputs.length ? 'yes' : 'no', (x) => { d.Inputs = x === 'keep' ? null : x === 'no' ? [] : (d.Inputs && d.Inputs.length ? d.Inputs : []); if (x === 'yes' && !d.Inputs.length && d.Commands.length) d.Inputs.push(d.Commands[0].Name); redraw(); }))),
      inputs && inputs.length ? h('div', { class: 'list steps', style: 'margin-top:10px' }, inputs.map((x, i) => h('div', { class: 'row' },
        stepMark('input'),
        h('div', { class: 'fields' }, selectEl(inputOptions(d), x, (y) => { inputs[i] = y; })),
        ...rowTools(inputs, i, redraw)))) : null,
      inputs && inputs.length ? h('div', { class: 'btns' }, h('button', { class: 'btn small', onclick: () => { inputs.push(st.own.length ? (st.own.find((x) => !inputs.includes(x)) || st.own[0]) : (d.Commands[0] ? d.Commands[0].Name : '')); redraw(); } }, '+ Add input')) : null,
      h('p', { class: 'hint' }, st.own.length
        ? 'The Sofabaton app set these inputs up from its catalog, with codes of their own: they can be reordered or removed, and one removed can be added back. Activities switch the device to one of them.'
        : 'The commands that pick each input. Activities switch the device to one of them.')));
  };

  const macros = (vv, d) => {
    const redraw = () => draw();
    vv.append(h('p', { class: 'hint', style: 'margin:0 4px 10px' }, 'A device\'s macros run several of its commands in a row. Every activity with the device gets them.'));
    for (const [mi, m] of (d.Macros || []).entries()) {
      vv.append(h('h2', {}, h('input', { value: m.Name, style: 'border:0;background:none;font:inherit;color:inherit;text-transform:none;width:60%',
        onchange: (e) => { const n = e.target.value.trim(); if (n) { renameCommand(d, m.Name, n); m.Name = n; } else e.target.value = m.Name; } }),
      h('button', { class: 'btn link small', style: 'float:right', onclick: () => {
        d.Macros.splice(mi, 1);
        for (const [b, k] of Object.entries(d.Buttons)) if (k.Short === m.Name) delete d.Buttons[b];
        if (!d.Macros.length) d.Macros = original.Macros == null ? null : [];
        redraw();
      } }, 'Delete')));
      vv.append(h('div', { class: 'list steps' }, m.Steps.map((s, i) => h('div', { class: 'row step' },
        stepMark(s.Command ? 'cmd' : 'wait'),
        h('div', { class: 'fields' },
          selectEl([{ value: 'cmd', label: 'Send' }, { value: 'wait', label: 'Wait' }], s.Command ? 'cmd' : 'wait', (x) => {
            if (x === 'wait') { s.Command = ''; s.Seconds = 1; } else { s.Command = d.Commands[0] ? d.Commands[0].Name : ''; s.Seconds = 0; } redraw();
          }),
          s.Command !== '' ? selectEl(cmdOptions(d).slice(1, 2), s.Command, (x) => { s.Command = x; })
            : h('input', { type: 'number', min: 1, max: 254, value: s.Seconds || 1, onchange: (e) => { s.Seconds = Math.max(1, Math.min(254, +e.target.value || 1)); } })),
        ...rowTools(m.Steps, i, redraw)))));
      vv.append(h('div', { class: 'btns' },
        addStep('cmd', 'Add command', () => { m.Steps.push({ Command: d.Commands[0] ? d.Commands[0].Name : '', Seconds: 0, Hold: 0 }); redraw(); }),
        addStep('wait', 'Add wait', () => { m.Steps.push({ Command: '', Seconds: 1, Hold: 0 }); redraw(); })));
    }
    vv.append(h('div', { class: 'btns' }, h('button', { class: 'btn primary small', onclick: async () => {
      const n = await promptBox('New macro', 'Name', '', 'Add');
      if (!n) return;
      if (d.Commands.some((c) => eqi(c.Name, n)) || (d.Macros || []).some((m) => eqi(m.Name, n))) { toast(`${n} is taken`, true); return; }
      d.Macros = d.Macros || [];
      d.Macros.push({ Name: n, Steps: [] });
      redraw();
    } }, '+ New macro')));
  };

  const yaml = (vv) => yamlEditor(vv, st, async (text) => { if (await useYAML(text)) { toast('Profile updated: review the other tabs, then Save.'); } });

  draw();
}

// keyGrid edits a keymap on a picture of the remote: tapping a key asks
// what a press and a hold of it run.
function keyGrid(vv, buttons, options, activity) {
  const known = new Set(S.meta.buttons.map((b) => b.name));
  const names = { 'Vol+': 'Volume up', 'Vol-': 'Volume down', 'Ch+': 'Channel up', 'Ch-': 'Channel down', '-': 'Dash' };
  const body = h('div', { class: 'handset editing' });
  let padOpen = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '0', '-', 'Enter'].some((b) => buttons[b]);

  const edit = async (btn) => {
    const cur = buttons[btn] || { Short: '', Long: '' };
    // Press and hold are each optional: a key can run something on a
    // hold only (the lights on the colors, say).
    let short = cur.Short || ''; let long = cur.Long || '';
    const pick = (v, set) => selectEl([{ value: '', label: 'Nothing' }, ...options.slice(1)], v, set);
    const res = await dialog(names[btn] || (/^[A-C0-9]$/.test(btn) ? `Key ${btn}` : btn), h('div', {},
      h('label', { class: 'field' }, h('span', {}, 'When pressed'), pick(short, (x) => { short = x; })),
      h('label', { class: 'field' }, h('span', {}, 'When held'), pick(long, (x) => { long = x; }))), [
      ...(buttons[btn] ? [{ label: 'Clear', value: 'clear', cls: 'danger' }] : []),
      { label: 'Cancel', value: null }, { label: 'Done', value: 'ok', cls: 'primary' }]);
    if (!res) return;
    if (res === 'clear' || (!short && !long)) delete buttons[btn]; else buttons[btn] = { ...cur, Short: short, Long: long };
    draw();
    const again = [...body.querySelectorAll('.key')].find((el) => el.dataset.key === btn);
    if (again) again.focus({ preventScroll: true });
  };
  const key = (btn, label, cls = '') => {
    if (!known.has(btn)) return h('span');
    const b = buttons[btn];
    const el = keyFace(btn, label, cls, b ? { short: b.Short, long: b.Long } : null, activity);
    el.dataset.key = btn;
    if (!b) {
      el.title = 'Nothing set: tap to choose';
      const does = el.querySelector('.does');
      if (does) does.append(h('small', {}, 'Not set'));
    }
    el.addEventListener('click', () => edit(btn));
    return el;
  };
  const draw = () => {
    body.replaceChildren(h('div', { class: 'pad even' }, key('Power On', 'On'), key('Power', 'Power'), key('Power Off', 'Off')));
    layKeys(body, key, (b) => known.has(b));
    const pad = body.querySelector('details');
    if (pad) { pad.open = padOpen; pad.addEventListener('toggle', () => { padOpen = pad.open; }); }
  };
  draw();
  vv.append(h('p', { class: 'hint center' }, 'Tap a button to choose what it does. Faded ones do nothing yet.'), body);
}

// ---------- activity editor ----------

const STEP = { command: 0, wait: 1, on: 2, off: 3, input: 4 };

// namesFor adds to infos the commands and inputs of the named devices it
// lacks, for the pickers: two quick reads a device.
async function namesFor(infos, names) {
  const ov = await loadOverview();
  for (const n of names) {
    if (Object.keys(infos).some((k) => eqi(k, n))) continue;
    const d = ov.devices.find((x) => eqi(x.name, n));
    if (!d) continue;
    try {
      const r = await api('GET', `devices/${d.id}/names`, undefined, { timeout: 45000 });
      infos[d.name] = { commands: r.commands.map((label) => ({ label })), inputs: r.inputs };
    } catch (e) { infos[d.name] = { commands: [], inputs: [] }; }
  }
  return infos;
}

function defaultSequences(a) {
  a.PowerOn = a.Devices.map((m) => ({ Kind: STEP.on, Device: m.Device, Command: '', Seconds: 0, Hold: 0 }));
  for (const m of a.Devices) if (m.Input) a.PowerOn.push({ Kind: STEP.input, Device: m.Device, Command: '', Seconds: 0, Hold: 0 });
  a.PowerOff = a.Devices.slice().reverse().map((m) => ({ Kind: STEP.off, Device: m.Device, Command: '', Seconds: 0, Hold: 0 }));
}

function emptyActivity(name, devices) {
  const a = { Name: name, ID: 0, Icon: 0, Color: 0, Devices: devices.map((d) => ({ Device: d, Input: '' })), Buttons: {}, PowerOn: [], PowerOff: [], Macros: null, Favorites: null };
  defaultSequences(a);
  return a;
}

async function newActivity() {
  const v = frame({ title: 'New activity', back: '#/activities', backLabel: 'Cancel', tab: 'activities' });
  skeleton(v);
  await loadMeta();
  const ov = await loadOverview(true);
  const name = h('input', { placeholder: 'Watch TV', autocapitalize: 'words' });
  const picks = new Set();
  v.replaceChildren(
    h('div', { class: 'list' }, h('div', { class: 'row' }, h('label', {}, 'Name'), name)),
    h('h2', {}, 'Devices it uses'),
    ov.devices.length ? h('div', { class: 'list' }, ov.devices.map((d) => {
      const cb = h('input', { type: 'checkbox', onchange: () => { if (cb.checked) picks.add(d.name); else picks.delete(d.name); } });
      return h('label', { class: 'row' }, iconFor(d.icon, d.name.slice(0, 1)), h('div', { class: 'grow name' }, d.name), cb);
    })) : h('div', { class: 'banner warn' }, 'Add a device first: activities run devices\' commands.'),
    h('p', { class: 'hint' }, 'Next you set the inputs, the start and stop sequences, and the keys.'),
    h('div', { class: 'btns full' }, h('button', { class: 'btn primary', onclick: () => {
      const n = name.value.trim();
      if (!n) { toast('Give the activity a name', true); return; }
      if (ov.activities.some((a) => eqi(a.name, n))) { toast(`There is already an activity named ${n}`, true); return; }
      if (!picks.size) { toast('Pick at least one device', true); return; }
      const order = ov.devices.map((d) => d.name).filter((x) => picks.has(x));
      editActivity(0, { profile: emptyActivity(n, order), yaml: '' });
    } }, 'Next')));
}

async function editActivity(id, preset) {
  const isNew = id === 0;
  const back = isNew ? '#/activities' : `#/remote/${id}`;
  const v = frame({ title: isNew ? 'New activity' : 'Edit activity', back, backLabel: 'Cancel', tab: 'activities' });
  skeleton(v, 6);
  let view; let infos; const allDevices = []; const devIcon = new Map();
  try {
    await loadMeta();
    view = preset || await api('GET', `activities/${id}/profile`, undefined, { timeout: 120000 });
    // The editor gets its devices' commands and inputs with the activity;
    // other devices' are read when one is added.
    infos = {};
    for (const [n, x] of Object.entries(view.devices || {})) infos[n] = { commands: x.commands.map((label) => ({ label })), inputs: x.inputs };
    await namesFor(infos, view.profile.Devices.map((m) => m.Device));
    for (const d of (await loadOverview()).devices) { allDevices.push(d.name); devIcon.set(d.name.toLowerCase(), d.icon); }
  } catch (e) { errorView(v, e, () => editActivity(id, preset)); return; }
  const original = clone(view.profile);
  const st = { a: clone(view.profile), yaml: view.yaml, yamlDirty: false, tab: isNew ? 'devices' : 'start' };
  const a0 = st.a;
  a0.Buttons = a0.Buttons || {};
  a0.PowerOn = a0.PowerOn || [];
  a0.PowerOff = a0.PowerOff || [];
  S.dirty = () => !same(st.a, original) || st.yamlDirty || isNew;

  const devNames = () => st.a.Devices.map((m) => m.Device);
  const info = (dev) => infos[Object.keys(infos).find((k) => eqi(k, dev))] || { commands: [], inputs: [], macros: [] };
  const cmdNames = (dev) => info(dev).commands.map((c) => c.label);

  // targetOptions are what a key or a macro step can run: the devices'
  // commands ("Device: Command") and the activity's macros.
  const targetOptions = (none = '— Nothing —', withMacros = true) => [{ value: '', label: none },
    ...devNames().map((dn) => ({ group: dn, options: cmdNames(dn).map((c) => ({ value: `${dn}: ${c}`, label: c })) })),
    ...(withMacros && st.a.Macros && st.a.Macros.length ? [{ group: 'This activity\'s macros', options: st.a.Macros.map((m) => ({ value: m.Name, label: m.Name })) }] : [])];

  const save = async () => {
    const body = st.tab === 'yaml' ? { yaml: st.yaml, prune: true } : { profile: st.a, prune: true };
    if (isNew) {
      try {
        const res = await busy('Creating the activity on the hub… (this can take a minute)', () => api('POST', 'activities', body, { timeout: 300000 }));
        S.dirty = null; invalidate(); toast('Activity created'); go(`#/remote/${res.id}`);
      } catch (e) { await dialog('Could not create the activity', h('p', {}, e.message), [{ label: 'OK', value: 1, cls: 'primary' }]); }
      return;
    }
    const res = await review({ planPath: `activities/${id}/plan`, applyPath: `activities/${id}/apply`, body, what: st.a.Name || 'activity' });
    if (res) { S.dirty = null; go(back); }
  };

  const useYAML = async (text) => {
    try {
      const p = await api('POST', 'parse', { yaml: text, activity: true });
      st.a = p.profile;
      st.a.Buttons = st.a.Buttons || {}; st.a.PowerOn = st.a.PowerOn || []; st.a.PowerOff = st.a.PowerOff || [];
      st.yaml = p.yaml; st.yamlDirty = false;
      return true;
    } catch (e) { showError(e); return false; }
  };

  const draw = (top) => (top ? drawNow() : keepScroll(drawNow));
  const drawNow = () => {
    const a = st.a;
    const vv = frame({ title: isNew ? 'New activity' : a.Name || 'Edit activity', back, backLabel: 'Cancel', tab: 'activities', keepScroll: true,
      right: [h('button', { class: 'bar-btn strong', onclick: save }, isNew ? 'Create' : 'Save')] });
    $('#app').style.setProperty('--tint', tintOf({ name: a.Name, icon: a.Icon }));
    const tabs = [['devices', 'Devices'], ['start', 'Start'], ['stop', 'Stop'], ['keys', 'Keys'], ['macros', 'Macros'], ['basics', 'More'], ['yaml', 'Text']];
    vv.append(h('div', { class: 'seg' }, tabs.map(([t, l]) => h('button', {
      class: st.tab === t ? 'on' : '',
      onclick: async () => {
        if (st.tab === 'yaml' && st.yamlDirty && t !== 'yaml' && !(await useYAML(st.yaml))) return;
        if (t === 'yaml' && st.tab !== 'yaml') {
          try { st.yaml = (await api('POST', 'parse', { profile: a, activity: true })).yaml; } catch (e) { showError(e); return; }
        }
        st.tab = t; draw(true);
      },
    }, l))));
    showTab(vv);
    ({
      devices, keys: (x) => { keyGrid(x, a.Buttons, targetOptions(), true); x.append(h('div', { class: 'btns center' }, h('button', { class: 'btn small', onclick: copyKeys }, 'Copy keys from…'))); },
      start: (x) => sequence(x, a.PowerOn, 'Start sequence', 'Runs when the activity starts, in order.'),
      stop: (x) => sequence(x, a.PowerOff, 'Stop sequence', 'Runs when the activity stops, or another one starts.'),
      macros, basics, yaml: (x) => yamlEditor(x, st, async (text) => { if (await useYAML(text)) toast('Profile updated: review the other tabs, then Save.'); }),
    })[st.tab](vv);
  };

  const devices = (vv) => {
    const a = st.a;
    const redraw = () => draw();
    vv.append(h('div', { class: 'list' }, a.Devices.map((m, i) => {
      const ins = info(m.Device).inputs;
      return h('div', { class: 'row', style: 'flex-wrap:wrap' },
        iconFor(devIcon.get(m.Device.toLowerCase()), m.Device.slice(0, 1)),
        h('div', { class: 'grow name' }, m.Device),
        ...rowTools(a.Devices, i, redraw, () => removeMember(a, m.Device)),
        h('div', { style: 'flex-basis:100%;display:flex;gap:8px;align-items:center' }, h('span', { class: 'sub', style: 'color:var(--muted);font-size:13px' }, 'Input'),
          ins.length ? selectEl([{ value: '', label: 'Don\'t switch' }, ...ins.map((x) => ({ value: x, label: x }))], m.Input || '', (x) => { m.Input = x; syncInputSteps(a); redraw(); })
            : h('span', { class: 'sub', style: 'color:var(--muted);font-size:13px' }, 'This device has no inputs set up')));
    })));
    const others = allDevices.filter((n) => !devNames().some((x) => eqi(x, n)));
    if (others.length) {
      vv.append(h('div', { class: 'btns' }, selectEl([{ value: '', label: '+ Add a device…' }, ...others.map((n) => ({ value: n, label: n }))], '', async (x) => {
        if (!x) return;
        await busy(`Reading ${x}'s commands…`, () => namesFor(infos, [x]));
        a.Devices.push({ Device: x, Input: '' });
        a.PowerOn.unshift({ Kind: STEP.on, Device: x, Command: '', Seconds: 0, Hold: 0 });
        a.PowerOff.push({ Kind: STEP.off, Device: x, Command: '', Seconds: 0, Hold: 0 });
        toast(`Added ${x}, with power on and off steps`);
        redraw();
      }, { class: 'btn small' })));
    }
    vv.append(h('p', { class: 'hint' }, 'Removing a device also removes its steps and keys from this activity.'),
      h('div', { class: 'btns' }, h('button', { class: 'btn small', onclick: async () => {
        if (!(await confirmBox('Rebuild sequences?', 'Replace the start and stop sequences with: power on every device, then switch inputs; and power them off in reverse order.', 'Rebuild'))) return;
        defaultSequences(a); toast('Start and stop sequences rebuilt'); redraw();
      } }, 'Rebuild start & stop sequences')));
  };

  // syncInputSteps adds an input step for a device given an input, and
  // removes it for one that no longer has one.
  const syncInputSteps = (a) => {
    for (const m of a.Devices) {
      const has = a.PowerOn.some((s) => s.Kind === STEP.input && eqi(s.Device, m.Device));
      if (m.Input && !has) a.PowerOn.push({ Kind: STEP.input, Device: m.Device, Command: '', Seconds: 0, Hold: 0 });
      if (!m.Input && has) a.PowerOn = a.PowerOn.filter((s) => !(s.Kind === STEP.input && eqi(s.Device, m.Device)));
    }
  };

  const removeMember = (a, dev) => {
    const prefix = dev.toLowerCase() + ':';
    a.Devices = a.Devices.filter((m) => !eqi(m.Device, dev));
    const keep = (s) => !eqi(s.Device, dev);
    a.PowerOn = a.PowerOn.filter(keep);
    a.PowerOff = a.PowerOff.filter(keep);
    for (const m of a.Macros || []) m.Steps = m.Steps.filter(keep);
    for (const [b, k] of Object.entries(a.Buttons)) {
      if (k.Short.toLowerCase().startsWith(prefix)) delete a.Buttons[b];
      else if (k.Long && k.Long.toLowerCase().startsWith(prefix)) k.Long = '';
    }
    if (a.Favorites) a.Favorites = a.Favorites.filter((f) => !f.toLowerCase().startsWith(prefix));
    toast(`Removed ${dev} and its steps and keys`);
  };

  // sequence edits a list of steps: a start, stop or macro sequence.
  const sequence = (vv, steps, title, hint) => {
    const a = st.a;
    const redraw = () => draw();
    if (title) vv.append(h('p', { class: 'hint', style: 'margin:0 4px 10px' }, hint));
    if (!steps.length) vv.append(h('div', { class: 'empty', style: 'padding:16px' }, 'No steps.'));
    else {
      vv.append(h('div', { class: 'list steps' }, steps.map((s, i) => {
        const kindSel = selectEl([
          { value: String(STEP.on), label: 'Power on' }, { value: String(STEP.off), label: 'Power off' },
          { value: String(STEP.input), label: 'Switch input' }, { value: String(STEP.command), label: 'Send command' },
          { value: String(STEP.wait), label: 'Wait' }], String(s.Kind), (x) => {
          s.Kind = +x;
          if (s.Kind === STEP.wait) { s.Seconds = s.Seconds || 1; s.Device = ''; s.Command = ''; } else {
            s.Seconds = 0; s.Device = s.Device || devNames()[0] || '';
            s.Command = s.Kind === STEP.command ? (cmdNames(s.Device)[0] || '') : '';
          }
          redraw();
        });
        const fields = [kindSel];
        if (s.Kind === STEP.wait) {
          fields.push(h('input', { type: 'number', min: 1, max: 254, value: s.Seconds || 1, 'aria-label': 'Seconds',
            onchange: (e) => { s.Seconds = Math.max(1, Math.min(254, Math.round(+e.target.value) || 1)); e.target.value = s.Seconds; } }), h('span', { class: 'sub', style: 'flex:0 0 auto;align-self:center;color:var(--muted)' }, 'sec'));
        } else {
          fields.push(selectEl(devNames().map((n) => ({ value: n, label: n })), s.Device, (x) => {
            s.Device = x; if (s.Kind === STEP.command) s.Command = cmdNames(x)[0] || ''; redraw();
          }));
          if (s.Kind === STEP.command) fields.push(selectEl(cmdNames(s.Device).map((c) => ({ value: c, label: c })), s.Command, (x) => { s.Command = x; }));
          if (s.Kind === STEP.input) {
            const m = a.Devices.find((x) => eqi(x.Device, s.Device));
            if (!m || !m.Input) fields.push(h('span', { class: 'sub', style: 'color:var(--danger);font-size:13px;align-self:center' }, 'Pick its input in Devices'));
          }
        }
        const tryIt = isNew || s.Kind === STEP.wait ? null : h('button', { class: 'iconbtn try', 'aria-label': 'Try this step', title: 'Try this step now', onclick: () => trySteps([s]) }, svgIcon('play'));
        return h('div', { class: 'row step' }, stepMark(['cmd', 'wait', 'on', 'off', 'input'][s.Kind]), h('div', { class: 'fields' }, fields), tryIt, ...rowTools(steps, i, redraw));
      })));
    }
    const add = (step) => { steps.push(step); redraw(); };
    const first = devNames()[0] || '';
    vv.append(h('div', { class: 'btns' },
      isNew || !steps.length ? null : h('button', { class: 'btn small', onclick: () => trySteps(steps) }, svgIcon('play'), 'Run all steps'),
      h('button', { class: 'btn small', onclick: () => copySteps(steps) }, 'Copy steps from…')));
    vv.append(h('h3', {}, 'Add a step'), h('div', { class: 'btns' },
      addStep('on', 'Power on', () => add({ Kind: STEP.on, Device: first, Command: '', Seconds: 0, Hold: 0 })),
      addStep('off', 'Power off', () => add({ Kind: STEP.off, Device: first, Command: '', Seconds: 0, Hold: 0 })),
      addStep('cmd', 'Command', () => add({ Kind: STEP.command, Device: first, Command: cmdNames(first)[0] || '', Seconds: 0, Hold: 0 })),
      addStep('input', 'Input', () => add({ Kind: STEP.input, Device: first, Command: '', Seconds: 0, Hold: 0 })),
      addStep('wait', 'Wait', () => add({ Kind: STEP.wait, Device: '', Command: '', Seconds: 1, Hold: 0 }))));
  };

  // trySteps runs steps now, as they are in the editor, before saving.
  const trySteps = async (steps) => {
    const what = steps.length === 1 ? 'Sending the step…' : `Running ${steps.length} steps…`;
    try {
      await busy(what, () => api('POST', `activities/${id}/run`, { profile: st.a, steps }, { timeout: 120000 }));
      toast(steps.length === 1 ? 'Sent' : 'Ran the steps');
    } catch (e) { showError(e); }
  };

  // others are the other activities, to copy from.
  const otherActivities = async () => (await loadOverview()).activities.filter((x) => x.id !== id);

  // ensureMembers adds the devices steps or keys of another activity use
  // that this one lacks.
  const ensureMembers = async (names) => {
    const missing = [...new Set(names.filter((n) => n && !devNames().some((x) => eqi(x, n))))];
    if (!missing.length) return [];
    await namesFor(infos, missing);
    for (const n of missing) st.a.Devices.push({ Device: n, Input: '' });
    return missing;
  };

  // pickFrom asks which activity to copy from, and reads it.
  const pickFrom = async (title, extra) => {
    const acts = await otherActivities();
    if (!acts.length) { toast('There is no other activity to copy from'); return null; }
    const sel = selectEl(acts.map((x) => ({ value: String(x.id), label: x.name.trim() })), String(acts[0].id), () => {});
    const ok = await dialog(title, h('div', {}, h('label', { class: 'field' }, h('span', {}, 'From'), sel), extra || null), [{ label: 'Cancel', value: false }, { label: 'Next', value: true, cls: 'primary' }]);
    if (!ok) return null;
    try {
      const p = await busy('Reading the activity…', () => api('GET', `activities/${sel.value}/profile`, undefined, { timeout: 120000 }));
      for (const [n, x] of Object.entries(p.devices || {})) if (!infos[n]) infos[n] = { commands: x.commands.map((label) => ({ label })), inputs: x.inputs };
      return p.profile;
    } catch (e) { showError(e); return null; }
  };

  // checklist asks which of items to take.
  const checklist = async (title, intro, items) => {
    const boxes = items.map((it) => h('input', { type: 'checkbox', checked: true }));
    // Items with a group are listed under its heading, with a box that
    // ticks or clears the whole group.
    const rows = [];
    items.forEach((it, k) => {
      if (it.group != null && (k === 0 || items[k - 1].group !== it.group)) {
        const mine = items.map((x, j) => (x.group === it.group ? j : -1)).filter((j) => j >= 0);
        const all = h('input', { type: 'checkbox', checked: true, onchange: (e) => mine.forEach((j) => { boxes[j].checked = e.target.checked; }) });
        rows.push(h('label', { class: 'row group' }, all, h('div', { class: 'grow' }, it.group)));
      }
      rows.push(h('label', { class: 'row' + (it.group != null ? ' sub' : '') }, boxes[k], h('div', { class: 'grow' }, it.label)));
    });
    const ok = await dialog(title, h('div', {}, h('p', {}, intro),
      h('div', { class: 'list checks' }, rows)),
    [{ label: 'Cancel', value: false }, { label: 'Copy', value: true, cls: 'primary' }]);
    return ok ? items.filter((_, k) => boxes[k].checked) : null;
  };

  const stepLabel = (s) => (s.Kind === STEP.wait ? `Wait ${s.Seconds} s`
    : s.Kind === STEP.on ? `Power on ${s.Device}` : s.Kind === STEP.off ? `Power off ${s.Device}`
      : s.Kind === STEP.input ? `Switch ${s.Device}'s input` : `${s.Device}: ${s.Command}`);

  const copySteps = async (steps) => {
    const from = await pickFrom('Copy steps');
    if (!from) return;
    const groups = [['Start', from.PowerOn || []], ['Stop', from.PowerOff || []], ...(from.Macros || []).map((m) => [m.Name, m.Steps || []])];
    const items = [];
    for (const [g, list] of groups) for (const s of list) items.push({ label: `${g}: ${stepLabel(s)}`, step: s });
    if (!items.length) { toast(`${from.Name.trim()} has no steps`); return; }
    const picked = await checklist('Copy steps', `Pick the steps of ${from.Name.trim()} to add at the end:`, items);
    if (!picked || !picked.length) return;
    const added = await ensureMembers(picked.map((x) => x.step.Device));
    for (const x of picked) {
      steps.push(clone(x.step));
      if (x.step.Kind === STEP.input) {
        const theirs = (from.Devices || []).find((m) => eqi(m.Device, x.step.Device));
        const mine = st.a.Devices.find((m) => eqi(m.Device, x.step.Device));
        if (theirs && mine && !mine.Input) mine.Input = theirs.Input;
      }
    }
    toast(`Copied ${picked.length} step${picked.length > 1 ? 's' : ''}${added.length ? `, and added ${added.join(', ')} to the devices` : ''}`);
    draw();
  };

  const copyKeys = async () => {
    let mode = 'both';
    const modeSel = selectEl([{ value: 'both', label: 'Press and hold' }, { value: 'hold', label: 'Hold only (keeps this activity\'s presses)' }, { value: 'press', label: 'Press only (keeps this activity\'s holds)' }], mode, (x) => { mode = x; });
    const from = await pickFrom('Copy keys', h('label', { class: 'field', style: 'margin-top:12px' }, h('span', {}, 'Copy'), modeSel));
    if (!from) return;
    const theirMacros = new Set((from.Macros || []).map((m) => m.Name.toLowerCase()));
    const order = S.meta.buttons.map((x) => x.name);
    const devOf = (t) => (t && t.includes(': ') ? t.split(': ')[0] : '');
    const short = (t) => (t ? t.replace(/^[^:]+: /, '') : 'nothing');
    // What each key gives, by the mode: a press, a hold, or both.
    const take = (k) => (mode === 'hold' ? k.Long : mode === 'press' ? k.Short : k.Short || k.Long);
    // Listed by device (of the press, or for holds only of the hold), the
    // activity's macros last; in each, in the remote's order of keys.
    const groupOf = (t) => (theirMacros.has(t.toLowerCase()) ? '\uffffMacros' : devOf(t) || t);
    const items = Object.entries(from.Buttons || {}).filter(([, k]) => take(k)).map(([b, k]) => {
      const label = mode === 'hold' ? `${b}: hold ${short(k.Long)}`
        : mode === 'press' ? `${b}: ${short(k.Short)}`
          : `${b}: ${k.Short ? short(k.Short) : 'nothing'}${k.Long ? ` (hold: ${k.Long})` : ''}`;
      return { label, b, k, group: groupOf(take(k)) };
    }).sort((x, y) => x.group.localeCompare(y.group) || order.indexOf(x.b) - order.indexOf(y.b))
      .map((x) => ({ ...x, group: x.group.replace('\uffff', '') }));
    if (!items.length) { toast(`${from.Name.trim()} has no ${mode === 'hold' ? 'holds' : mode === 'press' ? 'presses' : 'keys'} to copy`); return; }
    const what = mode === 'hold' ? 'holds' : mode === 'press' ? 'presses' : 'keys';
    const picked = await checklist('Copy keys', `Pick the ${what} of ${from.Name.trim()} to copy; they replace this activity's ${what} on the same keys. Keys that run its macros copy the macros too.`, items);
    if (!picked || !picked.length) return;
    const used = (k) => (mode === 'hold' ? [k.Long] : mode === 'press' ? [k.Short] : [k.Short, k.Long]);
    const macroNames = new Set();
    for (const x of picked) for (const t of used(x.k)) if (t && theirMacros.has(t.toLowerCase())) macroNames.add(t.toLowerCase());
    const macrosCopied = (from.Macros || []).filter((m) => macroNames.has(m.Name.toLowerCase()));
    const added = await ensureMembers([...picked.flatMap((x) => used(x.k).map(devOf)), ...macrosCopied.flatMap((m) => m.Steps.map((s) => s.Device))]);
    for (const m of macrosCopied) {
      st.a.Macros = st.a.Macros || [];
      const k = st.a.Macros.findIndex((x) => eqi(x.Name, m.Name));
      if (k >= 0) st.a.Macros[k] = clone(m); else st.a.Macros.push(clone(m));
    }
    for (const x of picked) {
      const cur = st.a.Buttons[x.b] || { Short: '', Long: '' };
      const next = mode === 'hold' ? { Short: cur.Short, Long: x.k.Long } : mode === 'press' ? { Short: x.k.Short, Long: cur.Long || '' } : clone(x.k);
      st.a.Buttons[x.b] = next;
    }
    toast(`Copied ${picked.length} ${what.replace(/s$/, '')}${picked.length > 1 ? 's' : ''}${added.length ? `, and added ${added.join(', ')} to the devices` : ''}`);
    draw();
  };

  const macros = (vv) => {
    const a = st.a;
    const redraw = () => draw();
    vv.append(h('p', { class: 'hint', style: 'margin:0 4px 10px' }, 'Macros run several commands in a row, from a key or the remote\'s list.'));
    for (const [mi, m] of (a.Macros || []).entries()) {
      vv.append(h('h2', {}, h('input', { value: m.Name, style: 'border:0;background:none;font:inherit;color:inherit;text-transform:none;width:60%',
        onchange: (e) => {
          const n = e.target.value.trim();
          if (!n) { e.target.value = m.Name; return; }
          for (const k of Object.values(a.Buttons)) { if (k.Short === m.Name) k.Short = n; if (k.Long === m.Name) k.Long = n; }
          m.Name = n;
        } }),
      h('button', { class: 'btn link small', style: 'float:right', onclick: () => {
        a.Macros.splice(mi, 1);
        for (const [b, k] of Object.entries(a.Buttons)) { if (k.Short === m.Name) delete a.Buttons[b]; else if (k.Long === m.Name) k.Long = ''; }
        if (!a.Macros.length) a.Macros = null;
        redraw();
      } }, 'Delete')));
      sequence(vv, m.Steps);
    }
    vv.append(h('div', { class: 'btns' }, h('button', { class: 'btn primary small', onclick: async () => {
      const n = await promptBox('New macro', 'Name', '', 'Add');
      if (!n) return;
      if ((a.Macros || []).some((m) => eqi(m.Name, n))) { toast(`${n} is taken`, true); return; }
      a.Macros = a.Macros || [];
      a.Macros.push({ Name: n, Steps: [] });
      redraw();
    } }, '+ New macro')));

    vv.append(h('h2', {}, 'Favorites'), h('p', { class: 'hint', style: 'margin:0 4px 10px' }, 'Commands on the remote\'s list for this activity.'));
    const favs = a.Favorites || [];
    if (favs.length) {
      vv.append(h('div', { class: 'list steps' }, favs.map((f, i) => h('div', { class: 'row' }, stepMark('fav'),
        h('div', { class: 'fields' }, selectEl(targetOptions('', false).slice(1), f, (x) => { favs[i] = x; })),
        ...rowTools(favs, i, () => { a.Favorites = favs.length ? favs : (original.Favorites == null ? null : []); redraw(); })))));
    }
    vv.append(h('div', { class: 'btns' }, h('button', { class: 'btn small', onclick: () => {
      const first = devNames()[0];
      if (!first || !cmdNames(first).length) { toast('Add a device with commands first', true); return; }
      a.Favorites = favs; favs.push(`${first}: ${cmdNames(first)[0]}`); redraw();
    } }, '+ Favorite')));
  };

  const basics = (vv) => {
    const a = st.a;
    vv.append(h('div', { class: 'list' },
      h('div', { class: 'row' }, h('label', {}, 'Name'), h('input', { value: a.Name, autocapitalize: 'words', oninput: (e) => { a.Name = e.target.value; } })),
      ...lookRows(a)));
    if (!isNew) {
      vv.append(...section('Duplicate', h('p', { class: 'hint', style: 'margin:0 4px 10px' }, 'A new activity with the same devices, sequences, keys, macros and favorites, to change from there (a daytime version, say).'),
        h('div', { class: 'btns' }, h('button', { class: 'btn', onclick: async () => {
          const n = await promptBox('Duplicate activity', 'Name of the copy', `${tidy(a.Name)} (copy)`, 'Next');
          if (!n) return;
          if ((await loadOverview()).activities.some((x) => eqi(x.name.trim(), n))) { toast(`An activity named ${n} exists already`, true); return; }
          const p = clone(st.a); p.Name = n; p.ID = 0;
          S.dirty = null;
          history.replaceState(null, '', '#/new/activity');
          lastHash = location.hash;
          editActivity(0, { profile: p, yaml: '', devices: Object.fromEntries(Object.entries(infos).map(([k, x]) => [k, { commands: x.commands.map((c) => c.label), inputs: x.inputs }])) });
        } }, 'Duplicate this activity…'))));
      vv.append(...section('Danger zone', h('div', { class: 'btns' },
        h('button', { class: 'btn danger', onclick: async () => {
          if (!(await confirmBox(`Delete ${original.Name}?`, 'The activity, its keys and its macros are deleted from the hub. Its devices stay.', 'Delete', true))) return;
          try {
            await busy('Deleting…', () => api('DELETE', `activities/${id}`, undefined, { timeout: 120000 }));
            S.dirty = null; invalidate(); toastUndo('Deleted'); go('#/activities');
          } catch (e) { showError(e); }
        } }, 'Delete activity'))));
    }
  };

  draw();
}

// ---------- IR code search ----------

// irSearch asks for a maker or model, searches the online databases of IR
// code files, and resolves with the file picked, read into a profile (or
// null).
function irSearch(query = '') {
  return new Promise((resolve) => {
    let picked = null;
    const q = h('input', { value: query, placeholder: 'NexiGo PJ40, Sony receiver…', autocapitalize: 'off', enterkeyhint: 'search' });
    const out = h('div', { class: 'irresults' }, h('p', { class: 'hint' }, 'Searches Flipper-IRDB and irdb, two free collections of remote controls\' codes.'));
    const d = h('dialog', { class: 'wide' },
      h('div', { class: 'dhead' }, 'Find codes online'),
      h('div', { class: 'dbody' },
        h('div', { class: 'searchrow' }, q, h('button', { class: 'btn primary small', type: 'button', onclick: () => run() }, 'Search')),
        out),
      h('div', { class: 'dfoot' }, h('button', { class: 'btn', type: 'button', onclick: () => d.close() }, 'Cancel')));
    q.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); run(); } });
    d.addEventListener('close', () => { d.remove(); resolve(picked); });
    document.body.append(d);
    d.showModal();
    setTimeout(() => q.focus(), 50);
    const run = async () => {
      const text = q.value.trim();
      if (!text) return;
      out.replaceChildren(h('p', { class: 'hint' }, 'Searching… (the first search reads the databases\' lists, a few seconds)'));
      try {
        const res = await api('GET', `ir/search?q=${encodeURIComponent(text)}`, undefined, { timeout: 60000 });
        const notes = res.failed.length ? [h('p', { class: 'hint' }, `${res.failed.join(' and ')} could not be reached; these are from the others.`)] : [];
        if (!res.results.length) { out.replaceChildren(...notes, h('p', { class: 'hint' }, 'Nothing found. Try only the maker, or another word of the model.')); return; }
        out.replaceChildren(...notes, h('div', { class: 'list' }, res.results.map((e) => h('button', { class: 'row', type: 'button', onclick: async () => {
          try {
            picked = await busy('Reading the codes…', () => api('POST', 'ir/fetch', e, { timeout: 60000 }));
            d.close();
          } catch (err) { showError(err); }
        } }, h('div', { class: 'grow' }, h('div', { class: 'name' }, e.name), h('div', { class: 'sub' }, `${e.type} · ${e.source}${e.model && !e.name.includes(e.model) ? ' · ' + e.model : ''}`)), h('span', { class: 'chev' }, svgIcon('chev'))))),
        h('p', { class: 'hint' }, res.credits.join(' ')));
      } catch (err) { out.replaceChildren(h('p', { class: 'hint', style: 'color:var(--danger)' }, err.message)); }
    };
    if (query) run();
  });
}

// ---------- new device ----------

async function newDevice() {
  const v = frame({ title: 'Add a device', back: '#/devices', backLabel: 'Cancel', tab: 'devices' });
  await loadMeta();
  let names = [];
  try { names = await api('GET', 'templates'); } catch (e) { showError(e); }
  const file = h('input', { type: 'file', accept: '.ir,.csv,.json,.conf,.txt,.xml,.girr,.sofabaton,*/*', hidden: true });
  file.addEventListener('change', async () => {
    const f = file.files[0];
    if (!f) return;
    try {
      const res = await busy('Reading the file…', () => api('POST', `import-ir?file=${encodeURIComponent(f.name)}`, f));
      if (res.skipped.length) toast(`Left out ${res.skipped.length} codes the hub cannot send`);
      editDevice(0, res);
    } catch (e) { showError(e); }
  });
  v.append(
    h('h2', {}, 'Start from'),
    h('div', { class: 'list' },
      h('button', { class: 'row', onclick: async () => {
        const n = await promptBox('New IR device', 'Name', '', 'Next');
        if (!n) return;
        const d = emptyDevice(); d.Name = n;
        editDevice(0, { profile: d, yaml: '' });
      } }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Blank IR device'), h('div', { class: 'sub' }, 'Add commands by code, or learn them after it is created')), h('span', { class: 'chev' }, svgIcon('chev'))),
      h('button', { class: 'row', onclick: async () => {
        const res = await irSearch();
        if (!res) return;
        if (res.skipped.length) toast(`Left out ${res.skipped.length} codes the hub cannot send`);
        const name = await promptBox('Name the device', 'Name', res.profile.Name, 'Next');
        if (!name) return;
        res.profile.Name = name;
        editDevice(0, res);
      } }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Search codes online'),
        h('div', { class: 'sub' }, 'Find the device by maker or model in Flipper-IRDB and irdb')), h('span', { class: 'chev' }, svgIcon('chev'))),
      h('button', { class: 'row', onclick: () => file.click() }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'File of IR codes'),
        h('div', { class: 'sub' }, 'Flipper .ir, irdb .csv, SmartIR .json, LIRC, Girr, Pronto…')), h('span', { class: 'chev' }, svgIcon('chev'))),
      h('button', { class: 'row', onclick: async () => {
        const ta = h('textarea', { placeholder: 'device: My TV\nir: {protocol: NEC, system: 0x0004}\ncommands:\n  - {name: Power, code: 0x08}' });
        const ok = await dialog('Paste a profile', h('label', { class: 'field' }, h('span', {}, 'YAML'), ta), [{ label: 'Cancel', value: false }, { label: 'Next', value: true, cls: 'primary' }]);
        if (!ok) return;
        try { editDevice(0, await api('POST', 'parse', { yaml: ta.value })); } catch (e) { showError(e); }
      } }, h('div', { class: 'grow' }, h('div', { class: 'name' }, 'Profile text (YAML)'), h('div', { class: 'sub' }, 'From sbx export, or written by hand')), h('span', { class: 'chev' }, svgIcon('chev')))),
    file,
    names.length ? h('h2', {}, 'Templates') : null,
    names.length ? h('div', { class: 'list' }, names.map((n) => h('button', { class: 'row', onclick: async () => {
      try {
        const t = await busy('Loading…', () => api('GET', `templates/${n}`));
        const name = await promptBox('Name the device', 'Name', t.profile.Name, 'Next');
        if (!name) return;
        t.profile.Name = name;
        editDevice(0, t);
      } catch (e) { showError(e); }
    } }, h('div', { class: 'grow' }, h('div', { class: 'name' }, n.split('/').slice(-1)[0]), h('div', { class: 'sub' }, n)), h('span', { class: 'chev' }, svgIcon('chev'))))) : null,
    h('p', { class: 'hint' }, 'Bluetooth, Roku, Sonos, Hue and other network devices can be created from a profile; see sbx\'s hue, roku and sonos commands to make one.'));
}

// ---------- backup ----------

async function viewBackup() {
  const v = frame({ title: 'Backup', tab: 'backup' });
  const file = h('input', { type: 'file', accept: '.json,application/json', hidden: true });
  const prune = h('input', { type: 'checkbox' });
  const restore = async (blob) => {
    try {
      const q = prune.checked ? '&prune=1' : '';
      const plan = await busy('Comparing the backup with the hub…', () => api('POST', `restore?apply=0${q}`, blob, { timeout: 300000 }));
      const ok = await dialog(`Restore “${plan.name}”?`, h('div', {}, h('p', {}, 'The plan:'), h('ul', { class: 'changes' }, plan.lines.map((l) => h('li', {}, tidy(l))))),
        [{ label: 'Cancel', value: false }, { label: 'Restore', value: true, cls: 'primary' }]);
      if (!ok) return;
      const res = await busy('Restoring… this can take several minutes. Keep this page open.', () => api('POST', `restore?apply=1${q}`, blob, { timeout: 1800000 }));
      invalidate();
      await dialog('Restored', h('ul', { class: 'changes' }, res.lines.map((l) => h('li', {}, tidy(l)))), [{ label: 'OK', value: 1, cls: 'primary' }]);
      route();
    } catch (e) { showError(e); }
  };
  file.addEventListener('change', async () => {
    const f = file.files[0];
    file.value = '';
    if (f) restore(f);
  });
  const changesBox = h('div', { class: 'list' }, h('div', { class: 'row' }, h('div', { class: 'grow sub' }, 'Loading…')));
  const keptBox = h('div', { class: 'list' }, h('div', { class: 'row' }, h('div', { class: 'grow sub' }, 'Loading…')));
  const when = (t) => new Date(t).toLocaleString([], { weekday: 'short', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
  const kinds = { nightly: 'Nightly', 'before-restore': 'Before a restore', manual: 'Taken by hand' };
  const keptMore = h('div', { hidden: true },
    h('div', { class: 'btns' }, h('button', { class: 'btn', onclick: async () => {
      try { await busy('Reading the whole hub… (a minute or two)', () => api('POST', 'backups', undefined, { timeout: 600000 })); toast('Backup kept'); loadKept(); } catch (e) { showError(e); }
    } }, 'Back up now')),
    h('p', { class: 'hint' }, 'Baton backs the hub up every night after 3 a.m., and before every restore, keeping the last 14 nightly ones.'));
  v.append(
    h('h2', {}, 'Recent changes'),
    changesBox,
    h('p', { class: 'hint' }, 'Every change Baton saves can be undone: you see what undoing it changes first. Undoing is a change too, so it can be undone in its turn.'),
    h('h2', {}, 'Kept backups'),
    keptBox,
    keptMore,
    h('h2', {}, 'Save a backup'),
    h('div', { class: 'card' },
      h('p', { style: 'margin-top:0' }, 'Downloads everything the hub holds (devices, commands with their codes, keys, activities and macros) as one file.'),
      h('a', { class: 'btn primary', href: 'api/backup', download: '', onclick: () => toast('Reading the whole hub: the download starts in a minute or two.') }, 'Download backup')),
    h('h2', {}, 'Restore'),
    h('div', { class: 'card' },
      h('p', { style: 'margin-top:0' }, 'Makes the hub hold what a backup holds: devices and activities are matched by name, and the missing ones created. You see the plan first.'),
      h('label', { class: 'row', style: 'padding:6px 0' }, h('div', { class: 'grow' }, 'Also remove what the backup lacks (commands, keys, macros)'), prune),
      h('button', { class: 'btn', onclick: () => file.click() }, 'Choose backup file…')),
    file,
    h('p', { class: 'hint' }, 'Bluetooth devices the hub lacks are skipped by a restore here: create them from their device page so they can pair. Backups are the same files as sbx dump.'));

  async function loadChanges() {
    try {
      const list = await api('GET', 'history');
      if (!list.length) { changesBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow sub' }, 'No changes saved from Baton yet.'))); return; }
      changesBox.replaceChildren(...list.slice(0, 15).map((c) => h('div', { class: 'row' },
        h('div', { class: 'grow' }, h('div', { class: 'name' }, c.what), h('div', { class: 'sub' }, when(c.time) + (c.undone ? ' · undone' : ''))),
        c.undoable ? h('button', { class: 'btn small', onclick: async () => { if (await undoChange(c.id)) loadChanges(); } }, 'Undo') : null)));
    } catch (e) { changesBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow', style: 'color:var(--danger)' }, e.message))); }
  }
  async function loadKept() {
    try {
      const res = await api('GET', 'backups');
      keptMore.hidden = !res.kept;
      if (!res.kept) { keptBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow sub', style: 'white-space:normal' }, 'This server keeps no backups (it has no folder for them).'))); return; }
      if (!res.files.length) { keptBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow sub' }, 'None yet: the first is taken tonight.'))); return; }
      keptBox.replaceChildren(...res.files.map((f) => h('div', { class: 'row' },
        h('div', { class: 'grow' }, h('div', { class: 'name' }, when(f.time)), h('div', { class: 'sub' }, `${kinds[f.kind] || f.kind} · ${Math.round(f.size / 1024)} KB`)),
        h('a', { class: 'btn small', href: `api/backups/${encodeURIComponent(f.name)}?download=1`, download: f.name }, 'Download'),
        h('button', { class: 'btn small', onclick: async () => {
          try { const res = await fetch(`api/backups/${encodeURIComponent(f.name)}`); if (!res.ok) throw new Error('That backup is gone.'); restore(await res.blob()); } catch (e) { showError(e); }
        } }, 'Restore'))));
    } catch (e) { keptBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow', style: 'color:var(--danger)' }, e.message))); }
  }
  loadChanges();
  loadKept();
}

// ---------- settings ----------

async function viewSettings() {
  const v = frame({ title: 'Settings', tab: 'settings' });
  const statusBox = h('div', { class: 'list' }, h('div', { class: 'row' }, h('div', { class: 'grow sub' }, 'Checking the hub…')));
  const addr = h('input', { placeholder: '192.168.1.50', inputmode: 'decimal', autocapitalize: 'off' });
  const found = h('div');
  v.append(h('h2', {}, 'Hub'), statusBox,
    h('h2', {}, 'Choose a hub'),
    h('div', { class: 'list' }, h('div', { class: 'row' }, h('label', {}, 'Address'), addr)),
    h('div', { class: 'btns' },
      h('button', { class: 'btn primary', onclick: () => setHub(addr.value) }, 'Connect'),
      h('button', { class: 'btn', onclick: discover }, 'Find hubs')),
    found,
    h('h2', {}, 'Using the official app too'),
    h('div', { class: 'card' },
      h('p', { style: 'margin-top:0' }, 'The hub talks to one app at a time. Baton lets go of it after 2 minutes unused; or let go now:'),
      h('button', { class: 'btn', onclick: async () => { try { await api('POST', 'release'); toast('Disconnected: the Sofabaton app can connect now'); } catch (e) { showError(e); } } }, 'Disconnect now')),
    h('h2', {}, 'Changed something in the Sofabaton app?'),
    h('div', { class: 'card' },
      h('p', { style: 'margin-top:0' }, 'Baton remembers what the hub holds so screens open quickly, and keeps it up to date with its own changes. After changing things from the Sofabaton app, reload it from the hub:'),
      refreshBtn('btn')),
    h('h2', {}, 'Install on iPhone or iPad'),
    h('div', { class: 'card' }, h('p', { style: 'margin:0' }, 'In Safari, tap Share, then “Add to Home Screen”. Baton then opens full screen like an app. The computer running sbx serve must stay on.')));

  async function refresh() {
    try {
      S.status = await api('GET', 'status', undefined, { timeout: 30000 });
    } catch (e) { statusBox.replaceChildren(h('div', { class: 'row' }, h('div', { class: 'grow', style: 'color:var(--danger)' }, e.message))); return; }
    const s = S.status;
    if (s.hub) addr.value = s.hub;
    const rows = [];
    if (!s.hub) rows.push(h('div', { class: 'row' }, h('div', { class: 'grow' }, 'No hub chosen yet. Find it below, or type its address.')));
    else if (s.connected) {
      rows.push(h('div', { class: 'row' }, h('label', {}, 'Name'), h('div', { class: 'grow', style: 'text-align:right' }, s.info.name, h('span', { class: 'dot' }))));
      rows.push(h('div', { class: 'row' }, h('label', {}, 'Model'), h('div', { class: 'grow', style: 'text-align:right' }, `${s.info.model}, firmware ${s.info.firmware}`)));
      rows.push(h('div', { class: 'row' }, h('label', {}, 'Address'), h('div', { class: 'grow', style: 'text-align:right' }, s.hub)));
      if (!s.info.writable) rows.push(h('div', { class: 'row' }, h('div', { class: 'grow sub', style: 'white-space:normal' }, 'Only X2 hubs can be changed for now; this one can be viewed and controlled from its keys.')));
    } else {
      rows.push(h('div', { class: 'row' }, h('label', {}, 'Address'), h('div', { class: 'grow', style: 'text-align:right' }, s.hub)));
      rows.push(h('div', { class: 'row' }, h('div', { class: 'grow', style: 'color:var(--danger);white-space:normal' }, s.error || 'Not connected')));
    }
    rows.push(h('div', { class: 'row' }, h('label', {}, 'Baton'), h('div', { class: 'grow', style: 'text-align:right;color:var(--muted)' }, `sbx ${s.version}${s.demo ? ' (demo)' : ''}`)));
    statusBox.replaceChildren(...rows);
  }

  async function setHub(a) {
    try {
      await busy('Connecting…', () => api('POST', 'hub', { addr: a }, { timeout: 45000 }));
      invalidate();
      await refresh();
      if (S.status.connected) toast('Connected');
    } catch (e) { showError(e); }
  }

  async function discover() {
    found.replaceChildren(h('p', { class: 'hint' }, 'Looking for hubs…'));
    try {
      const hubs = await api('GET', 'discover', undefined, { timeout: 15000 });
      if (!hubs.length) { found.replaceChildren(h('div', { class: 'banner warn', style: 'margin-top:12px' }, 'No hub answered. Close the Sofabaton app on every phone (a hub connected to it stays silent), check the hub is on, or type its address.')); return; }
      found.replaceChildren(h('div', { class: 'list', style: 'margin-top:12px' }, hubs.map((x) => h('button', { class: 'row', onclick: () => setHub(x.addr) },
        h('div', { class: 'grow' }, h('div', { class: 'name' }, x.name), h('div', { class: 'sub' }, `${x.model} · ${x.addr}`)), h('span', { class: 'chev' }, svgIcon('chev'))))));
    } catch (e) { found.replaceChildren(); showError(e); }
  }

  refresh();
}

// ---------- start ----------

async function start() {
  try {
    S.status = await api('GET', 'status', undefined, { timeout: 30000 });
  } catch (e) { /* shown by the views */ }
  if (S.status && !S.status.hub && !location.hash.startsWith('#/settings')) {
    location.replace('#/settings');
  }
  route();
}

for (const a of document.querySelectorAll('#tabs a')) a.querySelector('.ti').append(svgIcon(a.dataset.tab));
start();

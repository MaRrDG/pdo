// Wireframe prototype (track C): a client-only simulation, no writes. The
// server renders each wireframe's screens into a hidden .proto-src; this file
// copies it into the morph-ignored .proto-host (re-copied when data-ver
// changes) and plays it: actions highlight the bound intent and BPMN task,
// animate the state pill, and follow on_success / on_error. Talks to the live
// layer only through window.PDO.
const PDO = window.PDO;
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));
const esc = (s) => (window.CSS && CSS.escape ? CSS.escape(s) : String(s));

const versions = new Map();
const bound = new WeakSet(); // hosts with listeners (not a data-* flag: morph would wipe it)

function init() {
  for (const host of $$('.proto-host')) {
    const src = document.getElementById(host.dataset.protoSrc);
    if (!src) continue;
    if (versions.get(host.id) === src.dataset.ver && host.firstElementChild) continue;
    versions.set(host.id, src.dataset.ver);
    host.innerHTML = src.innerHTML;
    for (const p of $$('[data-panchor]', host)) p.dataset.anchor = p.dataset.panchor; // cursors can anchor here
    if (!bound.has(host)) {
      bound.add(host);
      host.addEventListener('click', (e) => onClick(host, e));
      host.addEventListener('change', (e) => { if (e.target.matches('[data-proto-error]')) $$('.pp-msg', host).forEach((m) => (m.hidden = true)); });
    }
  }
}

function show(host, id) {
  const cur = $('.pp.on', host);
  const next = $(`.pp[data-screen="${esc(id)}"]`, host);
  if (!next || next === cur) return !!next;
  if (cur) { cur.classList.remove('on'); cur.classList.add('leave'); setTimeout(() => cur.classList.remove('leave'), 260); }
  next.classList.add('on');
  $$('.pp-msg', next).forEach((m) => (m.hidden = true));
  const frame = document.querySelector(`.frame[data-anchor="scr-${esc(id)}"]`);
  if (frame) { frame.classList.add('flash'); setTimeout(() => frame.classList.remove('flash'), 1200); }
  PDO.relayout();
  return true;
}

function pill(text, cls) {
  const s = document.createElement('span');
  s.className = 'pill ' + cls;
  s.textContent = text;
  return s;
}

function onClick(host, e) {
  if (e.target.closest('[data-proto-restart]')) {
    const first = $('.pp', host);
    if (first) show(host, first.dataset.screen);
    $('.ps-intent', host).textContent = 'none yet';
    $('.ps-node', host).textContent = 'none yet';
    $('.ps-state', host).replaceChildren(pill('Click an action in the phone', 'pill-muted'));
    return;
  }
  const nav = e.target.closest('[data-pp-nav]');
  if (nav) { show(host, nav.dataset.target); return; }
  const act = e.target.closest('[data-pp-act]');
  if (!act) return;
  const d = act.dataset;
  // highlight the bound intent (chip rail) and its BPMN task
  $('.ps-intent', host).textContent = d.intent || 'none';
  $('.ps-node', host).textContent = d.node || 'not on the flow';
  for (const chip of $$('.ichip', host.closest('.wf') || document)) chip.classList.toggle('flash', chip.dataset.ikey === d.intent);
  const err = ($('[data-proto-error]', host) || {}).value || '';
  let errors = {};
  try { errors = JSON.parse(d.errors || '{}'); } catch { errors = {}; }
  const msg = $('.pp-msg', act.closest('.pp'));
  const state = $('.ps-state', host);
  const entity = d.entity || 'Result';
  const from = !d.from || d.from === 'none' ? 'none' : d.from;
  if (err && errors[err] !== undefined) {
    const route = errors[err];
    state.replaceChildren(pill(`${entity}: ${from}`, 'pill-muted'), pill(err, 'pill-deny pop'));
    if (!show(host, route)) {
      msg.textContent = `${err}: ${String(route).replace(/^inline:\s*/, '')}`;
      msg.className = 'pp-msg'; msg.hidden = false;
    }
    return;
  }
  if (err) {
    msg.textContent = `${d.intent || 'This action'} never returns ${err}`;
    msg.className = 'pp-msg'; msg.hidden = false;
    return;
  }
  state.replaceChildren(pill(`${entity}: ${from}`, 'pill-muted'));
  setTimeout(() => {
    const arrow = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    arrow.setAttribute('class', 'ic');
    arrow.innerHTML = '<use href="#i-arrow-right"/>';
    state.append(arrow, pill(`${entity}: ${d.to || 'ok'}`, 'st-validated pop'));
  }, PDO.reduceMotion ? 0 : 180);
  if (d.success) show(host, d.success);
  else { msg.textContent = `${d.intent || 'Action'} succeeded`; msg.className = 'pp-msg ok'; msg.hidden = false; }
}

PDO.onPatched(init);
init();

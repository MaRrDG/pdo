// Wireframe prototype (track C): a client-only simulation, it never writes.
//
// Each screen frame holds a morph-ignored .proto-host. This file fills it
// with every screen page of its wireframe (cloned from the hidden .pp-src)
// and plays the behaviour model in the JSON script: an action highlights its
// intent and BPMN task, animates the state transition, then follows
// on_success, or on_error when the frame's error mode names a code (or a
// bound field breaks its max_length). Prototype state lives here in memory,
// keyed by host id, and is re-applied after server patches. Talks to the
// live layer only through window.PDO.
const PDO = window.PDO || { onPatched() {}, select() { return false; }, relayout() {}, reduceMotion: false };
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));
const esc = (s) => (window.CSS && CSS.escape ? CSS.escape(s) : String(s).replace(/["\\]/g, '\\$&'));
const motion = () => !PDO.reduceMotion;

const SVG = {
  arrow: '<svg class="ro-arrow" viewBox="0 0 30 10" aria-hidden="true"><path d="M1 5h27M24 1l4 4-4 4"/></svg>',
  zap: '<svg class="ic" aria-hidden="true"><use href="#i-zap"/></svg>',
  check: '<svg class="ic" aria-hidden="true"><use href="#i-check"/></svg>',
  alert: '<svg class="ic" aria-hidden="true"><use href="#i-triangle-alert"/></svg>',
  x: '<svg class="ic" aria-hidden="true"><use href="#i-x"/></svg>',
  inbox: '<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/></svg>',
};

const models = new Map(); // wf -> { ver, m }
const states = new Map(); // host id -> prototype state
const hot = new Map();    // wf -> { nodes, errNodes, step }
const bound = new WeakSet();

function model(wf) {
  const el = document.getElementById('proto-data-' + wf);
  if (!el) return null;
  const c = models.get(wf);
  if (c && c.ver === el.dataset.ver) return c.m;
  let m = null;
  try { m = JSON.parse(el.textContent); } catch { m = null; }
  models.set(wf, { ver: el.dataset.ver, m });
  return m;
}

const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const cap = (s) => (s ? s[0].toUpperCase() + s.slice(1) : s);

// ------------------------------------------------------------------ journey steps
function stepFor(m, screen, after) {
  const refs = ((m && m.steps && m.steps[screen]) || []).filter((r) => r.j === 0).map((r) => r.n);
  return refs.find((n) => n > after) || refs[0] || 0;
}

// ------------------------------------------------------------------ setup
function fresh(host, m) {
  const home = host.dataset.home;
  return { el: null, ver: '', stack: [{ s: home, k: stepFor(m, home, 0) }], role: host.dataset.role || '', err: '', ent: {}, vals: {}, vs: '', last: null, toast: 0 };
}

function setup(host) {
  const wf = host.dataset.wf;
  const src = document.getElementById('pp-src-' + wf);
  const m = model(wf);
  if (!src || !m) return;
  let st = states.get(host.id);
  if (!st) { st = fresh(host, m); states.set(host.id, st); }
  if (st.el === host && st.ver === src.dataset.ver) return;
  st.el = host;
  st.ver = src.dataset.ver;
  const screen = $('.phone-screen', host);
  screen.removeAttribute('data-static');
  screen.replaceChildren(...$$('.pp', src).map((p) => p.cloneNode(true)));
  // options follow the model (roles and error codes can change with a new version)
  fillSelect($('[data-p="role"]', host), m.roles.map((r) => [r, r]));
  fillSelect($('[data-p="err"]', host), [['', 'No error'], ...m.codes.map((c) => [c, c])]);
  if (!m.roles.includes(st.role)) st.role = m.roles[0] || '';
  if (st.err && !m.codes.includes(st.err)) st.err = '';
  st.stack = st.stack.filter((e) => m.screens[e.s]);
  if (!st.stack.length) st.stack = [{ s: host.dataset.home, k: stepFor(m, host.dataset.home, 0) }];
  if (!bound.has(host)) {
    bound.add(host);
    host.addEventListener('click', (e) => { e.stopPropagation(); onClick(host, e); });
    host.addEventListener('input', (e) => onInput(host, e));
    host.addEventListener('change', (e) => onChange(host, e));
    host.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeSheet(host); });
  }
  restore(host, st);
}

function fillSelect(sel, opts) {
  if (!sel) return;
  sel.replaceChildren(...opts.map(([v, t]) => { const o = el('option', '', t); o.value = v; return o; }));
}

// restore re-applies the remembered state to freshly cloned pages
function restore(host, st) {
  for (const [cid, v] of Object.entries(st.vals)) {
    for (const i of $$(`[data-in="${esc(cid)}"]`, host)) i.value = v;
  }
  $$('[data-count]', host).forEach((c) => count(host, c.dataset.count));
  $('[data-p="role"]', host).value = st.role;
  $('[data-p="err"]', host).value = st.err;
  errMode(host, st);
  show(host, st, 0);
  if (st.last) readout(host, st.last, false);
}

function cur(st) { return st.stack[st.stack.length - 1]; }
function page(host, st) { return $(`.pp[data-screen="${esc(cur(st).s)}"]`, host); }

// ------------------------------------------------------------------ navigation
// dir: 1 forward, -1 back, 0 no animation
function show(host, st, dir) {
  const m = model(host.dataset.wf);
  const id = cur(st).s;
  const sc = m.screens[id] || { name: id, roles: [] };
  if (sc.roles.length && !sc.roles.includes(st.role)) {
    st.role = sc.roles[0];
    $('[data-p="role"]', host).value = st.role;
  }
  for (const p of $$('.pp', host)) {
    const on = p.dataset.screen === id;
    if (p.classList.contains('on') === on) continue;
    p.classList.toggle('on', on);
    p.classList.remove('enter', 'enter-back');
    if (on) {
      clearMsgs(p);
      if (dir && motion()) { void p.offsetWidth; p.classList.add(dir > 0 ? 'enter' : 'enter-back'); }
    }
  }
  if (dir) st.vs = '';
  applyRole(host, st);
  applyVs(host, st);
  $('[data-p="where"]', host).textContent = sc.name;
  $('[data-p="back"]', host).disabled = st.stack.length < 2;
  if (dir) setHot(host.dataset.wf, { step: cur(st).k });
  PDO.relayout();
}

function go(host, st, id) {
  const m = model(host.dataset.wf);
  if (!m.screens[id]) return false;
  st.stack.push({ s: id, k: stepFor(m, id, cur(st).k) });
  if (st.stack.length > 30) st.stack.shift();
  show(host, st, 1);
  return true;
}

function applyRole(host, st) {
  for (const pc of $$('.pc[data-roles]', host)) {
    const off = !pc.dataset.roles.split(' ').includes(st.role);
    pc.classList.toggle('off', off);
    for (const b of $$('button, input, textarea', pc)) b.setAttribute('aria-disabled', off ? 'true' : 'false');
  }
  for (const a of $$('.pp-as', host)) a.textContent = st.role ? 'as ' + st.role : '';
}

function errMode(host, st) {
  $('.pb-err', host).classList.toggle('on', !!st.err);
}

// ------------------------------------------------------------------ view states (empty / loading / error)
function applyVs(host, st) {
  for (const p of $$('.pp', host)) {
    const box = $('.pp-vs', p);
    if (!box) continue;
    const on = p.classList.contains('on') && st.vs;
    box.hidden = !on;
    if (!on) continue;
    box.className = 'pp-vs ' + st.vs;
    box.replaceChildren();
    if (st.vs === 'loading') {
      for (let i = 0; i < 4; i++) box.appendChild(el('i'));
    } else if (st.vs === 'empty') {
      box.insertAdjacentHTML('beforeend', SVG.inbox);
      box.appendChild(el('span', '', 'Nothing here yet'));
    } else {
      box.insertAdjacentHTML('beforeend', SVG.alert);
      box.appendChild(el('span', '', `${$('.pp-title', p).textContent} did not load`));
    }
  }
  for (const c of $$(`.vs-chip[data-host="${esc(host.id)}"]`)) c.setAttribute('aria-pressed', String(c.dataset.vs === st.vs));
  renderHot();
}

// ------------------------------------------------------------------ in-phone feedback
function clearMsgs(p) {
  for (const e of $$('.pc-err, .pp-banner, .pp-toast, .pp-sheet', p)) e.hidden = true;
  for (const e of $$('.fired, .fired-err', p)) e.classList.remove('fired', 'fired-err');
  for (const e of $$('.pc-input.over', p)) if (!e.dataset.in) e.classList.remove('over');
}

function toast(host, st, p, text, ok = true) {
  const t = $('.pp-toast', p);
  t.replaceChildren();
  if (ok) t.insertAdjacentHTML('beforeend', SVG.check);
  t.appendChild(el('span', '', text));
  t.hidden = false;
  t.classList.remove('show');
  if (motion()) { void t.offsetWidth; t.classList.add('show'); }
  clearTimeout(st.toast);
  st.toast = setTimeout(() => { t.hidden = true; }, 2400);
}

function count(host, cid) {
  const st = states.get(host.id);
  for (const c of $$(`[data-count="${esc(cid)}"]`, host)) {
    const n = ((st && st.vals[cid]) || '').length;
    const max = +c.dataset.max;
    c.textContent = `${n}/${max}`;
    c.classList.toggle('over', n > max);
    const box = $(`[data-in="${esc(cid)}"]`, c.closest('.pc'));
    if (box) box.classList.toggle('over', n > max);
  }
}

// ------------------------------------------------------------------ sheets (menu / modal actions collect inputs)
function openSheet(host, st, c) {
  const p = page(host, st);
  const wrap = $('.pp-sheet', p);
  wrap.className = 'pp-sheet' + (c.modal ? ' modal' : '');
  const sheet = el('div', 'sheet');
  sheet.setAttribute('role', 'dialog');
  sheet.setAttribute('aria-label', c.label);
  const head = el('div', 'sheet-head', c.intent_name || c.label);
  const x = el('button', 'icon-btn');
  x.type = 'button'; x.dataset.sheetClose = ''; x.setAttribute('aria-label', 'Close');
  x.innerHTML = SVG.x;
  head.appendChild(x);
  sheet.appendChild(head);
  const inputs = c.inputs || [];
  const single = inputs.length === 1 && inputs[0].enum;
  for (const f of inputs) {
    const box = el('div', 'sheet-field');
    box.appendChild(el('span', 'pc-label', f.name + (f.required ? ' *' : '')));
    if (f.enum) {
      const chips = el('div', 'sheet-chips');
      for (const v of f.enum) {
        const b = el('button', 'sheet-chip', v);
        b.type = 'button'; b.dataset.sheetPick = f.name; b.dataset.v = v;
        b.setAttribute('aria-pressed', 'false');
        chips.appendChild(b);
      }
      box.appendChild(chips);
    } else {
      const i = el('input', 'pc-input');
      i.placeholder = f.required ? 'Required' : 'Optional';
      i.setAttribute('aria-label', f.name);
      box.appendChild(i);
    }
    sheet.appendChild(box);
  }
  if (!single) {
    const go = el('button', 'pc-btn', c.label);
    go.type = 'button'; go.dataset.sheetGo = c.id;
    go.disabled = inputs.some((f) => f.required && f.enum);
    sheet.appendChild(go);
  }
  sheet.dataset.cid = c.id;
  wrap.replaceChildren(sheet);
  wrap.hidden = false;
  const first = $('button.sheet-chip, input', sheet);
  if (first) first.focus({ preventScroll: true });
}

function closeSheet(host) {
  for (const s of $$('.pp-sheet', host)) s.hidden = true;
}

// ------------------------------------------------------------------ firing an action
function fire(host, st, cid, viaSheet) {
  const m = model(host.dataset.wf);
  const c = m.comps[cid];
  const p = page(host, st);
  if (!c || !p) return;
  const pc = $(`.pc[data-cid="${esc(cid)}"]`, p);
  if (pc && pc.classList.contains('off')) {
    toast(host, st, p, `Only ${(c.roles || []).join(', ')} can use ${c.label}`, false);
    return;
  }
  if (c.menu && !viaSheet) { openSheet(host, st, c); return; }
  // what the sheet collected, shown with the result ("reaction: clap")
  const sent = $$('.pp-sheet:not([hidden]) [data-sheet-pick][aria-pressed="true"]', p)
    .map((b) => `${b.dataset.sheetPick}: ${b.dataset.v}`).join(', ');
  closeSheet(host);
  clearMsgs(p);
  const frame = host.closest('.frame');
  if (frame && !frame.classList.contains('is-sel') && frame.dataset.anchor) PDO.select(frame.dataset.anchor);
  // highlight the bound intent: rail chip, annotation, readout
  const wfEl = host.closest('.wf') || document;
  for (const chip of $$('.ichip', wfEl)) {
    chip.classList.remove('flash');
    if (chip.dataset.ikey === c.intent) { void chip.offsetWidth; chip.classList.add('flash'); }
  }
  for (const k of $$('.anno .ikey.hot', host)) k.classList.remove('hot');
  if (pc) { const k = $('.ikey', pc); if (k) k.classList.add('hot'); }
  const btn = pc && $('[data-act]', pc);

  let code = st.err;
  let why = '';
  if (!code && c.length_code) {
    for (const cnt of $$('[data-count]', p)) {
      if ((st.vals[cnt.dataset.count] || '').length > +cnt.dataset.max) { code = c.length_code; why = 'field over max length'; }
    }
  }
  const t = c.transition;
  const fromState = t ? (t.from.includes(st.ent[t.entity]) ? st.ent[t.entity] : t.from[0]) : '';
  const base = { intent: c.intent, name: sent ? `${c.intent_name} (${sent})` : c.intent_name, node: c.node, nodeLabel: c.node_label, entity: t ? t.entity : '', from: fromState };
  if (code) {
    const r = (c.on_error || []).find((x) => x.code === code);
    if (r) {
      if (btn) btn.classList.add('fired-err');
      const where = r.kind === 'screen' ? `goes to ${r.screen_name}` : `${r.kind}: ${r.text}`;
      readout(host, { ...base, err: code, note: `${t ? `${t.entity} stays ${fromState}. ` : ''}on_error ${where}${why ? ` (${why})` : ''}`, noteErr: true }, true);
      setHot(host.dataset.wf, { nodes: c.node ? [c.node] : [], errNodes: r.node ? [r.node] : [] });
      if (r.kind === 'screen') { go(host, st, r.screen); return; }
      if (r.kind === 'banner') {
        const b = $('.pp-banner', p);
        b.replaceChildren();
        b.insertAdjacentHTML('beforeend', SVG.alert);
        b.appendChild(el('span', '', cap(r.text)));
        b.hidden = false;
        b.classList.remove('show');
        if (motion()) { void b.offsetWidth; b.classList.add('show'); }
      } else {
        const e = pc && $('.pc-err', pc);
        if (e) { e.replaceChildren(); e.insertAdjacentHTML('beforeend', SVG.zap); e.appendChild(el('span', '', cap(r.text))); e.hidden = false; }
      }
      return;
    }
    const can = (c.returns || []).includes(code);
    success(host, st, c, p, btn, base, can
      ? `${code} has no on_error route here, ran as success`
      : `${c.intent || c.label} never returns ${code}, ran as success`);
    return;
  }
  success(host, st, c, p, btn, base, '');
}

function success(host, st, c, p, btn, base, extra) {
  const t = c.transition;
  let to = '', note = extra;
  if (t) {
    to = t.pick >= 0 ? t.to[t.pick] : t.to[0];
    st.ent[t.entity] = to;
    if (t.pick < 0 && t.to.length > 1) {
      const alt = `or ${t.to.slice(1).join(', ')}${t.via ? `, decided by ${t.via}` : ''}`;
      note = note ? `${alt}. ${note}` : alt;
    }
  }
  if (btn) btn.classList.add('fired');
  readout(host, { ...base, to, note }, true);
  setHot(host.dataset.wf, { nodes: c.node ? [c.node] : [], errNodes: [] });
  // the composer empties after a successful submit
  for (const i of $$('[data-in]', p)) { delete st.vals[i.dataset.in]; i.value = ''; count(host, i.dataset.in); }
  const msg = t ? `${t.entity} is now ${to}` : `Done: ${c.intent_name || c.label}`;
  if (c.on_success && go(host, st, c.on_success)) toast(host, st, page(host, st), msg);
  else toast(host, st, p, msg);
}

// ------------------------------------------------------------------ readout (intent, BPMN task, state transition)
function readout(host, d, animate) {
  const st = states.get(host.id);
  if (st) st.last = d;
  const box = $('[data-p="readout"]', host);
  box.replaceChildren();
  const line = el('div', 'ro-line');
  line.appendChild(el('code', 'ro-intent', d.intent || 'no intent'));
  if (d.name) line.appendChild(el('span', 'ro-name', d.name));
  const node = el('span', d.node ? 'bn bn-task hot' : 'bn bn-none', d.node ? d.nodeLabel : 'Not on the flow');
  node.title = d.node ? 'BPMN task' : 'This intent has no task on the flow';
  line.appendChild(node);
  box.appendChild(line);
  const tr = el('div', 'ro-trans');
  if (d.entity) {
    tr.appendChild(el('span', 'ro-entity', d.entity));
    tr.appendChild(el('span', 'spill from', d.from));
    tr.insertAdjacentHTML('beforeend', SVG.arrow);
    if (d.err) {
      const e = el('span', 'spill err');
      e.insertAdjacentHTML('beforeend', SVG.zap);
      e.appendChild(document.createTextNode(d.err));
      tr.appendChild(e);
    } else {
      tr.appendChild(el('span', 'spill to', d.to));
    }
  } else if (d.err) {
    const e = el('span', 'spill err');
    e.insertAdjacentHTML('beforeend', SVG.zap);
    e.appendChild(document.createTextNode(d.err));
    tr.appendChild(e);
  } else {
    tr.appendChild(el('span', 'muted', 'No state change declared'));
  }
  box.appendChild(tr);
  if (d.note) box.appendChild(el('div', 'ro-note' + (d.noteErr ? ' err' : ''), d.note));
  if (animate && motion()) { void tr.offsetWidth; tr.classList.add('play'); }
}

// ------------------------------------------------------------------ highlights outside the host (re-applied after patches)
// Morph resets classes and attributes on server-rendered elements without
// telling anyone, so these highlights are rules in a script-owned <style>.
const hotStyle = document.createElement('style');
hotStyle.id = 'proto-hot';
document.head.appendChild(hotStyle);
const cssStr = (s) => '"' + String(s).replace(/["\\\n]/g, (c) => '\\' + c.charCodeAt(0).toString(16) + ' ') + '"';
const HOT = 'border-color: var(--accent); background: var(--accent-soft); color: var(--accent-ink);';
const HOT_ERR = 'border-color: var(--deny); background: var(--deny-bg); color: var(--deny);';

function setHot(wf, patch) {
  hot.set(wf, { nodes: [], errNodes: [], step: 0, ...(hot.get(wf) || {}), ...patch });
  renderHot();
}

function renderHot() {
  const rules = [];
  for (const [wf, h] of hot) {
    const root = `.wf[data-wf=${cssStr(wf)}]`;
    for (const n of h.nodes) rules.push(`${root} :is(.journey, .frame-foot) .bn[data-node=${cssStr(n)}] { ${HOT} }`);
    for (const n of h.errNodes) rules.push(`${root} :is(.journey, .frame-foot) .bn[data-node=${cssStr(n)}] { ${HOT_ERR} }`);
    if (h.step) {
      const step = `${root} .journey[data-journey="0"] .jr-step[data-step="${h.step}"]`;
      rules.push(`${step} .jr-card { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }`);
      rules.push(`${step} .jr-n { background: var(--accent); border-color: var(--accent); color: #fff; }`);
    }
  }
  for (const [id, st] of states) {
    if (st.vs) rules.push(`.vs-chip[data-host=${cssStr(id)}][data-vs=${cssStr(st.vs)}] { border-color: var(--ink-2); background: var(--ink-2); color: #fff; }`);
  }
  const css = rules.join('\n');
  if (hotStyle.textContent !== css) hotStyle.textContent = css;
}

// ------------------------------------------------------------------ events
function onClick(host, e) {
  const st = states.get(host.id);
  if (!st) return;
  const t = e.target;
  const p = page(host, st);
  if (t.closest('[data-p="back"]')) {
    if (st.stack.length > 1) { st.stack.pop(); show(host, st, -1); }
    return;
  }
  if (t.closest('[data-p="reset"]')) {
    const m = model(host.dataset.wf);
    const keep = { el: st.el, ver: st.ver };
    clearTimeout(st.toast);
    Object.assign(st, fresh(host, m), keep);
    for (const pp of $$('.pp', host)) clearMsgs(pp);
    for (const k of $$('.anno .ikey.hot', host)) k.classList.remove('hot');
    for (const i of $$('[data-in]', host)) i.value = '';
    const ro = $('[data-p="readout"]', host);
    ro.replaceChildren(el('div', 'ro-idle', 'Tap a button in the phone to run its intent'));
    restore(host, st);
    setHot(host.dataset.wf, { nodes: [], errNodes: [] });
    return;
  }
  if (t.closest('[data-sheet-close]')) { closeSheet(host); return; }
  const pick = t.closest('[data-sheet-pick]');
  if (pick) {
    const sheet = pick.closest('.sheet');
    const c = model(host.dataset.wf).comps[sheet.dataset.cid];
    if (c.inputs.length === 1) { pick.setAttribute('aria-pressed', 'true'); fire(host, st, c.id, true); return; }
    for (const b of $$(`[data-sheet-pick="${esc(pick.dataset.sheetPick)}"]`, sheet)) b.setAttribute('aria-pressed', String(b === pick));
    const go = $('[data-sheet-go]', sheet);
    if (go) go.disabled = c.inputs.some((f) => f.required && f.enum && !$(`[data-sheet-pick="${esc(f.name)}"][aria-pressed="true"]`, sheet));
    return;
  }
  const sg = t.closest('[data-sheet-go]');
  if (sg) { fire(host, st, sg.dataset.sheetGo, true); return; }
  const nav = t.closest('[data-nav]');
  if (nav && p && p.contains(nav)) {
    const pc = nav.closest('.pc');
    if (pc && pc.classList.contains('off')) {
      const c = model(host.dataset.wf).comps[pc.dataset.cid];
      toast(host, st, p, `Only ${(c && c.roles || []).join(', ')} can use ${nav.textContent.trim()}`, false);
      return;
    }
    go(host, st, nav.dataset.nav);
    return;
  }
  const act = t.closest('[data-act]');
  if (act && p && p.contains(act)) fire(host, st, act.dataset.act, false);
}

function onInput(host, e) {
  const st = states.get(host.id);
  const i = e.target.closest('[data-in]');
  if (!st || !i) return;
  st.vals[i.dataset.in] = i.value;
  count(host, i.dataset.in);
}

function onChange(host, e) {
  const st = states.get(host.id);
  if (!st) return;
  const k = e.target.dataset.p;
  if (k === 'role') { st.role = e.target.value; applyRole(host, st); }
  if (k === 'err') { st.err = e.target.value; errMode(host, st); }
}

// journey strip and view-state chips live outside the hosts
document.addEventListener('click', (e) => {
  const jump = e.target.closest('[data-jump]');
  if (jump) {
    const f = document.querySelector(`.frame[data-anchor="scr-${esc(jump.dataset.jump)}"]`);
    if (!f) return;
    f.scrollIntoView({ behavior: motion() ? 'smooth' : 'auto', block: 'nearest' });
    f.classList.remove('flash');
    void f.offsetWidth;
    f.classList.add('flash');
    setTimeout(() => f.classList.remove('flash'), 1400);
    return;
  }
  const vs = e.target.closest('.vs-chip[data-host]');
  if (vs) {
    const host = document.getElementById(vs.dataset.host);
    const st = host && states.get(host.id);
    if (!st) return;
    st.vs = st.vs === vs.dataset.vs ? '' : vs.dataset.vs;
    applyVs(host, st);
  }
});

function init() {
  for (const host of $$('.proto-host')) {
    setup(host);
    const st = states.get(host.id);
    if (st) for (const c of $$(`.vs-chip[data-host="${esc(host.id)}"]`)) c.setAttribute('aria-pressed', String(c.dataset.vs === st.vs));
  }
  renderHot();
}

PDO.onPatched(init);
init();

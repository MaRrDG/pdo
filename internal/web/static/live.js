// PDO Studio live layer (track A): live cursors and selection rings, selection
// + floating toolbar, trace-to-v0 popover, "/" chat, command palette and AI
// overlay placement. Everything that writes goes through server endpoints
// (Datastar @post or fetch); this file only moves pixels and sets signals.
//
// It owns window.PDO, the small contract canvas.js and proto.js use:
//   PDO.onPatched(fn)  run fn after the server re-rendered #main content
//                      (rAF-debounced; never for cursor-layer traffic)
//   PDO.select(anchor) select the [data-tgt] element with that data-anchor
//   PDO.deselect()     clear the selection (toolbar, drawer, presence focus)
//   PDO.relayout()     re-anchor cursors, rings, toolbar and overlay after
//                      something moved visually (pan, zoom, transitions)
//   PDO.suppressClick() swallow the next click (after a drag)
//   PDO.anchorEl(a)    element for an anchor id ("view" = #main)
//   PDO.reduceMotion   prefers-reduced-motion
const body = document.body;
const ME = body.dataset.me;
const CURSOR_URL = body.dataset.cursorUrl;
const CHAT_URL = body.dataset.chatUrl;
const PRESENCE_URL = body.dataset.presenceUrl;
const reduceMotion = matchMedia('(prefers-reduced-motion: reduce)').matches;
const $ = (s, r = document) => r.querySelector(s);
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));
const main = () => document.getElementById('main');
const esc = (s) => (window.CSS && CSS.escape ? CSS.escape(s) : String(s).replace(/["\\]/g, '\\$&'));

function anchorEl(a) {
  if (!a || a === 'view') return main();
  return document.querySelector(`[data-anchor="${esc(a)}"]`);
}
function isTyping(el) {
  el = el || document.activeElement;
  return !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
}
// Set a Datastar signal by writing its hidden data-bind input.
function setSig(name, value) {
  const el = document.getElementById('sig-' + name);
  if (!el) return;
  el.value = value;
  el.dispatchEvent(new Event('input', { bubbles: true }));
}
function post(url, data) {
  return fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data), credentials: 'same-origin' });
}
// Anchor-relative position of a viewport point: nearest data-anchor element
// under it (or the main view) plus fractional x/y inside it.
function locate(x, y, target) {
  let el = target && target.closest ? target.closest('[data-anchor]') : null;
  if (el && el.closest('#cursor-layer, .seltool, .palette, .aio, .chat-box, .trace-pop')) el = null;
  if (!el) el = main();
  const r = el.getBoundingClientRect();
  const fx = r.width ? (x - r.left) / r.width : 0;
  const fy = r.height ? (y - r.top) / r.height : 0;
  return { a: el === main() ? 'view' : el.dataset.anchor, x: Math.min(1, Math.max(0, fx)), y: Math.min(1, Math.max(0, fy)) };
}

// ------------------------------------------------------------------ cursors (send)
let mouse = { x: 0, y: 0, target: null };
let selAnchor = '';
let pendingMove = false, lastSend = 0, sendTimer = 0;
const SEND_EVERY = 84; // ms, at most 12 per second
function flushCursor() {
  sendTimer = 0;
  if (!pendingMove || document.hidden) return;
  pendingMove = false;
  lastSend = performance.now();
  const p = locate(mouse.x, mouse.y, mouse.target);
  post(CURSOR_URL, { a: p.a, x: p.x, y: p.y, s: selAnchor }).catch(() => {});
}
function queueCursor() {
  pendingMove = true;
  if (sendTimer) return;
  const wait = Math.max(0, SEND_EVERY - (performance.now() - lastSend));
  sendTimer = setTimeout(flushCursor, wait);
}
addEventListener('pointermove', (e) => {
  mouse = { x: e.clientX, y: e.clientY, target: e.target };
  queueCursor();
}, { passive: true });

// ------------------------------------------------------------------ cursors (draw)
let ringLayer = document.createElement('div');
ringLayer.className = 'ring-layer';
ringLayer.setAttribute('aria-hidden', 'true');
body.appendChild(ringLayer);
let layoutQueued = false;
function queueLayout() {
  if (layoutQueued) return;
  layoutQueued = true;
  requestAnimationFrame(() => { layoutQueued = false; layout(); });
}
function pointAt(a, fx, fy) {
  const el = anchorEl(a) || main();
  const r = el.getBoundingClientRect();
  return { x: r.left + fx * r.width, y: r.top + fy * r.height };
}
// Positions live in a stylesheet this file owns (rules keyed by element id),
// never in inline styles: Datastar's morph resets inline styles on every
// server patch, and writing them back from an observer is what loops.
const posStyle = document.createElement('style');
posStyle.id = 'live-pos';
document.head.appendChild(posStyle);
let posCSS = '';
const idRe = /^[A-Za-z][\w-]{0,63}$/;
function layout() {
  const layer = document.getElementById('cursor-layer');
  const rings = [];
  let css = '';
  if (layer) {
    for (const c of layer.querySelectorAll('.cur')) {
      if (!idRe.test(c.id)) continue;
      if (c.dataset.u === ME) { css += `#${c.id}{display:none}`; continue; }
      const p = pointAt(c.dataset.a, +c.dataset.x, +c.dataset.y);
      css += `#${c.id}{transform:translate(${p.x.toFixed(1)}px,${p.y.toFixed(1)}px)}`;
      if (c.dataset.s) rings.push({ a: c.dataset.s, color: c.style.getPropertyValue('--c'), name: c.querySelector('.cur-name')?.textContent || '' });
    }
    for (const b of layer.querySelectorAll('.bubble')) {
      if (!idRe.test(b.id)) continue;
      const p = pointAt(b.dataset.a, +b.dataset.x, +b.dataset.y);
      css += `#${b.id}{left:${(p.x + 14).toFixed(1)}px;top:${(p.y + 14).toFixed(1)}px}`;
    }
  }
  css += overlayCSS();
  if (css !== posCSS) { posCSS = css; posStyle.textContent = css; }
  // selection rings in each person's colour
  const frag = document.createDocumentFragment();
  for (const r of rings) {
    const el = anchorEl(r.a);
    if (!el || el === main()) continue;
    const b = el.getBoundingClientRect();
    if (!b.width) continue;
    const d = document.createElement('div');
    d.className = 'remote-ring';
    d.style.cssText = `--c:${r.color};left:${b.left - 4}px;top:${b.top - 4}px;width:${b.width + 8}px;height:${b.height + 8}px`;
    const s = document.createElement('span');
    s.textContent = r.name;
    d.appendChild(s);
    frag.appendChild(d);
  }
  ringLayer.replaceChildren(frag);
  placeToolbar();
}
addEventListener('scroll', queueLayout, { passive: true, capture: true });
addEventListener('resize', queueLayout);

// ------------------------------------------------------------------ selection + toolbar
const toolbar = document.getElementById('sel-toolbar');
let selected = null; // { tgt, sel, anchor, label, kind, flag, flagWhy, ai, aiWhy, prompt, trace }
function readTarget(el) {
  const d = el.dataset;
  return { tgt: d.tgt, sel: d.sel || '', anchor: d.anchor || '', label: d.label || d.sel || '', kind: d.kind || '', flag: d.flag || 'deny', flagWhy: d.flagWhy || '',
    ai: d.ai === '1', aiWhy: d.aiWhy || '', prompt: d.prompt || '', trace: (d.trace || '').split(/\s+/).filter(Boolean) };
}
function select(el) {
  selected = readTarget(el);
  selAnchor = selected.anchor;
  setSig('sel', selected.sel);
  setSig('tgt', selected.tgt);
  setSig('anc', selected.anchor);
  post(PRESENCE_URL, { sel: selected.sel }).catch(() => {});
  pendingMove = true; flushCursor();
  showToolbar();
}
function deselect() {
  if (!selected) return;
  selected = null;
  selAnchor = '';
  setSig('sel', ''); setSig('tgt', ''); setSig('anc', '');
  post(PRESENCE_URL, { sel: '' }).catch(() => {});
  pendingMove = true; flushCursor();
  toolbar.hidden = true;
  hideTrace();
}
function showToolbar() {
  if (!selected) return;
  $('.seltool-kind', toolbar).textContent = selected.kind;
  $('.seltool-label', toolbar).textContent = selected.label;
  const why = [];
  for (const b of $$('[data-tb]', toolbar)) {
    const k = b.dataset.tb;
    let off = false, warn = false, title = '';
    if (k === 'refine' || k === 'propose') { off = !selected.ai; title = selected.aiWhy; }
    if (k === 'flag') { off = selected.flag === 'deny'; warn = selected.flag === 'approval'; title = selected.flagWhy; }
    if (k === 'trace') { off = selected.trace.length === 0; title = off ? 'No requirement traced here' : 'Show the v0 source'; }
    b.disabled = off;
    b.classList.toggle('off', off);
    b.classList.toggle('warn', warn);
    b.title = title;
    if ((off || warn) && title && k !== 'trace' && !why.includes(title)) why.push(title);
  }
  const w = $('.seltool-why', toolbar);
  w.textContent = why.length ? why.join('. ') : '';
  w.hidden = !why.length;
  for (const p of $$('.seltool-pane', toolbar)) p.hidden = true;
  toolbar.hidden = false;
  placeToolbar();
}
function placeToolbar() {
  if (!selected || toolbar.hidden) return;
  const el = anchorEl(selected.anchor);
  if (!el || el === main()) { toolbar.style.left = '50%'; toolbar.style.top = '96px'; return; }
  const r = el.getBoundingClientRect();
  const tw = toolbar.offsetWidth, th = toolbar.offsetHeight;
  let top = r.top - th - 10;
  if (top < 92) top = r.bottom + 10;
  let left = r.left + Math.min(r.width / 2, 160) - 24;
  left = Math.max(8, Math.min(innerWidth - tw - 8, left));
  top = Math.max(88, Math.min(innerHeight - th - 8, top));
  toolbar.style.left = left + 'px';
  toolbar.style.top = top + 'px';
}
toolbar.addEventListener('click', (e) => {
  const close = e.target.closest('[data-tb-close]');
  if (close) { deselect(); return; }
  const b = e.target.closest('[data-tb]');
  if (!b || b.disabled) return;
  const k = b.dataset.tb;
  if (k === 'flag' || k === 'propose') {
    const pane = $(`[data-pane="${k}"]`, toolbar);
    const open = pane.hidden;
    for (const p of $$('.seltool-pane', toolbar)) p.hidden = true;
    pane.hidden = !open;
    if (open) {
      const f = $('input, textarea', pane);
      if (k === 'propose' && !f.value) { f.value = selected.prompt; f.dispatchEvent(new Event('input', { bubbles: true })); }
      f.focus();
    }
    placeToolbar();
  } else if (k === 'trace') {
    showTrace();
  } else if (k === 'refine') {
    toolbar.hidden = true;
  }
});
toolbar.addEventListener('click', (e) => {
  if (e.target.closest('[data-tb-submit]')) setTimeout(() => { toolbar.hidden = true; }, 0);
});
toolbar.addEventListener('keydown', (e) => {
  if (e.key === 'Enter' && e.target.matches('[data-pane="flag"] input')) { e.preventDefault(); $('[data-tb-submit="flag"]', toolbar).click(); }
});

let dragMoved = false;
document.addEventListener('click', (e) => {
  if (dragMoved) { dragMoved = false; return; }
  if (e.target.closest('.seltool, .palette, .aio, .trace-pop, .chat-box, .topbar, .stepper, .composer, .drawer, .menu, a[href]')) return;
  const t = e.target.closest('[data-tgt]');
  if (t) { e.preventDefault(); select(t); return; }
  if (e.target.closest('#main') && !e.target.closest('button, input, textarea, select, label, .proto-col')) deselect();
});
document.addEventListener('keydown', (e) => {
  if ((e.key === 'Enter' || e.key === ' ') && !isTyping() && document.activeElement?.matches?.('[data-tgt]')) {
    e.preventDefault(); select(document.activeElement);
  }
});

// ------------------------------------------------------------------ trace to v0 (read-only)
const tracePop = document.getElementById('trace-pop');
let traceData = {};
try { traceData = JSON.parse(document.getElementById('trace-data').textContent || '{}'); } catch { traceData = {}; }
function hideTrace() { tracePop.hidden = true; }
function showTrace(keys, near) {
  keys = keys || (selected ? selected.trace : []);
  tracePop.replaceChildren();
  const h = document.createElement('h4');
  h.innerHTML = '<svg class="ic"><use href="#i-quote"/></svg>';
  h.append(document.createTextNode(`Trace to v0: ${keys.join(', ')}`));
  const x = document.createElement('button');
  x.className = 'icon-btn'; x.type = 'button'; x.setAttribute('aria-label', 'Close');
  x.innerHTML = '<svg class="ic"><use href="#i-x"/></svg>';
  x.onclick = hideTrace;
  h.appendChild(x);
  tracePop.appendChild(h);
  for (const k of keys) {
    const t = traceData[k];
    const item = document.createElement('div');
    item.className = 'trace-item';
    const p = document.createElement('p');
    const b = document.createElement('b'); b.textContent = k + ' ';
    p.append(b, document.createTextNode(t ? `${t.Kind}: ${t.Text}` : 'Not in the frozen brief'));
    item.appendChild(p);
    if (t) {
      const q = document.createElement('blockquote');
      const m = document.createElement('mark'); m.textContent = t.Quote;
      q.append(document.createTextNode((t.Before ? '...' : '') + t.Before), m, document.createTextNode(t.After + (t.After ? '...' : '')));
      item.appendChild(q);
    }
    tracePop.appendChild(item);
  }
  tracePop.hidden = false;
  const ref = near || (selected && anchorEl(selected.anchor)) || toolbar;
  const r = ref.getBoundingClientRect();
  const w = tracePop.offsetWidth, ht = tracePop.offsetHeight;
  let top = r.bottom + 10;
  if (top + ht > innerHeight - 8) top = Math.max(88, r.top - ht - 10);
  tracePop.style.left = Math.max(8, Math.min(innerWidth - w - 8, r.left)) + 'px';
  tracePop.style.top = top + 'px';
}
document.addEventListener('click', (e) => {
  const t = e.target.closest('[data-trace-key]');
  if (t) { showTrace([t.dataset.traceKey], t); return; }
  if (!tracePop.hidden && !e.target.closest('.trace-pop, [data-tb="trace"]')) hideTrace();
});

// ------------------------------------------------------------------ "/" chat
const chatBox = document.getElementById('chat-box');
const chatIn = document.getElementById('chat-input');
let chatAt = null;
function openChat() {
  chatAt = locate(mouse.x, mouse.y, mouse.target);
  const x = Math.min(innerWidth - 300, Math.max(8, mouse.x + 12));
  const y = Math.min(innerHeight - 50, Math.max(90, mouse.y + 12));
  chatBox.style.left = x + 'px';
  chatBox.style.top = y + 'px';
  chatIn.value = '';
  chatIn.placeholder = 'Say something, Enter to send';
  chatBox.hidden = false;
  chatIn.focus();
}
function closeChat() { chatBox.hidden = true; chatIn.blur(); }
chatIn.addEventListener('keydown', async (e) => {
  if (e.key === 'Escape') { e.preventDefault(); closeChat(); return; }
  if (e.key !== 'Enter') return;
  e.preventDefault();
  const t = chatIn.value.trim().slice(0, 140);
  if (!t) { closeChat(); return; }
  const res = await post(CHAT_URL, { a: chatAt.a, x: chatAt.x, y: chatAt.y, t }).catch(() => null);
  if (res && res.status === 429) { chatIn.placeholder = 'One message per second'; chatIn.value = t; return; }
  closeChat();
});
chatIn.addEventListener('blur', () => setTimeout(() => { if (document.activeElement !== chatIn) chatBox.hidden = true; }, 150));

// ------------------------------------------------------------------ command palette
const palette = document.getElementById('palette');
const pq = document.getElementById('palette-q');
let pIndex = 0;
function fuzzy(q, s) {
  if (!q) return 1;
  s = s.toLowerCase();
  const direct = s.indexOf(q);
  if (direct >= 0) return 1000 - direct;
  let i = 0, score = 0, last = -1;
  for (const ch of q) {
    const j = s.indexOf(ch, i);
    if (j < 0) return 0;
    score += j === last + 1 ? 5 : 1;
    last = j; i = j + 1;
  }
  return score;
}
function visibleCmds() { return $$('#palette-cmds .cmd').filter((c) => !c.hidden); }
function filterPalette() {
  const q = pq.value.trim().toLowerCase();
  const list = document.getElementById('palette-cmds');
  if (!list) return;
  let any = false;
  for (const g of $$('.pg', list)) {
    const cmds = $$('.cmd', g).map((c) => ({ c, s: fuzzy(q, c.dataset.label + ' ' + c.dataset.kw) }));
    let n = 0;
    for (const { c, s } of cmds) { c.hidden = s <= 0; if (s > 0) n++; }
    if (q) cmds.filter((x) => x.s > 0).sort((a, b) => b.s - a.s).forEach((x) => g.appendChild(x.c));
    g.hidden = n === 0;
    any = any || n > 0;
  }
  list.classList.toggle('none', !any);
  pIndex = 0;
  markCur();
  quietPalette();
}
function markCur() {
  const v = visibleCmds();
  v.forEach((c, i) => c.classList.toggle('is-active', i === pIndex));
  const c = v[pIndex];
  if (c) { c.scrollIntoView({ block: 'nearest' }); pq.setAttribute('aria-activedescendant', ''); }
}
function openPalette() {
  palette.hidden = false;
  pq.value = '';
  filterPalette();
  pq.focus();
}
function closePalette() { palette.hidden = true; }
function runCmd(c) {
  if (!c) return;
  if (c.classList.contains('off')) {
    c.animate?.([{ transform: 'translateX(0)' }, { transform: 'translateX(-4px)' }, { transform: 'translateX(4px)' }, { transform: 'translateX(0)' }], { duration: 180 });
    return;
  }
  const act = $('.cmd-act', c);
  if (!act) return;
  closePalette();
  if (act.tagName === 'A') { location.href = act.href; return; }
  if (act.dataset.js) { runJS(act.dataset.js); return; }
  act.click();
}
function runJS(kind) {
  if (!selected) { flashToast('Select a branch, intent, BPMN task or screen on the canvas first'); return; }
  if (kind === 'refine') { $('[data-tb="refine"]', toolbar).click(); }
  if (kind === 'flag') { showToolbar(); $('[data-tb="flag"]', toolbar).click(); }
  if (kind === 'trace') { showTrace(); }
}
function flashToast(msg) {
  const t = document.getElementById('toast');
  if (!t) return;
  const d = document.createElement('div');
  d.id = 'toast'; d.className = 'toast warn'; d.setAttribute('role', 'status');
  d.innerHTML = '<svg class="ic" aria-hidden="true"><use href="#i-info"/></svg>';
  const s = document.createElement('span'); s.textContent = msg; d.appendChild(s);
  t.replaceWith(d);
}
pq.addEventListener('input', filterPalette);
pq.addEventListener('keydown', (e) => {
  const v = visibleCmds();
  if (e.key === 'ArrowDown') { e.preventDefault(); pIndex = Math.min(v.length - 1, pIndex + 1); markCur(); }
  else if (e.key === 'ArrowUp') { e.preventDefault(); pIndex = Math.max(0, pIndex - 1); markCur(); }
  else if (e.key === 'Enter') { e.preventDefault(); runCmd(v[pIndex]); }
  else if (e.key === 'Escape') { e.preventDefault(); closePalette(); }
});
palette.addEventListener('click', (e) => {
  if (e.target.closest('[data-palette-close]')) { closePalette(); return; }
  const c = e.target.closest('.cmd');
  if (c && !e.target.closest('.cmd-act')) runCmd(c);
});
palette.addEventListener('mousemove', (e) => {
  const c = e.target.closest('.cmd');
  if (!c) return;
  const i = visibleCmds().indexOf(c);
  if (i >= 0 && i !== pIndex) { pIndex = i; visibleCmds().forEach((x, j) => x.classList.toggle('is-active', j === i)); }
});
document.addEventListener('click', (e) => { if (e.target.closest('[data-palette-open]')) openPalette(); });

document.addEventListener('keydown', (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault();
    palette.hidden ? openPalette() : closePalette();
    return;
  }
  if (e.key === 'Escape') {
    if (!palette.hidden) { closePalette(); return; }
    if (!tracePop.hidden) { hideTrace(); return; }
    if (!isTyping()) deselect();
    return;
  }
  if (e.key === '/' && !e.ctrlKey && !e.metaKey && !e.altKey && !isTyping() && palette.hidden) {
    e.preventDefault();
    openChat();
  }
});

// ------------------------------------------------------------------ AI overlay placement
// The AI overlay sits next to its target (data-at) when the target is on
// screen, else docked bottom-right (the CSS default). Returned as CSS rules.
function overlayCSS() {
  const o = document.getElementById('ai-overlay');
  if (!o || o.hidden || !o.dataset.at) return '';
  const el = anchorEl(o.dataset.at);
  if (!el || el === main()) return '';
  const r = el.getBoundingClientRect();
  if (r.bottom < 80 || r.top > innerHeight) return '';
  const w = o.offsetWidth, h = o.offsetHeight;
  let top = r.bottom + 12, above = false;
  if (top + h > innerHeight - 12 && r.top - h - 12 > 88) { top = r.top - h - 12; above = true; }
  top = Math.max(88, Math.min(innerHeight - h - 12, top));
  const left = Math.max(12, Math.min(innerWidth - w - 12, r.left));
  const tail = Math.max(14, Math.min(w - 24, r.left + Math.min(r.width / 2, 60) - left));
  return `#ai-overlay{left:${left.toFixed(0)}px;top:${top.toFixed(0)}px;right:auto;bottom:auto}` +
    `#ai-overlay::before{content:"";position:absolute;left:${tail.toFixed(0)}px;width:10px;height:10px;background:var(--surface);` +
    `border-left:1px solid #d6dafe;border-top:1px solid #d6dafe;${above ? 'bottom:-6px;transform:rotate(225deg)' : 'top:-6px;transform:rotate(45deg)'}}`;
}
document.addEventListener('click', (e) => {
  if (e.target.closest('[data-aio-close]')) document.getElementById('ai-overlay').hidden = true;
});


// ------------------------------------------------------------------ patch lifecycle
// No subtree attribute observers over areas scripts mutate. Four narrow
// observers, each rAF-debounced or guarded so our own writes cannot loop:
//  - #main childList only (server re-renders), ignoring the prototype host
//    and the zoom label (written by canvas.js);
//  - #cursor-layer (server cursor patches) -> layout only;
//  - #ai-overlay (server overlay patches) -> placement only;
//  - #palette children (re-rendered command list) -> re-filter, then drop
//    the records our own re-ordering produced.
const patchedFns = [];
let patchQueued = false;
function runPatched() {
  patchQueued = false;
  for (const fn of patchedFns) { try { fn(); } catch (err) { console.error(err); } }
  if (selected) {
    const el = anchorEl(selected.anchor);
    if (el && el !== main() && el.dataset.tgt) selected = readTarget(el);
    if (!toolbar.hidden) showToolbar();
  }
  queueLayout();
}
function queuePatched() {
  if (patchQueued) return;
  patchQueued = true;
  requestAnimationFrame(runPatched);
}
new MutationObserver((muts) => {
  for (const m of muts) {
    const t = m.target;
    if (t.closest && (t.closest('.proto-host') || t.closest('[data-pz-val]'))) continue;
    queuePatched();
    return;
  }
}).observe(main(), { childList: true, subtree: true });

const layerEl = document.getElementById('cursor-layer');
if (layerEl) new MutationObserver(queueLayout).observe(layerEl, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-a', 'data-x', 'data-y', 'data-s'] });
const overlayEl = document.getElementById('ai-overlay');
if (overlayEl) new MutationObserver(queueLayout).observe(overlayEl, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-at', 'hidden'] });

const paletteObs = new MutationObserver(() => { if (!palette.hidden) filterPalette(); });
paletteObs.observe(palette, { childList: true, subtree: true });
function quietPalette() { paletteObs.takeRecords(); }

// toasts fade by CSS; under reduced motion they are removed after 5 s
let toastTimer = 0;
new MutationObserver(() => {
  const t = document.getElementById('toast');
  if (!t || !t.classList.contains('toast')) return;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { if (t.isConnected) { t.replaceChildren(); t.className = ''; } }, 5200);
}).observe(body, { childList: true });

// ------------------------------------------------------------------ window.PDO
window.PDO = Object.freeze({
  onPatched(fn) { if (typeof fn === 'function') patchedFns.push(fn); },
  select(anchor) {
    const el = anchorEl(anchor);
    if (!el || el === main() || !el.dataset.tgt) return false;
    select(el);
    return true;
  },
  deselect,
  relayout: queueLayout,
  suppressClick() { dragMoved = true; },
  anchorEl,
  reduceMotion,
});

// restore the selection the server rendered (focus in the URL)
const pre = document.querySelector('[data-tgt].is-sel');
if (pre) { selected = readTarget(pre); selAnchor = selected.anchor; }
queueLayout();
// keep remote cursors attached while things animate (drawer, prototype)
setInterval(() => { if (layerEl && layerEl.children.length) queueLayout(); }, 250);

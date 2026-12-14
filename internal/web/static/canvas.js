// Intents & BPMN canvas (track B): pan by drag, zoom by wheel (cursor
// centred), +/- and fit buttons or keys, a dot grid that pans and zooms with
// the content, a flow switcher, and the plan cards' exit-criteria toggles.
// Talks to the live layer only through window.PDO.
//
// All view state lives in a stylesheet this file owns (<style id="canvas-pz">):
// per canvas the .pz-stage transform, the grid offset/size and the zoom
// label; per flow group the visible flow; per plan card whether its exit
// criteria are open. Never inline styles or data-* attributes: Datastar's
// morph resets those on every server patch. A pan or zoom rewrites that one
// sheet and nothing else; it never re-binds, so it cannot feed back into any
// observer.
const PDO = window.PDO;
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));

const views = new Map(); // canvas id -> {x, y, k, auto}; survives server re-renders
const flowSel = new Map(); // flow group id -> flow id
const exitOpen = new Set(); // plan card anchors with exit criteria expanded
const bound = new WeakSet(); // canvas elements with listeners attached
const idRe = /^[A-Za-z][\w-]{0,79}$/;
const anchorRe = /^[\w.-]{1,100}$/;
const GRID = 20; // dot pitch at 100%, matches canvas.css
const K_MIN = 0.2, K_MAX = 3;
const sheet = document.createElement('style');
sheet.id = 'canvas-pz';
document.head.appendChild(sheet);
let sheetCSS = '';

function writeSheet() {
  let css = '';
  for (const [id, st] of views) {
    if (!idRe.test(id)) continue;
    let g = GRID * st.k;
    while (g < 10) g *= 2;
    while (g > 40) g /= 2;
    css += `#${id}>.pz-stage{transform:translate(${st.x.toFixed(1)}px,${st.y.toFixed(1)}px) scale(${st.k.toFixed(4)})}`;
    css += `#${id}{background-size:${g.toFixed(2)}px ${g.toFixed(2)}px;background-position:${st.x.toFixed(1)}px ${st.y.toFixed(1)}px}`;
    css += `.zoom-val[data-pz-val="${id}"]::after{content:"${Math.round(st.k * 100)}%"}`;
  }
  for (const [grp, fid] of flowSel) {
    if (!idRe.test(grp) || !idRe.test(fid)) continue;
    css += `#${grp} .flow-pane{display:none}#${grp} .flow-pane[data-flow="${fid}"]{display:block}`;
    css += `.flow-tab[data-flow-for="${grp}"]{background:none;color:var(--muted);box-shadow:none}`;
    css += `.flow-tab[data-flow-for="${grp}"][data-flow-tab="${fid}"]{background:var(--surface);color:var(--ink);box-shadow:0 1px 2px rgba(24,24,27,.08)}`;
  }
  for (const a of exitOpen) {
    if (!anchorRe.test(a)) continue;
    css += `.exit-list[data-exit-for="${a}"]{display:block}[data-exit-toggle="${a}"] .ic{transform:rotate(90deg)}`;
  }
  if (css !== sheetCSS) { sheetCSS = css; sheet.textContent = css; }
}

function set(c, st) {
  views.set(c.id, st);
  writeSheet();
  PDO.relayout();
}

// fit centres the diagram, leaving room for the floating flow bar (top) and
// the agent composer (bottom).
function fit(c) {
  const svg = c.querySelector('svg.bpmn');
  if (!svg || !c.clientWidth || !c.clientHeight) return false;
  const w = +svg.getAttribute('width') || 1, h = +svg.getAttribute('height') || 1;
  const cw = c.clientWidth, ch = c.clientHeight;
  let top = 64, bottom = document.querySelector('.composer') ? 116 : 40;
  if (ch - top - bottom < 240) { top = 24; bottom = 24; }
  const k = Math.max(K_MIN, Math.min(1.25, Math.min((cw - 64) / w, (ch - top - bottom) / h)));
  set(c, { k, x: (cw - w * k) / 2, y: top + (ch - top - bottom - h * k) / 2, auto: true });
  return true;
}

function zoomAt(c, factor, cx, cy) {
  const st = views.get(c.id) || { x: 0, y: 0, k: 1 };
  const r = c.getBoundingClientRect();
  const px = (cx ?? r.left + r.width / 2) - r.left, py = (cy ?? r.top + r.height / 2) - r.top;
  const k = Math.max(K_MIN, Math.min(K_MAX, st.k * factor));
  const f = k / st.k;
  set(c, { k, x: px - (px - st.x) * f, y: py - (py - st.y) * f, auto: false });
}

function panBy(c, dx, dy) {
  const st = views.get(c.id) || { x: 0, y: 0, k: 1 };
  set(c, { k: st.k, x: st.x + dx, y: st.y + dy, auto: false });
}

function bind(c) {
  if (bound.has(c)) return;
  bound.add(c);
  c.addEventListener('wheel', (e) => {
    e.preventDefault();
    const d = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaY; // lines -> px
    zoomAt(c, Math.exp(-d * (e.ctrlKey ? 0.01 : 0.0015)), e.clientX, e.clientY);
  }, { passive: false });
  // A drag pans; it must never start a native text selection over the SVG
  // labels (node, gateway and edge labels, intent keys). Three layers:
  // user-select:none on the canvas (canvas.css), no default action on a
  // primary pointerdown, and selectstart cancelled. Cancelling pointerdown
  // also drops the compatibility mousedown, so focus moves by hand: a press
  // on a node focuses the node, elsewhere the canvas (keys keep working).
  let drag = null;
  c.addEventListener('selectstart', (e) => e.preventDefault());
  c.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || !e.isPrimary) return;
    e.preventDefault();
    const f = e.target.closest?.('[tabindex]');
    const to = f && c.contains(f) ? f : c;
    if (document.activeElement !== to) to.focus({ preventScroll: true });
    const st = views.get(c.id) || { x: 0, y: 0, k: 1 };
    drag = { sx: e.clientX, sy: e.clientY, x: st.x, y: st.y, moved: false, id: e.pointerId };
  });
  c.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.sx, dy = e.clientY - drag.sy;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    if (!drag.moved) {
      drag.moved = true;
      c.classList.add('panning');
      c.setPointerCapture(drag.id);
      const s = window.getSelection?.();
      if (s && s.rangeCount && !s.isCollapsed) s.removeAllRanges(); // a pan is not a text selection
    }
    const st = views.get(c.id) || { k: 1 };
    set(c, { k: st.k, x: drag.x + dx, y: drag.y + dy, auto: false });
  });
  const end = (e) => {
    if (drag && e.pointerId !== drag.id) return;
    if (drag && drag.moved) PDO.suppressClick(); // a pan is not a selection
    drag = null;
    c.classList.remove('panning');
  };
  c.addEventListener('pointerup', end);
  c.addEventListener('pointercancel', end);
  c.addEventListener('keydown', (e) => {
    if (e.target !== c || e.ctrlKey || e.metaKey || e.altKey) return;
    const step = e.shiftKey ? 160 : 48;
    const act = {
      '+': () => zoomAt(c, 1.2), '=': () => zoomAt(c, 1.2), '-': () => zoomAt(c, 1 / 1.2), '0': () => fit(c),
      ArrowLeft: () => panBy(c, step, 0), ArrowRight: () => panBy(c, -step, 0), ArrowUp: () => panBy(c, 0, step), ArrowDown: () => panBy(c, 0, -step),
    }[e.key];
    if (act) { e.preventDefault(); act(); }
  });
}

// syncAria re-applies state attributes the server cannot know (the morph
// resets them on every patch; they are not used for state, only announced).
function syncAria() {
  for (const b of $$('.flow-tab[data-flow-tab]')) {
    const cur = flowSel.get(b.dataset.flowFor);
    const on = cur ? cur === b.dataset.flowTab : b.classList.contains('is-default');
    if (b.getAttribute('aria-pressed') !== String(on)) b.setAttribute('aria-pressed', String(on));
  }
  for (const b of $$('[data-exit-toggle]')) {
    const on = exitOpen.has(b.dataset.exitToggle);
    if (b.getAttribute('aria-expanded') !== String(on)) b.setAttribute('aria-expanded', String(on));
  }
}

// init runs at load and after server re-renders: binds new canvases and fits
// canvases seen for the first time (or hidden until now); known canvases
// keep the user's view.
function init() {
  for (const c of $$('.pz')) {
    if (!idRe.test(c.id)) continue;
    bind(c);
    if (!views.has(c.id)) fit(c);
  }
  syncAria();
}

function switchFlow(grp, fid) {
  if (!idRe.test(grp) || !idRe.test(fid)) return;
  flowSel.set(grp, fid);
  writeSheet();
  const c = document.getElementById('pz-' + fid);
  if (c && !views.has(c.id)) fit(c);
  syncAria();
  PDO.relayout();
}

// Exit-criteria toggles sit inside selectable plan cards: handle them in the
// capture phase so the click does not also select the card.
document.addEventListener('click', (e) => {
  const t = e.target.closest?.('[data-exit-toggle]');
  if (!t) return;
  e.stopPropagation();
  e.preventDefault();
  const a = t.dataset.exitToggle;
  if (!anchorRe.test(a)) return;
  if (exitOpen.has(a)) exitOpen.delete(a); else exitOpen.add(a);
  writeSheet();
  syncAria();
  PDO.relayout();
}, true);

document.addEventListener('click', (e) => {
  const b = e.target.closest('[data-pz-act]');
  if (b) {
    const c = document.getElementById(b.dataset.pzFor);
    if (!c) return;
    if (b.dataset.pzAct === 'in') zoomAt(c, 1.2);
    else if (b.dataset.pzAct === 'out') zoomAt(c, 1 / 1.2);
    else fit(c);
    return;
  }
  const ft = e.target.closest('[data-flow-tab]');
  if (ft) { switchFlow(ft.dataset.flowFor, ft.dataset.flowTab); return; }
  // inspector drawer: it opens from $sel (Datastar); closing clears the selection
  if (e.target.closest('[data-drawer-close]')) PDO.deselect();
});
document.addEventListener('transitionend', (e) => { if (e.target.classList?.contains('drawer')) PDO.relayout(); });

// keep an untouched (auto-fitted) canvas fitted when the window resizes
let resizeQueued = false;
window.addEventListener('resize', () => {
  if (resizeQueued) return;
  resizeQueued = true;
  requestAnimationFrame(() => {
    resizeQueued = false;
    for (const c of $$('.pz')) {
      const st = views.get(c.id);
      if (!st || st.auto) fit(c);
    }
  });
});

PDO.onPatched(init);
init();

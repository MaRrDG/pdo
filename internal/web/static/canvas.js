// Intents & BPMN canvas (track B): pan by drag, zoom by wheel or buttons,
// fit to screen, inspector drawer close. Talks to the live layer only through
// window.PDO.
//
// Pan/zoom state lives in a stylesheet this file owns (one rule per canvas:
// the .pz-stage transform and the zoom label), never in inline styles or
// data-* attributes: Datastar's morph resets those on every server patch.
// A pan or zoom rewrites that one rule and nothing else; it never re-binds or
// re-fits, so it cannot feed back into any observer.
const PDO = window.PDO;
const $$ = (s, r = document) => Array.from(r.querySelectorAll(s));

const views = new Map(); // canvas id -> {x, y, k}; survives server re-renders
const bound = new WeakSet(); // canvas elements with listeners attached
const idRe = /^[A-Za-z][\w-]{0,79}$/;
const sheet = document.createElement('style');
sheet.id = 'canvas-pz';
document.head.appendChild(sheet);
let sheetCSS = '';

function writeSheet() {
  let css = '';
  for (const [id, st] of views) {
    if (!idRe.test(id)) continue;
    css += `#${id} > .pz-stage{transform:translate(${st.x.toFixed(1)}px,${st.y.toFixed(1)}px) scale(${st.k.toFixed(4)})}`;
    css += `.zoom-val[data-pz-val="${id}"]::after{content:"${Math.round(st.k * 100)}%"}`;
  }
  if (css !== sheetCSS) { sheetCSS = css; sheet.textContent = css; }
}

function set(c, st) {
  views.set(c.id, st);
  writeSheet();
  PDO.relayout();
}

function fit(c) {
  const svg = c.querySelector('svg.bpmn');
  if (!svg || !c.clientWidth) return;
  const w = +svg.getAttribute('width') || 1, h = +svg.getAttribute('height') || 1;
  const cw = c.clientWidth, ch = c.clientHeight;
  const k = Math.max(0.2, Math.min(1.4, Math.min((cw - 40) / w, (ch - 40) / h)));
  set(c, { k, x: (cw - w * k) / 2, y: (ch - h * k) / 2 });
}

function zoomAt(c, factor, cx, cy) {
  const st = views.get(c.id) || { x: 0, y: 0, k: 1 };
  const r = c.getBoundingClientRect();
  const px = (cx ?? r.left + r.width / 2) - r.left, py = (cy ?? r.top + r.height / 2) - r.top;
  const k = Math.max(0.2, Math.min(3, st.k * factor));
  const f = k / st.k;
  set(c, { k, x: px - (px - st.x) * f, y: py - (py - st.y) * f });
}

function bind(c) {
  if (bound.has(c)) return;
  bound.add(c);
  c.addEventListener('wheel', (e) => { e.preventDefault(); zoomAt(c, Math.exp(-e.deltaY * 0.0015), e.clientX, e.clientY); }, { passive: false });
  let drag = null;
  c.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    const st = views.get(c.id) || { x: 0, y: 0, k: 1 };
    drag = { sx: e.clientX, sy: e.clientY, x: st.x, y: st.y, moved: false, id: e.pointerId };
  });
  c.addEventListener('pointermove', (e) => {
    if (!drag) return;
    const dx = e.clientX - drag.sx, dy = e.clientY - drag.sy;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    if (!drag.moved) { drag.moved = true; c.classList.add('panning'); c.setPointerCapture(drag.id); }
    set(c, { k: views.get(c.id).k, x: drag.x + dx, y: drag.y + dy });
  });
  const end = () => {
    if (drag && drag.moved) PDO.suppressClick(); // a pan is not a selection
    drag = null;
    c.classList.remove('panning');
  };
  c.addEventListener('pointerup', end);
  c.addEventListener('pointercancel', end);
}

// init runs at load and after server re-renders: binds new canvases and fits
// canvases seen for the first time; known canvases keep the user's view.
function init() {
  for (const c of $$('.pz')) {
    if (!idRe.test(c.id)) continue;
    bind(c);
    if (!views.has(c.id)) fit(c);
  }
}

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
  // inspector drawer: it opens from $sel (Datastar); closing clears the selection
  if (e.target.closest('[data-drawer-close]')) PDO.deselect();
});
document.addEventListener('transitionend', (e) => { if (e.target.classList?.contains('drawer')) PDO.relayout(); });

PDO.onPatched(init);
init();

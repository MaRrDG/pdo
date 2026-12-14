// Plan branch panel: a click (or Enter / Space) on a plan card's body opens
// the branch expanded in a slide-over. The open branch is the URL's
// ?branch=<key>: pushed on open (Back steps through what was opened, a
// refresh or a shared link reopens it), replaced on close. The server
// renders the panel into #bx-host, outside #main: the stream's morph
// never touches it; this file asks for a fresh copy (Datastar @get through
// the host's bx-load event) on open, on history moves and after every server
// re-render of #main. Its actions drive the floating toolbar, so they use the
// toolbar's endpoints and the server's permission checks unchanged.
// Talks to the live layer only through window.PDO.
const PDO = window.PDO;
const host = document.getElementById('bx-host');

if (host && PDO) {
  const keyRe = /^[\w.-]{1,80}$/;
  let openKey = ''; // the branch the panel shows or is loading
  let wantFocus = false;
  let returnTo = null; // element focused before the panel opened

  const panel = () => host.querySelector('.bx');
  const urlFor = (key) => {
    const u = new URL(location.href);
    if (key) u.searchParams.set('branch', key); else u.searchParams.delete('branch');
    return u.pathname + u.search + u.hash;
  };
  const load = (key) => {
    const src = host.dataset.src;
    if (!src) return;
    host.dispatchEvent(new CustomEvent('bx-load', { detail: src + '&branch=' + encodeURIComponent(key) }));
  };
  const isTyping = (el = document.activeElement) => !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

  function open(key, { push = true, from = null } = {}) {
    if (!keyRe.test(key)) return;
    if (push && new URLSearchParams(location.search).get('branch') !== key) history.pushState({ bx: key }, '', urlFor(key));
    if (!openKey) returnTo = from || document.activeElement;
    openKey = key;
    wantFocus = true;
    const p = panel();
    if (p && p.dataset.key === key) settle(); else load(key);
  }

  function close({ fromHistory = false } = {}) {
    if (!openKey && !panel()) return;
    openKey = '';
    wantFocus = false;
    host.replaceChildren();
    PDO.deselect();
    if (!fromHistory) history.replaceState(null, '', urlFor(''));
    const card = returnTo && returnTo.isConnected ? returnTo : null;
    returnTo = null;
    if (card && card.focus) card.focus({ preventScroll: true });
    PDO.relayout();
  }

  // settle runs when the host's content changed: drop a stale panel (closed
  // or another branch meanwhile), move focus in after an open.
  function settle() {
    const p = panel();
    if (p && p.dataset.key !== openKey) {
      host.replaceChildren();
      return;
    }
    if (p && wantFocus) {
      wantFocus = false;
      if (!p.contains(document.activeElement)) p.focus({ preventScroll: true });
    }
    PDO.relayout();
  }
  new MutationObserver(settle).observe(host, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-key'] });

  // card body -> open (capture: before live.js turns the click into a
  // selection). Links, buttons and the exit-criteria toggle keep their own
  // behaviour; a click that ends a text selection inside the card does not open.
  document.addEventListener('click', (e) => {
    const card = e.target.closest?.('#main .pcard[data-sel]');
    if (!card) return;
    if (e.target.closest('a[href], button, input, textarea, select, label, [data-exit-toggle]')) return;
    const s = window.getSelection?.();
    if (s && !s.isCollapsed && card.contains(s.anchorNode)) return;
    e.preventDefault();
    e.stopPropagation();
    open(card.dataset.sel, { from: card });
  }, true);

  // in the panel: close, open another branch in place, actions
  document.addEventListener('click', (e) => {
    if (!host.contains(e.target)) return;
    if (e.target.closest('[data-bx-close]')) { e.preventDefault(); close(); return; }
    const o = e.target.closest('a[data-bx-open]');
    if (o && !e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) { e.preventDefault(); open(o.dataset.bxOpen); return; }
    const b = e.target.closest('[data-bx-act]');
    if (!b) return;
    e.stopPropagation();
    const t = b.closest('[data-tgt]');
    if (!t || !PDO.select(t.dataset.anchor)) return;
    const tb = document.querySelector(`#sel-toolbar [data-tb="${b.dataset.bxAct}"]`);
    if (tb && !tb.disabled) tb.click();
  }, true);

  // Enter / Space on a focused card opens it (live.js would select it);
  // Escape closes the panel once nothing above it (palette, trace popover,
  // toolbar, an input) wants the key first.
  document.addEventListener('keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const a = document.activeElement;
    if ((e.key === 'Enter' || e.key === ' ') && a && a.matches?.('#main .pcard[data-sel]') && !isTyping()) {
      e.preventDefault();
      e.stopPropagation();
      open(a.dataset.sel, { from: a });
      return;
    }
    if (e.key !== 'Escape' || !openKey || isTyping()) return;
    const up = (id) => { const el = document.getElementById(id); return el && !el.hidden; };
    if (up('palette') || up('trace-pop') || up('sel-toolbar')) return;
    e.preventDefault();
    close();
  }, true);

  window.addEventListener('popstate', () => {
    const key = new URLSearchParams(location.search).get('branch') || '';
    if (key && keyRe.test(key)) open(key, { push: false });
    else if (openKey || panel()) close({ fromHistory: true });
  });

  // keep the open panel current after server re-renders of #main
  PDO.onPatched(() => { if (openKey) load(openKey); });

  // the server rendered it for ?branch= (refresh or a shared link)
  const first = panel();
  if (first) { openKey = first.dataset.key; wantFocus = true; settle(); }
}

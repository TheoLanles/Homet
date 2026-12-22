/* Homet UI kit — les mêmes composants servent à l'app et aux plugins (Homet.ui). */
(function () {
  'use strict';

  function el(tag, props, ...children) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(props || {})) {
      if (v == null || v === false) continue;
      if (k === 'class') node.className = v;
      else if (k === 'dataset') Object.assign(node.dataset, v);
      else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v);
      else if (k.startsWith('on') && typeof v === 'function') node.addEventListener(k.slice(2).toLowerCase(), v);
      else if (k in node && k !== 'list') { try { node[k] = v; } catch { node.setAttribute(k, v); } }
      else node.setAttribute(k, v === true ? '' : v);
    }
    append(node, children);
    return node;
  }
  function append(node, children) {
    for (const c of children.flat(Infinity)) {
      if (c == null || c === false) continue;
      node.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
  }

  // Icônes : tracés du jeu Lucide (ISC), 24×24, trait 1.5, extrémités rondes.
  // Un élément est soit un tracé (chaîne), soit un cercle [cx, cy, r].
  const ICONS = {
    plus: ['M5 12h14', 'M12 5v14'],
    edit: ['M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z', 'm15 5 4 4'],
    copy: ['M10 8h10a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H10a2 2 0 0 1-2-2V10a2 2 0 0 1 2-2z', 'M4 16a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2'],
    lock: ['M5 11h14a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a2 2 0 0 1 2-2z', 'M7 11V7a5 5 0 0 1 10 0v4'],
    trash: ['M3 6h18', 'M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6', 'M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2', 'M10 11v6', 'M14 11v6'],
    gear: ['M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z', [12, 12, 3]],
    sun: [[12, 12, 4], 'M12 2v2', 'M12 20v2', 'm4.93 4.93 1.41 1.41', 'm17.66 17.66 1.41 1.41', 'M2 12h2', 'M20 12h2', 'm6.34 17.66-1.41 1.41', 'm19.07 4.93-1.41 1.41'],
    moon: ['M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z'],
    check: ['M20 6 9 17l-5-5'],
    x: ['M18 6 6 18', 'm6 6 12 12'],
    upload: ['M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4', 'm17 8-5-5-5 5', 'M12 3v12'],
    folder: ['M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z'],
    up: ['m18 15-6-6-6 6'],
    dock: ['m7 7 10 10', 'M17 7v10H7'],
    undock: ['M7 17V7h10', 'M17 17 7 7'],
    down: ['m6 9 6 6 6-6'],
    search: [[11, 11, 8], 'm21 21-4.3-4.3'],
    grid: ['M3 5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z', 'M13 5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2z', 'M3 15a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z', 'M13 15a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-4a2 2 0 0 1-2-2z'],
  };
  function icon(name, size = 18) {
    const NS = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(NS, 'svg');
    for (const [k, v] of Object.entries({ viewBox: '0 0 24 24', width: size, height: size, fill: 'none', stroke: 'currentColor',
      'stroke-width': '1.5', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' })) svg.setAttribute(k, v);
    for (const part of ICONS[name] || ICONS.grid) {
      const n = Array.isArray(part) ? document.createElementNS(NS, 'circle') : document.createElementNS(NS, 'path');
      if (Array.isArray(part)) { n.setAttribute('cx', part[0]); n.setAttribute('cy', part[1]); n.setAttribute('r', part[2]); }
      else n.setAttribute('d', part);
      svg.append(n);
    }
    return svg;
  }

  function button({ label, icon: ic, variant = 'default', title, onClick, type = 'button' } = {}) {
    return el('button', { class: 'btn btn-' + variant, type, title, 'aria-label': title || label, onClick },
      ic && icon(ic, 16), label && el('span', {}, label));
  }

  function iconButton({ icon: ic, title, onClick, active } = {}) {
    return el('button', { class: 'icon-btn' + (active ? ' is-active' : ''), type: 'button', title, 'aria-label': title, onClick }, icon(ic));
  }

  let uid = 0;
  function field({ label, type = 'text', value = '', placeholder = '', hint, onInput, attrs = {} } = {}) {
    const id = 'f' + ++uid;
    const input = el('input', { id, type, value, placeholder, spellcheck: false, ...attrs });
    if (onInput) input.addEventListener('input', () => onInput(input.value, input));
    const root = el('div', { class: 'field' }, el('label', { for: id }, label), input, hint && el('small', {}, hint));
    return { root, input };
  }

  // Menu déroulant maison : bouton + liste flottante (hors de la modale, pour ne pas être coupée).
  function select({ label, value, options, onChange }) {
    const id = 'f' + ++uid;
    const text = el('span', { class: 'dd-value' });
    const btn = el('button', { id, type: 'button', class: 'dd', role: 'combobox', 'aria-haspopup': 'listbox', 'aria-expanded': 'false' }, text, icon('down', 16));
    let current = options.some(o => o.value === value) ? value : options[0]?.value;
    let pop = null, active = 0;
    const show = () => { text.textContent = options.find(o => o.value === current)?.label ?? ''; };

    function close() {
      if (!pop) return;
      pop.remove(); pop = null; btn.setAttribute('aria-expanded', 'false'); btn.removeAttribute('aria-activedescendant');
      document.removeEventListener('pointerdown', outside, true);
      window.removeEventListener('resize', close); window.removeEventListener('scroll', scrolled, true);
    }
    const outside = e => { if (!pop.contains(e.target) && !btn.contains(e.target)) close(); };
    const scrolled = e => { if (e.target !== pop) close(); };
    function highlight(i) {
      active = (i + options.length) % options.length;
      [...pop.children].forEach((c, n) => c.classList.toggle('active', n === active));
      pop.children[active].scrollIntoView({ block: 'nearest' });
      btn.setAttribute('aria-activedescendant', pop.children[active].id);
    }
    function pick(i) {
      const next = options[i].value;
      close(); btn.focus();
      if (next !== current) { current = next; show(); onChange && onChange(next); }
    }
    function open() {
      pop = el('div', { class: 'dd-pop', role: 'listbox' }, options.map((o, i) => {
        const row = el('div', { id: id + '-' + i, class: 'dd-opt', role: 'option', 'aria-selected': String(o.value === current) }, el('span', {}, o.label), o.value === current && icon('check', 16));
        row.addEventListener('pointermove', () => { if (active !== i) highlight(i); });
        row.addEventListener('mousedown', e => e.preventDefault());   // le bouton garde le focus
        row.addEventListener('click', () => pick(i));
        return row;
      }));
      document.body.append(pop);
      const r = btn.getBoundingClientRect(), h = pop.offsetHeight;
      const above = r.bottom + 4 + h > innerHeight && r.top - 4 - h > 0;
      Object.assign(pop.style, { left: r.left + 'px', width: r.width + 'px', top: (above ? r.top - 4 - h : r.bottom + 4) + 'px' });
      btn.setAttribute('aria-expanded', 'true');
      highlight(Math.max(0, options.findIndex(o => o.value === current)));
      document.addEventListener('pointerdown', outside, true);
      window.addEventListener('resize', close); window.addEventListener('scroll', scrolled, true);
    }
    btn.addEventListener('click', () => (pop ? close() : open()));
    btn.addEventListener('blur', close);
    btn.addEventListener('keydown', e => {
      const moves = { ArrowDown: () => active + 1, ArrowUp: () => active - 1, Home: () => 0, End: () => options.length - 1 };
      if (moves[e.key]) { e.preventDefault(); if (!pop) return open(); highlight(moves[e.key]()); }
      else if (pop && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); pick(active); }
      else if (pop && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
      else if (e.key === 'Tab') close();
    });
    show();
    return { root: el('div', { class: 'field' }, el('label', { for: id }, label), btn), select: btn };
  }

  function range({ label, value, min = 0, max = 100, step = 1, unit = '', onInput }) {
    const id = 'f' + ++uid;
    const out = el('output', {}, value + unit);
    const input = el('input', { id, type: 'range', min, max, step, value });
    input.addEventListener('input', () => { out.textContent = input.value + unit; onInput && onInput(+input.value); });
    return { root: el('div', { class: 'field' }, el('label', { for: id }, label, out), input), input };
  }

  function toggle({ label, checked = false, onChange }) {
    const input = el('input', { type: 'checkbox', checked, role: 'switch' });
    input.addEventListener('change', () => onChange && onChange(input.checked));
    return { root: el('label', { class: 'toggle' }, input, el('span', { class: 'track' }), el('span', { class: 'toggle-label' }, label)), input };
  }

  /* ---- sélecteur de couleur (remplace <input type="color">) ---- */
  const clamp01 = n => Math.min(1, Math.max(0, n));
  function normHex(v) {
    let h = String(v || '').trim().replace(/^#/, '');
    if (/^[0-9a-f]{3}$/i.test(h)) h = h.replace(/./g, c => c + c);
    return /^[0-9a-f]{6}$/i.test(h) ? '#' + h.toLowerCase() : null;
  }
  function hexToHsv(hex, keepHue = 0) {
    const n = parseInt(hex.slice(1), 16), r = (n >> 16) / 255, g = ((n >> 8) & 255) / 255, b = (n & 255) / 255;
    const max = Math.max(r, g, b), d = max - Math.min(r, g, b);
    let h = keepHue;
    if (d) h = 60 * (max === r ? ((g - b) / d + 6) % 6 : max === g ? (b - r) / d + 2 : (r - g) / d + 4);
    return { h, s: max ? d / max : 0, v: max };
  }
  function hsvToHex({ h, s, v }) {
    const f = n => { const k = (n + h / 60) % 6; return v - v * s * Math.max(0, Math.min(k, 4 - k, 1)); };
    return '#' + [f(5), f(3), f(1)].map(x => Math.round(x * 255).toString(16).padStart(2, '0')).join('');
  }
  function drag(node, fn) {
    node.addEventListener('pointerdown', e => {
      node.setPointerCapture(e.pointerId);
      const move = ev => { const r = node.getBoundingClientRect(); fn(clamp01((ev.clientX - r.left) / r.width), clamp01((ev.clientY - r.top) / r.height)); };
      move(e);
      node.addEventListener('pointermove', move);
      const up = () => { node.removeEventListener('pointermove', move); node.removeEventListener('pointerup', up); node.removeEventListener('pointercancel', up); };
      node.addEventListener('pointerup', up);
      node.addEventListener('pointercancel', up);
      e.preventDefault();
    });
  }

  /** Sélecteur de couleur : pastille + hex, popover avec carré saturation/luminosité, teinte, hex et pastilles. */
  function colorField({ label, value = '#000000', presets = [], onInput } = {}) {
    const id = 'f' + ++uid;
    let hsv = hexToHsv(normHex(value) || '#000000');
    const swatch = el('span', { class: 'cp-swatch' });
    const text = el('span', { class: 'cp-hex' });
    const trigger = el('button', { id, type: 'button', class: 'cp-trigger', 'aria-haspopup': 'dialog' }, swatch, text);
    let pop = null, off = [];

    const hex = () => hsvToHex(hsv);
    function paint() { swatch.style.background = hex(); text.textContent = hex(); pop && pop.sync(); }
    function change(next) { hsv = next; paint(); onInput && onInput(hex()); }
    function fromHex(v) { const n = normHex(v); return n ? hexToHsv(n, hsv.h) : null; }

    function close() {
      if (!pop) return;
      pop.root.remove(); pop = null;
      off.forEach(f => f()); off = [];
    }

    function open() {
      const thumb = el('span', { class: 'cp-thumb' });
      const sv = el('div', { class: 'cp-sv', tabindex: 0, role: 'slider', 'aria-label': 'Saturation et luminosité' }, thumb);
      const hThumb = el('span', { class: 'cp-thumb' });
      const hue = el('div', { class: 'cp-hue', tabindex: 0, role: 'slider', 'aria-label': 'Teinte', 'aria-valuemin': 0, 'aria-valuemax': 360 }, hThumb);
      const input = el('input', { class: 'cp-input', type: 'text', spellcheck: false, maxlength: 7, 'aria-label': 'Valeur hexadécimale' });
      input.addEventListener('input', () => { const n = fromHex(input.value); if (n) change(n); });
      input.addEventListener('blur', () => { input.value = hex(); });

      drag(sv, (x, y) => change({ h: hsv.h, s: x, v: 1 - y }));
      drag(hue, x => change({ ...hsv, h: x * 360 }));
      sv.addEventListener('keydown', e => {
        const st = e.shiftKey ? 0.1 : 0.02, d = { ArrowLeft: [-st, 0], ArrowRight: [st, 0], ArrowUp: [0, st], ArrowDown: [0, -st] }[e.key];
        if (d) { e.preventDefault(); change({ h: hsv.h, s: clamp01(hsv.s + d[0]), v: clamp01(hsv.v + d[1]) }); }
      });
      hue.addEventListener('keydown', e => {
        const st = e.shiftKey ? 10 : 2, d = { ArrowLeft: -st, ArrowDown: -st, ArrowRight: st, ArrowUp: st }[e.key];
        if (d) { e.preventDefault(); change({ ...hsv, h: (hsv.h + d + 360) % 360 }); }
      });

      const chips = presets.length ? el('div', { class: 'cp-presets' }, presets.map(c =>
        el('button', { type: 'button', class: 'cp-chip', title: c, 'aria-label': c, style: { background: c }, onClick: () => { const n = fromHex(c); if (n) change(n); } }))) : null;

      const root = el('div', { class: 'cp-pop', role: 'dialog', 'aria-label': label || 'Couleur' }, sv, hue,
        el('div', { class: 'cp-row' }, el('span', { class: 'cp-preview' }), input), chips);
      const preview = root.querySelector('.cp-preview');
      document.body.append(root);

      pop = {
        root,
        sync() {
          const c = hex();
          sv.style.backgroundColor = 'hsl(' + hsv.h + ' 100% 50%)';
          thumb.style.left = hsv.s * 100 + '%'; thumb.style.top = (1 - hsv.v) * 100 + '%'; thumb.style.background = c;
          hThumb.style.left = hsv.h / 360 * 100 + '%'; hThumb.style.background = 'hsl(' + hsv.h + ' 100% 50%)';
          hue.setAttribute('aria-valuenow', Math.round(hsv.h));
          preview.style.background = c;
          if (document.activeElement !== input) input.value = c;
        },
      };
      pop.sync();

      // position : sous le champ, ou au-dessus s'il n'y a pas la place
      const r = trigger.getBoundingClientRect(), h = root.offsetHeight, w = root.offsetWidth;
      root.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + 'px';
      root.style.top = (r.bottom + 8 + h > innerHeight && r.top - h - 8 > 0 ? r.top - h - 8 : r.bottom + 8) + 'px';

      const onDown = e => { if (!root.contains(e.target) && !trigger.contains(e.target)) close(); };
      const onKey = e => { if (e.key === 'Escape') { close(); trigger.focus(); } };
      const onScroll = e => { if (!root.contains(e.target)) close(); };
      document.addEventListener('pointerdown', onDown, true);
      document.addEventListener('keydown', onKey, true);
      document.addEventListener('scroll', onScroll, true);
      window.addEventListener('resize', close);
      off = [() => document.removeEventListener('pointerdown', onDown, true), () => document.removeEventListener('keydown', onKey, true),
        () => document.removeEventListener('scroll', onScroll, true), () => window.removeEventListener('resize', close)];
      sv.focus();
    }

    trigger.addEventListener('click', () => (pop ? close() : open()));
    paint();

    // "input" imite un <input> : lire ou écrire .value met à jour l'affichage sans appeler onInput.
    const api = { get value() { return hex(); }, set value(v) { const n = fromHex(v); if (n) { hsv = n; paint(); } } };
    return { root: el('div', { class: 'field field-color' }, el('label', { for: id }, label), trigger), input: api, close };
  }

  /** Carte de widget : conteneur standard pour les plugins. */
  function card({ title, actions, body, className = '' } = {}) {
    const bodyEl = el('div', { class: 'card-body' }, body);
    const root = el('section', { class: 'card ' + className },
      (title || actions) && el('header', { class: 'card-head' }, el('h3', {}, title), actions && el('div', { class: 'card-actions' }, actions)),
      bodyEl);
    return { root, body: bodyEl };
  }

  function modal({ title, body, actions = [], wide = false, onClose } = {}) {
    const prev = document.activeElement;
    const close = () => {
      overlay.classList.add('closing');
      document.removeEventListener('keydown', onKey, true);
      setTimeout(() => overlay.remove(), 120);
      prev && prev.focus && prev.focus();
      onClose && onClose();
    };
    const onKey = e => {
      // seule la modale du dessus réagit, et pas quand un sélecteur de couleur est ouvert
      const top = [...document.querySelectorAll('.overlay')].pop();
      if (e.key === 'Escape' && top === overlay && !document.querySelector('.cp-pop, .dd-pop')) { e.stopPropagation(); close(); }
    };
    const dialog = el('div', { class: 'modal' + (wide ? ' modal-wide' : ''), role: 'dialog', 'aria-modal': 'true', 'aria-label': title },
      el('header', { class: 'modal-head' }, el('h2', {}, title), iconButton({ icon: 'x', title: 'Fermer', onClick: close })),
      el('div', { class: 'modal-body' }, body),
      actions.length > 0 && el('footer', { class: 'modal-foot' }, actions));
    const overlay = el('div', { class: 'overlay', onMousedown: e => { if (e.target === overlay) close(); } }, dialog);
    document.body.append(overlay);
    document.addEventListener('keydown', onKey, true);
    const first = dialog.querySelector('input, select, button.btn-primary');
    first && first.focus();
    return { close, root: dialog };
  }

  function confirm(message, { okLabel = 'Confirmer', danger = false } = {}) {
    return new Promise(resolve => {
      let done = false;
      const finish = v => { if (!done) { done = true; resolve(v); } m.close(); };
      const m = modal({
        title: 'Confirmation', body: el('p', {}, message), onClose: () => { if (!done) { done = true; resolve(false); } },
        actions: [button({ label: 'Annuler', variant: 'ghost', onClick: () => finish(false) }),
                  button({ label: okLabel, variant: danger ? 'danger' : 'primary', onClick: () => finish(true) })],
      });
    });
  }

  function toast(message, kind = 'info', ms = 3200) {
    const host = document.getElementById('toasts');
    if (!host) return;
    const t = el('div', { class: 'toast toast-' + kind, role: 'status' }, message);
    host.append(t);
    setTimeout(() => { t.classList.add('out'); setTimeout(() => t.remove(), 200); }, ms);
  }

  window.Homet = window.Homet || {};
  // Les plugins sont chargés avant app.js : on garde leurs déclarations en attente.
  window.Homet._pending = [];
  // nom du fichier dont vient le plugin (sert à le supprimer depuis les réglages)
  window.Homet.fileOf = script => script?.src ? decodeURIComponent(new URL(script.src).pathname.split('/').pop()) : '';
  window.Homet.plugin = def => window.Homet._pending.push(Object.assign(def, { file: window.Homet.fileOf(document.currentScript) }));
  window.Homet.ui = { el, icon, button, iconButton, field, select, range, toggle, colorField, card, modal, confirm, toast };
})();

/* Homet — logique principale. */
(function () {
  'use strict';
  const H = window.Homet;
  const { el, icon, button, iconButton, field, select, range, toggle, colorField, card, modal, confirm, toast } = H.ui;
  const $ = id => document.getElementById(id);

  const state = { rev: 0, settings: null, categories: [], apps: [], editing: false, status: {} };
  const listeners = {};
  const registry = [];          // plugins déclarés
  // 4 cases dans l'en-tête ; en mode édition, on y glisse les widgets des plugins.
  const SLOTS = 4;
  const slotEls = Array.from({ length: SLOTS }, (_, i) => {
    const s = el('div', { class: 'slot', dataset: { i } });
    s.addEventListener('dragover', e => { if (dragWidget) { e.preventDefault(); s.classList.add('drop'); } });
    s.addEventListener('dragleave', () => s.classList.remove('drop'));
    s.addEventListener('drop', e => { e.preventDefault(); s.classList.remove('drop'); if (dragWidget) placeWidget(dragWidget, i); });
    $('widgets-r').append(s);   // une seule rangée, à droite, numérotée de gauche à droite
    return s;
  });
  let dragWidget = null;
  function placeWidget(node, i) {
    const other = slotEls[i].firstElementChild;
    const from = node.parentElement;
    if (other && other !== node) from.append(other);   // case occupée : on échange
    slotEls[i].append(node);
    const m = (state.settings.widgetSlots ||= {});
    for (const [j, sl] of slotEls.entries()) { const w = sl.firstElementChild; if (w) m[w.dataset.key] = j; }
    save();
  }
  const topActions = $('top-actions');
  const pluginSettings = [];    // sections de réglages ajoutées par des plugins

  const ACCENTS = ['#e8a33d', '#e0644f', '#d4577b', '#4fa3a5', '#5b8def', '#7dbb5a', '#a78bfa', '#c9c2b8'];

  /* ---------- événements ---------- */
  H.on = (ev, fn) => { (listeners[ev] ||= []).push(fn); };
  const emit = (ev, data) => (listeners[ev] || []).forEach(fn => { try { fn(data); } catch (e) { console.error('[homet] listener', ev, e); } });

  /* ---------- persistance ---------- */
  let saveTimer;
  // mot de passe d'édition : quand il est actif et qu'on n'est pas connecté, Homet est en consultation seule
  const auth = window.__HOMET_AUTH__ || { enabled: false, authed: true };
  const locked = () => auth.enabled && !auth.authed;
  let dirty = false;   // modification pas encore enregistrée
  // Une écriture à la fois : chacune part de la révision renvoyée par la précédente. Le serveur répond 409
  // si la configuration a changé ailleurs entre-temps.
  let writing = Promise.resolve();
  function putConfig(data = state) {
    const run = async () => {
      const r = await fetch('/api/config', { method: 'PUT', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ rev: state.rev, settings: data.settings, categories: data.categories, apps: data.apps }) });
      if (r.ok) state.rev = (await r.json()).rev;
      return r;
    };
    return writing = writing.then(run, run);
  }
  let asking = false;
  async function conflict() {
    if (asking) return;
    asking = true;
    const ok = await confirm('Homet a été modifié depuis un autre onglet ou appareil. Recharge la page pour continuer : ta dernière modification n’est pas enregistrée.', { okLabel: 'Recharger' });
    asking = false;
    if (ok) location.reload();
  }
  function save() {
    if (locked()) return;
    dirty = true;
    clearTimeout(saveTimer);
    saveTimer = setTimeout(async () => {
      saveTimer = 0;
      try {
        const r = await putConfig();
        if (r.status === 401) { auth.enabled = true; auth.authed = false; refreshTopActions(); return signIn(); }
        if (r.status === 409) return conflict();
        if (!r.ok) throw new Error((await r.json()).error || r.statusText);
        dirty = !!saveTimer;
      } catch (e) { toast('Sauvegarde impossible : ' + e.message, 'error'); }
    }, 250);
  }
  // au retour sur l'onglet : reprendre ce qui a été modifié ailleurs, sans interrompre une saisie en cours
  async function refreshIfStale() {
    const busy = () => dirty || state.editing || document.querySelector('.overlay');
    if (busy()) return;
    try {
      const { rev } = await (await fetch('/api/config')).json();
      if (rev > state.rev && !busy()) location.reload();
    } catch {}
  }

  // Fond d'écran : une grande photo PNG ou JPEG est réencodée en JPEG (3840 px au plus) avant l'envoi.
  // JPEG et non WebP : le serveur doit pouvoir le décoder pour faire la miniature du premier affichage.
  async function shrinkPhoto(file) {
    if (!/^image\/(png|jpeg)$/.test(file.type) || file.size < 300 * 1024) return file;
    try {
      const bmp = await createImageBitmap(file);
      const draw = (w, h) => {
        const cv = el('canvas', { width: w, height: h }), cx = cv.getContext('2d');
        cx.drawImage(bmp, 0, 0, w, h);
        return [cv, cx];
      };
      const probe = draw(64, 64)[1].getImageData(0, 0, 64, 64).data;
      for (let i = 3; i < probe.length; i += 4) if (probe[i] < 255) return file;   // transparence : JPEG la perdrait
      const k = Math.min(1, 3840 / Math.max(bmp.width, bmp.height));
      const [cv] = draw(Math.round(bmp.width * k), Math.round(bmp.height * k));
      const blob = await new Promise(done => cv.toBlob(done, 'image/jpeg', 0.88));
      return blob && blob.size < file.size ? new File([blob], 'fond.jpg', { type: 'image/jpeg' }) : file;
    } catch { return file; }
  }

  async function upload(file) {
    const fd = new FormData();
    fd.append('file', file);
    const r = await fetch('/api/upload', { method: 'POST', body: fd });
    const j = await r.json();
    if (!r.ok) throw new Error(j.error || 'échec');
    return j.url;
  }

  /* ---------- thème / fond / accent ---------- */
  const mq = matchMedia('(prefers-color-scheme: light)');
  const resolvedTheme = () => state.settings.theme === 'auto' ? (mq.matches ? 'light' : 'dark') : state.settings.theme;
  mq.addEventListener('change', () => { if (state.settings && state.settings.theme === 'auto') applySettings(); });

  function inkFor(hex) {
    const n = parseInt(hex.slice(1), 16);
    const l = (0.299 * (n >> 16) + 0.587 * ((n >> 8) & 255) + 0.114 * (n & 255)) / 255;
    return l > 0.6 ? '#1a1305' : '#ffffff';
  }

  let lastBgImage = null;
  function clearPlaceholder() {
    const root = document.documentElement;
    if (!root.classList.contains('bg-ph')) return;
    root.classList.remove('bg-ph'); root.style.background = '';
  }
  function bgReady(url, im) {
    if (lastBgImage !== url) return;
    $('bg').classList.remove('is-loading');
    try { // couleur moyenne, utilisée en secours au prochain chargement si aucune miniature n'est disponible
      const cv = document.createElement('canvas'); cv.width = cv.height = 1;
      const cx = cv.getContext('2d'); cx.drawImage(im, 0, 0, 1, 1);
      const [r, g, bl] = cx.getImageData(0, 0, 1, 1).data;
      localStorage.setItem('homet.bgavg:' + url, 'rgb(' + r + ',' + g + ',' + bl + ')');
    } catch {}
    setTimeout(clearPlaceholder, 450); // après le fondu
  }

  function applySettings() {
    const s = state.settings, b = s.background, theme = resolvedTheme();
    document.documentElement.dataset.theme = theme;
    try { localStorage.setItem('homet.theme', s.theme); } catch {}
    document.documentElement.style.setProperty('--accent', s.accent);
    document.documentElement.style.setProperty('--accent-ink', inkFor(s.accent));
    $('brand-name').textContent = s.name;
    // L'icône d'onglet reprend l'accent choisi (même glyphe que favicon.svg).
    const glyph = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" fill="' + s.accent + '"><rect x="4" y="4" width="12" height="12" rx="3"/><rect x="20" y="4" width="8" height="12" rx="3"/><rect x="4" y="20" width="12" height="8" rx="3"/><circle cx="24" cy="24" r="4"/></svg>';
    // Chrome ignore un changement de href : on remplace l'élément <link>.
    document.querySelectorAll('link[rel~="icon"]').forEach(n => n.remove());
    document.head.append(el('link', { rel: 'icon', type: 'image/svg+xml', href: 'data:image/svg+xml,' + encodeURIComponent(glyph) }));
    document.title = s.name;

    const bg = $('bg'), light = theme === 'light';
    const c1 = (light ? b.color1l : b.color1) || b.color1, c2 = (light ? b.color2l : b.color2) || b.color2;
    bg.style.cssText = '';
    if (b.type === 'color') bg.style.background = c1;
    else if (b.type === 'gradient') bg.style.background = `linear-gradient(${b.angle}deg, ${c1}, ${c2})`;
    else if (b.type === 'image' && b.image) {
      const blur = Math.max(0, b.blur | 0);
      bg.style.background = `${c1} url("${b.image.replace(/"/g, '%22')}") center / cover no-repeat`;
      if (blur) { bg.style.filter = `blur(${blur}px)`; bg.style.inset = `${-blur * 2}px`; }
      // Nouvelle image : fondu depuis la miniature floue dès qu'elle est décodée (pas à chaque réglage de flou).
      if (lastBgImage !== b.image) {
        lastBgImage = b.image;
        bg.classList.add('is-loading');
        const im = new Image(); im.src = b.image;
        (im.decode ? im.decode() : Promise.resolve()).catch(() => {}).then(() => bgReady(b.image, im));
      }
    } else { lastBgImage = null; bg.classList.remove('is-loading'); clearPlaceholder(); }
    emit('settings', s);
  }

  /* ---------- tuiles ---------- */
  const safeUrl = u => /^https?:\/\//i.test(u) ? u : '#';

  const slugify = s => s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');

  /** Sources d'icône essayées dans l'ordre : choix explicite, Dashboard Icons (nom de l'appli), favicon du site. */
  function iconSources(app) {
    const list = [], ic = (app.icon || '').trim();
    if (ic.startsWith('di:')) list.push('/api/icon/' + encodeURIComponent(ic.slice(3)));
    else if (ic) list.push(ic);
    else {
      if (!state.settings.noDashboardIcons) { const slug = slugify(app.name); if (slug) list.push('/api/icon/' + slug); }
      try { list.push(new URL(app.url).origin + '/favicon.ico'); } catch {}
    }
    return list;
  }

  /** Uniformise la taille visuelle des icônes : on mesure la zone réellement dessinée (hors marges
   *  transparentes) et on la recadre pour qu'elle remplisse toujours la même place, centrée.
   *  Ne marche que pour les images du même site (/api/icon, envois) ; un favicon externe reste tel quel. */
  const fitCache = new Map();
  function fitIcon(img) {
    const key = img.currentSrc || img.src;
    let t = fitCache.get(key);
    if (t === undefined) {
      t = null;
      try {
        const S = 64, cv = document.createElement('canvas'); cv.width = cv.height = S;
        const cx = cv.getContext('2d', { willReadFrequently: true });
        const nw = img.naturalWidth || S, nh = img.naturalHeight || S, k = Math.min(S / nw, S / nh);
        cx.drawImage(img, (S - nw * k) / 2, (S - nh * k) / 2, nw * k, nh * k);
        const d = cx.getImageData(0, 0, S, S).data;
        let x0 = S, y0 = S, x1 = -1, y1 = -1;
        for (let y = 0; y < S; y++) for (let x = 0; x < S; x++) {
          if (d[(y * S + x) * 4 + 3] > 24) { if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; if (y > y1) y1 = y; }
        }
        if (x1 >= 0) {
          const bw = x1 - x0 + 1, bh = y1 - y0 + 1;
          t = { s: Math.min(1.6, Math.max(0.7, 1.0 * S / Math.max(bw, bh))),
                x: -((x0 + x1 + 1) / 2 - S / 2) / S * 100, y: -((y0 + y1 + 1) / 2 - S / 2) / S * 100 };
        }
      } catch {}
      fitCache.set(key, t);
    }
    if (t) img.style.transform = 'scale(' + t.s.toFixed(3) + ') translate(' + t.x.toFixed(2) + '%, ' + t.y.toFixed(2) + '%)';
  }

  function iconFor(app) {
    const box = el('span', { class: 'ico' });
    const sources = iconSources(app);
    const letter = () => { box.replaceChildren(); box.classList.add('is-letter'); box.textContent = (app.name.trim()[0] || '?').toUpperCase(); };
    const next = () => {
      const src = sources.shift();
      if (!src) return letter();
      const img = el('img', { src, alt: '', loading: 'lazy', referrerPolicy: 'no-referrer' });
      img.addEventListener('error', () => { img.remove(); next(); });
      img.addEventListener('load', () => fitIcon(img));
      box.append(img);
    };
    next();
    return box;
  }

  /* ---------- sélecteur Dashboard Icons ---------- */
  let iconIndex = null;
  async function loadIconIndex() {
    if (!iconIndex) { try { iconIndex = await (await fetch('/api/icons')).json(); } catch { iconIndex = []; } }
    return iconIndex;
  }
  function pickIcon(initial) {
    return new Promise(resolve => {
      let done = false, names = [];
      const finish = v => { if (!done) { done = true; resolve(v); } };
      const grid = el('div', { class: 'icon-grid' });
      const status = el('p', { class: 'hint' }, 'Chargement…');
      const q = field({ label: 'Rechercher', value: initial, onInput: () => draw() });
      function draw() {
        const t = slugify(q.input.value);
        const list = t ? [...names.filter(n => n.startsWith(t)), ...names.filter(n => !n.startsWith(t) && n.includes(t))] : names;
        grid.replaceChildren(...list.slice(0, 60).map(n =>
          el('button', { type: 'button', class: 'icon-cell', title: n, onClick: () => { finish(n); m.close(); } },
            el('img', { src: '/api/icon/' + n, alt: '', loading: 'lazy' }), el('span', {}, n))));
        status.textContent = names.length ? list.length + (list.length > 1 ? ' résultats' : ' résultat') + (list.length > 60 ? ' (60 affichés)' : '') : 'Liste indisponible (serveur hors ligne ?)';
      }
      const m = modal({
        title: 'Dashboard Icons', wide: true, onClose: () => finish(null),
        body: [q.root, status, grid, el('p', { class: 'hint' }, 'Source : dashboardicons.com')],
        actions: [button({ label: 'Fermer', variant: 'ghost', onClick: () => m.close() })],
      });
      loadIconIndex().then(n => { names = n; draw(); });
    });
  }

  /** Résumé lisible d'un résultat de test : « HTTP 200 · 42 ms », « connexion refusée »… */
  function describeStatus(r) {
    if (!r) return '';
    if (r.up) return (r.code ? 'HTTP ' + r.code : 'TCP') + ' · ' + r.ms + ' ms';
    return (r.error || 'injoignable') + (r.code ? ' (HTTP ' + r.code + ')' : '');
  }
  function paintStatus(root, id) {
    const r = state.status[id];
    const dot = root.querySelector('[data-dot]'), lat = root.querySelector('[data-lat]'), row = root.querySelector('.name');
    const tip = state.settings.noStatusDetails ? '' : describeStatus(r);
    if (dot) dot.className = 'dot ' + (r ? (r.up ? 'up' : 'down') : '');
    if (lat) lat.textContent = r && r.up ? r.ms + ' ms' : '';
    if (row) { if (tip) row.title = tip; else row.removeAttribute('title'); }
  }

  let dragId = null;
  function tile(app) {
    const s = state.settings;
    const a = el('a', { class: 'tile', href: safeUrl(app.url), dataset: { id: app.id } },
      iconFor(app),
      el('span', { class: 'meta' },
        el('span', { class: 'name' },
          s.showStatus && app.check !== 'off' && el('i', { class: 'dot' , dataset: { dot: app.id } }),
          el('span', { class: 'nm' }, app.name),
          s.showLatency && app.check !== 'off' && el('span', { class: 'lat', dataset: { lat: app.id } })),
        s.showDescription && app.description && el('span', { class: 'desc' }, app.description)),
      state.editing && app.private && el('span', { class: 'priv', role: 'img', 'aria-label': 'Privée' }, icon('lock', 14)),
      el('span', { class: 'tools' },
        iconButton({ icon: 'edit', title: 'Modifier', onClick: e => { e.preventDefault(); e.stopPropagation(); editApp(app); } }),
        iconButton({ icon: 'copy', title: 'Dupliquer', onClick: e => { e.preventDefault(); e.stopPropagation(); editApp({ ...app, id: newId() }); } }),
        iconButton({ icon: 'trash', title: 'Supprimer', onClick: async e => {
          e.preventDefault(); e.stopPropagation();
          if (await confirm(`Supprimer « ${app.name} » ?`, { okLabel: 'Supprimer', danger: true })) {
            state.apps = state.apps.filter(x => x.id !== app.id); save(); render(); emit('apps', state.apps);
          }
        } })));
    if (s.openInNewTab) { a.target = '_blank'; a.rel = 'noopener noreferrer'; }
    paintStatus(a, app.id);
    if (state.editing) {
      a.draggable = true;
      a.addEventListener('click', e => e.preventDefault());
      // Repère de dépose : un trait entre les tuiles, côté gauche ou droit selon la moitié survolée.
      const side = e => { const r = a.getBoundingClientRect(); return e.clientX > r.left + r.width / 2 ? 'after' : 'before'; };
      const clear = () => a.classList.remove('drop-before', 'drop-after');
      a.addEventListener('dragstart', e => { dragId = app.id; a.classList.add('dragging'); document.body.classList.add('is-dragging'); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', app.id); });
      a.addEventListener('dragend', () => { dragId = null; a.classList.remove('dragging'); document.body.classList.remove('is-dragging'); document.querySelectorAll('.drop-before, .drop-after').forEach(n => n.classList.remove('drop-before', 'drop-after')); });
      a.addEventListener('dragover', e => {
        if (!dragId || dragId === app.id) return;
        e.preventDefault(); e.dataTransfer.dropEffect = 'move';
        const s = side(e); a.classList.toggle('drop-before', s === 'before'); a.classList.toggle('drop-after', s === 'after');
      });
      a.addEventListener('dragleave', e => { if (!a.contains(e.relatedTarget)) clear(); });
      a.addEventListener('drop', e => { e.preventDefault(); const s = side(e); clear(); moveApp(dragId, app.id, app.category, s === 'after'); });
    }
    return a;
  }

  function moveApp(id, targetId, category, after = false) {
    const from = state.apps.findIndex(a => a.id === id);
    if (from < 0) return;
    const [item] = state.apps.splice(from, 1);
    item.category = category;
    const to = targetId ? state.apps.findIndex(a => a.id === targetId) : -1;
    if (to < 0) state.apps.push(item); else state.apps.splice(to + (after ? 1 : 0), 0, item);
    save(); render();
  }

  // Catégories repliées : propre à cet appareil, donc dans localStorage et pas dans la configuration.
  const collapsed = (() => { try { return new Set(JSON.parse(localStorage.getItem('homet.collapsed'))); } catch { return new Set(); } })();
  function groupTitle(title, count, value, grid) {
    const btn = el('button', { type: 'button', class: 'group-toggle' }, title, el('span', { class: 'count' }, count), icon('down', 16));
    const apply = () => { grid.hidden = collapsed.has(value); btn.setAttribute('aria-expanded', String(!grid.hidden)); };
    btn.addEventListener('click', () => {
      if (!collapsed.delete(value)) collapsed.add(value);
      try { localStorage.setItem('homet.collapsed', JSON.stringify([...collapsed])); } catch {}
      apply();
    });
    apply();   // avant l'insertion dans la page : pas de clignotement
    return el('h2', { class: 'group-title' }, btn);
  }

  function render() {
    // groupes dans l'ordre des catégories ; les applis sans catégorie en dernier
    const byCat = new Map(state.categories.map(c => [c, []])), loose = [];
    for (const app of state.apps) {
      (byCat.get((app.category || '').trim()) || loose).push(app);
    }
    const groups = [];   // [titre, applis, valeur de catégorie]
    for (const [c, apps] of byCat) if (apps.length || state.editing) groups.push([c, apps, c]);
    if (loose.length) groups.push(['Sans catégorie', loose, '']);

    const host = $('groups');
    host.replaceChildren();
    host.classList.toggle('editing', state.editing);
    document.body.classList.toggle('is-editing', state.editing);

    for (const [title, apps, value] of groups) {
      const grid = el('div', { class: 'grid' }, apps.map(tile));
      if (state.editing) {
        const add = el('button', { class: 'tile tile-add', type: 'button', onClick: () => editApp(null, value) }, icon('plus', 16), 'Ajouter');
        add.addEventListener('dragover', e => { if (dragId) { e.preventDefault(); add.classList.add('drop-before'); } });
        add.addEventListener('dragleave', e => { if (!add.contains(e.relatedTarget)) add.classList.remove('drop-before'); });
        add.addEventListener('drop', e => { e.preventDefault(); add.classList.remove('drop-before'); moveApp(dragId, null, value); });
        grid.append(add);
      }
      // en édition ou avec un seul groupe, tout reste déplié
      const head = state.editing || groups.length === 1   // une seule catégorie : rien à replier
        ? el('h2', { class: 'group-title' }, title, el('span', { class: 'count' }, apps.length))
        : groupTitle(title, apps.length, value, grid);
      host.append(el('section', { class: 'group', dataset: { cat: value } }, head, grid));
    }
    if (state.editing) {
      host.append(el('section', { class: 'group' }, el('div', { class: 'grid' },
        el('button', { class: 'tile tile-add', type: 'button', onClick: openCategories }, icon('folder', 16), 'Gérer les catégories'))));
    }

    const empty = $('empty');
    const none = groups.length === 0;
    empty.hidden = !none || state.editing;
    if (none) empty.textContent = 'Aucune appli. Approche la souris du coin en haut à droite et clique sur le crayon pour en ajouter.';
    refreshTopActions();
  }

  /* ---------- éditeur d'appli ---------- */
  const newId = () => 'app-' + Date.now().toString(36);
  function editApp(existing, presetCategory = '') {   // une copie (id inconnu) n'est ajoutée qu'à l'enregistrement
    const app = existing ? { ...existing } : { id: newId(), name: '', url: '', description: '', category: presetCategory, icon: '' };
    if (!state.categories.includes(app.category)) app.category = '';
    const name = field({ label: 'Nom', value: app.name, onInput: v => app.name = v });
    const url = field({ label: 'Adresse', value: app.url, placeholder: 'http://192.168.1.10:8096', onInput: v => app.url = v });
    const cat = select({ label: 'Catégorie', value: app.category, onChange: v => app.category = v,
      options: [{ value: '', label: 'Sans catégorie' }, ...state.categories.map(c => ({ value: c, label: c }))] });
    if (!state.categories.length) cat.root.append(el('small', {}, 'Crée des catégories avec l’icône dossier, en haut à droite.'));
    const desc = field({ label: 'Description (optionnel)', value: app.description, onInput: v => app.description = v });
    const ic = field({ label: 'Icône (URL ou di:nom, vide = automatique)', value: app.icon, onInput: v => app.icon = v });
    const chk = select({ label: 'Vérification d’état', value: app.check || 'http', onChange: v => { app.check = v === 'http' ? '' : v; syncCheck(); },
      options: [{ value: 'http', label: 'HTTP (adresse de l’appli)' }, { value: 'tcp', label: 'TCP (port ouvert)' }, { value: 'off', label: 'Désactivée' }] });
    const chkUrl = field({ label: 'Adresse de test (optionnel)', value: app.checkUrl || '', onInput: v => app.checkUrl = v });
    function syncCheck() {
      const m = app.check || 'http';
      chkUrl.root.hidden = m === 'off';
      chkUrl.input.placeholder = m === 'tcp' ? 'hôte:port, ex. 192.168.1.10:5432' : 'ex. http://192.168.1.10:8096/health';
    }
    syncCheck();
    const priv = toggle({ label: 'Privée : visible seulement une fois connecté', checked: !!app.private, onChange: v => { app.private = v; } });
    if (!auth.enabled) priv.root.querySelector('.toggle-label').append(el('small', {}, 'Sans effet tant qu’aucun mot de passe n’est défini (Réglages > Sécurité)'));
    const file = el('input', { type: 'file', accept: 'image/*', hidden: true });
    file.addEventListener('change', async () => {
      if (!file.files[0]) return;
      try { app.icon = await upload(file.files[0]); ic.input.value = app.icon; } catch (e) { toast(e.message, 'error'); }
    });
    const m = modal({
      title: state.apps.some(a => a.id === app.id) ? 'Modifier l’appli' : existing ? 'Dupliquer l’appli' : 'Nouvelle appli',
      body: el('form', { onSubmit: e => { e.preventDefault(); submit(); } },
        name.root, url.root, el('div', { class: 'row' }, cat.root, desc.root),
        el('div', { class: 'inline' }, ic.root,
          button({ icon: 'search', title: 'Choisir dans Dashboard Icons', onClick: async () => { const n = await pickIcon(slugify(app.name)); if (n) { app.icon = 'di:' + n; ic.input.value = app.icon; } } }),
          button({ icon: 'upload', title: 'Téléverser une icône', onClick: () => file.click() }), file),
        el('div', { class: 'row' }, chk.root, chkUrl.root),
        priv.root),
      actions: [button({ label: 'Annuler', variant: 'ghost', onClick: () => m.close() }), button({ label: 'Enregistrer', variant: 'primary', onClick: submit })],
    });
    function submit() {
      app.name = app.name.trim();
      let u = app.url.trim();
      if (u && !/^[a-z][a-z0-9+.-]*:\/\//i.test(u)) u = 'http://' + u;
      if (!app.name) return toast('Le nom est requis.', 'error');
      if (!/^https?:\/\/[^\s/]+/i.test(u)) return toast('Adresse invalide (http:// ou https://).', 'error');
      app.url = u; app.checkUrl = (app.checkUrl || '').trim(); app.description = app.description.trim(); app.icon = app.icon.trim();
      const i = state.apps.findIndex(a => a.id === app.id);
      if (i >= 0) state.apps[i] = app; else state.apps.push(app);
      save(); m.close(); render(); emit('apps', state.apps);
    }
  }

  /* ---------- catégories ---------- */
  function openCategories() {
    const list = el('div', { class: 'cat-list' });
    const nameField = field({ label: 'Nouvelle catégorie', placeholder: 'Médias, Réseau…' });
    const count = c => state.apps.filter(a => a.category === c).length;
    const problem = (n, except) => {
      if (!n) return 'Le nom est vide.';
      if (n.toLowerCase() === 'sans catégorie') return 'Ce nom est réservé.';
      if (state.categories.some(c => c !== except && c.toLowerCase() === n.toLowerCase())) return 'Cette catégorie existe déjà.';
      return null;
    };
    const commit = () => { save(); render(); draw(); emit('apps', state.apps); };
    const arrow = (name, title, disabled, fn) => { const b = iconButton({ icon: name, title, onClick: fn }); b.disabled = disabled; return b; };

    function draw() {
      list.replaceChildren(...state.categories.map((c, i) => {
        const input = el('input', { class: 'cat-name', value: c, 'aria-label': 'Nom de la catégorie', spellcheck: false });
        input.addEventListener('change', () => {
          const n = input.value.trim(), err = n === c ? null : problem(n, c);
          if (err) { toast(err, 'error'); input.value = c; return; }
          if (n === c) return;
          state.apps.forEach(a => { if (a.category === c) a.category = n; });
          state.categories[i] = n; commit();
        });
        input.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); input.blur(); } });
        const swap = d => { [state.categories[i], state.categories[i + d]] = [state.categories[i + d], state.categories[i]]; commit(); };
        return el('div', { class: 'cat-row' }, input,
          el('span', { class: 'cat-count', title: 'Applis' }, count(c)),
          arrow('up', 'Monter', i === 0, () => swap(-1)),
          arrow('down', 'Descendre', i === state.categories.length - 1, () => swap(1)),
          iconButton({ icon: 'trash', title: 'Supprimer', onClick: async () => {
            const n = count(c);
            if (n && !(await confirm(`Supprimer « ${c} » ? Ses ${n} applis passeront en « Sans catégorie ».`, { okLabel: 'Supprimer', danger: true }))) return;
            state.apps.forEach(a => { if (a.category === c) a.category = ''; });
            state.categories.splice(i, 1); commit();
          } }));
      }));
      if (!state.categories.length) list.append(el('p', { class: 'hint' }, 'Aucune catégorie pour l’instant.'));
    }

    const form = el('form', { class: 'inline', onSubmit: e => {
      e.preventDefault();
      const n = nameField.input.value.trim(), err = problem(n, null);
      if (err) return toast(err, 'error');
      state.categories.push(n); nameField.input.value = ''; commit(); nameField.input.focus();
    } }, nameField.root, button({ label: 'Ajouter', variant: 'primary', type: 'submit' }));

    draw();
    const m = modal({
      title: 'Catégories',
      body: [el('p', { class: 'hint' }, 'L’ordre ici est celui de la page. Renommer une catégorie met à jour ses applis.'), list, form],
      actions: [button({ label: 'Terminé', variant: 'primary', onClick: () => m.close() })],
    });
  }

  /* ---------- réglages ---------- */
  function versionLine() {
    const v = window.__HOMET_VERSION__ || {};
    const build = v.build ? ' · build ' + v.build.replace('T', ' ') : ' · dev';
    return el('p', { class: 'version' }, 'Homet v' + (v.v || '?') + build);
  }

  let settingsPane = 'general';   // dernière section ouverte
  function openSettings() {
    if (locked()) return signIn();
    const s = state.settings, b = s.background;
    const live = () => { applySettings(); save(); };
    const body = el('div', {});

    // Général
    const name = field({ label: 'Nom de l’application', value: s.name, placeholder: 'Homet', onInput: v => { s.name = v.trim() || 'Homet'; live(); } });
    const themeSeg = seg([['dark', 'Sombre'], ['light', 'Clair'], ['auto', 'Auto']], s.theme, v => { s.theme = v; live(); redrawBg(); });
    const swatches = el('div', { class: 'swatches', role: 'group', 'aria-label': 'Couleurs proposées' }, ACCENTS.map(c =>
      el('button', { type: 'button', class: 'swatch' + (c.toLowerCase() === String(s.accent).toLowerCase() ? ' on' : ''), title: c, 'aria-label': 'Accent ' + c, style: { background: c },
        onClick: e => { s.accent = c; accent.input.value = c; markSwatch(e.currentTarget); live(); } })));
    const markSwatch = on => swatches.querySelectorAll('.swatch').forEach(x => x.classList.toggle('on', x === on));
    const accent = colorField({ label: 'Couleur d’accent', value: s.accent, onInput: v => { s.accent = v; markSwatch(null); live(); } });

    // Fond
    const bgBox = el('div', {});
    const bgSeg = seg([['none', 'Aucun'], ['color', 'Couleur'], ['gradient', 'Dégradé'], ['image', 'Image']], b.type, v => { b.type = v; live(); redrawBg(); });
    function redrawBg() {
      const light = resolvedTheme() === 'light', k1 = light ? 'color1l' : 'color1', k2 = light ? 'color2l' : 'color2';
      bgBox.replaceChildren();
      if (b.type === 'none') return;
      const label = light ? ' (mode clair)' : ' (mode sombre)';
      if (b.type !== 'image') {
        bgBox.append(el('div', { class: 'row' },
          colorField({ label: 'Couleur 1' + label, value: b[k1] || '#000000', onInput: v => { b[k1] = v; live(); } }).root,
          b.type === 'gradient' ? colorField({ label: 'Couleur 2' + label, value: b[k2] || '#000000', onInput: v => { b[k2] = v; live(); } }).root : null));
        if (b.type === 'gradient') bgBox.append(range({ label: 'Angle', value: b.angle, min: 0, max: 360, unit: '°', onInput: v => { b.angle = v; live(); } }).root);
      } else {
        const url = field({ label: 'Image (URL ou téléversement)', value: b.image, placeholder: 'https://… ou /uploads/…', onInput: v => { b.image = v.trim(); live(); } });
        const file = el('input', { type: 'file', accept: 'image/*', hidden: true });
        file.addEventListener('change', async () => {
          if (!file.files[0]) return;
          try { b.image = await upload(await shrinkPhoto(file.files[0])); url.input.value = b.image; live(); } catch (e) { toast(e.message, 'error'); }
        });
        bgBox.append(el('div', { class: 'inline' }, url.root, button({ icon: 'upload', title: 'Téléverser', onClick: () => file.click() }), file),
          range({ label: 'Flou', value: b.blur, min: 0, max: 30, unit: 'px', onInput: v => { b.blur = v; live(); } }).root);
      }
      bgBox.append(range({ label: 'Assombrir / éclaircir le fond', value: b.dim, min: 0, max: 90, unit: '%', onInput: v => { b.dim = v; live(); } }).root);
    }
    redrawBg();

    // Plugins
    const plugBox = pluginList();
    const pluginExtra = pluginSettings.map(ps => { const box = el('div', {}); try { ps.render(box); } catch (e) { box.textContent = 'Erreur plugin : ' + e.message; } return { title: ps.title, box }; });

    // Données
    const imp = el('input', { type: 'file', accept: 'application/json', hidden: true });
    imp.addEventListener('change', async () => {
      try {
        const j = JSON.parse(await imp.files[0].text());
        if (!j.settings || !Array.isArray(j.apps)) throw new Error('fichier non reconnu');
        const r = await putConfig(j);
        if (r.status === 409) return conflict();
        if (!r.ok) throw new Error('rejeté par le serveur');
        location.reload();
      } catch (e) { toast('Import impossible : ' + e.message, 'error'); }
    });
    const exp = () => {
      const a = el('a', { href: URL.createObjectURL(new Blob([JSON.stringify({ settings: state.settings, categories: state.categories, apps: state.apps }, null, 2)], { type: 'application/json' })), download: 'homet-config.json' });
      a.click(); URL.revokeObjectURL(a.href);
    };

    // Une ligne = libellé (et précision) à gauche, interrupteur à droite.
    const opt = (label, hint, checked, onChange) => {
      const t = toggle({ label, checked, onChange });
      if (hint) t.root.querySelector('.toggle-label').append(el('small', {}, hint));
      return t.root;
    };
    const group = (...rows) => el('div', { class: 'set-group' }, ...rows);
    const frequency = select({ label: 'Fréquence de vérification', value: String(s.statusInterval || 30), onChange: v => { s.statusInterval = +v; save(); pollStatus(); },
      options: [{ value: '10', label: '10 secondes' }, { value: '30', label: '30 secondes' }, { value: '60', label: '1 minute' }, { value: '300', label: '5 minutes' }] }).root;

    const panes = [
      { id: 'general', title: 'Général', content: [
        name.root,
        group(
          opt('Palette de commandes', 'Ctrl K : applis et catégories', !s.noPalette, v => { s.noPalette = !v; save(); }),
          opt('Ouvrir les liens dans un nouvel onglet', '', s.openInNewTab, v => { s.openInNewTab = v; save(); render(); }),
          opt('Description des applis', '', s.showDescription, v => { s.showDescription = v; save(); render(); }),
          opt('Icônes automatiques', 'Depuis Dashboard Icons', !s.noDashboardIcons, v => { s.noDashboardIcons = !v; save(); render(); })),
        el('h4', {}, 'Écran mural'),
        el('p', { class: 'set-note' }, 'Lecture seule, plein écran au premier clic. Ajoute =1.25 à l’adresse pour agrandir'),
        button({ label: 'Ouvrir en mode kiosque', onClick: () => { location.search = 'kiosk'; } }),
      ] },
      { id: 'look', title: 'Apparence', content: [
        el('div', { class: 'set-cols' },
          el('div', {}, el('div', { class: 'field' }, el('label', {}, 'Thème'), themeSeg), accent.root, swatches),
          el('div', {}, el('div', { class: 'field' }, el('label', {}, 'Fond'), bgSeg), bgBox)),
      ] },
      { id: 'status', title: 'État des applis', content: [
        group(
          opt('Pastille d’état', 'En ligne ou hors ligne', s.showStatus, v => { s.showStatus = v; save(); render(); pollStatus(); }),
          opt('Latence en ms', 'Avec ou sans pastille', !!s.showLatency, v => { s.showLatency = v; save(); render(); pollStatus(); }),
          opt('Détails au survol', 'Code HTTP et raison de l’échec', !s.noStatusDetails, v => { s.noStatusDetails = !v; save(); render(); }),
          opt('Vérifier les certificats TLS', 'Désactivé, les certificats auto-signés sont acceptés', !!s.strictTls, v => { s.strictTls = v; save(); setTimeout(pollStatus, 600); })),
        frequency,
      ] },
      { id: 'plugins', title: 'Plugins', content: [plugBox, el('h4', {}, 'Installer'), pluginInstaller()] },
      ...pluginExtra.map(p => ({ id: 'plugin:' + p.title, title: p.title, content: [p.box] })),
      { id: 'security', title: 'Sécurité', content: securityPane() },
      { id: 'oidc', title: 'OpenID', content: [oidcPane()] },
      { id: 'data', title: 'Données', content: [
        el('div', { class: 'set-cols' },
          el('div', {},
            el('h4', {}, 'Fichier'),
            el('p', { class: 'set-note' }, 'Applis, catégories et réglages dans un fichier JSON. Importer remplace la configuration actuelle'),
            el('div', { class: 'set-actions' }, button({ label: 'Exporter', onClick: exp }), button({ label: 'Importer', onClick: () => imp.click() }), imp)),
          el('div', {}, el('h4', {}, 'Sauvegardes automatiques'), backupList())),
      ] },
    ];

    const tabs = [], views = [];
    const show = id => {
      settingsPane = id;
      tabs.forEach(t => { const on = t.dataset.pane === id; t.classList.toggle('on', on); t.setAttribute('aria-current', on ? 'page' : 'false'); });
      views.forEach(v => { v.hidden = v.dataset.pane !== id; });
      body.parentElement && (body.parentElement.scrollTop = 0);
      const view = views.find(v => !v.hidden); if (view) view.scrollTop = 0;
      // sur téléphone les sections défilent horizontalement : garder la section active visible
      requestAnimationFrame(() => tabs.find(t => t.dataset.pane === id)?.scrollIntoView({ block: 'nearest', inline: 'nearest' }));
    };
    for (const p of panes) {
      tabs.push(el('button', { type: 'button', class: 'set-tab', dataset: { pane: p.id }, onClick: () => show(p.id) }, p.title));
      views.push(el('section', { class: 'set-pane', dataset: { pane: p.id } }, el('h3', {}, p.title), ...p.content));
    }
    body.className = 'settings';
    body.append(el('nav', { class: 'set-nav', 'aria-label': 'Sections' }, ...tabs, versionLine()), el('div', { class: 'set-views' }, ...views));
    show(panes.some(p => p.id === settingsPane) ? settingsPane : 'general');
    // en bas à gauche, visible depuis toutes les sections
    const lock = auth.enabled && button({ icon: 'lock', label: 'Verrouiller', onClick: async () => { await post('/api/auth/logout'); location.reload(); } });
    if (lock) lock.classList.add('btn-lock');
    const m = modal({ title: 'Réglages', body, wide: true, actions: [lock, button({ label: 'Terminé', variant: 'primary', onClick: () => m.close() })].filter(Boolean) });
    m.root.classList.add('modal-settings');
  }

  function seg(options, value, onPick) {
    const root = el('div', { class: 'seg', role: 'group' });
    for (const [v, label] of options) {
      const b = el('button', { type: 'button', class: v === value ? 'on' : '', onClick: () => {
        root.querySelectorAll('button').forEach(x => x.classList.remove('on')); b.classList.add('on'); onPick(v);
      } }, label);
      root.append(b);
    }
    return root;
  }

  /* ---------- barre d'actions ---------- */
  const extraActions = [];
  function applyDock() { topActions.classList.toggle('docked', !!state.settings.actionsDock); }
  function refreshTopActions() {
    applyDock();
    if (locked()) {
      topActions.replaceChildren(
        ...extraActions.map(a => iconButton({ icon: a.icon || 'grid', title: a.title, onClick: a.onClick })),
        iconButton({ icon: 'lock', title: 'Se connecter pour modifier', onClick: signIn }));
      return;
    }
    topActions.replaceChildren(...[
      ...extraActions.map(a => iconButton({ icon: a.icon || 'grid', title: a.title, onClick: a.onClick })),
      iconButton({ icon: state.editing ? 'check' : 'edit', title: state.editing ? 'Terminer l’édition' : 'Modifier les applis', active: state.editing, onClick: () => { state.editing = !state.editing; render(); } }),
      state.editing && iconButton({ icon: state.settings.actionsDock ? 'undock' : 'dock', title: state.settings.actionsDock ? 'Remettre les boutons dans l’en-tête' : 'Déplacer les boutons en bas à droite', onClick: () => { state.settings.actionsDock = !state.settings.actionsDock; save(); applyDock(); refreshTopActions(); } }),
      iconButton({ icon: 'folder', title: 'Catégories', onClick: openCategories }),
      iconButton({ icon: 'gear', title: 'Réglages', onClick: openSettings }),
    ].filter(Boolean));
  }

  /* Petit écran : la barre de boutons (fixe, en bas) n'apparaît que lorsqu'on est arrivé en bas de la page. */
  function updateBottom() {
    const atBottom = window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 8;
    document.documentElement.classList.toggle('at-bottom', atBottom);
  }
  window.addEventListener('scroll', updateBottom, { passive: true });
  window.addEventListener('resize', updateBottom);
  const ro = new ResizeObserver(updateBottom); ro.observe(document.body); ro.observe(document.documentElement);
  updateBottom();

  /* ---------- connexion, mot de passe, sauvegardes ---------- */
  async function post(url, data) {
    const r = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data || {}) });
    if (!r.ok) throw new Error((await r.text()).trim() || 'HTTP ' + r.status);
    return r.json();
  }
  // OpenID configuré : on y va directement ; le mot de passe de secours reste sur l'adresse /login
  function signIn() {
    if (auth.oidc) location.href = '/api/oidc/login';
    else openLogin();
  }
  function openLogin() {
    if (document.querySelector('.modal-login')) return;
    const pwd = field({ label: 'Mot de passe', type: 'password', attrs: { autocomplete: 'current-password' } });
    const submit = async () => {
      try { await post('/api/auth/login', { password: pwd.input.value }); location.reload(); }
      catch (e) { toast(e.message, 'error'); pwd.input.select(); }
    };
    pwd.input.addEventListener('keydown', e => { if (e.key === 'Enter') submit(); });
    const m = modal({ title: 'Modifier Homet', body: pwd.root, actions: [
      button({ label: 'Annuler', variant: 'ghost', onClick: () => m.close() }),
      button({ label: 'Se connecter', variant: 'primary', onClick: submit })] });
    m.root.classList.add('modal-login');
    pwd.input.focus();
  }

  function securityPane() {
    const secret = (label, auto) => field({ label, type: 'password', attrs: { autocomplete: auto } });
    const current = secret('Mot de passe actuel', 'current-password');
    const next = secret(auth.enabled ? 'Nouveau mot de passe' : 'Mot de passe', 'new-password');
    const again = secret('Confirmer', 'new-password');
    const apply = async () => {
      if (next.input.value.length < 6) return toast('6 caractères au minimum', 'error');
      if (next.input.value !== again.input.value) return toast('Les deux saisies diffèrent', 'error');
      try { await post('/api/auth/password', { current: current.input.value, password: next.input.value }); location.reload(); }
      catch (e) { toast(e.message, 'error'); }
    };
    const remove = async () => {
      if (!current.input.value) return toast('Saisis le mot de passe actuel', 'error');
      if (!await confirm('Retirer le mot de passe ? Tout le réseau pourra de nouveau modifier Homet.', { okLabel: 'Retirer', danger: true })) return;
      try { await post('/api/auth/password', { current: current.input.value, password: '' }); location.reload(); }
      catch (e) { toast(e.message, 'error'); }
    };
    return [
      el('p', { class: 'set-note' }, auth.enabled
        ? 'La consultation est libre, toute modification demande le mot de passe'
        : 'Sans mot de passe, tout le réseau peut modifier Homet. Avec, la consultation reste libre'),
      auth.enabled ? current.root : '', next.root, again.root,
      el('div', { class: 'set-actions' },
        button({ label: auth.enabled ? 'Changer le mot de passe' : 'Protéger par mot de passe', variant: 'primary', onClick: apply }),
        auth.enabled ? button({ label: 'Retirer', variant: 'danger', onClick: remove }) : ''),
    ];
  }

  // presse-papiers : l'API moderne n'existe qu'en HTTPS ou sur localhost, sinon copie par sélection
  async function copy(node) {
    try { await navigator.clipboard.writeText(node.textContent); }
    catch {
      getSelection().selectAllChildren(node);
      if (!document.execCommand('copy')) return toast('Copie impossible : sélectionne le texte', 'error');
      getSelection().removeAllRanges();
    }
    toast('Copié', 'ok');
  }
  function oidcPane() {
    const box = el('div', {});
    if (!auth.enabled) return el('p', { class: 'set-note' }, 'Définis d’abord un mot de passe dans Sécurité : il reste le secours si Authentik ne répond pas');
    fetch('/api/oidc').then(r => r.ok ? r.json() : null).then(data => {
      if (!data) return;
      const c = data.config, on = !!c.issuer;
      const callback = el('code', { style: { display: 'block', font: '12px/16px var(--mono)', wordBreak: 'break-all', userSelect: 'all', marginBottom: '8px' } });
      const url = field({ label: 'Adresse de Homet', value: c.url || location.origin, onInput: () => show() });
      const show = () => { callback.textContent = url.input.value.trim().replace(/\/+$/, '') + '/api/oidc/callback'; };
      const issuer = field({ label: 'Émetteur (URL du fournisseur)', value: c.issuer || '', placeholder: 'https://auth.exemple.org/application/o/homet/' });
      const id = field({ label: 'Identifiant client', value: c.clientId || '' });
      const secret = field({ label: 'Secret client', type: 'password', placeholder: data.hasSecret ? 'Enregistré, laisser vide pour le garder' : '', attrs: { autocomplete: 'off' } });
      const groups = field({ label: 'Groupes autorisés (vide = tous)', value: c.groups || '', placeholder: 'authentik Admins, homet', hint: c.users && !c.groups ? 'Ancienne liste de comptes encore appliquée : ' + c.users : '' });
      let autoLogin = c.issuer ? !!c.auto : true;
      const put = async body => {
        const r = await fetch('/api/oidc', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
        if (!r.ok) return toast((await r.text()).trim(), 'error');
        location.reload();
      };
      show();
      box.append(el('div', { class: 'set-cols' },
        el('div', {}, issuer.root, id.root, secret.root, groups.root),
        el('div', {}, url.root,
          el('p', { class: 'set-note', style: { marginBottom: '4px' } }, 'URI de redirection à copier dans Authentik'), callback,
          el('div', { class: 'set-actions', style: { marginBottom: '16px' } }, button({ label: 'Copier', onClick: () => copy(callback) })),
          toggle({ label: 'Connexion automatique si ta session Authentik est ouverte', checked: autoLogin, onChange: v => { autoLogin = v; } }).root,
          el('div', { class: 'set-actions', style: { marginTop: '16px' } },
            button({ label: on ? 'Enregistrer' : 'Activer', variant: 'primary', onClick: () => put({ url: url.input.value, issuer: issuer.input.value, clientId: id.input.value, clientSecret: secret.input.value, groups: groups.input.value, auto: autoLogin }) }),
            on ? button({ label: 'Désactiver', variant: 'danger', onClick: async () => { if (await confirm('Désactiver la connexion OpenID ?', { okLabel: 'Désactiver', danger: true })) put({ issuer: '' }); } }) : ''))));
    });
    return box;
  }

  function backupList() {
    const s = state.settings, box = el('div', {});
    const when = n => { const [, y, mo, d, h, mi] = n.match(/(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)/); return d + '/' + mo + '/' + y + ' ' + h + ':' + mi; };
    const draw = () => fetch('/api/backups').then(r => r.ok ? r.json() : []).then(list => {
      box.replaceChildren();
      if (!list.length) return box.append(el('p', { class: 'set-note' }, 'Aucune sauvegarde pour le moment. La première sera faite à la prochaine modification'));
      box.append(el('div', { class: 'cat-list' }, list.map(b => el('div', { class: 'cat-row' },
        el('span', { style: { flex: '1', fontVariantNumeric: 'tabular-nums' } }, when(b.name)),
        el('span', { class: 'cat-count', style: { minWidth: '64px' } }, b.apps + (b.apps > 1 ? ' applis' : ' appli')),
        button({ label: 'Restaurer', onClick: async () => {
          if (!await confirm('Restaurer la configuration du ' + when(b.name) + ' (' + b.apps + ' applis) ? L’état actuel est sauvegardé avant.', { okLabel: 'Restaurer' })) return;
          clearTimeout(saveTimer);
          try { await post('/api/backups/' + b.name + '/restore'); location.reload(); }
          catch (e) { toast('Restauration impossible : ' + e.message, 'error'); }
        } })))));
    });
    draw();
    const keep = select({ label: 'Sauvegardes à garder', value: String(s.backupKeep || 12),
      options: Array.from({ length: 9 }, (_, i) => ({ value: String(i + 4), label: String(i + 4) })),
      onChange: v => { s.backupKeep = +v; save(); setTimeout(draw, 700); } });
    const now = button({ icon: 'plus', label: 'Sauvegarder maintenant', onClick: async () => {
      try { await post('/api/backups'); toast('Sauvegarde créée', 'ok'); draw(); }
      catch (e) { toast('Sauvegarde impossible : ' + e.message, 'error'); }
    } });
    return el('div', {}, el('div', { class: 'backup-tools' }, keep.root, now), box);
  }

  /* ---------- liste des plugins : activer, supprimer, restaurer ---------- */
  // écrit la configuration tout de suite (la sauvegarde habituelle est différée) puis recharge la page
  async function saveAndReload() {
    clearTimeout(saveTimer);
    const r = await putConfig();
    if (r.status === 409) return conflict();
    if (r.ok) location.reload(); else toast('Sauvegarde impossible', 'error');
  }
  function pluginList() {
    const s = state.settings, box = el('div', {});
    const removed = s.removedPlugins || [];
    fetch('/api/plugins/installed').then(r => r.json()).catch(() => ({ files: [] })).then(({ files }) => {
      async function remove(name, file, id) {
        const installed = files.includes(file);
        const message = installed ? 'Supprimer « ' + name + ' » ? Le fichier ' + file + ' sera effacé du serveur.'
          : 'Supprimer « ' + name + ' » ? Il est livré avec Homet : tu pourras le restaurer ici.';
        if (!await confirm(message, { okLabel: 'Supprimer', danger: true })) return;
        if (installed) {
          const r = await fetch('/api/plugins/installed/' + encodeURIComponent(file), { method: 'DELETE' });
          if (!r.ok) return toast('Suppression impossible : ' + (await r.text()).trim(), 'error');
        } else s.removedPlugins = [...removed, file];
        for (const key of Object.keys(s.widgetSlots || {})) if (id && (key === id || key.startsWith(id + ':') || key.startsWith(id + '#'))) delete s.widgetSlots[key];
        saveAndReload();
      }
      const row = (name, file, id, ...content) => el('div', { class: 'plugin-row' },
        el('div', { class: 'plugin-main' }, ...content),
        iconButton({ icon: 'trash', title: 'Supprimer ' + name, onClick: () => remove(name, file, id) }));

      for (const p of registry) {
        box.append(row(p.name || p.id, p.file, p.id,
          toggle({ label: p.name || p.id, checked: !s.disabledPlugins.includes(p.id), onChange: on => {
            s.disabledPlugins = on ? s.disabledPlugins.filter(x => x !== p.id) : [...s.disabledPlugins, p.id];
            saveAndReload();
          } }).root,
          p.description ? el('small', {}, p.description + (p.version ? ' · v' + p.version : '')) : ''));
      }
      // fichiers installés qui ne se sont pas enregistrés (erreur dans le code) : on doit pouvoir les retirer
      for (const f of files.filter(f => !registry.some(p => p.file === f))) {
        box.append(row(f, f, '', el('div', { class: 'toggle-label' }, f), el('small', {}, 'Ne se charge pas')));
      }
      if (!registry.length && !files.length) box.append(el('p', { class: 'set-note' }, 'Aucun plugin'));
      if (removed.length) {
        box.append(el('h4', {}, 'Supprimés'), ...removed.map(file => el('div', { class: 'cat-row' },
          el('span', { style: { flex: '1' } }, file),
          button({ label: 'Restaurer', onClick: () => { s.removedPlugins = removed.filter(x => x !== file); saveAndReload(); } }))));
      }
    });
    return box;
  }

  /* ---------- installation de plugins (glisser-déposer) ---------- */
  function pluginInstaller() {
    const box = el('div', {});
    const send = async file => {
      if (!file) return;
      if (!/\.js$/i.test(file.name)) return toast('Seuls les fichiers .js sont des plugins', 'error');
      if (!await confirm('Installer « ' + file.name + ' » ? Ce code s’exécutera chez tous les visiteurs de Homet. N’installe qu’un plugin dont tu connais la provenance.', { okLabel: 'Installer' })) return;
      const body = new FormData(); body.append('file', file);
      try {
        const r = await fetch('/api/plugins/installed', { method: 'POST', body });
        if (!r.ok) throw new Error((await r.text()).trim());
        location.reload();
      } catch (e) { toast('Installation impossible : ' + e.message, 'error'); }
    };
    fetch('/api/plugins/installed').then(r => r.json()).then(({ enabled }) => {
      if (!enabled) return box.append(el('p', { class: 'sub' }, 'L’installation de plugins est désactivée sur ce serveur.'));
      const input = el('input', { type: 'file', accept: '.js', hidden: true });
      input.addEventListener('change', () => { send(input.files[0]); input.value = ''; });
      const zone = el('button', { type: 'button', class: 'dropzone', onClick: () => input.click() }, 'Dépose un plugin .js ici, ou clique pour le choisir');
      zone.addEventListener('dragover', e => { e.preventDefault(); zone.classList.add('over'); });
      zone.addEventListener('dragleave', () => zone.classList.remove('over'));
      zone.addEventListener('drop', e => { e.preventDefault(); zone.classList.remove('over'); send(e.dataTransfer.files[0]); });
      // un fichier lâché à côté de la zone ne doit pas remplacer la page
      const overlay = box.closest('.overlay');
      if (overlay) ['dragover', 'drop'].forEach(t => overlay.addEventListener(t, e => { if (e.dataTransfer.types.includes('Files')) e.preventDefault(); }));
      box.append(zone, input);
    }).catch(() => {});
    return box;
  }

  if (location.pathname === '/login') {
    history.replaceState(null, '', '/' + location.search);
    if (locked()) openLogin();
  }

  // retour d'une connexion OpenID réussie : « Homet » devient « Bienvenue … » deux secondes, une seule fois
  const welcome = document.cookie.match(/(?:^|; )homet_welcome=([^;]*)/);
  if (welcome) {
    document.cookie = 'homet_welcome=; Max-Age=0; Path=/';
    greet('Bienvenue ' + decodeURIComponent(welcome[1]));
  }
  function greet(text) {
    const name = $('brand-name'), note = el('span', { class: 'brand-welcome', role: 'status' }, text);
    name.after(note);
    // posé par-dessus le nom : rien ne bouge dans l'en-tête ; le temps du message
    // adoucissement sur chaque étape (et non sur la durée totale) pour que le message reste affiché
    const ease = 'cubic-bezier(.22,1,.36,1)';
    const run = (node, from, to) => node?.animate(
      [{ ...from, easing: ease }, { ...to, offset: .15 }, { ...to, offset: .85, easing: ease }, from],
      { duration: 2800, delay: 300 });
    run(name, { opacity: 1, transform: 'translateY(0)' }, { opacity: 0, transform: 'translateY(-16px)' });
    const shown = run(note, { opacity: 0, transform: 'translateY(16px)' }, { opacity: 1, transform: 'translateY(0)' });
    shown.onfinish = () => note.remove();
    setTimeout(() => note.remove(), 4000);   // filet : un onglet en arrière-plan peut suspendre l’animation
  }

  // retour d'une connexion OpenID refusée : montrer la raison, puis nettoyer l'adresse
  const ssoError = new URLSearchParams(location.search).get('sso');
  if (ssoError) { history.replaceState(null, '', location.pathname); toast('Connexion OpenID : ' + ssoError + '. Secours : ajoute /login à l’adresse', 'error', 8000); }

  /* ---------- palette de commandes (Ctrl K) : applis et catégories ---------- */
  const plain = t => String(t || '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
  function openPalette() {
    const input = el('input', { type: 'text', placeholder: 'Appli ou catégorie', 'aria-label': 'Appli ou catégorie', autocomplete: 'off', spellcheck: false, role: 'combobox', 'aria-expanded': 'true', 'aria-controls': 'cmd-list' });
    const list = el('div', { class: 'cmd-list', id: 'cmd-list', role: 'listbox' });
    const keys = (k, label) => el('span', {}, el('kbd', {}, k), label);
    const overlay = el('div', { class: 'overlay cmd-overlay', onMousedown: e => { if (e.target === overlay) close(); } },
      el('div', { class: 'cmd', role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Palette de commandes' }, input, list,
        el('div', { class: 'cmd-keys' }, keys('↑↓', 'choisir'), keys('Entrée', 'ouvrir'), keys('Échap', 'fermer'))));
    const prev = document.activeElement;
    let items = [], active = 0;
    const close = () => { overlay.remove(); prev?.focus?.(); };

    // les noms qui commencent par la saisie d'abord, puis ceux qui la contiennent, puis le reste de la fiche
    const rank = (q, name, rest) => !q ? 1 : plain(name).startsWith(q) ? 3 : plain(name).includes(q) ? 2 : plain(rest).includes(q) ? 1 : 0;
    const found = (q, all, name, rest) => all.map(x => [rank(q, name(x), rest(x)), x]).filter(r => r[0]).sort((a, b) => b[0] - a[0]).map(r => r[1]);

    function openApp(app) {
      close();
      el('a', { href: safeUrl(app.url), ...(state.settings.openInNewTab ? { target: '_blank', rel: 'noopener noreferrer' } : {}) }).click();
    }
    function goTo(cat) {
      close();
      if (collapsed.delete(cat)) localStorage.setItem('homet.collapsed', JSON.stringify([...collapsed]));
      render();
      [...document.querySelectorAll('.group')].find(g => g.dataset.cat === cat)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
    function highlight(i) {
      if (!items.length) return;
      active = (i + items.length) % items.length;
      items.forEach((it, n) => it.row.setAttribute('aria-selected', String(n === active)));
      items[active].row.scrollIntoView({ block: 'nearest' });
      input.setAttribute('aria-activedescendant', items[active].row.id);
    }
    function draw() {
      const q = plain(input.value.trim());
      items = [];
      list.replaceChildren();
      const section = (title, entries) => {
        if (!entries.length) return;
        list.append(el('div', { class: 'cmd-title' }, title));
        for (const { visual, label, meta, run } of entries) {
          const n = items.length;
          const row = el('div', { class: 'cmd-row', id: 'cmd-' + n, role: 'option', onClick: run, onMousemove: () => { if (active !== n) highlight(n); } },
            visual, el('span', { class: 'cmd-label' }, label), el('span', { class: 'cmd-meta' }, meta));
          list.append(row);
          items.push({ row, run });
        }
      };
      section('Applis', found(q, state.apps, a => a.name, a => `${a.category} ${a.description} ${a.url}`)
        .map(app => ({ visual: iconFor(app), label: app.name, meta: app.category || '', run: () => openApp(app) })));
      const cats = state.categories.map(c => ({ name: c, count: state.apps.filter(a => (a.category || '').trim() === c).length })).filter(c => c.count);
      section('Catégories', found(q, cats, c => c.name, () => '')
        .map(c => ({ visual: el('span', { class: 'ico cmd-folder' }, icon('folder', 16)), label: c.name, meta: c.count + (c.count > 1 ? ' applis' : ' appli'), run: () => goTo(c.name) })));
      // seulement quand un mot de passe protège Homet et qu'on est connecté
      const actions = auth.enabled && auth.authed ? [{ name: 'Verrouiller', run: async () => { close(); await post('/api/auth/logout'); location.reload(); } }] : [];
      section('Actions', found(q, actions, c => c.name, () => 'déconnexion')
        .map(c => ({ visual: el('span', { class: 'ico cmd-folder' }, icon('lock', 16)), label: c.name, meta: '', run: c.run })));
      if (!items.length) list.append(el('p', { class: 'cmd-empty' }, `Aucun résultat pour « ${input.value.trim()} »`));
      highlight(0);
    }

    input.addEventListener('input', draw);
    overlay.addEventListener('keydown', e => {
      if (e.key === 'ArrowDown') { e.preventDefault(); highlight(active + 1); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); highlight(active - 1); }
      else if (e.key === 'Enter') { e.preventDefault(); items[active]?.run(); }
      else if (e.key === 'Escape') { e.preventDefault(); close(); }
      else if (e.key === 'Tab') e.preventDefault();
    });
    document.body.append(overlay);
    draw();
    input.focus();
  }
  document.addEventListener('keydown', e => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.key.toLowerCase() !== 'k' || state.settings.noPalette) return;
    e.preventDefault();   // sinon le navigateur ouvre sa propre recherche
    const open = document.querySelector('.cmd-overlay');
    if (open) open.remove();
    else if (!document.querySelector('.overlay')) openPalette();
  });


  /* ---------- état en ligne ---------- */
  let pollTimer;
  async function pollStatus() {
    clearTimeout(pollTimer);
    if ((state.settings.showStatus || state.settings.showLatency) && !document.hidden) {
      try {
        state.status = await (await fetch('/api/status')).json();
        document.querySelectorAll('.tile[data-id]').forEach(t => paintStatus(t, t.dataset.id));
      } catch {}
    }
    pollTimer = setTimeout(pollStatus, Math.max(10, state.settings.statusInterval || 30) * 1000);
  }
  document.addEventListener('visibilitychange', () => { if (!document.hidden) { pollStatus(); refreshIfStale(); } });

  /* ---------- plugins ---------- */
  /** Homet.plugin({ id, name, description, version, setup(ctx) }) */
  H.plugin = def => {
    if (!def || !def.id || typeof def.setup !== 'function') return console.warn('[homet] plugin invalide', def);
    def.file ||= H.fileOf(document.currentScript);
    registry.push(def);
  };

  H._pending.splice(0).forEach(H.plugin);

  function makeContext(def) {
    const data = () => (state.settings.pluginData[def.id] ||= {});
    return {
      ui: H.ui, el: H.ui.el, toast, on: H.on,
      get settings() { return state.settings; },
      get apps() { return state.apps; },
      storage: {
        get: (k, fallback) => (k in data() ? data()[k] : fallback),
        set: (k, v) => { data()[k] = v; save(); },
      },
      // Widget d'en-tête : un simple conteneur, à droite de l'en-tête. `title` devient l'infobulle.
      // `key` : identifiant stable (position mémorisée) pour les plugins qui ajoutent et retirent des widgets.
      addWidget({ title, render: draw, className = '', transparent = true, key }) {
        if (!key) { key = def.id + (def._w ? '#' + def._w : ''); def._w = (def._w || 0) + 1; }
        const root = el('div', { class: 'top-widget ' + (transparent ? 'transparent ' : '') + className, title: title || null, draggable: 'true', dataset: { key } });
        root.addEventListener('dragstart', e => { if (!state.editing) return e.preventDefault(); dragWidget = root; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', key); });
        root.addEventListener('dragend', () => { dragWidget = null; });
        let i = (state.settings.widgetSlots || {})[key];
        if (!(i >= 0 && i < SLOTS) || slotEls[i].firstElementChild) i = slotEls.findIndex(s => !s.firstElementChild);
        (slotEls[i] || slotEls[SLOTS - 1]).append(root);
        try { draw(root); } catch (e) { root.textContent = 'Erreur'; console.error(e); }
        return {
          root,
          // `forget` oublie aussi la case (suppression définitive)
          remove(forget) { root.remove(); if (forget && state.settings.widgetSlots) { delete state.settings.widgetSlots[key]; save(); } },
        };
      },
      freeSlots: () => slotEls.filter(s => !s.firstElementChild).length,
      addTopAction(a) { extraActions.push(a); refreshTopActions(); },
      addSettings(section) { pluginSettings.push(section); },
    };
  }

  function loadScript(src) {
    return new Promise(res => {
      const s = el('script', { src: `${src}?v=${Date.now()}` });
      s.onload = () => res(true);
      s.onerror = () => { toast('Plugin illisible : ' + src, 'error'); res(false); };
      document.head.append(s);
    });
  }

  async function loadPlugins(preloaded) {
    if (!preloaded) {
      let files = [];
      try { files = await (await fetch('/api/plugins')).json(); } catch {}
      for (const f of files) await loadScript('/plugins/' + encodeURIComponent(f));
    }
    for (const def of registry) {
      if (state.settings.disabledPlugins.includes(def.id)) continue;
      try { def.setup(makeContext(def)); } catch (e) { console.error('[homet] plugin', def.id, e); toast(`Plugin « ${def.id} » : ${e.message}`, 'error'); }
    }
  }

  /* ---------- démarrage ---------- */
  async function init() {
    // Le serveur injecte la config dans la page : premier rendu immédiat, sans clignotement.
    const boot = window.__HOMET__;
    try {
      const cfg = boot || await (await fetch('/api/config')).json();
      state.rev = cfg.rev || 0; state.settings = cfg.settings; state.apps = cfg.apps; state.categories = cfg.categories || [];
    } catch {
      $('empty').hidden = false; $('empty').textContent = 'Impossible de joindre le serveur Homet.';
      return;
    }
    applySettings();
    render();
    await loadPlugins(!!boot);
    emit('ready');
    pollStatus();
  }
  init();
})();

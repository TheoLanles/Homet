// Widgets alimentés par Grafana : InfluxDB (Telegraf, InfluxQL ou Flux) ou Prometheus (PromQL).
//
// Tout se règle dans l'interface, sous Réglages > Grafana : adresse, jeton, puis les widgets
// (ajouter, tester, modifier, supprimer). Le jeton est gardé côté serveur (data/grafana.json) et
// n'arrive jamais dans le navigateur ; les widgets sont enregistrés dans la configuration de Homet.
//
// DEFAULTS ci-dessous ne sert que tant qu'aucun widget n'a été enregistré depuis l'interface.

// Débit en bits/s -> « 12.3 Mb/s »
const bits = v => { const u = ['b/s', 'Kb/s', 'Mb/s', 'Gb/s']; let i = 0; while (v >= 1000 && i < 3) { v /= 1000; i++; } return v.toFixed(v < 10 && i ? 1 : 0) + ' ' + u[i]; };

const DEFAULTS = [
  {
    id: 'reseau', title: 'Réseau', series: true, labels: ['↓', '↑'], format: 'bits', graph: 30,
    query: `from(bucket: "network")
  |> range(start: v.timeRangeStart, stop: v.timeRangeStop)
  |> filter(fn: (r) => r._measurement == "interface")
  |> filter(fn: (r) => r.ifDescr =~ /^Slot: 0 Port: 1 /)
  |> filter(fn: (r) => r._field == "ifInOctets" or r._field == "ifOutOctets")
  |> derivative(unit: 1s, nonNegative: true)
  |> map(fn: (r) => ({
      _time: r._time,
      _field: if r._field == "ifInOctets" then "Download" else "Upload",
      _value: r._value * 8.0
  }))
  |> aggregateWindow(every: v.windowPeriod, fn: mean, createEmpty: false)
  |> yield(name: "traffic")`,
  },
];

Homet.plugin({
  id: 'grafana',
  name: 'Grafana',
  description: 'Valeurs et courbes tirées de Grafana (InfluxDB, Prometheus)',
  version: '1.1',
  setup(ctx) {
    const { el } = ctx.ui;
    const SVG = 'http://www.w3.org/2000/svg';
    const api = (path, opts) => fetch('/api/grafana' + path, opts).then(async r => {
      if (!r.ok) throw new Error((await r.text()).trim() || 'HTTP ' + r.status);
      return r.json();
    });
    const fmt = (v, w) => w.format === 'bits' ? bits(v) : (v * (w.scale ?? 1)).toFixed(w.decimals ?? 0) + (w.unit ?? '');

    // lines : [{ pts: [[t, v], …], color }] ; toutes les courbes partagent la même échelle
    function sparkline(lines) {
      const W = 72, H = 32, all = lines.flatMap(l => l.pts.map(p => p[1]));
      const lo = Math.min(...all), hi = Math.max(...all), span = hi - lo || 1;
      const svg = document.createElementNS(SVG, 'svg');
      svg.setAttribute('viewBox', `0 0 ${W} ${H}`); svg.setAttribute('width', W); svg.setAttribute('height', H); svg.setAttribute('aria-hidden', 'true');
      for (const { pts, color } of lines) {
        const d = pts.map((p, i) => (i ? 'L' : 'M') + (i / Math.max(1, pts.length - 1) * W).toFixed(1) + ' ' + (H - 2 - (p[1] - lo) / span * (H - 4)).toFixed(1)).join(' ');
        const path = document.createElementNS(SVG, 'path');
        for (const [k, v] of Object.entries({ d, fill: 'none', stroke: color, 'stroke-width': 1.5, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' })) path.setAttribute(k, v);
        svg.append(path);
      }
      return svg;
    }
    const COLORS = ['var(--accent)', 'var(--text-3)', 'var(--text-2)'];

    const list = () => ctx.storage.get('widgets', DEFAULTS);
    const live = new Map();   // id -> { handle, timer }
    const queryParams = w => {
      const q = new URLSearchParams({ query: w.query });
      if (w.ds) q.set('ds', w.ds);
      if (w.type) q.set('type', w.type);
      if (w.graph) q.set('minutes', w.graph);
      return q;
    };

    function mount(w) {
      let timer;
      const handle = ctx.addWidget({
        key: w.id === 'reseau' ? 'grafana' : 'grafana:' + w.id,   // 'grafana' : position du widget Réseau d'origine
        title: w.title,
        transparent: w.transparent ?? true,
        render(root) {
          const label = w.series ? null : el('div', { style: 'font:12px/16px var(--font);color:var(--text-3)' }, w.title || '');
          const value = el('div', { style: w.series ? 'display:grid;gap:2px;font:500 13px/18px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)' : 'font:500 20px/24px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)' }, '…');
          const chart = el('div', { style: 'flex:none;display:grid;align-items:center;min-height:32px' });
          root.style.justifyContent = 'space-between';
          root.append(el('div', { style: 'min-width:0' }, ...[label, value].filter(Boolean)), chart);

          async function refresh(force) {
            if (document.hidden && !force) return;
            try {
              const { series } = await api('/query?' + queryParams(w));
              if (w.series) {
                const list = series.slice(0, 3).filter(x => (x.points || []).length);
                if (!list.length) { value.textContent = '—'; root.title = (w.title || '') + ' : aucune donnée'; return; }
                value.replaceChildren(...list.map((x, i) => {
                  const name = (w.labels && w.labels[i]) || x.metric._field || x.metric.field || '';
                  return el('div', { style: 'display:flex;gap:6px;white-space:nowrap' }, el('span', { style: 'color:' + COLORS[i] }, name), fmt(x.points[x.points.length - 1][1], w));
                }));
                chart.replaceChildren(sparkline(list.map((x, i) => ({ pts: x.points, color: COLORS[i] }))));
                root.title = w.title || '';
                return;
              }
              const s = series[0];
              if (!s) { value.textContent = '—'; root.title = (w.title || '') + ' : aucune donnée'; return; }
              if (w.graph) {
                const pts = s.points || [];
                value.textContent = pts.length ? fmt(pts[pts.length - 1][1], w) : '—';
                chart.replaceChildren(pts.length > 1 ? sparkline([{ pts, color: COLORS[0] }]) : '');
              } else {
                value.textContent = fmt(s.value, w);
              }
              root.title = w.title || '';
            } catch (e) {
              value.textContent = '—';
              root.title = (w.title || '') + ' : ' + e.message;
            }
          }
          refresh(true);
          timer = setInterval(refresh, Math.max(5, w.refresh || 30) * 1000);
        },
      });
      live.set(w.id, { handle, stop: () => clearInterval(timer) });
    }
    function unmount(id, forget) {
      const l = live.get(id);
      if (l) { l.stop(); l.handle.remove(forget); live.delete(id); }
    }
    list().forEach(mount);

    // ---- éditeur ----
    function editWidget(existing, done) {
      const { field, select, toggle, button, modal, toast } = ctx.ui;
      const w = existing ? { ...existing } : { id: Date.now().toString(36), title: '', query: '', graph: 30, format: '', transparent: true };
      const text = (label, key, placeholder) => field({ label, value: String(w[key] ?? ''), placeholder, onInput: v => { w[key] = v; } });

      const title = text('Titre', 'title', 'CPU');
      const area = el('textarea', { id: 'gf-query', rows: 9, spellcheck: false, placeholder: 'Requête InfluxQL, Flux ou PromQL', style: 'width:100%;resize:vertical;font:12px/18px var(--mono);padding:8px 12px;background:var(--card);color:var(--text);border:1px solid var(--line-strong);border-radius:8px' });
      area.value = w.query;
      const query = el('div', { class: 'field' }, el('label', { for: 'gf-query' }, 'Requête'), area);

      const graph = select({ label: 'Courbe', value: String(w.graph || 0), onChange: v => { w.graph = +v; sync(); },
        options: [['0', 'Aucune (valeur seule)'], ['15', '15 minutes'], ['30', '30 minutes'], ['60', '1 heure'], ['360', '6 heures'], ['1440', '24 heures']].map(([value, label]) => ({ value, label })) });
      const series = toggle({ label: 'Afficher toutes les séries (jusqu’à 3)', checked: !!w.series, onChange: v => { w.series = v; sync(); } });
      const labels = field({ label: 'Étiquettes des séries (séparées par des virgules)', value: (w.labels || []).join(', '), placeholder: '↓, ↑', onInput: v => { w.labels = v.split(',').map(s => s.trim()).filter(Boolean); } });
      const format = select({ label: 'Format', value: w.format || '', onChange: v => { w.format = v; sync(); },
        options: [{ value: '', label: 'Nombre' }, { value: 'bits', label: 'Débit (b/s, Kb/s, Mb/s…)' }] });
      const unit = text('Unité', 'unit', '%');
      const decimals = text('Décimales', 'decimals', '0');
      const scale = text('Multiplicateur', 'scale', '1');
      const numberRow = el('div', { class: 'row' }, unit.root, decimals.root);
      const refresh = select({ label: 'Mise à jour', value: String(w.refresh || 30), onChange: v => { w.refresh = +v; },
        options: [['10', '10 secondes'], ['30', '30 secondes'], ['60', '1 minute'], ['300', '5 minutes']].map(([value, label]) => ({ value, label })) });
      const card = toggle({ label: 'Carte avec fond et bordure', checked: w.transparent === false, onChange: v => { w.transparent = !v; } });
      const ds = text('Source de données (uid, facultatif)', 'ds', 'première source InfluxDB ou Prometheus');
      const result = el('small', { style: 'display:block;min-height:16px;margin-bottom:8px;color:var(--text-3)' });

      function sync() {
        series.root.hidden = !w.graph;
        labels.root.hidden = !w.graph || !w.series;
        numberRow.hidden = scale.root.hidden = w.format === 'bits';
      }
      // valeurs saisies -> widget propre (nombres convertis, champs vides retirés)
      function clean() {
        const out = { ...w, query: area.value.trim(), title: String(w.title || '').trim(), series: !!(w.graph && w.series) };
        for (const k of ['decimals', 'scale']) {
          const n = parseFloat(String(out[k] ?? '').replace(',', '.'));
          if (Number.isFinite(n)) out[k] = n; else delete out[k];
        }
        if (out.decimals != null) out.decimals = Math.min(6, Math.max(0, Math.round(out.decimals)));
        for (const k of ['ds', 'unit']) if (!out[k]) delete out[k];
        return out;
      }

      const test = button({ label: 'Tester la requête', onClick: async () => {
        const c = clean();
        if (!c.query) { result.textContent = 'Écris d’abord une requête.'; return; }
        result.textContent = 'Test en cours…';
        try {
          const { series: found } = await api('/query?' + queryParams(c));
          const names = found.map(s => {
            const last = c.graph ? (s.points || []).at(-1)?.[1] : s.value;
            return (s.metric._field || s.metric.field || 'série') + ' = ' + (last == null ? '—' : fmt(last, c));
          });
          result.textContent = found.length ? found.length + ' série(s) : ' + names.slice(0, 4).join(' · ') : 'Aucune donnée pour cette requête.';
        } catch (e) { result.textContent = e.message; }
      } });

      sync();
      const m = modal({
        title: existing ? 'Modifier le widget' : 'Nouveau widget Grafana', wide: true,
        body: el('div', { class: 'set-cols' },
          el('div', {}, title.root, query, test, result, ds.root),
          el('div', {}, graph.root, series.root, labels.root, format.root, numberRow, scale.root, refresh.root, card.root)),
        actions: [
          button({ label: 'Annuler', variant: 'ghost', onClick: () => m.close() }),
          button({ label: 'Enregistrer', variant: 'primary', onClick: () => {
            const c = clean();
            if (!c.query) { toast('La requête est obligatoire', 'error'); return; }
            if (!existing && !ctx.freeSlots()) { toast('Les 6 cases sont occupées : supprime un widget d’abord', 'error'); return; }
            const all = list();
            ctx.storage.set('widgets', existing ? all.map(o => o.id === c.id ? c : o) : [...all, c]);
            unmount(c.id);
            mount(c);
            m.close();
            done();
          } }),
        ],
      });
      m.root.classList.add('modal-editor');
    }

    function widgetList() {
      const { button, iconButton, confirm } = ctx.ui;
      const box = el('div', {});
      function draw() {
        const rows = list().map(w => el('div', { class: 'cat-row' },
          el('span', { style: 'flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap' }, w.title || '(sans titre)'),
          iconButton({ icon: 'edit', title: 'Modifier ' + (w.title || 'le widget'), onClick: () => editWidget(w, draw) }),
          iconButton({ icon: 'trash', title: 'Supprimer ' + (w.title || 'le widget'), onClick: async () => {
            if (!await confirm('Supprimer le widget « ' + (w.title || 'sans titre') + ' » ?', { okLabel: 'Supprimer', danger: true })) return;
            ctx.storage.set('widgets', list().filter(o => o.id !== w.id));
            unmount(w.id, true);
            draw();
          } })));
        box.replaceChildren(el('div', { class: 'cat-list' }, rows), button({ icon: 'plus', label: 'Ajouter un widget', onClick: () => editWidget(null, draw) }));
      }
      draw();
      return box;
    }

    ctx.addSettings({
      title: 'Grafana',
      render(box) {
        const { field, button, toast } = ctx.ui;
        const url = field({ label: 'Adresse de Grafana', placeholder: 'http://192.168.1.10:3000' });
        const token = field({ label: 'Jeton (compte de service, rôle Viewer)', type: 'password', placeholder: 'glsa_…', attrs: { autocomplete: 'off' } });
        const status = el('small', { style: 'color:var(--text-3)' });
        api('').then(c => { url.input.value = c.url; token.input.placeholder = c.hasToken ? 'Jeton enregistré, laisser vide pour le garder' : 'glsa_…'; }).catch(() => {});
        const save = button({
          label: 'Enregistrer et tester', variant: 'primary',
          onClick: async () => {
            try {
              await api('', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ url: url.input.value, token: token.input.value }) });
              token.input.value = '';
              const ds = await api('/datasources');
              status.textContent = 'Connecté : ' + (ds.map(d => d.name + ' (' + d.type + ', uid ' + d.uid + ')').join(', ') || 'aucune source');
              toast('Grafana enregistré', 'ok');
            } catch (e) { status.textContent = e.message; toast(e.message, 'error'); }
          },
        });
        box.append(el('div', { class: 'set-cols' },
          el('div', {}, url.root, token.root, save, status),
          el('div', {}, el('div', { class: 'field' }, el('label', {}, 'Widgets')), widgetList())));
      },
    });
  },
});

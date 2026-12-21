// Widgets alimentés par Grafana : InfluxDB (Telegraf, InfluxQL ou Flux) ou Prometheus (PromQL).
//
// 1. Réglages > Grafana : adresse et jeton (compte de service, rôle « Viewer »). Le jeton est gardé
//    côté serveur (data/grafana.json) et n'arrive jamais dans le navigateur ni dans ce fichier.
// 2. Ci-dessous : une ligne par widget (une case de l'en-tête chacun). Seul `query` est obligatoire.
//
//    title     libellé court affiché au-dessus de la valeur
//    query     requête InfluxQL / Flux / PromQL (la première série renvoyée est affichée).
//              InfluxQL : garde $timeFilter et $__interval, Grafana les remplace.
//    unit      suffixe : '%', ' Mo/s', ' °C'…
//    decimals  nombre de décimales (0 par défaut)
//    scale     multiplicateur appliqué à la valeur (ex. 1/1e6 pour passer des octets aux Mo)
//    graph     minutes d'historique à tracer en courbe ; absent = valeur seule
//    refresh   secondes entre deux mises à jour (30 par défaut)
//    ds        uid de la source de données ; absent = première source InfluxDB ou Prometheus de Grafana
//    type      'influxdb' ou 'prometheus', seulement si le jeton ne peut pas lister les sources
// Exemples Telegraf + InfluxDB (InfluxQL), à copier dans la liste :
//   { title: 'CPU', query: 'SELECT 100 - mean("usage_idle") FROM "cpu" WHERE "cpu" = \'cpu-total\' AND $timeFilter GROUP BY time($__interval) fill(null)', unit: '%', graph: 60 },
//   { title: 'Mémoire', query: 'SELECT mean("used_percent") FROM "mem" WHERE $timeFilter GROUP BY time($__interval) fill(null)', unit: '%', graph: 60 },
//   { title: 'Disque /', query: 'SELECT last("used_percent") FROM "disk" WHERE "path" = \'/\' AND $timeFilter', unit: '%' },
const WIDGETS = [
];

Homet.plugin({
  id: 'grafana',
  name: 'Grafana',
  description: 'Valeurs et courbes tirées de Grafana (InfluxDB, Prometheus)',
  version: '1.0',
  setup(ctx) {
    const { el } = ctx.ui;
    const SVG = 'http://www.w3.org/2000/svg';
    const api = (path, opts) => fetch('/api/grafana' + path, opts).then(async r => {
      if (!r.ok) throw new Error((await r.text()).trim() || 'HTTP ' + r.status);
      return r.json();
    });
    const fmt = (v, w) => (v * (w.scale ?? 1)).toFixed(w.decimals ?? 0) + (w.unit ?? '');

    function sparkline(points) {
      const W = 72, H = 32, vals = points.map(p => p[1]);
      const lo = Math.min(...vals), hi = Math.max(...vals), span = hi - lo || 1;
      const d = points.map((p, i) => (i ? 'L' : 'M') + (i / Math.max(1, points.length - 1) * W).toFixed(1) + ' ' + (H - 2 - (p[1] - lo) / span * (H - 4)).toFixed(1)).join(' ');
      const svg = document.createElementNS(SVG, 'svg');
      svg.setAttribute('viewBox', `0 0 ${W} ${H}`); svg.setAttribute('width', W); svg.setAttribute('height', H); svg.setAttribute('aria-hidden', 'true');
      const path = document.createElementNS(SVG, 'path');
      for (const [k, v] of Object.entries({ d, fill: 'none', stroke: 'var(--accent)', 'stroke-width': 1.5, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' })) path.setAttribute(k, v);
      svg.append(path);
      return svg;
    }

    for (const w of WIDGETS) {
      ctx.addWidget({
        title: w.title,
        render(root) {
          const label = el('div', { style: 'font:12px/16px var(--font);color:var(--text-3)' }, w.title || '');
          const value = el('div', { style: 'font:500 20px/24px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)' }, '…');
          const chart = el('div', { style: 'flex:none;display:grid;align-items:center;min-height:32px' });
          root.style.justifyContent = 'space-between';
          root.append(el('div', { style: 'min-width:0' }, label, value), chart);

          async function refresh(force) {
            if (document.hidden && !force) return;
            const q = new URLSearchParams({ query: w.query });
            if (w.ds) q.set('ds', w.ds);
            if (w.type) q.set('type', w.type);
            if (w.graph) q.set('minutes', w.graph);
            try {
              const { series } = await api('/query?' + q);
              const s = series[0];
              if (!s) { value.textContent = '—'; root.title = (w.title || '') + ' : aucune donnée'; return; }
              if (w.graph) {
                const pts = s.points || [];
                value.textContent = pts.length ? fmt(pts[pts.length - 1][1], w) : '—';
                chart.replaceChildren(pts.length > 1 ? sparkline(pts) : '');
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
          setInterval(refresh, Math.max(5, w.refresh || 30) * 1000);
        },
      });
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
        box.append(url.root, token.root, save, status);
      },
    });
  },
});

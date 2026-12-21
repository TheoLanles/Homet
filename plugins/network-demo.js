// Démo : graphique de débit réseau dans l'en-tête.
// Les valeurs sont SIMULÉES (marche aléatoire). Pour de vraies mesures, remplace next() par un fetch vers ton API.
Homet.plugin({
  id: 'network-demo',
  name: 'Débit réseau (démo)',
  description: 'Graphique de débit montant et descendant, données simulées',
  version: '1.0',
  setup(ctx) {
    const N = 60, W = 144, H = 40;
    const down = Array(N).fill(40), up = Array(N).fill(10);
    const svgNS = 'http://www.w3.org/2000/svg';
    const S = (tag, attrs = {}) => { const n = document.createElementNS(svgNS, tag); for (const k in attrs) n.setAttribute(k, attrs[k]); return n; };

    const walk = (v, lo, hi, step) => Math.min(hi, Math.max(lo, v + (Math.random() - 0.5) * step));
    const next = () => { down.push(walk(down.at(-1), 2, 95, 24)); up.push(walk(up.at(-1), 1, 30, 8)); down.shift(); up.shift(); };

    const path = (data, max) => data.map((v, i) => (i ? 'L' : 'M') + (i / (N - 1) * W).toFixed(1) + ' ' + (H - 2 - v / max * (H - 4)).toFixed(1)).join(' ');

    let dPath, uPath, dVal, uVal;
    function draw() {
      const max = Math.max(50, ...down, ...up);
      dPath.setAttribute('d', path(down, max));
      uPath.setAttribute('d', path(up, max));
      dVal.textContent = down.at(-1).toFixed(0);
      uVal.textContent = up.at(-1).toFixed(0);
    }

    ctx.addWidget({
      title: 'Débit réseau (données simulées)',
      className: 'net-demo',
      render(root) {
        const { el } = ctx.ui;
        const svg = S('svg', { viewBox: `0 0 ${W} ${H}`, width: W, height: H, 'aria-hidden': 'true' });
        dPath = S('path', { fill: 'none', stroke: 'var(--accent)', 'stroke-width': 1.5, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' });
        uPath = S('path', { fill: 'none', stroke: 'var(--text-3)', 'stroke-width': 1.5, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' });
        svg.append(uPath, dPath);
        dVal = el('b', {}); uVal = el('b', {});
        const num = (arrow, color, v) => el('div', { style: 'display:flex;align-items:baseline;gap:4px' },
          el('span', { style: `color:${color}` }, arrow), v, el('span', { style: 'color:var(--text-3);font-size:11px' }, 'Mb/s'));
        const col = el('div', { style: 'display:grid;gap:2px;font:12px/16px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)' },
          num('↓', 'var(--accent)', dVal), num('↑', 'var(--text-3)', uVal));
        root.style.gap = '12px';
        root.append(svg, col);
        draw();
        setInterval(() => { next(); draw(); }, 1000);
      },
    });
  },
});

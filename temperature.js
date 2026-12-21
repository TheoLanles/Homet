// Widget « Température » : capteur DHT11 de l'ESP32, lu dans InfluxDB via Grafana.
// À installer depuis Réglages > Plugins (glisser-déposer). Grafana doit être configuré dans Homet.
Homet.plugin({
  id: 'temperature',
  name: 'Température',
  description: 'Température du capteur DHT11 (ESP32), valeur actuelle',
  version: '1.2',
  setup(ctx) {
    const TITLE = 'Chambre'; // libellé au-dessus de la valeur
    const MINUTES = 360;    // période du min et du max affichés au survol
    const REFRESH = 60;     // secondes entre deux mises à jour
    const QUERY = `from(bucket: "network")
  |> range(start: v.timeRangeStart, stop: v.timeRangeStop)
  |> filter(fn: (r) => r["_measurement"] == "°C")
  |> filter(fn: (r) => r["_field"] == "value")
  |> filter(fn: (r) => r["entity_id"] == "capteur_dht11_esp32_esp32_temperature")
  |> map(fn: (r) => ({ r with _value: float(v: r._value) }))
  |> yield(name: "temperature")`;

    const { el } = ctx.ui;
    const fmt = v => v.toFixed(1).replace('.', ',') + ' °C';

    ctx.addWidget({
      title: 'Température',
      render(root) {
        const value = el('div', { style: 'font:500 20px/24px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)' }, '…');
        const label = el('div', { style: 'font:12px/16px var(--font);color:var(--text-3)' }, TITLE);
        root.append(el('div', { style: 'text-align:center' }, label, value));

        async function refresh(force) {
          if (document.hidden && !force) return;
          try {
            const r = await fetch('/api/grafana/query?' + new URLSearchParams({ query: QUERY, minutes: MINUTES }));
            if (!r.ok) throw new Error((await r.text()).trim() || 'HTTP ' + r.status);
            const points = (await r.json()).series[0]?.points || [];
            if (!points.length) throw new Error('aucune mesure sur la période');
            value.textContent = fmt(points[points.length - 1][1]);
            const temps = points.map(p => p[1]);
            root.title = 'Température sur 6 h : min ' + fmt(Math.min(...temps)) + ', max ' + fmt(Math.max(...temps));
          } catch (e) {
            value.textContent = '—';
            root.title = 'Température : ' + e.message;
          }
        }
        refresh(true);
        setInterval(refresh, REFRESH * 1000);
      },
    });
  },
});

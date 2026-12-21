// Horloge numérique dans l'en-tête.
Homet.plugin({
  id: 'clock',
  name: 'Horloge',
  description: 'Heure numérique dans l’en-tête',
  version: '1.0',
  setup(ctx) {
    const pad = n => String(n).padStart(2, '0');
    const opts = () => ({ seconds: ctx.storage.get('seconds', false), h12: ctx.storage.get('h12', false) });
    let box;

    function draw() {
      if (!box) return;
      const o = opts(), d = new Date();
      let h = d.getHours(), suffix = '';
      if (o.h12) { suffix = h < 12 ? ' AM' : ' PM'; h = h % 12 || 12; }
      box.textContent = (o.h12 ? h : pad(h)) + ':' + pad(d.getMinutes()) + (o.seconds ? ':' + pad(d.getSeconds()) : '') + suffix;
      box.title = d.toLocaleDateString('fr-FR', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
    }

    ctx.addWidget({
      className: 'clock',
      transparent: true,
      render(root) {
        box = root;
        root.style.cssText = 'font:500 20px/24px var(--mono);font-variant-numeric:tabular-nums;color:var(--text)';
        draw();
        setInterval(draw, 1000);
      },
    });

    ctx.addSettings({
      title: 'Horloge',
      render(el) {
        const { toggle } = ctx.ui;
        el.append(
          toggle({ label: 'Afficher les secondes', checked: opts().seconds, onChange: v => { ctx.storage.set('seconds', v); draw(); } }).root,
          toggle({ label: 'Format 12 heures', checked: opts().h12, onChange: v => { ctx.storage.set('h12', v); draw(); } }).root,
        );
      },
    });
  },
});

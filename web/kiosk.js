// Mode kiosque (écran mural) : ouvrir Homet avec ?kiosk, ou ?kiosk=1.25 pour agrandir.
// Propre à l'appareil : rien n'est enregistré dans la configuration.
(() => {
  const html = document.documentElement;
  if (!html.classList.contains('kiosk')) return;

  const scale = parseFloat(new URLSearchParams(location.search).get('kiosk'));
  if (scale) html.style.zoom = Math.min(2, Math.max(0.75, scale));

  // Curseur et bouton « Quitter » masqués après 3 s sans activité.
  const exit = document.createElement('a');
  exit.className = 'kiosk-exit btn btn-default';
  exit.href = location.pathname;
  exit.textContent = 'Quitter le kiosque';
  document.body.append(exit);
  let idle;
  function wake() {
    html.classList.remove('idle');
    clearTimeout(idle);
    idle = setTimeout(() => html.classList.add('idle'), 3000);
  }
  ['pointermove', 'pointerdown', 'keydown'].forEach(e => window.addEventListener(e, wake, { passive: true }));
  html.classList.add('idle');

  // Plein écran : le navigateur exige un geste, donc au premier clic ou toucher.
  document.addEventListener('click', () => {
    if (!document.fullscreenElement) html.requestFullscreen?.().catch(() => {});
  }, { once: true });

  // Empêche la mise en veille. L'API n'existe qu'en HTTPS ou sur localhost.
  const keepAwake = () => { if (!document.hidden) navigator.wakeLock?.request('screen').catch(() => {}); };
  document.addEventListener('visibilitychange', keepAwake);
  keepAwake();

  // Recharge quand la configuration ou la version change (modifications faites depuis un autre appareil).
  async function snapshot() {
    const [config, plugins, page] = await Promise.all(['/api/config', '/api/plugins', '/'].map(async u => {
      const r = await fetch(u, { cache: 'no-store' });
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return r.text();
    }));
    return config + plugins + (page.match(/__HOMET_VERSION__=\{[^}]*\}/) || [''])[0];
  }
  let first;
  async function check() {
    try {
      const now = await snapshot();
      if (first === undefined) first = now;
      else if (now !== first) location.reload();
    } catch {}   // serveur injoignable : on garde l'écran affiché
  }
  check();
  setInterval(check, 60000);
})();

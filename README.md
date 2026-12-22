<p align="center">
  <img src="assets/logo.svg" alt="Homet" width="96" height="96">
</p>

<h1 align="center">Homet</h1>

<p align="center">
  Tableau de bord de liens pour homelab.<br>
  Go (bibliothèque standard) + HTML/CSS/JS, un seul binaire, mot de passe d’édition facultatif, sans dépendance.
</p>

---

## Fonctionnalités

- **Thème** sombre par défaut, clair ou automatique, couleur d'accent au choix (sélecteur de couleur intégré).
- **Fond personnalisable** : aucun, couleur, dégradé ou image (URL ou téléversement), avec flou et assombrissement. Le premier affichage montre une miniature floue de l'image pour éviter tout clignotement.
- **Catégories** gérées à part (création, renommage, ordre), applis réorganisables par glisser-déposer.
- **Icônes automatiques** depuis [Dashboard Icons](https://dashboardicons.com/) à partir du nom de l'appli, avec sélecteur. Le serveur les télécharge une fois et les garde dans `data/icons` (le navigateur ne contacte aucun tiers). Sinon : favicon du site, puis lettre.
- **État des applis** : pastille en ligne / hors ligne, **latence en ms**, code HTTP et raison de l'échec au survol, test HTTP ou **TCP**, adresse de test personnalisée par appli.
- **Palette de commandes** `Ctrl K` (ou `⌘ K`) : ouvrir une appli ou aller à une catégorie ; désactivable dans les réglages.
- **Plugins JS** dans le dossier `plugins/`, qui réutilisent les composants d'interface de Homet.
- **Tout se désactive** dans les réglages : pastille, latence, détails, icônes automatiques, barre de recherche, description, ouverture dans un nouvel onglet…
- **Export / import** de la configuration en JSON.

## Mode kiosque (écran mural)

Ouvre `http://serveur:8787/?kiosk` (ou `?kiosk=1.25` pour agrandir, de 0.75 à 2). L'écran affiche le tableau sans recherche ni boutons, masque le curseur, passe en plein écran au premier clic et se recharge quand la configuration change. Le mode ne concerne que l'appareil qui l'ouvre ; il n'est pas une protection.

L'anti-veille du navigateur ne fonctionne qu'en HTTPS : en HTTP, désactive la mise en veille sur l'appareil.

## Télécharger

Les archives pour Linux et Windows (amd64, arm64) sont dans les [releases](https://github.com/TheoLanles/Homet/releases). GitHub Actions ne se lance qu'à l'arrivée d'un tag : il teste, compile et publie une release pour chaque tag `v*` (identique au fichier `VERSION`).

```bash
go test ./...
```

## Lancer

```powershell
go run .            # http://localhost:8787
air                 # mode dev avec rechargement automatique (voir .air.toml)
```

Options (argument ou variable d'environnement) :

| Argument | Variable | Défaut | |
|---|---|---|---|
| `-port` | `HOMET_PORT` | `8787` | port HTTP |
| `-host` | `HOMET_HOST` | `0.0.0.0` | adresse d'écoute |
| `-data` | `HOMET_DATA` | `data` | config, images téléversées, icônes en cache |
| `-plugins` | `HOMET_PLUGINS` | `plugins` | dossier des plugins |

L'interface est embarquée dans le binaire (`web/`). Les plugins sont lus sur le disque à chaque chargement de page : pas besoin de recompiler pour en ajouter.

## Sécurité

**Par défaut, Homet n'a pas d'authentification** : toute personne qui peut l'atteindre peut le modifier. Réglages > Sécurité permet de définir un **mot de passe d'édition** : la consultation reste libre, et toute modification (applis, réglages, plugins, Grafana, sauvegardes) demande de se connecter (session de 30 jours). Sans session, Grafana n'accepte que les requêtes des widgets enregistrés ou écrites dans un plugin.

Le mot de passe n'est gardé que sous forme d'empreinte (`data/auth.json`). Oublié : supprime ce fichier. En HTTP, il circule en clair sur le réseau : n'expose pas Homet à Internet tel quel, utilise un reverse proxy HTTPS ou un VPN.

## Connexion OpenID (Authentik)

En plus du mot de passe, qui reste le secours, Homet accepte une connexion OpenID Connect. Dans Authentik, crée un fournisseur **OAuth2/OpenID** (client confidentiel, consentement implicite) et une application, puis renseigne dans Réglages > OpenID l'émetteur (`https://…/application/o/<slug>/`), l'identifiant et le secret. Copie chez Authentik l'URI de redirection affichée.

Une fois configuré, le cadenas envoie directement vers Authentik. Le mot de passe de secours se saisit sur `/login` (ex. `https://homet.exemple.org/login`).

Avec « Connexion automatique », ouvrir Homet te connecte sans écran si ta session Authentik est déjà ouverte ; sinon la page reste en consultation. « Groupes autorisés » limite la modification aux membres de ces groupes Authentik (noms séparés par des virgules) ; vide, tout compte qu'Authentik laisse entrer dans l'application peut modifier Homet. L'émetteur doit être en HTTPS.

## Applis privées

Dans le formulaire d'une appli, « Privée » la réserve aux personnes connectées : sans session, le serveur ne l'envoie pas (ni son adresse, ni son état, ni sa catégorie si elle n'en contient pas d'autre). Cela demande un mot de passe d'édition, sinon tout le monde voit tout.

## Essais de connexion

Après 5 mots de passe faux en 15 minutes, l'adresse doit attendre 15 minutes (réponse 429). Derrière un reverse proxy, c'est la dernière adresse de `X-Forwarded-For` qui compte, avec un plafond de 20 échecs pour le proxy entier.

## Wake-on-LAN

`POST /api/wol` avec `{"mac":"aa:bb:cc:dd:ee:ff","broadcast":"192.168.1.255"}` envoie un paquet de réveil sur le réseau local (`broadcast` facultatif). Homet n'a pas d'interface pour cela : c'est à un plugin de l'appeler. Une session est demandée si un mot de passe est défini.

`GET /api/ping?ip=192.168.1.20` indique si une machine du réseau local répond (`{up, ms}`), avec la commande `ping` du serveur ; si le service n'a pas le droit de l'utiliser, par une connexion TCP sur les ports courants (un PC dont le pare-feu ignore tout apparaît alors hors ligne). Sans session, seules les adresses enregistrées dans le plugin Wake-on-LAN sont acceptées.

## Sauvegardes

Avant chaque modification de la configuration, l'ancienne est copiée dans `data/backups/` : toujours si une appli ou une catégorie disparaît, sinon au plus une fois toutes les 10 minutes. Le nombre gardé se choisit (4 à 12) dans Réglages > Données, où l'on peut aussi sauvegarder à la demande et restaurer. Les images téléversées, les plugins et le jeton Grafana n'en font pas partie.

Une image téléversée que ni la configuration ni une sauvegarde n'utilise est supprimée après 24 h.

`PUT /api/config` doit reprendre le `rev` lu avec `GET /api/config` : s'il n'est plus à jour, la réponse est 409 et rien n'est écrit.

Les requêtes qui modifient quelque chose (configuration, téléversement, réglages Grafana) sont refusées si elles viennent d'un autre site web. Derrière un reverse proxy, garde l'en-tête `Host` d'origine. Cela ne remplace pas une authentification.

Les tests d'état ne contactent que les adresses enregistrées dans la configuration. Les certificats TLS auto-signés sont acceptés par défaut pour ces tests (option « Vérifier les certificats TLS » dans les réglages).

## Déployer sur un serveur Debian

Le dossier [`deploy/`](deploy/) contient de quoi installer Homet comme service systemd, avec un utilisateur SSH dédié au déploiement :

1. Sur le serveur, une seule fois, en root :
   ```bash
   sudo bash setup-vps.sh "ssh-ed25519 AAAA... homet-deploy"
   ```
   Cela crée l'utilisateur `deploy` (clé SSH uniquement, sudo limité au redémarrage du service), l'utilisateur système `homet`, `/opt/homet`, `/var/lib/homet` et le service `homet`. Le service écoute sur `127.0.0.1` par défaut ; pour tout le réseau local, lance le script avec `HOMET_HOST=0.0.0.0`.
2. Depuis ton PC (Windows / PowerShell) :
   ```powershell
   .\deploy\deploy.ps1 -Server 192.168.1.10
   ```
   Compile pour Linux (`-Arch arm64` si besoin), envoie le binaire et les plugins, redémarre le service et vérifie qu'il tourne.

Le numéro de version est dans le fichier [`VERSION`](VERSION) ; la date de build est ajoutée au déploiement. Les deux apparaissent en haut des réglages.

## Installer un plugin

Homet n'est livré qu'avec l'horloge (`plugins/clock.js`). Chaque plugin a une corbeille dans Réglages > Plugins : un plugin installé est effacé, un plugin livré est retiré et peut être restauré au même endroit.

Réglages > Plugins : dépose un fichier `.js` dans la zone (512 Ko au plus). Il est enregistré dans `data/plugins/`, donc conservé lors des déploiements, et peut être désinstallé au même endroit. Les plugins livrés avec Homet ne peuvent pas être remplacés par ce moyen.

**Un plugin s'exécute dans le navigateur de tous les visiteurs.** Sans mot de passe d'édition, toute personne du réseau peut en installer. Pour l'interdire, lance Homet avec `-no-plugin-upload` (ou `HOMET_NO_PLUGIN_UPLOAD=1`).

## Recevoir des données d’une autre machine

`POST /api/push/{nom}` enregistre un JSON (64 Ko au plus) envoyé avec `Authorization: Bearer <jeton>`, le jeton étant le contenu de `data/push.token` (32 caractères au moins). `GET /api/push/{nom}` le rend, à un widget par exemple. Sans ce fichier, l’envoi est désactivé.

## Écrire un plugin

Un fichier `plugins/mon-plugin.js` :

```js
Homet.plugin({
  id: 'mon-plugin',          // unique
  name: 'Mon plugin',
  description: 'Ce que ça fait',
  version: '1.0',
  setup(ctx) {
    ctx.addWidget({
      title: 'Bonjour',                      // infobulle
      render(box) { box.textContent = 'Salut'; },
    });
  },
});
```

| `ctx` | |
|---|---|
| `ctx.ui` | composants de Homet : `el`, `icon`, `button`, `iconButton`, `field`, `select`, `range`, `toggle`, `colorField`, `card`, `modal`, `confirm`, `toast` |
| `ctx.addWidget({title, className, transparent, render(box)})` | widget dans l'en-tête, à droite ; transparent par défaut ; `transparent: false` donne une carte avec fond et bordure (un plugin ne peut pas en créer ailleurs) |
| `ctx.addTopAction({icon, title, onClick})` | bouton dans l'en-tête |
| `ctx.addSettings({title, render(box)})` | section dans les réglages |
| `ctx.storage.get(clé, défaut)` / `.set(clé, valeur)` | données persistées côté serveur |
| `ctx.apps`, `ctx.settings` | état courant (lecture) |
| `ctx.on('apps' \| 'settings' \| 'ready', fn)` | événements |
| `ctx.toast(message, 'info' \| 'ok' \| 'error')` | notification |

Les fichiers dont le nom commence par `_` sont ignorés. Chaque plugin se désactive depuis les réglages.

## Grafana

Le plugin `grafana.js` (à la racine du dépôt, à installer depuis Réglages > Plugins) affiche des valeurs et des courbes tirées de Grafana, via une source InfluxDB (Telegraf, InfluxQL ou Flux) ou Prometheus. Le serveur Go ([`grafana.go`](grafana.go)) fait les appels : le jeton reste côté serveur (`data/grafana.json`) et n'est jamais envoyé au navigateur.

1. Dans Grafana, crée un compte de service (rôle **Viewer**) et un jeton.
2. Dans Homet : Réglages > Grafana, renseigne l'adresse et le jeton, puis « Enregistrer et tester ».
3. Toujours dans Réglages > Grafana : « Ajouter un widget ». Écris la requête (InfluxQL, Flux ou PromQL), teste-la, choisis la courbe, le format et l'unité, puis enregistre. Le widget apparaît aussitôt dans une case libre de l'en-tête.

En InfluxQL, garde `$timeFilter` et `$__interval` : Grafana les remplace. Exemple avec Telegraf :

```sql
SELECT mean("used_percent") FROM "mem" WHERE $timeFilter GROUP BY time($__interval) fill(null)
```

Changer l'adresse de Grafana demande de ressaisir le jeton.

API du serveur : `GET /api/grafana/query?query=…&minutes=…&ds=…`, `GET /api/grafana/datasources`.

## Structure

```
main.go          serveur (API, stockage, icônes, tests d'état)
grafana.go       passerelle Grafana (InfluxDB, Prometheus)
web/             interface (index.html, style.css, ui.js, app.js)
plugins/         plugins JS
deploy/          installation et déploiement sur Debian
assets/          logo
data/            config et fichiers téléversés (créé au lancement, non versionné)
```

## Crédits

Les icônes proviennent de [Dashboard Icons](https://github.com/homarr-labs/dashboard-icons). Les pictogrammes de l'interface sont tirés de [Lucide](https://lucide.dev/) (licence ISC).

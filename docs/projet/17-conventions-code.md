# Conventions de code

Ce qui n'est pas ici se décide dans la revue, puis s'écrit ici.

## Le dépôt

La disposition standard d'un programme Go (« Organizing a Go module »,
go.dev) : un point d'entrée sous `cmd/`, tout le reste sous `internal/`, que
le compilateur interdit d'importer d'ailleurs. Pas de `src/`, pas de `pkg/`.

```
cmd/kagu/                     # le seul main : il aiguille vers la commande
internal/<famille>/<paquet>/       # un paquet par concept, rangé dans sa famille (« Les familles »)
internal/kit/                      # rang 0 : les outils sans règle de Kagu
internal/fact/                     # rang 1 : ce qu'on sait d'un objet
internal/wire/agentwire/           # rang 2 : le protocole agent ↔ serveur entier : en-têtes, corps JSON, sections du signal, liste fermée de ce que le serveur pousse, enveloppe signée des ordres
internal/gesture/                  # rang 3 : les gestes : runs, verbes, demandes, jetons
internal/domain/                   # rang 4 : les domaines qui agissent
internal/view/reader/              # rang 5 : l'interface Reader : les lectures de la base sans règle, partagées (types seulement)
internal/edge/server/              # rang 6 : la couche HTTP : montage, middlewares, API JSON, front servi
internal/edge/server/agentapi/     # les routes /agent/… : enrôlement, flux, signal, journaux
internal/edge/server/ping/         # les routes /ping/… d'un cron
internal/edge/server/public/       # la page de statut publique sous /statut : page, instantané, chaînes, direct
internal/edge/server/sse/          # la boucle des flux text/event-stream, partagée par l'administration et la page publique
internal/edge/server/httpx/        # les gestes de réponse que la racine et ses sous-paquets partagent : JSON, événement SSE, 429, adresse du pair
internal/edge/server/servertest/   # ce que les tests de server et de ses sous-paquets partagent
internal/kit/wait/waittest/        # attendre une condition dans un test (borne de 30 s)
internal/kit/goldentest/           # comparer une sortie à son fichier de référence, drapeau -update
internal/kit/testkit/              # les petits gestes de test partagés : racine vide, port fermé, empreinte, JSON, saute hors CI et échoue sous CI (`SkipOutsideCI`)
web/                               # le front React : src/, public/, dist/ embarqué par web/embed.go
migrations/                        # SQL numéroté, embarqué ; 001_schema.sql est le schéma lisible
scripts/familles.tsv               # la table ancien chemin → nouveau chemin du rangement par famille
docs/projet/                       # méthode, conventions, direction artistique
.github/                           # CI, gabarits de tickets
```

**Le Go vit dans `internal/`, le front dans `web/`.** `web/` et `migrations/`
sont à la racine parce qu'un `embed` ne remonte pas au-dessus de son
dossier, et qu'un humain les cherche là ; le seul Go de `web/` est
`embed.go`, qui expose `dist/` à `internal/edge/server`. `web/dist` est produit
par `make front` : il n'est pas versionné, et tout build ou test Go le fait
d'abord. `internal/edge/server` se découpe par consommateur : l'agent
(`server/agentapi`), les pings (`server/ping`) et la page de statut publique
(`server/public`) en sont sortis, chacun avec ses seules dépendances, son
format de réponse et ses limiteurs ; la racine garde le montage des routes, la
chaîne de middlewares, les en-têtes (la politique de cadre de `/statut` se
décide par le chemin) et l'adresse du client, qu'elle leur passe en fonction.
Un sous-paquet n'importe jamais `server` ; ce qu'il partage avec la racine
(écrire du JSON ou un événement SSE, répondre 429, lire l'adresse du pair)
vit dans `server/httpx`, une seule fois.

**Un package naît avec sa fonctionnalité.** Pas de package vide qui promet.
Pas de package `util`. Un package = un concept.

Trois dossiers hors git, pour trois raisons :

| Dossier | Qui le crée | Contenu | `make clean` |
|---|---|---|---|
| `bin/` | `make build` | le binaire de dev, refait à chaque build | jette le binaire |
| `dist-release/` | `make release` | les binaires `kagu-linux-amd64` et `-arm64`, statiques, et `SHA256SUMS` ; c'est ce que `release.yml` publie. Pas de `.deb` | jette tout |
| `dev/` | `make run` la première fois, puis toi | `config.toml` et `state/` : ton `/etc` et ton `/var/lib` locaux | n'y touche jamais |
| `web/node_modules/`, `web/dist/` | `make front` | les paquets npm épinglés par le verrou, et le front compilé | vide `dist/`, garde `node_modules/` |

## La langue

**Identifiants en anglais** — packages, types, fonctions, variables, messages
de journal. **Commentaires en français**, courts. **Tout ce que voit
l'opérateur en français** — interface, refus, notifications, documentation.
Un fichier de chaînes par langue dès le départ, même s'il n'y en a qu'une.

**Le nom du produit ne s'écrit qu'à un seul endroit** : aucun littéral
« Kagu », « kagu » ni préfixe de jeton en dehors de `internal/kit/brand`
(`brand.ProductName`, `brand.Command`…). Les catalogues posent `{product}`,
`{command}` ou `{signature_header}`, les pages HTML `{{product}}`. Un test
(`TestProductNameIsNotALiteral`) l'impose ; les commentaires et les identifiants Go ne
comptent pas. Une clé JSON qui porte le nom s'écrit par `MarshalJSON`
(`brand.ID + "_url"`). L'ancien nom (« openCloud », `opencloud`, `oc_`,
`ock_`) ne s'écrit plus nulle part, commentaires et documentation compris, hors
des migrations, des journaux de versions, de `.github/` et des documents de
`docs/projet/` (`.md`, maquettes, images). Le code rangé sous `docs/projet/`
(`.go`, `.js`, `.mjs`, `.ts`, `.sh`…, les scripts d'un banc) est tenu comme
le reste : un masque de jeton qui suit l'ancien schéma laisserait passer le
nouveau en clair.
Dans `brand`, tout nom se construit depuis `ID`, `ProductName` ou
`TokenPrefix` (`TestBrand_EveryNameDerivesFromID`).

## Lisible par un humain, avant d'être court

Le risque nommé : du code fonctionnel, dense, efficace — et qu'il faut relire
trois fois. Ce n'est pas ce qu'on veut.

- **Une fonction fait une chose**, se lit de haut en bas, tient à l'écran.
  Le chemin heureux à gauche : on sort tôt sur l'erreur, on n'imbrique pas.
- **Pas d'astuce.** Pas de one-liner malin, pas de générique là où un type
  concret suffit, pas d'idiome qui demande de « savoir ». Si une ligne
  impressionne, on la déplie.
- **La bibliothèque standard d'abord.** Pas de réflexion, pas de génération de
  code, pas de cadre opaque.
- **Un fichier, un sujet**, court : `probe/check.go`, `probe/plan.go`,
  `status/incidents.go`. Le
  type en haut, son constructeur, puis les méthodes dans l'ordre où on les
  appelle.
- **Ce qu'on refuse en revue** : une fonction à relire, une variable d'une
  lettre hors d'une boucle courte, une astuce, un commentaire qui répète le
  code.

## Le nommage fait le travail

Si les dossiers, les fonctions et les variables sont bien nommés, le code
s'explique seul et les commentaires deviennent rares.

| Quoi | Règle | Exemple |
|---|---|---|
| Dossier, package | un nom, un concept, au singulier | `runner`, `enroll`, `transport` |
| Fonction, méthode | verbe + objet ; dit ce qu'elle fait, pas comment | `DepositScript`, `FollowUnit`, `Enqueue` |
| Variable | ce qu'elle contient, pas son type | `machine`, `pending`, `scriptPath` — jamais `m`, `tmp`, `data2` |
| Booléen | une question | `isReachable`, `hasProxy` |
| Constante | nommée, jamais un nombre nu dans le code | `maxActionRuntime`, pas `1800` |
| Erreur | ce qui a été tenté | `ErrMachineUnreachable` |
| Abréviations | seulement les universelles | `id`, `ctx`, `err`, `cfg` — rien d'autre |

## Les commentaires

**Courts, simples, en français.** Ils disent le **pourquoi**, jamais le
**quoi** que le code dit déjà.

- Pas de commentaire par méthode ou par type par principe. Une fonction
  exportée n'a un commentaire que si son nom ne suffit pas.
- Un `doc.go` par package, **et le commentaire de package ne vit que là** —
  jamais en tête d'un autre fichier, même quand le package en a un principal.
  Trois lignes sur ce que le package fait et ne fait pas.
- On commente les **pièges et les décisions non évidentes** :
  `// fsync du dossier, sinon le rename peut se perdre à la coupure.`
- Un `// TODO(lucas): raison` porte toujours sa raison.

```go
// trustedIdentity rend l'identité posée par un mandataire de confiance, ou
// rien si la requête ne vient pas de l'un d'eux ou ne la porte pas.
func (s *Server) trustedIdentity(r *http.Request, header string) string {
	if !s.trustsPeer(r) {
		return ""
	}
	// Plusieurs valeurs : le mandataire a ajouté la sienne au lieu
	// d'écraser, et la première peut venir du client.
	values := r.Header.Values(header)
	if len(values) != 1 {
		return ""
	}
	return strings.TrimSpace(values[0])
}
```

## Le build

Go ≥ 1.26. Les outils (`staticcheck`, `govulncheck`, `gosec`) sont
épinglés par version dans le Makefile et la CI — jamais `@latest`. `CGO_ENABLED=0`, `-trimpath`, version par `ldflags` depuis le tag.
SQLite `modernc.org/sqlite`. Un binaire, reproductible.
Une version : tag `vX.Y.Z` sur `main`, build reproductible vérifié par le
job, `SHA256SUMS` signé (minisign), attestation de provenance
(`12-methode.md`).

Une seule bibliothèque de chiffrement hors de la bibliothèque standard :
`filippo.io/age` (BSD-3-Clause, Go pur, aucun `import "C"` ; dépendances
`filippo.io/hpke`, `nistec`, `edwards25519`, `x/crypto`, `x/sys`, `x/term`).
Elle chiffre la sauvegarde de la base (« Comment une sauvegarde se fait »,
`22-fonctionnement.md`). Choisie parce que le format est celui de l'outil
`age` courant : on restaure sans Kagu. L'écrire à la main (X25519, scrypt,
STREAM ChaCha20-Poly1305, en-tête HMAC) coûterait environ 500 lignes de
cryptographie à maintenir et à éprouver contre les vecteurs de test.

Lire un `.env` comme Compose : `github.com/compose-spec/compose-go/v2`, son
seul sous-paquet `dotenv`, version épinglée (`v2.17.0`). Il tire `logrus`
(un WARN par variable non définie, que l'agent éteint) et `x/sys`. Coût : une
dépendance et la version de Go minimale de son `go.mod` ; gain : aucune
lecture maison à tenir alignée sur Compose.

Le front demande Node ≥ 20.19 et npm. Les paquets sont épinglés à la version
exacte dans `web/package.json` (`save-exact`), le verrou est
versionné, la CI joue `npm ci`. Le npm 9 de Debian plante parfois pour
produire le premier verrou ; `npx npm@10 install` le fait, et `npm ci` le
rejoue ensuite sans souci. Sass est la version JavaScript pure : pas de
binaire par plateforme.

## Les composants

- Un composant expose un **type concret** ; celui qui le consomme déclare
  **chez lui l'interface** de ce qu'il en attend, et rien de plus
  (`probe.Store`, `status.Settings`). Un composant qui a plusieurs mises en
  œuvre définit la sienne.
- **Aucune variable globale** hors des erreurs sentinelles, aucun `init()`.
- `context.Context` en premier argument de tout ce qui attend ou écrit.
- Les types du domaine portent les noms du modèle (`24-modele-cible.md`) :
  `Machine`, `Container`, `Probe`, `Service` et `Unit` de l'annuaire.

### Les familles

**Un dossier par rang d'import**, pas par domaine métier : des dossiers par
domaine (machines, services, données, réseau, surveillance) s'importent en
rond (`probe → machine`, `proxmox → agentwire`, `agentwire → probe`) ; les
dossiers par rang ne font aucun cycle. Un rang ne se regroupe avec aucun
autre : chacun a sa règle d'import.

| Dossier | Rang | Ce qu'il porte | N'importe que |
| --- | --- | --- | --- |
| `internal/kit/` | 0 | Les outils sans règle de Kagu : refus, identifiants, fichiers, langue, sortie réseau, clients bruts (Docker, registre, SMTP) | la bibliothèque standard, `kit` |
| `internal/fact/` | 1 | Ce qu'on sait d'un objet : machine, conteneur, sonde, lien, droits | `kit` |
| `internal/wire/` | 2 | Le protocole agent ↔ serveur | `kit`, `fact` |
| `internal/gesture/` | 3 | Les gestes : runs, verbes, demandes, jetons | `kit`, `fact`, `wire` |
| `internal/domain/` | 4 | Les domaines qui agissent : annuaire, déploiement, sauvegardes, alertes, réseau | les rangs 0 à 3, `domain` |
| `internal/view/` | 5 | Les lectures croisées : `reader`, page de statut, fichier de l'annuaire | les rangs 0 à 4, `view` |
| `internal/edge/` | 6 | Le bord : HTTP, base, agent, configuration | tout le dessous |

`cmd/kagu` importe tout.

| Famille | Paquets |
| --- | --- |
| `kit` | `audit`, `brand`, `clocksync`, `credential`, `deletion`, `dockerapi`, `egress`, `fsx`, `goldentest`, `hostinfo`, `ident`, `lang`, `live`, `mail` (+ `smtptest`), `mcpcheck`, `module`, `proxysecret`, `ratelimit`, `refusal`, `registry`, `release` (+ `releasetest`), `rollback`, `sampler`, `seal`, `testkit`, `tlsinspect`, `trust`, `version`, `wait` (+ `waittest`) |
| `fact` | `machine`, `anchor`, `auth`, `container`, `firewall` (+ `opnsense`, `opnsense/opnsensetest`), `hostconn`, `lifecycle`, `link`, `policy`, `probe`, `resource`, `role`, `sshkeys`, `systemdunits`, `update` |
| `wire` | `agentwire` |
| `gesture` | `action`, `apitoken`, `verb`, `verbrequest` |
| `domain` | `alert`, `backup`, `deploy`, `directory`, `dockerwatch`, `heartbeat`, `netmap`, `proxmox`, `restic`, `settings` |
| `view` | `reader`, `status`, `manifest` |
| `edge` | `server` (+ `agentapi`, `httpx`, `ping`, `public`, `servertest`, `sse`), `agent`, `config`, `store` (+ `storetest`) |

- **Le nom du paquet ne change pas** avec son dossier : le dernier élément
  du chemin est le nom (`refusal.Invalid` s'écrit pareil sous
  `internal/kit/refusal`).
- **Une famille est un dossier, pas un paquet** : aucun fichier Go n'y vit
  directement, aucun code n'écrit `kit.`. Pas de `util`, `common` ni `misc`.
- **Un paquet nouveau naît dans sa famille**, au rang de ce qu'il importe.
- `config` va au bord parce qu'il lit une borne d'`auth` ; s'il la recevait,
  il reviendrait dans `kit`.
- `scripts/familles.tsv` garde la table ancien chemin → nouveau chemin ;
  `scripts/familles-imports.sh` réécrit les imports Go d'une branche ouverte
  avant le rangement, `scripts/familles-chemins.sh` les chemins écrits
  ailleurs (tests, front, documents).

### Les règles d'import

1. Un paquet n'importe que son dossier ou un dossier de rang plus bas.
2. `kit` n'importe que la bibliothèque standard et `kit`.
3. `edge/agent` n'importe ni `edge/server`, ni `edge/store`, ni
   `gesture/action` hors de ses tests : il juge un ordre avec
   `agentwire.Spec`. `edge/server` n'importe pas `edge/store` : il lit par
   `view/reader`.
4. Un sous-paquet de `edge/server` n'importe pas `edge/server`, ni un autre
   sous-paquet (`public` importe `sse`) ; ce qu'il partage avec la racine vit
   dans `server/httpx`, qui n'importe que la bibliothèque standard.
5. Un banc (`*test` : `servertest`, `storetest`, `smtptest`, `waittest`,
   `goldentest`, `testkit`…) n'est importé que par des `_test.go`.
6. Un paquet vit dans l'un des sept dossiers, nulle part ailleurs.

Le rang se lit **dans le chemin**, sans table à tenir. Les `TestLayers_*`
(`internal/edge/server/layers_test.go`) tiennent ces règles ; une exception
s'y déclare avec sa raison, et il n'y en a aucune.

### Ce que porte un paquet

| Paquet | Ce qu'il fait | Jamais |
| --- | --- | --- |
| `cmd/kagu` | Aiguille vers la commande, ouvre la base, construit les composants et les branche : une fois, dans `components.go`, pour `serve` et les commandes qui en ont besoin | Une règle métier |
| `edge/server` (racine) | Le montage des routes, la chaîne de middlewares, les gardes (hôte, même-origine, opérateur), l'API JSON, le front servi | Du SQL, une règle métier |
| `server/agentapi`, `server/ping`, `server/public`, `server/sse` | Les routes d'un seul consommateur, avec ses dépendances, son format de réponse et ses limiteurs (« Le dépôt ») | Importer `server` |
| `server/httpx` | Les gestes de réponse de la racine et des sous-paquets : `WriteJSON`, `WriteEvent`, `WriteTooMany`, `PeerHost`, `ConvertAll`, `TimeOrNil` | Une route, un composant |
| Les composants (`fact`, `gesture`, `domain`, `view/status`, `view/manifest`) | Les règles : vérifier, valider, écrire, publier sur le direct, donner les faits aux alertes. `action` : les ordres signés aux agents (la clé du serveur, le run écrit avant l'envoi, la réponse, l'expiration, les colis) ; `backup` : la sauvegarde de la base (la paire de clés, l'archive chiffrée, le plan ; il envoie par `action`, sans connaître le serveur ni le store) | HTTP, SQL, relayer une lecture de la base sans rien y ajouter |
| `view/reader` | L'interface `Reader` : les lectures de la base sans règle (`List*`, `Get*`, `Count*`) que le serveur, la page de statut et le fichier de l'annuaire partagent ; `*store.DB` la satisfait (`var _ reader.Reader = (*DB)(nil)`) | Une requête, une règle, une écriture ; rendre les types d'un paquet qui l'importe (`status`, `manifest`) |
| `edge/store` | Tout le SQL : requêtes, transactions, migrations, les comptes (`CountContainers`, `CountContainerUpdates`), et les contrôles qui doivent tenir dans la transaction de l'écriture (unicité de l'annuaire) | Une règle qu'un composant peut porter |
| `wire/agentwire` | Le protocole entier, figé par les agents installés : en-têtes, corps, sections du signal ; la liste fermée de ce que le serveur pousse (`Kind`, `Command` typée, plus d'`any` sur le fil) et l'enveloppe des ordres (`OrderBody`, `SignedOrder`) ; les octets que les deux côtés signent (`OrderSigningBytes`) ; l'empreinte d'une clé et sa forme (`KeyFingerprint`, `IsKeyFingerprint`) sont dans `kit/ident`, que `machine` lit aussi ; sa version (`ProtocolVersion`, l'en-tête `Kagu-Agent-Protocol`) et ses bornes (`MaxEventBytes`, `MaxEventLineBytes`, `EventDataLine`). Un changement que les agents installés ne liraient pas passe la version : le serveur refuse l'autre (`426`), jamais en silence. La preuve de l'agent (`machine.SignedPayload`) reste dans `machine`, que `agentwire` importe. Un domaine ne nomme jamais un événement : il déclare son commandeur typé (`container.Commander.RequestLogs`), le serveur l'encode | Une règle, un appel |
| `fact/agentpolicy` | Ce que root permet à l'agent d'une machine : les seuls noms de droits, leur forme texte (`ParseCapabilities`), leurs jeux et groupes, la politique (`Policy`) et le seul verdict « l'agent peut-il ce droit ? » (`Fit`) | Lire un fichier ; importer `machine` ou `anchor` (ils l'importent) |
| `wire/judge` | Le seul juge d'un ordre signé (`Judge`) : il lit l'ordre par `agentwire` contre une `Policy` reçue ; l'agent, la porte root et le relais l'appellent | Lire un fichier, juger l'agent visé ou le rang (ils vivent avec l'agent) |
| Les outils (`kit`) | Un concept chacun, sans règle de Kagu. `deletion` : la forme du plan d'une suppression et le refus qui le porte, la règle restant au domaine (`machine.RefuseDeletion`) ; `ratelimit` : un limiteur par clé (`New`) ou par source (`BySource`, le /64 calculé dedans), balayé au passage ; `ident.New` : les identifiants de seize hexadécimaux (`machine.NewID`, un UUID, reste à part) ; `wait.For` : une pause qui s'arrête à l'annulation ; `audit` : l'acteur dans le contexte et le `Recorder` du journal d'audit, que tous les composants, `server`, `store` et `reader` importent ; `release` : la signature minisign des versions et la vérification d'un fichier contre elle ; la clé publique embarquée ; `rollback` : le marqueur d'une mise à jour d'agent en attente de confirmation, les liens `current` et `previous`, et le lanceur stable (`Guard`) qui rebascule seul à l'échéance | Importer un composant |
| `edge/agent`, `domain/dockerwatch` | Ce qui tourne sur une machine gérée | Importer `server` ou `store` ; pour l'agent, `action` |

Deux composants qui ont besoin l'un de l'autre ne s'importent pas tous les
deux (Go le refuse) : l'un déclare une interface et reçoit l'autre par un
`Set*` au câblage (`containers.SetUnits(declared)`,
`declared.SetRematcher(containers)`).

### Lire et écrire un autre domaine

| Geste | Par où | Exemple |
| --- | --- | --- |
| Lire pour dériver : un état, un compte, un écart | La base, par le `reader.Reader` reçu au câblage ; une lecture propre à sa règle, que lui seul fait, reste dans son `Store` | `status` lit `ListProbes`, `ListContainers`, `LoadSettings` par son `reader` ; `probe.Store` a `DeclaredServiceExists`, `update.Store` a `ListContainers` |
| Lire ce qu'un composant montre sans rien y ajouter | Le `Reader`, directement : le composant ne relaie pas | Le serveur lit `ListProbes`, `GetHeartbeat`, `CountAlerts` par `s.reader` |
| Lire ce qui porte une règle | Le composant | `machine.List` (en ligne ou non), `container.Tracker.List` (les vivants), `probe.Days` (la fenêtre), `alert.Engine.List` (la borne) |
| Écrire | **Toujours le composant du domaine**, par une interface déclarée chez celui qui écrit | `status` écrit le titre de la page par `settings.SetStatusPage` ; `manifest` applique par les gestes de `directory`, `probe` et `heartbeat` |

Le composant porte les règles d'une écriture : existence, validation,
plafond, direct, alertes. Une écriture par la base les sauterait ; une
lecture ne change rien, elle prend le chemin court. Un composant qui lit
par le `Reader` ne peut pas y rendre ses propres types (`status`,
`manifest`) : ses listes passent par lui (`status.Incidents`,
`manifest.Applies`), et c'est le seul relais qu'on garde ; `container.Tracker.Get`
reste pour l'annuaire, qui lit une fiche archivée comprise et ne peut pas
recevoir le `Reader` sans cycle.

### Le patron d'un composant

Le modèle est `probe.Service` (`internal/fact/probe/service.go`). Un composant
nouveau suit le même ordre, de haut en bas du fichier :

| Pièce | Règle | Dans `probe` |
| --- | --- | --- |
| Interfaces | Déclarées chez lui, ce qu'il attend et rien de plus : les écritures et les lectures de sa règle dans `Store` ; ce qu'il lit d'un autre domaine par le `reader.Reader` | `Store`, `Commander`, `Assignable`, `Watcher`, `Alerter` ; `status.New(store, reader, …)` |
| Constructeur | `New(store, logger)` ; les collaborateurs par `Set*`, au câblage, avant le démarrage | `SetWatcher`, `SetAlerter`, `SetCommander`, `SetClock` |
| Définition | Fonction pure, testable sans base : `Definition.Complete()` pose les valeurs par défaut, puis `Validate()` rend le premier refus | `internal/fact/probe/probe.go` ; `heartbeat` n'a que `Validate()`, faute de valeur par défaut |
| Geste | Vérifie que ce qu'il référence existe, valide, écrit, journalise (`slog`, puis `auditor.Record` pour un objet déclaré ou une autorité, sans secret), appelle `changed()`, relit et rend l'objet | `Create`, `Update`, `Pause`, `Delete` |
| `changed()` | Prévient le `Watcher` ; jamais depuis un handler | `ProbesChanged(machineID)` |
| Lectures | Seules celles qui ajoutent une règle : une fenêtre, un filtre, une vérification, une conversion. Une liste, un objet ou un compte tels qu'en base se lisent par le `Reader` ; le composant ne les relaie pas | `Days`, `Uptimes`, `Certificates` ; pas de `List` ni de `Get` |
| Boucle | `Watch(ctx)` : rollup, purge, relances, jusqu'à l'annulation du contexte | `Watch` |

- **Nommage** : `Watcher` est le direct (`internal/kit/live`), `Alerter` le
  moteur des alertes ; `nil` est toléré pour les deux. `Listener` ne
  s'emploie plus. Le journal d'audit est un outil : il se reçoit tel quel,
  `SetAuditor(*audit.Recorder)`, sans interface déclarée, et un `*Recorder`
  nil ne fait rien. L'acteur ne passe pas en argument : il est dans le
  contexte (`audit.WithActor`), posé par qui le connaît (`server`, la
  commande, `serve`, `agentapi`).
- **L'existence se vérifie dans le composant**, avant toute écriture : la
  machine et le service d'une sonde, la machine d'une tâche quand elle en a
  une. Sans cela la clé étrangère refuse en erreur brute, et
  `kagu apply`, qui appelle le composant sans handler, passerait
  sans contrôle. Ordre des refus, celui que l'API a toujours rendu : l'objet
  modifié (404), la machine, la définition, puis le service.
- **Compter puis insérer** (un plafond) se tient sous un verrou du composant
  (`probe`, `status`, `alert`) ou dans la transaction du store (annuaire).
  Les deux marchent ; on ne les unifie pas.

### Les réglages

- Toute écriture d'un réglage passe par `settings.Service`
  (`SetLanguage`, `SetMailRelay`, `SetDangerReminderHours`,
  `SetLifecycleEnabled`, `SetStatusPage`). Les seuils des alertes ne sont pas
  ici : ils sont par ressource et par machine, et s'écrivent par le moteur
  (`alert.Engine.SetRule`). Il porte la règle de chaque clé
  (port par défaut du relais, mot de passe laissé vide gardé) et relit,
  modifie, réécrit dans une transaction.
- Un composant qui lit un réglage au moment de servir reçoit une fonction au
  câblage : `CurrentLanguage`, `CurrentMailRelay`, `CurrentDangerReminder`,
  `CurrentLifecycleEnabled`. Elle relit la base à chaque appel et rend une
  valeur de repli en échec.
- Un handler appelle `settings.Service`, jamais le store.

### Le store

| Règle | Comment |
| --- | --- |
| Seul lieu du SQL | Aucune requête hors de `internal/edge/store` ; `*store.DB` satisfait l'interface `Store` de chaque composant |
| Une transaction par geste | `db.inTx(ctx, "what", func(tx *sql.Tx) error {…})` : `begin what` et `commit what` dans les erreurs, annulée si la fonction échoue |
| Une ligne, un `scanX` | `scanAlert(row scanner)` lit une ligne ; une liste est `collect(rows, scanAlert)`, jamais `nil` |
| Une ligne attendue | `notFoundIfNoRow(result, alert.ErrNotFound)` : aucune ligne touchée rend la sentinelle du domaine |
| Unicité | Une contrainte violée devient la sentinelle du domaine (`isUniqueViolation` → `machine.ErrNameTaken`) ; l'annuaire vérifie avant d'écrire, dans la même transaction |
| Les parties d'une liste | Une requête pour toute la liste, regroupée en Go par identifiant (`attachServiceParts`, `attachMembers`, `attachIncidentParts`), jamais une requête par ligne |
| Compter | En SQL (`COUNT`, `SUM(CASE…)`), jamais une liste comptée en Go ; une règle écrite en Go et en SQL (`container.NeedsAttention`, `containerNeedsAttention`) a son test de parité |

### Ce qu'on ne fait pas

| Idée | Pourquoi non |
| --- | --- |
| Un handler CRUD générique | Chaque ressource a sa règle (plafond, relecture, liste des liens) : le générique se troue au deuxième cas |
| `Repository[T]` dans `store` | Les requêtes diffèrent toutes ; un dépôt générique cache le SQL qu'on veut lire |
| `decode[T]` à la place de `readAPI` | Gagne une ligne par handler, ne retire aucune logique |
| Une conversion domaine → JSON par réflexion | Réflexion interdite ; la forme JSON est figée par les goldens |
| Un `Publish(topic)` générique à la place des `XChanged` | Perd le contrôle du compilateur sur qui publie quoi |

Un générique se justifie quand la même forme revient souvent et que seul le
type change : `httpx.ConvertAll`, `orEmpty`, `collect`, `sliceOf`, `guarded`.
Petit, nommé, à cette échelle.

## Une seule définition

Chaque logique vit à un seul endroit. Avant d'écrire une fonction de forme,
un refus, une borne ou un geste de test, on cherche s'il existe : par le nom
**et** par le corps. Les gardes `TestOneDefinition_*`
(`internal/edge/server/onedefinition_test.go`) lisent le source avec
`go/ast` ; une exception se déclare dans `oneDefinitionExceptions`, avec sa
raison. Une garde a son test en négatif : elle échoue sur un source fautif.

Une dette qu'une garde nouvelle met au jour n'est pas une exception : elle se range dans une liste d'attente nommée, avec sa raison, un plafond figé que le test tient (`len == plafond`) et le ticket qui la vide. Une exception se décide ; une dette ne fait que descendre.

| Ce qui | Vit dans | Garde |
| --- | --- | --- |
| Attente d'une condition dans un test | `waittest.Until` | aucun `deadline := time.Now().Add(…)` dans un `_test.go`, aucun `waitFor` qui ne fait que relayer `waittest.Until` |
| Comparaison à un golden, drapeau `-update` | `goldentest.Compare` | aucun `flag.Bool("update", …)` ni `compareGolden` hors `goldentest` |
| Racine vide, port fermé, empreinte SHA-256, JSON d'un test | `testkit` | aucune copie (`closedPort`, `sumOf`, `mustJSON`, `openRoot`…) hors `testkit` |
| Pointeur vers une valeur | `new(valeur)` (Go 1.26) | aucune fonction `ptr` |
| Un identifiant (hexadécimaux en minuscules) | `ident.New` (16), `ident.NewSized` (autre taille) | aucun `rand.Read` suivi de `hex.EncodeToString` hors `ident` ; un secret (jeton, mot de passe) garde son tirage et sa raison dans `secretDrawExceptions` |
| Un texte venu d'ailleurs (pair, API, matériel) : refus et coupe | `untrusted.HasControl` (UTF-8 invalide, contrôle, bidi), `untrusted.Bound` (coupe sur une frontière de caractère), `untrusted.Strip` | aucun `unicode.IsControl` hors `untrusted` ; une fonction qui juge autrement (nettoie, remplace, rogne) se déclare dans `controlCheckExceptions`, avec sa raison |
| La liste des ordres de l'agent | `agentwire.OrderKinds` | `22-fonctionnement.md` ne les compte pas |
| Empreinte d'un contenu reçu (`sha256:` + hexadécimal) | `shape.DigestOf` | aucun `"sha256:" + hex.EncodeToString(…)` ni `"sha256:" + agentpolicy.Digest(…)` hors `shape` |
| L'écart d'horloge toléré à un agent (preuve, état, mesure, capture) | `clocksync.AgentClockTolerance` | aucun `time.Minute` dans une constante ou variable nommée `*Skew*` ou `*Tolerance*` hors de `clocksync` |

Chaque lot de factorisation ajoute ses lignes au tableau avec sa garde : un
fait de machine (hors ligne, inconnue) vivra dans `machine`, une forme (nom
affiché, port, empreinte) dans son outil. Une ligne n'entre ici que le jour
où sa garde existe.

## Les erreurs

- `fmt.Errorf("verb object: %w", err)` — le verbe et l'objet, jamais le
  contexte complet ; il se lit dans la chaîne.
- Erreurs sentinelles par package : `var ErrNotFound = errors.New(…)`.
- **Un refus n'est pas une erreur** : la demande est impossible en l'état,
  l'opérateur lit sa clé en français. Une erreur, c'est ce qu'on n'avait pas
  prévu : le journal la garde, l'opérateur lit `internal`.
- **Toute règle métier refuse par `refusal.*`** : le domaine déclare sa clé
  avec l'erreur, `refusal.Invalid` ou `refusal.Conflict`
  (`internal/kit/refusal`). Elle se traduit une seule fois : le serveur par
  `s.failed`, le fichier de l'annuaire par
  `refusal.KeyOf`. Jamais d'`errors.Is` qui choisit une clé dans un handler.
- `s.apiRefuse` n'est que pour ce que le handler juge lui-même : un
  paramètre de requête, un en-tête, une limite du serveur. Les quelques refus
  de domaine dont le statut n'est ni 422 ni 409 (404 à clé propre, 403, 503)
  sont listés dans `22-fonctionnement.md`, « Les refus ».

## La configuration

TOML, une struct typée, `pelletier/go-toml/v2`, validation par tags
(`go-playground/validator`). **Chargée à part, validée, puis publiée** —
jamais d'état à moitié appliqué. Clé inconnue = avertissement au démarrage.

## Les fichiers et l'état

- Répertoire d'état ouvert une fois par `os.Root` ; tout accès passe par lui.
- **Écriture atomique** : temporaire dans le même dossier, `fsync`, `rename`,
  `fsync` du dossier. Un seul helper, `internal/kit/fsx`.
- SQLite en WAL. Les requêtes et les transactions : « Le store », plus haut.

### Pourquoi des migrations

Le schéma de la base de Kagu changera : une colonne ajoutée, une table
nouvelle. Une installation existante doit **suivre sans perdre ses données**.
**Une migration = un fichier SQL numéroté** sous `migrations/`, embarqué dans
le binaire, appliqué **dans l'ordre au démarrage**, noté dans une table
`schema_migrations` pour ne jamais être rejoué. Même principe que `php artisan
migrate`, sans commande à lancer : le binaire se met à niveau tout seul.

- **Le schéma de départ est `001_schema.sql`** : tout le schéma, groupé par
  domaine dans l'ordre des dépendances, colonnes alignées, règles de
  suppression visibles, un commentaire court qui dit le pourquoi. On le lit
  pour savoir ce qu'est la base. Il ne se modifie plus : un changement est
  une migration de plus, à partir de `002`, écrite pour que la table finale
  se lise telle quelle.
- **Le runner** (`internal/edge/store/store.go`) joue chaque fichier hors clés
  étrangères, dans sa transaction, et lance `PRAGMA foreign_key_check` avant
  le COMMIT : une reconstruction de table (le patron de SQLite : créer la
  nouvelle, recopier, supprimer l'ancienne, renommer) n'emporte rien par
  cascade, et une clé pendante annule tout. Une base qui note une version que
  le binaire n'embarque pas est refusée.
- **Du SQL, pas de Go** : une migration qui demanderait du code se discute
  d'abord.
- **Une migration fusionnée se corrige dans sa reprise tant qu'aucune version
  taguée ne l'embarque et que l'installation de Lucas ne l'a pas jouée** ; la
  PR le dit, et les bases de banc et de développement qui l'ont jouée se
  recréent (`dev/state`, instantané `neuf`). Après, elle ne se modifie plus :
  une correction est une migration de plus.
- **Les garde-fous** (`internal/edge/store/schema_test.go`) : `001_schema.sql` égale
  les anciennes migrations rejouées (gardées dans `testdata`) suivies de
  l'élagage ; chaque clé étrangère vise une clé ; chaque table est lue et
  écrite par le store, chaque colonne y est nommée. Une colonne qui ne sert
  pas encore n'entre pas dans le schéma : elle vient avec le code qui la lit.

Rien à voir avec les migrations d'un **service** déployé (celles de son
application, jouées par `make update`) : ici il s'agit de la base de Kagu
lui-même.

## À venir : les actions

Le chemin d'un ordre existe (#146, `internal/gesture/action`, « Comment un ordre part
et revient » dans `22-fonctionnement.md`) : liste fermée dans `agentwire`,
run écrit avant l'envoi, signature de la clé du serveur, réponse par le
signal. Le seul ordre, `agent.ping`, ne change rien : aucun `exec.Command`,
aucun script dans le code. Un ordre nouveau ajoute son genre à
`agentwire.OrderKinds`, son exécution chez l'agent (`orders.go`) et son geste
dans `action` ; jamais une chaîne shell dans ses paramètres. Les conventions
ci-dessous sont **écrites d'avance** pour le premier ordre qui écrit ; rien
ne les vérifie encore, ni en local ni en CI.

### L'exécution de commandes

- **Jamais de shell.** `exec.CommandContext(ctx, "/chemin/absolu", args…)`.
- **Environnement remplacé**, pas hérité : `PATH=/usr/sbin:/usr/bin:/sbin:/bin`,
  `LC_ALL=C`.
- **Délai maximum** systématique ; sortie bornée en taille.
- Tout appel dont un argument n'est pas une constante porte un commentaire qui
  dit **pourquoi il est borné** (`// bounded: validate.Domain`).
- Les valeurs de l'opérateur ne vont **jamais** dans un vecteur : `params.env`
  et fichiers rendus.

### Les scripts

```sh
#!/bin/bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C
# étape: … / résultat: … / exit 0 fait, 1 échoué, 2 refusé
```

Toutes les variables entre guillemets. `--` avant les positionnels. Ni `eval`,
ni `sh -c`, ni valeur dans un format `printf`. `shellcheck` propre. Un script
qui ne change rien le dit et sort `0`.

## Le web

Le serveur Go sert une API JSON sous `/api/` et le front compilé pour tout le
reste ; le navigateur fait le rendu. Les routes de l'agent (`/agent/`) et des
pings (`/ping/`) ne changent pas.

- Handlers **minces**, toujours la même forme : lire (`readAPI`, sinon
  `400 bad_json`), appeler le composant, répondre à son erreur par
  `if s.failed(w, r, err, probe.ErrNotFound) { return }`, écrire
  (`writeAPI`) ; une action sans contenu finit par `finishAPIAction` (204).
  Aucune logique métier. Le serveur rend des **faits** (instants ISO en
  UTC, durées en secondes), jamais du texte formaté : « vu il y a 12 s » se
  calcule dans le navigateur.
- **Une lecture, une forme** pour l'API : les assembleurs vivent dans
  `server` et servent l'interface comme un jeton d'API (`probeListOf`, `containerListOf`,
  `probeResponseOf`, `containerResponseOf`, `gapsResponseOf`,
  `alertResponseOf`). Une liste se convertit par `httpx.ConvertAll(alerts,
  alertToJSON)`, jamais `null` ; `orEmpty` pour une liste déjà faite,
  `httpx.TimeOrNil` pour un instant zéro.
- Une route par lecture, une route par action : `GET /api/jobs/{id}`,
  `POST /api/jobs/{id}/actions/pause`, `DELETE /api/jobs/{id}`. Les chemins
  de l'API sont en anglais, comme le code ; les adresses des écrans restent en
  français (`/machines`, `/taches`), comme l'opérateur les lit.
- Une erreur de l'API est un seul mot : `{"error": "job.name_invalid"}`. Quand
  l'opérateur doit le lire, c'est une **clé du catalogue** et le front la
  traduit ; sinon un code court (`not_found`, `bad_json`, `internal`). Le front
  ne lit jamais un texte anglais du serveur.
- Toute écriture sous `/api/` (POST, PUT, PATCH, DELETE) passe la garde
  même-origine : `Content-Type: application/json` exigé, **corps vide
  compris** (le front envoie `{}` pour une action sans corps), et un
  `Sec-Fetch-Site` présent autre que `same-origin` ou `none` refusé ; un
  `Sec-Fetch-Site` absent ne suffit pas à refuser. Refus : `403 bad_origin`.
  C'est ce qui remplace le jeton anti-CSRF des formulaires, et ce qui vaut
  tant qu'il n'y a pas d'authentification.
- Toute requête sous `/api/` exige un `Host`
  reconnu : l'hôte de `public_url`, `localhost`, une IP littérale (v4 ou v6,
  avec ou sans port), l'hôte de `listen` ; derrière un mandataire de
  `trusted_proxies`, `X-Forwarded-Host` est jugé de même. Refus :
  `403 bad_host`, et une ligne de journal qui dit de régler `public_url`.
- CSP stricte inchangée : le front compilé n'a ni script ni style en ligne,
  un test le vérifie. Rien ne se charge depuis Internet.
- **Le direct** : `GET /api/events` en SSE, **une seule connexion par onglet**,
  ouverte par la coquille. L'événement ne porte qu'un **sujet** (`machines`,
  `jobs`) ; le front relit la ressource par l'API. Rien n'est rejoué : à la
  reconnexion le serveur dit `reconnected` et le front relit tout. Un
  composant qui change quelque chose de visible le publie sur
  `internal/kit/live`, jamais depuis un handler.
- **La chaîne de middlewares**, de l'extérieur vers l'intérieur : panique →
  identifiant de requête → journal → limite de corps (1 Mio). Une enveloppe
  du `ResponseWriter` **relaie `Flush` et `Unwrap`**, sans quoi les deux flux
  SSE mourraient en silence ; c'est testé. `X-Request-ID` est tiré par le
  serveur, jamais lu du client.

## Le front

`web/`, React + TypeScript strict + Vite, SCSS avec les jetons de la
direction artistique. Les mêmes règles qu'en Go, transposées :

- **Identifiants en anglais, commentaires en français**, courts, le pourquoi.
- Un composant par fichier, son `.scss` à côté, importé par lui. Les classes
  gardent les noms de la direction artistique (`card`, `pill`, `btn`).
- **Aucune chaîne visible en dur** : tout passe par `t("clé")` et les
  catalogues TOML servis par `/api/i18n/{code}` ; un test Go vérifie que
  chaque clé demandée existe dans les deux langues. **Et aucune clé sans
  lecteur** : le test inverse (`TestCatalog_EveryKeyHasAReader`) refuse une
  clé que ni le front, ni un composant, ni une commande ne nomme en entier,
  par une valeur d'une liste fermée ou par un préfixe composé
  (`` `job.snippet_${key}` ``). Une clé morte se retire des deux catalogues.
  Les chaînes sont des formats Go (`%s`, `%d`), lus par le serveur et par le
  front : un pourcentage s'écrit `%%`, un test refuse un `%` seul.
- Une page lit ses données par les hooks de `api/<ressource>.ts`
  (`useProbes()`, `useProbe(id)`, bâtis sur `useResource`, relus sur le
  signal de `useRefresh()`) et écrit par ses fonctions `async`
  (`saveProbe`, `deleteProbe`…). Aucun chemin `/api/` hors de `api/`, sauf
  le flux du direct dans `useLive`.
- **Un seul contrat d'API** : les types de `api/<ressource>.ts` décrivent ce
  que le serveur rend, et `api/contract.test.ts` relit les goldens Go
  (`internal/edge/server/testdata`) pour comparer leurs clés à chaque type, tsc
  vérifiant que la description a exactement les clés du type. Un champ
  renommé en Go casse le test du front ; un golden nouveau y prend son type,
  ou la raison pour laquelle le front ne le lit pas. Un type exporté est
  importé ailleurs ; une brique de son seul fichier ne s'exporte pas.
- Une page qui ne sert qu'au développement (`/systeme-visuel`) passe par
  `import.meta.env.DEV` et un import dynamique : elle n'entre pas dans le
  bundle de production.
- Pas de bibliothèque d'état ni de requêtes tant que `fetch` et quelques hooks
  suffisent. Toute dépendance nouvelle se décide en revue.
- `tsc --noEmit` et `vitest` en local et en CI (`make front-check`) ; la
  logique pure (durées, formats) a ses tests, les composants se vérifient
  dans le navigateur.
- Le parcours navigateur (`make e2e`, `web/e2e`) ouvre chaque route du
  routeur dans Chromium sans tête, clique chaque bouton, ouvre chaque menu
  déroulant et y choisit une option, mène chaque assistant au récapitulatif (un assistant d'un seul écran, jusqu'à son action finale, prête à écrire),
  contre le vrai serveur sur des données fictives (le test Go
  `TestE2EFixtureServer`). Zéro erreur de console, aucune lecture refusée.
  Un écran ou une fenêtre nouveau y entre sans rien écrire : le parcours
  lit le routeur. Une anomalie qu'on ne corrige pas tout de suite se déclare
  dans `web/e2e/support/known.ts`, avec sa raison.
  Le parcours attend un état, jamais un délai : un bouton ou un choix de menu
  se retrouve par son nom et son rang (pas par sa position, qui change tant
  que la page se charge), et la page est « posée » quand ses lectures sont
  revenues et que trois rendus de suite la trouvent sans lecture en vol
  (`web/e2e/support/actions.ts`). Les bornes sont dans `support/timeouts.ts`.
- Un composant flottant (liste, menu, infobulle) se pose dans la fenêtre
  modale ouverte qui contient son déclencheur : le `<dialog>` ouvert par
  `showModal()` rend le reste de la page inerte, une liste portée dans
  `<body>` y reste invisible.

## Les journaux

`log/slog`, JSON vers journald. Un champ `run_id` sur tout ce qui touche un
ordre, chez le serveur comme chez l'agent : le modèle nomme l'exécution un
run. Un marqueur interne pour distinguer les lignes de Kagu de celles des
scripts relus.

## Les tests

- `_test.go` à côté du code. `go test ./...` sans réseau.
- **Le nom d'un test est une phrase** : `TestEnqueue_SameMachine_RunsInOrder` —
  il dit ce qu'il prouve.
- **`gofmt`, `goimports`, `staticcheck` obligatoires**, en local et en CI : la
  machine tient le style, l'humain garde l'attention pour le sens.
- **Fixtures figées** : l'arbre des
  routes, les réponses JSON de l'API (`internal/edge/server/testdata/*.golden.json`,
  `go test ./internal/edge/server -update` pour les réécrire après vérification ; la comparaison est `goldentest.Compare`, qui déclare le drapeau `-update`),
  relues aussi par le front (`web/src/api/contract.test.ts`). Tout
  changement casse un test — c'est voulu.
- **Des données inventées** : le dépôt est miroité en public ; les jeux de
  test, `testdata/`, `web/e2e/` et `docs/` n'ont ni l'adresse, ni le domaine,
  ni le numéro de VM d'une vraie installation (plages de documentation ou
  `192.168.x`, numéros neutres). `TestR_NETMAPDEMO_NoRealInstallationInPublicFixtures`
  (`internal/edge/server/fixtures_private_test.go`) le tient, sans exception.
- **La vraie base** : un composant et ses consommateurs se testent sur une
  SQLite temporaire, ouverte par `storetest.Open(t)`
  (`internal/edge/store/storetest`, avec `EnrollMachine`,
  `EnrollMachineWithKey` quand le test signe comme l'agent, et
  `EnsureLocalMachine`) ; `server` et ses sous-paquets y ajoutent
  `servertest` (`NewNonce`, `SignedStreamRequest`, `OpenStream`, l'horloge figée `Now`).
  Un faux seulement pour ce qui est lent ou externe : Docker, un registre,
  un relais SMTP (`mail/smtptest`), un tiers sur Internet.
- **Les gardes de règle** lisent le source : `TestProductNameIsNotALiteral`, et le
  test des refus (`22-fonctionnement.md`, « Les refus »).
- **Un test instable se corrige par sa cause** : attendre un signal (un
  canal, une condition relue), fixer l'ordre de ce qui se croise. Jamais un
  `time.Sleep` de plus ni un délai allongé pour « laisser le temps ». Le
  test avance dès le signal ; la borne de l'attente est large (30 s) et ne
  sert qu'à ne pas bloquer la CI si le code est cassé. Une attente s'écrit `waittest.Until(t, what, condition)`,
  jamais une boucle `deadline` à la main.
- **Avec les actions, à venir** : `shellcheck`, un test qui vérifie que
  chaque action du catalogue a son `run.sh` et inversement, et
  l'idempotence : chaque `run.sh` rejoué **deux fois**, la seconde exécution
  sort `inchangé` et code `0`. À poser en CI le jour où le premier script
  entre ; d'ici là, rien ne le vérifie.

## La CI

Les étapes sont celles de la cible `ci` du `Makefile`, qui fait foi ;
`.github/workflows/ci.yml` les appelle, précédées du scan des secrets et de
Plumber. Aucune liste n'est recopiée ici : elle divergerait. `permissions: read` par défaut, délais,
`concurrency`. **Actions épinglées par SHA de commit**, et **Plumber** vérifie
la politique CI/CD (`.plumber.yaml`) à chaque exécution — bloquant, 100 points
exigés. `make ci` joue les mêmes commandes en local ; `make plumber`, pour
la même politique en local, est **à venir** : la cible n'existe pas encore,
Plumber ne tourne qu'en CI.

## Les commits

Convention *conventional commits*, courte :

```
feat(runner): reprise des actions préparées au démarrage
fix(enroll): le drop-in sshd est validé avant le reload
docs(cadrage): ports bruts rouverts au registre
ci: actions épinglées par SHA
```

- `type(portée): sujet` — types : `feat`, `fix`, `docs`, `ci`, `chore`,
  `refactor`, `test`. Sujet court, en français, sans point : il **décrit**
  ce que le commit change, comme les exemples ci-dessus. Pas de sujet qui
  enchaîne plusieurs changements : c'est le signe de deux commits.
- **Pas de corps**, pas de longue explication : les bons mots dans le sujet
  suffisent.
- **Un commit par fonctionnalité** — ni un par fichier, ni un par mot changé.
  Régulier, mais pas trop.
- Pas de trailer d'IA.

# Installer Kagu

Installer Kagu sur un VPS Debian derrière Traefik, ajouter des machines,
le tenir à jour, le sauvegarder. Ce que fait chaque pièce, et pourquoi :
[`docs/projet/22-fonctionnement.md`](projet/22-fonctionnement.md).

> **Ce qui a été vérifié, et où.** Le 10 octobre 2026, ce guide a été
> suivi tel quel sur deux VPS simulés : un système Ubuntu 24.04 minimal
> (debootstrap), amd64, sous **systemd 255** en PID 1, Docker 24. Ont tourné :
> les deux unités systemd, le redémarrage des VPS, **Traefik v3.5.3** en mode
> host puis en conteneur (`host.docker.internal`), `trusted_proxies`,
> l'authentification, les flux en direct, l'enrôlement, une sonde, une
> tâche, l'alerte d'un `docker kill`, le retrait d'une machine, la mise à
> jour, la sauvegarde avec le client `sqlite3` et la restauration.
> **Non testé ici** : Debian 13 lui-même, un certificat Let's Encrypt
> (ACME ; le certificat était auto-signé, ajouté au magasin des machines),
> une machine arm64 réelle.
>
> **Le compte dédié de l'agent (22 octobre 2026).** Les commandes de la
> préparation, de la ligne d'installation et du passage d'une machine en root
> sous son compte ont été rejouées une à une sur une Ubuntu 24.04 (créations de
> compte, propriétaires, modes, agent lancé sous le compte, sa connexion au
> serveur, puis les refus que donnent un groupe `docker` absent ou un dossier
> resté à root) ; l'unité passe `systemd-analyze verify`. **Non essayé** :
> le démarrage de l'unité elle-même sous `User=kagu-agent` (pas de systemd
> en PID 1 dans cet essai) et un déploiement Compose sous ce compte.

## Sommaire

1. [Prérequis](#prérequis)
2. [Télécharger](#télécharger)
3. [Compiler](#compiler)
4. [Installer le serveur](#installer-le-serveur)
5. [Configuration](#configuration)
6. [Traefik](#traefik)
7. [Authentification](#authentification)
8. [Envoi d'e-mails](#envoi-de-mails)
9. [Brancher un agent IA](#brancher-un-agent-ia)
10. [Ajouter une machine](#ajouter-une-machine)
11. [Déclarer un hôte Proxmox](#déclarer-un-hôte-proxmox)
12. [Mettre à jour](#mettre-à-jour) (dont [revenir en arrière automatiquement](#revenir-en-arrière-automatiquement), [migrer l'agent](#migrer-lagent-vers-le-retour-arrière-automatique) et [passer un agent en root sous son compte](#passer-un-agent-installé-en-root-sous-son-compte))
13. [Sauvegarder et restaurer](#sauvegarder-et-restaurer)
14. [Sauvegarder des VM Proxmox](#sauvegarder-des-vm-proxmox) (dont [restaurer une VM sans Kagu](#une-vm-proxmox-sans-kagu))
15. [Désinstaller](#désinstaller)
16. [Dépannage](#dépannage)

Les fichiers d'exemple sont dans [`docs/installation/`](installation/) :

| Fichier | Où il va |
| --- | --- |
| [`config.toml`](installation/config.toml) | `/etc/kagu/config.toml`, toutes les clés commentées |
| [`kagu.service`](installation/kagu.service) | `/etc/systemd/system/`, le serveur |
| [`kagu-agent.service`](installation/kagu-agent.service) | `/etc/systemd/system/` de chaque machine, la machine Kagu comprise : le lanceur stable, qui lance l'agent sous le compte `kagu-agent` |
| [`kagu-gate.socket`](installation/kagu-gate.socket) et [`kagu-gate@.service`](installation/kagu-gate@.service) | `/etc/systemd/system/`, la porte root : posées avec les droits qui passent par elle (`terminal.host`, `network.private`, `backup.produce`), jamais à la main |
| [`traefik-kagu.yml`](installation/traefik-kagu.yml) | Le dossier de configuration dynamique de Traefik |
| [`compose.traefik.yml`](installation/compose.traefik.yml) | Extrait Compose d'un Traefik en conteneur qui joint Kagu sur l'hôte |
| [`compose.mcp-maison.yml`](installation/compose.mcp-maison.yml) | `/srv/workspace/mcp-maison/compose.yml`, mcp-maison pour [brancher un agent IA](#brancher-un-agent-ia) |

## Prérequis

| Quoi | Version | Pour |
| --- | --- | --- |
| Linux | Visé : Debian 13, amd64 ou arm64. Vérifié : Ubuntu 24.04 amd64 | Le serveur et l'agent lisent `/proc` : Linux seulement |
| Go | 1.26.12 ou plus (ligne `toolchain` de `go.mod`) | Compiler, sur le poste de build seulement |
| Node.js | 20.19 ou plus (`web/package.json`) | Compiler l'interface, poste de build seulement |
| `make`, `git` | — | Compiler |
| Docker | API 1.41 ou plus (Docker 20.10+) | Facultatif : suivre les conteneurs d'une machine |
| Traefik | v3 | Facultatif mais conseillé : TLS devant Kagu |
| Un nom de domaine | — | Exigé pour ajouter une machine : un certificat reconnu (`join` ne parle qu'en `https://`) |
| NTP | — | Les horloges du serveur et des machines à moins de 5 min l'une de l'autre |

Le binaire est statique (`CGO_ENABLED=0`) : rien d'autre à installer sur le
serveur ni sur les machines.

## Télécharger

Les binaires Linux amd64 et arm64 sont dans les
[releases](https://github.com/ldesfontaine/kagu/releases) du dépôt. Une
version publiée ne change jamais ; elle porte `SHA256SUMS` (les sommes
SHA-256) et `SHA256SUMS.minisig` (leur signature).

**La `v0.0.1` actuelle n'est pas signée** : elle a été réécrite à la main
jusqu'ici. Elle ne se vérifie que par ses sommes :

```sh
base=https://github.com/ldesfontaine/kagu/releases/download/v0.0.1
curl -fLO "$base/kagu-linux-amd64" -fLO "$base/SHA256SUMS"
sha256sum -c --ignore-missing SHA256SUMS
mv kagu-linux-amd64 kagu && chmod +x kagu
./kagu version        # kagu v0.0.1 (<commit>)
```

La vérification par signature commence à la première version taguée par le
workflow `release` (voir
[`projet/12-methode.md`](projet/12-methode.md#le-jour-où-lucas-décide-dune-version)).
Pour une version signée, `vX.Y.Z` :

```sh
base=https://github.com/ldesfontaine/kagu/releases/download/vX.Y.Z
curl -fLO "$base/kagu-linux-amd64" -fLO "$base/SHA256SUMS" -fLO "$base/SHA256SUMS.minisig"
chmod +x kagu-linux-amd64
./kagu-linux-amd64 release verify kagu-linux-amd64
# ok vX.Y.Z kagu-linux-amd64 sha256:<somme>
mv kagu-linux-amd64 kagu
```

Sur une machine Kagu déjà installée, vérifiez avec le `kagu` en place (voir
« Mettre à jour à la main ») : lui seul connaît les clés que la machine a
retirées.

`release verify` cherche `SHA256SUMS` et `SHA256SUMS.minisig` à côté du
fichier (options `-sums` et `-sig` pour d'autres chemins), vérifie la
signature avec la clé de version que le binaire embarque, puis la somme du
fichier ; il refuse au moindre écart. Gardez le nom d'origine du fichier
pendant la vérification : la somme se cherche sous ce nom.

Sans faire confiance au binaire qu'on vient de télécharger, on vérifie avec
l'outil `minisign` et la clé publique des versions, puis avec la provenance
GitHub :

```sh
minisign -Vm SHA256SUMS -P <clé publique des versions>
sha256sum -c --ignore-missing SHA256SUMS
gh attestation verify kagu-linux-amd64 -R ldesfontaine/kagu
```

La clé publique des versions sera publiée ici le jour de la première version
signée.

## Compiler

Sur un poste avec Go et Node :

```sh
git clone https://github.com/ldesfontaine/kagu.git
cd kagu
make build                 # npm ci, compile l'interface, puis bin/kagu
./bin/kagu version    # kagu v0.0.1 (<commit>)
```

Un seul binaire sert de serveur (`serve`) et d'agent (`agent`). Pour une
machine arm64 (Raspberry Pi, Ampere…), la compilation croisée :

```sh
GOARCH=arm64 make build    # bin/kagu est alors un binaire arm64
mv bin/kagu bin/kagu-arm64
make build                 # refaire le binaire amd64
```

`GOARCH=arm64 make build` a été vérifié (ELF aarch64 statique) ; le binaire
n'a pas tourné sur une vraie machine arm64 ici.

Les sous-commandes :

| Commande | Rôle |
| --- | --- |
| `kagu setup [--rights observe\|manage\|root] [--no-docker] [--releases-url https://…]` | Installe Docker et restic s'ils manquent, le serveur et l'agent de cette machine, en root, voir [En une commande : setup](#en-une-commande--setup) ; `install.sh` le lance après avoir vérifié la version, voir [Par install.sh](#par-installsh) |
| `kagu upgrade [--to <version>] [--from <dossier>] [--status \| --resume]` | Monte le serveur de cette machine à une version signée, en root, voir [Le serveur : kagu upgrade](#le-serveur--kagu-upgrade) |
| `kagu serve -config <chemin>` | Le serveur web. `-config` vaut `/etc/kagu/config.toml` par défaut |
| `kagu agent [options]` | L'agent d'une machine, voir [Ajouter une machine](#ajouter-une-machine) |
| `kagu auth status\|disable -config <chemin>` | L'état de l'authentification, ou la couper (mot de passe perdu) : l'interface revient à sa première configuration |
| `kagu secrets forget -config <chemin>` | Clé de chiffrement perdue : repart d'une clé neuve et oublie les secrets qu'elle chiffrait, voir [Clé perdue](#clé-perdue) |
| `kagu secrets rotate -config <chemin>` | Change la clé de chiffrement et rescelle chaque secret avec la neuve, serveur arrêté, voir [Faire tourner les clés](#faire-tourner-les-clés) |
| `kagu secrets server-key -config <chemin>` | Imprime l'empreinte (`SHA256:…`) de la clé qui signe les ordres, serveur en marche ou non : c'est elle qu'on compare à ce que `agent trust` imprime sur une machine |
| `kagu secrets rotate-server-key -config <chemin>` | Tire une clé neuve pour signer les ordres ; la précédente reste valable le temps que root la pose sur chaque machine. Refusée tant qu'une machine a un agent plus ancien que le serveur, voir [Faire tourner les clés](#faire-tourner-les-clés) |
| `kagu secrets finish-server-key [-force] -config <chemin>` | Retire la clé précédente une fois chaque agent passé à la neuve |
| `kagu export [-config <chemin>] [-o <fichier>] [-propose]` | Écrit l'annuaire en YAML (sortie standard, ou le fichier en 0600), avec `-propose` y ajoute ce que les conteneurs non déclarés laissent deviner, voir [Exporter l'annuaire](#exporter-lannuaire) |
| `kagu apply [-config <chemin>] [-prune] [-yes] [-dry-run] <fichier>` | Applique un fichier YAML à l'annuaire, après avoir montré le plan et demandé confirmation, voir [Appliquer un fichier](#appliquer-un-fichier) |
| `kagu release verify <fichier>` | Vérifie qu'un fichier appartient à une version signée, voir [Télécharger](#télécharger) |
| `kagu release import <dossier> [-config <chemin>]` | Range une version vérifiée dans la bibliothèque du serveur, pour mettre à jour les agents depuis la fiche, voir [Mettre à jour les agents depuis Kagu](#mettre-à-jour-les-agents-depuis-kagu) |
| `kagu backup restore -key <clé.age> -state <dossier> <sauvegarde.tar.age>` | Restaure une sauvegarde chiffrée **de la base**, hors ligne, voir [Restaurer une sauvegarde chiffrée](#restaurer-une-sauvegarde-chiffrée). Une VM Proxmox se restaure sans cette commande, voir [Restaurer une VM sans Kagu](#une-vm-proxmox-sans-kagu) |
| `kagu version` | La version et le commit |

## Installer le serveur

### Par install.sh

Une version signée publie aussi `install.sh`, qui porte sa propre version
(`MIN_VERSION`) et les deux clés de version, la courante et la secours :

```sh
curl -fsSLO https://github.com/ldesfontaine/kagu/releases/download/vX.Y.Z/install.sh
sudo sh install.sh          # options de setup à la suite : --rights observe…
```

Dans l'ordre, avant d'écrire quoi que ce soit hors du verrou et d'un dossier
temporaire :

| Étape | Ce qui refuse |
| --- | --- |
| Reconnaît le système, avant toute écriture : `/etc/os-release` (Debian 12 ou 13, Ubuntu 22.04 ou 24.04, la liste de `setup`) et systemd (`/run/systemd/system`) | « système non pris en charge », avec le lien de cette page : installez à la main |
| Prend le verrou de `setup` et `join` (`/run/kagu-setup.lock`), sans attendre ; le rend juste avant de lancer `setup` | Un autre `install.sh`, `setup` ou `join` en cours : « une autre installation … tourne déjà » |
| Télécharge `SHA256SUMS` et `SHA256SUMS.minisig` depuis `KAGU_RELEASES/vX.Y.Z` | Le réseau, un 404 |
| Vérifie la signature **globale** : les sommes **et** le commentaire de confiance, qui porte la version. Par `minisign -V` s'il est installé, sinon par `openssl` (BLAKE2b-512 puis Ed25519) | Une signature d'une autre clé, l'ancien algorithme `Ed`, des sommes ou un commentaire changés |
| Compare la version du commentaire à `MIN_VERSION` | Une version signée plus ancienne servie à la place (« version plus ancienne que celle attendue ») |
| Télécharge chaque binaire listé, compare sa somme (`sha256sum` sans option) | Un binaire changé |
| Pose `/usr/local/bin/kagu`, garde les fichiers de la version dans `/var/lib/kagu-setup/release/`, lance `kagu setup --releases-url "$KAGU_RELEASES"` | — |

`KAGU_RELEASES` (défaut : les versions publiées sur GitHub,
`https://github.com/ldesfontaine/kagu/releases/download`) choisit l'adresse
des versions : un miroir ne change pas la confiance, la signature est
vérifiée par les clés du script. `setup` l'écrit dans `config.toml`
(`releases_url`) et fait importer la version gardée par `serve` dans la
bibliothèque (« Serveur démarré · version vX.Y.Z dans la bibliothèque »).

Sur Debian 12, `minisign` est un paquet ; Ubuntu 22.04 n'en a pas, le script
y vérifie par `openssl` (3.0). Le script téléchargé s'exécute en root : il
protège d'un binaire changé ou d'une version ancienne servis par un miroir,
pas d'un script changé à la source. Le chemin sans script reste
[Télécharger](#télécharger) puis `kagu setup`.

### En une commande : setup

Sur une Debian 12 ou 13, une Ubuntu 22.04 ou 24.04, en root, le binaire posé
en `/usr/local/bin/kagu` ([Télécharger](#télécharger)) :

```sh
install -m 0755 kagu /usr/local/bin/kagu
kagu setup                  # ou : kagu setup --rights observe|manage|root [--no-docker]
```

Trois questions au plus : le domaine de l'interface (Entrée : accès local seulement), puis ce que Kagu peut faire sur cette machine (sans
terminal, « Gérer ») ; sous « Gérer en root », avant le choix : qui entre dans
l'interface devient root sur cette machine. Puis, si Docker ou restic manque : « Docker n'est pas installé. L'installer ? [O/n] » (la question
nomme ce qui manque ; sans terminal, oui ; `--no-docker` vaut non). Sous « Observer », Docker ne
se pose jamais : la question ne porte que sur restic (« restic n'est pas installé.
L'installer ? [O/n] », défaut oui) ; un non laisse la page Sauvegardes dire « restic absent », sans alerte, et ne vaut que pour ce
passage. Un oui installe les deux, aux versions inscrites dans la version signée de Kagu,
jamais « la dernière ». Un non, Docker absent, pose « Observer » à la place de
« Gérer » ou « Gérer en root » : la ligne « Agent de cette machine » passe en
jaune et donne la ligne de root qui posera le jeu demandé, à lancer une fois
Docker installé ([Coller une ligne de Kagu en root](#coller-une-ligne-de-kagu-en-root)) ;
`setup` relancé sans `--no-docker` repose aussi la question, ou relancer `setup --rights manage`. Le dépôt de
Docker injoignable, la ligne nomme l'adresse : relancez `setup` quand elle
répond, ou avec `--no-docker`. `setup` crée ensuite les comptes `kagu` et
`kagu-agent`, `/etc/kagu/config.toml` (`listen = "127.0.0.1:8080"`),
`state_dir` en `0700`, l'unité du serveur, puis l'agent de cette machine,
enrôlé par sa socket locale, son jeu de droits et `backup.receive` (la
sauvegarde de la base) posés dans sa politique. Chaque étape se coche ; une
étape en échec dit pourquoi et quoi faire, et `setup` s'arrête là. Relancé,
il reprend sans rien refaire. Il finit par la ligne du tunnel SSH, l'adresse
à ouvrir et le code de première configuration :

```text
  Tunnel  ssh -L 8080:127.0.0.1:8080 root@<adresse>
  Ouvre   http://localhost:8080

Code de première configuration : 48219930
```

Le détail de chaque étape : [Fonctionnement](projet/22-fonctionnement.md),
« L'installation par setup » (d'où viennent Docker et restic, comment leur
source est vérifiée). **Un `/etc/docker/daemon.json` déjà là n'est jamais
réécrit** : s'il ne plafonne pas les journaux des conteneurs, la ligne « Docker
installé » passe en jaune et donne la ligne à y ajouter ; ajoutez-la, puis
redémarrez Docker vous-même. L'état de `setup` est dans
`/etc/kagu/setup.json` (root, `0600`, aucun secret).

#### Avec un domaine : `setup --domain`

```sh
kagu setup --domain kagu.example.org [--proxy managed|existing] [--sso <adresse>]
```

| Choix | Effet |
|---|---|
| `listen` | l'adresse de `docker0`, port 8080 (jamais une adresse publique) ; `trusted_proxies = ["172.31.255.2/32"]` ; `public_url = "https://<domaine>"` |
| Ports 80 et 443 libres | le proxy de Kagu est posé par l'agent de cette machine ; la route fixe `conf/proxy/routes/kagu.yml` vise `http://host.docker.internal:8080`, avec HSTS et COOP |
| Ports pris (ou `--proxy existing`) | rien n'est installé ; `setup` dit le compte qui tient le port, affiche la route à coller dans votre proxy et note `proxy = existing` dans `setup.json` |
| `--sso` | tire `/etc/kagu/forward.secret`, l'écrit aussi dans l'`.env` du proxy ; la route fixe porte le `forwardAuth` et l'en-tête du secret, et laisse passer `/agent/`, `/ping/`, `/statut`, `/releases/` (le binaire qu'`install.sh` télécharge, R-B1-12), et ce que charge la page de statut : `/assets/`, `/theme.js`, `/favicon.svg` |

**Limite du jour, mode `--sso` avec le proxy de Kagu** : la route fixe cite
le secret par `{{kagu:KAGU_FORWARD_SECRET}}`, que l'agent remplit depuis l'`.env`
du proxy, écrit après le premier déploiement, que l'agent refuse alors. Traefik lit ses fichiers dynamiques comme des gabarits Go et
**ne charge pas** un fichier de routes qui porte un `{{` (D5:112) : l'interface
ne s'ouvre pas. `setup --sso` sans `--proxy existing` est donc refusé avant tout
geste (`setup.sso_needs_proxy_env`) ; le refus s'enlève avec FIX-T0711-SSO-ORDRE. Jusque-là,
`--proxy existing` avec la route affichée et le secret collé à la main.

Le nom est vérifié **avant** toute demande de certificat (Let's Encrypt limite
les échecs de validation) ; puis les lignes « certificat » et « réponse »
attendent 120 s. Refusés : `--sso` ou `--proxy` sans domaine (le tunnel SSH ne
passe ni par un proxy ni par un SSO) ; un nom sous `sslip.io` ou `nip.io`.

### À la main

Sur le VPS, en root. Un Debian minimal n'a pas `sudo` : les commandes
« sous le compte du service » passent par `runuser`, toujours présent. La
machine Kagu reçoit **deux unités** : le serveur (`kagu.service`),
et son agent (`kagu-agent.service`), comme toute machine. Le serveur ne
lit rien de sa machine : sans son agent, elle ne se voit pas.

```sh
# Le binaire, le même pour le serveur et l'agent
install -m 0755 kagu /usr/local/bin/kagu

# Un compte système, sans shell. Il n'a besoin ni de root ni du groupe
# docker : c'est l'agent (son propre compte, plus bas) qui lit Docker.
useradd --system --home-dir /var/lib/kagu --shell /usr/sbin/nologin kagu
# Le compte de l'agent de cette machine, avant l'unité du serveur : elle porte
# son groupe (SupplementaryGroups) et ne démarre pas sans lui. La préparation
# de l'agent, plus bas, le recrée sans effet.
useradd --system --home-dir /var/lib/kagu-agent --shell /usr/sbin/nologin kagu-agent

# La configuration, lisible par le service seulement
install -d -m 0750 -o root -g kagu /etc/kagu
install -m 0640 -o root -g kagu docs/installation/config.toml /etc/kagu/config.toml
"${EDITOR:-nano}" /etc/kagu/config.toml   # public_url, listen, trusted_proxies

# Le service
install -m 0644 docs/installation/kagu.service /etc/systemd/system/kagu.service
systemctl daemon-reload
systemctl enable --now kagu
journalctl -u kagu -f
```

L'unité crée `/var/lib/kagu` en `0700` (`StateDirectory=`) et
`/run/kagu` en `0755` (`RuntimeDirectory=`), et lance `serve` sous
`kagu`, avec le groupe `kagu-agent` en plus : `serve` le donne à
`/run/kagu/agent.sock`, la socket de l'agent de cette machine
([Fonctionnement](projet/22-fonctionnement.md)). Une installation d'avant qui
n'a pas encore ce compte le crée (`useradd` ci-dessus), puis
`systemctl daemon-reload && systemctl restart kagu` ; sans lui, l'unité
ne démarre pas (`216/GROUP` au journal). Une installation d'avant mettait le compte dans le
groupe `docker` : `gpasswd -d kagu docker` le retire, et l'unité n'a
plus de `SupplementaryGroups=docker`.

Au démarrage, le journal dit `listening` avec l'adresse, le répertoire
d'état et la version. Tant qu'aucun compte n'existe, une ligne le rappelle
(`WARN`, « première configuration en attente ») : la page n'accepte rien
sans le code que `sudo kagu admin setup-code` tire. Créez le compte tout
de suite : [Authentification](#authentification). Tant que la
machine Kagu n'a jamais eu d'agent, une autre ligne dit qu'un jeton
d'enrôlement l'attend (`enrollment token waiting for the agent of this
machine`, le texte dans la langue de l'interface, **jamais le jeton**).

**L'agent de la machine Kagu, dès la première étape.** Le compte créé,
l'écran de première configuration montre la ligne qui l'installe, avec le
droit d'observer seul, et au-dessus d'elle **la préparation** : le compte
`kagu-agent`, son dossier et son binaire. Jouez les deux **sur cette
machine**, en root, puis installez l'unité de l'agent. La préparation prend le
binaire du serveur, `/usr/local/bin/kagu` (v0.0.1 : la version que
`kagu version` affiche) :

```sh
# La préparation (une fois) : le compte, son dossier, son binaire
useradd --system --home-dir /var/lib/kagu-agent --shell /usr/sbin/nologin kagu-agent
getent group docker >/dev/null && usermod -aG docker kagu-agent
install -d -m 0700 -o kagu-agent -g kagu-agent /var/lib/kagu-agent
runuser -u kagu-agent -- install -d -m 0700 /var/lib/kagu-agent/bin
runuser -u kagu-agent -- install -m 0755 /usr/local/bin/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1 && runuser -u kagu-agent -- ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
# Le lanceur stable que l'unité lance (à root, hors de bin/) : il ramène l'agent à la version précédente si une mise à jour ne tient pas
install -d -m 0755 -o root -g root /usr/local/lib/kagu-agent
install -m 0755 -o root -g root /usr/local/bin/kagu /usr/local/lib/kagu-agent/kagu-guard

# La ligne d'installation de l'écran ; « connected » au journal : Ctrl-C
printf '%s\n' 'kg_…' | sudo -u kagu-agent /var/lib/kagu-agent/bin/current agent -server https://kagu.example.org

install -m 0644 docs/installation/kagu-agent.service /etc/systemd/system/kagu-agent.service
systemctl daemon-reload
systemctl enable --now kagu-agent
```

Sans `sudo` (Debian minimal), la ligne d'installation devient
`… | runuser -u kagu-agent -- /var/lib/kagu-agent/bin/current agent -server https://…`.
Ces commandes sont détaillées, une à une, dans [Ajouter une
machine](#ajouter-une-machine) ; **le groupe `docker` équivaut à root**
([ce que cela donne](#le-groupe-docker-équivaut-à-root)).

**L'état de l'agent est hors du dossier du serveur**, sur cette machine comme
sur les autres : `/var/lib/kagu-agent`, à `kagu-agent` en `0700`,
alors que `/var/lib/kagu` appartient au compte `kagu`, qui n'a ainsi
aucune prise sur la clé et les droits de l'agent. À son démarrage, l'agent
vérifie que son état et les dossiers au-dessus appartiennent à root (ou à lui)
et que personne d'autre ne peut les modifier ; sinon il le dit au journal
(`state dir is not safe`) et ne garde que `observe` jusqu'à ce que ce soit
corrigé. Il se met à jour depuis sa fiche comme les autres machines ([Mettre à
jour les agents depuis Kagu](#mettre-à-jour-les-agents-depuis-kagu)).
Sur toutes les machines, la machine Kagu comprise, **il n'y a pas de
lien `/usr/local/bin/kagu` vers `bin/current`** : ce lien serait lancé par
root, et le compte de l'agent peut remplacer le binaire qu'il vise (une
escalade sur une machine sans Docker). Ici de plus,
`/usr/local/bin/kagu` est le binaire du serveur, que rien ne met à jour
seul. Pour lancer `kagu version` sur l'agent, sous son compte, jamais en
root : `runuser -u kagu-agent -- /var/lib/kagu-agent/bin/current version`.

L'agent présente l'empreinte de la machine : c'est celle du serveur, il
devient **la machine Kagu** (identifiant `local`). La ligne vaut 1 h ;
passée, ou pour une installation d'avant les agents (la machine Kagu y
garde son historique, sans agent : elle ne se voit plus), Machines → la
machine Kagu → **Ré-enrôler** en donne une. Sur une installation neuve
où le jeton a expiré, **Ajouter une machine**, jouée sur elle, fait de même.
Le détail : [Ajouter une machine](#ajouter-une-machine).

**Root plutôt qu'un compte dédié, pour le serveur ?** Possible : retirez
`User=` et `Group=`. Le compte dédié limite ce que le processus touche ; il ne
lit rien de la machine. Pour l'agent, voir [Garder l'agent en
root](#garder-lagent-en-root).

**Les commandes `auth` et `secrets` se lancent sous le compte du service** :

```sh
runuser -u kagu -- kagu auth status -config /etc/kagu/config.toml
```

Lancées en root, elles peuvent créer `kagu.db-wal` (ou `secret.key`) au
nom de root si le service est arrêté, et `serve` ne pourrait plus écrire dans
sa base. `export` et `apply` font exception : elles n'ouvrent pas la base,
elles parlent au serveur qui tourne par sa socket, et peuvent se lancer en
root (voir [Exporter l'annuaire](#exporter-lannuaire)). `admin` passe par la
même socket et se lance **en root seulement** (`sudo kagu admin …`,
voir [Accès perdu](#accès-perdu--sudo-kagu-admin)).

## Configuration

Fichier TOML, par défaut `/etc/kagu/config.toml`. Le fichier complet et
commenté : [`installation/config.toml`](installation/config.toml).

| Clé | Défaut | Rôle |
| --- | --- | --- |
| `listen` | `127.0.0.1:8080` | Adresse d'écoute, `hôte:port`, en HTTP. Le seul port de Kagu. Hors de la boucle locale, exige `public_url` en `https://` et `trusted_proxies` |
| `state_dir` | `/var/lib/kagu` | La base `kagu.db` (et `-wal`, `-shm`), réglages de l'interface compris, et le cache `lifecycle.json`. Créé en `0700` s'il manque ; ouvert au groupe ou aux autres, `serve` refuse de démarrer (`chmod 700 <state_dir>`) |
| `public_url` | vide | L'adresse publique, par exemple `https://kagu.example.org`. Voir ci-dessous |
| `trusted_proxies` | `[]` | Les mandataires dont les en-têtes `X-Forwarded-*` sont crus, en CIDR |
| `forward_secret_file` | vide | Mode `forward` : le fichier d'une ligne qui porte le secret partagé avec le mandataire (32 caractères au moins, illisible pour les autres comptes). Illisible, trop court ou trop ouvert, il arrête le démarrage. Voir [Derrière un SSO qui authentifie](#derrière-un-sso-qui-authentifie) |
| `forward_users` | vide | Mode `forward` : les identités admises, par exemple `["lucas"]` ; toute autre répond `403`. Vide : toute identité que le SSO transmet. Voir [Qui peut entrer](#qui-peut-entrer) |
| `log_level` | `info` | `debug`, `info`, `warn` ou `error`. En `debug`, une ligne par requête HTTP |
| `releases_url` | `https://github.com/ldesfontaine/kagu/releases/download` | L'adresse des versions, `https://` seulement : les lignes d'installation et de migration d'un agent y téléchargent son binaire (elles vérifient la somme, pas la signature) ; `kagu upgrade` y cherche la dernière version, voir [Le serveur : kagu upgrade](#le-serveur--kagu-upgrade). `setup` l'écrit avec celle d'`install.sh` |

Une clé inconnue est signalée au démarrage (`unknown key ["…"] ignored`)
puis ignorée ; une valeur invalide arrête le démarrage avec le nom du champ.
`docker_socket` et `ca_file` n'existent plus : le serveur ne lit plus rien de
sa machine, c'est son agent qui le fait (`-docker-socket`, `-ca-file`). Une
configuration d'avant les garde sans dommage, avec cet avertissement.
Le journal est en JSON sur stderr, donc dans `journalctl`.

### `public_url`

Elle sert à deux choses.

1. **Écrire les adresses** : la commande d'installation d'une machine, l'URL
   de ping d'une tâche. Vide, Kagu les déduit de la
   requête (et de `X-Forwarded-Host` / `-Proto` d'un mandataire de
   confiance). Si l'adresse paraît locale, la page du jeton et celle de la
   tâche posent une **note neutre** avec la ligne à écrire :
   la forme attendue en exemple (`public_url = "https://kagu.exemple.fr"`,
   non copiable : l'adresse publique réelle est à mettre dans
   `/etc/kagu/config.toml`), puis `sudo systemctl restart
   kagu.service`. Un essai local n'est pas une erreur. La note ne devient **rouge** que si la page est lue par une adresse
   publique alors que `public_url` est locale : la ligne, cette fois à
   copier, porte l'adresse de la page.
2. **Reconnaître le nom de l'interface.** Toute requête sur `/api/…` doit
   arriver avec un `Host` connu : l'hôte de
   `public_url`, `localhost`, une adresse IP, ou l'hôte de `listen`.
   Derrière un mandataire de confiance, `X-Forwarded-Host` est jugé aussi.
   Sinon : `403 {"error":"bad_host"}`, et le journal dit
   `request refused: unknown Host, set public_url to the address used to reach Kagu`.
   C'est la parade au *DNS rebinding*. Conséquence : **atteindre
   l'interface par un nom de domaine impose de déclarer ce nom dans
   `public_url`**. La page s'affiche, mais l'API refuse.

Un seul nom est reconnu. La page de statut, les pings et les agents ne sont
pas soumis à cette garde.

### `trusted_proxies`

Sans mandataire déclaré, Kagu voit l'adresse de Traefik pour chaque
requête. Ce que ça change :

- l'adresse enregistrée d'une machine est celle de Traefik ;
- la limitation de débit des pings, de l'enrôlement et des échecs
  d'authentification compte **tous les clients comme un seul**, et un
  attaquant peut bloquer l'opérateur ; en IPv6, une source compte pour son
  /64, pas pour son adresse complète ;
- sans `public_url`, les adresses construites ne connaissent pas le nom
  public.

Déclarez l'adresse d'où Traefik se connecte, **seule** : `127.0.0.1/32` en
mode host, son IP fixe en `/32` s'il est en conteneur. Jamais un
sous-réseau : chaque pair de la liste est cru sur parole, et un conteneur
voisin écrirait `X-Forwarded-For` lui-même. Un préfixe plus large qu'une
adresse fait un avertissement au démarrage. `X-Forwarded-For` se lit de la
droite : ce qu'un client écrit lui-même à gauche ne compte pas.

En mode host, `127.0.0.1/32` n'est pas « Traefik seul » : c'est l'adresse
que le noyau donne à **tout processus de la machine**, un autre service, une
application compromise, un conteneur en `network_mode: host`. Pour
`X-Forwarded-*`, un processus local choisit l'adresse que voient le journal
et les limiteurs. Pour l'identité du mode `forward`, ça ouvre tout : voir
[`forward_secret_file`](#derrière-un-sso-qui-authentifie).

## Traefik

Kagu écoute en HTTP ; Traefik termine TLS devant lui. Un seul routeur
suffit : interface, API, agents, pings et statut passent par le même
nom et le même port. Vérifié avec Traefik v3.5.3, en mode host et en
conteneur : interface, API, agent, pings, statut et flux en direct passent,
et Kagu voit la vraie adresse des clients. Un essai antérieur (avec
`-pin`, retiré depuis) est noté dans
[22-fonctionnement.md](projet/22-fonctionnement.md#vérifié-le-13-septembre-2026).

Kagu tourne sur l'hôte, pas dans un conteneur : les **labels Docker ne
s'appliquent pas** à lui. On le déclare dans la configuration dynamique de
Traefik (provider `file`) :
[`installation/traefik-kagu.yml`](installation/traefik-kagu.yml).

```yaml
http:
  routers:
    kagu:
      rule: "Host(`kagu.example.org`)"
      entryPoints: ["websecure"]
      service: kagu
      tls:
        certResolver: letsencrypt
  services:
    kagu:
      loadBalancer:
        servers:
          - url: "http://host.docker.internal:8080"   # ou http://127.0.0.1:8080 en mode host
        passHostHeader: true
```

### Comment Traefik joint Kagu

| Cas | `listen` | URL du service Traefik | `trusted_proxies` |
| --- | --- | --- | --- |
| Traefik en mode host (`network_mode: host`, ou paquet sur l'hôte) | `127.0.0.1:8080` | `http://127.0.0.1:8080` | `["127.0.0.1/32", "::1/128"]` : cette adresse couvre tous les processus de la machine, pas Traefik seul. Sans mode `forward`, ça suffit ; avec, ajoutez `forward_secret_file` |
| Traefik en conteneur, réseau créé par Compose, IP fixe | `172.17.0.1:8080` | `http://host.docker.internal:8080` | cette IP seule, par exemple `["172.31.0.2/32"]` |
| Traefik en conteneur, réseau `bridge` par défaut | À éviter : l'IP du conteneur change au redémarrage, et seul un sous-réseau la couvrirait | | |

Pour un Traefik en conteneur ([extrait Compose](installation/compose.traefik.yml)) :

- `extra_hosts: ["host.docker.internal:host-gateway"]` fait pointer
  `host.docker.internal` sur l'IP du pont `docker0`, 172.17.0.1 par défaut,
  quel que soit le réseau du conteneur. Vérifié ici : un conteneur sur un
  réseau `172.18.0.0/16` joint `serve` à `172.17.0.1` par ce nom.
- `listen` doit viser cette IP : `127.0.0.1` n'est pas joignable depuis un
  conteneur. Vérifiez la vôtre avec
  `docker network inspect bridge --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}'`.
- Kagu voit Traefik arriver depuis l'IP de **son** réseau. L'extrait
  la fixe (`ipv4_address: 172.31.0.2` sur un réseau `172.31.0.0/24`) :
  c'est cette adresse seule qui va dans `trusted_proxies`, en `/32`.
  Vérifiez-la avec `docker inspect <conteneur>`.
- `docker0` doit exister quand `serve` démarre : l'unité démarre après
  `docker.service` et redémarre en cas d'échec.
- Écouter sur `172.17.0.1` rend Kagu joignable par **tous** les
  conteneurs de la machine, pas seulement Traefik : l'un d'eux pourrait
  créer le compte avant vous. Faites la [première
  configuration](#authentification) dès le démarrage. Le port n'est pas
  publié sur l'interface publique du VPS, mais un pare-feu qui n'accepte que
  22, 80 et 443 en entrée reste une bonne idée.

### Les flux en direct

`/agent/stream`, `/api/events`, `/api/containers/{id}/logs/stream`,
`/statut/<page>/api/events` sont des flux SSE : une réponse qui dure des
heures. Traefik les laisse passer par défaut. **N'ajoutez pas** de
middleware `buffering` sur ce routeur ; `compress`, s'il est là, ne doit
pas toucher `text/event-stream`. Les délais de Traefik (`readTimeout`,
`idleTimeout`) ne coupent pas un flux : c'est la réponse qui dure, pas la
requête. Le `readTimeout` coupe en revanche un **envoi** long, voir ci-dessous.

### Les envois d'archives

Un hôte Proxmox qui produit ses sauvegardes ([Sauvegarder des VM
Proxmox](#sauvegarder-des-vm-proxmox)) envoie chaque archive chiffrée à
Kagu par **une seule requête** `PUT /agent/parcels/<colis>/<nom>`, dont le
corps est l'archive entière : elle dure le temps de l'envoi, des minutes pour
une petite VM, bien plus pour une grosse. Sur l'entrée de Traefik qui sert
Kagu, `respondingTimeouts.readTimeout` vaut **60 s** par défaut en v3 : une
requête dont le corps n'est pas arrivé en entier à ce moment est coupée. Sans
réglage, l'envoi échoue, l'agent le recommence deux fois, puis l'ordre
`backup.produce` finit **`upload_failed`** (la ligne `upload:` de ses lignes
de sortie dit ce que l'agent a vu).

Ce délai est un réglage de l'**entrée**, donc de la configuration **statique**
de Traefik : il ne se pose pas dans
[`traefik-kagu.yml`](installation/traefik-kagu.yml) (configuration
dynamique), qui le rappelle en commentaire. Dans le fichier statique :

```yaml
entryPoints:
  websecure:
    address: ":443"
    transport:
      respondingTimeouts:
        readTimeout: 1h
```

ou, en ligne de commande (c'est l'[extrait Compose](installation/compose.traefik.yml)) :
`--entrypoints.websecure.transport.respondingTimeouts.readTimeout=1h`. Une
heure suffit : l'agent abandonne une production qui dépasse 55 minutes, envoi
compris. Le réglage vaut pour toute l'entrée, donc pour les autres services
qu'elle sert ; Kagu, lui, n'a pas de délai de lecture et borne un envoi à
la durée d'un colis. **Ce réglage n'a pas été rejoué ici** (le banc de ce guide
n'a pas lancé de production de VM) : vérifiez qu'une première sauvegarde passe
avant de compter dessus.

### Une authentification Basic au niveau de Traefik

Kagu a sa propre authentification ([plus bas](#authentification)) :
préférez-la. Si vous mettez malgré tout un middleware `basicAuth` devant,
**pas sur ces chemins**, qui ont leur propre preuve ou sont publics :

| Chemin | Qui l'appelle | Sa preuve |
| --- | --- | --- |
| `/agent/…` | L'agent de chaque machine | Sa clé Ed25519 |
| `/ping/…` | Vos tâches planifiées | Le jeton dans l'URL |
| `/releases/…` | `install.sh` d'une machine qui s'ajoute (R-B1-12) | La signature, vérifiée par `install.sh` |
| `/statut`, `/statut/…` | Le public : chaque page de statut vit sous ce préfixe, à `/statut/<adresse>` | Aucune, par conception |

Routez le **préfixe** `/statut` entier vers Kagu, pas une page : chaque
page de statut a son adresse dessous (`/statut/client-a`, `/statut/docs`…),
créée dans l'interface sans toucher à Traefik. `/statut` seul mène à la page
s'il n'y en a qu'une, sinon répond 404 : une page ne dit jamais qu'une autre
existe. Une page de statut charge aussi `/assets/…`, `/theme.js` et
`/favicon.svg` : ils doivent rester joignables pour qu'un visiteur la voie. Le
Basic de Traefik occupe l'en-tête `Authorization` : un jeton d'API
(`Authorization: Bearer`) ne passerait plus.

## Authentification

**Premier démarrage : ouvrez l'adresse, créez le compte.** Une installation
neuve n'a pas de compte, et ne sert rien d'autre que l'écran de première
configuration : l'interface, l'API, le direct et les journaux
répondent `401` (`auth.setup_required`) tant que le compte n'existe pas. La
page de statut, les pings et les agents gardent leur propre accès ; un jeton
d'API lit l'API sans identifiants (voir [Brancher un agent IA](#brancher-un-agent-ia)). Deux modes : un compte, identifiant et mot de passe,
avec une page de connexion (connexion native, ci-dessous), ou
[un SSO qui authentifie](#derrière-un-sso-qui-authentifie) (Authelia). Le
compte créé, le navigateur est connecté et l'interface s'ouvre.

**La première configuration exige un code.** Tirez-le sur la machine
Kagu, en root (la commande parle au serveur par la socket de `state_dir` ;
le serveur doit tourner) :

```sh
sudo kagu admin setup-code -config /etc/kagu/config.toml
# Code de première configuration : 12345678
```

Huit chiffres, **trente minutes**, **un seul usage**, **cinq essais faux** au
total : au cinquième, le code est brûlé, le bon compris ; un nouveau code
remplace l'ancien. Il tient après un redémarrage de `serve`, jusqu'à son
échéance. Saisissez-le sur la page de première configuration, avec le compte.
Le compte créé, plus rien ne ramène à la première configuration. Créez le
compte avant de publier le routeur Traefik, par un tunnel SSH vers l'adresse
de `listen` :
```sh
ssh -L 8080:127.0.0.1:8080 root@vps.example.org
# puis, sur votre poste : http://localhost:8080
```

En HTTP clair, Kagu n'ouvre de session que sur la boucle locale (ce tunnel) ;
ailleurs, il refuse (`auth.https_required`) : passez par HTTPS.

**Ou par l'API**, depuis la machine, tant qu'aucun compte n'existe :

```sh
curl -X POST -H 'Content-Type: application/json' \
  -d '{"setup_code":"12345678","username":"admin","password":"une phrase de 12 caractères ou plus"}' \
  http://127.0.0.1:8080/api/auth/setup
```

| Règle | Valeur |
| --- | --- |
| Connexion | La page de connexion : nom, mot de passe. Elle ouvre une session ; le mot de passe ne voyage qu'à ce moment-là |
| Session | Cookie `__Host-kagu_session` (`Secure`, `HttpOnly`, `SameSite=Strict`) sur HTTPS ; `kagu_session_local` sur le tunnel SSH (`http://localhost:8080`). Elle meurt après **2 h** sans requête, **12 h** au plus, à la déconnexion |
| Identifiant | 1 à 64 caractères, sans `:` |
| Mot de passe | 12 caractères au moins, 72 octets au plus ; haché en bcrypt |
| Échecs | 10 d'un coup, puis un toutes les 6 s par adresse (en IPv6, par /64), `429` au-delà. La vérification lente fait la queue derrière neuf autres au plus : file pleine, `429` aussitôt |
| Effet | Immédiat, sans redémarrage. Créer le compte révoque tous les jetons d'API : une installation neuve n'en a aucun (sauf une base reprise d'ailleurs), recréez ceux qui servent |

Ce qui reste ouvert : la liste du [tableau ci-dessus](#une-authentification-basic-au-niveau-de-traefik).
Le reste — `/api/…`, le direct, les journaux — demande une session, ou un
jeton d'API pour les lectures qu'il ouvre ; `curl -u` ne sert plus à rien,
un script lit l'API par un jeton.

**Sessions** : Paramètres → Accès liste les sessions ouvertes (navigateur,
adresse, vue il y a), en ferme une, « Fermer les autres », « Se
déconnecter ». Changer le mot de passe ferme toutes les autres sessions.

**Mise à jour d'une installation en HTTP Basic** : le mode devient
`native`, même identifiant, même mot de passe. Le navigateur affiche la page
de connexion : retapez le même mot de passe. Les jetons d'API ne changent pas.

### Accès perdu : `sudo kagu admin`

Mot de passe perdu, SSO en panne, passage d'un compte au SSO : tout se fait
sur la machine Kagu, **en root**, serveur en marche. La commande parle à
`serve` par la socket `state_dir/control.sock` ; `serve` juge l'uid du pair
(voir [Exporter l'annuaire](#exporter-lannuaire) pour la socket). L'interface
n'a plus de bouton « Désactiver », et rien ne ramène à la première
configuration.

| Geste | Effet |
| --- | --- |
| `sudo kagu admin setup-code` | Tire le code de première configuration (ci-dessus). Refusé une fois le compte créé |
| `sudo kagu admin reset-password` | Demande le nouveau mot de passe deux fois, sur le terminal, sans écho (jamais sur l'entrée standard). Ferme **toutes** les sessions ; les jetons d'API restent. Refusé en mode `forward` (pas de mot de passe) et sans compte |
| `sudo kagu admin auth-mode native -username <nom>` | Passe à la connexion par compte (mot de passe demandé deux fois). Ferme toutes les sessions |
| `sudo kagu admin auth-mode forward [-header Remote-User]` | Passe derrière le SSO, ou change l'en-tête. Ferme toutes les sessions |
| `sudo kagu admin sessions close-all` | Ferme toutes les sessions |
| `sudo kagu admin tokens revoke-all` | Révoque tous les jetons d'API |

Chaque geste accepte `-config /etc/kagu/config.toml`. Serveur arrêté :
« le serveur ne tourne pas ». Un autre compte que root : « Réservé à root »,
avant toute saisie ; le serveur refuse de toute façon (`403`) tout pair
dont l'uid n'est pas 0. `serve` suit à la requête suivante, sans
redémarrer. Au journal d'audit, sous `uid:0` : tous les gestes sauf
`sessions close-all`, qui n'écrit qu'un `WARN` au journal de `serve`.

La contrepartie : qui perd root sur la machine Kagu n'a plus de secours, et
`auth-mode forward` ne vérifie pas que le SSO pose l'en-tête. S'il ne le pose
pas, l'interface refuse tout le monde ; `auth-mode native` rend un compte.
`kagu auth status` (sous le compte du service) dit le mode en cours.

### Derrière un SSO qui authentifie

Quand un SSO garde déjà l'accès (Authelia en `forwardAuth` de Traefik), le
mode `forward` lui délègue tout : comptes, second facteur, déconnexion.
Kagu laisse passer une requête seulement si elle vient d'une adresse
de `trusted_proxies` **et** porte l'en-tête d'identité non vide
(`Remote-User` par défaut). Tout le reste répond `401`, sans fenêtre Basic :
pas de double connexion.

Une adresse ne prouve pas que la requête vient du mandataire. Un conteneur
voisin sur un réseau Docker, avec Traefik en conteneur et son IP en `/32`,
n'a rien. Mais avec Traefik en mode host, `trusted_proxies` vaut `127.0.0.1/32`,
l'adresse de **tous les processus de la machine** : l'un d'eux qui joint
`127.0.0.1:8080` en direct écrit `Remote-User: x` et devient l'opérateur.
Le secret partagé ferme ces cas, et il est exigé dans tous.

| Prérequis | Pourquoi |
| --- | --- |
| **Un secret partagé** (`forward_secret_file`), que le mandataire pose dans l'en-tête `X-Kagu-Proxy-Secret` | Il prouve que la requête est passée par le mandataire. **Obligatoire** en mode `forward` : Kagu refuse d'activer le mode `forward`, par l'interface comme par `kagu admin auth-mode forward` (`auth.forward_secret_required`). Sans lui, tout processus local est l'opérateur |
| `trusted_proxies` = l'adresse du mandataire **seul**, en `/32` (par exemple `["172.31.0.2/32"]`), pas le sous-réseau | Tout pair de cette liste est cru sur parole : avec un `/24`, un voisin du réseau écrirait l'en-tête lui-même |
| Le mandataire **écrase** l'en-tête envoyé par le client | Sinon un visiteur envoie `Remote-User: admin`. Traefik `forwardAuth` avec `authResponseHeaders: ["Remote-User"]` remplace la valeur du client par celle d'Authelia |
| Deux Traefik en chaîne : `trusted_proxies` vise celui qui joint Kagu, l'en-tête est nettoyé par celui qui appelle Authelia | Le second ne doit être joignable que par le premier : sinon on le contourne, en-tête forgé compris |
| Choisir « SSO en amont » sur l'écran de première configuration, ouvert **à travers** le mandataire | Garde-fou : Kagu refuse l'activation (`auth.forward_header_missing`) si la requête ne porte pas déjà l'en-tête, et le secret s'il est configuré, depuis un pair de confiance. On ne peut pas s'enfermer dehors. Derrière Authelia, l'écran lui-même est déjà gardé : pas de course au premier venu |

**Le secret** : créez-le avant d'activer, lisible par le compte du service
et pas par les autres, puis déclarez-le.

```sh
openssl rand -hex 32 > /etc/kagu/forward.secret
chown root:kagu /etc/kagu/forward.secret
chmod 0640 /etc/kagu/forward.secret
# config.toml : forward_secret_file = "/etc/kagu/forward.secret"
systemctl restart kagu
```

Au démarrage, un fichier illisible, de moins de 32 caractères, de plus d'une
ligne ou lisible par les autres comptes (`mode & 0007`) arrête `serve`. Le
secret n'est jamais journalisé. Le contenu du fichier va aussi dans la
configuration de Traefik (ci-dessous) : ce fichier-là doit être aussi peu
lisible. Une requête qui ne porte pas exactement une fois le secret répond
`401`, et l'en-tête est retiré avant les gestionnaires. Changer le secret :
écrire le nouveau dans les deux fichiers, puis redémarrer `serve`.

Les middlewares Traefik : Authelia authentifie, puis le second pose le
secret. `customRequestHeaders` **remplace** la valeur que le client enverrait,
il ne s'ajoute pas. Ajoutez les deux au routeur `kagu` de
[`traefik-kagu.yml`](installation/traefik-kagu.yml) (pas un second
routeur du même nom), **`authelia` d'abord** : `forwardAuth` transmet à
Authelia les en-têtes de la requête, et dans l'autre ordre le secret partirait
avec. Middleware Authelia déclaré par des labels Docker : `authelia@docker`.
Les chemins qui ont leur propre preuve ou sont publics (le tableau
[plus haut](#une-authentification-basic-au-niveau-de-traefik)) ne doivent pas
être gardés par Authelia : une règle `policy: bypass` dans son
`access_control`, sinon les agents, les pings et la page de statut sont
renvoyés vers sa page de connexion.

```yaml
http:
  middlewares:
    authelia:
      forwardAuth:
        address: "http://authelia:9091/api/authz/forward-auth"
        authResponseHeaders: ["Remote-User", "Remote-Groups", "Remote-Email", "Remote-Name"]
    kagu-proxy-secret:
      headers:
        customRequestHeaders:
          X-Kagu-Proxy-Secret: "<le contenu de /etc/kagu/forward.secret>"
  routers:
    kagu:
      # … rule, entryPoints, service, tls comme dans traefik-kagu.yml
      middlewares: ["authelia", "kagu-proxy-secret"]
```

**Activer** : ouvrez Kagu par son nom public, connectez-vous à
Authelia, puis, sur l'écran de première configuration, Mode « SSO en amont
(Authelia, Authentik…) ». Une installation qui a déjà un compte y passe
sur la machine, en root : `sudo kagu admin auth-mode forward` (voir
[Accès perdu](#accès-perdu--sudo-kagu-admin)), sans le garde-fou de
l'en-tête que l'écran applique. Le corps de l'API est
`{"mode":"forward","header":"Remote-User"}` sur
`POST /api/auth/setup`. Comme pour un compte, activer révoque tous les
jetons d'API.

**Installation déjà en `forward` sans secret** : Kagu ne coupe pas
l'accès, mais écrit un `WARN` à chaque démarrage et la page Paramètres →
Accès affiche un avertissement tant que le secret manque. Posez le secret, redémarrez : l'avertissement
disparaît.

#### Qui peut entrer

Le SSO dit qui est l'utilisateur ; `forward_users` dit lesquels Kagu
admet, une seconde serrure derrière les règles d'Authelia :

```toml
# /etc/kagu/config.toml
forward_users = ["lucas"]
```

```sh
systemctl restart kagu   # la liste est relue au démarrage seulement
```

| Cas | Réponse |
| --- | --- |
| Liste absente ou vide | Toute identité transmise par le SSO entre, comme avant |
| Identité dans la liste | Entre |
| Identité hors liste | `403` (page : une ligne qui nomme l'identité reçue ; API : `auth.forward_forbidden`) et un `WARN` `identity not in forward_users` dans le journal |
| Pair hors `trusted_proxies`, secret faux, en-tête absent ou en double | `401`, comme avant : la liste ne remplace aucun de ces contrôles, et ces refus ne disent rien d'elle |

La comparaison est **exacte, majuscules comprises** (`Lucas` n'est pas
`lucas`) : Authelia transmet l'identifiant tel qu'il le déclare. Une faute
de casse dans la liste ferme la porte, et le `WARN` dit l'identité reçue, qui
est le remède. Les espaces en bord de l'en-tête sont retirés avant la
comparaison. Une liste fausse (entrée vide, espace en bord, doublon, plus
de 64 entrées ou de 64 caractères) arrête le démarrage avec la ligne en
cause. Activer le mode `forward` depuis une identité hors liste est refusé
(`auth.forward_user_not_listed`) : on ne s'enferme pas en activant.
`kagu auth status` affiche la liste que la commande lit.

**Enfermé dehors par la liste** (une liste posée après l'activation, sans
votre identité ou avec une faute de casse) : la sortie est la même que
l'entrée. La page `403` et le `WARN` disent l'identité reçue ; corrigez
`forward_users` dans `/etc/kagu/config.toml` (ou videz-la), puis
`systemctl restart kagu`. Ou, sans redémarrer, revenez à un compte :
`sudo kagu admin auth-mode native -username <nom>`.

La contrepartie : retirer quelqu'un de la liste ne révoque pas les jetons
d'API qu'il a tirés (Agents IA → Jetons), et les groupes d'Authelia
(`Remote-Groups`) ne sont pas lus.

**Vérifier** que le contournement est fermé :

```sh
# depuis la machine Kagu, en direct, en-tête d'identité forgé : refusé
curl -s -o /dev/null -w '%{http_code}\n' -H 'Remote-User: admin' http://127.0.0.1:8080/api/machines
# 401
# de même avec un faux secret
curl -s -o /dev/null -w '%{http_code}\n' -H 'Remote-User: admin' -H 'X-Kagu-Proxy-Secret: faux' http://127.0.0.1:8080/api/machines
# 401
# depuis un autre conteneur du même réseau, en-tête forgé : refusé
docker run --rm --network <réseau> curlimages/curl -s -o /dev/null -w '%{http_code}\n' \
  -H 'Remote-User: admin' http://172.31.0.1:8080/api/machines
# 401
# par le nom public, sans session Authelia, en-tête forgé : redirigé vers Authelia, jamais 200
curl -s -o /dev/null -w '%{http_code}\n' -H 'Remote-User: admin' https://kagu.example.org/api/machines
```

Avec `forward_users`, une identité hors liste est refusée en `403`, une
identité listée passe. Depuis la machine Kagu, avec le secret (adaptez
l'adresse et le secret) :

```sh
curl -s -o /dev/null -w '%{http_code}\n' -H 'Remote-User: intrus' \
  -H "X-Kagu-Proxy-Secret: $(cat /etc/kagu/forward.secret)" http://127.0.0.1:8080/api/machines
# 403
curl -s -o /dev/null -w '%{http_code}\n' -H 'Remote-User: lucas' \
  -H "X-Kagu-Proxy-Secret: $(cat /etc/kagu/forward.secret)" http://127.0.0.1:8080/api/machines
# 200
```

**SSO ou mandataire en panne ou mal réglé** : revenez à un compte, sur la
machine, en root ([Accès perdu](#accès-perdu--sudo-kagu-admin)).

```sh
sudo kagu admin auth-mode native -username <nom> -config /etc/kagu/config.toml
runuser -u kagu -- kagu auth status -config /etc/kagu/config.toml
```

La contrepartie : tout repose sur `trusted_proxies` juste, sur un
mandataire qui nettoie l'en-tête, et sur un secret qui reste secret. Un
mandataire qui laisse passer l'en-tête, ou un `trusted_proxies` trop large,
et n'importe qui devient l'opérateur. Le secret protège de ce qui joint le
port sans passer par le mandataire ; il ne protège pas d'un compte qui lit
le fichier du secret ou la configuration de Traefik.

## Envoi d'e-mails

Le canal d'alerte e-mail passe par **un relais SMTP que vous fournissez**.
Kagu n'est pas un serveur de courrier : il ne signe rien en DKIM, ne
publie aucun SPF et ne gère aucune réputation d'envoi. Qu'un message arrive
en boîte de réception plutôt qu'en indésirables dépend du relais et du
domaine de l'expéditeur, pas de Kagu.

**Paramètres → E-mails** : serveur, port, chiffrement, identifiant,
mot de passe, adresse d'expéditeur, puis « Envoyer un e-mail de test » vers
une adresse saisie. Ensuite **Paramètres → Notifications → Canaux → Ajouter un canal**, format
« E-mail », jusqu'à 10 destinataires.

| Chiffrement | Port | Quand |
| --- | --- | --- |
| `starttls` (défaut) | 587 | Le cas courant. Un relais qui ne propose pas STARTTLS est refusé, jamais contourné en clair |
| `tls` | 465 | Le relais attend TLS dès la connexion |
| `none` | 25 ou autre | Seulement un relais sur la boucle locale ou un réseau privé (Postfix local, relais du LAN). L'adresse jointe est vérifiée à chaque envoi |

| Relais | Serveur | Port, chiffrement | Identifiant | Mot de passe | Expéditeur |
| --- | --- | --- | --- | --- | --- |
| Gmail, Google Workspace | `smtp.gmail.com` | 587, `starttls` | l'adresse Gmail | un **mot de passe d'application** (compte Google → Sécurité → validation en deux étapes → mots de passe des applications) ; le mot de passe du compte est refusé | l'adresse Gmail elle-même |
| Brevo | `smtp-relay.brevo.com` | 587, `starttls` | l'identifiant SMTP affiché dans Brevo → SMTP & API | la clé SMTP générée au même endroit | une adresse d'un domaine ou d'un expéditeur validé dans Brevo |
| Le relais de l'hébergeur | celui qu'il indique | celui qu'il indique | souvent la boîte du domaine | celui de la boîte | une adresse de la boîte |
| Postfix sur la machine | `127.0.0.1` | 25, `none` | vide | vide | une adresse du domaine que Postfix relaie |

Les quotas d'envoi sont ceux du relais : Gmail limite le nombre de messages
par jour, Brevo selon l'offre. Un refus du relais se lit dans l'historique
des envois de l'alerte : « le relais refuse l'identifiant ou le mot de passe »
(code SMTP 535 en général), « le relais refuse le message ou un
destinataire », « chiffrement refusé avec le relais ».

Le relais vit dans la base, **mot de passe compris, chiffré** avec les
autres secrets saisis dans l'interface (voir
[Sauvegarder et restaurer](#sauvegarder-et-restaurer)) : `kagu.db` est
sous `state_dir`, en `0700` ; l'interface et l'API ne le réaffichent jamais.

## Brancher un agent IA

Kagu sert aussi le MCP sur `/mcp`, avec un jeton de cette page seulement
(`Authorization: Bearer`, ni OAuth ni inscription de client) ; il n'y offre
aucun outil tant qu'ils ne sont pas générés. Pour l'instant, **mcp-maison**, un
serveur MCP à part,
tourne sur la machine Kagu dans Docker (réseau `bridge`, pas
celui de l'hôte), lit l'API avec un **jeton d'API
en lecture**, et sert ses outils à Claude (claude.ai, Claude Code) ou à tout
client MCP. Chaque personne s'y connecte par l'IdP OIDC de l'opérateur
(Authelia, Authentik, Keycloak, GitLab). Kagu marche sans lui.

| Il faut | Pourquoi |
| --- | --- |
| Docker Compose 2.24 ou plus sur la machine Kagu | mcp-maison est une image épinglée |
| Un IdP OIDC | La seule identité que mcp-maison accepte en production |
| Un nom, `mcp.example.org`, routé par Traefik vers mcp-maison | claude.ai le joint en HTTPS |
| Le port 3000 libre sur la machine | mcp-maison y est publié (`MCP_HOST`), à côté de Kagu |

**1. Le jeton.** **Agents IA** → **Jetons** → nom « mcp-maison », échéance →
**Créer**. Trois lignes s'affichent une fois : `MCP_HOST`, `KAGU_URL`
(tirés de `listen` : mcp-maison joint Kagu en direct, jamais par Traefik
ni le SSO, qui arrêterait le jeton) et `KAGU_TOKEN`.

Le jeton ne sert qu'à **mcp-maison** : un autre client (Claude Code sur votre
poste, un script) a le sien. Il vit dans le `.env` de mcp-maison, sur la
machine Kagu, lisible par root seul (`0600`). Pour le faire tourner :
créez-en un neuf, remplacez la ligne `KAGU_TOKEN`, `docker compose up -d`,
révoquez l'ancien.

mcp-maison est dans un conteneur : il joint Kagu par l'IP du pont
`docker0` (`host-gateway`), pas par `127.0.0.1`. **`listen` doit donc viser
cette IP** (`172.17.0.1:8080` par défaut). La page tire `KAGU_URL` de
`listen` : si elle affiche encore `127.0.0.1`, `listen` n'a pas été changé.
Changez-le (`config.toml`, puis `systemctl restart kagu`) et recréez le
jeton ; ne corrigez pas la ligne à la main. Le prix : Kagu
n'écoute plus sur la boucle locale seule, mais sur le pont, que joignent les
conteneurs de la machine ; le jeton les en protège, pas le réseau.

**2. L'application chez l'IdP.** Retour `https://mcp.example.org/oauth/callback`,
client confidentiel, scopes `openid profile email`. Avec Authelia
(`identity_providers.oidc.clients`) :

```yaml
- client_id: 'mcp-maison'
  client_name: 'mcp-maison'
  client_secret: '<empreinte : authelia crypto hash generate pbkdf2>'
  public: false
  authorization_policy: 'two_factor'
  consent_mode: 'explicit'
  redirect_uris: ['https://mcp.example.org/oauth/callback']
  scopes: ['openid', 'profile', 'email']
  token_endpoint_auth_method: 'client_secret_post'
```

`client_secret_post` : mcp-maison envoie le secret dans le corps.

**3. Les fichiers**, en root :

```sh
install -d -m 0750 /srv/workspace/mcp-maison
cd /srv/workspace/mcp-maison
install -m 0644 <dépôt>/docs/installation/compose.mcp-maison.yml compose.yml
install -d -o 1000 -g 1000 -m 0750 data/mcp
install -m 0600 /dev/null .env && "${EDITOR:-nano}" .env
install -o 1000 -g 1000 -m 0640 /dev/null data/mcp/permissions.yaml
"${EDITOR:-nano}" data/mcp/permissions.yaml
```

Le `.env` :

```sh
# Les trois lignes de Kagu (Agents IA → Jetons), montrées une fois
MCP_HOST=172.17.0.1
KAGU_URL=http://172.17.0.1:8080
KAGU_TOKEN=
# mcp-maison derrière Traefik, sous son propre nom
MCP_PUBLIC_URL=https://mcp.example.org
ALLOWED_HOSTS=mcp.example.org
TRUST_PROXY=1
# L'application déclarée chez l'IdP, retour ${MCP_PUBLIC_URL}/oauth/callback
OIDC_ISSUER=https://auth.example.org
OIDC_CLIENT_ID=mcp-maison
OIDC_CLIENT_SECRET=
```

Les droits, `data/mcp/permissions.yaml` (sans ce fichier : `ping` et `whoami`
seulement) :

```yaml
# Droits de mcp-maison (docs/droits.md de mcp-maison).
everyone: [core:ping, core:whoami]
users:
  # L'identifiant chez l'IdP (whoami le montre). Authelia ne laisse pas une
  # personne changer le sien ; ailleurs, préférez groups.
  admin: [kagu:read, core:audit]
```

**L'image est épinglée.** `compose.mcp-maison.yml` nomme une version de
mcp-maison par son tag et son empreinte,
`ghcr.io/ldesfontaine/mcp-maison:v0.1.0@sha256:…` : un tag seul peut être
déplacé, l'empreinte non. Pour une autre version, `docker buildx imagetools
inspect ghcr.io/ldesfontaine/mcp-maison:<tag> --format '{{json
.Manifest.Digest}}'` donne l'empreinte ; une version se change en changeant
cette ligne, rien d'autre. L'image est publique : `docker pull` ne demande
pas d'identifiants.
Construisez-la depuis le commit vérifié avec cette version de Kagu, puis
faites pointer la ligne `image:` dessus. Le dépôt de mcp-maison est privé
aujourd'hui : le clone demande un accès (`gh auth login`, ou un jeton) :

```sh
git clone https://github.com/ldesfontaine/mcp-maison.git /srv/workspace/mcp-maison/src
git -C /srv/workspace/mcp-maison/src checkout 0b55aac
docker build -t mcp-maison:0b55aac /srv/workspace/mcp-maison/src
sed -i 's|^\( *image:\).*|\1 mcp-maison:0b55aac|' compose.yml
```

**4. Lancer, vérifier.**

```sh
docker compose up -d && docker compose ps     # mcp : healthy
curl -s http://172.17.0.1:3000/health           # des outils kagu_*, skippedGroups vide
```

Dans `/etc/kagu/config.toml` : `mcp_url = "http://172.17.0.1:3000"` (l'hôte
de `MCP_HOST`), puis `systemctl restart kagu`. **Agents IA** → bloc « Point MCP » →
**Vérifier** : « Joignable », la version, le nombre d'outils. Sous **Jetons
d'API**, le jeton montre son dernier usage.

**5. Traefik → mcp-maison**, comme Kagu, par le provider `file`, **sans
middleware SSO** : Claude doit atteindre `/mcp`, `/.well-known/…`,
`/register`, `/authorize`, `/token`, `/revoke`, `/oauth/callback`.

`MCP_HOST` est l'hôte de `listen`, tel que la page l'affiche : Docker y publie
le port 3000 de mcp-maison, et lui seul le joint.

| Traefik | `listen` (donc `MCP_HOST`) | URL du service Traefik |
| --- | --- | --- |
| En mode host | `172.17.0.1:8080` | `http://172.17.0.1:3000` (l'hôte joint le pont `docker0`) |
| En conteneur | `172.17.0.1:8080` | `http://host.docker.internal:3000` |
| Sur une autre machine | l'IP privée de la machine Kagu | `http://<cette IP>:3000` |

mcp-maison accepte `KAGU_URL` en `http://` sur la boucle locale
(`localhost`, `127.0.0.1`, `[::1]`) et vers une IP privée RFC 1918 (`10.0.0.0/8`,
`172.16.0.0/12`, dont `172.17.0.1`, `192.168.0.0/16`) : les trois lignes
marchent. Un nom ou une IP publique en `http://` lui fait ignorer son groupe
`kagu` (`groupe "kagu" non chargé : … https:// attendu` à son
journal, « Sans ses outils Kagu » sous Agents IA → Point MCP). L'hôte de
`KAGU_URL` reste jugé par Kagu : une IP, `localhost` ou le nom de
`public_url` ; un nom de conteneur ou `host.docker.internal` reçoivent
`403 {"error":"bad_host"}`.

Le routeur, dans la configuration dynamique de Traefik (comme
[`traefik-kagu.yml`](installation/traefik-kagu.yml), sans
`middlewares` ni `buffering` : `/mcp` est un flux) :

```yaml
http:
  routers:
    mcp-maison:
      rule: "Host(`mcp.example.org`)"
      entryPoints: ["websecure"]
      service: mcp-maison
      tls:
        certResolver: letsencrypt
  services:
    mcp-maison:
      loadBalancer:
        servers:
          - url: "http://172.17.0.1:3000"   # la colonne de droite ci-dessus
```

**6. Claude.** claude.ai : Paramètres → Connecteurs → ajouter un connecteur
personnalisé, `https://mcp.example.org/mcp`, sans identifiant ni secret.
Claude Code : `claude mcp add --transport http kagu https://mcp.example.org/mcp`,
puis `/mcp` pour se connecter.

**Ce que l'agent lit.** Machines, services, tâches, sondes, alertes, pages de
statut, journal d'audit, et les **journaux bruts des conteneurs**, qui partent
chez le fournisseur du modèle et peuvent contenir des secrets. Un jeton d'API
**en lecture** ne fait que lire : 50 lectures de l'API, rien d'autre (`403
api_token.route_forbidden`), les secrets de Kagu masqués (URL de ping,
jetons d'enrôlement, chemin d'un webhook, mot de passe d'une cible de sonde) et
les textes que Kagu n'a pas écrits (journaux, noms de bail, de conteneur ou
d'hôte) marqués comme données à ne pas suivre comme des consignes.
Un jeton **en écriture** lit de même et ne déclenche que les **verbes** que
vous cochez à sa création (pause ou reprise d'une sonde ou d'une tâche, ping
d'un agent, démarrage, arrêt propre et instantané d'une VM Proxmox) ; sans verbe coché, il n'agit sur rien (`403
api_token.verb_forbidden`). Vous pouvez aussi **limiter un jeton à certaines machines**, et, pour Proxmox, à certains invités : un geste visant une autre machine est refusé (`403 api_token.out_of_scope`) ; sans limite, le jeton agit partout, comme avant. Aucune validation humaine avant chaque geste, mais
un débit borné et chaque geste est journalisé avec le jeton et la personne
pour qui l'agent appelle. Ni suppression de machine, ni déploiement, ni réglage. Le
détail, les refus et le journal d'audit :
[22-fonctionnement.md](projet/22-fonctionnement.md#comment-un-agent-ia-lit-kagu).

## Ajouter une machine

### La ligne d'ajout : `join`

Il faut un **domaine** : Kagu joint en `https://` (`public_url`). Sans lui,
**Ajouter une machine** est grisé et l'écran donne `sudo kagu setup --domain`.

Dans l'interface : Machines → **Ajouter une machine**, un nom en lettres
minuscules, chiffres et tirets, un rôle (les modules affichés) et un **jeu de
droits** : trois cartes, « Observer », « Gérer », « Gérer en root » (fiche A3) ;
« Voir le détail » déplie les droits du jeu. L'écran montre ensuite **deux
lignes** et un seul bouton « Copier » qui copie les deux : la ligne d'ajout,
dont la forme attendue est dans [Coller une ligne de Kagu en
root](#coller-une-ligne-de-kagu-en-root), puis le jeton (`kg_…`). Relisez la
ligne contre cette forme avant de coller.

Collez-les ensemble sur la machine, dans une session ouverte sur elle :

1. `install.sh` vient de l'**adresse des versions**, jamais de Kagu. Il vérifie
   la signature globale, la version minimale et la somme du binaire (comme pour
   `setup`) ; si la machine ne joint pas l'adresse des versions, il prend les
   mêmes fichiers à la bibliothèque de Kagu (`GET /releases/<version>/…`), vérifiés
   de la même façon. Puis il lance `kagu join`.
2. `join` refuse un `--server` en `http://`.
3. Il lit le **jeton** sur le terminal, sans l'afficher : c'est la seconde ligne
   collée. Si elle s'est perdue, il le demande. Le jeton n'est ni dans la
   commande, ni dans l'historique du shell, ni dans `ps`.
4. Il dit ce qui va changer (compte `kagu-agent`, agent, jeu et sa phrase de
   risque) et demande `[o/N]`.
5. Il lit la clé de Kagu (`GET /agent/server-key`) et la compare à
   `--server-key` **avant** d'envoyer le jeton. Un écart arrête tout : « La clé du
   serveur ne correspond pas à la ligne », le jeton reste valable.
6. Il coche les étapes : système, compte, enrôlement (l'agent recompare la clé
   dans la réponse et tire sa paire X25519), droits (le jeu de la ligne et la
   clé du serveur, dans la politique), service.
7. La ligne « Agent enrôlé » donne l'**empreinte de la clé de l'agent** ; la fiche
   de la machine (« Clé de l'agent ») montre la même.

Ce qui reste à vérifier : la ligne vient de l'écran. Comparez l'empreinte que
`join` accepte (« Clé du serveur reconnue ») à `sudo kagu secrets server-key`
sur la machine Kagu.

Sans terminal (cloud-init) : l'onglet cloud-init d'Ajouter une machine rend le
bloc, dont la forme est donnée sous « Le bloc cloud-init » plus haut. Le jeton
dans un fichier, `--token-file
<chemin>` (à root, `0600`), effacé dès qu'il est lu, et `--yes` à la place de
la question. Avec un terminal, `--yes` est ignoré. Dans un script,
téléchargez `install.sh` puis lancez-le (`curl -fsSLo install.sh … && sudo sh
install.sh …`) : avec `curl … | sh`, un échec de `curl` laisse un code de
sortie 0.

`join` relancé reprend : une étape faite se coche « déjà fait », le jeton n'est
plus envoyé. Une machine dont l'agent est enrôlé ailleurs est refusée : arrêtez
l'agent et retirez `identity.json` d'abord, deux commandes l'une après
l'autre, celles que **Ré-enrôler** donne aussi :

```sh
sudo systemctl stop kagu-agent
sudo rm -f /var/lib/kagu-agent/identity.json
```

Le jeton ne porte aucun droit : il dit seulement que cette machine peut
s'enrôler, une fois, dans l'heure. Le jeu est dans la ligne, en clair.

La machine Kagu, elle, a son agent par `setup` (par sa socket locale) ; elle ne
se ré-enrôle que par `setup`.

Les sections suivantes décrivent ce que `join` fait, pour une installation à la
main ou une machine qui ne peut pas lancer `install.sh`.

### 2. Le binaire et le compte

```sh
scp bin/kagu root@machine:/tmp/kagu          # bin/kagu-arm64 pour arm64
```

Puis, **sur la machine, en root**, la préparation que la page du jeton affiche
au-dessus de la ligne d'installation. Pour un agent qui déploie
(`docker.deploy`) et reçoit des sauvegardes (`backup.receive=/srv/backups`),
la version v0.0.1 donne :

```sh
useradd --system --home-dir /var/lib/kagu-agent --shell /usr/sbin/nologin kagu-agent
getent group docker >/dev/null && usermod -aG docker kagu-agent
install -d -m 0700 -o kagu-agent -g kagu-agent /var/lib/kagu-agent
runuser -u kagu-agent -- install -d -m 0700 /var/lib/kagu-agent/bin
runuser -u kagu-agent -- install -m 0755 /tmp/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1 && runuser -u kagu-agent -- ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
install -d -m 0755 -o root -g root /usr/local/lib/kagu-agent
install -m 0755 -o root -g root /tmp/kagu /usr/local/lib/kagu-agent/kagu-guard
test ! -L /srv/workspace && install -d -m 0755 -o kagu-agent -g kagu-agent /srv/workspace # docker.deploy
test ! -L /srv/backups && install -d -m 0700 -o kagu-agent -g kagu-agent /srv/backups # backup.receive
```

- **Le compte** `kagu-agent` : un compte système sans shell, qui n'a pas de
  mot de passe. Son dossier personnel est l'état de l'agent (`useradd` ne le
  crée pas : c'est `install -d` qui le fait, au bon propriétaire) ; Docker et
  Compose y rangent leur configuration (`.docker/`), donc un `docker login` se
  fait sous ce compte (`runuser -u kagu-agent -- docker login <registre>`).
- **Le groupe `docker`**, s'il existe sur la machine. Sans Docker, la ligne ne
  fait rien et le compte reste sans privilège. Installez Docker **avant** la
  préparation, ou rejouez `usermod -aG docker kagu-agent` après, puis
  `systemctl restart kagu-agent` : un groupe se lit au démarrage du
  processus.
- **Le lanceur stable** (`/usr/local/lib/kagu-agent/kagu-guard`) est
  une copie du même binaire, posée par root hors de `bin/` : l'unité lance
  *lui*, et lui lance `bin/current` sous le compte de l'agent. C'est ce qui
  ramène l'agent à la version précédente si une mise à jour ne tient pas
  (voir « [Revenir en arrière automatiquement](#revenir-en-arrière-automatiquement) »). Sans lui,
  Kagu n'envoie aucune mise à jour à l'agent.
- **Le binaire** est copié dans `bin/` de l'état de l'agent, et le lien `current`
  désigne celui qui tourne : c'est ce qui permet à l'agent de se mettre à jour
  seul (voir [Mettre à jour](#mettre-à-jour)). `v0.0.1` est la version du
  serveur : l'agent doit parler son protocole. Le lien n'est posé que si
  `install` a réussi, pour ne jamais viser un fichier absent. **Pas de lien
  `/usr/local/bin/kagu`.** `/tmp/kagu` doit être lisible par le
  compte (`chmod 0755 /tmp/kagu` si `install` répond `Permission denied`).
- **Root ne touche rien de ce que le compte possède.** `bin/`, le binaire et
  le lien se font sous le compte (`runuser -u kagu-agent --`), et root ne
  donne un dossier de droit qu'après avoir vérifié qu'il n'est pas un lien
  (`test ! -L`) : `install -d` suit un lien et donne sa cible. Sur une machine
  déjà préparée, un agent compromis aurait pu remplacer `bin/` par un lien vers
  `/etc/cron.d` ; root qui le « préparerait » le lui donnerait. Un dossier de
  droit sous un autre dossier du compte (`files.write=/srv/workspace/blog/static`)
  se crée de même sous le compte. Un dossier de droit qui est un lien n'est
  pas préparé (la ligne s'arrête au `test`) : donnez au droit le chemin réel.
- **Une ligne `install -d` par dossier où un droit coché écrit**, au nom du
  compte : la racine des services (`/srv/workspace`) pour `docker.deploy` et
  `docker.update`, le dossier de `backup.receive` en `0700`, ceux de
  `files.write`. `observe` seul, `probe.lan`, `observe.env`, `agent.update`, `backup.produce` et
  `restic.docker` n'en demandent aucun (le dossier de production est sous l'état de l'agent,
  créé sous le compte). Un droit dont le dossier n'appartient pas au compte est signalé
  « indisponible » sur la fiche, et l'agent refuse l'ordre en le disant
  (`path_denied`) : ne créez pas le dossier à sa place en root.
- **Sur une machine déjà préparée** (un second jeton, un ré-enrôlement,
  un changement de droits), jouez-la l'agent arrêté (`systemctl stop
  kagu-agent`, comme le ré-enrôlement le demande) : `useradd` répond que le
  compte existe, ignorez cette erreur, les lignes suivantes ne dépendent pas
  de lui. Pour la **machine Kagu**, le binaire
  est celui du serveur (`/usr/local/bin/kagu`) et non `/tmp/kagu` ;
  la page le sait.

#### Le groupe `docker` équivaut à root

Le groupe `docker` donne la socket de Docker, et la socket de Docker lance un
conteneur `privileged` qui monte `/` de la machine. Un compte de ce groupe a,
par Docker, **les droits de root**. Ce que le compte dédié apporte, et ce qu'il
n'apporte pas :

| Machine | Le compte dédié protège | Il ne protège pas |
| --- | --- | --- |
| **Avec Docker** (le compte est dans `docker`) | Un agent compromis ne réécrit ni `/etc`, ni `/usr`, ni les comptes **directement** ; ses fichiers ne sont pas à root ; `ProtectSystem=strict` et les autres protections de l'unité s'appliquent à un processus sans privilège | **Un attaquant décidé** : par la socket, il lance un conteneur qui monte `/` |
| **Sans Docker** | Un vrai compte sans privilège : il mesure, sonde, lit `/proc` ; il n'écrit que son état et les dossiers de ses droits | Ce qu'un compte non root ne lit pas |

Sur une machine avec Docker, le compte dédié protège donc des erreurs et des
compromissions maladroites, pas d'un attaquant qui sait lire cette page.
Découper l'agent en un observateur sans privilège et un exécuteur root étroit
n'est pas fait ; il le sera si l'usage le demande.

#### Coller une ligne de Kagu en root

**Une ligne de droits venue de Kagu est une seule commande « sudo kagu agent … », sans « ; », « | », « && » ni « --yes » : sinon, ne la collez pas.**

Pourquoi : un serveur pris sert aussi l'écran. Il peut y enchaîner une
commande de plus, ou retirer cet avertissement de l'écran. Cette page, il ne
la réécrit pas : elle vient du dépôt et de la version signée, pas du serveur.
Dans le doute, relisez la ligne ici avant de la lancer.

Ce que fait chaque commande avant d'écrire : `grant`, `grant --set`,
`grant --pending`, `revoke`, `policy migrate`, `trust` et `proxmox-token`
([Jeton Proxmox local](#jeton-proxmox-local)) impriment ce qu'elles
changent, puis demandent `[o/N]` au clavier, N par défaut. Entrée seule ne
change rien ; `echo o | sudo …` ne répond pas, la réponse se lit sur le
terminal, jamais sur l'entrée standard. `--yes` ne vaut que **sans terminal**
(un script, cloud-init) : dans un terminal, la commande dit « --yes ne vaut que
sans terminal : la question est posée. » et pose la question. `grant --pending`
refuse `--yes` dans tous les cas.

Pour un droit manquant, l'écran donne toujours la même ligne,
`sudo kagu agent grant --pending`, et le bouton « Demander ce droit à la
machine » : l'agent note le droit, la commande le montre en clair et ne le pose
qu'après un « o » tapé au clavier.

**La ligne d'ajout d'une machine** (`join`) n'est pas une ligne de droits :
elle lance `install.sh` depuis l'adresse des versions, puis `join`. Sa forme
attendue, avec l'adresse des versions par défaut, est celle-ci, et rien
d'autre (la version, l'adresse de Kagu, l'empreinte et le jeu changent) :

```sh
curl -fsSL https://github.com/ldesfontaine/kagu/releases/download/vX.Y.Z/install.sh | sudo sh -s -- join --server https://kagu.example.org --server-key SHA256:… --rights <jeu>
```

Hors de l'adresse par défaut, l'adresse des versions est celle de
`releases_url` dans `config.toml`, en tête de `curl` et passée au script :
`sudo KAGU_RELEASES='<releases_url de config.toml>' sh -s --` à la place de
`sudo sh -s --`. Une autre adresse, une commande de plus ou `--yes` : ne la
collez pas.

**Le bloc cloud-init** (Ajouter une machine › onglet cloud-init) joue la même
commande pour une VM neuve, sans `sudo` (cloud-init tourne en root), le jeton
dans un fichier que `join` lit puis efface, et `--yes` à la place de la
question, qu'aucun terminal ne poserait. Sa forme attendue, avec l'adresse des
versions par défaut, est celle-ci, et rien d'autre (la version, l'adresse de
Kagu, l'empreinte, le jeu et le jeton changent) :

```yaml
#cloud-config
write_files:
    - path: /run/kagu-join.token
      owner: root:root
      permissions: "0600"
      content: |
        <jeton>
runcmd:
    - curl -fsSL https://github.com/ldesfontaine/kagu/releases/download/vX.Y.Z/install.sh | sh -s -- join --server https://kagu.example.org --server-key SHA256:… --rights <jeu> --token-file /run/kagu-join.token --yes
```

Hors de l'adresse par défaut : `| KAGU_RELEASES='<releases_url de config.toml>' sh -s --`
à la place de `| sh -s --`. Un autre fichier, un autre chemin, une autre
adresse, une commande de plus dans `runcmd` : ne le collez pas. `--yes` n'est
admis que dans ce bloc, jamais dans la ligne d'ajout collée dans un terminal.

#### `backup.produce` : vzdump par la porte root

Le droit `backup.produce=proxmox-vzdump` laisse l'agent d'un hôte Proxmox
produire la sauvegarde d'une VM ou d'un conteneur avec `vzdump`. L'agent reste
sous `kagu-agent`, dans son unité (`NoNewPrivileges=true`, jamais desserré) ;
`vzdump` demande root. L'agent le demande donc à la **porte root**, une socket
de root que `grant` pose. Sur l'hôte, en root (sans `sudo` sur Proxmox : la
ligne sans le préfixe) :

```sh
sudo kagu agent grant backup.produce=proxmox-vzdump
```

| Ce que `grant` pose | Pourquoi |
| --- | --- |
| `/etc/systemd/system/kagu-gate.socket` : `/run/kagu-gate.sock`, à root et au groupe du compte de l'agent, `0660`, huit connexions au plus | Seuls root et le compte de l'agent ouvrent la socket ; la porte n'admet ensuite que l'uid du compte de l'agent |
| `/etc/systemd/system/kagu-gate@.service` : une unité de root par connexion, qui lance la copie de la porte (`/usr/local/lib/kagu-agent/kagu-gate gate`), sans réseau (`AF_UNIX` et `AF_NETLINK` seuls) | Une copie signée, vérifiée au moment de la copie, jamais `bin/` de l'état de l'agent, que l'agent peut remplacer |

La porte juge elle-même l'ordre signé que l'agent lui transmet : signature,
machine, échéance, droit `backup.produce=proxmox-vzdump` et ancre
`backup.guest`. Elle fixe les options de `vzdump`, lance `vzdump` hors de son
propre bac à sable et rend le flux à l'agent par un tube. Ce qu'elle accepte et
rend : [Fonctionnement](projet/22-fonctionnement.md), « `backup.produce=proxmox-vzdump` :
vzdump par la porte root ».

**Une machine préparée avant la porte root** (le script `/usr/local/sbin/kagu-vzdump`,
la règle `/etc/sudoers.d/kagu-agent`, le drop-in `produce.conf`, ou la porte
vzdump provisoire `kagu-vzdump.socket`) : son agent mis à jour dit le droit
indisponible jusqu'au `grant` ci-dessus : `legacy_gate_present` tant que la porte
vzdump provisoire tient, sinon `gate_missing`. Le premier `grant` ou `revoke` retire
ces restes (« ancienne règle sudo retirée », « ancienne porte vzdump retirée »),
puis relance l'agent, qui retrouve `NoNewPrivileges` ; la porte provisoire part
aussi par `sudo kagu agent gate update` et par `kagu upgrade`. Rien à faire à la
main.

L'agent juge le droit à chaque ouverture du flux : il répond « indisponible »
(fiche de la machine, journal `rights not exercisable`) avec `producer_missing`
(`/usr/bin/vzdump` manque : ce n'est pas un hôte Proxmox VE), `legacy_gate_present`
(la porte vzdump provisoire tient : `grant`, `agent gate update` ou `upgrade` la retire), `gate_missing` (la
socket n'est pas là), `gate_denied` (le compte ne peut pas l'ouvrir) ou
`not_implemented` (la porte est plus ancienne que l'agent : `sudo kagu agent
gate update`) ; pour les deux premiers de la porte, rejouez le `grant`. Pour
**retirer** le droit : `sudo kagu agent revoke backup.produce`, qui retire aussi
la porte quand plus aucun droit ne l'exige.

**Ce que ça vaut en sécurité.**

| Ce que la porte ferme | Ce qu'elle laisse |
| --- | --- |
| Root : elle ne lance que `vzdump`, aux options fixées par elle. De l'ordre, elle ne tire que le numéro d'invité ; la compression vient de son genre (`zstd` pour `backup.produce`, aucune pour restic). Ni `--script` (un crochet que `vzdump` lance en root), ni `--dumpdir`, ni aucune autre option. Un invité hors de l'ancre `backup.guest`, un ordre mal signé, échu ou déjà servi : refusé par la porte elle-même | L'archive des **invités que vous avez ancrés** (`backup.guest`), pour qui détient une clé du serveur ou le compte de l'agent avec un ordre signé. Un agent compromis sans ordre signé n'obtient rien de la porte |

Ne posez le droit que sur l'hôte Proxmox.

#### Les ancres de confiance

Un serveur Kagu compromis signe les ordres qu'il veut. Pour qu'il ne puisse
pas, par les sauvegardes, copier une VM qu'on ne lui a pas confiée ni rediriger
une source restic vers une cible à lui, l'agent n'exécute ces ordres que sur ce
que **vous** avez posé **sur la machine** : ses *ancres de confiance*. Aucun
ordre de Kagu ne les écrit.

| Ancre | Ce que l'agent accepte | Utile avec le droit |
| --- | --- | --- |
| `backup.recipient` | la clé publique age (`age1…`) pour laquelle il chiffre : 1 à 2 | `backup.produce` |
| `backup.guest` | les VM et conteneurs qu'il copie, par `backup.produce` ou par une sauvegarde restic d'invité : 1 à 32 identifiants | `backup.produce` |
| `restic.target-cert` | les certificats des cibles restic qu'il accepte (empreinte SHA-256, 64 hexadécimaux) : 1 à 4 | `restic.produce` |

**Sans ancre, l'ordre est refusé** (`anchor_missing:<ancre>` dans les ordres de la
fiche). Un agent d'avant les ancres (v0.6.0 et avant) ne les applique pas, et ne
refuse donc rien : la fiche le dit, mettez-le à jour pour qu'il protège.

**À l'installation**, les cases cochées ouvrent des champs (la clé du trousseau de
sauvegarde est déjà proposée) et l'écran écrit les drapeaux au bout de la ligne
d'enrôlement, après `-rights` : un drapeau par ancre, des valeurs séparées par des
virgules, par exemple `-backup-guest 312,313` pour deux VM. Ils ne servent qu'au
premier lancement ; une valeur mal écrite arrête l'agent avant l'enrôlement, sans
consommer le jeton.

**Ensuite**, une seule commande, **en root** sur la machine : elle écrit la
politique de l'agent (`/etc/kagu-agent/policy.toml`) sans toucher à ses
droits, note le changement au journal du système
(`journalctl -t kagu-agent`), et l'agent la prend en compte à l'ordre
suivant, sans redémarrage. Sur une machine installée avant la politique, elle
refuse sans rien écrire et donne la ligne à lancer d'abord, une fois :

```sh
sudo kagu agent policy migrate
```

Elle recopie à l'identique les droits, les ancres et la clé du serveur
d'`identity.json` dans la politique, puis les efface d'`identity.json`. Elle dit
ce qu'elle recopie et demande `[o/N]` avant de rien créer (`-yes` sans terminal).
Tant qu'elle n'est pas lancée, la fiche de la machine (onglet Agent) dit
« Droits non protégés » et donne la même ligne.

```sh
sudo kagu agent trust list
```

Cette commande tourne en root : elle se lance depuis `/usr/local/bin/kagu`,
jamais depuis `bin/current`, que le compte de l'agent peut remplacer. Sur la
machine Kagu, c'est le binaire du serveur. Sur une autre machine, posez-le une
fois, en root, depuis une version vérifiée ([Télécharger](#télécharger)), à
la même version que l'agent : `install -m 0755 -o root -g root kagu
/usr/local/bin/kagu`. Sans `sudo` (Proxmox), lancez la ligne en root sans
le préfixe. Les lignes `grant` que l'écran donnera suivent la même forme.

`add <type> <valeur>` et `remove <type> <valeur>` complètent `list` ; le type est
l'un des noms du tableau. Ils disent ce qu'ils changent et demandent `[o/N]` sur
le terminal ; sans terminal, ajoutez `-yes`. Quand Kagu refuse d'envoyer un ordre (ou que
l'agent le refuse), l'écran donne la commande `add` exacte, valeur comprise :
copiez-la. Trois états se lisent sur la fiche de la machine, onglet Agent :
**posées**, **aucune posée**, **illisibles** (le fichier porte une valeur qui ne se
lit pas : `list` la montre, `remove` la retire).

La même commande change la **clé du serveur** que l'agent accepte (voir
[Faire tourner les clés](#faire-tourner-les-clés)) :

| Ligne | Effet |
| --- | --- |
| `trust set server-key <clé>` | Remplace la clé acceptée : l'ancienne est refusée dès l'ordre suivant |
| `trust add server-key <clé> -keep-old <durée>` | Accepte la neuve et garde l'ancienne `<durée>` (5m à 168h), puis l'ancienne tombe seule, même sans serveur. Sans `-keep-old`, refusé : la ligne `set` est proposée |

`<clé>` est la clé publique en base64 que donne Kagu. Les deux impriment
l'empreinte de l'ancienne et de la neuve : comparez la neuve à
`kagu secrets server-key` lancé sur la machine Kagu, jamais à un écran.
`list` montre aussi l'empreinte des clés acceptées.

Coût : chaque nouvelle VM à sauvegarder, chaque clé de trousseau changée et chaque
cible dont le certificat est renouvelé demande ce geste de root avant que l'ordre
passe. Sur une machine d'avant la politique, un ré-enrôlement efface le
fichier : la fenêtre « Ré-enrôler » redonne les ancres posées, la ligne les porte
de nouveau. Sur une machine passée à la politique, il n'y touche pas : elles
restent dans la politique, et les drapeaux de la ligne sont ignorés.

### 3. Le premier lancement : l'enrôlement

Sur la machine, en root, la ligne affichée, une fois la préparation jouée :

```sh
printf '%s\n' 'kg_…' | sudo -u kagu-agent /var/lib/kagu-agent/bin/current agent -enroll-only -server https://kagu.example.org -server-key SHA256:…
```

L'agent lit la clé de Kagu et la compare à `-server-key` avant d'envoyer le
jeton, puis encore dans la réponse ; sans `-server-key`, un serveur distant
est refusé. Il tire une clé Ed25519 et une paire X25519 (la moitié publique
part avec la demande, Kagu la garde pour sceller les secrets des ordres),
s'enrôle, écrit
`/var/lib/kagu-agent/identity.json` en `0600` (au compte `kagu-agent`),
puis se connecte. Le journal dit sous quel compte il tourne
(`agent running as`, avec `kagu-agent`). La
réponse de l'enrôlement porte la **clé publique de Kagu** : l'agent
l'épingle dans `identity.json` et n'exécutera que les ordres qu'elle signe.
`sudo kagu agent policy migrate` la passe ensuite, avec les droits et les
ancres, dans la politique, à root ([Les ancres de
confiance](#les-ancres-de-confiance)).
Le journal la nomme (`"server_key":"SHA256:…"`) : c'est l'empreinte que
`GET /api/agents/server-key` rend, et que la fiche de la machine compare. Quand le
journal dit `"msg":"connected"`, arrêtez-le (Ctrl-C) : le service prend le
relais.

| Option | Retenue dans l'identité | Rôle |
| --- | --- | --- |
| `-server` | Oui | Adresse de Kagu, premier lancement seulement |
| `-server-key` | Non | Empreinte de la clé de Kagu (`SHA256:…`, `sudo kagu secrets server-key`), comparée avant l'envoi du jeton ; exigée pour un serveur distant |
| `-lang` | Oui | Langue des messages de l'agent, `fr` ou `en` |
| `-rights` | Oui | Droits cochés dans l'interface ; sans lui, `observe` seul. Un droit mal écrit est refusé avant l'enrôlement (code 2), le jeton reste valable |
| `-root-dir` | Oui | Racine des services que l'agent déploie (`docker.deploy`, `docker.update`), `/srv/workspace` par défaut, premier lancement seulement. Un chemin absolu et propre. Chaque service s'y écrit dans `<racine>/<projet>/` |
| `-state` | Non | Répertoire d'état, `/var/lib/kagu-agent` par défaut |
| `-docker-socket` | **Non** | Socket Docker, `/var/run/docker.sock` par défaut |
| `-ca-file` | **Non** | Autorité interne pour les sondes de cette machine |

Les options marquées **Non** se redonnent à chaque lancement : mettez-les
dans l'unité systemd.

### 4. Le service

```sh
install -m 0644 kagu-agent.service /etc/systemd/system/kagu-agent.service
systemctl daemon-reload
systemctl enable --now kagu-agent
journalctl -u kagu-agent -f
```

L'unité ([`kagu-agent.service`](installation/kagu-agent.service))
lance le lanceur stable (`/usr/local/lib/kagu-agent/kagu-guard guard
-state /var/lib/kagu-agent agent -state /var/lib/kagu-agent`) sous
`kagu-agent` (`User=` et `Group=`), sans `-server` ni jeton ; lui lance
`/var/lib/kagu-agent/bin/current` avec la fin de la ligne : l'agent relit son identité (`identity loaded`) et se
connecte. Il lit `/proc`, les volumes montés et, par le groupe `docker`, la
socket Docker. Il n'y a pas de `SupplementaryGroups=docker` dans l'unité :
systemd lit les groupes du compte au démarrage (un groupe absent empêcherait
l'unité de démarrer sur une machine sans Docker). `StateDirectory=` crée l'état
au nom du compte et **reprend le propriétaire de tout ce qu'il contient** s'il
diffère : c'est voulu. L'unité retire aussi toute capacité
(`CapabilityBoundingSet=` et `AmbientCapabilities=` vides), ne laisse passer
que les appels système d'un service ordinaire (`SystemCallFilter=@system-service`,
`EPERM` pour les autres) et cache les processus des autres comptes
(`ProtectProc=invisible`) ; les commentaires du fichier disent pourquoi.

Le journal doit dire `agent running as` avec `kagu-agent`, puis
`identity loaded` et `connected`, et **pas** `state dir is not safe` ni
`rights not exercisable` (un droit coché que le compte ne peut pas exercer : la
fiche de la machine le dit aussi, [Dépannage](#dépannage)).

Il relève aussi, **en lecture seule**, les clés SSH autorisées des comptes de la
machine (`~/.ssh/authorized_keys`, toutes les dix minutes) : sous un compte
dédié, il ne lit pas celles des autres comptes, et ne doit pas recevoir
`CAP_DAC_READ_SEARCH` pour cela (voir « Comment les clés SSH se relèvent »).

**Un droit qui écrit ailleurs que dans l'état** (« Recevoir des sauvegardes »,
« Déployer », « Mettre à jour un service Docker », « Écrire des fichiers », la
cible restic) demande un fichier de plus : l'unité n'écrit que dans son état
(`ProtectSystem=strict`), le dossier du droit doit être autorisé. La dernière
étape de la page du jeton donne le fichier ; par exemple pour `/srv/backups`
(le dossier est déjà créé, au compte de l'agent, par la préparation de
l'étape 2) :

```sh
mkdir -p /etc/systemd/system/kagu-agent.service.d
printf '[Service]\nReadWritePaths=-/srv/backups\n' > /etc/systemd/system/kagu-agent.service.d/droits.conf
systemctl daemon-reload
systemctl restart kagu-agent
```

Le `-` devant le chemin laisse l'unité démarrer si le dossier manque (sans
lui, systemd refuse). Sans ce fichier, l'agent accepte l'ordre, ne peut pas
écrire, et répond `path_unwritable` ; si le dossier n'est pas au compte de
l'agent, ou manque, c'est `path_denied`.

**Sur une machine qui a sa politique** (`agent policy migrate` passé),
`sudo kagu agent grant <droit>` ou `grant --set observe|manage|root` fait
tout cela lui-même : il met le compte dans le groupe `docker` quand un droit le
demande (et dit qu'il vaut root ; sans Docker, il le dit et pose le reste),
crée les dossiers au compte de l'agent, réécrit `droits.conf` en entier, pose
ou retire la [porte root](#backupproduce--vzdump-par-la-porte-root), puis
`systemctl daemon-reload` et relance l'agent, qui reprend une montée de service
coupée. Il le dit avant la question `[o/N]`. Il refait ce plan même quand les
droits ne changent pas : Docker installé après « Gérer », relancez
`grant --set manage` ; il met alors le compte dans le groupe, après le même
`[o/N]`. `revoke` retire le groupe et le
chemin qui ne servent plus ; les dossiers restent. `grant` ne touche à aucun
autre drop-in (`root.conf`, un autre posé à la main) : il les nomme, et ce
qu'ils ouvrent s'ajoute au sien. Seul l'ancien `produce.conf` est retiré.

**Le code de sortie 3** veut dire « mis à jour, relance-moi » : l'agent vient
de changer de binaire (`agent.update`) ou de revenir en arrière
(`agent.rollback`) et s'arrête pour que systemd relance le lanceur, qui lance
le binaire que `bin/current` désigne maintenant. `Restart=on-failure` le
relance, `RestartPreventExitStatus=2` ne retient que le code 2 (un refus, ou le
lanceur qui s'arrête parce que la remise en état d'une mise à jour a échoué
aussi).

**Déployer un service Docker** (droits `docker.deploy` et `docker.update`)
demande deux choses sur la machine, et une dans l'unité :

- **Docker et Docker Compose 2.24 au moins** (`docker compose version --short`),
  l'exécutable à `/usr/bin/docker`. Sans eux, l'ordre est refusé
  (`docker_missing`, `compose_too_old`) ; il l'est aussi sous 2 Gio libres sous
  la racine (`disk_full`).
- **La racine des services** (`/srv/workspace` par défaut, ou celle de
  `-root-dir`) : la préparation la crée au nom du compte de l'agent (sans quoi
  il ne peut pas y écrire : `path_denied`). L'unité doit l'autoriser, et systemd
  refuse de démarrer sur un chemin absent. Si elle existe, elle doit être vide
  ou porter le fichier témoin `.kagu` (`root_not_ours` sinon : l'agent
  n'écrit pas dans un dossier qui n'est pas à lui).
- **Compose pour tous les comptes** : le greffon `docker compose` doit être
  installé pour le système (`/usr/libexec/docker/cli-plugins` ou
  `/usr/lib/docker/cli-plugins`, ce que font les paquets de Docker), pas dans
  `/root/.docker/cli-plugins`, que le compte de l'agent ne lit pas.

```sh
mkdir -p /etc/systemd/system/kagu-agent.service.d
printf '[Service]\nReadWritePaths=-/srv/workspace\n' > /etc/systemd/system/kagu-agent.service.d/droits.conf
systemctl daemon-reload
systemctl restart kagu-agent
```

Avec la sauvegarde, une seule ligne `ReadWritePaths=` liste les deux dossiers,
séparés par une espace. Le `compose.yml` d'un service déployé est **réécrit à
chaque déploiement** : ne le retouchez pas à la main. Les dossiers `data/<unité>`
sont créés en `0755`, **au compte de l'agent** : si le conteneur tourne sous un
autre utilisateur, donnez-lui le dossier (`chown`, en root) avant le premier
lancement. Les identifiants d'un registre privé se posent sous le compte
(`runuser -u kagu-agent -- docker login <registre>`) : ceux de
`/root/.docker/config.json` ne lui servent pas.

Une coupure de réseau ou un redémarrage de `serve` ne l'arrête pas : il se
reconnecte seul, avec un délai de 1 à 60 s, et signe à chaque fois une
preuve neuve (un aléa qu'il tire, l'heure) : il n'a rien à demander au
serveur avant. Il ne suit aucune redirection : un proxy qui répond par une
3xx sur `/agent/…` le laisse hors ligne, il faut que `-server` vise
l'adresse finale. Il s'arrête, code de sortie 2, quand Kagu refuse son identité (machine
retirée, signature qui n'est plus celle de la clé enrôlée, `bad_proof`, ou
agent révoqué, `revoked`), ou quand il ne parle pas la version du
protocole du serveur (`protocol_unsupported`, voir [Mettre à jour](#mettre-à-jour)) :
l'unité ne le relance pas (`RestartPreventExitStatus=2`) et `systemctl
status` la montre `failed`, code 2. C'est voulu : il faut un nouveau jeton.

### Garder l'agent en root

Possible, pour qui y tient : l'agent n'a alors pas besoin du groupe `docker`
pour lire la socket, ni de dossiers à son nom, et lit tout ce que root lit. Sa
contrepartie est simple : **un agent compromis a la machine**, sans passer par
Docker. N'utilisez pas la préparation de l'étape 2 (elle créerait un état au
compte `kagu-agent`, qu'un agent root refuserait : `state dir is not
safe`) ; sur une machine neuve :

```sh
# Le binaire (copié en /tmp/kagu, étape 2) et l'état, à root
install -d -m 0700 /var/lib/kagu-agent /var/lib/kagu-agent/bin
install -m 0755 /tmp/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1 && ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
# Les dossiers des droits, à root (les mêmes qu'à l'étape 2, sans « -o … -g … »)
install -d -m 0755 /srv/workspace
# L'enrôlement : la ligne de l'écran, sans « -u kagu-agent »
printf '%s\n' 'kg_…' | sudo /var/lib/kagu-agent/bin/current agent -enroll-only -server https://kagu.example.org -server-key SHA256:…
# L'unité, et son drop-in qui la remet à root
install -m 0644 docs/installation/kagu-agent.service /etc/systemd/system/kagu-agent.service
mkdir -p /etc/systemd/system/kagu-agent.service.d
printf '[Service]\nUser=\nGroup=\nCapabilityBoundingSet=~\n' > /etc/systemd/system/kagu-agent.service.d/root.conf
systemctl daemon-reload
systemctl enable --now kagu-agent
```

`User=` et `Group=` vides défont ceux de l'unité : elle tourne en root.
`CapabilityBoundingSet=~` lui rend toutes les capacités, que l'unité retire
(`CapabilityBoundingSet=` vide) : sans lui, root sans capacité ne lit pas ce
que root lit. Un `root.conf` posé avant n'a pas cette ligne : ajoutez-la, puis
`systemctl daemon-reload` et `systemctl restart kagu-agent`. L'état
passe à root par `StateDirectory=`, qui reprend le propriétaire de tout ce qu'il
contient : repasser plus tard au compte dédié (retirer `root.conf`, suivre
[Passer un agent installé en root sous son
compte](#passer-un-agent-installé-en-root-sous-son-compte)) repasse tout d'un
coup à `kagu-agent`. Le journal dit `agent running as` avec `root`, et la
fiche de la machine « Compte : root ».

### Sans domaine, sans TLS

Vers une adresse qui n'est pas la boucle locale, l'agent ne parle qu'en
`https://`, avec un certificat que le magasin du système reconnaît. `-pin`
(certificat épinglé) et `-allow-plain` (`http://` distant) n'existent plus :
la clé de Kagu se compare à part (`-server-key`), et le jeton ne passe jamais
en clair. Un Kagu sans domaine n'ajoute pas de machine.

### Ré-enrôler, retirer

| Besoin | Faire |
| --- | --- |
| Changer la clé d'une machine (identité perdue, certificat épinglé changé) | Machines → la machine → **Ré-enrôler** : un nouveau jeton, avec les droits que demandait celui de l'agent en place. Sur la machine : arrêter le service, **supprimer `identity.json`**, relancer la commande d'installation (jeton sur l'entrée standard). Un nouvel agent est inscrit, l'ancien révoqué ; l'identifiant de la machine et l'historique sont gardés |
| Changer les droits de l'agent | Machines → la machine → **Ré-enrôler** : les droits du jeton courant sont cochés, changez-les, puis **Créer le jeton**. La suite est celle d'un ré-enrôlement (arrêter le service, supprimer `identity.json`, coller la ligne, qui porte `-rights`). Modifier `rights` dans `identity.json` à la main marche aussi, l'agent applique son fichier, mais la fiche montre alors un écart avec le jeton |
| Couper un agent sans perdre la machine (machine compromise, clé volée) | Machines → la machine → **Révoquer l'agent**. Son flux tombe, sa prochaine preuve est refusée (`revoked`) et il s'arrête, code 2 ; les jetons de ré-enrôlement en attente sont annulés. La machine, son historique, ses services restent ; elle passe hors ligne sans être déclarée perdue. Pour la rétablir : **Ré-enrôler**, sur une machine saine. Ce que l'agent détenait (les `.env` des services de la machine) reste à changer à la main |
| Retirer une machine | Machines → la machine → **Retirer**. La confirmation montre d'abord ce que le retrait emporte (mesures, conteneurs…) et ce qui le retient : services déclarés, sondes qu'elle lance, tâches rattachées, composants de la page de statut. Tant qu'il en reste, le bouton est fermé ; supprimez-les ou détachez-les (changer la machine d'une sonde, retirer la machine d'une tâche ou d'un composant). Son historique est effacé ; l'agent s'arrête en disant « Kagu ne reconnaît plus cette machine » |

Tant que `identity.json` existe, l'agent l'utilise et ne lit jamais l'entrée
standard : il ne bloque pas sous systemd. Le jeton ne passe jamais en
argument : `-token` est refusé, il serait visible de tous les comptes via `ps`.

## Déclarer un hôte Proxmox

Facultatif. Si une machine de l'infra porte un hyperviseur Proxmox VE,
Kagu peut en **lire** les VM et conteneurs, les stockages et la dernière
sauvegarde de chaque VM, avec un jeton d'API en lecture seule. Cette lecture
n'écrit rien dans Proxmox : ni démarrage, ni arrêt, ni sauvegarde lancée par
l'API. Sauvegarder des VM est un autre geste, que fait l'agent de l'hôte avec
`vzdump` et un droit à part ([Sauvegarder des VM
Proxmox](#sauvegarder-des-vm-proxmox)) ; la lecture, elle, lui donne la liste
des VM. Ce qui est lu et à quel rythme : [`22-fonctionnement.md`](projet/22-fonctionnement.md), « Comment
un hôte Proxmox se lit ». La machine doit d'abord être ajoutée à Kagu
([Ajouter une machine](#ajouter-une-machine)) : l'hôte se déclare sur sa fiche.

**1. Créer le jeton dans Proxmox.** Interface web de Proxmox, *Datacenter* :

1. *Permissions › Users › Add* : l'utilisateur `kagu`, domaine
   *Proxmox VE authentication server* (`kagu@pve`). Il n'a pas besoin de mot
   de passe : il ne se connecte jamais.
2. *Permissions › API Tokens › Add* : utilisateur `kagu@pve`, nom du jeton
   `lecture` (l'identifiant complet est `kagu@pve!lecture`).
   Proxmox n'affiche le **secret** qu'une fois : copiez-le tout de suite.
   **Décochez *Privilege Separation*** : le jeton a alors les droits de
   l'utilisateur. Si vous la laissez cochée, le jeton n'a aucun droit tant qu'on
   ne lui en donne pas lui-même (étape suivante, sur le jeton).
3. *Permissions › Add › User Permission* (ou *API Token Permission* si
   *Privilege Separation* est cochée) : chemin `/`, l'utilisateur `kagu@pve`
   (ou le jeton `kagu@pve!lecture`), rôle **`PVEAuditor`**, *Propagate*
   coché. Ce rôle ne donne que `Sys.Audit`, `VM.Audit`, `Datastore.Audit` et
   leurs semblables : lire, jamais modifier.

`PVEAuditor` lit les VM et les stockages, **pas les sauvegardes** : si le jeton
ne les lit pas, l'onglet Hyperviseur le dit (« Inconnue » sur chaque VM) et
donne les deux commandes `pveum` à coller, sur le stockage seulement.
`docs/projet/22-fonctionnement.md`, « Lire les sauvegardes », dit ce que ce
droit ouvre.

La même chose en ligne de commande, sur l'hôte Proxmox :

```sh
pveum user add kagu@pve
pveum acl modify / --users kagu@pve --roles PVEAuditor
pveum user token add kagu@pve lecture --privsep 0
```

La dernière commande affiche `full-tokenid` (`kagu@pve!lecture`) et
`value` : le secret, à copier maintenant.

**2. Ouvrir le pare-feu.** La machine **Kagu** (celle du serveur, pas
celle de l'agent) doit joindre le port **8006/tcp** de l'hôte Proxmox, en HTTPS.
Une règle du pare-feu ou du groupe de sécurité qui autorise la machine Kagu
vers l'hôte Proxmox sur le port 8006 suffit : le sens inverse n'est jamais
ouvert.

**3. Relever l'empreinte du certificat** (seulement si le certificat de Proxmox
n'est pas signé par une autorité que la machine Kagu reconnaît, ce qui est
le cas d'un Proxmox neuf : il porte un certificat auto-signé). Depuis la machine
Kagu :

```sh
openssl s_client -connect pve.lan:8006 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
```

La ligne `sha256 Fingerprint=AA:BB:…` se colle telle quelle (avec ses deux-points)
dans le champ « Empreinte du certificat ». Avec une empreinte, c'est **elle**
qui juge : le certificat présenté doit l'avoir, sans quoi rien n'est envoyé,
jeton compris. Si Proxmox renouvelle son certificat auto-signé, l'empreinte
change : redéclarez l'hôte avec la nouvelle. Sans empreinte, le certificat doit
être reconnu par le magasin du système de la machine Kagu (un certificat de
Let's Encrypt, posé par l'ACME de Proxmox, par exemple).

**4. Déclarer l'hôte dans Kagu.** Machines → la machine qui porte Proxmox →
carte *Hyperviseur Proxmox* → **Déclarer un hôte Proxmox** :

| Champ | Valeur |
| --- | --- |
| Adresse de l'API | `https://pve.lan:8006` : le schéma `https`, le nom ou l'IP, le port ; pas de chemin |
| Identifiant du jeton | `kagu@pve!lecture` |
| Secret du jeton | Le secret copié à l'étape 1 |
| Empreinte du certificat | Celle de l'étape 3, ou vide |

**Vérifier et déclarer** interroge Proxmox **avant** de rien garder : un refus
s'affiche sous le formulaire et rien n'est écrit (« l'API de Proxmox ne
répond pas » : adresse, port, pare-feu ; « le certificat n'est pas reconnu » :
l'empreinte ; « Proxmox refuse le jeton » : identifiant, secret, droits). Une
fois déclaré, l'onglet **Hyperviseur** apparaît sur la machine, et la fiche de
chaque machine dont le nom d'hôte est celui d'une VM montre l'encadré « Sur
l'hôte Proxmox ». L'hôte se relit toutes les cinq minutes.

Un onglet sans aucune VM ni stockage alors que l'hôte en a : le jeton répond
(la version ne demande aucun droit) mais ne voit rien. Proxmox ne refuse pas une
liste, il la filtre par les droits du jeton : *Privilege Separation* est restée
cochée sans permission donnée au jeton lui-même, ou le rôle n'est pas posé sur
`/` avec *Propagate*. Reprenez l'étape 1.

Le secret est chiffré dans la base (voir [Sauvegarder et
restaurer](#sauvegarder-et-restaurer)) et ne ressort jamais, ni dans
l'interface ni dans l'API ni dans les journaux : pour le changer, on redéclare
l'hôte. **Retirer l'hôte** (sur l'onglet) l'efface avec ses relevés ; le jeton,
lui, se révoque dans Proxmox (*Permissions › API Tokens*).

**Ce que la lecture donne aux sauvegardes.** Avec un hôte déclaré et un premier
relevé, le formulaire d'un plan de [Sauvegarder des VM
Proxmox](#sauvegarder-des-vm-proxmox) propose les VM et les conteneurs à cocher
(les modèles n'y sont pas), et le sélecteur `all` sauvegarde ceux que le dernier
relevé connaît. Retirer l'hôte, ou ne pas encore l'avoir relevé, ramène à un
sélecteur écrit à la main : un plan `all` est alors refusé au lancement
(`backup.selector_needs_list`). Le droit de produire (`backup.produce`) et le
jeton en lecture sont indépendants : l'un sans l'autre est permis.

### Jeton Proxmox local

Démarrer, arrêter et prendre des instantanés (droits `proxmox.power` et
`proxmox.snapshot`) se fait par l'agent de l'hôte, avec un jeton Proxmox à lui,
**distinct** du jeton en lecture ci-dessus. Le droit d'abord, puis, en root
sur l'hôte Proxmox :

```sh
sudo kagu agent proxmox-token
```

La commande affiche ce qu'elle crée (un rôle réduit et ses privilèges, un
compte qui ne sert qu'au jeton, son rôle sur `/vms`, le jeton, le fichier du
jeton dans l'état de l'agent) et demande `[o/N]`, N par défaut, comme `grant`.
Le secret du jeton va de Proxmox au fichier (`0600`, au compte de l'agent, avec
l'empreinte du certificat de l'API locale) sans passer par l'écran, une ligne de
commande ni un journal. L'agent est relancé et redit ses droits : le bouton
s'allume sur la fiche. Relancée, la commande remet le rôle à ses seuls
privilèges et remplace le jeton. `revoke` du dernier des deux droits retire le
jeton, le compte, le rôle et le fichier, après la même question. Le détail :
[`22-fonctionnement.md`](projet/22-fonctionnement.md), « Comment un hôte
Proxmox agit ».

## Mettre à jour

Les notes de chaque version (à faire en mettant à jour, changements qui
cassent) sont dans [`versions/`](versions/README.md).

### Le serveur : `kagu upgrade`

Sur la machine Kagu, en root :

```sh
sudo kagu upgrade                  # la version la plus récente
sudo kagu upgrade --to v0.6.0      # une version précise
sudo kagu upgrade --from /root/v0.6.0   # un dossier déjà téléchargé, sans réseau
sudo kagu upgrade --status         # où en est la dernière montée
sudo kagu upgrade --resume         # finit ou revient, après une coupure
```

`upgrade` coche ses étapes l'une après l'autre :

```
  ✓ Version trouvée               v0.6.0, signée (v0.5.0 en place)
  ✓ Place libre                   3120 Mio (il en faut 240)
  ✓ Base copiée                   /var/lib/kagu/upgrade/avant-v0.5.0.db
  ✓ Binaire remplacé              l'ancien gardé : /usr/local/lib/kagu/kagu.previous
  ✓ Serveur redémarré
  ✓ Serveur répond                v0.6.0
  ✓ Unités à jour                 déjà à jour
  ✓ Politique de l'agent          lanceur stable recopié de la version vérifiée
```

- **La version** vient de `--from`, sinon de la bibliothèque des versions
  importées, sinon de l'adresse des versions (`releases_url` de
  `config.toml`, GitHub par défaut). Elle est vérifiée
  **avec la clé du binaire en place**, jamais celle du binaire qui arrive :
  une signature fausse, une autre clé ou un binaire qui n'a pas sa somme
  arrêtent tout à « Version trouvée », avant la moindre copie ; une version
  sans `SHA256SUMS.minisig` est dite « Signature absente ».
- **La dernière version** se lit à la page voisine de l'adresse des versions,
  `latest` (`…/releases/download` → `…/releases/latest`) : elle renvoie vers
  une adresse dont le dernier segment est le numéro (`…/v0.6.0`). Un miroir
  répond de même. Sans redirection, un `404` ou une redirection sans numéro :
  « ✗ Version trouvée aucune version publiée à <adresse> ». L'adresse ne
  décide que d'où vient la version, la signature reste le seul juge.
- **La place** se vérifie avant de rien poser : deux fois la base (avec son
  journal `-wal`) et deux fois la version. Sans elle, tout s'arrête à « Place
  libre », qui dit aussi un disque rempli pendant l'import. Une seconde `kagu upgrade` s'arrête sur le verrou de la
  première.
- **La base** est copiée par `serve` lui-même, sous son compte
  (`state_dir/upgrade/avant-<version>.db`, les trois dernières gardées) :
  root ne lit ni n'écrit la base.
- **Une session SSH coupée** n'arrête rien : `upgrade` se relance dans une
  unité transitoire (`kagu-upgrade`), qui finit seule ; `--status` dit
  où elle en est.
- **Les unités** posées par `setup` sont réécrites si la nouvelle version en
  porte d'autres (`daemon-reload`, sans redémarrage) ; les drop-ins ne sont
  jamais touchés. Une installation faite à la main garde ses unités.
- **Le lanceur stable** de l'agent de la machine Kagu est recopié depuis la
  version vérifiée, jamais depuis `bin/` de l'agent. Un agent qui lit encore
  ses droits dans `identity.json` passe à la politique (`agent policy
  migrate`) : avant toute coche, `upgrade` affiche ce qui est recopié et
  demande `[o/N]` ; non, ou sans terminal, il s'arrête sans rien toucher et
  dit de lancer `sudo kagu agent policy migrate` d'abord.

**Si la nouvelle version ne répond pas en 60 s** (une migration qui échoue,
un serveur qui ne démarre pas), `upgrade` revient seul :

```
  ✗ Serveur répond                pas de réponse de la nouvelle version en 60 s
  ✓ Retour arrière                revenu en v0.5.0, base remise : ce que le serveur a écrit dans les 41 s après la copie est perdu
    Base fautive gardée : /var/lib/kagu/upgrade/echec-v0.6.0.db
```

- `systemctl stop kagu`, puis l'ancien binaire est remis.
- Sous le compte `kagu` (root ne touche jamais la base) : la base fautive,
  avec ses `-wal` et `-shm`, est déplacée en `upgrade/echec-<version>.db` :
  **jamais effacée**. Une deuxième montée ratée vers la même version prend
  `echec-<version>-2.db`.
- La copie `avant-<version>.db` est remise à la place de la base, octet pour
  octet, par le compte `kagu`, en `0600` ; la copie reste où elle est.
- `serve` redémarre, `upgrade` attend qu'il rende la version d'avant.
- **Ce qui est perdu** : ce que `serve` a écrit entre la copie et l'arrêt
  (l'écran dit combien de secondes). Lisez le journal de la version fautive
  (`journalctl -u kagu -n 100`) avant de relancer.

**Si le retour échoue aussi**, `upgrade` s'arrête, ne touche plus à rien, et
écrit les trois commandes à jouer à la main :

```sh
systemctl stop kagu.service
install -m 0755 /usr/local/lib/kagu/kagu.previous /usr/local/bin/kagu
install -o kagu -g kagu -m 0600 /var/lib/kagu/upgrade/avant-v0.5.0.db /var/lib/kagu/kagu.db
```

Avant la dernière, déplacez `kagu.db` et ses `-wal`, `-shm` s'ils sont encore
là : SQLite rejouerait leur journal sur la copie. Puis `systemctl start
kagu` ; `sudo kagu upgrade --resume` note le retour.

**Après une coupure** (machine redémarrée, unité tuée), `serve` qui trouve
une base plus récente que lui refuse de démarrer et cite `kagu upgrade
--resume`. `--resume` relit `state.json` et repart de l'étape écrite : la
nouvelle version répond, la montée finit ; elle reste muette, `upgrade`
revient. Un retour commencé ne se rejoue jamais.

Ce que `upgrade` ne fait pas encore : attendre plus de 60 s une version dont
les migrations sont lentes (l'archive ne les déclare pas encore, #907). La
**`v0.0.1`** n'embarque pas de clé de version : `upgrade` refuse, la première
version signée s'installe à la main, une fois.

Les autres machines se mettent ensuite à jour depuis l'interface (« Mettre à
jour les agents depuis Kagu »).

### Mettre à jour à la main

Le secours, quand `upgrade` ne peut pas : la `v0.0.1`, une installation qui
n'a pas d'unité `kagu.service`, ou un retour en arrière vers une version que
la machine croit encore.

Il n'y a ni paquet ni dépôt : on remplace le binaire, après l'avoir vérifié
en root avec le `kagu` installé : `kagu release verify
/chemin/kagu-linux-amd64`. Jamais le binaire téléchargé sur lui-même : une
version d'avant la note ne la lit pas et se dirait bonne. Sur une machine Kagu,
`verify` lit la note des clés retirées de `state_dir` et refuse une version
signée par une clé que la machine a retirée (une remède, R-B2-10) ; sans
root, il refuse aussi, faute de pouvoir lire la note. Sous une remède, il n'y
a pas de retour. Les migrations de la
base s'appliquent **seules au démarrage**, dans l'ordre, chacune dans sa
transaction, notées dans `schema_migrations`. Pas de commande à lancer, pas
de retour arrière : **sauvegardez avant**. Un binaire qui trouve une
migration qu'il ne connaît pas (une base venue d'un binaire plus récent)
refuse de démarrer, sans rien toucher : pour revenir en arrière, remettez
l'ancien binaire **et** la copie `avant-maj.db`.

La v0.0.1 part d'un schéma unique (`migrations/001_schema.sql`) : une base
créée avant lui (les migrations `002` à `034` d'avant le 21 octobre 2026) est
refusée de même. Il n'y a pas de montée : arrêtez `serve`, déplacez
`kagu.db` (et ses fichiers `-wal`, `-shm`), relancez ; la base repart
vide, et chaque machine se ré-enrôle (supprimer son `identity.json`, relancer
la ligne d'installation).

```sh
# Sur le poste de build
git pull && make build

# Sur le serveur : sauvegarder, puis remplacer et redémarrer
runuser -u kagu -- sqlite3 /var/lib/kagu/kagu.db ".backup '/var/lib/kagu/avant-maj.db'"
install -m 0755 kagu /usr/local/bin/kagu
systemctl restart kagu

# L'agent a son binaire dans son état (bin/), sur la machine Kagu comme
# ailleurs : depuis la fiche (voir plus bas), ou à la main, sous son compte
# (bin/ est à lui : root n'y écrit pas). Ailleurs, le binaire copié en /tmp/kagu.
runuser -u kagu-agent -- install -m 0755 /usr/local/bin/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1
runuser -u kagu-agent -- ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
systemctl restart kagu-agent
```

`install` remplace le binaire pendant que le service tourne (vérifié ici) ;
le nouveau prend effet au redémarrage. `v0.0.1` est la version installée
(`kagu version`). Un agent gardé en root ([Garder l'agent en
root](#garder-lagent-en-root)) : les mêmes lignes sans `runuser -u kagu-agent --`. Sur une machine
que l'agent met à jour seul, le binaire de `bin/` n'a pas de lien
`/usr/local/bin/kagu`. Sur la machine Kagu, `/usr/local/bin/kagu`
est le binaire du serveur (le premier `install` ci-dessus) : la copie de
l'agent est à part, dans `bin/`.

**Un agent enrôlé avant le droit `probe.lan` ne l'a pas.** Une fois son
binaire à jour, ses sondes vers le réseau local (boucle locale, adresses
privées, `100.64.0.0/10`) tombent « Hors ligne · adresse du réseau local »
(et ouvrent l'alerte de sonde, comme toute sonde qui tombe) jusqu'à ce que
vous lui donniez le droit : fiche › **Ré-enrôler**, cochez
« Sonder le réseau local », rejouez la ligne sur la machine (la machine et son
historique restent). Rien n'est coché à votre place.

**Lire les variables des conteneurs (`observe.env`) est refusé par défaut.**
Pour que la carte **Liens** d'un service montre les liens qu'une image annonce
dans son environnement (`DB_HOST=db`), cochez sous « Avancé : droits de
l'agent » **« Lire les variables des conteneurs »**, machine par machine. Sur
une machine déjà enrôlée : fiche d'un service › carte **Liens** › **Ré-enrôler
avec « Lire les variables… »** (ou fiche › **Ré-enrôler**), puis rejouez la
ligne sur la machine. L'agent ne garde que les noms des autres conteneurs de la
machine : ni variable ni valeur ne quitte la machine ni n'est stockée. Les
valeurs passent par sa mémoire, comme la socket Docker qu'il a déjà. Le détail
est dans `docs/projet/22-fonctionnement.md` (« Les liens de l'environnement »).

### Mettre à jour les agents depuis Kagu

Une fois le serveur à jour, les autres machines se mettent à jour **depuis la
fiche**, sans y entrer. Le serveur n'envoie que **sa propre version**, signée :

```sh
# Sur le serveur : télécharger la version (Télécharger, ci-dessus), la vérifier,
# puis l'importer dans la bibliothèque de versions du serveur
# Le dossier doit être lisible par le compte kagu (/tmp/v0.6.0, pas /root/…)
kagu release verify kagu-linux-amd64          # dans le dossier de la version
runuser -u kagu -- kagu release import /tmp/v0.6.0
```

Il faut un binaire qui embarque la clé de version (la première version
signée, pas la `v0.0.1`) : sans elle, la fiche dit que la mise à jour des
agents est coupée (`no_releases`), et chaque machine se met à jour à la main
comme ci-dessus.

`release import <dossier>` lit le dossier d'une version publiée
(`SHA256SUMS`, `SHA256SUMS.minisig` et les binaires `kagu-linux-*`),
vérifie tout avec la clé embarquée, puis le range sous `releases/` dans l'état
de Kagu. Il refuse le dossier entier au moindre écart (signature, binaire
manquant ou différent de la somme signée) et ne laisse rien en route ; le
refaire est sans effet. Il ne demande ni `serve` arrêté ni jeton, et
s'exécute sous le compte du service pour que les fichiers lui appartiennent.

Puis, pour chaque machine : Machines → la machine → Agent → **Mettre à jour
l'agent**. Le bouton n'apparaît que si l'agent est en ligne, a le droit
`agent.update`, et si sa version n'est pas celle du serveur ; sinon la fiche
en donne la raison (version plus récente, rien d'importé pour cette
architecture, droit manquant…). L'agent télécharge le binaire, **revérifie
lui-même la signature avec sa propre clé**, l'éprouve (`kagu version`),
écrit le marqueur d'attente de confirmation, bascule le lien `bin/current`, puis
s'arrête avec le code 3 : systemd relance le lanceur. L'ordre devient « fait »
quand l'agent revient en annonçant la nouvelle version **et** que le serveur
l'a acquitté. Il garde la version précédente à côté (`bin/previous`), intacte.

**Une seule mise à jour à la fois**, tous agents confondus : tant qu'une n'est
ni confirmée, ni en échec, ni échue (30 minutes), les autres sont refusées
(`action.update_in_progress`). Pour enchaîner les machines,
`GET /api/agent-updates` (ou la fiche de chaque machine) donne un ordre
conseillé : les machines marquées « à mettre à jour en dernier » (celles qui
portent le chemin des ordres : proxy, VPN…) viennent après les autres. Le
serveur n'en lance aucune tout seul ; on s'arrête au premier échec.

**Un agent installé avant le 22 octobre 2026** a son état dans
`/var/lib/kagu/agent`, et le plus ancien lance encore
`/usr/local/bin/kagu` : sans `bin/current` l'agent refuse l'ordre
(`not_self_updatable`). Une fois par machine, [le déplacement de son
état](#déplacer-létat-de-lagent-installé-avant-le-22-octobre-2026) règle les
deux d'un coup.

### Revenir en arrière automatiquement

Une mise à jour d'agent a **trois minutes** pour se confirmer : le nouvel
agent doit rejoindre Kagu et être acquitté. Sinon, **la machine revient
seule** à la version précédente, sans rien demander au serveur, même si le
nouveau binaire ne démarre pas, plante en boucle, ne se connecte plus ou si le
serveur a disparu. C'est le lanceur stable qui le fait ; il n'a besoin d'aucun
droit de plus que l'agent (aucun `sudo`, aucun root permanent).

| Ce qui arrive | Ce que fait la machine | Ce que le serveur voit |
| --- | --- | --- |
| La nouvelle version ne démarre pas, plante en boucle | Le lanceur compte les plantages, puis à l'échéance rebascule sur la précédente | Run en **échec** (`rolled_back_crash`), événement `action.rolled_back`, alerte « Agent revenu à la version précédente » |
| Elle tourne mais ne rejoint pas le serveur | À l'échéance le lanceur l'arrête, rebascule, et systemd relance | Idem avec `rolled_back_timeout` |
| La version précédente échoue aussi | **Une seule** remise en état : le lanceur s'arrête (code 2), le marqueur dit l'échec, le journal local le crie | Run en échec (`rollback_failed`), alerte **danger**, dès qu'un agent revient |

Ce que ça coûte : un second processus par agent (le lanceur, quelques Mio), une
copie figée du binaire dans `/usr/local/lib/kagu-agent/` qu'il faut
reposer à la main si le lanceur change, et une étape de migration par agent
déjà installé. Une machine éteinte plus de trois minutes juste après la
bascule revient à la précédente à son démarrage.

Le journal de l'unité (`journalctl -u kagu-agent`) dit chaque décision :
`update not confirmed in time`, `update refused, returned to the previous
version`, `the previous version fails too, giving up`.

**Revenir en arrière à la main** : fiche › Agent › **Revenir à la version
précédente** (ordre `agent.rollback`, même droit que la mise à jour). L'agent
éprouve la version d'avant, rebascule et redémarre ; le retour est confirmé
comme une mise à jour, mais s'il échoue la machine n'essaie pas de revenir une
seconde fois : elle le dit. L'agent refuse sans rien changer s'il n'a pas de
version précédente (`no_previous`) ou si elle est celle qui tourne
(`previous_identical`). Sans l'interface, sur la machine :

```sh
sudo -u kagu-agent ln -sfn kagu-v0.2.0 /var/lib/kagu-agent/bin/current   # la précédente
sudo rm -f /var/lib/kagu-agent/update.json                                         # plus rien à confirmer
sudo systemctl restart kagu-agent
```

### Migrer l'agent vers le retour arrière automatique

**Un agent installé avant le 29 octobre 2026 n'a pas le lanceur stable** :
Kagu refuse de lui envoyer une mise à jour (`409
action.rollback_unavailable`) et sa fiche dit « Cette machine doit être migrée
avant d'être mise à jour », avec les lignes ci-dessous (l'interface les produit,
`GET /api/agent-migration`). **Une fois par machine**, depuis un compte non
root qui a `sudo`. Prérequis : l'unité est celle de ce dépôt, avec son
`ExecStart=/var/lib/kagu-agent/bin/current agent …` (voir [Déplacer
l'état](#déplacer-létat-de-lagent-installé-avant-le-22-octobre-2026) sinon).

La fiche de la machine (onglet Agent) donne ce bloc à coller, **téléchargement
et vérification du binaire compris**. Le serveur y écrit l'empreinte du
binaire de chaque architecture, lue dans `SHA256SUMS` de sa bibliothèque,
signature vérifiée au moment où il sert le bloc (version non importée : pas de
bloc). Sur la machine, le binaire est téléchargé par votre compte, copié par
root dans `/run/kagu-migration` (un dossier à root), et **cette copie** est
comparée à l'empreinte ; aucun fichier téléchargé n'est exécuté. Les lignes se
tiennent par `&&` : au premier échec, le bloc s'arrête, avant l'arrêt de
l'agent. Elle le propose **en root, sans `sudo`** quand la machine est un hôte
Proxmox VE (Debian sans `sudo`) ; l'autre variante, avec `sudo`, reste au
choix. Les lignes, avec `sudo` (en root, retirez `sudo` et remplacez
`sudo -u kagu-agent` par `runuser -u kagu-agent --`) :

```sh
# Sur la machine : le binaire de cette version, vérifié, dans /run/kagu-migration
(cd "$(mktemp -d)" &&
base=https://github.com/ldesfontaine/kagu/releases/download/v0.6.0 &&
arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/') &&
curl -fsSL --proto-redir '=https' -O "$base/kagu-linux-$arch" &&
sudo install -d -m 0755 -o root -g root /run/kagu-migration &&
sudo install -m 0755 -o root -g root "kagu-linux-$arch" /run/kagu-migration/kagu &&
case $arch in amd64) digest=<empreinte amd64 de SHA256SUMS> ;; arm64) digest=<empreinte arm64 de SHA256SUMS> ;; *) false ;; esac &&
echo "$digest  /run/kagu-migration/kagu" | sha256sum -c -) &&
sudo systemctl stop kagu-agent.service &&
sudo install -d -m 0755 -o root -g root /usr/local/lib/kagu-agent &&
sudo install -m 0755 -o root -g root /run/kagu-migration/kagu /usr/local/lib/kagu-agent/kagu-guard &&
sudo -u kagu-agent install -m 0755 /run/kagu-migration/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1 &&
sudo -u kagu-agent ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current &&
sudo sed -i 's|^ExecStart=/var/lib/kagu-agent/bin/current |ExecStart=/usr/local/lib/kagu-agent/kagu-guard guard -state /var/lib/kagu-agent |' /etc/systemd/system/kagu-agent.service &&
systemctl cat kagu-agent.service | grep '^ExecStart=' &&
sudo systemctl daemon-reload &&
sudo systemctl start kagu-agent.service
```

(`v0.0.1` : le numéro que `kagu version` affiche pour ce binaire.) La
ligne `sed` garde les options de l'agent (`-ca-file`…) ; la
rejouer ne change rien. N'ajoutez **pas** de lien `bin/previous` à la main : il
naît à la première mise à jour.

**Vérifier.** `systemctl cat kagu-agent.service | grep '^ExecStart='` doit
montrer `…/kagu-guard guard -state … agent -state …` (une seule ligne, sinon
un drop-in redéfinit `ExecStart=`) ; `journalctl -u kagu-agent -n 20` doit
dire `agent starting` puis `connected` ; la fiche de la machine dit « Retour
arrière automatique : Oui ».

**Annuler la migration.**

```sh
sudo systemctl stop kagu-agent.service
sudo sed -i 's|^ExecStart=/usr/local/lib/kagu-agent/kagu-guard guard -state /var/lib/kagu-agent |ExecStart=/var/lib/kagu-agent/bin/current |' /etc/systemd/system/kagu-agent.service
sudo systemctl daemon-reload
sudo systemctl start kagu-agent.service
sudo rm -r /usr/local/lib/kagu-agent
```

L'agent redevient comme avant : plus de retour arrière, donc plus de mise à
jour depuis l'interface (il faut migrer de nouveau).

**Le niveau label demande des agents à jour ; mettez à jour le serveur d'abord, puis les agents.**
Un agent plus ancien ne transmet pas les labels : un conteneur étiqueté reste rattaché par son projet Compose ou
par son nom (ou non déclaré) tant que son agent n'est pas mis à jour ; un
agent à jour contre un serveur plus ancien fonctionne, le serveur ignore ce
qu'il ne connaît pas. À la mise à jour de l'agent, un conteneur étiqueté passe
au niveau « label » au rapport suivant ; un label faux ou mal formé le rend
« label orphelin », sans repli.

**Les plans de VM demandent des agents à jour, des deux côtés.** L'agent de
l'**hôte** doit connaître l'ordre `backup.produce` (un agent plus ancien le
refuse, `unknown_kind` : « plus ancien que Kagu ») : mettez-le à jour comme
les autres. L'agent de la **destination** doit être en **v0.2.0 ou plus** :
avant, `backup.prune` ignore le préfixe du plan et n'élague que
`kagu-…`, donc un plan de VM y élaguerait les sauvegardes de la **base**
avec son propre nombre à garder. Le serveur le refuse avant tout ordre
(`backup.destination_agent_outdated`, qui vaut aussi pour une version qui ne se
lit pas, comme `dev`) ; le plan de la base, lui, part vers n'importe quel agent.

**L'ordre : le serveur d'abord, puis les agents.** Ce que le code garantit :

| Situation | Effet |
| --- | --- |
| Agent plus ancien que le serveur, même protocole | Accepté. Le serveur ignore les sections du signal que l'agent n'envoie pas, et lui répond dans l'ancien format de refus |
| Agent du protocole 2 (d'avant l'enveloppe v2) | Accepté, en ligne, mais il ne reçoit qu'`agent.update` : tout autre ordre est refusé avant l'envoi (`409 action.agent_outdated`). Mettez-le à jour. Cette exception disparaît à la version suivante |
| Agent d'un autre protocole | Refusé, `426 protocol_unsupported` : il reste hors ligne. Un agent récent s'arrête (code 2) et dit d'installer le même binaire que sur la machine Kagu ; un agent du protocole 1 réessaie sans fin |
| Commande du serveur inconnue de l'agent | Ignorée, une ligne `unknown command` au journal de l'agent |
| Champ JSON inconnu dans ce que l'agent envoie | Ignoré par le serveur |
| Serveur redémarré | Les agents se reconnectent seuls ; l'interface et les flux aussi |
| Identité | Gardée : une mise à jour ne demande jamais de ré-enrôler, sauf une fois, pour les ordres (ci-dessous) |
| Volumes Docker (`volumes`, `volumes_complete` dans le signal) | Un agent plus ancien n'en envoie pas : l'inventaire des sauvegardes ne montre aucun volume de sa machine tant qu'il n'est pas mis à jour. Un serveur plus ancien ignore le champ d'un agent plus récent |

**Les ordres signés demandent un ré-enrôlement, une fois.** Un agent enrôlé
avant eux n'a pas épinglé la clé de Kagu : il observe comme avant, mais
refuse chaque ordre (`server_key_missing`), et la carte « Ordres » de sa
fiche le dit. Ré-enrôlez-le (fiche › **Ré-enrôler**, puis la ligne
d'installation sur la machine, `identity.json` supprimé) pour qu'il reçoive
la clé.

**Le protocole 2 (#146) se passe d'un coup.** Chaque requête de l'agent
annonce sa version (`Kagu-Agent-Protocol: 2`) et le serveur refuse
toute autre : il n'y a **pas de négociation**. La preuve de l'agent a changé
(plus de défi à demander, `/agent/challenge` n'existe plus) : un agent
d'avant ne se connecte plus à un serveur à jour, et inversement. Mettez à
jour le serveur, puis le binaire de chaque agent, sans rien ré-enrôler :
l'identité se garde. Entre les deux, la machine est hors ligne. Au sein
d'un même protocole, rien n'empêche un agent plus récent que le serveur,
mais ce cas n'est pas garanti. La colonne Agent de la
page Machines affiche la version de chaque agent ; tant qu'elle reste
`v0.0.1`, elle ne distingue pas deux builds. `kagu version` sur la
machine donne le commit.

**mcp-maison** se met à jour à part : remplacez la ligne `image:` de son
`compose.yml` par celle du `compose.mcp-maison.yml` de la nouvelle version
de Kagu, puis `docker compose pull && docker compose up -d`.

### Déplacer l'état de l'agent (installé avant le 22 octobre 2026)

Avant cette date, l'état de l'agent était dans `/var/lib/kagu/agent`. Sur
la machine Kagu, ce dossier est sous celui du compte `kagu`, qui
pouvait donc le renommer ou remplacer `identity.json` (les droits de l'agent,
la clé du serveur qu'il a épinglée). L'état vit maintenant dans
`/var/lib/kagu-agent`, à root en `0700` (puis au compte `kagu-agent`,
[plus bas](#passer-un-agent-installé-en-root-sous-son-compte)). **Une fois par
machine, en root.** L'identité, la clé, les droits et le rang des ordres sont gardés : pas
de ré-enrôlement. Sur la machine Kagu, le nouveau binaire voit tant que
l'état n'est pas déplacé un dossier au-dessus qui appartient à un autre
compte : il ne garde que `observe` (journal : `state dir is not safe`). C'est
déjà le seul droit qu'a par défaut cet agent ; un agent qui en avait d'autres
les retrouve au redémarrage suivant le déplacement. Sur les autres machines,
l'ancien dossier était à root : rien ne se coupe, mais le déplacement reste à
faire.

Si le compte `kagu` du serveur a pu être compromis avant le déplacement,
ne gardez pas l'ancien état : ré-enrôlez la machine (fiche › **Ré-enrôler**).

```sh
systemctl cat kagu-agent | grep '^ExecStart='   # notez les options de la ligne
systemctl stop kagu-agent
test -d /var/lib/kagu/agent && test ! -L /var/lib/kagu/agent && test ! -e /var/lib/kagu-agent \
  && mv /var/lib/kagu/agent /var/lib/kagu-agent \
  && chown root:root /var/lib/kagu-agent && chmod 0700 /var/lib/kagu-agent
find /var/lib/kagu-agent ! -user root     # ne doit rien afficher
```

Sur une machine déjà passée sous son compte dédié, l'état est à
`kagu-agent` : `find … ! -user kagu-agent` ne doit rien afficher.

Les `test` arrêtent la ligne si l'ancien état est un lien (`chown` et `chmod`
suivraient sa cible, qu'un autre compte aurait choisie) ou si le nouveau
existe déjà (`mv` rangerait l'ancien dedans). `find` ne doit rien afficher :
un fichier qui n'est pas à root veut dire que l'état a été remplacé. Dans les
deux cas, ne gardez pas l'ancien état : ré-enrôlez la machine. L'agent le
refuserait de toute façon (`identity.json` d'un autre compte : `state dir is
not safe`).

Puis le binaire de l'agent, `v0.0.1` étant ce que `kagu version` affiche.
Les liens de `bin/` sont relatifs : ils ont suivi le déplacement.

- **Une autre machine, dont l'agent lançait déjà `…/bin/current`** : le lien
  `/usr/local/bin/kagu`, qui visait l'ancien chemin, doit viser le
  nouveau.

  ```sh
  ln -sfn /var/lib/kagu-agent/bin/current /usr/local/bin/kagu
  ```

- **Une autre machine, dont l'agent lançait `/usr/local/bin/kagu`** (pas
  de `bin/`) :

  ```sh
  install -D -m 0755 /usr/local/bin/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1
  ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
  ln -sfn /var/lib/kagu-agent/bin/current /usr/local/bin/kagu
  ```

- **La machine Kagu** : sa copie du binaire dans `bin/`, **sans** le lien
  `/usr/local/bin/kagu` (c'est le binaire du serveur), et plus de drop-in.

  ```sh
  install -D -m 0755 /usr/local/bin/kagu /var/lib/kagu-agent/bin/kagu-v0.0.1
  ln -sfn kagu-v0.0.1 /var/lib/kagu-agent/bin/current
  rm /etc/systemd/system/kagu-agent.service.d/machine-kagu.conf
  ```

Enfin la nouvelle unité (`-state` et `ExecStart` y sont déjà ceux du nouveau
chemin), sans la démarrer encore. **Elle lance le lanceur stable** : posez-le
d'abord (une copie du binaire, à root), sans quoi l'unité ne démarre pas :

```sh
install -d -m 0755 -o root -g root /usr/local/lib/kagu-agent
install -m 0755 -o root -g root /var/lib/kagu-agent/bin/kagu-v0.0.1 /usr/local/lib/kagu-agent/kagu-guard
install -m 0644 docs/installation/kagu-agent.service /etc/systemd/system/kagu-agent.service
# Les options notées au début (-ca-file, -docker-socket), en fin de ligne, par exemple :
sed -i 's|^ExecStart=.*|& -ca-file /etc/ssl/ca-interne.pem|' /etc/systemd/system/kagu-agent.service
systemctl cat kagu-agent | grep '^ExecStart='   # le nouveau chemin, et les mêmes options qu'avant
systemctl daemon-reload
```

**Cette unité lance l'agent sous `kagu-agent`** : son état est encore à
root, il le refuserait (code 2, `agent.state_denied`). Ne la démarrez pas
avant d'avoir suivi [Passer un agent installé en root sous son
compte](#passer-un-agent-installé-en-root-sous-son-compte) (à partir de
`useradd`) ou, pour garder root, [Garder l'agent en
root](#garder-lagent-en-root) (le drop-in `root.conf`, puis `systemctl start
kagu-agent` et `journalctl -u kagu-agent -n 20` : `identity loaded`,
`connected`, pas de `state dir is not safe`). Sans option sur l'ancienne ligne,
sautez le `sed`. Un autre
drop-in qui redéfinit `ExecStart=` (le `grep` en montre alors plusieurs) se
corrige de la même façon : son chemin devient
`/var/lib/kagu-agent/bin/current … -state /var/lib/kagu-agent`. Les drop-ins `droits.conf`
(`ReadWritePaths=` d'un droit qui écrit ailleurs) restent valables. Ailleurs
que sur la machine Kagu, `/var/lib/kagu` est maintenant vide :
`rmdir /var/lib/kagu` (il refuse s'il reste quelque chose).

### Passer un agent installé en root sous son compte

Une machine dont l'agent a été installé avant le 22 octobre 2026 tourne en
root. L'installation recommandée est maintenant le compte dédié
`kagu-agent` (voir [le groupe `docker` équivaut à
root](#le-groupe-docker-équivaut-à-root) pour ce que cela change et ne change
pas). **Une fois par machine, en root, la machine Kagu comprise.** À faire
après [Déplacer l'état de l'agent](#déplacer-létat-de-lagent-installé-avant-le-22-octobre-2026)
si l'état est encore dans `/var/lib/kagu/agent`. L'identité, les droits et
le rang des ordres sont gardés : **pas de ré-enrôlement**. Pour rester en root :
[Garder l'agent en root](#garder-lagent-en-root).

```sh
systemctl cat kagu-agent | grep '^ExecStart='   # notez les options (-ca-file, -docker-socket)
systemctl stop kagu-agent

# Le compte, et son groupe docker s'il y a Docker (rejouée : « already exists », ignorez)
useradd --system --home-dir /var/lib/kagu-agent --shell /usr/sbin/nologin kagu-agent
getent group docker >/dev/null && usermod -aG docker kagu-agent

# Son état : tout ce qu'il contient devient au compte
test ! -L /var/lib/kagu-agent && chown -hR kagu-agent:kagu-agent /var/lib/kagu-agent

# La racine des services, si docker.deploy ou docker.update : sans -R
# (une racine de -root-dir : son chemin à la place de /srv/workspace)
test -d /srv/workspace && test ! -L /srv/workspace && chown -h kagu-agent:kagu-agent /srv/workspace
test -e /srv/workspace/.kagu && chown -h kagu-agent:kagu-agent /srv/workspace/.kagu
# Chaque service déployé par Kagu (ls /srv/workspace) : blog et site2 ici.
# Un service qui est un lien est sauté : chown passerait par lui.
for project in blog site2; do
  dir="/srv/workspace/$project"
  test -d "$dir" && test ! -L "$dir" || continue
  chown -h kagu-agent:kagu-agent "$dir" "$dir/compose.yml"
  test -e "$dir/.env" && chown -h kagu-agent:kagu-agent "$dir/.env"
  test -d "$dir/data" && chown -h kagu-agent:kagu-agent "$dir/data"
done

# Le dossier des sauvegardes (backup.receive) : tout ce qu'il contient vient de l'agent
test ! -L /srv/backups && chown -hR kagu-agent:kagu-agent /srv/backups
# Chaque dossier de files.write : le dossier lui-même, pas son contenu
test ! -L /opt/site && chown -h kagu-agent:kagu-agent /opt/site

# Le lien /usr/local/bin/kagu qui mène dans l'état de l'agent, s'il existe (jamais le binaire du serveur)
case "$(readlink -f /usr/local/bin/kagu)" in /var/lib/kagu-agent/*) rm /usr/local/bin/kagu ;; esac

# Le lanceur stable que l'unité lance, s'il n'est pas posé (« Migrer l'agent »)
test -x /usr/local/lib/kagu-agent/kagu-guard || { install -d -m 0755 -o root -g root /usr/local/lib/kagu-agent && install -m 0755 -o root -g root /var/lib/kagu-agent/bin/current /usr/local/lib/kagu-agent/kagu-guard; }

# L'unité (sous le compte). S'il y avait des options à reporter, décommentez le sed
install -m 0644 docs/installation/kagu-agent.service /etc/systemd/system/kagu-agent.service
# sed -i 's|^ExecStart=.*|& -ca-file /etc/ssl/ca-interne.pem|' /etc/systemd/system/kagu-agent.service
systemctl cat kagu-agent | grep '^ExecStart='
systemctl daemon-reload && systemctl start kagu-agent
journalctl -u kagu-agent -n 20
```

Le journal doit dire `agent running as` avec `kagu-agent`, puis `identity
loaded` et `connected`, et **pas** `state dir is not safe` ni `rights not
exercisable`. La fiche de la machine dit « Compte : kagu-agent » et aucun
droit n'y est « indisponible ». Adaptez la liste à l'agent : les noms de la
boucle `for` sont vos services, un `chown` par dossier de `files.write`, rien
pour un droit que l'agent n'a pas.

**Aucune ligne ne suit un lien**, et la procédure se rejoue sans risque (sur
une machine déjà passée, elle ne change rien) : `chown -h` change le lien
lui-même, `chown -hR` ne descend dans aucun, et un dossier qui est un lien est
sauté (`test ! -L`). Un dossier ainsi sauté reste à son propriétaire : la
fiche le dira (`path_denied`). Un dossier de sauvegardes sur un montage NFS
(`root_squash`) ou CIFS refuse `chown` : donnez-le au compte du côté du serveur
de fichiers, ou par les options du montage (`uid=`, `gid=`).

**Pourquoi pas `chown -R /srv/workspace`.** Le dossier `data/<unité>` d'un
service appartient souvent à l'UID du conteneur (Postgres : 999) : le reprendre
casserait le service. L'agent n'a besoin que d'**écrire** ce qu'il réécrit (le
dossier du service, `compose.yml`, `.env` par renommage, `data/` pour y créer
une unité de plus) et de **lire** l'`.env` (Compose le lit, l'agent s'en sert
pour masquer sa sortie). `data/<unité>` reste à qui il est. Si votre
`compose.yml` lit d'autres fichiers du dossier du service (`env_file:`,
`include:`), le compte de l'agent doit pouvoir les lire.

**Pourquoi le lien `/usr/local/bin/kagu` s'en va.** Root qui lancerait
`kagu` exécuterait `bin/current`, que le compte de l'agent peut
remplacer : sur une machine sans Docker, une escalade. Le test du `readlink`
ne retire qu'un lien qui mène dans l'état de l'agent ; sur la machine
Kagu, `/usr/local/bin/kagu` est un fichier, le binaire du serveur, et
il reste. Pour une commande sur le binaire de l'agent, sous son compte :
`runuser -u kagu-agent -- /var/lib/kagu-agent/bin/current version`.

**Les identifiants d'un registre privé** se refont sous le compte :
`runuser -u kagu-agent -- docker login <registre>`. Ceux de
`/root/.docker/config.json` ne lui servent pas, et un `credsStore` de root ne se
copie pas. Le greffon `docker compose` doit être installé pour le système, pas
dans `/root/.docker/cli-plugins`.

**Revenir en root** : le drop-in de [Garder l'agent en
root](#garder-lagent-en-root), `systemctl daemon-reload && systemctl restart
kagu-agent`. `StateDirectory=` repasse l'état à root, récursivement ; les
dossiers des droits (services, sauvegardes) restent au compte `kagu-agent`,
que root lit et écrit sans difficulté. Pour ne rien laisser au compte : les
mêmes `chown -h`, à `root:root`, puis `userdel kagu-agent`.

## Sauvegarder et restaurer

**La sauvegarde intégrée.** **Sauvegardes** envoie chaque
nuit (après 3 h, heure du serveur ; `night_hour` de `config.toml` la change)
un instantané chiffré de la base, avec
`secret.key` (pas `server.key`, voir plus bas), à l'agent d'une **autre machine**. Kagu n'en
garde aucune copie. Trois gestes, dans l'ordre :

1. **Créer la clé** : une phrase de passe d'au moins 16 caractères, saisie
   deux fois. Kagu ne la garde pas ; sans elle, aucune sauvegarde ne se
   relit. Gardez-la dans un coffre, **pas à côté des sauvegardes**.
2. **Ajouter une destination** : une machine dont l'agent a été enrôlé avec le
   droit « Recevoir des sauvegardes », dans un dossier, celui du droit ou un
   sous-dossier (voir [Ajouter une machine](#ajouter-une-machine) ; le droit se
   change par un ré-enrôlement). L'unité de l'agent doit autoriser ce dossier
   (`ReadWritePaths=`, étape 4 de [Ajouter une machine](#ajouter-une-machine)) ;
   sans cela l'ordre échoue avec `path_unwritable`.
3. **Ajouter un plan** de source « La base de Kagu » (son sujet est
   `database`, il n'y en a qu'un) : la destination et le nombre de sauvegardes
   à garder (14 par défaut). « Sauvegarder maintenant » en lance une tout de
   suite.

Sur la destination, chaque sauvegarde est un fichier
`kagu-AAAAMMJJ-HHMMSS.tar.age`, à côté de
`kagu-key-<empreinte>.age`, la clé privée **scellée par la phrase**.
L'agent vérifie ce qu'il a écrit (taille, somme, en-tête `age`) et la page dit
l'état du dernier ordre ; il ne déchiffre rien, il n'a pas la clé. Les clés
déposées ne sont jamais effacées par l'élagage. Remplacer la clé ne rend pas
les anciennes sauvegardes illisibles : chacune a sa clé à côté d'elle, mais il
faut garder l'ancienne phrase.

La même page sauvegarde aussi les VM et les conteneurs d'un hôte Proxmox,
par des plans qui ont une machine pour source : [Sauvegarder des VM
Proxmox](#sauvegarder-des-vm-proxmox).

Les méthodes ci-dessous (`sqlite3 .backup`, `tar`) restent comme secours, et
pour ce que la sauvegarde intégrée ne couvre pas (la configuration, l'identité
des agents). Les services déployés (`data/`, `.env`) viendront avec le
déploiement.

### Quoi

| Où | Quoi | Perte |
| --- | --- | --- |
| Serveur, `state_dir` | `kagu.db` (avec `-wal` et `-shm` tant qu'il tourne) | Tout : machines, historique, sondes, tâches, alertes, page de statut, réglages de l'interface (langue, seuils des alertes, rappel des alertes de danger, relais d'e-mails mot de passe compris, fin de support), jetons d'API et authentification, et le journal d'audit (Journal : qui a fait quoi, un an), que les canaux « Recevoir le journal » (Paramètres → Notifications → Canaux) reçoivent aussi : cochez-en un, une base effacée n'efface plus la trace. `kagu admin` s'y inscrit sous l'uid du pair de la socket (`uid:0`), `kagu secrets forget` sous le compte qui la lance |
| Serveur, `state_dir` | `secret.key` | La clé des secrets de la base : sans elle, la base garde ses données mais perd le mot de passe du relais, l'URL et le secret des canaux, les URL de ping, les jetons des hôtes Proxmox, les mots de passe des dépôts restic (voir [Clé perdue](#clé-perdue)) |
| Serveur, `state_dir` | `server.key` | La clé qui signe les ordres aux agents, tirée au premier démarrage : chaque agent accepte sa moitié publique. Sans elle, `serve` en tire une neuve et **chaque agent refuse les ordres** (`bad_signature`) jusqu'à ce que root y colle `trust set server-key` ([Faire tourner les clés](#faire-tourner-les-clés)) ; l'observation continue. Qui l'a commande toutes les machines : même soin que `secret.key` |
| Serveur | `/etc/kagu/config.toml` | La configuration |
| Chaque machine | `/var/lib/kagu-agent/identity.json` | Sa clé : il faudra ré-enrôler |
| La machine Kagu, si mcp-maison y est | `/srv/workspace/mcp-maison/` : `.env`, `data/mcp/` | Le `.env` (jeton d'API, secret de l'application chez l'IdP), les droits, la base OAuth et le journal de mcp-maison : on les refait, mais chaque personne se reconnecte |

**La base chiffre ses secrets** : les jetons de ping, l'URL et le secret des
canaux d'alerte (un webhook Discord, Slack ou ntfy porte son jeton dans
l'URL), le mot de passe du relais d'e-mails et le secret du jeton de chaque
hôte Proxmox sont chiffrés (AES-256-GCM) avec
la clé de `secret.key`. Les jetons d'enrôlement, les jetons d'API et le mot de
passe de l'interface y sont hachés. Une copie de `kagu.db` seule ne livre
donc plus ces secrets.

**La clé est à côté de la base, pas dedans.** Elle protège une copie de la
base prise seule, pas quelqu'un qui lit tout `state_dir` : gardez-la `0600`,
au compte du service (le serveur refuse une clé que d'autres comptes peuvent
lire). Ce qui reste en clair : la cible d'une sonde (des identifiants mis
dans l'adresse), les extraits de journaux d'un arrêt anormal, le corps des
pings.

### Sauvegarder

**La clé, une fois, à part.** `secret.key` ne change pas tant qu'on ne la
remplace pas ni ne la fait tourner (après `secrets rotate`, sauvegardez la
neuve) : copiez-la une fois dans un gestionnaire de mots de passe ou un
coffre, **pas à côté des sauvegardes de la base** (qui perdraient leur
intérêt). La sauvegarde à chaud ci-dessous ne la contient pas ; la sauvegarde
à froid (`tar` du dossier) l'inclut, protégez-la comme un secret.

```sh
cat /var/lib/kagu/secret.key /var/lib/kagu/server.key
```

`server.key` n'est pas dans la sauvegarde chiffrée de la base (la copie à la
main ci-dessus reste possible) : après une restauration,
`serve` en tire une neuve (voir [Restaurer une sauvegarde chiffrée](#restaurer-une-sauvegarde-chiffrée)).

La base est en mode WAL : copier `kagu.db` seul pendant que `serve`
tourne donne une copie incomplète. Deux façons sûres.

**À chaud**, avec le client `sqlite3` (`apt install sqlite3`), sous le
compte du service :

```sh
runuser -u kagu -- sqlite3 /var/lib/kagu/kagu.db \
  ".backup '/var/lib/kagu/kagu-$(date +%F).db'"
```

Vérifié avec le client `sqlite3` 3.45, service en marche : copie
cohérente, `PRAGMA integrity_check` à `ok`, puis restaurée comme ci-dessous.

**À froid** :

```sh
systemctl stop kagu
tar -C /var/lib -czf /root/kagu-$(date +%F).tar.gz kagu
systemctl start kagu
```

### Exporter l'annuaire

`kagu export` écrit l'annuaire déclaré (projets, services, sondes,
tâches, clés ignorées) en YAML, à relire, versionner dans Git ou comparer :

```sh
kagu export -config /etc/kagu/config.toml > kagu.yaml
```

La commande n'ouvre pas la base : lancée en root ou sous le compte du service
(`runuser -u kagu -- kagu export …`), elle ne crée donc pas de
fichier `-wal` au nom de root. Le fichier écrit se place où votre compte peut
écrire : avec `-o` sous le compte du service, le dossier doit lui appartenir
(il échoue sinon) ; la redirection `>` écrit avec vos droits. `-o` écrit en
0600.

La commande **demande le fichier au serveur qui tourne**, par la socket
`state_dir/control.sock` (0600, créée au démarrage de `serve`, retirée à son
arrêt) : serveur arrêté, elle répond que le serveur ne tourne pas et sort en
`1`. Sans `-o`, le fichier va sur la sortie standard. Un second `serve` sur le
même `state_dir` n'a pas de socket (le premier garde la sienne) : un `WARN`,
et il tourne sans elle. `state_dir` ouvert au groupe ou aux autres : `serve`
**ne démarre pas** et dit `chmod 700 <state_dir>`. Le coût : un `serve` qui
tournait avec un `state_dir` trop ouvert s'arrête à la mise à jour ; ce qu'on
y gagne, c'est que le secours de root ([Accès
perdu](#accès-perdu--sudo-kagu-admin)) ne manque jamais en silence. La
socket sert l'annuaire au compte du service ou à root, et les gestes
`admin` à root seul : l'uid du pair, lu par le noyau (`SO_PEERCRED`), jamais
son groupe. Le bouton « Exporter » de l'onglet Annuaire donne le même
fichier.

**Ce n'est pas une sauvegarde.** Le fichier ne contient ni historique, ni
mesures, ni canaux, ni pages de statut, ni réglages, et aucun secret : un jeton
de tâche s'y lit `token: {secret: kept}`, pas sa valeur. Il ne remplace ni
`kagu.db` ni `secret.key`. La socket n'est pas à sauvegarder : `serve` la
recrée. L'unité systemd ne change pas.

**Avec propositions.** `kagu export -propose` ajoute à la fin du fichier
ce que les conteneurs non déclarés laissent deviner : un service par projet
Compose ou par conteneur, sans `id`, précédé d'un commentaire « Proposé depuis
des conteneurs non déclarés : relisez avant apply », et les unités qui manquent
à un projet déjà déclaré. Rien n'est écrit dans l'annuaire. Relisez, corrigez
ce qui doit l'être, puis passez par `apply` comme pour tout fichier ; sans
`-propose`, le fichier est celui d'avant.

```sh
kagu export -config /etc/kagu/config.toml -propose > propose.yaml
kagu apply -config /etc/kagu/config.toml -dry-run propose.yaml
```

Un conteneur dont le label vise une unité qui n'existe pas, ou dont le label
est mal formé (« label orphelin ») n'est pas proposé : on corrige le label.

### Étiqueter un conteneur

Un conteneur se rattache à une unité déclarée par deux labels, sans projet
Compose ni nom à garder. Le préfixe est celui du produit (`kagu.` ici) ;
l'identifiant du service se lit dans l'export (`svc_…`, ligne `id`),
et l'unité porte le nom que le service lui donne :

```yaml
services:
  app:
    image: nginx:1.27
    labels:
      kagu.service: svc_0123456789abcdef
      kagu.unit: app
```

Le label ne crée rien : le service et l'unité doivent déjà être déclarés **sur
la machine où tourne le conteneur**, et l'unité doit être un conteneur (pas un
binaire). Sinon le conteneur reste non déclaré, avec le motif (« label
orphelin ») sur sa fiche et dans la liste des non déclarés, et ne se rattache
ni par son projet Compose ni par son nom. Un label mal écrit en fait autant :
une clé en majuscules (`kagu.Service`), une valeur de plus de 255 octets ou
qui contient un caractère de contrôle, un identifiant qui n'est pas de la forme
`svc_` suivi de 16 hexadécimaux, un nom d'unité illisible. Le motif dit « mal
formé : clé en minuscules, valeur de 255 octets au plus » ; corrigez le label. L'agent ne transmet au serveur que
les labels qui commencent par le préfixe ; ceux de Traefik et de Compose
restent sur la machine.

### Appliquer un fichier

`kagu apply` rejoue un fichier comme celui de `export` : ce que vous
y avez changé (une version, le nom d'une sonde, un service ajouté) est écrit
dans l'annuaire, **par les mêmes gestes que l'interface**, pour que les
agents reçoivent leurs sondes et que le rattachement des conteneurs se refasse.

```sh
kagu apply -config /etc/kagu/config.toml kagu.yaml
```

La commande montre d'abord le plan, puis demande confirmation :

```
Plan pour kagu.yaml (sha256:1a2b3c4d…)
  + projet docs
  ~ service app-1/wiki (svc_7f3k…)
      units[app].version : 2.4.0 → 2.4.1
  ~ sonde wiki-http : interval 1m → 30s
  - sonde old-check (a1b2…) — emporte 1204 essais, 80 jours
  = 14 inchangés · 3 hors fichier, gardés (-prune pour les supprimer)
Appliquer ces changements ? [o/N]
```

| Option | Effet |
| --- | --- |
| `-dry-run` | Montre le plan et s'arrête : rien n'est écrit |
| `-yes` | Confirme sans poser la question. **Obligatoire sans terminal** (un script, un cron) : sans lui et sans terminal, la commande refuse |
| `-prune` | Supprime aussi ce que le fichier ne nomme pas. Sans lui, ces objets sont gardés et comptés « hors fichier ». Ne supprime jamais une machine ; refuse de supprimer un service, une sonde ou une tâche qu'un composant de la page de statut montre (détachez-le d'abord) |

- **Le serveur doit tourner**, comme pour `export` : sinon la commande le dit
  et sort en `1`.
- **L'`id` rattache l'entrée à son objet.** Renommer une sonde en gardant son
  `id` la renomme, avec son historique ; retirer l'`id` d'une entrée la rattache
  par son nom. Un `id` qui n'existe pas est refusé, pour qu'un copier-coller ne
  crée pas un doublon sans que vous le sachiez. Une entrée sans `id` ni objet de
  ce nom est une création.
- **Un fichier refusé n'écrit rien**, et la commande liste tous les refus avec
  leur ligne (sortie `2`). `token: {secret: kept}` garde le jeton du serveur ;
  une tâche créée reçoit un jeton que le serveur tire, à lire dans l'interface.
- **Pas une transaction.** Si un changement est refusé au milieu, les
  précédents sont écrits et la commande dit lequel s'est arrêté et pourquoi ;
  corrigez puis **relancez la même commande** : ce qui est écrit ressort
  « inchangé ». Si l'annuaire est modifié dans l'interface pendant que vous
  lisez le plan, la commande montre le nouveau plan et redemande, une fois. Avec
  `-yes`, personne n'a lu ce nouveau plan : il est montré, rien n'est écrit, et
  la commande sort en `1` : relancez-la.
- **Le journal.** Chaque fichier appliqué laisse une ligne (qui, quand, quelle
  empreinte, le plan, comment ça s'est fini), lisible sous Services, Annuaire,
  « Journal des fichiers ». Elle ne contient ni le fichier ni aucun secret, et
  elle est dans `kagu.db` : la sauvegarde de la base la garde.
- **Codes de sortie** : `0` appliqué ou rien à changer, `2` fichier refusé,
  plan non confirmé ou option inconnue, `1` erreur (serveur absent, application
  arrêtée, annuaire changé sous `-yes`).

### Restaurer

```sh
systemctl stop kagu
rm -f /var/lib/kagu/kagu.db-wal /var/lib/kagu/kagu.db-shm
install -m 0600 -o kagu -g kagu kagu-2026-10-10.db /var/lib/kagu/kagu.db
systemctl start kagu
```

Posez aussi la clé avec la base, en `0600` pour `kagu` : sans elle, le
serveur refuse de démarrer (la base contient des secrets chiffrés).

```sh
install -m 0600 -o kagu -g kagu secret.key /var/lib/kagu/secret.key
```

La clé doit être celle de la base restaurée. Une sauvegarde à froid (`tar`)
rend les deux ensemble. Posez `server.key` de même : avec la clé d'avant, les
agents reprennent les ordres sans rien faire ; sans elle, `serve` en tire une
neuve que chaque machine accepte par `kagu agent trust set server-key`, sans
ré-enrôler (voir [Restaurer une sauvegarde chiffrée](#restaurer-une-sauvegarde-chiffrée)).

```sh
install -m 0600 -o kagu -g kagu server.key /var/lib/kagu/server.key
```

Retirez les `-wal` et `-shm` de l'ancienne base avant de poser la copie :
SQLite les rejouerait sur elle. Une base plus ancienne que le binaire est
migrée au démarrage.

Les agents gardent leur identité : ceux que la copie connaît se
reconnectent seuls. Une machine enrôlée après la sauvegarde est refusée
(« Kagu ne reconnaît plus cette machine ») : ré-enrôlez-la.

### Remplacer une machine perdue

Sur la fiche d'une machine **hors ligne**, « Remplacer par une autre machine »
(niveau 3 : le nom de la machine perdue se tape). Les services passent sur la
machine choisie, dans le même dossier ; chacun retrouve `data/` et `.env` depuis
le dépôt de l'ancienne machine, puis est redéployé **sans tirer aucun secret**.

| Règle | Détail |
|---|---|
| Machine qui prend la place | Elle n'a ni service ni sauvegarde externe : sinon refusé. |
| Machine perdue | Elle ne répond plus : sinon refusé. |
| Dossier du service | Absent de la nouvelle machine : sinon refusé, rien n'est écrit. |
| Autre chemin | Une modification (`PUT`, `apply`) ne change plus la machine d'un service. |
| Clé du serveur | Chaque machine dont l'agent n'a pas la clé reçoit sa ligne `agent trust set server-key` (jamais `add`). |

### Restaurer la machine Kagu sur une machine neuve

La machine Kagu elle-même se remplace sur la machine neuve, en root :
`curl … | sudo sh -s -- --restore`, ou `sudo kagu setup --restore`. Il faut une
destination externe S3 qui porte la base (case « la base » cochée).

| Question | Réponse |
|---|---|
| Adresse du stockage | `https://hôte/seau`, suivie de `/préfixe` s'il a été changé. |
| Région, clé d'accès, clé secrète | Celles de la machine Kagu chez cette destination. |
| Clé de secours | Celle montrée une fois à la création de la destination. |
| Phrase de la base | Demandée seulement si elle a été choisie à la main. |

`setup` liste les dépôts, prend celui de la machine Kagu (son nom finit par
`-local`), pose la base et `secret.key` de la dernière archive, démarre `serve`
(qui tire une `server.key` **neuve**), enrôle l'agent local et pose la clé neuve
dans sa politique (`trust set`), puis remplace la machine Kagu : ses services
retrouvent `data/` et `.env`, puis repartent sans secret tiré.

| Cas | Ce qu'il reste à faire |
|---|---|
| Une seule machine | Rien : aucune ligne `trust`. |
| D'autres machines | `setup` imprime, par machine, `sudo kagu agent trust set server-key <clé>`. Collée, elle montre l'empreinte : comparez-la à `sudo kagu secrets server-key` lancé **sur la machine Kagu**, jamais à un écran. |
| Destination SFTP | Non prise en charge par `setup --restore` : restaurez la base à la main (ci-dessous). |

### Restaurer une sauvegarde chiffrée

Hors ligne, `serve` arrêté, sur n'importe quelle machine qui a le binaire et
les deux fichiers de la destination : l'archive
`kagu-AAAAMMJJ-HHMMSS.tar.age` et la clé `kagu-key-<empreinte>.age`
de la **même** sauvegarde.

Plusieurs `kagu-key-<empreinte>.<n>.age` à côté de la clé : la destination
a reçu, sous la même empreinte, une clé qui différait de celle qu'elle gardait
(anomalie, ligne `WARN` dans le journal de l'agent). Elle les garde toutes ; la
bonne est celle que **votre** phrase ouvre.

```sh
systemctl stop kagu
kagu backup restore -key kagu-key-0123456789abcdef.age \
  -state /var/lib/kagu kagu-20261021-030000.tar.age
```

La phrase de passe se lit sur l'entrée standard (une ligne, jamais en
argument ; elle s'affiche à la frappe si l'entrée est un terminal). Le dossier
`-state` doit être **vide ou absent** (créé en `0700`) : la commande ne
restaure jamais par-dessus une base. Elle écrit `kagu.db` et `secret.key`
en `0600`, rien d'autre, et rien n'apparaît sous son nom définitif
tant que l'archive n'est pas lue jusqu'au bout. Puis :

```sh
chown -R kagu:kagu /var/lib/kagu
systemctl start kagu
```

Une archive faite avant ce changement porte encore `server.key` : la commande la
lit sans l'écrire, elle est peut-être volée. Au démarrage, `serve` tire une clé
neuve ; chaque agent refuse les ordres (`bad_signature`) jusqu'à ce que root y
colle `kagu agent trust set server-key <clé>`, sans ré-enrôler. La ligne à
copier se lit sur la fiche de la machine, carte « Ordres » ; `kagu secrets
server-key`, sur la machine Kagu, imprime l'empreinte à comparer.

**Sans Kagu**, avec l'outil [`age`](https://age-encryption.org) seul :

```sh
age -d -o cle.txt kagu-key-0123456789abcdef.age          # demande la phrase
age -d -i cle.txt kagu-20261021-030000.tar.age | tar -x   # kagu.db, secret.key (et server.key, à ne pas poser, dans une archive ancienne)
install -m 0600 -o kagu -g kagu kagu.db secret.key /var/lib/kagu/
shred -u cle.txt
```

`cle.txt` est la clé privée en clair : ne la laissez pas traîner.

#### Une VM Proxmox, sans Kagu

Une VM sauvegardée par un [plan](#sauvegarder-des-vm-proxmox) se restaure sans
Kagu, ni serveur ni base : il faut l'archive
`pve-vm-312-AAAAMMJJ-HHMMSS.tar.age` (le sujet du plan, `-vm-`, le numéro de
la VM, la date en UTC), la clé `kagu-key-<empreinte>.age` **de la même
sauvegarde**, la phrase de passe, et un hôte Proxmox pour la dernière étape. La
clé se descelle comme ci-dessus ; l'archive est un `tar` d'une seule entrée,
l'archive de `vzdump` :

```sh
age -d -o cle.txt kagu-key-0123456789abcdef.age                # demande la phrase
age -d -i cle.txt pve-vm-312-20261024-030000.tar.age | tar -x      # vzdump-qemu-312-2026_10_24-03_00_00.vma.zst
shred -u cle.txt
```

`tar -x` écrit dans le dossier courant un fichier de la taille de l'archive de
la VM : placez-vous sur un disque qui a la place. Sur l'hôte Proxmox, un numéro libre
et un stockage de destination (`local-zfs` est l'exemple) :

```sh
qmrestore vzdump-qemu-312-2026_10_24-03_00_00.vma.zst 312 --storage local-zfs   # une VM
pct restore 311 vzdump-lxc-311-2026_10_24-03_00_00.tar.zst --storage local-zfs  # un conteneur
```

Le nom de l'entrée dit le type : `vzdump-qemu-…vma.zst` est une VM,
`vzdump-lxc-…tar.zst` un conteneur. Proxmox refuse d'écraser une VM qui existe
(`--force` l'y autorise : à ne pas faire sans l'avoir voulu) ; donnez un autre
numéro pour restaurer à côté.

### Clé perdue

Sans `secret.key`, le serveur refuse de démarrer : « `kagu.db` contient
des secrets chiffrés mais `secret.key` est absent de `state_dir` ». Si la clé
est introuvable (aucune copie, aucune sauvegarde à froid), il n'y a pas de
moyen de relire ces secrets. La sortie de secours, serveur arrêté :

```sh
runuser -u kagu -- kagu secrets forget -config /etc/kagu/config.toml
systemctl start kagu
```

Elle écrit une clé neuve et **efface ce que l'ancienne chiffrait** :

| Ce qui est perdu | Ce qu'il faut faire |
| --- | --- |
| Le mot de passe du relais d'e-mails | Le ressaisir sous Paramètres → E-mails |
| L'URL et le secret des canaux d'alerte (webhook, Matrix) | Les canaux sont **désactivés** et vidés : ressaisir l'URL et le secret de chacun, puis le réactiver. Un canal e-mail reste actif mais n'envoie rien tant que le mot de passe du relais n'est pas ressaisi |
| Le jeton de chaque tâche | Chaque tâche reçoit un **nouveau jeton** : l'ancienne URL de ping ne répond plus, remplacez-la dans les crons |
| Le secret du jeton de chaque hôte Proxmox | Il est **vidé** : l'hôte reste déclaré et garde son dernier relevé, mais ne se relit plus (« Proxmox refuse le jeton »). Redéclarez-le avec le même jeton, ou un neuf : Machines → la machine → Hyperviseur → **Modifier** |
| Le code à six chiffres de la connexion | Il est **retiré** : le mot de passe seul ouvre la session. Le reposer sous Réglages → Accès |
| Les mots de passe des dépôts restic | Ils sont **vidés** en base, liens retirés compris. Chaque source garde les siens et sauvegarde encore ; la cible ne purge plus ces dépôts (« mots de passe perdus avec la clé »), et un lien retiré puis redéclaré ne rouvre plus son ancien dépôt |

Tout le reste de la base reste. La commande affiche le nombre de canaux
désactivés, de jetons renouvelés et de jetons Proxmox effacés. Elle **garde l'ancienne clé** sous
`secret.key.forgotten-<horodatage>` : elle ne rouvre plus cette base, mais
elle relit une sauvegarde plus ancienne de la base ; effacez-la sinon. Elle
**refuse** si `secret.key` est présente, intacte et ouvre déjà tous les
secrets (rien à oublier). Si elle échoue en route, relancez-la.

### Faire tourner les clés

**La clé de chiffrement, `secret.key`.** Serveur arrêté (la commande refuse
s'il répond sur sa socket de contrôle ; lancé sans elle, elle ne le voit
pas) :

```sh
systemctl stop kagu
runuser -u kagu -- kagu secrets rotate -config /etc/kagu/config.toml
systemctl start kagu
```

Elle tire une clé neuve, la pose devant l'ancienne dans `secret.key`,
rescelle chaque secret de la base en une transaction, puis ne garde que la
neuve. L'ancienne est mise de côté sous `secret.key.rotated-<horodatage>` :
elle ne rouvre plus cette base, mais elle relit une sauvegarde d'avant ;
effacez-la quand ces sauvegardes ne servent plus. Interrompue, la commande
se relance : un fichier à deux clés reprend où il s'était arrêté. Rien n'est
perdu, aucune URL de ping ne change. Sauvegardez la clé neuve.

**La clé qui signe les ordres, `server.key`.** En deux temps, sans arrêter
les agents :

```sh
runuser -u kagu -- kagu secrets rotate-server-key -config /etc/kagu/config.toml
systemctl restart kagu
# Sur chaque machine, en root, la ligne que la commande a donnée :
sudo kagu agent trust set server-key <clé publique base64>
# Quand chaque agent accepte la neuve :
runuser -u kagu -- kagu secrets finish-server-key -config /etc/kagu/config.toml
systemctl restart kagu
```

La première **refuse** tant qu'une machine enrôlée a un agent plus ancien que
le serveur, ou ne s'est pas reconnectée depuis la mise à jour du serveur
(son protocole n'est pas connu) : elle les nomme, rien ne change, et aucune
option ne passe outre. Mettez ces agents à jour, laissez-les se reconnecter,
puis relancez. Ensuite, elle tire une clé neuve, garde la précédente dans
`server.key` et imprime la ligne `trust set` à coller. Après le redémarrage, les deux sont
valables : Kagu signe chaque ordre avec la clé que l'agent dit accepter.
**Aucun ordre ne livre la neuve** : root la pose sur chaque machine. La ligne
imprime l'empreinte de la neuve : comparez-la à
`kagu secrets server-key` lancé sur la machine Kagu, jamais à un écran.
La fiche d'une machine restée sur la précédente (carte « Ordres ») donne la
même ligne à copier. Sur une machine sans politique, la ligne refuse sans
rien écrire et donne `policy migrate` à lancer d'abord.
La dernière retire la précédente ; elle **refuse** tant qu'une machine dont
l'agent est actif l'accepte encore, la nomme et redonne la ligne `trust set`.
`-force` passe outre : ces machines refusent alors chaque ordre jusqu'à la
ligne. Une seule rotation à la fois. Sauvegardez la clé neuve.

**Une clé du serveur volée** se remplace sans ré-enrôler : arrêtez le
serveur, supprimez `server.key` (il en tire une neuve au démarrage), puis
collez `trust set server-key <neuve>` sur chaque machine. La neuve ne passe
jamais par la signature de l'ancienne : qui tient l'ancienne ne peut pas
livrer la sienne. Entre-temps, chaque machine refuse les ordres
(`bad_signature`) ; l'observation continue.

**La clé d'un agent** (dans son `identity.json`) tourne en le ré-enrôlant :
Machines → la machine → **Ré-enrôler**. La machine garde son historique.

## Sauvegarder des VM Proxmox

Facultatif. Les VM et les conteneurs d'un hôte Proxmox VE se sauvegardent
chaque nuit, ou à la demande, **par Kagu** : un plan de la page
Sauvegardes dit quelle machine produit, quelles VM, et vers quelle
destination. La restauration, elle, se fait [**sans
Kagu**](#une-vm-proxmox-sans-kagu).

**Le principe.** Trois acteurs, une VM à la fois :

| Qui | Ce qu'il fait |
| --- | --- |
| L'agent de l'hôte Proxmox | Lance `vzdump` pour **une** VM ou un conteneur, emballe l'archive dans un `tar`, la **chiffre** pour la clé publique de sauvegarde (`age`) et la téléverse à Kagu. L'archive en clair n'existe que sur l'hôte, dans `produce/`, et en part dès qu'elle est chiffrée |
| `serve` (la machine Kagu) | Relaie : il ouvre un colis, envoie les ordres, reçoit les octets chiffrés et les remet à la destination, puis jette le colis. Il ne voit **jamais le clair** et n'en garde aucune copie |
| L'agent de la destination | Écrit l'archive et la clé scellée, vérifie ce qu'il a écrit (taille, somme, en-tête `age`), puis élague les anciennes copies de **cette** VM |

Une VM échoue sans arrêter les suivantes ; une seule archive vit à la fois sur
la machine Kagu. Le détail de chaque ordre est dans
[`22-fonctionnement.md`](projet/22-fonctionnement.md), « Comment une
sauvegarde se fait ».

**Avant de commencer.** Il faut la clé de sauvegarde et une destination, les
deux premiers gestes de [Sauvegarder et restaurer](#sauvegarder-et-restaurer),
et l'hôte Proxmox enrôlé comme machine, avec un agent à la version du
serveur. [Déclarer l'hôte](#déclarer-un-hôte-proxmox) est facultatif, mais il
donne au plan la liste des VM : sans lui, un plan `all` est refusé au
lancement (`backup.selector_needs_list`) et il faut écrire les numéros.

### 1. Le droit `backup.produce`, sur l'hôte

En root sur l'hôte (Proxmox n'a pas `sudo` : la ligne sans le préfixe) :

```sh
sudo kagu agent grant backup.produce=proxmox-vzdump
```

`grant` écrit le droit dans la politique de l'agent et pose la porte root
([`backup.produce` : vzdump par la porte root](#backupproduce--vzdump-par-la-porte-root)) ; le
producteur est `proxmox-vzdump`, le seul. Sur un agent d'avant la politique,
il refuse et donne la ligne `agent policy migrate` à lancer d'abord.

La fiche de la machine montre le droit sans la mention « Droits cochés mais
pas exerçables par ce compte ». Si elle y est, sa raison (`producer_missing`,
`gate_missing`, `gate_denied`) dit quoi rejouer : voir
[Dépannage](#dépannage).

**Ce que ça vaut en sécurité.** Un agent compromis n'a plus root par ce droit,
et la porte ne sauvegarde que les invités ancrés par `backup.guest` : lisez
[`backup.produce` : vzdump par la porte root](#backupproduce--vzdump-par-la-porte-root) avant de
le poser. Ne le posez que sur l'hôte Proxmox.

### 2. La destination

Une machine dont l'agent a le droit « Recevoir des sauvegardes » dans un
dossier (`backup.receive=/srv/backups`), l'unité autorisant ce dossier
(`ReadWritePaths=`) : c'est le geste 2 de [Sauvegarder et
restaurer](#sauvegarder-et-restaurer). La destination de la base peut aussi
servir ici ; huit destinations au plus. Choisissez une machine **autre que
l'hôte** : si l'hôte tombe, des sauvegardes rangées chez lui tombent avec lui.

Son agent doit être en **v0.2.0 ou plus**, sans quoi le plan refuse de partir
(`backup.destination_agent_outdated`, voir [Mettre à
jour](#mettre-à-jour)).

### 3. Le plan

**Sauvegardes** → Plans → **Ajouter un plan** :

| Champ | Valeur |
| --- | --- |
| Source | « Ce qu'une machine produit » |
| Nom du plan | Le **sujet** du plan, par exemple `pve` : minuscules, chiffres et tirets, 40 au plus. Il préfixe les fichiers du plan sur la destination, et ne change plus une fois le plan créé. `database` et `kagu` sont réservés ; un sujet ne finit pas par `-vm-` suivi de chiffres (`backup.plan_invalid`) |
| Libellé | Facultatif : ce que la page affiche à la place du sujet |
| Machine | L'hôte Proxmox |
| Producteur | « Proxmox (vzdump) » |
| Sélecteur | « Toutes les VM et tous les conteneurs » (`all`), ou « Seulement ceux que je coche » (`310,312`). La liste vient du dernier relevé de l'hôte déclaré, modèles exclus ; `all` se relit à **chaque passage**, une VM créée entre-temps part la nuit suivante. Sans hôte déclaré, le champ est un texte : les numéros séparés par des virgules, sans espace |
| Destination | Celle du geste 2 |
| Sauvegardes gardées | 14 par défaut, de 1 à 365, **par VM** |

Deux plans de même source et de même destination sont refusés
(`backup.plan_exists`) ; le même contenu vers une autre destination est
permis, c'est une seconde copie. Le plan part chaque nuit après l'heure de la nuit (`night_hour`, 3 h par
défaut, heure du serveur), à la suite des autres.

### 4. Lancer, et lire le résultat

**Sauvegarder maintenant**, sur la carte du plan, lance un passage tout de
suite : un seul à la fois sur la machine Kagu (`backup.run_in_progress`
sinon). La carte suit l'avancement ; son « Dernier passage » dit « n OK » et
« m en échec », et « Problème » donne le premier échec du passage (« La VM 312
n'a pas été sauvegardée : … » ; l'API le porte sous la forme fermée
`backup.target_failed:312:producer_failed`). **Ces deux comptes vivent en
mémoire** : ils valent 0 et 0 après un redémarrage de `serve`.

Pour le détail, lisez les ordres de chaque machine (fiche › Ordres) :

| Où | Ordre | Ce qu'on y lit |
| --- | --- | --- |
| La fiche de l'**hôte** | « Produire une sauvegarde » (`backup.produce`) | `written pve-vm-312-… <taille> sha256:…` puis `uploaded pve-vm-312-…`. En échec, la fin de la sortie d'erreur de `vzdump` : **la carte du plan ne la montre jamais**, seulement une raison fermée |
| La fiche de la **destination** | « Recevoir une sauvegarde » (`backup.receive`) | une ligne `written` par fichier : l'archive et la clé |
| La fiche de la **destination** | « Élaguer les sauvegardes » (`backup.prune`) | `removed <nom>` pour chaque copie écartée, puis `kept <n>` |

Sur la destination, pour la VM 312 du plan `pve` (dates en UTC) :

```sh
ls -l /srv/backups
# pve-vm-312-20261024-030000.tar.age     l'archive, chiffrée
# kagu-key-0123456789abcdef.age      la clé privée, scellée par la phrase
```

L'élagage ne touche que `pve-vm-312-AAAAMMJJ-HHMMSS.tar.age` : jamais une clé,
jamais une autre VM, jamais la base. Un test de restauration, de temps en
temps, sur un numéro libre, vaut mieux que de croire la page :
[restaurer une VM](#une-vm-proxmox-sans-kagu).

### L'espace disque, le temps

| Où | Combien |
| --- | --- |
| L'hôte, sous `/var/lib/kagu-agent/produce/` (le disque de l'état de l'agent, pas un stockage Proxmox : `vzdump` écrit sur sa sortie standard) | **Deux fois** la plus grosse VM, une fois compressée : le flux de `vzdump` (`zstd`) et l'archive chiffrée existent ensemble avant l'envoi. Prenez la taille d'une sauvegarde `.vma.zst` déjà faite par Proxmox. L'agent refuse de commencer sous 1 Gio libre (`disk_full`), et vide `produce/` à la fin de chaque ordre et à son démarrage |
| La machine Kagu, sous `state_dir/outgoing/` | **Une** archive à la fois : la plus grosse archive chiffrée, plus 1 Gio de marge. Une archive ne dépasse pas 64 Gio (`parcel_too_large`) ; sans la place, le serveur répond `disk_full` à l'envoi |
| La destination | `keep` archives par VM, plus la clé scellée de chaque sauvegarde |

Une VM dont la production, le chiffrement et l'envoi prennent plus de 55 minutes
échoue : l'agent abandonne là. Pour les envois longs, réglez [le délai de lecture de
Traefik](#les-envois-darchives), sans quoi `backup.produce` finit
`upload_failed`.

## Désinstaller

Kagu n'a rien modifié ailleurs : il n'écrit jamais dans Docker ni sur
une machine.

**Une machine** :

```sh
# D'abord, dans l'interface : Machines → la machine → Retirer
systemctl disable --now kagu-agent
rm /etc/systemd/system/kagu-agent.service && systemctl daemon-reload
rm -rf /etc/systemd/system/kagu-agent.service.d          # droits.conf, root.conf, s'il y en a
rm -f /usr/local/bin/kagu                                  # un lien d'une installation d'avant, s'il existe
rm -r /var/lib/kagu-agent
rm -r /usr/local/lib/kagu-agent                            # le lanceur stable
userdel kagu-agent
```

Les dossiers des droits (`/srv/workspace`, les sauvegardes reçues, ceux de
`files.write`) restent, au numéro du compte `kagu-agent` que `userdel`
retire : ils n'ont plus de propriétaire nommé, et un compte créé plus tard
pourrait reprendre ce numéro, donc ces dossiers. Rangez-les ou supprimez-les à
la main (`chown root:root`, ou `rm -r`).

**Le serveur** (après une dernière sauvegarde si besoin), et l'agent de sa
machine :

```sh
systemctl disable --now kagu kagu-agent
rm /etc/systemd/system/kagu.service /etc/systemd/system/kagu-agent.service && systemctl daemon-reload
rm /usr/local/bin/kagu
rm -r /etc/kagu /var/lib/kagu /var/lib/kagu-agent /usr/local/lib/kagu-agent
userdel kagu
userdel kagu-agent
# et le fichier Kagu de la configuration dynamique de Traefik
```

**mcp-maison**, s'il est installé : `cd /srv/workspace/mcp-maison && docker compose down`,
puis `rm -r /srv/workspace/mcp-maison`. Les jetons d'API s'en vont avec la base ;
l'application déclarée chez l'IdP se retire chez lui.

## Dépannage

Les messages sont ceux que le binaire écrit, tels quels.

| Symptôme | Cause | Faire |
| --- | --- | --- |
| L'interface s'affiche mais rien ne charge ; l'API répond `403 {"error":"bad_host"}` ; le journal dit `request refused: unknown Host, set public_url to the address used to reach Kagu` | Le nom par lequel vous atteignez Kagu n'est pas celui de `public_url` | Mettre ce nom dans `public_url`, redémarrer |
| Agent : « Adresse refusée : Kagu est en http:// et n'est pas sur cette machine, le jeton passerait en clair. Un serveur distant se joint en https:// seulement. » | `-server http://…` vers une autre machine | Un domaine et `https://` |
| `join` : « La clé du serveur ne correspond pas à la ligne… » | La clé présentée n'a pas l'empreinte de `--server-key` : un intermédiaire, ou une ligne d'un autre Kagu | Ne pas continuer ; comparer à `sudo kagu secrets server-key` sur la machine Kagu. Le jeton reste valable si l'écart est vu avant l'envoi |
| Connexion : « Code incorrect ou expiré. » alors que le téléphone affiche le bon code ; l'heure du serveur, sous le champ du code, n'est pas celle du téléphone ; souvent l'alerte « Horloge du serveur non synchronisée » | L'horloge de la machine Kagu (ou celle du téléphone) dérive | `timedatectl status` sur la machine Kagu ; `sudo timedatectl set-ntp true`, ou installer chrony ; régler l'heure automatique du téléphone |
| Agent, en boucle : `clock skew, reconnecting` avec « L'horloge de cette machine et celle de Kagu diffèrent de plus de 5 minutes… » ; la machine reste hors ligne | Horloges décalées | `timedatectl set-ntp true` sur les deux machines ; l'agent réessaie seul |
| Agent : « Jeton refusé : il a déjà servi. Un jeton n'enrôle qu'une machine, créez-en un nouveau. » | Jeton déjà consommé | Un nouveau jeton (Ajouter une machine, ou Ré-enrôler) |
| Agent : « Jeton refusé : il a expiré. » / « Kagu ne le connaît pas. » | Plus d'1 h, ou jeton annulé, ou mauvais serveur | Un nouveau jeton ; vérifier `-server` |
| Agent : « Jeton d'enrôlement absent : envoyez-le sur l'entrée standard… » | Premier lancement avec `-server` mais sans jeton sur l'entrée (lancé par systemd, ou `printf` oublié) | Coller la commande d'installation telle que Kagu l'affiche |
| Agent : `state dir is not safe, writing rights are off` au démarrage, et la fiche montre des droits rapportés (`observe`) différents de ceux cochés | Le dossier d'état, ou un dossier au-dessus, appartient à un autre compte que root et que celui de l'agent, ou peut être modifié par d'autres (le journal nomme le dossier, son propriétaire et son mode). Par sécurité l'agent ne garde que `observe` ; ses droits restent dans `identity.json` | Corriger le dossier nommé (`chown` à root ou à `kagu-agent`, `chmod go-w`), ou, pour un agent installé avant le 22 octobre 2026, [déplacer l'état](#déplacer-létat-de-lagent-installé-avant-le-22-octobre-2026) ; puis `systemctl restart kagu-agent` |
| Agent, au démarrage, code 2 : « Le compte « … » ne peut pas ouvrir le dossier d'état de l'agent (…) : il doit en être propriétaire… » (`agent.state_denied`) | Le compte qui lance l'agent (celui de l'unité, `User=`) ne possède pas son dossier d'état, ou ne peut pas le créer : systemd ne relance pas un refus | Donner l'état à ce compte (`sudo chown -R <compte> <dossier d'état>`, la commande est dans le message), puis `systemctl restart kagu-agent` |
| Agent : « Cette machine n'est pas enrôlée. Lancez la commande d'installation donnée par Kagu. » | Service lancé avant l'enrôlement, ou `-state` différent | Faire le premier lancement avec le même `-state` |
| Agent : « Kagu ne reconnaît plus cette machine : elle a été retirée ou ré-enrôlée ailleurs. » | Machine retirée, ou restauration d'une base plus ancienne | Ré-enrôler |
| Agent : « Certificat refusé : ce n'est pas celui dont l'empreinte a été épinglée… » | Le certificat de Kagu a changé, ou quelqu'un s'interpose | Vérifier l'empreinte, puis ré-enrôler avec la nouvelle |
| Agent : « Kagu ne parle pas la version du protocole de cet agent… » ; la machine reste hors ligne | Agent et serveur de deux protocoles différents (un seul des deux mis à jour) | Installer sur la machine le même binaire que sur la machine Kagu, puis `systemctl restart kagu-agent` |
| `curl: (60) SSL certificate problem: certificate is not yet valid` (ou `certificate has expired`) sur la ligne d'installation, rien n'est posé | L'horloge de la machine est fausse : TLS refuse le certificat avant que Kagu soit téléchargé | `timedatectl status`, puis `sudo timedatectl set-ntp true` (ou régler la date) et relancer la ligne |
| `secrets rotate` : « un serveur tourne sur ce state_dir » | La rotation de `secret.key` demande le serveur arrêté | `systemctl stop kagu`, relancer la commande, redémarrer |
| `secrets rotate-server-key` : « rotation refusée : ces machines ont un agent plus ancien que ce serveur » | Un agent est à un protocole plus ancien, ou ne s'est pas reconnecté depuis la mise à jour du serveur (protocole inconnu) | Mettre à jour l'agent de chaque machine nommée, attendre sa reconnexion, relancer ; aucune option ne passe outre |
| `secrets finish-server-key` : « ces machines ont encore la clé précédente » | Root n'y a pas collé la ligne `trust set server-key` depuis la rotation | Coller sur chaque machine la ligne que le refus donne, ou `-force` puis la coller |
| Agent : `tls: failed to verify certificate` | Certificat auto-signé | Un certificat reconnu (un domaine) |
| « L'agent n'a pas le droit de lire la socket Docker de cette machine. » (`docker_denied`) | Le compte de l'agent n'est pas dans le groupe `docker`, ou y a été mis après le démarrage de l'agent : un groupe se lit au démarrage du processus | `usermod -aG docker kagu-agent` puis `systemctl restart kagu-agent`. Le groupe `docker` équivaut à root ([ce que cela donne](#le-groupe-docker-équivaut-à-root)) ; sinon, [garder l'agent en root](#garder-lagent-en-root) |
| Agent : `WARN rights not exercisable` au journal, un droit « indisponible » sur la fiche de la machine, un ordre « Refusé » avec la même raison | Un droit coché que le compte de l'agent ne peut pas exercer : `docker_denied` (socket fermée au compte, ligne ci-dessus), `docker_missing` (pas de Docker, ou pas de `/usr/bin/docker`), `path_denied` (le dossier du droit, ou celui qui le contient, n'appartient pas au compte : la préparation ne l'a pas créé, ou une machine passée sous le compte n'a pas eu son `chown`), `path_unwritable` (l'unité ne l'ouvre pas : `ReadWritePaths=`), `not_self_updatable` (`bin/` n'appartient pas au compte) ; pour `backup.produce`, `producer_missing` (`/usr/bin/vzdump` manque), `gate_missing` (la porte root n'est pas posée), `gate_denied` (sa socket est fermée au compte) et `not_implemented` (la porte est plus ancienne que l'agent) ; pour `restic.docker`, `docker_denied`, `docker_missing` (socket Docker et binaire `docker`) et `restic_missing` ; pour `restic.target`, `restic.produce`, `restic.verify`, `restic.browse` et `restic.restore`, `rest_server_missing` (la cible seule) et `restic_missing` (le binaire n'est ni dans le PATH de l'agent ni au chemin déclaré par `-rest-server` ou `-restic` : l'agent ne télécharge rien) | `path_denied` : `chown -h kagu-agent:kagu-agent <dossier>` ([Passer un agent installé en root sous son compte](#passer-un-agent-installé-en-root-sous-son-compte) dit lesquels), puis `systemctl restart kagu-agent` ; `path_unwritable` : le drop-in `droits.conf` ; `not_self_updatable` : `chown -hR kagu-agent:kagu-agent /var/lib/kagu-agent` ; `producer_missing` (`backup.produce`) : le droit ne vaut que sur un hôte Proxmox VE ; `gate_missing` et `gate_denied` : rejouer en root `kagu agent grant backup.produce=proxmox-vzdump`, qui repose la porte ([`backup.produce` : vzdump par la porte root](#backupproduce--vzdump-par-la-porte-root)) ; `rest_server_missing`, `restic_missing` : installer le binaire (paquet de la distribution ou version publiée, somme vérifiée par l'opérateur), puis `systemctl restart kagu-agent` |
| Un plan de VM : « La VM 312 n'a pas été sauvegardée : Le producteur de sauvegarde a échoué… » (`backup.target_failed:312:producer_failed`) | `vzdump` a échoué sur la VM, ou n'a rien écrit. La carte du plan ne montre **pas** sa sortie d'erreur : seule une raison fermée y figure | Fiche de la **machine source** (l'hôte) › Ordres › l'ordre « Produire une sauvegarde » en échec : les dernières lignes de la sortie d'erreur de `vzdump` y sont (VM verrouillée, stockage, numéro inconnu…). Rien n'a été envoyé |
| Même plan : `upload_failed` | L'archive n'est pas arrivée sur la machine Kagu. Le plus courant : Traefik coupe un envoi plus long que son `readTimeout` (60 s par défaut en v3). Sinon la ligne `upload:` de l'ordre donne le code du serveur (`parcel_too_large`, `disk_full`) | [Régler le `readTimeout` de l'entrée](#les-envois-darchives), puis relancer ; pour `disk_full` côté serveur, libérer le disque de `state_dir` (1 Gio libre de plus que l'archive) |
| Même plan : `disk_full` | L'**hôte** a moins de 1 Gio libre sous `/var/lib/kagu-agent`, ou n'a pas la place pour l'archive : `produce/` en garde deux copies (le flux de `vzdump` et l'archive chiffrée) | Libérer le disque de l'état de l'agent ([l'espace disque](#lespace-disque-le-temps)), puis relancer |
| Un plan de VM refuse de partir : `backup.destination_agent_outdated`, `backup.source_offline`, `backup.source_right_missing`, `backup.selector_needs_list`, `backup.run_in_progress` | La destination est plus ancienne que v0.2.0 ; l'hôte est hors ligne ; son agent n'a pas `backup.produce=proxmox-vzdump` ; `all` sans hôte Proxmox relevé ; un autre passage court | [Mettre à jour](#mettre-à-jour) la destination ; l'hôte en ligne ; [donner le droit](#1-le-droit-backupproduce-sur-lhôte) ; [déclarer l'hôte](#déclarer-un-hôte-proxmox) ou écrire les numéros ; attendre la fin du passage |
| « Docker n'est pas présent sur cette machine. » alors qu'il tourne | `-docker-socket` ne vise pas la bonne socket | Corriger le chemin dans l'unité de l'agent |
| La machine Kagu reste hors ligne, sans mesures | Son agent n'est pas installé (installation d'avant les agents, ou ligne de la première configuration pas jouée) | Machines → la machine Kagu → Ré-enrôler, et jouer la ligne sur elle |
| Agent : « Enrôlement refusé : cette machine est la machine Kagu, et elle a déjà un agent actif. » | Une ligne d'Ajouter une machine jouée sur la machine Kagu, qui a déjà son agent | Ré-enrôler la machine Kagu depuis sa fiche ; le jeton sert à une autre machine |
| `serve: listen "0.0.0.0:8080" is not a loopback address and no HTTPS proxy is declared…` | `listen` hors de la boucle locale sans mandataire HTTPS (R-CNX-5) | `listen = "127.0.0.1:8080"` et le tunnel SSH ; ou, derrière Traefik, `public_url = "https://…"` et `trusted_proxies` |
| `serve: listen tcp 172.17.0.1:8080: bind: cannot assign requested address` | `docker0` pas encore là au démarrage | L'unité redémarre seule ; vérifier `After=docker.service` |
| `serve: listen tcp …: bind: address already in use` | Un autre processus tient le port | `ss -ltnp` ; changer `listen` |
| Le serveur refuse de démarrer : « kagu.db contient des secrets chiffrés mais secret.key est absent de state_dir… » | La clé n'a pas été restaurée avec la base | La poser (voir Restaurer) ; perdue : voir [Clé perdue](#clé-perdue) |
| « secret.key est lisible par d'autres comptes » | Le fichier a un mode plus large que `0600` | `chmod 600 /var/lib/kagu/secret.key`, propriétaire le compte du service |
| Agents IA → Point MCP : « Sans ses outils Kagu » ; `groupe "kagu" non chargé` au journal de mcp-maison | `KAGU_URL` ou `KAGU_TOKEN` du `.env` de mcp-maison manque ou est refusé | Recopier les lignes de Paramètres → Agent IA → Jetons d'API (un jeton neuf au besoin), puis `docker compose up -d` |
| mcp-maison : `401 api_token.invalid` | Le jeton est révoqué, échu, ou recréé à la création du compte | Un jeton neuf sous Agents IA → Jetons, dans le `.env` |
| mcp-maison : `403 bad_host` | `KAGU_URL` vise un nom que `public_url` ne reconnaît pas | Mettre l'adresse IP de `listen` dans `KAGU_URL` |
| mcp-maison : `groupe "kagu" non chargé : KAGU_URL: https:// attendu (http:// : boucle locale ou IP privée seulement)` | `KAGU_URL` en `http://` sur un nom ou une IP publique | `KAGU_URL=http://<l'IP de listen>:<port>` (boucle locale ou IP privée), ou `https://` |
| Mode `forward` : toute l'interface répond `401 {"error":"api_token.invalid"}` | Le mandataire transmet un `Authorization: Bearer` à Kagu (oauth2-proxy avec `--pass-authorization-header` ou `--set-authorization-header`) : un Bearer est jugé comme un jeton d'API, avant l'en-tête d'identité | Ne pas transmettre `Authorization` à Kagu ; seul l'en-tête d'identité compte |
| Le navigateur redemande le mot de passe à chaque fois, ou `429` | Mauvais identifiants, puis limite des échecs ; ou file de vérification pleine (des tentatives anonymes en cours) | Attendre `Retry-After` et réessayer ; mot de passe perdu : `sudo kagu admin reset-password` |
| `sudo: command not found` | Debian minimal, installé sans `sudo` | En root, `runuser -u kagu-agent -- …` à la place de `sudo -u kagu-agent …` (la ligne d'installation de l'agent) ; sous le compte du serveur, `runuser -u kagu -- …` |
| Tous les utilisateurs bloqués ensemble en `429` | `trusted_proxies` absent : tout le monde a l'adresse de Traefik | Déclarer Traefik dans `trusted_proxies` |

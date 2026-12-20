# Kagu

[English](README.en.md) · [Installation](docs/installation.md) · [Contribuer](AGENTS.md)

[![ci](https://github.com/ldesfontaine/kagu/actions/workflows/ci.yml/badge.svg?branch=dev)](https://github.com/ldesfontaine/kagu/actions/workflows/ci.yml)

Supervision et plan de contrôle auto-hébergés pour serveurs Linux : déclare ce
qui doit tourner, compare au réel et exécute des gestes nommés, signés et
journalisés. Un seul binaire Go statique, SQLite et interface web React
(FR/EN) embarqués.

> **Pré-version (`v0.0.1`).** Binaires Linux `amd64` et `arm64` dans les
> [releases](https://github.com/ldesfontaine/kagu/releases), ou compilés depuis
> les sources.

## Ce que couvre Kagu

- **Machines & Docker** : métriques système toutes les 10 s (CPU, mémoire, disques, réseau), état, santé, journaux et réseaux Docker ; déploiement de services Compose générés depuis l'annuaire.
- **Annuaire déclaratif (YAML)** : export et application par `kagu export` / `kagu apply` (plan affiché et confirmé avant écriture) et détection de l'écart avec ce qui tourne.
- **Disponibilité & tâches** : sondes HTTP/TCP avec contrôle des certificats, suivi de tâches planifiées par ping (`/ping/<jeton>`) et pages de statut publiques (`/statut/<adresse>`).
- **Veille & sauvegardes** : suivi des mises à jour d'images et de fin de support (`endoflife.date`, désactivable) ; sauvegardes chiffrées (`age`) de la base (archivées dans `database-backups` sur la machine Kagu puis vers un autre agent ou une destination externe restic S3/SFTP) et des VM Proxmox (`vzdump`).
- **Alertes, audit & API** : notifications par webhook signé (Discord, Slack, Mattermost, ntfy, JSON), SMTP ou Matrix ; journal d'audit chaîné ; jetons d'API bornés pour un agent IA (`mcp-maison`) ou la CI.
- **Exécution bornée** : aucun shell libre ; chaque machine n'exécute que les ordres signés Ed25519 admis par son jeu de droits (`observe`, `manage`, `root`). Si Kagu s'arrête, Docker et systemd gardent vos services en marche.

## Architecture

| Pièce | Rôle |
| --- | --- |
| `kagu serve` | Tourne sur la machine Kagu : interface web, API JSON, base SQLite. N'observe pas sa propre machine et signe les ordres Ed25519 destinés aux agents. |
| `kagu agent` | Tourne sur **chaque** machine (la machine Kagu comprise), lancé par `kagu guard` sous le compte `kagu-agent`. Flux HTTPS sortant authentifié par Ed25519 (aucun port entrant) ; refuse tout ordre hors de ses droits. |
| Mandataire TLS (Traefik) | Termine HTTPS devant `kagu serve` (qui écoute en HTTP sur une adresse locale) et porte le SSO en mode `forward` si besoin. |

Linux uniquement (`amd64` vérifié ; `arm64` produit par compilation croisée).
Le détail des flux, du chiffrement et du stockage est dans
[docs/projet/22-fonctionnement.md](docs/projet/22-fonctionnement.md).

## Commandes principales

| Commande | Usage |
| --- | --- |
| `kagu setup` | Installe le serveur et l'agent local sur la machine Kagu (en root) |
| `kagu join` | Ajoute une machine distante à un Kagu existant (en root, HTTPS requis) |
| `kagu serve` / `kagu agent` | Lance le serveur web ou l'agent |
| `kagu export` / `kagu apply` | Exporte ou applique l'annuaire déclaratif YAML |
| `kagu admin` | Gestes de secours en root (`setup-code`, `reset-password`, `auth-mode`, `audit verify`…) |
| `kagu upgrade` / `kagu release` | Monte le serveur vers une version signée, vérifie ou importe une version |
| `kagu backup restore` | Restaure hors ligne une sauvegarde chiffrée de la base |

## Démarrage rapide

### Essai en local

Prérequis : Go 1.26.12+, Node.js 20.19+, `make` et `git`.

```sh
git clone https://github.com/ldesfontaine/kagu.git
cd kagu
make run          # compile bin/kagu, crée dev/config.toml et démarre sur 127.0.0.1:8080
```

Ouvrez <http://127.0.0.1:8080>. Une installation neuve n'a pas de compte :
tirez le code de première configuration en root pour créer l'accès :

```sh
sudo ./bin/kagu admin setup-code -config dev/config.toml
```

Mot de passe perdu : `sudo ./bin/kagu admin reset-password -config dev/config.toml`.

### Sur un serveur Linux

Posez le binaire dans `/usr/local/bin/kagu` puis lancez `sudo kagu setup` (ou
passez par `install.sh` pour une version signée). Ajoutez ensuite chaque autre
machine depuis **Machines → Ajouter une machine** (`kagu join`).

Guide complet (Debian/Ubuntu, systemd, Traefik, SSO, sauvegardes, Proxmox) :
[docs/installation.md](docs/installation.md).

## Documentation

| Document | Contenu |
| --- | --- |
| [docs/installation.md](docs/installation.md) | Installer le serveur, ajouter une machine, mettre à jour, sauvegarder, Proxmox, dépannage |
| [docs/installation/](docs/installation/) | Fichiers d'exemple (`config.toml`, unités systemd, Traefik, `mcp-maison`) |
| [docs/deployer-depuis-la-ci.md](docs/deployer-depuis-la-ci.md) | Déployer un service déclaré depuis GitHub Actions, Forgejo ou GitLab CI |
| [docs/projet/22-fonctionnement.md](docs/projet/22-fonctionnement.md) | Fonctionnement détaillé : acteurs, flux, chiffrement, stockage, limites |
| [AGENTS.md](AGENTS.md) · [docs/projet/](docs/projet/) | Contribuer : méthode, conventions de code, direction artistique |

## Licence

[Apache 2.0](LICENSE).

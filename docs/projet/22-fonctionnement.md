# Fonctionnement

> Ce document suit l'application. Chaque fonctionnalité intégrée y ajoute ce
> qu'elle change : un flux, un port, une donnée stockée. Dernière mise à jour :
> première configuration à la place du mode ouvert, journal d'audit, agents
> séparés des machines (droits, révocation), la machine Kagu avec un
> agent comme les autres, puis les ordres signés envoyés aux agents et les
> droits appliqués par l'agent (#146), puis la sortie du MCP vers mcp-maison
> (#224), puis le README et « Ce qui manque encore » remis d'accord avec le
> code (sauvegardes, déploiement, mise à jour des agents), puis l'agent qui dit
> son compte et refuse ce que ce compte ne peut pas faire, 22 octobre 2026.

## Les acteurs

| Acteur | Ce que c'est | Ce qu'il fait tourner |
| --- | --- | --- |
| L'opérateur | L'opérateur, dans un navigateur | Le front React, chargé une fois avec la page, qui lit l'API JSON et affiche. Tant qu'aucun compte n'existe, l'écran de première configuration à la place de l'interface : il crée le compte, puis l'interface s'ouvre |
| La machine Kagu | Le VPS où Kagu est installé | `kagu serve` : l'API, le front embarqué, la base. **Et son agent, `kagu agent`, comme toute machine** : `serve` n'observe rien de sa propre machine. La ligne qui l'installe s'affiche dès la première configuration (« La machine Kagu ») |
| La commande locale | `kagu export` et `kagu apply`, lancées sur la machine Kagu, sous le compte du service ou en root ; `kagu admin` et `kagu catalog import`, en root seulement | Rien de son côté : elles parlent au `serve` qui tourne par la socket `state_dir/control.sock`. `export` écrit ce qu'il répond ; `apply` lit un fichier (ou, avec `--model`, le `model.yml` d'un dossier : voir « Un modèle, lu comme un fragment d'apply »), montre le plan que le serveur en tire, demande confirmation, puis lui demande de l'écrire ; `admin` porte les gestes de secours de root (« Le canal local de root ») ; `catalog import` range les modèles d'une archive (« Les modèles importés à la main »). Elles n'ouvrent pas la base |
| Une machine | Un VPS, une VM, un NAS, que Kagu gère sans l'héberger | `kagu agent` : le démon qui parle à Kagu, mesure la machine et veille son Docker, **sous un compte dédié (`kagu-agent`), root sur demande**. Un agent à la fois par machine ; ses droits sont cochés à l'installation, écrits dans son fichier, rapportés à chaque connexion et **appliqués** : un ordre hors de ses droits est refusé. Il exécute les **ordres signés** par la clé du serveur que sa politique accepte, et refuse tout autre. Les familles : l'agent (`agent.*`), la sauvegarde de la base (`backup.*`), les dépôts restic (`restic.*`), Docker (`docker.*`), Proxmox (`proxmox.vm.*`). La liste est fermée et ne se recopie pas : `agentwire.OrderKinds` la donne, chaque famille a sa section plus bas |
| Un stockage externe | Un stockage S3 ou un serveur SFTP, loué ou à soi : une destination de sauvegarde | Rien de son côté : il reçoit les dépôts restic des machines sources, chiffrés par restic avec un mot de passe que le serveur dérive de la clé de secours. Il garde un dépôt **par machine source**, avec les identifiants de **cette** machine : ses clés S3, ou son compte SFTP et sa clé SSH (« La destination externe (S3) », « La destination externe (SFTP) ») |
| Docker | Le démon de conteneurs d'une machine, s'il y en a un | Les services et leurs réseaux : pour observer, l'agent le lit par sa socket, en lecture seule. Il ne lui écrit que par `docker compose up`, pour déployer un service déclaré, avec le droit `docker.deploy` ou `docker.update` (« Comment un service se déploie ») |
| Traefik | Le proxy de la machine Kagu | Termine TLS et transmet à Kagu sur la boucle locale |
| Une tâche | Un cron, une sauvegarde, un script, n'importe où | Un `curl` sur son URL de ping quand elle démarre ou finit |
| Une cible | Une URL ou un port qu'une sonde vérifie, dedans comme dehors | Rien : elle reçoit une requête et répond, c'est tout ce qu'on lui demande |
| Un visiteur | N'importe qui, dans un navigateur, sans compte | La page publique d'un projet publié, à son adresse `/statut/<slug>` : un petit bundle à part, qui lit l'instantané et le direct publics de cette page, et d'elle seule |
| Un canal | Une URL entrante : Discord, Slack, Mattermost, ntfy, un récepteur à soi ; un salon Matrix ; ou des adresses e-mail | Rien : il reçoit un POST signé, un message du bot dans le salon, ou un e-mail, quand une alerte s'ouvre, s'aggrave ou se résout |
| Un relais SMTP | Celui de l'opérateur : Gmail, Brevo, l'hébergeur, un Postfix local | Rien : il reçoit de Kagu les e-mails des canaux e-mail, avec l'identifiant réglé sous Paramètres, et les livre |
| Un registre | Docker Hub, ghcr.io, un registre privé : là d'où les images ont été tirées | Rien : il répond en lecture à l'agent de chaque machine, qui lui demande les tags d'un dépôt et l'empreinte d'un tag, jamais une image |
| endoflife.date | Un service public et gratuit qui tient, produit par produit, les branches maintenues et leur date de fin | Rien : il répond en lecture à la machine Kagu, une fois par jour, deux au plus, **tant que l'opérateur n'a pas coupé la fin de support** sous Paramètres. Les agents ne l'appellent jamais |
| mcp-maison | Un serveur MCP à part, sur la machine Kagu, dans Docker (`network_mode: host`) | Il identifie chaque personne par l'IdP OIDC de l'opérateur, sert ses outils, et lit l'API de Kagu en direct sur l'adresse de `listen` avec un **jeton d'API en lecture** (`Authorization: Bearer kgk_…`), en posant `X-MCP-Maison-User` ; Kagu lit son `/health` à la demande (Paramètres) et marche sans lui |
| Un agent IA | Claude, Claude Code, tout client MCP | Rien dans Kagu : il parle à mcp-maison. Ce qu'il lit est ce que l'API rend à un jeton : 32 lectures, secrets masqués. Avec un jeton en lecture, jamais une écriture ; avec un jeton en écriture, seulement les verbes cochés, sur les machines et les invités que sa portée admet (« Les verbes d'un jeton en écriture », « La portée d'un jeton ») ; les journaux bruts des conteneurs, eux, partent chez le fournisseur du modèle |

Un seul binaire, `kagu`, deux rôles. La machine Kagu fait tourner
les deux : le serveur, et son agent, qui en fait une machine comme les autres
dans l'interface.

## Le schéma

```mermaid
flowchart LR
    subgraph internet["Internet ou LAN"]
        op["Opérateur<br>navigateur"]
        ag["Machine gérée<br><code>kagu agent</code>"]
        job["Tâche planifiée<br><code>curl /ping/…</code>"]
        tgt["Cible sondée<br>URL ou port"]
        vis["Visiteur<br>navigateur, sans compte"]
        hook["Canal<br>webhook entrant"]
        smtp["Relais SMTP<br>de l'opérateur"]
        reg["Registre d'images<br>Docker Hub, ghcr.io, privé"]
        eol["endoflife.date<br>sauf si l'opérateur le coupe"]
        ai["Agent IA<br>client MCP"]
        mcpm["mcp-maison<br>Docker, machine Kagu"]
    end
    subgraph oc["Machine Kagu"]
        tr["Traefik<br>:443 TLS"]
        srv["<code>kagu serve</code><br>127.0.0.1:8080"]
        db[("state_dir<br>kagu.db<br>lifecycle.json")]
        oca["Son agent<br><code>kagu agent</code>"]
        tr -- "HTTP en clair,<br>boucle locale" --> srv
        srv --- db
        mcpm -- "HTTP en clair,<br>Bearer, jeton d'API" --> srv
        oca == "enrôlement, flux SSE, signal,<br>comme toute machine" ==> tr
    end
    op == "HTTPS" ==> tr
    ag == "HTTPS<br>enrôlement, flux SSE, signal" ==> tr
    job == "HTTPS<br>ping, sans authentification" ==> tr
    vis == "HTTPS<br>/statut, public" ==> tr
    ai == "HTTPS<br>OAuth de mcp-maison, par l'IdP" ==> tr
    tr -- "HTTP en clair,<br>boucle locale" --> mcpm
    ag -- "sonde HTTP ou TCP,<br>chiffrée si la cible l'est" --> tgt
    srv -- "alerte, POST signé,<br>chiffré si l'URL l'est" --> hook
    srv == "alerte par e-mail,<br>STARTTLS ou TLS" ==> smtp
    ag == "HTTPS, lecture seule<br>tags et empreinte" ==> reg
    srv == "HTTPS, lecture seule<br>branches des produits, 1 fois par jour" ==> eol
    ag --- id[("identity.json<br>clé privée, 0600")]
```

Trait double : chiffré. Trait simple : en clair, mais sans quitter la machine.

## Ce qui est chiffré, ce qui ne l'est pas

| Flux | D'où à où | Chiffrement | Qui prouve quoi |
| --- | --- | --- | --- |
| Interface | navigateur → Traefik | TLS de Traefik | L'opérateur, par une session (mode `native`) : la page de connexion échange le compte créé à la première configuration contre un cookie `__Host-kagu_session` (`Secure`, `HttpOnly`, `SameSite=Strict`, `Path=/`) que le navigateur joint à chaque requête, `/api/events` et les flux de journaux compris ; le mot de passe ne voyage qu'à la connexion. Un en-tête `Authorization: Basic` n'est lu par aucun mode. En mode `forward`, le SSO qui authentifie (Authelia derrière Traefik) : Kagu ne croit l'en-tête d'identité (`Remote-User` par défaut), présent une seule fois, que d'un pair de `trusted_proxies` qui porte aussi le secret partagé quand il est configuré (`forward_secret_file`, en-tête `X-Kagu-Proxy-Secret`), et répond `401` à tout le reste ; c'est au mandataire (Traefik) d'écraser l'en-tête envoyé par le client. La première requête admise ouvre aussi une session et pose le même cookie : elle lie flux et audit, **sans jamais remplacer l'en-tête**, que chaque requête repasse (R-A2-17). Une identité ainsi prouvée mais absente d'une liste `forward_users` non vide reçoit `403 auth.forward_forbidden`. Un jeton d'API (`Authorization: Bearer`) remplace l'un et l'autre mode, sur sa liste fermée de lectures, plus les verbes qu'il porte en écriture (« Comment un agent IA lit Kagu »). Mode `none` (installation neuve ; rien n'y ramène, R-A2-10) : aucun compte, le serveur ne sert que la première configuration et répond `401 auth.setup_required` au reste ; la création du compte exige le code de première configuration (« Comment l'opérateur entre dans l'interface »). Le front charge la page, puis parle à `/api/…` en JSON |
| Interface | Traefik → Kagu | En clair, sur `127.0.0.1` de la même machine | Toute écriture de l'API exige `Content-Type: application/json`, même sans corps, et un `Sec-Fetch-Site` présent doit valoir `same-origin` ou `none`. Toute requête sous `/api/…` exige un `Host` reconnu (hôte de `public_url`, `localhost`, IP littérale, hôte de `listen`), contre le DNS rebinding : sinon `403 bad_host`. Un `%2F` dans le chemin brut d'une route `/api/…` est refusé `400 bad_path` avant tout routage ; les fichiers du front compilé ne s'ouvrent sans session que sur la route du front, jugée sur le chemin encodé (R-A2-13). Le cookie de session est `SameSite=Strict` : une page tierce ne l'emporte pas ; cette garde s'y ajoute. Un flux de l'opérateur (`GET /api/events`, `GET /api/containers/{id}/logs/stream`) exige en plus `Sec-Fetch-Site` absent ou `same-origin` (`none` compris refusé) et un `Origin`, s'il est présent, égal à celui de `public_url` (sans `public_url`, à l'adresse de la page) : sinon `403 bad_origin`, jugé avant l'accès. Le flux public de la page de statut et celui de l'agent n'ont pas cette garde |
| Direct | navigateur → `/api/events`, une connexion par onglet | TLS de Traefik | L'opérateur, par sa session ou par le SSO, comme l'interface ; refusé en mode `none` (`401 auth.setup_required`). Le flux ne dit que « les machines ont changé », « les tâches ont changé », jamais lesquelles. Il se ferme dans la seconde où meurt la session qui l'a ouvert (R-A2-12), et au ping de 15 s si l'état de l'accès a changé. Plafond de 64 onglets, comptés par le serveur et non par les abonnés du bus (la page de statut y est abonnée aussi), `503` au-delà |
| Agent | machine → Traefik | TLS de Traefik, certificat reconnu par le système (un domaine) ; la clé du serveur comparée à l'empreinte de la ligne avant l'envoi du jeton (R-B1-13) | Ed25519 : l'agent signe un aléa qu'il tire, l'identifiant de sa machine et l'heure (protocole 2), Kagu vérifie avec la clé enrôlée. Le signal porte les mesures de la machine et ce que son Docker a montré, dans un débit borné par machine ; les journaux d'un conteneur remontent par `POST /agent/logs/…`, jeton de session |
| Agent, sens retour | Kagu → machine, sur le flux ouvert | Le même flux | Le serveur pousse des **commandes d'observation** (« suis les journaux du conteneur X », « arrête », le jeu de sondes, les images à ne pas interroger) : des lectures, **non signées**, que l'agent ne reçoit que du serveur qui tient son flux. Elles ne sont pas crues pour autant : l'agent rejuge le jeu de sondes et n'ouvre que le journal d'un conteneur qu'il a lui-même rapporté, quatre suivis au plus à la fois (le cinquième est refusé `service.logs_busy`), quinze minutes chacun (le front rouvre un suivi encore affiché) ; ces bornes sont à l'agent, qui les tient sans attendre le serveur, séparées des quatre suivis par machine du serveur (« Comment une cible est sondée », « Comment les conteneurs sont suivis »). Les **ordres** voyagent dans une enveloppe **signée Ed25519 par la clé du serveur** (`server.key`), que l'agent vérifie avec la clé épinglée à l'enrôlement avant d'en lire un champ : qui tient le flux sans la clé (un mandataire, un faux serveur) peut couper ou retarder un ordre, pas en fabriquer, et son champ secret, scellé pour l'agent (R-D3-10), lui reste illisible ; un ordre périmé ou rejoué est refusé (« Comment un ordre part et revient ») |
| Sauvegarde, le départ | `serve` → agent d'une autre machine : l'ordre signé `backup.receive` sur le flux, puis `GET /agent/parcels/{colis}/{nom}` sous le jeton de session de l'agent | TLS de Traefik ; le fichier est **déjà** chiffré (age, pour la clé publique de sauvegarde) avant de quitter `serve` | L'ordre est signé par `server.key` et porte la taille et le SHA-256 de chaque fichier : l'agent ne garde que ce qui correspond. Le colis ne se sert qu'à la machine pour laquelle il est écrit (`404` sinon), 30 requêtes par minute et par machine |
| Sauvegarde produite par un agent | agent producteur → `serve` : `PUT /agent/parcels/{colis}/{nom}` sous le jeton de session de l'agent, puis `serve` → agent de destination par le `GET` ci-dessus | **Chiffrée age sur la machine source avant tout transport** (pour la clé publique de sauvegarde) ; téléversée à `serve` sous TLS ; `serve` ne peut pas la lire | L'agent producteur n'a que la clé publique : le clair du producteur n'existe que dans `produce/`, `0600`, et part avec l'ordre. `serve` range le fichier tel qu'il arrive, vérifie la taille et la somme annoncées, et n'a pas la clé privée : il ne la lit pas. 30 requêtes par minute et par machine, comme le téléchargement |
| Sauvegarde externe | agent source → le stockage S3, sans passer par `serve` | TLS du fournisseur : `https://` exigé, `http://` seulement vers la boucle locale (l'essai MinIO) ; le dépôt est chiffré par restic avec le mot de passe dérivé | Les identifiants **de cette machine seule**, bornés à son préfixe chez le fournisseur : la clé d'accès et la clé secrète vont à restic par l'**environnement de son seul processus** (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`), jamais par un argument (visible dans `ps`) |
| Sauvegarde externe, SFTP | agent source → le serveur SFTP, sans passer par `serve` | SSH, vers **l'hôte épinglé seul** (`StrictHostKeyChecking=yes`, `known_hosts` d'une ligne, aucun hôte connu de la machine) ; le dépôt est chiffré par restic avec le mot de passe dérivé | La **clé SSH de cette machine**, tirée sur elle (ed25519) : la privée est un fichier `0600` de l'état de l'agent, que `ssh` (lancé par restic) lit par `-i` ; ni argument secret, ni variable, ni ordre. Seule la publique sort (« La destination externe (SFTP) ») |
| Sauvegarde, au repos | la destination, sur la machine d'un agent | age : X25519 et ChaCha20-Poly1305 pour l'archive ; la clé privée, déposée à côté, est scellée par scrypt avec la phrase de passe de l'opérateur | Seule la phrase ouvre la clé, seule la clé ouvre l'archive. L'agent n'a ni l'une ni l'autre : il vérifie la somme et l'en-tête `age-encryption.org/v1`, il ne déchiffre jamais |
| Journaux | navigateur → `/api/containers/{id}/logs/stream` | TLS de Traefik | L'opérateur, par sa session ou par le SSO. En mode `none`, refusé comme le reste de l'interface (`401 auth.setup_required`). Une seconde connexion par onglet ; seize lectures de journaux en tout, suivis des onglets et tirages uniques compris. Le suivi se ferme dans la seconde où meurt sa session (R-A2-12) |
| Sonde | machine qui sonde → la cible | Celui de la cible : TLS si la sonde est en `https://` ou si une sonde TCP demande la poignée de main, rien sinon | Personne : une sonde n'est pas authentifiée, elle regarde du dehors comme n'importe qui. Un certificat refusé rend l'essai **dégradé**, jamais hors ligne, et la requête n'est pas rejouée. La chaîne est jugée par la machine qui sonde, avec les autorités qu'elle connaît |
| Docker | agent → `/var/run/docker.sock` | Aucun : une socket Unix de la machine | Les droits Unix : le compte de l'agent est dans le groupe `docker` (ou l'agent est root), ce qui **équivaut à root** (« Ce qui manque encore »). `kagu serve` ne lit plus la socket : il n'a besoin ni de root ni du groupe `docker`. Le client ne connaît aucun verbe qui écrit |
| Porte vzdump | agent d'un hôte Proxmox → `/run/kagu-vzdump.sock` (`backup.produce`) | Aucun : une socket Unix de la machine | Les droits Unix (`root:<groupe du compte de l'agent>`, `0660`), puis l'uid du pair lu par le noyau (`SO_PEERCRED`) : root ou `kagu-agent`, personne d'autre. La porte ne lance que `vzdump`, aux options fixées (« `backup.produce=proxmox-vzdump` : la porte vzdump ») |
| Agent | Traefik → Kagu | En clair, boucle locale | `X-Forwarded-*` cru seulement depuis `trusted_proxies`. `X-Forwarded-For` se lit de la droite : la source est la dernière entrée qui n'est pas un mandataire de confiance, ce que le client écrit à gauche ne compte pas |
| Agent en dev | machine → `http://127.0.0.1` | Aucun, et c'est accepté : rien ne sort de la machine | Idem |
| Agent sur un LAN | machine → `http://192.168.…` | **Refusé** par l'agent, sans exception (`-allow-plain` retiré, R-B1-13) | Un serveur distant se joint en `https://` |
| Ping | tâche → Traefik → `/ping/{jeton}` | TLS de Traefik | Personne : le jeton dans l'URL est le secret. Qui l'a peut faire passer une tâche pour faite. Débit borné par source, puis par jeton **reconnu** : un jeton inconnu est lu en base, jamais compté, il ne laisse aucun seau. Chaque limiteur par adresse (pings, échecs de connexion, page publique, relais) garde au plus `ratelimit.MaxSources` clés (« Limiteurs par adresse ») ; le seau par jeton reconnu, lui, refuse une clé nouvelle au plafond |
| Statut | visiteur → Traefik → `/statut/<slug>`, `/statut/<slug>/api/…` | TLS de Traefik | Personne, par conception : la page est publique. Elle ne dit que le nom de ses composants et ce que l'opérateur a écrit ; jamais un identifiant d'objet, un nom de machine, de conteneur ou de sonde, une cible, un port, ni rien d'une autre page. Des tests le prouvent sur la réponse réelle |
| Registre | agent → le registre de l'image | TLS, sauf vers la boucle locale (un registre sur `localhost:5000`, comme Docker le fait) | L'agent s'authentifie par un jeton anonyme, ou signé des identifiants en clair du `config.json` de Docker de la machine ; le registre ne prouve rien de plus que son certificat. Rien ne sort qu'un nom de dépôt et un tag ; l'agent ne tire jamais une image. Aucune redirection suivie |
| Agent IA | client MCP → Traefik → mcp-maison | TLS de Traefik | OAuth de mcp-maison, délégué à l'IdP OIDC de l'opérateur (Authelia, Authentik, Keycloak, GitLab) : Kagu n'y voit rien et n'y prouve rien |
| Agent IA | mcp-maison → Kagu, `/api/…` | En clair, sur l'adresse de `listen`, sans sortir de la machine ; servi seulement d'un pair de boucle locale ou de `trusted_proxies` (R-CNX-5, « Ports ») | Un Bearer, jeton d'API créé sous Paramètres, à échéance de 30, 90 (défaut) ou 365 jours, ou sans échéance si l'opérateur le choisit. Il est jugé **avant le mode** d'authentification de l'interface (ni la session ni l'en-tête du mandataire), sauf en mode `none` où il est ignoré, et n'ouvre que 32 lectures, plus, pour un jeton en écriture, les routes des seuls verbes cochés, à débit borné par jeton (« Comment un agent IA lit Kagu »). Le jeton est haché avant d'être cherché, et son dernier usage noté au plus une fois par minute. La première configuration de l'interface les révoque tous |
| Vérification de mcp-maison | Kagu → `mcp_url`, `GET /health` | Celui de l'adresse réglée : en clair vers la machine ou un réseau privé, le lien-local est refusé | Personne : on lit un état, rien ne s'écrit. Trois secondes, une redirection n'est pas suivie, 64 Kio au plus ; déclenchée par la carte de Paramètres, jamais en fond |
| Agent de la machine Kagu | agent → `/run/kagu/agent.sock` | Aucun : une socket Unix de la machine, rien ne passe par le réseau | L'uid du pair, lu par le noyau : celui du compte `kagu-agent`, et lui seul ; puis la preuve signée de l'agent, comme par HTTPS (« La socket des agents locaux ») |
| Commande locale | `kagu export`, `kagu apply` et `kagu admin` → `state_dir/control.sock` | Aucun : une socket Unix de la machine, rien ne passe par le réseau | Les droits Unix : la socket est en 0600 et `state_dir` doit être fermé au groupe et aux autres (sinon `serve` ne démarre pas), il faut tourner sous le compte du service ou en root. Aucune garde d'opérateur ni de même-origine, aucun navigateur n'y passe ; elle sert les quatre routes `/api/manifest/…` (export, plan, apply, journal) et les routes `/control/admin/…` (« Le canal local de root »), ces dernières au seul pair d'uid 0, lu par `SO_PEERCRED` (« Le canal local de root ») ; chacune a sa méthode, tout le reste y répond 404. Elle **écrit** l'annuaire : qui l'atteint peut déjà lire la base et la clé de chiffrement, c'est le même raisonnement que pour `kagu auth`. L'acteur du journal est `cli` ; son nom est `uid:<uid>` du pair, puis, pour un apply, le compte que la commande déclare : indicatif |
| Alerte par e-mail | Kagu → le relais SMTP | STARTTLS exigé (défaut, 587) ou TLS dès la connexion (465), certificat vérifié contre le magasin du système ; `none` seulement si l'adresse jointe est sur la boucle locale ou un réseau privé, vérifié à la connexion | Kagu s'authentifie par AUTH PLAIN ou LOGIN, après le chiffrement. Un relais qui ne propose pas STARTTLS est refusé : jamais de repli en clair. Au-delà du relais, le message voyage comme tout courrier, et son destinataire le garde |
| Alerte Matrix | Kagu → le serveur d'accueil | TLS : le serveur d'accueil est exigé en `https://` | Kagu écrit au nom du bot par `Authorization: Bearer <jeton>`, le jeton du canal ; qui a ce jeton parle au nom du bot partout où il est invité. Le serveur d'accueil prouve qui il est par son certificat. Le message dit ce que dit le corps d'un webhook, et le salon le garde |
| Hyperviseur | Kagu → l'API de Proxmox (`https://hôte:8006`), en lecture, toutes les cinq minutes | TLS : le certificat se juge par le magasin du système, ou par l'**empreinte SHA-256** que l'opérateur a épinglée (un Proxmox livre un certificat auto-signé) ; pas de redirection suivie | Un jeton d'API Proxmox en lecture seule (rôle `PVEAuditor`, plus un droit sur le stockage des sauvegardes : « Lire les sauvegardes »), dans `Authorization: PVEAPIToken=…` ; le jeton ne voyage nulle part ailleurs. Voir « Comment un hôte Proxmox se lit » |
| Alerte | Kagu → le canal | Celui de l'URL : TLS si elle est en `https://`, rien sinon, et l'interface le dit | Kagu prouve au récepteur que c'est lui, par `Kagu-Signature`, HMAC-SHA256 du corps avec le secret du canal, quand il y en a un. Le récepteur ne prouve rien : un 2xx suffit. Le corps dit le nom de l'objet, de la machine, la cible d'une sonde, le point de montage : ce qu'un canal reçoit, son service le garde |

Donc non, rien ne passe en clair sur le LAN de l'infra : le seul clair est sur
la boucle locale de la machine Kagu, entre Traefik et le processus. Entre
deux machines, l'agent exige HTTPS, ou qu'on lui dise explicitement que le
réseau est déjà chiffré.

Au repos, les secrets que l'opérateur saisit dans l'interface sont chiffrés dans la
base ; voir « Ce qui est stocké, et où ». Le fichier de l'annuaire exporté n'en
porte aucun : voir « Comment l'annuaire s'exporte et s'applique ».

## Ce qui est stocké, et où

Le schéma de la base, tables, clés étrangères et index, se lit en un fichier :
[`migrations/001_schema.sql`](../../migrations/001_schema.sql), groupé par
domaine et commenté. Le tableau dit ce qui est gardé et pourquoi ; le fichier
dit comment. Une migration de plus part de `002`.

| Où | Fichier | Contenu | Protection |
| --- | --- | --- | --- |
| Machine Kagu, `state_dir` | `kagu.db` | Les machines (`machines` : nom, hôte, adresse, système, rôle choisi ; `base_domain` et `public_name`, migration `071`, texte vide par défaut, index unique sur le domaine de base non vide, « Le domaine de base d'une machine »), leurs agents (`agents` : clé publique Ed25519, version, racine `/srv/workspace`, date d'enrôlement, dernier signe de vie, révocation, l'empreinte de la clé du serveur que l'agent dit avoir épinglée `server_key_fingerprint`, le dernier rang d'ordre donné `last_order_seq`, les ancres de confiance locales que l'agent dit tenir `anchors` (texte de l'en-tête ; NULL tant qu'il n'a rien dit), le compte sous lequel il tourne `run_as_uid` et `run_as_name` (nuls tant qu'il ne l'a pas dit), la moitié publique X25519 envoyée à l'enrôlement `seal_public_key` (migration `060`, 32 octets ; nulle chez un agent d'avant) ; un seul actif par machine, l'index `agents_one_active` le tient), d'où il tient ses droits `policy_source` (`policy`, `identity`, `refused`) et l'empreinte SHA-256 de sa politique `policy_digest` (migration `051` ; nulles tant qu'il n'a rien dit), la raison d'une politique refusée `policy_refusal` et ce qu'elle nomme `policy_refusal_detail` (migration `059` ; nulles hors source `refused`), le protocole annoncé à la dernière ouverture du flux `protocol` (migration `052` ; NULL tant qu'il n'est pas revenu depuis), les genres d'ordres qu'il y a annoncés `order_kinds` (migration `056`, JSON genre → numéro ; NULL tant qu'il n'a rien annoncé, un agent du protocole 2), l'échéance de chaque droit rapporté qui en a une `rights_until` (migration `053`, JSON nom → heure ; NULL sans échéance), les droits que chaque agent rapporte (`agent_capabilities` : droit, chemins, instant du rapport, et `unavailable`, la raison pour laquelle son compte ne peut pas l'exercer, vide s'il le peut), les jetons d'enrôlement (avec les droits du jeu choisi, `requested_capabilities`, pour l'écran seulement : aucun droit ne s'en pose, et l'agent qui l'a consommé, `agent_id`), les champs que l'agent a dits de lui et que le serveur a refusés (`machine_report_refusals`, migration `050` : `hostname`, `system`, `arch`, `version` ; jamais la valeur refusée) | Jetons stockés hachés : une copie de la base n'enrôle personne. Un jeton vaut **1 h** et sert une fois (`machine.TokenLifetime`) ; au démarrage, `serve` efface les jetons périmés jamais servis et les consommés depuis plus de 90 jours, **sauf celui d'un agent actif** : il dit ce qui était demandé, contre quoi se lit ce que l'agent rapporte. La clé publique n'est pas un secret. Une valeur refusée (`machine.RefusedFields` : nom d'hôte RFC 1123, texte de 120 octets sans caractère de contrôle ; au flux, le système par `machine.IsSystemName`) n'est jamais écrite ; son refus l'est, la fiche le rend (`report_rejected`) jusqu'au champ redit valable ou au ré-enrôlement. La `050` a rejugé une fois, par ce même juge, ce qu'une base d'avant gardait : la valeur refusée effacée, son refus noté. Une machine retirée emporte ses agents, leurs droits et ses refus (cascade) |
| Où tourne chaque machine, `state_dir` | `kagu.db` | Le type rapporté (`machines.kind`), la correction de l'opérateur (`kind_override`, `host_override`), les cartes réseau (`machine_interfaces` : nom, adresse MAC), les disques physiques (`machine_block_devices` : nom, modèle, taille, nature, amovible), les pools (`machine_storage_pools` : genre, niveau, état, taille, disques) et les grappes d'hyperviseurs (`hypervisor_clusters`, `machine_proxmox.cluster_id`) | Rien de secret : des noms de noyau et des adresses MAC. Chaque rapport de l'agent remplace les listes ; une machine retirée les emporte (cascade), une grappe sans hôte est retirée |
| Machine Kagu, `state_dir` | `kagu.db` | Les tâches surveillées et leur jeton de ping, **chiffré** (AES-256-GCM, clé du serveur, lié à sa ligne) : la page doit le réafficher. Pour le retrouver à chaque ping, la colonne `token_lookup` garde son SHA-256 ; le chiffré est dans `token_sealed` | Une copie de la base seule ne livre pas les URL de ping ; elle donne l'empreinte, qui ne remonte pas au jeton (128 bits tirés au hasard). Qui a la base **et** `secret.key` les lit. Le jeton se régénère depuis la page de la tâche : l'ancienne URL cesse aussitôt de répondre, sans recréer la tâche. La machine d'une tâche, facultative, est en `restrict` : une machine à laquelle une tâche est rattachée ne se retire pas (409 `machine.has_heartbeats`), on détache la tâche d'abord |
| Machine Kagu, `state_dir` | `kagu.db` | Les pings bruts (forme, source, méthode, corps tronqué à 10 Kio, **en clair**) et les exécutions (début, fin, durée, code, issue dont « manquée » : un retard sans exécution) | Purgés : pings après 7 jours, exécutions après 90 jours |
| Machine Kagu, `state_dir` | `kagu.db` | Les ressources mesurées par machine : le brut toutes les 10 s dans `machine_samples` (dont la taille de l'ARC ZFS, `zfs_cache`, vide sans ZFS), ses volumes dans `machine_disks`, les moyennes par heure et par jour dans `machine_rollups` (une ligne par machine, granularité `hour` ou `day` et seau) | Purgés : brut et volumes après 48 h, horaire après 90 jours, journalier après un an. La machine retirée emporte tout |
| Machine Kagu, `state_dir` | `kagu.db` | L'annuaire déclaré : `projects`, `environments` (le principal de chaque projet, `main = 1`), `declared_services` (son environnement dans `environment_id`, nul : non rangé ; `mode`, `life` et `folder`, migration `062`, « Comment un service se déploie » ; `former_compose_project`, `former_compose_dir`, migration `078`, l'avant d'une prise en main jusqu'au premier « Démarrer » réussi, « Prendre en main un service lancé à la main » ; `first_start` et `first_start_done`, migration `084`), `service_units` (`env`, `expose`, `depends_on`, `health`, migration `067` ; `data_mounts`, `command`, `entrypoint`, `memory_limit_mb`, migration `072`, « Comment un service se déploie » : les valeurs d'`env` et les arguments d'une commande sont en clair : un secret va dans le `.env` ; `join_proxy` 0/1, migration `073` ; `conf_dir`, migration `080` ; `pre_deploy`, `migrates_on_start`, migration `084`, « Commandes d'avant, migration au démarrage et premier démarrage »), `service_files` et `file_contents` (migration `080`, « Comment un service se déploie », les fichiers déclarés), `service_provides`, et sur chaque unité la politique de mise à jour (`service_units.update_policy`, `watch`, `hold` ou `ignore`) ; `placement_choices`, ce que la migration `061` a rangé ou laisse à choisir ; `service_addresses` (hôte, chemin, unité et port internes, `kind` `routed` ou `checked`) et `address_verdicts` (le dernier relevé de chaque adresse, trois lignes), migration `065` ; `address_hosts` (`host` clé primaire, `service_id` : l'hôte canonique d'un seul service), migration `070` ; `service_variables` (migration `085`, « Comment les variables d'un service se lisent ») : le **nom** d'une variable secrète et ce qu'on sait de lui, **jamais sa valeur ni sa longueur** ; `present`/`seen_at`, la seule donnée lue sur une machine, viennent du rapport de déploiement. Aucun secret | Pas de purge : ce que l'opérateur déclare reste. Supprimer un service emporte ses unités, ses fichiers déclarés, ses fournitures et ses variables (un contenu que plus rien ne cite part dans la même transaction), retirer un projet emporte ses environnements et laisse ses services observés non rangés ; refusé s'il a un service déployé (`project.has_managed_services`, 409) (`projects` → `environments` → `declared_services` en `restrict`, dans l'ordre du code) ; `placement_choices` vit une version ; `service_addresses` s'en va avec son service (`cascade`), son relevé avec elle, et `address_hosts` de même ; un hôte se libère avec la dernière adresse de son service qui le porte ; une machine qui porte des services ne se retire pas, un service que des sondes ou des composants visent non plus |
| Machine Kagu, `state_dir` | `kagu.db` | Le journal des fichiers appliqués : la table `applies` (`id` en `apl_` et seize hexadécimaux, `at`, `finished_at`, `actor_kind` `cli` ou `operator`, `actor_name`, `file_hash`, `file_name`, `prune`, `plan_hash`, `state` `confirmed`, `applied` ou `failed`, les quatre compteurs, `done`, `error` et `error_object`, et `plan`, le JSON `{"changes": […], "warnings": […]}` : les changements dans l'ordre d'écriture et les signaux du plan confirmé ; une ligne d'avant les signaux garde la liste seule des changements, toujours lue). **Ni le fichier ni aucun secret** : le plan ne porte que des valeurs de l'annuaire, la cible d'une sonde y est masquée (`user:…@hôte`) et un jeton n'y est jamais ; une tâche créée y est notée `token_generated` sans le jeton. Pas de clé étrangère vers les objets touchés : le journal leur survit | Pas de purge : le journal est petit (une ligne par fichier appliqué) et c'est lui qui répond à « qui a changé ça ». Une ligne restée `confirmed` au démarrage est celle d'un arrêt brutal : `serve` la passe en `failed` (`manifest.interrupted`) |
| Machine Kagu, `state_dir` | `kagu.db` | Le journal d'audit : la table `audit_events`, une ligne par geste réussi qui écrit un objet déclaré ou une autorité : `at`, `actor_kind`, `actor_name` et `actor_label` (le nom que portait l'acteur à l'instant du geste, nullable : migration `017_audit_actor_label.sql`), `action`, `object_kind`, `object_id`, `object_name` recopié, `details` (JSON plat de textes) et `apply_id` quand un apply l'a écrit, et une ligne `manifest.apply` par passage d'`apply` confirmé, qui porte son propre `apply_id` (empreintes du fichier et du plan, comptes, nombre de signaux ; jamais le fichier ni le plan). **Aucun secret** : ni mot de passe, ni jeton, ni secret, ni URL de webhook (« Le journal d'audit ») | Ajout seul : un déclencheur refuse toute modification d'une ligne, hors la mise à nul du lien `apply_id` (`ON DELETE SET NULL`). Pas de clé étrangère vers l'objet : la ligne lui survit. Purgé après **un an** (`audit.Retention`), avec les alertes, au démarrage puis une fois par jour |
| Machine Kagu, `state_dir` | `kagu.db` | L'envoi du journal : la table `audit_deliveries`, une ligne par (événement, canal qui reçoit le journal) : `status` (`pending`, `delivered`, `failed`), `attempts`, `reason` et `code` du dernier essai, `next_attempt_at`. Réservée dans la transaction de l'événement. **Aucun contenu** : le message se refait de l'événement, relu à l'envoi (« Le journal d'audit › Envoi aux canaux ») | Part avec son événement (la purge à un an) et avec son canal (`ON DELETE CASCADE`) |
| Machine Kagu, `state_dir` | `kagu.db` | Les ordres envoyés aux agents : `action_runs` (identifiant, genre `action`, paramètres sans secret `params`, machine et agent en `set null` avec `machine_name` recopié, état, `refusal_reason`, `not_after`, rang `seq` unique par agent, `requested_by` recopié de l'acteur, `requested_by_label` son nom lisible (migration `049`), `requested_at`, `finished_at` ; un seul run ouvert par service hors veto, l'index `action_runs_service_busy`, migration `066`, « Comment un service se déploie ») et leur sortie, `run_logs` (rang, instant, flux, ligne ; 64 lignes au plus par run), partie avec son run (`cascade`). Écrit **avant** que l'ordre ne parte (« Comment un ordre part et revient ») | Un run survit à sa machine et à son agent : c'est une trace. Purgé à 90 jours (`action.Retention`) avec sa sortie, par la boucle des ordres. La sortie est ce que l'agent a écrit : rien n'y est masqué |
| Machine Kagu, `state_dir` | `kagu.db` | Les étapes cochées d'un geste suivi (migrations `057`, puis `063` pour `run_id`) : `gesture_steps` (`subject` préfixé, `run:<id>` pour un ordre, `enrollment:<id du jeton>` pour l'arrivée d'une machine (voir « L'arrivée d'une machine »), `chain:<sujet>` pour un enchaînement d'ordres (voir « Les ordres enchaînés ») ; `position`, l'ordre d'affichage ; `key`, la clé du catalogue ; `state` `running`, `done`, `failed` ou `skipped` ; `detail`, 200 caractères au plus, nettoyé par `untrusted.Strip` ; `at` ; `source_addr`, nul pour un run ; `run_id`, le run d'un maillon `chain:`, nul hors `chain:` ou tant que l'ordre du maillon n'est pas connu parti). **Aucune clé étrangère** : un run purgé ou un jeton expiré ne bloque rien | La purge des runs efface elle-même les lignes `run:<id>` des runs purgés, et les sujets `chain:` entiers dont la dernière étape a plus de 90 jours, dans sa transaction ; la purge des jetons du démarrage (`PurgeTokens`), les lignes `enrollment:<id>` de tout jeton qui n'est plus (purgé, annulé, remplacé). Le détail est ce que l'agent a écrit, nettoyé, rien n'y est masqué |
| Machine Kagu, `state_dir` | `kagu.db` | Les versions des services : `service_releases` (migration `069`), une ligne par déploiement envoyé (`docker.deploy`, `docker.update`) : rang `number` par service (jamais réutilisé, jamais affiché), `label` (le nom, 64 caractères au plus, `CHECK`, migration `076` : celui que l'opérateur donne, sinon l'étiquette de l'unité principale ; vide pour une unité épinglée par empreinte seule ou un instantané illisible à la migration), `state` parmi les six de `deploy.ReleaseStates` (`CHECK`), `snapshot` (la déclaration à l'envoi, en JSON aux noms du corps de l'API), `compose_sha256` (le `compose.yml` envoyé), `image_digests` (migration `077`, JSON `{"<unité>":"sha256:…"}` du rapport de l'agent, nul s'il n'en a rapporté aucune), `reverts_number` (migration `081`, le rang que reprend un retour, nul sinon), `pre_deploy_ran` (migration `084`, 0/1 : l'agent rapporte avoir lancé les commandes d'avant, `deploy.pre_deploy_ran` de son résultat, la dernière ratée comprise ; jamais sur leur seule présence dans l'ordre), `judged_by` (`none` tant que rien ne juge la santé ; `healthcheck` ou `stable` quand l'agent l'a jugée, lu du rapport, « Comment un service se déploie » ; `probes` quand l'agent est revenu après le veto d'une sonde liée, « Le retour de version d'un service »), `reason`, `run_id`, l'auteur recopié (`actor_kind`, `actor_name` : le compte ou le nom du jeton, jamais la session), `requested_at`, `settled_at`. L'instantané cite chaque fichier déclaré par son empreinte (`units[].files[]` : `name`, `path`, `sha256`) et `conf_dir`, **jamais le contenu**, qui vit une fois dans `file_contents`. Une `active` et une `pending` au plus par service (deux index uniques). **Aucune valeur de secret** : l'`.env` part avec l'ordre, jamais dans une version (« Comment un service se déploie ») L'instantané porte les réglages de la déclaration (`units[].env`, valeurs visibles par R-D3-6, et `expose`, `depends_on`, `health`) : un jeton les lit au niveau 0 dans `…/releases`, comme il lit déjà le `compose` rendu dans `params` de `GET /api/actions` ; la fiche et la liste de l'annuaire les rendront au même format avec T06-36. Jamais le `.env`. | 50 par service : l'écriture d'une version efface les plus vieilles au-delà, jamais l'active, celle vers laquelle elle reviendrait, une `pending` ou une `awaiting_decision` (`deploy.ReleasesToDrop`) ; les contenus de fichiers que seules ces versions citaient partent avec elles (`store.purgeFileContents`). Part avec son service (`cascade`) ; survit à son run, que la purge des 90 jours emporte (`run_id` passe à nul) |
| Machine Kagu, `state_dir` | `kagu.db` | Le rattachement des conteneurs à l'annuaire : `containers.unit_id` (l'unité déclarée, nulle tant que rien ne rattache) et `containers.match_level` (`label`, `compose` ou `name`), recalculés à chaque rapport et après chaque écriture de l'annuaire ; la table `ignored_keys` (machine, genre `compose_service` — valeur `projet/service` —, `compose_project` ou `container_name`, valeur) des conteneurs que l'opérateur dit voulus. Les deux labels du produit que le conteneur porte, `containers.label_service` et `containers.label_unit` (texte, vides par défaut) et `containers.label_invalid` (0 ou 1 : des labels de la marque étaient là, mal formés), pour que le rapprochement relise la valeur sans la demander à l'agent ; aucun autre label n'est gardé. Aucun secret, aucun identifiant Docker : une clé d'observation survit à la recréation du conteneur | `unit_id` passe à nul quand l'unité est supprimée (`ON DELETE SET NULL`), `ignored_keys` part avec sa machine. Pas de purge : l'opérateur retire une clé d'un geste |
| Machine Kagu, `state_dir` | `kagu.db` | Les conteneurs : une fiche par conteneur dans `containers` (nom, projet Compose, image, état Docker, code de sortie, tué faute de mémoire, tué sans arrêt demandé, arrêt demandé, santé, ports publiés, mode réseau, privilégié, dépendances déclarées, dates ; depuis la migration `078`, chaque montage (`mounts` : type, nom d'un volume, source sur la machine, chemin dans le conteneur, nature de la source d'un chemin de l'hôte, `dir` ou `file`, relevée par `Lstat` sans rien ouvrir), les capacités ajoutées `cap_add`, les périphériques `devices`, `image_built_here` : ce que la prise en main lit. **Jamais** un nom ni une valeur d'un `.env`), ses transitions dans `container_events`, ses mesures dans `container_samples`, ce que chaque machine dit de son Docker dans `machine_engines` | Purgés : transitions après 90 jours, fiche d'un conteneur détruit après 30 jours avec ses transitions et mesures, mesures après 48 h ; plafonnés par machine (fiches vivantes, archivées, transitions, cadence des mesures : « Comment les conteneurs sont suivis », point 6). **L'extrait de journal** d'un arrêt anormal (50 lignes, 10 Kio) est stocké en clair sur la transition : ce qu'une application écrit dans ses logs peut s'y trouver |
| Machine Kagu, `state_dir` | `kagu.db` | Les clés SSH autorisées que chaque agent relève (migration `011_ssh_keys.sql`) : `ssh_reports` (une ligne par machine : relevé tronqué ou non, instant), `ssh_accounts` (machine, compte, uid, état `read`, `none`, `denied`, `unsafe` ou `too_large`, relevé tronqué, lignes ignorées) et `ssh_keys` (compte, fichier `authorized_keys` ou `authorized_keys2`, **empreinte SHA256**, type, taille en bits, commentaire borné à 64 octets, noms d'options reconnus). **Jamais le contenu d'un fichier ni la clé publique entière** : l'empreinte ne remonte pas à la clé | Remplacé en entier à chaque relevé retenu, dans une transaction : ce qu'une machine ne dit plus disparaît. Pas de purge d'âge. La machine retirée emporte tout (`ON DELETE CASCADE`), et le plan de suppression compte « clés SSH relevées » |
| Machine Kagu, `state_dir` | `kagu.db` | Les unités systemd que chaque agent relève (migration `029_systemd_units.sql`) : `systemd_reports` (une ligne par machine : systemd lu ou non, raison, relevé tronqué ou non, instant) et `systemd_units` (machine, **nom** de l'unité de service, état de chargement, état d'activité, sous-état : trois mots de listes fermées). **Jamais** la description, le fichier de l'unité, ses `Environment=`, son processus ni son groupe de contrôle | Remplacé en entier à chaque relevé retenu, dans une transaction : une unité que la machine ne dit plus disparaît. Pas de purge d'âge. La machine retirée emporte tout (`ON DELETE CASCADE`), et le plan de suppression compte « unités systemd relevées » |
| Machine Kagu, **mémoire du processus `serve`** | aucun fichier | Qui a joint quels ports de l'hôte de chaque machine (`hostconn.Service`) : **une vue = un port, une source (compte, adresse du réseau local ou Internet), première et dernière vue**. Aucune migration. Au plus 2 000 vues par machine (les plus anciennes partent) | Perdu à l'arrêt de `serve` : chaque agent redit son rapport à l'ouverture de son flux, les vues repartent de zéro. Jamais dans la base, ni dans une sauvegarde, ni dans le journal d'audit |
| Machine Kagu, **mémoire du processus `serve`** | aucun fichier | Les fins de session que des flux de l'opérateur attendent (`internal/fact/auth/session_watch.go`) : par session, un canal, le nombre de flux qui l'attendent, un minuteur posé à son échéance. Rien de la session elle-même | Perdu à l'arrêt de `serve`, avec les flux. Une session effacée hors de `serve` (la base modifiée à la main) n'est vue qu'au ping du flux (15 s) ; le canal local de root passe par `serve` et ferme les flux tout de suite |
| Machine Kagu, `state_dir` | `kagu.db` | Les liens entre instances (migration `030_links.sql`) : la table `links`, une ligne par lien : l'instance de départ et celle d'arrivée (**machine et clé stable**, `compose:projet/service`, `container:nom` ou `systemd:unité.service`, jamais un identifiant Docker), la nature (`order`, `config`), la **preuve** (`declared`), le **signal** (`depends_on`, `container_link`, `operator`), un port facultatif, la première et la dernière vue. Aucune valeur de configuration, aucun environnement | Jamais effacé parce qu'on ne le revoit plus : la dernière vue vieillit, l'écran dit « Ancien » après 7 jours. Un lien d'outil se rafraîchit au rapport suivant ; un lien de l'opérateur ne se retire que par lui (`DELETE /api/directory/links/{id}`). Au plus 2 000 liens par machine. La machine retirée emporte les siens (`ON DELETE CASCADE`) |
| Machine Kagu, `state_dir` | `kagu.db` | L'hôte Proxmox qu'une machine porte et ce que son API en a dit (migration `013_proxmox.sql`) : `machine_proxmox` (une ligne par machine : adresse de l'API, identifiant du jeton, **secret du jeton chiffré**, empreinte épinglée, nœud, version, instant de la déclaration et du dernier relevé réussi, clé du refus du dernier relevé qui a échoué), `proxmox_guests` (VM et conteneurs : numéro, type `qemu` ou `lxc`, nom, état, modèle ou non, vCPU, mémoire et disque **alloués**, machine enrôlée rapprochée, dernière sauvegarde connue et sa taille ; depuis la migration `020`, le stockage de la plus récente, le nombre d'archives vzdump vues et leur taille totale) et `proxmox_storages` (nœud, nom, type, total, utilisé, libre, contenus acceptés, actif ; depuis la migration `035`, si le jeton lit les archives du stockage). **Jamais le contenu d'une VM** | Le secret du jeton est chiffré comme les autres (« Ce que le chiffrement couvre ») ; il ne sort jamais de l'API ni des journaux. Les VM et les stockages sont remplacés en entier à chaque relevé réussi, dans une transaction : ce que l'hôte ne montre plus disparaît, un relevé qui échoue garde le précédent. Pas d'historique, pas de purge d'âge. La machine retirée emporte l'hôte et ses relevés (`ON DELETE CASCADE`) ; une VM rapprochée d'une machine retirée reste, sans lien. Le plan de suppression compte « hôtes Proxmox déclarés » et « VM Proxmox rapprochées » |
| Machine Kagu, `state_dir` | `kagu.db` | Les rôles que l'agent reconnaît sur sa machine (migration `014_machine_roles.sql`) : `machine_roles` (machine, rôle de la liste fermée `proxmox_ve`, version trouvée ; aujourd'hui le seul rôle). **Aucun secret, aucun droit** : un rôle se montre, il n'ouvre rien | Un reflet du dernier rapport, remplacé en entier à chaque rapport retenu : un rôle que l'agent ne voit plus disparaît. Pas d'historique, pas de purge d'âge. La machine retirée l'emporte (`ON DELETE CASCADE`) |
| Machine Kagu, `state_dir` | `kagu.db` | Le retour arrière des agents (migration `018_agent_rollback.sql`) : `agents.rollback_version` (la version du retour arrière que l'agent a dite à l'ouverture de son flux, 0 tant qu'il ne la dit pas) et `machines.update_last` (« à mettre à jour en dernier », 0 par défaut) | Aucun secret. `rollback_version` se réécrit à chaque ouverture de flux ; `update_last` ne change que par l'opérateur |
| Machine Kagu, `state_dir` | `kagu.db` | Les pare-feu que l'opérateur déclare et ce que leur API en a dit (migration `015_firewalls.sql`) : `firewalls` (nom unique sans casse, connecteur `opnsense`, adresse de l'API, clé d'API, **secret d'API chiffré**, empreinte épinglée, version, instants de la déclaration et du dernier relevé réussi, clé du refus du dernier relevé qui a échoué), `firewall_interfaces`, `firewall_rules` (dans l'ordre où le pare-feu les rend), `firewall_leases` et `firewall_gateways`. **Jamais le trafic, jamais un journal de filtrage** | Le secret est chiffré comme les autres (« Ce que le chiffrement couvre »), lié à sa ligne ; il ne sort jamais de l'API ni des journaux. Les quatre tables de relevé sont remplacées en entier à chaque relevé réussi, dans une transaction ; un relevé qui échoue garde le précédent. Une autre adresse d'API ou un autre connecteur à la redéclaration efface le relevé (il décrivait un autre appareil). Pas d'historique, pas de purge d'âge. Le pare-feu retiré emporte son relevé (`ON DELETE CASCADE`). Un pare-feu n'appartient à aucune machine : le plan de suppression d'une machine n'en compte aucun. Au plus 20 pare-feu |
| Machine Kagu, `state_dir` | `kagu.db` | Le réseau des conteneurs : les réseaux Docker de chaque machine dans `machine_networks` (nom, pilote, interne, projet Compose), l'appartenance de chaque fiche à ses réseaux dans `container_networks` (adresse, alias) | Remplacés à chaque inventaire ; la fiche supprimée emporte ses appartenances, la machine retirée emporte tout. Les adresses sont celles des réseaux internes de Docker, pas des adresses publiques |
| Machine Kagu, `state_dir` | `kagu.db` | Les sondes dans `probes` (nom, type, cible, machine qui sonde, service surveillé, état, cadence, seuils, attentes HTTP, poignée de main TLS demandée, dernier essai, `revised_at` : l'instant de la dernière édition qui a remis l'état à zéro), chaque essai dans `probe_results`, l'agrégat par jour UTC dans `probe_days` | Purgés : essais après 7 jours, agrégat après un an. La sonde supprimée emporte son histoire ; `machine_id` (la machine qui la lance) est en `restrict` : une machine qui lance des sondes ne se retire pas (409 `machine.has_probes`), on change la machine de la sonde ou on la supprime d'abord. `service_id` vise un **service déclaré**, sur n'importe quelle machine, en `restrict` : un service qu'une sonde surveille ne se supprime pas (409 `directory.service_linked`, avec le plan), et recréer un conteneur ne casse plus rien. La cible est écrite en clair : une copie de la base dit ce qui est surveillé, pas comment y entrer. Une cible HTTP n'accepte pas d'identifiants (`https://nom:mot@…`, refus `probe.target_credentials`) ; une sonde qui en portait d'avant ce refus **perd son mot de passe au démarrage** (R-D5-19) : le nom d'utilisateur reste, la sonde est mise en pause (jamais effacée, son historique reste) et l'alerte `probe_password_removed` dit de régler la cible à nouveau (« Comment une cible est sondée »). Il retire aussi le mot de passe que gardaient `alerts.details.target` les alertes `probe_down` écrites avant le masquage (22/09 au 19/10). Ce démarrage compacte la base une fois (`VACUUM`, puis journal `-wal` vidé dans le fichier) pour que l'ancienne valeur n'y reste pas ; les démarrages suivants n'en trouvent plus et ne compactent pas. `secure_delete` est actif : une ligne effacée est écrasée, pas laissée dans une page libre. **Coût** : chaque suppression écrit ses pages, et le compactage a besoin de place disque (échec journalisé, le démarrage continue). Les copies de la base faites avant (sauvegarde, restic) gardent l'ancien mot de passe jusqu'à leur expiration |
| Machine Kagu, `state_dir` | `kagu.db` | Le dernier certificat vu par chaque sonde, dans `probe_certificates` (une ligne au plus par sonde, partie avec elle) : sujet, émetteur, dates, empreinte SHA-256, chaîne valide, nom correspondant, agrafe OCSP | Écrasé à chaque essai qui en voit un ; un essai muet n'efface rien. **Aucun historique, aucune chaîne complète** : le renouvellement se lit au changement d'empreinte, l'âge sur la date de début. Rien de secret : un certificat serveur est public par construction |
| Machine Kagu, `state_dir` | `kagu.db` | La publication d'un projet dans `projects` (`slug` unique et non nul : le projet est publié ; annonce en texte brut, langue, `published_at` ; le titre de la page est celui du projet) ; les composants dans `status_components` (leur projet, en `cascade` ; nom public, ordre ; `frozen_at`, posé par la migration 061 sur ceux d'une page qui perdait un service), leurs objets dans `status_component_members` (quatre clés étrangères, exactement une remplie ; celle du service vise un **service déclaré**, en `restrict`), les incidents dans `incidents` (titre, impact, statut, fenêtre d'une maintenance, dates), les objets qu'ils visent dans `incident_targets` (quatre clés étrangères, exactement une remplie, en `cascade` : un lien seul, l'incident reste), leur fil dans `incident_updates`. Une maintenance ne tait aucune alerte : c'est un silence qui le fait | Les quatre clés d'un membre sont en `restrict` : une machine, un service, une sonde ou une tâche qu'un composant affiche refuse d'être supprimé tant qu'on ne l'a pas retiré du composant ; le composant supprimé emporte ses liens ; la page supprimée emporte ses composants de même. Un incident ne vise pas un composant : il vise des objets, et l'objet supprimé détache l'incident (compté dans le plan), qui garde son texte et son fil. Un projet qui a sa page refuse d'être supprimé (`project.has_status_page`). Incidents résolus purgés après un an. Tout est écrit par l'opérateur pour être lu par le public : rien de secret |
| Machine Kagu, `state_dir` | `kagu.db` | Le dernier constat sur chaque image d'une machine dans `image_checks` (issue, empreinte tirée, empreinte publiée, tag plus récent et son empreinte, type déduit) ; sur la fiche `containers`, ce que Compose dit du service (`compose_service`, `compose_dir`, `compose_file`). La politique de l'opérateur ne vit plus sur la fiche : elle est sur l'unité (`service_units.update_policy`) | Écrasé à chaque vérification ; purgé après 30 jours sans vérification ; la machine retirée emporte tout. Le dossier du projet Compose est un chemin de la machine, en clair |
| Machine Kagu, `state_dir` | `kagu.db` | Les alertes dans `alerts` (type, gravité, objet et son nom recopié, machine, service déclaré, détails en JSON, dates dont le début du calme, la lecture (`acknowledged_at`), la dernière annonce (`notified_at`) et le rappel parti (`reminded_at`) ; l'objet et le service en clés étrangères `set null`), les canaux dans `alert_channels` (**URL et secret chiffrés** — le jeton du bot pour Matrix —, format, destinataires d'un e-mail ou salon Matrix dans `destination`, gravité minimale, `categories` : les familles reçues, séparées par des virgules, **vide = toutes**), les livraisons dans `alert_deliveries` (événement, essais, motif, code, heure de l'essai suivant, ou retenue par la limite du canal, ou tue par un silence), les silences dans `mutes` (cible en clé étrangère, type, fenêtre, motif, auteur `created_by` et son nom lisible `created_by_label` (migration `049`), et `announce` avec `public_title` quand le silence s'annonce en maintenance) | Résolues purgées après 90 jours, livraisons avec leur alerte, canaux sans purge. Silences finis depuis plus de 90 jours purgés avec les alertes (au départ, puis une fois par jour) ; une machine (avec ses conteneurs), un service déclaré, une sonde ou une tâche retirée emporte ses silences par la clé étrangère (`cascade`), une pause ou un archivage les garde ; le plan de suppression les compte. **L'URL et le secret d'un canal sont chiffrés** (AES-256-GCM, clé du serveur, liés à leur ligne) : un webhook Discord, Slack ou ntfy porte son jeton dans le chemin de l'URL, c'est un secret autant que la clé de signature. Il faut pouvoir les rejouer au récepteur, un haché ne servirait à rien ; l'API ne renvoie jamais le secret. Pour Matrix, c'est le jeton d'accès du bot : le déconnecter du compte du bot le révoque |
| Machine Kagu, `state_dir` | `kagu.db` | Les jetons d'API dans `api_tokens` (empreinte SHA-256, préfixe affiché, portée `read` ou `write`, nom, échéance de 30, 90 ou 365 jours ou aucune, dernier usage) et leurs verbes dans `api_token_verbs` (migration `016_api_token_verbs.sql` : un verbe du registre par ligne, aucune ligne : aucune action ; `ON DELETE CASCADE`), leur portée dans `api_tokens.machines_limited` et `guests_limited` et les tables `api_token_machines` et `api_token_guests` (migration `023_api_token_reach.sql` : « La portée d'un jeton »), et les demandes de verbe à confirmation que ces jetons déposent dans `verb_requests` (migration `025_verb_requests.sql` : « Les verbes à confirmation ») | Rien n'est en clair : une copie de la base n'ouvre rien. Révoquer **efface** la ligne, ses verbes, sa portée et ses demandes en attente ; purge des jetons échus toutes les 15 minutes ; 16 jetons au plus ; activer l'authentification de l'interface les efface tous |
| Machine Kagu, `state_dir` | `kagu.db` | L'accès de l'opérateur à l'interface dans `auth_settings` (une ligne) : le mode (`none`, `native`, `forward` ; une base en `basic` devient `native` à la migration `044`, même nom, même empreinte), l'identifiant, l'empreinte **bcrypt** du mot de passe (coût 12), le nom de l'en-tête d'identité du mode `forward` (`forward_header`), la date d'activation ; le code à six chiffres (migration `045`) : `totp_secret`, **chiffré** comme les autres secrets (clé du serveur, lié à sa ligne ; vide = aucun code), et `totp_last_step`, le dernier pas de 30 s servi ; les échecs du compte (migration `046`) : `totp_failures` (codes faux d'affilée, 0 à 5), `totp_locked_until` (fin de la suspension du code, nul sinon), `password_failures_hour` (mots de passe faux de l'heure comptée) et `password_failures_window` (début de cette heure) ; et `password_last_attempt` (migration `055`), l'instant du dernier essai de mot de passe admis, arrondi à la seconde au-dessus | Le mot de passe n'est jamais stocké ni renvoyé ; une copie de la base donne l'identifiant, pas l'accès. Le secret du code ne sort jamais de `serve` (ni dans `GET /api/auth`, ni à l'audit, ni au journal) ; il disparaît quand le compte change (passage au SSO, autre compte), pas quand root refait le mot de passe. Qui a la base **et** `secret.key` fabrique des codes : c'est le coût du TOTP (A2 §7). L'identité transmise par le SSO arrive avec chaque requête ; elle n'est stockée que dans la session qu'elle ouvre (`operator_sessions.identity`). `none` ne veut plus dire « ouvert » : aucun compte, l'installation attend sa première configuration ; une fois le compte créé, rien n'y ramène (R-A2-10). Root change le mot de passe ou le mode par le canal local (« Le canal local de root ») |
| Machine Kagu, `state_dir` | `kagu.db` | Les sessions de l'opérateur dans `operator_sessions` (migration `044`) : `id` (16 hexadécimaux, montré dans la liste et dans l'audit), `token_hash` (SHA-256 du jeton du cookie, `ident.HashToken`), `identity` (le compte, ou l'identité du SSO en `forward`), `created_at`, `seen_at` (écrit au plus une fois par minute), `expires_at` (fin absolue, 12 h), `reauth_at` (la dernière redemande réussie de cette session, nul sinon), `source` (adresse au /64), `user_agent` (200 octets au plus, nettoyé) ; `cookie_kind` (migration `048`) : `host` (`__Host-kagu_session`) ou `local` (`kagu_session_local`), vide pour une session née avant | Le jeton (256 bits) n'est jamais stocké : une copie de la base n'ouvre aucune session. Une session ne se reprend que sous son cookie de naissance ; vide, sous aucun : l'opérateur se reconnecte une fois après la migration. Une session meurt à 2 h sans requête, à 12 h, à la déconnexion, quand le mot de passe change (les autres), quand root refait le mot de passe, change le mode ou ferme tout par le canal local (toutes), et en `forward` quand son cookie arrive sans la garde du mandataire ou avec une autre identité. Les mortes sont effacées quand on les présente, à chaque ouverture et à l'échéance d'une session qu'un flux attend |
| Machine Kagu, `state_dir` | `kagu.db` | Les réglages de l'opérateur dans `settings`, une seule ligne : la langue de l'interface ; le délai du rappel des alertes de danger (`danger_reminder_hours`, 12 par défaut, 0 le coupe) ; le relais d'e-mails (`mail_host`, `mail_port`, `mail_tls`, `mail_username`, `mail_from`, et **`mail_password` chiffré** : il faut le rejouer au relais, un haché ne servirait à rien ; l'API ne le renvoie jamais, `has_password` dit seulement qu'il y en a un) ; la fin de support (`lifecycle_disabled`, à 0 tant qu'elle est activée) | Chaque écrivain relit, modifie sa clé et réécrit dans une seule transaction : la langue et le relais changés en même temps survivent tous deux, même depuis deux processus. **Le mot de passe du relais est chiffré** comme les autres secrets saisis dans l'interface, lié à la ligne des réglages |
| Machine Kagu, `state_dir` | `kagu.db` | Les seuils des alertes de ressources dans `alert_thresholds` (migration `037_alert_thresholds.sql`) : une ligne par ressource (`cpu`, `memory`, `disk`) et par périmètre, `machine_id` à NULL pour le réglage global ou la machine qu'elle surcharge (clé étrangère en `cascade`) ; seuil d'attention, seuil de danger, fenêtre en secondes (0 : la dernière lecture, le disque). Le seuil de retour n'est pas stocké | Deux index uniques partiels : une règle par ressource pour le global, une par machine et ressource. Les seuils du disque déjà réglés sous Paramètres passent au global à la migration, tels quels |
| Machine Kagu, `state_dir` | `secret.key` | La clé qui chiffre les secrets ci-dessus : une ligne `key-v1:<id>:<clé>`, AES-256, 32 octets tirés au hasard, jamais en base. `<id>` est l'empreinte courte de la clé, inscrite aussi dans chaque chiffré ; le temps d'une rotation, le fichier porte plusieurs lignes (quatre au plus) : un chiffré s'ouvre avec la clé de son `<id>`, la première ligne scelle | Mode 0600, écriture atomique, refusée si un autre compte peut la lire. `serve` la crée au premier démarrage par une création exclusive (un lien dur d'un temporaire écrit et synchronisé : si le fichier existe, elle échoue) ; deux `serve` lancés ensemble sur une base neuve tirent chacun une clé, un seul gagne, l'autre relit la sienne. `kagu secrets rotate` en tire une neuve et rescelle chaque secret, l'ancienne gardée sous `secret.key.rotated-<horodatage>` ; `kagu secrets forget` remplace une clé perdue, l'ancienne gardée sous `secret.key.forgotten-<horodatage>`. **À sauvegarder à part, une fois** : sans elle, la base garde ses données mais perd ses secrets. `kagu secrets forget` repart d'une clé neuve (voir `installation.md`) |
| Machine Kagu, `state_dir` | `server.key` | La clé qui **signe les ordres** envoyés aux agents : une ligne `ed25519-v1:<graine>`, Ed25519, tirée au premier démarrage de `serve`, jamais en base ; une seconde ligne, la clé précédente, le temps d'une rotation (`kagu secrets rotate-server-key`, puis `finish-server-key`). Sa moitié publique est livrée à chaque agent à l'enrôlement, qui l'épingle ; root la pose ensuite dans la politique (`agent trust set server-key`), aucun ordre ne la change | Les règles de `secret.key` : mode 0600 jugé sur le descripteur, refusée si un autre compte peut la lire, création exclusive (deux `serve` lancés ensemble gardent la même). Illisible ou abîmée, `serve` refuse de démarrer plutôt que d'en tirer une autre. **Qui l'a commande toutes les machines** ; perdue ou volée, chaque agent refuse les ordres (`bad_signature`) jusqu'à ce que root pose la neuve sur la machine (`trust set server-key`), sans ré-enrôler. **Hors de la sauvegarde de la base** (R-SAUV-3) : une archive ne la porte plus, et la restauration d'une archive ancienne la lit sans l'écrire ; `serve` en tire une neuve, que chaque machine accepte par `agent trust set server-key` |
| Machine Kagu, `state_dir` | `kagu.db` | L'historique des exécutions des plans de sauvegarde dans `backup_runs` (migration `019` : une ligne par cible d'un passage : plan, source, début, fin, résultat `ok`/`failed`/`refused`, raison fermée, taille de l'archive, nom de la destination), lu par l'inventaire et par `GET /api/backups/runs`. Les volumes Docker de chaque machine dans `machine_volumes` (migration `021` : nom, pilote, noms des conteneurs qui le montent ; **jamais le contenu ni la taille**) | L'historique est borné à 400 lignes par plan, purgé à l'écriture ; il survit au plan et à la destination qu'il nomme. Les volumes sont remplacés à chaque inventaire de l'agent ; la machine retirée emporte les siens. Aucun secret dans l'un ni l'autre |
| Machine Kagu, `state_dir` | `kagu.db` | La sauvegarde de la base : `backup_keyring` (une ligne : la clé **publique** `age1…` en clair, la privée `identity_sealed` scellée par la phrase de passe, l'empreinte), `backup_destinations` (nom, machine en `restrict`, chemin), `backup_plans` (le sujet, unique, le libellé, le type de source `database` ou `agent`, la machine source en `restrict`, le producteur, la sélection, la destination en `restrict`, combien garder, la dernière tentative, la clé de son refus, le dernier ordre en `set null`). **La phrase de passe n'est écrite nulle part** : ni base, ni journal, ni audit | La clé privée n'est lisible qu'avec la phrase ; la publique ne chiffre que |
| Machine Kagu, `state_dir` | `outgoing/<colis>/` | Les colis des ordres longs, de deux sortes. *À télécharger* (la base, `backup.receive`) : l'instantané de la base (`VACUUM INTO`) le temps de l'emballer, puis l'archive chiffrée jusqu'à son téléchargement par l'agent, **la vie de son ordre au plus** (`action.ParcelLifetime` : 2 min pour être pris, une heure pour finir). *À téléverser* (`backup.produce`, `Outbox.CreateForUpload`) : un colis que la machine **source** remplit par `PUT /agent/parcels/{colis}/{nom}` (l'archive chiffrée d'une VM, 64 Gio au plus, 1 Gio libre de marge ; la clé scellée y est déposée par `serve`), jusqu'à ce que la destination l'ait téléchargé ; `serve` le jette dès la cible traitée, et **un seul vit à la fois**. Vidé au démarrage de `serve`. Aucune sauvegarde n'est gardée sur cette machine | `0700`, `0600`, même disque et mêmes droits que la base ; l'instantané en clair est effacé avant l'envoi ; un téléversement n'apporte que du chiffré |
| Machine Kagu, `state_dir` | `lifecycle.json` | La dernière lecture d'endoflife.date : quel dépôt d'images est quel produit, et les branches des produits que les services utilisent (nom, maintenue ou non, date de fin, dernière version). Absent tant que la fin de support n'a jamais été activée | Données publiques, 0600, écriture atomique, remplacé d'un bloc à chaque lecture réussie ; l'effacer coûte une lecture de la source |
| Machine Kagu, `state_dir` | `upgrade/avant-<version>.db` | La copie de la base d'avant une montée de `serve`, nommée par la version qui tournait : une base entière, écrite par `serve` sous son compte (`VACUUM INTO`, « Préparer une montée de serve ») | Mode 0600 dans un dossier 0700, au compte du service. Les trois plus récentes restent, la quatrième efface la plus ancienne. Mêmes données que la base, **en clair** comme elle |
| Machine Kagu, `state_dir` | `upgrade/echec-<version>.db`, ses `-wal` et `-shm` | La base d'une montée ratée vers `<version>`, déplacée là par le retour arrière d'`upgrade` (R-B2-4) ; `echec-<version>-2.db` pour la deuxième vers la même version | Au compte du service, mode gardé (`rename` sous le compte du service, `serve` arrêté). **Jamais effacée** par Kagu : ni `upgrade`, ni le ménage des copies. Mêmes données que la base, en clair ; à effacer à la main une fois lue |
| Machine Kagu, `state_dir` | `release-keys-retired` | Les clés de version que le serveur ne croit plus, une clé publique par ligne : la courante, notée par `serve` quand il importe une version signée par la clé de secours (R-B2-10, « Comment un agent se met à jour »). Absent tant qu'aucune version de secours n'est importée | Aucun secret. Mode 0600, au compte du service, écriture atomique ; jamais écrit par root. Illisible : aucune version n'est crue. L'effacer fait recroire l'ancienne courante au serveur |
| Machine Kagu, `/run/kagu` | `agent.sock` | La socket des agents locaux, créée par `serve` à son démarrage et retirée à son arrêt : aucune donnée, une porte locale vers `/agent/…` (« La socket des agents locaux ») | Mode 0660, groupe `kagu-agent` ; seul l'uid de ce compte passe. Elle n'est pas à sauvegarder |
| Machine Kagu, `/etc/kagu` | `setup.json` | Ce que `kagu setup` retient : le jeu de droits choisi (`rights`), la réponse à la question Docker (`tools` : `yes` ou `no`) et chaque ligne cochée (`steps` : clé, état, détail, heure). Rien d'autre : ni jeton ni code | root, `0600`, écrit d'un coup après chaque ligne. Un setup relancé reprend le jeu (`--rights` le remplace) et un oui à Docker ; un non ne vaut que pour son passage : relancé sans `--no-docker`, setup repose la question tant que Docker ou restic manque. Docker refusé, `rights` garde le jeu demandé, pas « Observer ». `upgrade` le relit : présent, les unités sont celles de setup, et il les tient à jour |
| Machine Kagu, `/run` | `kagu-setup.lock` | Le verrou de `setup` (`flock`) : aucune donnée | root, `0600` ; le verrou tombe avec le processus, le fichier avec le redémarrage |
| Machine Kagu, `/var/lib/kagu-setup/release` | `SHA256SUMS`, `SHA256SUMS.minisig`, `kagu-linux-*`, `catalog.tar.gz` | La version qu'`install.sh` a vérifiée, que `setup` fait importer par `serve` dans la bibliothèque | root, dossier `0755`, fichiers `0644` : publics, lus par le compte du serveur. Récrits par le prochain `install.sh` ; rien ne les efface |
| Machine Kagu, `/var/lib/kagu-upgrade` (root, `0755`) | `state.json` | Ce que `kagu upgrade` retient de la dernière montée : la version d'avant (`running`) et la version visée (`target`), les chemins (binaire, ancien binaire, `state_dir`, version posée, copie de la base), chaque ligne cochée, `finished`, `rollback_started` (le retour arrière a commencé), `retired_key` (la version visée retire la clé courante de l'ancien binaire). Aucun secret | root, `0600`, écrit d'un coup après chaque ligne ; `upgrade --status` le relit, `upgrade --resume` repart de l'étape écrite. Une montée arrêtée après « Binaire remplacé », ni finie ni revenue, empêche d'en relancer une autre |
| Machine Kagu, `/var/lib/kagu-upgrade` (root, `0755`) | `failed.json` | Les versions qui ont échoué sur cette machine, avec l'instant : écrit par le retour arrière (R-B2-14) ; si elle ne s'écrit pas, le retour se fait quand même et le dit. `state.json` est remis à zéro à chaque montée, pas lui. Aucun secret | root, `0600`, écrit d'un coup ; une version plus haute installée fait tomber la note, à la lecture et réécrite à la fin d'une montée confirmée. Jamais lue sur `echec-<version>.db`, que l'opérateur peut déplacer |
| Machine Kagu, `/var/lib/kagu-upgrade` | `<version>/` | La version que `upgrade` installe, telle qu'il l'a vérifiée : `SHA256SUMS`, sa signature, les binaires, le catalogue. `serve` l'importe de là ; le nouveau binaire y reprend le lanceur stable | root, dossier `0755`, fichiers `0644` : des fichiers publics. Effacé quand la montée finit, ou quand sa pose ou son import rate |
| Machine Kagu, `/run` | `kagu-upgrade.lock` | Le verrou de `upgrade` (`flock`) : aucune donnée | Comme celui de `setup` |
| Machine Kagu, `/usr/local/lib/kagu` | `kagu.previous` | Le binaire du serveur d'avant la dernière montée | root, `0755` ; remplacé à chaque montée ; effacé à la fin d'une montée confirmée quand il est sous le plancher de la version installée (remède ou `floor:`, R-B2-10, R-B2-11) |
| Machine Kagu, `state_dir` | `control.sock` | La socket de commande, créée par `serve` à son démarrage et retirée à son arrêt : aucune donnée, une porte locale vers `/api/manifest/…` et, pour root seul, `/control/admin/…`. Une socket que personne n'écoute (arrêt brutal) est remplacée au démarrage suivant ; celle d'un `serve` vivant n'est jamais touchée | Mode 0600, et `state_dir` fermé au groupe et aux autres, sans quoi `serve` ne démarre pas. Elle n'est pas à sauvegarder |
| Toute machine, la machine Kagu comprise, `/var/lib/kagu-agent` (au compte de l'agent, `kagu-agent`, ou root s'il tourne en root ; `0700`, hors du dossier du serveur) | `identity.json` | Clé privée Ed25519, moitié privée de la paire X25519 (`seal_private_key`, R-B1-18 ; absente chez un agent d'avant), identifiant de la machine et de l'agent (`agent_id`), adresse de Kagu (`https://…`, `http://…` de la boucle ou `unix:<chemin absolu>`), langue, **droits** (`rights`, écrits par `-rights` au premier lancement ; absents chez un agent d'avant : `observe` seul ; ignorés dès que le dossier de la politique existe), les ancres (`anchors`), la version de politique que son binaire sait lire (`policy_format`), **la clé publique du serveur** épinglée à l'enrôlement (`server_key`), le rang du dernier ordre exécuté (`last_order_seq`). `agent policy migrate` recopie droits, ancres et clé dans la politique puis les efface d'ici | Mode 0600 ; le perdre impose un ré-enrôlement. La clé du serveur et le rang ne se touchent pas à la main (aucun ordre ne change la clé) : une autre clé fait refuser chaque ordre, un rang baissé rouvre la porte aux rejeux d'ordres encore valables (deux minutes). Les droits se lisent et se changent à la main : l'agent rapporte ce qu'il y lit, l'interface montre l'écart. Le dossier est à root et **hors de `/var/lib/kagu`**, que le compte du serveur possède sur la machine Kagu : ce compte ne peut ni remplacer le fichier ni renommer le dossier. L'agent juge sa chaîne de dossiers au démarrage (« Les droits d'un agent », état mal gardé) |
| Toute machine, la machine Kagu comprise, `/var/lib/kagu-agent` | `pending-rights.json` | Les droits que l'agent a refusés : nom, valeur d'un producteur, heure du dernier refus ; 32 au plus, 24 h chacun | Mode 0600, écrit par l'agent seul ; lu par `agent grant --pending` en root. L'effacer ne change aucun droit |
| Toute machine passée par `agent policy migrate`, `/etc/kagu-agent` (à root, `0755`) | `policy.toml`, `policy.toml.lock` | La politique de l'agent : `version`, `machine_id`, `services_root`, un bloc `[[right]]` par droit, la clé du serveur acceptée (`[[server_key]]`), les ancres (`[anchors]`) (« La politique de l'agent ») ; le verrou de `grant`, `revoke`, `trust` et `policy migrate`, vide | `policy.toml` en `0640`, `root:kagu-agent` : l'agent la lit, son compte ne peut ni l'écrire ni la remplacer ; le verrou en `0600` à root. Aucun secret |
| Toute machine, la machine Kagu comprise, `/var/lib/kagu-agent` | `bin/` et `update.json` | `bin/kagu-<version>` (la courante et la précédente, rien d'autre), les liens `bin/current` (ce que le lanceur exécute) et `bin/previous` (la version d'avant la dernière bascule), et le **marqueur** `update.json` : une mise à jour (ou un retour arrière) en attente de confirmation, avec son échéance, ou ce que le lanceur en a fait (« Comment un agent se met à jour », décision 9). Aucun secret : états, numéros de version, identifiant d'ordre | `0600` au compte de l'agent. Le marqueur disparaît à la confirmation, ou une fois son rapport livré au serveur ; un marqueur illisible est écarté |
| Toute machine, la machine Kagu comprise, `/usr/local/lib/kagu-agent` | `kagu-guard` | Le **lanceur stable** : une copie du binaire, posée une fois par root (`root:root`, `0755`), que l'unité systemd lance. L'agent, qui écrit son état et `bin/`, ne le remplace jamais | Se repose à la main si le lanceur change (`GuardVersion`) ; l'agent le sait par la variable `KAGU_AGENT_GUARD` |
| Un hôte Proxmox dont l'agent a `backup.produce=proxmox-vzdump`, `/etc/systemd/system` | `kagu-vzdump.socket`, `kagu-vzdump@.service` | La **porte vzdump** : la socket `/run/kagu-vzdump.sock`, et l'unité de root qu'elle lance par connexion (`kagu-guard vzdump-gate`). Aucune donnée, aucun secret | root, `0644`. Posées par `kagu agent grant`, retirées par `revoke` (« `backup.produce=proxmox-vzdump` : la porte vzdump ») ; la socket, `0660`, à root et au groupe du compte de l'agent, disparaît avec l'unité |
| Hôte Proxmox, `/var/lib/kagu-agent` | `proxmox.json` | Le jeton Proxmox **local** de l'agent : identifiant, **secret** et empreinte du certificat (`token_id`, `secret`, `fingerprint`), posé par `sudo kagu agent proxmox-token`, retiré par `revoke` du dernier droit `proxmox.*`, jamais envoyé ni stocké par le serveur | `0600`, au compte de l'agent ; sans lui les droits `proxmox.*` sont indisponibles (« Comment un hôte Proxmox agit »). Le secret est en clair dans ce fichier : le protège le compte, pas un chiffrement |
| Un hôte Proxmox dont l'agent a `backup.produce`, `/var/lib/kagu-agent/produce/` | `<préfixe>-AAAAMMJJ-HHMMSS.tar.age.raw`, puis `….tar.age` | Les archives en cours de production : le flux brut de `vzdump` (compressé `zstd`, **en clair**), puis le même emballé dans un `tar` et chiffré pour la clé publique du trousseau ; les deux coexistent avant l'envoi, d'où **deux fois** la plus grosse VM compressée. L'agent refuse de commencer sous 1 Gio libre (`disk_full`) | `0700` et `0600`, au compte de l'agent. Vidé à la fin de **chaque** ordre, réussi ou non, et au démarrage de l'agent (un arrêt en pleine production ne laisse rien). Créé par l'agent s'il manque. Le clair de la VM ne quitte jamais cet hôte |

**Ce que le chiffrement couvre.** Six colonnes, chiffrées à l'écriture, chacune liée à sa table, sa colonne et sa ligne (un chiffré recopié ailleurs ne s'ouvre plus) :
`settings.mail_password`, `alert_channels.url`, `alert_channels.secret`,
`heartbeats.token_sealed`, `machine_proxmox.token_secret` et `firewalls.api_secret`. Un secret vide reste vide. Un chiffré a la forme `v1:<8 hexadécimaux>:<base64>` ; une valeur non vide d'une autre forme n'est jamais rendue comme un secret, la lecture la refuse. Les jetons d'enrôlement, les jetons
d'API et le mot de passe de l'interface sont hachés.

**Ce qu'il ne couvre pas.** Les extraits de journaux d'un arrêt anormal et le corps des pings
restent en clair : ils peuvent contenir un secret que l'opérateur n'a pas saisi
comme tel. La clé est **à côté de la base**, sous le même compte : le gain vaut
pour une copie de la base seule (sauvegarde égarée, disque rendu), pas pour qui
lit tout `state_dir`.

**Au démarrage**, `serve` charge la clé, la crée si elle manque et si la base
n'a aucun chiffré, puis ouvre chaque chiffré de la base pour vérifier que la
clé est la sienne, sans rien écrire. **Deux refus** : une base qui contient des secrets chiffrés alors que
`secret.key` est absente (une clé neuve chiffrerait les écritures suivantes et la
base mêlerait deux clés), et un chiffré qui ne s'ouvre pas avec la clé (autre
clé, valeur altérée). Journal : `secret key created`.

Le jeton en clair n'existe qu'à deux endroits, un instant : l'écran qui l'affiche
une fois, et la commande qui le passe à l'agent. Un jeton d'API n'existe en clair
qu'à l'écran qui le montre une fois, puis chez le client qui le garde
(mcp-maison, dans son `.env`).

## Comment une machine entre

1. L'opérateur nomme la machine, choisit son rôle (ses modules) et **un jeu de
   droits** : trois cartes, « Observer », « Gérer », « Gérer en root » ; les
   droits du jeu, groupés comme l'onglet Droits (`agentpolicy.Set.Groups`),
   restent repliés sous « Voir le détail ». `GET /api/machines` rend l'offre
   (`join` : `ready`, `domain_line`, `sets`). **Sans adresse publique en
   `https://`** (`public_url`, `machine.JoinReady`), l'ajout est grisé avec
   `sudo kagu setup --domain`, et `POST /api/machines/tokens` refuse
   `409 machine.join_needs_domain` sans tirer de jeton (R-B1-13). Sinon Kagu
   tire un jeton, en garde l'empreinte et, **pour l'écran seulement**, les
   droits du jeu (`requested_capabilities`, lus avec la grammaire de la
   politique) : aucun droit ne se pose depuis le jeton (R-DROIT-6).
2. La réponse donne le jeton **à part** et la **ligne d'ajout**
   (`machine.JoinLine`) : `curl -fsSL <versions>/<version>/install.sh | sudo sh
   -s -- join --server https://… --server-key SHA256:… --rights <jeu>`. Le
   script vient de l'adresse des versions (`releases_url` ; hors défaut, passée
   par `KAGU_RELEASES`), jamais du serveur (R-B1-12). Le bouton « Copier » copie
   **deux lignes** : la commande, puis le jeton (R-B1-10). Ré-enrôler donne la
   même ligne, précédée de `machine.ReenrollLines` : deux commandes, l'une
   après l'autre, sans enchaînement (arrêter l'agent ; retirer `identity.json`) ; la machine Kagu ne se ré-enrôle que par `setup`
   (`409 machine.local_reenroll_by_setup`).
   `install.sh … join` vérifie signature globale, version minimale et somme
   du seul binaire de l'architecture ; si l'adresse des versions ne répond
   pas, il prend les trois fichiers à la bibliothèque de serve
   (`GET /releases/<version>/{SHA256SUMS,SHA256SUMS.minisig,kagu-linux-<arch>}`,
   sans authentification ni jeton, `Library.OpenServed` qui revérifie avant
   d'ouvrir), vérifiés de même par les clés du script. Puis `kagu join`
   (`cmd/kagu/join.go`), en root, sous le verrou de setup :
   - refuse un `--server` qui n'est pas `https://`, une empreinte mal formée
     (`ident.IsKeyFingerprint`), une ligne sans `--rights` ;
   - lit le jeton **avant** la question : sur `/dev/tty` sans écho (la
     seconde ligne collée ; sinon il la demande), ou dans `--token-file` (à
     root, `0600`, effacé dès l'ouverture, bon ou non). Sans terminal ni
     fichier : refus ; `--token` n'existe pas ;
   - dit ce qui change et demande `[o/N]` (`confirmOnTerminal`, la règle de
     `confirmChange` : `--yes` seulement sans terminal) ;
   - lit `GET /agent/server-key` (sans authentification, même seau que
     l'enrôlement) et compare son empreinte à `--server-key`
     (`agent.CheckServerKey`) : un écart arrête tout, **rien n'est envoyé**,
     le jeton reste valable (`server_key_mismatch`) ;
   - coche les étapes de B1 §3 qu'il sait vérifier, par les fonctions de
     `setup` : système, compte (`kagu-agent`, dossier de la politique, état,
     binaire, lanceur stable), enrôlement (`agent -enroll-only -server … 
     -server-key …`, le jeton sur l'entrée standard), droits (unité posée,
     puis `grant --set <jeu>` et la clé du serveur, `setupRun.layPolicy`),
     service. Docker, restic, le dossier des services et le premier signal
     viendront avec leurs étapes. Une identité déjà là pour ce serveur et
     cette clé : « déjà fait », le jeton ne part pas ; pour un autre : refus.
   - « Agent enrôlé » affiche l'empreinte de la clé de l'agent
     (`ident.KeyFingerprint`), la même que la fiche montre (« Clé de
     l'agent », `agent.key_fingerprint`).
   - après chaque ligne cochée, envoie le parcours au serveur
     (`POST /agent/join/progress`, voir « L'arrivée d'une machine ») ; un
     refus de cet envoi ne coupe pas join.

   **L'arrivée d'une machine** (R-B1-11, R-GESTE-4). Tant qu'elle n'est pas
   enrôlée, son avancement vit sur son jeton : `gesture_steps`, sujet
   `enrollment:<id du jeton>`, et nulle part ailleurs ; aucune migration.

   | Qui écrit | Par où | Ce qui est jugé |
   | --- | --- | --- |
   | `join` | `POST /agent/join/progress`, sans authentification, le jeton dans l'en-tête `Kagu-Enrollment-Token` (jamais dans l'adresse), corps `{"steps": [...]}` : tout le parcours depuis la première ligne, qui remplace le précédent | Le jeton est lu par son empreinte (`ident.HashToken`) et **jamais consommé**. En attente : tout parcours passe. Servi : seulement un parcours qui dit « Agent enrôlé » fait, pour qu'une ligne recollée sur une autre machine n'écrase pas la frise de la première, et seulement dans l'heure qui suit l'enrôlement (`ArrivalProgressWindow`, la durée de vie d'un jeton) : ensuite la frise est figée, `join` relancé ne l'écrit plus (`token_consumed` sinon). Expiré : `token_expired`, rien d'écrit. 16 étapes au plus, chacune passée par `step.Clean` (`step.CleanAll`). Le seau par source de l'enrôlement, puis **dix envois par minute et par jeton** (seau keyé par l'id du jeton, 1 024 jetons suivis au plus) : 429 au-delà |
   | Le serveur, à un enrôlement refusé | `machine.Service.Enroll` | `token_expired` ou `token_consumed` : une ligne « Agent enrôlé » en échec, le code en détail, l'heure du refus, **ajoutée** à la suite du parcours du jeton (le refus rendu à l'agent ne change pas si l'écriture échoue) |
   | `setup`, pour l'agent de la machine Kagu | `POST /control/admin/local-enrollment/progress` (socket de contrôle, root seul), même corps | Sous le jeton que l'agent local a consommé, sinon sous celui qui lui est offert ; 404 avant (les premières lignes de setup précèdent le serveur, l'envoi suivant porte tout) |

   Lectures (niveau 0, ouvertes aux jetons d'API) :
   `GET /api/machines/tokens/{id}/progress` rend `state` (`pending`,
   `expired`, `enrolled`, jugé par le serveur), `expires_at` et `steps`,
   jamais le jeton ; `GET /api/machines/{id}` rend `arrival`, le parcours du
   jeton que l'agent courant a consommé (`enrollment_tokens.agent_id`), vide
   si ce jeton est purgé. La tuile « en cours d'arrivée » (fenêtre d'ajout,
   `AgentWait`) dessine ces étapes par `StepTrail`, sans liste à elle ; un
   jeton expiré se dit « Jeton expiré à <heure> », la tentative refusée
   reste dans la frise. Un silence de join n'est jamais rouge : seule
   l'heure du jeton l'est. La fiche montre la même frise (onglet Agent,
   « Arrivée de la machine »).

   L'enrôlement de l'agent (`agent.enroll`) compare aussi la clé : avant le
   jeton (`-server-key` ; exigé pour un serveur qui n'est ni `unix:` ni la
   boucle, `ErrServerKeyRequired`), puis dans la réponse ; un écart n'écrit
   pas d'identité. L'agent ne parle à un serveur distant qu'en `https://`,
   avec les autorités du système : `-allow-plain` et `-pin` n'existent plus.
   Le jeton entre par l'entrée standard de l'agent, lue seulement quand
   il n'a pas d'identité et reçoit `-server` (invite « Jeton
   d'enrôlement : » sur un terminal ; entrée vide ou fermée : refus, code 2).
   Jamais dans les arguments d'un processus : `/proc/<pid>/cmdline` se lit
   depuis tous les comptes de la machine. `-token` est refusé (code 2).
   L'agent déjà enrôlé ne lit jamais l'entrée (systemd).
   `-enroll-only` s'arrête à l'identité : enrôlé, `identity.json` écrit comme
   d'habitude, l'agent sort (code 0) sans ouvrir le flux ni exécuter d'ordre ;
   déjà enrôlé, il sort aussitôt sans rien demander au serveur. Aucun Ctrl-C.
   `-server unix:<chemin absolu>` fait passer enrôlement, flux, signal et
   téléchargements par cette socket Unix de la machine (le canal local de
   l'agent de la machine Kagu, R-B1-7) : ni TLS, ni empreinte, ni mandataire ;
   un chemin relatif ou un autre schéma est refusé avant l'envoi du jeton.
   L'identité garde `unix:…` comme adresse. L'agent
   tire une clé Ed25519, une paire X25519 et un identifiant, envoie ses deux
   clés publiques et le jeton. La moitié privée X25519 reste dans
   `identity.json` (`0600`, `seal_private_key`) ; le serveur garde la publique
   (`agents.seal_public_key`, 32 octets ou nulle chez un agent d'avant,
   migration 060) pour sceller le champ secret des ordres (R-B1-18, D3).
   Il joint l'empreinte (SHA-256, préfixée) de l'identifiant de la machine
   (`/etc/machine-id`, sinon `/var/lib/dbus/machine-id`) **et** de
   l'identifiant du démarrage (`/proc/sys/kernel/random/boot_id`) ; jamais
   les identifiants bruts, et rien s'il en manque un. Le démarrage compte
   parce qu'une image clonée (modèle de VPS, clone Proxmox) garde le
   machine-id de son modèle : vérifié le 10 octobre 2026, deux clones
   étaient pris l'un pour l'autre et le second refusé à tort.
3. `kagu serve` fait la même empreinte au démarrage (`SetServerHost`).
   L'agent qui arrive **par la socket des agents locaux** avec l'empreinte du
   serveur s'enrôle sous l'identifiant stable de la machine Kagu, `local`
   (`machineIDFor`, R-B1-7). Par HTTPS l'empreinte ne compte pas : l'agent
   devient une machine neuve sous l'identifiant qu'il a tiré, puisque
   `/etc/machine-id` et `boot_id` sont lisibles de tous. Seul le montage de
   la socket le dit à l'enrôlement (`agentapi.Handler.SocketRoutes`), jamais
   un champ de la requête ni l'adresse source. Il reprend sa ligne et son historique si elle
   existe (une base d'avant les agents, un agent révoqué) ; sinon il la
   crée, au nom de son jeton. Tant qu'elle a un agent actif, un second
   agent qui vient de la même machine par un jeton de machine neuve est
   refusé, 409 `local_agent_active` : **le jeton n'est pas consommé**, et
   remplacer l'agent passe par Ré-enrôler, sur sa fiche. Sans empreinte
   d'un côté ou de l'autre (agent plus vieux, machine sans identifiant), pas
   de rapprochement : l'agent s'enrôle sous son propre identifiant.
   L'empreinte n'est pas un secret fort : par la socket, seul le compte
   `opencloud-agent` passe, et il tient déjà un jeton. Rien de l'empreinte n'est
   stocké. Les autres machines s'enrôlent sous l'identifiant que leur agent
   a tiré, **sous la seule forme de `machine.NewID`** (minuscules, tirets aux
   places fixes) : une autre casse ou d'autres tirets sont refusés
   `bad_request`, et un identifiant égal à une machine déjà inscrite, casse
   et tirets mis à part, aussi (R-A1-11) : il partagerait son utilisateur
   restic, qui est l'identifiant en minuscules.
   Puis Kagu consomme le jeton, crée la machine (ou la retrouve) et inscrit son
   **agent** (`agt_` et seize hexadécimaux) dans une seule transaction : deux
   agents avec le même jeton, un seul passe. Le jeton ne sert plus jamais ; il
   garde le nom de l'agent qui l'a consommé.
4. À chaque connexion, l'agent tire un aléa de 32 octets et signe, avec la
   clé de son agent actif, l'étiquette `kagu-agent-proof/v2`, l'aléa,
   l'identifiant de la machine (précédé de sa longueur) et l'heure. Il ouvre
   un flux qui reste ouvert, et redit sa version, son système et ses droits
   (en-tête `Kagu-Agent-Rights`) : la version et le signe de vie se
   notent sur l'agent, l'adresse et le système sur la machine. Il dit aussi
   sous quel compte il tourne (`Kagu-Agent-Account: <uid>:<nom>`, noté
   dans `agents.run_as_uid` et `run_as_name`) et, s'il y en a, les droits
   cochés que ce compte ne peut pas exercer (`Kagu-Agent-Unavailable:
   <droit>=<raison>,…`, noté dans `agent_capabilities.unavailable`) ; l'un et
   l'autre sont jugés par le serveur avec des bornes (« Les droits d'un
   agent »), et un agent plus ancien n'en envoie aucun. En ligne,
   c'est ce flux. « Vu il y a », c'est le dernier signal, envoyé toutes les
   30 s. **La preuve ne demande rien au serveur avant elle** (protocole 2,
   #146) : il n'y a plus de défi à demander. Le serveur accepte une heure à
   5 min au plus de la sienne et retient le couple (machine, aléa) dix
   minutes, seulement après une signature vérifiée : le même aléa rejoué est
   refusé, et au-delà de dix minutes c'est l'heure qui le refuse. Un
   anonyme ne peut rien inscrire dans cet ensemble. Un redémarrage du
   serveur l'oublie : une preuve captée moins de 5 min avant peut alors
   resservir une fois, ce qui suppose de lire le trafic en clair, donc de
   tenir le proxy qui termine TLS (il tient déjà le flux).
   Chaque requête de l'agent porte `Kagu-Agent-Protocol: 3`. Le serveur
   admet les protocoles `2` et `3` (R-B2-8) : un agent d'avant reste en ligne,
   observe, et reçoit sa mise à jour. La session retient le protocole lu à
   l'ouverture du flux, et un agent du protocole 2 ne reçoit qu'`agent.update`
   (« Comment un ordre part et revient »). Un agent d'une autre version reçoit
   `426 protocol_unsupported`, sur chaque chemin `/agent/…`,
   `/agent/challenge` du protocole 1 compris.
   À l'ouverture du flux, un agent du protocole 3 **annonce les genres
   d'ordres qu'il sait exécuter**, en un seul en-tête :
   `Kagu-Agent-Order-Kinds: agent.ping@1,agent.update@1,…`, chaque genre
   de son registre (`agentwire.AnnouncedKinds`) avec son numéro
   (`agentwire.Spec.Revision`, 1 pour tous aujourd'hui ; un genre qui
   s'élargit le monte). Le serveur le garde dans `agents.order_kinds` (JSON
   genre → numéro) et ne signe à cet agent que ces genres, à ce numéro ou
   au-delà. C'est le seul moyen de dire ce qu'un agent sait faire : ni sa
   version ni son protocole ne le disent. Une annonce illisible
   (`machine.ParseOrderKinds` : genre `[a-z][a-z0-9_.]`, 64 caractères au
   plus, numéro de 1 à 999, 128 genres au plus, aucun répété) s'écrit vide,
   comme l'absence : aucun genre annoncé. Ce que l'agent sait lire de
   l'enveloppe s'y ajoutera (`floor@1` avec le plancher, `cosign@1` avec la
   co-signature).
   **L'agent ne suit aucune redirection** : une réponse 3xx est un refus, un
   proxy mal réglé ou un faux serveur ne l'envoie pas ailleurs avec ses
   en-têtes. Il lit le flux par lignes de 64 Kio au plus et par événements
   de 1 Mio au plus ; au-delà, il coupe et se reconnecte. Le serveur découpe
   un long événement en lignes `data:` de 32 Kio au plus, que l'agent
   recolle sans séparateur, et refuse d'en pousser un de plus de 1 Mio.
   L'intervalle d'une sonde reçue ne descend jamais sous le plancher
   (`probe.MinInterval`, 30 s), même si le serveur le demande.
5. Flux coupé : l'agent revient avec un délai croissant, 1 s à 60 s. Ces
   refus se lisent à part :

   | Réponse | Sens | L'agent |
   | --- | --- | --- |
   | `401 replayed` | cet aléa a déjà servi pour cette machine | tire un nouvel aléa et réessaie |
   | `401 bad_proof` | la signature n'est pas celle de la clé de l'agent | s'arrête (code 2) et le dit |
   | `401 revoked` | la signature est la bonne, mais l'opérateur a révoqué l'agent | s'arrête (code 2) et dit de ré-enrôler |
   | `404 machine_not_found` | machine retirée, ou sans agent | s'arrête (code 2) et le dit |
   | `426 protocol_unsupported` | l'agent et le serveur ne parlent pas la même version du protocole | s'arrête (code 2) et dit d'installer le même binaire que sur la machine Kagu |

   Ré-enrôler garde l'identifiant de la machine et son historique : un
   **nouvel agent** est inscrit, l'ancien révoqué dans la même transaction.
   Une preuve mal formée (`400 bad_proof`) se réessaie comme tout refus
   passager. Un agent du protocole 1 lit le `426` comme un refus passager : il
   réessaie sans fin, hors ligne, jusqu'à ce qu'on remplace son binaire
   (`installation.md`).
6. Serveur redémarré avant que l'agent ait vu la coupure : son signal arrive
   avec une session que le serveur ne connaît plus (`no_session`), l'agent
   rouvre aussitôt son flux avec une preuve neuve. Horloge de la machine à
   plus de 5 min de celle de Kagu (`clock_skew`) : la preuve est
   refusée, la machine reste hors ligne, l'agent écrit dans son journal,
   dans la langue de l'opérateur, de régler l'heure par NTP, et réessaie
   avec le même délai croissant. Tout autre refus (un 404 d'un proxy en
   plein redéploiement, un 5xx) se réessaie aussi ; seul un refus
   d'enrôlement arrête l'agent au premier lancement.

### Les droits d'un agent

Liste de départ prise par Lucas le 21 octobre 2026 (décision 9). **Appliqués
par l'agent** (#146) : chaque genre de la liste fermée déclare le droit qu'il
exige (`Spec.Right`, au registre des genres d'`agentwire`, que le serveur
et l'agent lisent tous deux ; `right.request` le calcule sur l'ordre décodé,
`Order.Right`), et l'agent refuse un ordre dont le droit n'est pas
dans ce qu'il applique : la politique de la machine, sinon son fichier
(« La politique de l'agent », plus bas). Les changer, c'est `sudo kagu
agent grant` ou `revoke` sur la machine (T03-03), plus un ré-enrôlement.

Les noms de droits ne se définissent qu'**une fois**, dans
`internal/fact/agentpolicy` (B-5 : `TestB5_RightNamesAreDefinedOnlyInAgentpolicy`) ;
`machine`, `anchor` et le registre des genres les importent, le front les lit
dans `/api/session` (`rights`, les 17 du tableau, dans leur ordre). Quatre noms
de plus, `terminal.container`, `terminal.host`, `service.free`,
`network.private`, ne se lisent que dans la politique (R-A3-10) : ni
`identity.json`, ni `-rights`, ni un jeton ne les acceptent
(`machine.capability_unknown`). La table des droits (`knownRights`) dit, par
droit, où il se lit, la grammaire de sa valeur et ce qu'il demande au système
(le groupe `docker`, la porte root) : les quatre s'y lisent (T03-05,
T03-06), `terminal.host=<compte>` (`root` sans valeur), `network.private=<n>`
(nombre de pairs, 1 à 254, `1` sans valeur, `machine.capability_peers`
sinon), `terminal.container` et `service.free` sans valeur. `agentpolicy` tient aussi les trois jeux
(Observer, Gérer, Gérer en root, figés par `TestR_A3_7_ThreeSetsAndOnlyThree`,
posés par `grant --set`, « La politique de l'agent »)
et les cinq groupes de l'onglet Droits (Voir, Déployer, Sauvegarder, Entrer,
Réseau ; chaque droit en a un, `TestGroups_EveryRightHasExactlyOneGroup`).

**« L'agent peut-il ce droit ? »** se tranche une fois, par
`agentpolicy.Fit(statut, droit, valeur, heure)` (appelé par
`machine.Agent.Fit`) : `missing` pour un agent révoqué ou absent, `unknown`
tant que l'agent n'a pas rapporté ses droits (ce que son jeton demandait n'y
change rien), `missing` si le droit manque, ne couvre pas la valeur (un chemin
pour un droit borné, un producteur pour `backup.produce`) ou échoit avant
l'heure (R-A3-5), `unavailable` et sa raison quand son compte ne peut pas
l'exercer, sinon `ok`. L'heure est la fin d'un ordre envoyé maintenant
(`action.OrderEnd`, 2 min) : l'envoi, déployer, recevoir une sauvegarde,
restic, la fiche d'une machine (`agent.fit`, un verdict par droit connu) et
l'onglet Droits jugent au même instant ; un geste permis à l'écran n'est pas
refusé à l'envoi pour son échéance (ARB-19). L'écran l'affiche sans le
recalculer.

**L'onglet Droits** de la fiche d'une machine (T03-08, R-A3-13) montre le jeu
et les groupes, jamais une liste à plat de noms. Le serveur rend le bloc
`agent.rights` (null tant que l'agent n'a rien rapporté, ou révoqué) :

| Champ | D'où | Ce que l'écran en fait |
| --- | --- | --- |
| `set` | `agentpolicy.SetOf` : les droits de jeu rapportés sont ceux d'un jeu (partout ou sur un hôte Proxmox), valeurs, droits hors jeu et droits à échéance ignorés (un jeu se pose sans échéance) ; vide sinon | Le nom du jeu (ou « Personnalisé ») et sa phrase : `rights.observe_hint`, `rights.manage_risk`, `rights.root_risk`, `rights.custom_hint` |
| `set_lines` | `agentpolicy.GrantSetLine` des deux autres jeux (des trois en personnalisé) | Chaque ligne à coller, avec `rights.paste_shows_change` |
| `root_here` | La machine Kagu (`machine.LocalID`) couvre « Gérer en root » (`CoversSet`) | `rights.root_here` en tête (R-DROIT-5) |
| `root_equivalent` | Ce que l'agent mesure de son compte (`machine.Agent.RootEquivalent`, ci-dessous) : euid 0, groupe `docker` ou `terminal.host` posé | `rights.root_account` en tête : « Le compte de l'agent vaut root sur vps-1. » (R-A3-12, décision de Lucas sur ARB-19 N-2) |
| `prepare_line` | Un droit rapporté `docker_denied` et des droits qui forment un jeu : `GrantSetLine` de ce jeu (E03-10 : `grant` refait le plan, le groupe `docker` compris) ; vide sinon, et en personnalisé (les `set_lines` des trois jeux sont là) | Sous les droits indisponibles, avec `rights.paste_shows_change` ; `machine.capability_unavailable_docker_denied` y renvoie |
| `groups[]` | `agentpolicy.GroupFits` : un groupe est `ok` dès qu'un de ses droits s'exerce, `unavailable` s'il en porte sans pouvoir, `unknown` avant le rapport, `missing` sinon ; `until`, l'échéance de son dernier droit exercé (aucune si l'un est sans échéance) | La coche : permis, permis jusqu'à une heure, pas permis |
| `groups[].grant_line` | Groupe `missing` : la ligne constante `agentpolicy.PendingLine` (`sudo kagu agent grant --pending`, R-DROIT-8) ; vide sinon | La ligne, avec `rights.paste_only_pending` et `rights.paste_shows_change` |
| `groups[].request_right` | Groupe `missing` : le droit qui ouvre le groupe (`GroupFit.Opener`) ; vide sinon | Le bouton « Demander ce droit à la machine » (`RequestRight`, ARB-1), à côté de la ligne |
| `groups[].revoke_line` | `agentpolicy.RevokeLine` des droits qu'il porte, `observe` excepté | Sous « Voir le détail » |
| `groups[].worth_root` | Déployer, quand un droit rapporté met l'agent dans le groupe `docker` (`NeedsDockerGroup`) | « vaut root », et `rights.worth_root_why` dans le détail (R-A3-12) |
| `groups[].host_terminal` | Entrer, quand `terminal.host` est posé | `rights.host_terminal_risk` sous le groupe (R-A3-12, N-M6) |
| `groups[].rights[]` | Le verdict de chaque droit (`Fit`), sa valeur et son échéance rapportées | Repliés sous « Voir le détail » |

La case **Droits** de la bande de faits, en tête de la fiche (T05-18), lit le
même bloc : le nom du jeu et « 3 sur 5 groupes permis », le compte des
`groups[]` à `ok` ; un tiret et « Pas encore rapportés » quand le bloc est
null, « Sans agent actif » sans agent ou révoqué. Elle mène à l'onglet.

Aucune ligne ne porte une valeur rapportée par l'agent : seulement des noms de
la table. Au-dessus des groupes, l'onglet dit d'où l'agent tient ses droits
(politique et son empreinte ; `rights.unprotected` et la ligne
`policy migrate` sur `identity.json` ; la politique refusée, `observe` seul),
les droits que son compte ne peut pas exercer et l'écart avec le jeton.
L'onglet Agent ne montre plus de droits : il y renvoie.

| Droit | Portée | Ce qu'il permet |
| --- | --- | --- |
| `observe` | — | Mesurer la machine, lire son Docker, lancer ses sondes : les commandes d'observation, et l'ordre `agent.ping`, qui ne change rien. Toujours là, la case est cochée et grisée |
| `probe.lan` | — | Que les sondes de l'agent composent vers **le réseau local** (boucle locale, adresses privées, partagée `100.64.0.0/10`, « Comment une cible est sondée »). **Coché par défaut** à l'émission d'un jeton (formulaire) et pour l'agent de la machine Kagu, décochable. Premier droit qu'**aucun ordre n'exige** (aucun `Spec.Right` ne le nomme) : c'est une borne de l'observation, appliquée par l'agent à ses propres sondes. Un agent enrôlé avant ne l'a pas : ses sondes du réseau local sont **suspendues** (« Suspendue — droit retiré », sans alerte) jusqu'à ce que root le pose (`agent grant --pending` ; on ne coche rien à la place de l'opérateur). Demandé à la politique **à chaque sonde** : le poser ou le retirer vaut sans redémarrage (R-A3-4) |
| `observe.env` | — | Que l'agent **lise l'environnement des conteneurs Docker** et en tire les liens entre instances de la machine (« Les liens de l'environnement »). **Refusé par défaut** : décoché dans le formulaire, absent des préréglages de rôle, absent de la ligne de la machine Kagu ; il se coche **machine par machine**, sous « Avancé : droits de l'agent », avec sa note. Comme `probe.lan`, aucun ordre ne l'exige : c'est une borne de l'observation, demandée à la politique **à chaque inventaire** du veilleur Docker (R-A3-4). Un agent enrôlé avant ne l'a pas : la carte **Liens** de la fiche d'un service dit que l'environnement n'est pas lu et porte la ligne `grant` du droit |
| `agent.update` | — | Les ordres `agent.update` (mettre à jour l'agent depuis le serveur) et `agent.rollback` (revenir à la version précédente) (« Comment un agent se met à jour »). Un agent qui n'a pas le droit refuse l'ordre ; celui qui l'a le vérifie lui-même avant de changer de binaire, et ne le fait que sous le lanceur stable |
| `restic.target` | Un dossier | Recevoir des sauvegardes restic : l'agent lance et surveille `rest-server` en écriture seule sur ce dossier (« Comment restic sauvegarde »). **Refusé par défaut**, coché par machine |
| `restic.produce` | — | Lancer restic sur la machine pour sauvegarder un service ou une VM vers une cible. **Refusé par défaut**, coché par machine. Une VM demande aussi `backup.produce`. Il couvre aussi tout ce que la source fait de **son propre dépôt** chez une destination externe : le mettre à disposition (`restic.external.provision`), l'éprouver (`restic.external.witness`, `restic.external.neighbour`), le sauvegarder, le purger (`restic.retain`) et le vérifier (`restic.verify`), les deux derniers vers `external:<id>` (R-E3-19). Lier la source à une cible (`restic.provision`) demande l'ancre `restic.target-cert` (« Les ancres de confiance locales ») |
| `restic.database` | — | Envoyer **la base de Kagu** par le dépôt externe de la machine Kagu : créer ce dépôt (`restic.external.provision`) et l'éprouver (`restic.external.witness`, `restic.external.neighbour`), sauvegarder son dossier `database-backups` (`restic.backup`, portée `database`, jamais un chemin de l'ordre), l'élaguer et le vérifier. **Hors jeu**, posé par `setup` quel que soit le jeu (R-SAUV-2) ; ne se lit que dans la politique (R-A3-10) ; `grant --set` le garde. **`restic.produce` le couvre** (une seule définition, `agentpolicy.coveredBy`, lue par l'agent comme par le serveur avant l'envoi) : « Gérer » n'a rien à poser de plus, « Observer » n'a que ce dépôt et ce dossier |
| `restic.docker` | — | Sauvegarder les **volumes nommés** et les **bases** Docker d'un service entier : l'agent lit un volume par le conteneur qui le monte (`docker cp`) et lance l'outil de dump d'une base **dans son conteneur** (`docker exec`). **Refusé par défaut**, coché par machine, avec sa note à l'enrôlement. Équivaut à la socket Docker que l'agent a déjà. Demandé **en plus** de `restic.produce` dès qu'un service porte un volume ou une base ; sans lui, l'ordre est refusé (`right_missing:restic.docker`) |
| `restic.verify` | — | Vérifier les dépôts que la machine reçoit : `restic check`, puis la relecture **en mémoire** de fichiers du dernier instantané (« Comment restic se vérifie »). **Refusé par défaut**, coché par machine, avec sa note à l'enrôlement. Demandé **en plus** de `restic.target` ; sans lui, l'ordre est refusé (`right_missing:restic.verify`) et l'écran montre la ligne `grant` du droit. Coût : l'agent déchiffre du contenu (rien n'est écrit sur son disque, rien n'est rapporté) ; il détient déjà le mot de passe du dépôt pour la rétention, le droit le dit en clair |
| `restic.browse` | — | Parcourir les dépôts que la machine reçoit, pour l'explorateur de la page Sauvegardes (« Comment on parcourt une sauvegarde ») : elle lit les **noms, tailles et dates** des fichiers d'un instantané et les rend à Kagu, qui ne les garde pas. **Refusé par défaut**, coché par machine, avec sa note à l'enrôlement. Demandé **en plus** de `restic.target` ; sans lui, l'ordre est refusé (`restic.target_browse_right_missing`) et l'écran montre la ligne `grant` du droit. Coût : un nom de fichier est déjà une donnée, et il transite par le serveur le temps de la requête (contenu jamais lu). Ce droit est distinct de `restic.verify` : vérifier ne montre aucun nom |
| `restic.restore` | — | Restaurer sur la **machine source** un fichier ou un dossier d'un instantané, **à côté de l'original** (« Comment on restaure »). **Refusé par défaut**, coché par machine, avec sa note à l'enrôlement. Sans chemin propre : la destination doit être sous un dossier de `files.write` (liens résolus), donc sous les `ReadWritePaths` de l'unité. Sans le droit, l'ordre est refusé (`restic.source_restore_right_missing`) et l'écran montre la ligne `grant` du droit. Coût : l'agent écrit sur sa machine (jamais par-dessus, jamais de suppression) ; deux droits à cocher (`restic.restore` et `files.write`) |
| `docker.deploy` | — | Déployer un service Compose déclaré, la première fois (`docker.deploy`) ; préparer le dossier d'un service pris en main (`docker.deploy` avec `prepare`, `@5`) et lire, à la demande, les noms du `.env` d'un Compose lancé à la main (`docker.env_names`) : « Prendre en main un service lancé à la main » |
| `docker.update` | — | Redéployer un service Compose déjà déployé : versions changées, `.env` remplacé (`docker.update`) |
| `backup.receive` | un chemin | Recevoir des sauvegardes, dans ce dossier |
| `backup.produce` | un à quatre **producteurs** (aujourd'hui `proxmox-vzdump`) | Produire une sauvegarde sur cette machine avec ce producteur : `proxmox-vzdump` fait lancer `vzdump` en root par la porte vzdump, que `grant` pose (voir plus bas). Ne vaut pas root : un agent compromis obtient l'archive de n'importe quel invité de l'hôte. Le droit se pose et se juge ici ; l'ordre qui s'en sert est décrit dans « Comment une sauvegarde se fait ». Sans ancre `backup.recipient` et `backup.guest` posées par l'administrateur, l'ordre est refusé (« Les ancres de confiance locales ») |
| `files.write` | un à huit chemins | Écrire des fichiers, dans ces dossiers |
| `proxmox.power` | — | Démarrer et arrêter proprement (ACPI) une VM ou un conteneur de l'hôte Proxmox, par le jeton local de l'agent (« Comment un hôte Proxmox agit »). Ne se propose que sur une machine où le rôle `proxmox_ve` est détecté |
| `proxmox.snapshot` | — | Créer un instantané d'une VM de l'hôte et supprimer **ceux que l'agent a créés** (`kg-AAAAMMJJ-HHMMSS`), jamais ceux de l'opérateur. Même condition et même jeton |

- **Forme texte**, la même dans la ligne d'installation, le fichier de
  l'agent, l'en-tête et la base : droits séparés par `,`, un droit borné
  suivi de `=` et de ses chemins séparés par `:`
  (`observe,docker.update,files.write=/opt/site:/srv/workspace`) ; pour
  `backup.produce`, ce sont des noms de producteurs et non des chemins
  (`backup.produce=proxmox-vzdump`, `^[a-z0-9][a-z0-9-]{1,31}$`, un à quatre,
  dans la liste fermée `agentpolicy.Producers`). Un chemin
  est absolu, propre (`path.Clean`), fait de lettres, chiffres, `.`, `-`,
  `_`, `/`, jamais `/` seul : la ligne se colle sans guillemets. `observe`
  s'ajoute toujours ; les droits se rangent dans l'ordre du tableau, les
  chemins triés, sans doublon (`machine.NormalizeCapabilities`).
- **À l'émission** : `POST /api/machines/tokens` reçoit `{name,
  capabilities: [{name, paths}]}` et répond `{name, token, steps: [{id,
  command}], proxmox_commands, expires_at, url_local, url_suggestion}` (`command` et
  `preparation` d'avant #447 sont remplacés par `steps` ; route réservée à
  l'opérateur, `grantsAuthority`, comme `local-enrollment` et `reenroll`) ; un droit inconnu, un chemin faux ou une
  portée fausse se refusent en 422 (`machine.capability_unknown`,
  `machine.capability_path`, `machine.capability_scope`,
  `machine.capability_producer` : un producteur hors liste). Le jeton garde la
  forme texte (`requested_capabilities`). Un jeton de ré-enrôlement reprend
  ce que le jeton de l'agent courant demandait, `observe` seul s'il ne
  demandait rien.
- **À l'installation** : `-rights` se juge avant l'enrôlement (refus, code 2,
  `agent.rights_invalid` : le jeton n'est pas consommé), puis s'écrit dans
  `identity.json` (`rights`). Un agent déjà enrôlé ignore `-rights`. Ces droits
  valent tant que la machine n'a pas de politique.
- **À chaque connexion** : l'agent redit les droits qu'il applique ; le serveur
  le stocke dans `agent_capabilities`, en remplaçant le rapport précédent.
  Un en-tête illisible ne remplace rien, le flux s'ouvre quand même ; un
  agent d'avant les droits n'envoie rien, rien n'est stocké.
- **L'écart** : l'onglet Droits de la fiche le dit quand les droits
  rapportés diffèrent de ceux que le jeton demandait
  (`capabilities_differ` : le fichier a été modifié sur la machine, ou la
  ligne avant d'être jouée). Rien à comparer tant que l'un des deux manque, ni
  quand les droits viennent de la politique (root les a changés) ou qu'elle
  est refusée (la fiche le dit à part).
- **Appliqués par l'agent** : c'est la politique, sinon le fichier, qui fait
  foi, pas le jeton.
  Un ordre dont le droit n'y est pas est refusé, `right_missing:<droit>`
  (« Comment un ordre part et revient »), sans prendre son rang ; le refus
  revient par le signal et s'inscrit au journal d'audit (`action.refused`,
  sous l'agent). Un fichier illisible vaut `observe` seul, le plus étroit,
  **sans `probe.lan`** : le réseau local se ferme aussi. `backup.receive` se juge chemin par chemin : l'ordre nomme un dossier,
  l'agent le refuse (`path_outside_right`) s'il n'est pas celui du droit ou
  l'un de ses sous-dossiers (`agentpolicy.CoversPath` : `/srv/backups2` n'est
  pas couvert par `/srv/backups`) ; sous le chemin du droit, un lien
  symbolique sur le chemin demandé est refusé de même. Écrire ailleurs que dans son état demande
  aussi à l'unité systemd de l'agent (`ReadWritePaths=`) : sans elle l'agent
  répond `path_unwritable`, et la page du jeton donne le fichier à poser.
  Les ordres de déploiement n'ont pas de chemin dans le droit : la racine
  des services est celle de l'agent (`-root-dir`), et l'unité doit l'autoriser
  aussi. `files.write` se jugera comme `backup.receive` avec l'ordre qui nomme
  un chemin ; aucun n'existe encore.
- **Un droit coché peut être indisponible** (#146, décision 2 du 22 octobre
  2026). L'agent n'est pas root par défaut : sous le compte dédié, il peut ne
  pas ouvrir la socket de Docker (compte absent du groupe `docker`), ne pas
  posséder le dossier d'un droit (la préparation ne l'a pas créé, ou une machine
  passée de root à ce compte n'a pas eu son `chown`). Il
  juge donc chaque droit coché (sauf `observe`) **avant chaque ouverture du
  flux**, et le dit : `Kagu-Agent-Unavailable: docker.deploy=docker_denied,…`,
  absent quand tout est réalisable. Il pose les mêmes questions **au moment
  d'un ordre**, avant d'écrire quoi que ce soit, et le refuse (`refused`) avec
  la même raison, lisible sur le run. Les raisons forment une liste fermée :

  | Raison | Quand | Droits concernés |
  | --- | --- | --- |
  | `docker_denied` | la socket de Docker refuse le compte (`EACCES`) | `docker.deploy`, `docker.update` |
  | `docker_missing` | pas de `/usr/bin/docker`, ou pas de socket | `docker.deploy`, `docker.update` |
  | `path_denied` | le dossier du droit (la racine des services pour Docker, ou son plus proche parent s'il manque) n'est pas au compte : `access(2)` rend `EACCES` | `docker.*`, `backup.receive`, `files.write` |
  | `path_unwritable` | `EROFS`, ou ce qui n'est pas un dossier : l'unité ne l'ouvre pas (`ReadWritePaths`) | idem |
  | `not_self_updatable` | l'agent ne tourne pas depuis `<état>/bin/` | `agent.update` |
  | `producer_missing` | `/usr/bin/vzdump` manque ou ne s'exécute pas (au refus d'un ordre `restic.backup` d'un invité : aussi le binaire de l'agent introuvable) | `backup.produce` |
  | `gate_missing` | la socket de la porte vzdump (`/run/kagu-vzdump.sock`) n'est pas là | `backup.produce` |
  | `gate_denied` | le compte ne peut pas l'ouvrir (`access(2)` en écriture rend `EACCES`, sans s'y connecter : une connexion lancerait une unité de root) ; en cours d'ordre, aussi la porte qui refuse le pair ou la demande (l'ordre finit refusé, vzdump n'a pas tourné) | `backup.produce` |
  | `proxmox_token_missing` | le fichier du jeton local manque, est illisible, mal formé ou porte un champ inconnu | `proxmox.power`, `proxmox.snapshot` |
  | `proxmox_token_unsafe` | le fichier est lisible du groupe ou des autres, ou n'est pas au compte de l'agent | idem |
  | `proxmox_pin_missing` | pas d'empreinte SHA-256 valide dans le fichier | idem |

  `agent.update` demande en plus que le compte écrive dans `<état>/bin/` : sinon
  `path_denied` avant de télécharger quoi que ce soit. `access(2)` juge l'uid
  réel, égal à l'effectif sous systemd et sous `sudo -u` ; c'est un
  pré-contrôle lisible, l'écriture reste confinée par `os.Root` et peut encore
  échouer. Docker arrêté (la socket existe, rien n'écoute) n'est **pas** un
  droit indisponible : `compose up` le dira. **Le serveur affiche, il ne
  refuse pas d'avance** : le plan de déploiement et la destination de
  sauvegarde passent à `unavailable` avec leur raison (`right_reason`), l'offre
  de mise à jour de l'agent porte la raison `right_unavailable` tout en restant
  disponible, et le bouton reste actif. Le rapport date de l'ouverture du flux,
  et un dossier rendu ou un groupe ajouté depuis le rendrait faux dans l'autre
  sens : c'est l'agent qui a le dernier mot. Les raisons n'entrent ni dans la
  forme texte des droits ni dans leur comparaison (`SameCapabilities`) : une
  raison n'est pas un écart. Côté serveur, le texte d'un pair est borné : un
  compte (`<uid>:<nom>`) dont l'uid n'est pas un entier décimal de 0 à
  4294967295 sans signe ni zéro en tête (sauf `0`), ou dont le nom n'est pas
  vide ou `^[a-z_][a-z0-9_-]{0,31}$`, n'est pas gardé (`WARN agent account
  unreadable`) ; des droits indisponibles qui nomment `observe` ou un droit
  inconnu, une raison hors liste, un doublon, un élément vide ou plus de
  2048 octets sont ignorés **en entier** (`WARN agent unavailable rights
  unreadable`), les raisons précédentes s'effacent. Dans les deux cas le flux
  s'ouvre quand même. La fiche de la machine montre le compte (« root » avec
  une ligne qui le dit, ou le nom et l'uid ; « pas encore rapporté » pour un
  agent plus ancien) et, dans une note, les droits cochés que ce compte ne peut
  pas exercer.
- **L'unité de l'agent est durcie** (R-B1-16). Le texte de référence est
  `docs/installation/kagu-agent.service`, que `machine.AgentUnitLines` suit
  (un test les compare). En plus de `ProtectSystem=strict`, `PrivateTmp` et
  `NoNewPrivileges=true` (jamais desserré) : `CapabilityBoundingSet=` et
  `AmbientCapabilities=` vides (aucune capacité, même héritée),
  `SystemCallFilter=@system-service` avec `SystemCallErrorNumber=EPERM` (un
  appel hors liste échoue au lieu de tuer `docker compose` ou `restic`, qui
  tournent sous le même filtre), `ProtectProc=invisible` (les processus des
  autres comptes sont cachés). **Pas de `ProcSubset=pid`** (arbitrage ARB-2) :
  l'agent lit `/proc/stat`, `meminfo`, `loadavg`, `mounts`, `net/dev`,
  `net/tcp`, `uptime` et `sys/kernel/random/boot_id`. Un agent gardé en root
  (drop-in `root.conf`) y ajoute `CapabilityBoundingSet=~` : sans capacité,
  root ne lit pas ce que root lit. Coût : un `root.conf` posé avant n'a pas
  cette ligne ; l'unité nouvelle le laisse root sans capacité tant qu'on ne
  l'ajoute pas.
- **`backup.produce=proxmox-vzdump` : la porte vzdump** (#266 ; décision de
  Lucas du 26/11/2026, jusqu'à la porte root générale, T14-02). Sur un hôte
  Proxmox, l'agent reste sous `kagu-agent`, dans son unité ; `vzdump` demande
  root et voit les stockages, `/run/qemu-server`, ses journaux. Il passe par
  une **socket de root** que `kagu agent grant` pose quand le droit est
  accordé et que `/usr/bin/vzdump` existe, et retire sinon (`revoke`, un
  `grant` qui ne l'a plus, `vzdump` absent : `systemctl disable --now
  kagu-vzdump.socket`, les deux unités ôtées, `daemon-reload`). Textes dans
  `internal/fact/machine/produce.go`, une seule fois :

  | Unité | Ce qu'elle porte |
  | --- | --- |
  | `kagu-vzdump.socket` | `ListenStream=/run/kagu-vzdump.sock`, `SocketUser=root`, `SocketGroup=<groupe du compte de l'agent>`, `SocketMode=0660`, `Accept=yes`, `MaxConnections=2`, `WantedBy=sockets.target` |
  | `kagu-vzdump@.service` | root, sans bac à sable ; `ExecStart=/usr/local/lib/kagu-agent/kagu-guard vzdump-gate` (le lanceur stable, que l'agent ne remplace jamais ; jamais `bin/` de l'état), `StandardInput=socket`, `StandardOutput=socket`, `StandardError=journal`, `RuntimeMaxSec=2h` |

  `grant` les écrit, puis `systemctl daemon-reload`, `enable` et `restart` de
  la socket ; une porte déjà posée telle quelle n'est pas reposée. Poser la
  porte ne relance pas l'agent.

  | Étape | Ce que fait la porte |
  | --- | --- |
  | Le pair | Son uid, lu par le noyau (`SO_PEERCRED`) : root ou le compte `kagu-agent`. Tout autre est refusé, le compte du serveur compris (membre du groupe de l'agent sur la machine Kagu) |
  | La demande | **Une ligne** de forme fermée, lue en 10 s : `<invité> <compression>`, l'invité en chiffres (1 à 9), la compression `zstd` ou `0`. Une option de plus (`--script`, `--hook`, `--dumpdir`, `--storage`), un nom, deux espaces, plus de 64 octets : refusé, rien ne se lance |
  | Le lancement | `/usr/bin/vzdump <invité> --mode snapshot --compress <c> --stdout --quiet 1` (`machine.VzdumpArguments`), environnement remplacé (`PATH` fixe, `LC_ALL=C`) |
  | La réponse | Par trames (une lettre, la longueur sur 4 octets, le contenu ; 64 Kio au plus) : un en-tête `ok` ou `refused`, les données de `vzdump`, puis une fin JSON : son code de sortie, le type de l'invité (`qemu` ou `lxc`, lu sur sa sortie d'erreur), ses 32 dernières lignes d'erreur |
  | L'arrêt | L'agent ferme la connexion (ordre arrêté) : la porte envoie `SIGTERM` à `vzdump`, puis le tue 15 s après |

  Côté agent, `backup.produce` demande `zstd`. `restic.backup` d'un invité
  fait lancer par restic (`--stdin-from-command`) le binaire de l'agent
  lui-même, `<binaire> agent vzdump-stream <invité>`, qui demande `0` (restic
  compresse et ne déduplique que du clair) et sort en erreur si `vzdump` ne
  sort pas en 0 : restic ne crée alors aucun instantané.

  L'agent juge le droit comme les autres, avant chaque ouverture du flux,
  sans lancer `vzdump` ni se connecter à la porte : `producer_missing`
  (`vzdump` manque) d'abord, puis `gate_missing`, `gate_denied` (tableau
  ci-dessus). **Ce que ça vaut** : la porte ne lance que `vzdump`, aux options
  fixées, ni `--script` (un crochet lancé en root) ni `--dumpdir` : un agent
  compromis n'a plus root par ce droit, et l'unité garde
  `NoNewPrivileges=true`. **Ce que ça coûte** : la porte ne lit ni la
  politique ni les ancres ; c'est l'agent qui juge l'ordre (`backup.guest`).
  Un agent compromis obtient donc l'archive de **n'importe quel invité** de
  l'hôte, deux à la fois au plus. L'opérateur pose le droit par une commande
  de root de plus (`grant`), la page du jeton n'a plus de préparation.

  **Une machine préparée avant la porte** (la règle `/etc/sudoers.d/kagu-agent`,
  le script `/usr/local/sbin/kagu-vzdump`, le drop-in `produce.conf` qui
  posait `NoNewPrivileges=false`) : au premier `grant` ou `revoke`, les trois
  sont retirés, dans cet ordre (la règle d'abord, qui ouvrait root), puis
  l'agent est relancé. D'ici là, son agent mis à jour dit le droit
  `gate_missing`.
- **Un état mal gardé n'applique que `observe`** (#235, décisions 3 et 4 du
  22 octobre 2026). Au démarrage, après l'avoir ouvert, la commande juge
  l'état (`agent.CheckStateDir`) : elle suit son chemin comme le noyau, depuis
  `/`, et chaque dossier traversé, ceux où mène un lien compris, doit
  appartenir à root ou au compte de l'agent et n'être inscriptible ni par le
  groupe ni par les autres (un lien : son propriétaire seulement). Seul passe
  un dossier traversé à bit collant (`/tmp`) ; le dossier d'état lui-même n'a
  pas cette exception. Le dossier ouvert doit être celui que le chemin
  désigne au moment du jugement, et `identity.json` un fichier à root (ou à
  l'agent) que les autres ne peuvent pas modifier. Un seul qui échoue, ou un
  `stat` en erreur, et l'agent écrit `WARN state dir is not safe, writing
  rights are off` (chemin, propriétaire, mode), **rapporte `observe` seul** et
  refuse tout ordre qui écrit (`right_missing`). Il ne s'arrête pas, la
  supervision continue, et la
  fiche montre l'écart « droits rapportés ≠ cochés ». Le fichier n'est pas
  touché : l'état corrigé, un redémarrage rend les droits. Un agent d'avant,
  sur la machine Kagu et non déplacé, perd ainsi ses droits d'écriture
  (installation.md, « Déplacer l'état de l'agent »).
- **Le serveur n'envoie pas ce qu'il sait refusé** : un ordre dont l'agent a
  rapporté ses droits sans celui-là est refusé tout de suite,
  `409 action.right_missing`, sans run ni journal. Tant que l'agent n'a rien
  rapporté, l'ordre part et l'agent juge.
- **Un refus de droit porte sa ligne** (B-6, T03-02) : chaque refus
  `*_right_missing` (et `restic.restore_outside_right`) se rend par
  `refusal.Missing(sentinelle, droit, machine)` ; la réponse, pour la personne
  comme pour un jeton (R-A4-10), porte `fix` : `right`, `machine` (celle dont
  l'agent doit tenir le droit : la cible ou la source, le serveur le sait) et
  `command`, la ligne que root colle : la ligne constante
  `agentpolicy.PendingLine` (`sudo kagu agent grant --pending`), qui ne
  nomme aucun droit (R-DROIT-8, essai E03-07 : un serveur pris sert aussi
  l'écran). Un ordre refusé
  `right_missing:<droit>` porte le même `fix` (sa machine), et la protection
  restic refusée faute d'un droit aussi : la vue rejuge la source avec les juges
  de l'envoi, rien si le droit est revenu. L'écran nomme le droit d'un ordre
  refusé par `fix.right`, que le serveur a reconnu (`agentwire.RightOfReason`),
  jamais en découpant la raison venue de l'agent (garde de
  `composition.test.ts`) ; sans `fix`, le texte ne nomme aucun droit
  (`action.reason_right_missing_unnamed`, ARB-19). Le front ne tient aucune table de
  clés : `LockedAction` lit `fix` et montre la ligne à copier
  (`RootCommand`, le même rendu que la ligne `trust` d'une ancre ; en carte
  étroite, une ligne tronquée, entière dans l'infobulle) : celle du refus,
  sinon celle de `/api/session` (`pending_line`) quand l'écran construit le
  `fix` lui-même. Le droit se dit à côté (`rights.missing_right`, « Il manque
  le droit docker.deploy »), avec le chemin d'un droit borné, jamais dans la
  ligne, et l'avertissement `rights.paste_only_pending` (« Une ligne de droits
  venue de Kagu est une seule commande « sudo kagu agent … », sans « ; », « | »,
  « && » ni « --yes » : sinon, ne la collez pas. », R-DROIT-8, ARB-4). À côté, hors d'une
  carte étroite, le bouton « Demander ce droit à la machine » (`RequestRight`,
  « Demander un droit à la machine » ci-dessous). Une liste qui ne porte qu'un lien (choix d'une machine,
  menu d'une VM) mène à l'onglet Agent de la fiche avec `?droit=<nom>`
  (`&chemin=` pour un droit borné), qui montre la ligne tant que le serveur
  juge le droit manquant. `MissingRight` dit un manque connu d'avance
  (déployer, mettre à jour un service, mettre à jour l'agent, sondes vers le
  réseau local) et compose `LockedAction`. Un droit coché d'avance reste un
  geste de l'opérateur : rien ne se coche seul, le jeton neuf reste à créer.
- **Une ligne à coller ne porte jamais d'enchaînement** (R-A3-15, N-M3) :
  `agentpolicy.AgentLine` écrit toutes les lignes `sudo kagu agent …`
  (`grant`, et `trust` par `anchor.TrustCommand`) et rend une ligne vide si elle
  contient `;`, `|`, `&&`, `$(` ou un retour à la ligne : le refus part alors
  sans ligne. Le binaire est `/usr/local/bin/kagu`, posé par root depuis
  une version vérifiée, jamais `bin/current`, que le compte de l'agent peut
  remplacer (R-DROIT-10 ; installation.md, « Les ancres de confiance »).
- **Un sélecteur de machine n'offre que celles qui conviennent** (#447) : la liste
  garde toutes les machines, celles qui ne conviennent pas sont grisées avec la
  raison et un lien (`unfitFor`, `MachineSelect`, option `disabled` de `Select`),
  selon le verdict que le serveur rend par droit (`agent.fit`) ; un agent qui
  n'a pas encore rapporté ses droits est grisé (`machine.fit_right_unknown`) :
  destination (`backup.receive`), machine qui produit (`backup.produce`), machine
  qui sonde (un agent actif), destinations d'un plan (`unfitDestination`).
  Services, tâches, filtres et navigation entre machines ne demandent rien de la
  machine : ils les offrent toutes.
### La politique de l'agent

Fiche A3, T03-03 à T03-06. Ce que l'agent peut faire, sur quoi, et sous
quelle clé du serveur, est écrit dans un fichier **à root**, sur la machine ; l'agent le lit et ne l'écrit jamais (R-A3-1).
Remplace la décision 10 (« les changer, c'est ré-enrôler ») : le ré-enrôlement
ne sert plus qu'à changer la clé de l'agent.

| Quoi | Où, comment |
| --- | --- |
| Le fichier | `/etc/kagu-agent/policy.toml` (`brand.AgentPolicyDir`, `AgentPolicyFile`), `root:kagu-agent`, `0640` ; le dossier à root, `0755`, créé par `agent policy migrate` (le compte de l'agent ne peut ni le créer ni l'effacer) |
| Le format | TOML décodé strictement (`agentpolicy.Decode` : clé inconnue, autre `version`, `machine_id` absent, `services_root` qui n'est pas un chemin absolu propre, droit inconnu, mal borné ou écrit deux fois = illisible). `version = 1`, `machine_id`, `services_root` (la racine des services, absente d'une politique écrite avant FIX-REVUE-RACINE), un bloc `[[right]]` par droit (`name`, `value` dans la grammaire de `-rights` : `/srv/a:/srv/b` ; pour `terminal.host`, un nom de compte Unix, `root` sans valeur ; et, pour un droit à durée, `until`, `granted_at`, `granted_boot`, `granted_uptime`), `[[server_key]]` (`key` : clé publique Ed25519 en base64), `[anchors]` (par type, une liste de valeurs, « Les ancres de confiance locales »). Une seule clé du serveur ; une seconde seulement après `trust add server-key … -keep-old`, avec `until`, `granted_at`, `granted_boot`, `granted_uptime`. Plus de deux clés, une échéance sur la première, une seconde sans échéance ni horloge ou égale à la première, une clé qui n'est pas Ed25519 en base64 = illisible. Aucune clé : lisible, mais aucun ordre ne passe (`server_key_missing`). Une échéance à moitié écrite, ou sur `observe`, = illisible |
| Les droits à durée | `grant … --for <durée>` (5 min à 7 jours, `agentpolicy.CheckDuration`) ou `--for permanent`. Sans `--for`, chaque droit prend la durée de la table : 2 h pour `terminal.host`, aucune pour les autres. L'échéance porte l'heure absolue (`until`) et l'horloge de sa pose : l'heure (`granted_at`), le démarrage (`granted_boot`, `/proc/sys/kernel/random/boot_id`), le temps écoulé depuis (`granted_uptime`, `/proc/uptime`). Une seule fonction dit si elle est passée, `agentpolicy.Lapsed`, la même que pour la clé gardée par `-keep-old` : à l'heure ; depuis le même démarrage, aussi quand le temps monotone écoulé dépasse la durée, quelle que soit l'heure affichée (NTP n'est pas authentifié, N-F5) ; après un redémarrage, l'heure seule, et une pose dans le futur tombe (R-A3-5). Sans horloge monotone (`boot_id` ou `/proc/uptime` illisible, `Clock.Monotonic`) : échec fermé. Un droit à durée déjà posé est échu ; `grant --for`, la durée de la table et `-keep-old` sont refusés (`agentpolicy.ErrNoMonotonicClock`, rien n'est écrit) ; l'agent le dit au journal à son démarrage. Coût : sur une telle machine, seuls les droits permanents existent. L'agent retire le droit seul, serveur joint ou non (`Document.LiveRights`, à chaque relecture), et rouvre son flux. Un ordre déjà accepté finit |

| La relecture | Avant chaque ordre, toutes les 15 s (`policyRereadInterval`) et à `SIGHUP`, flux coupé ou non. Le lanceur `kagu-guard`, processus principal de l'unité, attrape `SIGHUP` et le relaie à l'agent (`rollback.Guard.Hangups`) : `systemctl kill -s HUP kagu-agent` ne tue rien. Un changement (droits et leurs échéances, source, empreinte, ancres, clés du serveur acceptées, dont un droit ou une clé gardée qui échoit) rouvre le flux pour le rapporter |
| `probe.lan`, `observe.env` | Demandés à la politique à chaque sonde et à chaque inventaire Docker (`orderRunner.allows`) : suivent sans redémarrage (R-A3-4) |
| La machine visée | Celle du fichier (`machine_id`) : un ordre pour une autre est refusé `wrong_machine` |
| La racine des services | Celle du fichier (`services_root`, `Document.Root`) : root la pose, l'agent y déploie, `grant` y fait le dossier de `docker.*` et la valeur de `files.write`. La première politique (`setup`, `join`, premier `grant` dans un dossier vide) prend `/srv/workspace` (`brand.WorkspaceRoot`) ; `policy migrate` recopie celle d'`identity.json` et la dit avant la question (« Racine des services : … »). Clé absente : `/srv/workspace`. **Jamais lue dans `identity.json`** hors d'une machine d'avant la politique (R-A3-16) : une autre racine dans `identity.json` fait refuser `grant` et `revoke` avant la question, rien d'écrit ni de posé (`agent.policy_root_untrusted`, `checkServicesRoot`). Politique refusée : `/srv/workspace`. **Coût** : une machine migrée avant FIX-REVUE-RACINE avec un `-root-dir` autre que le défaut est refusée à son prochain `grant` ; la racine se corrige à la main dans `policy.toml` |
| Sans politique | **Ni dossier** : droits, ancres et clé du serveur d'`identity.json` (source `identity`), une machine d'avant la politique. Dossier présent sans fichier : `observe` seul, aucune clé, aucune ancre (source `refused`, « the agent policy is missing from its directory »). Le dossier seul décide (R-A3-16), jamais une marque dans `identity.json`, que l'agent peut réécrire |
| Politique refusée | Illisible, pas à root, inscriptible par le groupe ou les autres, un lien, ou un dossier au-dessus mal gardé (`checkChain`, comme l'état de l'agent) : **`observe` seul** (source `refused`), ni les droits d'avant ni ceux d'`identity.json` (R-A3-6). Un état d'agent mal gardé laisse aussi `observe` seul, quelle que soit la source |
| Raison du refus | L'agent la range dans un ensemble fermé (`agentpolicy.RefusedReasons`) : `owner` (le fichier ou un dossier du chemin n'est pas à root), `mode` (il s'écrit par un autre compte), `unknown_key` (une clé que l'agent ne lit pas), `missing` (dossier sans fichier), `unreadable` (le reste). Le détail nomme le chemin ou la clé, borné à 128 octets et nettoyé (`untrusted`) par l'agent puis par le serveur ; affiché en texte brut. Commande de correction (`Refusal.FixLine`) pour `owner` et `mode` sur le fichier ou le dossier de la politique seulement (`sudo chown root …`, `sudo chmod 640 …` / `755`) ; jamais pour un autre chemin, qui viendrait de la machine |
| Le rapport | En-têtes `Kagu-Agent-Policy-Source` (`policy`, `identity`, `refused`) et `Kagu-Agent-Policy-Digest` (SHA-256 du fichier en hexadécimal, ce que `sha256sum` affiche) à chaque ouverture du flux, et `Kagu-Agent-Policy-Refusal` (`raison` ou `raison:détail`) sous la source `refused` ; colonnes `agents.policy_source`, `agents.policy_digest` (migration `051`), `agents.policy_refusal`, `agents.policy_refusal_detail` (migration `059`) ; `policy_source`, `policy_digest` et `policy_refusal` (`reason`, `detail`, `fix_line` ; null hors refus et chez un agent d'avant) dans l'agent de `GET /api/machines…`. Fiche, onglet Droits (T03-08) : « Politique » et son empreinte entière (à comparer à `agent rights`) ; une politique refusée lit « Refusée » dans le jeu posé (`rights.set` = `refused`), avec la raison (`rights.refusal_*`) et la commande quand elle existe (E03-08), la note rouge générale pour un agent qui ne dit pas la raison ; `agent rights` dit la même raison, par les mêmes clés ; en source `identity`, la note « Droits non protégés » (`rights.unprotected`) et la ligne `sudo kagu agent policy migrate` à copier (`migrate_line`, rendue par le serveur, vide hors source `identity`). Les échéances : en-tête `Kagu-Agent-Rights-Until` (`terminal.host=1764003720,…`, secondes Unix, `agentpolicy.FormatRightsUntil`), colonne `agents.rights_until` (migration `053`, JSON nom → heure, NULL sans échéance), `until` sur chaque droit rapporté de `GET /api/machines…` (null sans échéance) |
| Le pré-jugement | Le serveur n'envoie pas un ordre dont le droit échoit avant sa fin (`not_after`, 2 min) : `agentpolicy.Fit` à `action.OrderEnd`, sur l'échéance rapportée, le même juge que l'écran ; refus `right_missing` avec sa ligne. L'agent juge de nouveau à la réception |

**Les commandes**, toutes en root (`RequireTrustRoot`, comme `agent trust`) :

| Commande | Ce qu'elle fait |
| --- | --- |
| `kagu agent rights` | La source, l'empreinte, ou la raison du refus, puis un droit par ligne ; en source `identity`, la ligne `policy migrate` |
| `kagu agent grant <droit>[=valeur]… [--for <durée>\|permanent]` | Pose des droits ; une valeur remplace celle du droit déjà posé, le terme son échéance (`--for` où qu'il soit sur la ligne). `grant terminal.host` imprime, avant la question, `rights.host_terminal_risk` (« au premier terminal ouvert, l'agent devient l'égal de root », R-A3-12) et, posé sous `root`, la ligne d'un autre compte (`terminal.host=<compte>`, N-M6) |
| `kagu agent grant --set observe\|manage\|root` | Remplace les droits des jeux par ceux du jeu (`Document.GrantSet`, R-A3-7), sans échéance, « Gérer en root » compris ; garde ancres, clé du serveur et droits hors jeu avec leur échéance (`observe.env`, `backup.receive` et `restic.database` de la machine Kagu, `restic.target`, `restic.verify`, `restic.browse`). `files.write` prend la racine des services de la politique ; `proxmox.*` et `backup.produce` seulement sur un hôte Proxmox (`role.Detect`), retirés ailleurs. Sans `--for`, sans autre droit sur la ligne |
| `kagu agent grant --pending` | Pose les droits que l'agent a lui-même refusés ces dernières 24 h (« Les droits en attente » ci-dessous). Chacun se dit en clair : nom et valeur, ce qu'il permet (le libellé `machine.capability_*` de l'écran), l'échéance que `grant` lui donne sans `--for`, le dernier refus ; puis le plan habituel de `grant`. La réponse se lit **sur `/dev/tty` seulement**, jamais sur l'entrée standard (`echo o \| sudo … grant --pending` ne pose rien), défaut N ; sans terminal, refus (`agent.pending_needs_tty`, qui ne propose pas `-yes`) ; `-yes`, `--for`, `--set` ou un droit sur la ligne sont refusés. Accord : `agent.GrantPending` → `GrantRights`, le chemin de `grant`, même verrou, même trace (`policy grant +[…]`). Liste vide : « Aucun droit en attente. », code 0 |
| `kagu agent revoke <droit>…` | Retire des droits (`observe` ne se retire pas) |
| `kagu agent policy migrate` | Sur une machine d'avant la politique : recopie à l'identique droits, ancres et clé du serveur d'`identity.json` dans la politique, puis les efface d'`identity.json` (qui reste au compte de l'agent, `0600`) ; crée le dossier. La question vient avant la création du dossier : un refus ne change rien. Relancée, elle ne change rien, et efface ce qu'`identity.json` garderait d'une migration interrompue |

`grant` et `revoke` relisent la politique **sous son verrou** (`flock` sur
`policy.toml.lock`, à root), disent chaque droit posé (`+`) et retiré (`-`),
chaque échéance posée ou retirée,
demandent `[o/N]` sur `/dev/tty` (R-A3-15 ; `-yes` ne vaut que sans terminal,
« La question `[o/N]` » ci-dessous), puis écrivent d'un coup (temporaire puis renommage,
`fsx.WriteAtomicOwned`) et tracent le changement au journal du système
(`authpriv`, empreinte comprise). Deux gestes en même temps se suivent
(R-A3-3). `policy migrate` montre tout ce qu'il recopie, chaque droit en `+` :
un droit que le compte de l'agent aurait glissé dans son identité se voit
avant d'être écrit. Dans un dossier présent sans fichier, le premier `grant`
(ou `trust`) part d'`observe` seul : rien d'`identity.json` n'y entre. Refus
sans rien écrire : un compte qui n'est pas root, une machine sans dossier de
politique (la ligne `policy migrate` est donnée), une politique illisible ou
mal gardée (root la corrige ou l'efface), un agent dont le binaire ne lit pas encore la politique
(`identity.json` sans `policy_format`, que l'agent écrit à son démarrage ; un
binaire plus ancien le perd en réécrivant son identité).

**La question `[o/N]`** (R-DROIT-8, R-A3-15, décisions de Lucas du
25/11/2026). Toute commande qui change les droits ou la confiance de l'agent
(`grant`, `grant --set`, `grant --pending`, `revoke`, `policy migrate`,
`trust`) imprime ce qu'elle change, puis demande `[o/N]` au clavier, N par
défaut. Un seul endroit : `confirmChange` (`cmd/kagu/confirm.go`), que
`grant`, `revoke`, `--set`, `policy migrate` et `trust` appellent. Il ouvre
**d'abord** le terminal de contrôle (`/dev/tty`), et ne regarde `-yes`
qu'ensuite :

| Terminal | `-yes` | Ce qui se passe |
| --- | --- | --- |
| Oui | non | Le changement, `[o/N]` ; seul « o » (ou « oui », « y », « yes ») écrit |
| Oui | oui | `agent.confirm_yes_ignored` (« --yes ne vaut que sans terminal : la question est posée. »), le changement, `[o/N]` : `-yes` est ignoré |
| Non | non | Le changement, puis refus `agent.confirm_needs_tty`, rien d'écrit |
| Non | oui | Le changement, écrit sans question (script, cloud-init) |

`echo o | sudo …` ne répond pas : la réponse ne se lit jamais sur l'entrée
standard. `grant --pending` refuse `-yes` dans tous les cas
(`agent.pending_no_yes`) et pose sa question par `askOnTerminal`. Aucune ligne
servie ne porte `-yes` : `agentpolicy.AgentLine` rend une ligne vide pour
`-yes`, `--yes` et `--yes=…`, comme pour « ; » et « | ».

| Coût | Ce que ça rapporte |
| --- | --- |
| Un script lancé dans un terminal (`ssh -t`, `sudo` interactif) avec `-yes` s'arrête sur la question | Une ligne collée depuis un écran pris ne pose rien sans « o » tapé, même si elle porte `-yes` |

**Demander un droit à la machine** (R-DROIT-8, ARB-1, genre `right.request`).
Sur un serveur sain, le serveur juge le droit d'un ordre d'avance (il sait les
droits que l'agent rapporte) et ne fait rien partir : l'agent ne refuserait
jamais, la liste resterait vide. Le geste « Demander ce droit à la machine »
(verbe `right.request`, niveau 3, interface seulement, refusé à tout jeton)
envoie l'ordre signé `right.request`, paramètres `{right, value?}` :

| Étape | Où | Quoi |
| --- | --- | --- |
| 1 | Écran | `LockedAction` (un geste grisé) et l'onglet Droits (`groups[].request_right`) : `POST /api/machines/{id}/actions/request-right` |
| 2 | Serveur | `action.RequestRight` juge le droit par `agentpolicy.CheckRequested` : un nom d'`agentpolicy`, une valeur seulement de la liste fermée des producteurs (`machine.capability_unknown`, `machine.capability_producer`, 422 sinon) ; puis `Send`. Le registre déclare ce genre `JudgedByTheAgentAlone` : `send` ne le juge pas d'avance. Tous les autres genres gardent le jugement d'avance (R-DROIT-4) |
| 3 | Agent | Le droit du genre est `params.right`, calculé sur l'ordre décodé (`DefineRightOf`, `Order.Right`) : le juge décode ce genre **avant** le droit. Sans le droit : refus `right_missing:<droit>`, noté par `notePendingRight` ; tenu sans la valeur demandée : même refus, par l'exécuteur `requestRight`. Tenu : réussi à vide |
| 4 | Historique | Le run « Droit demandé », refusé, raison « L'agent n'a pas le droit … », et la ligne constante |

Un agent qui n'annonce pas `right.request@1` reçoit « agent à mettre à jour »
(`action.agent_outdated`, T04-16) : rien ne part.

| Coût | Ce que ça rapporte |
| --- | --- |
| Un genre que le serveur envoie sans le droit : un run refusé de plus dans l'historique à chaque clic | La liste de `grant --pending` se remplit sur un serveur sain ; aucun autre genre ne part sans le droit, et l'agent n'exécute rien pour celui-ci |

**Les droits en attente** (R-A3-15, `internal/edge/agent/pending.go`).
La liste **ne se remplit que** par un **ordre signé reçu sans le droit** : sur
un serveur sain, c'est `right.request` (ci-dessus), les autres genres étant
refusés d'avance ; ou par une sonde du réseau local sans `probe.lan`, plus bas.
La liste peut porter **tout droit que la politique connaît** (`agentpolicy.Names()`), les quatre droits de la politique seule compris ; jamais un nom hors de cette liste.
Une seule question, `agentpolicy.IsKnown`, le juge au serveur
(`CheckRequested`), à la note de l'agent (`RightOfReason`) et à la lecture de
root (`ReadPendingRightsAsRoot`) (ARB-3). Un droit noté sans valeur s'imprime
avec celle que `grant` lui pose (`terminal.host=root`, `network.private=1`).
L'en-tête de `grant --pending` dit
« Droits que {product} a demandés et que l'agent a refusés », puis, sur la
ligne suivante, l'avertissement ci-dessous. Un droit posé en
sort à la **prochaine relecture de la politique dans un agent déjà lancé**
(`reloadPolicy`, `previous != nil`), pas au redémarrage qui suit `grant`.

**Une ligne de droits venue de Kagu est une seule commande « sudo kagu agent … », sans « ; », « | », « && » ni « --yes » : sinon, ne la collez pas.**
Un serveur pris sert aussi l'écran et peut en retirer l'avertissement : la
doc d'installation le porte aussi (« Coller une ligne de Kagu en root »), et
elle vient du dépôt et de la version signée, pas du serveur. Une seule clé
d'écran, `rights.paste_only_pending`, le dit sous chaque commande de l'agent
à coller, et sous elles seules (`RootCommand` : `grant --pending`, `grant
--set`, `revoke`, `policy migrate`, `trust` ; ARB-4), et dans la sortie de
`grant --pending`. `composition.test.ts` tient la liste fermée de ce que
`RootCommand` reçoit ; `agentpolicy.AgentLine` refuse tout enchaînement et
`-yes`. Les autres lignes passent sans cet avertissement : la ligne d'ajout
par `CommandLine`, dont le seul « Copier » prend la commande puis le jeton ;
le ré-enrôlement, `chmod`/`chown` d'une politique refusée et `setup --domain`
par `TokenBox` ; la ligne d'ajout porte sa note (`machine.join_line_check`) et
sa forme attendue est dans la doc d'installation (`TestR_B1_12_DocsCarryTheJoinLineForm`). Chaque commande imprime ce
qu'elle change et demande `[o/N]` au clavier, N par défaut : Entrée seule ou
un pipe ne changent rien.

L'agent note dans `pending-rights.json` (son état, `0600`, écrit d'un coup)
chaque droit qu'il refuse `right_missing` : au jugement d'un ordre (le juge,
puis les exécuteurs : `backup.produce`, `restic.docker`, `restic.target`…),
au relais restic sans `restic.target`, et à chaque essai d'une sonde vers le
réseau local sans `probe.lan` (motif `lan`, essai E03-09). **Coût** : une
sonde suspendue réécrit le fichier à chaque essai (une écriture par
intervalle, 30 s au plus serré) ; c'est ce qui garde son entrée vivante tant
que le droit manque. Seul un ordre dont la signature est
vérifiée arrive au jugement du droit : un ordre forgé, pour un autre agent,
rejoué ou périmé n'écrit rien. La valeur ne se note que si elle se lit hors du
serveur : un producteur de la liste fermée (`backup.produce=proxmox-vzdump`) ;
un chemin jamais (`backup.receive`, `restic.target` : root choisit la valeur,
la commande le dit). Une entrée vaut 24 h après le dernier refus de son droit ;
32 au plus (`maxPendingRights` : le registre compte une vingtaine de droits),
le plus ancien refus tombe au-delà. Un droit déjà posé n'y entre pas et en sort
à la relecture de la politique qui le porte. Root ne lit qu'un droit de `Names()`,
d'une valeur bien formée : le fichier est au compte de l'agent.

| Coût | Ce que ça rapporte |
| --- | --- |
| Deux gestes de plus à la console (lire la liste, taper « o ») ; un droit à chemin se tape à la main | Aucune ligne venue du serveur ne s'exécute en root : la commande collée est toujours la même, et ne pose que ce que l'agent a lui-même refusé |

La ligne d'un droit manquant est constante (R-DROIT-8, FIX-E0307) :
`agentpolicy.PendingLine`, dans le refus d'un ordre (`fix.command`), le groupe
pas permis de l'onglet Droits et `/api/session` (`pending_line`). Elle ne nomme
aucun droit : un serveur pris, qui sert l'écran, pourrait y enchaîner une
commande. `LockedAction` la montre là où l'écran disait « Ré-enrôler avec ce
droit ». Elle vise `/usr/local/bin/kagu`
(`brand.Command`), jamais `bin/current`, que le compte de l'agent peut
remplacer (R-DROIT-10).

**Ce que `grant` et `revoke` font aussi sur le système** (R-A3-8, T03-06,
`internal/edge/agent/prerequisites.go`). Le plan se refait **à chaque
`grant` et `revoke`, même quand les droits ne changent pas** (E03-10 : Docker
installé après « Gérer », un drop-in effacé ; `trust` et `policy migrate` n'en
font pas). Il se lit avant la question et se dit sous « Ce que la commande
fait aussi sur le système », puis se pose après l'écriture de la politique,
dans l'ordre, par l'interface `System` (`HostSystem` sur la machine). Droits
inchangés et plan à poser : « La politique ne change pas. », le plan, la même
question `[o/N]` ; la politique n'est pas réécrite ni tracée, seul le plan se
pose. Rien à poser : « Rien ne change », sans question, et « Docker manque »
redit s'il manque ; jamais un prérequis dit posé quand il ne l'est pas :

| Pas | Quand | Comment |
| --- | --- | --- |
| Groupe `docker` | Un droit d'après le demande (`docker.deploy`, `docker.update`, `restic.docker`, `terminal.container`, `service.free` : `knownRight.dockerGroup`) et le compte n'y est pas | `usermod -aG docker <compte>`. Sans groupe `docker` sur la machine : dit (« Docker manque »), le reste posé. Retiré (`gpasswd -d`) quand un droit d'avant le demandait et qu'aucun d'après ne le demande. Rien pour un agent en root |
| Dossiers | Ceux des droits posés : la racine des services (`docker.*`, `0755`), `backup.receive` et `restic.target` (`0700`), `files.write` (`0755`) — `machine.RightFolders`, la même liste que la page du jeton | Au compte qui possède l'état de l'agent. Root crée par `MakeFolder` : les parents s'ouvrent depuis `/`, **composant par composant**, chacun relatif au descripteur du précédent, en `O_NOFOLLOW\|O_DIRECTORY` (un lien est refusé), ceux qui manquent créés à root en `0755` (`openTrustedDir`) ; chaque parent ouvert, `/` compris, est jugé sur son descripteur (`fstat`) : **à root et sans écriture pour le groupe ni pour les autres** (`mode & 0o022 == 0`), sinon refus avec le chemin et la raison (`/tmp`, un `0775` : le compte de l'agent y poserait un lien). Le dossier se crée et s'ouvre sous le dernier parent, sans suivre de lien, puis se donne par son descripteur (`Fchown`, `Fchmod`). **Un dossier qui existait déjà ne se donne que s'il est déjà au compte** : à root ou à un autre compte (`/etc`), il est refusé, mode et propriétaire inchangés (`ErrFolderOwnedByOther`, propriété lue par `fstat` sur le descripteur, aucune liste de chemins) ; root le change lui-même s'il le veut. Les dossiers de `setup` et `join` (`ensureFolder`) passent par la même règle. Le drop-in passe par le même parcours, son dossier compris. Un dossier sous l'état ou sous un autre dossier du compte se fait sous le compte (`runuser … install -d`). Un retrait ne les efface pas : ce sont des données |
| Drop-in | Quand son contenu change | `droits.conf` (`machine.RightsDropInFile`), écrit en entier : `ReadWritePaths=-<dossier> …`, chaque dossier des droits d'après (le `-` : un dossier effacé n'empêche pas l'unité de démarrer, l'agent le dit `path_denied`). Retiré quand plus rien ne s'écrit ailleurs. Les autres drop-ins (`root.conf`, un autre posé à la main) sont dits, jamais touchés : systemd additionne leurs `ReadWritePaths`. L'ancien `produce.conf` n'en est pas : la ligne « ancienne règle sudo retirée » le retire |
| Ancienne règle sudo retirée | `/etc/sudoers.d/kagu-agent`, `/usr/local/sbin/kagu-vzdump` ou le drop-in `produce.conf` (la préparation de `backup.produce` d'avant la porte vzdump) est là, quels que soient les droits | Retirés dans cet ordre (`machine.LegacyProducePreparation`), puis la relance : l'agent retrouve `NoNewPrivileges=true` |
| Porte vzdump posée | `backup.produce=proxmox-vzdump` accordé, `/usr/bin/vzdump` présent, et les deux unités de la porte absentes ou différentes | `kagu-vzdump.socket` (groupe du compte de l'agent) et `kagu-vzdump@.service` écrites, puis `systemctl daemon-reload`, `enable` et `restart` de la socket (« `backup.produce=proxmox-vzdump` : la porte vzdump »). Sans relance de l'agent : il joint la porte par sa socket |
| Porte vzdump retirée | Le droit n'y est plus, ou `vzdump` manque, et une des deux unités est là | `systemctl disable --now kagu-vzdump.socket`, les deux unités ôtées, `daemon-reload`. Sans relance de l'agent |
| Jeton Proxmox à poser | Hôte Proxmox VE, un droit `proxmox.*` d'après (`knownRight.proxmoxToken`), et pas de `proxmox.json` dans l'état | Dit la commande `sudo kagu agent proxmox-token` (`machine.ProxmoxTokenLine`) ; rien n'est posé |
| Jeton Proxmox retiré | Plus aucun droit `proxmox.*`, et le jeton, le compte `kagu-agent@pve`, le rôle `KaguAgent` (lus par `pveum … list`, sur un hôte Proxmox VE) ou `proxmox.json` sont là | `pveum user token remove`, `pveum user delete`, `pveum role delete`, pour ce qui existe, puis le fichier ôté de l'état. Sans relance de l'agent : il relit le fichier à chaque ordre |
| Relance | Un groupe ou un drop-in a changé, ou l'ancienne règle sudo a été retirée | `systemctl daemon-reload`, puis `systemctl try-restart kagu-agent.service` (rien si l'agent ne tourne pas) ; une montée de service coupée reprend au démarrage (`resumeUpdates`) |
| Porte root | Un droit posé passe par elle (`terminal.host`, `network.private`) | Dit « porte root : étape 14 » ; rien n'est posé. Jamais `NoNewPrivileges=false`, ni `sudoers` ni `produce.conf` (QA-14). `backup.produce` n'en est plus : il a la porte vzdump |

Un pas qui échoue arrête la suite (pas de relance sur un système à moitié
prêt) : la politique reste écrite, ce qui est posé se dit avec `✓`, et la
commande sort en erreur avec ce qui reste (`agent.prerequisites_failed`,
`agent.prerequisites_failed_same` quand elle ne changeait pas).
Avant la question, `grant` dit aussi « vaut root » une fois, sous « Gérer »,
dès qu'un droit du groupe `docker` est posé (`rights.manage_risk`, R-A3-12),
et, sur la machine du serveur (`/etc/kagu/config.toml` présent), quand
elle passe en « Gérer en root » (`agentpolicy.CoversSet`) : « qui entre dans
l'interface devient root sur cette machine » (`agent.policy_root_on_server`,
R-DROIT-5). L'agent rapporte s'il vaut root (euid 0, groupe `docker` dans ses
groupes, ou `terminal.host` posé ; la porte s'y ajoutera) : en-tête
`Kagu-Agent-Root-Equivalent` (`true`/`false`), colonne
`agents.root_equivalent` (migration `054`, `0` pour un agent d'avant),
`machine.Agent.RootEquivalent` ; l'onglet Droits le montre (`root_equivalent`).

Ce que ça coûte : une machine d'avant la politique demande un geste de root
(`policy migrate`) avant tout `grant` ou `trust` ; l'enrôlement écrit encore
la clé du serveur dans `identity.json`, une machine neuve passe donc aussi par
`policy migrate` (`setup` et `join`, qui créeront le dossier et la première
clé, viennent avec B1). Une politique écrite par T03-03 (sans
`[[server_key]]`) n'accepte aucune clé : chaque ordre est refusé
(`server_key_missing`) jusqu'à `trust set server-key`. Un agent dans le groupe
`docker` est root, il peut réécrire la politique par un conteneur ; elle borne ce que le **serveur** peut
demander, pas un agent compromis. Le lanceur relaie `SIGHUP` seulement s'il
est de cette version : un lanceur posé avant en meurt, et systemd relance
l'agent (le lanceur est une copie que root pose, jamais mise à jour par
l'agent).

Ce que coûte la durée : un ordre est jugé à l'heure exacte, mais le serveur
voit le droit tomber jusqu'à 15 s plus tard (la relecture), et il pré-juge
avec ce que l'agent a rapporté. Après un redémarrage, l'horloge monotone ne
se compare plus : une horloge avancée avant la pose puis remise à l'heure
après un redémarrage fait tomber le droit trop tôt, jamais trop tard.

### Les ancres de confiance locales

Lot 1 de l'étude « compromission du serveur » (validé par Lucas le 4 novembre
2026). Le serveur signe les ordres : s'il est compromis, il signe ce qu'il
veut. Un droit dit **ce que** l'agent sait faire ; une **ancre** dit **sur
quoi** il le fait. C'est une valeur que seul l'administrateur de la machine
pose, que l'agent lit dans sa politique (`[anchors]`, « La politique de
l'agent » ; dans `identity.json` sur une machine d'avant la politique),
rapporte au serveur, et qu'**aucun ordre ne peut écrire**.

| Type | Ce qu'il borne | Valeurs | Drapeau du premier lancement | Droit utile |
| --- | --- | --- | --- | --- |
| `backup.recipient` | le destinataire age pour lequel `backup.produce` chiffre (`recipient`) | 1 à 2 clés `age1…` | `-backup-recipient` | `backup.produce` |
| `backup.guest` | la VM ou le conteneur que `proxmox-vzdump` copie : `target` de `backup.produce`, `vmid` de `restic.backup` en portée `vm` (la portée `service` n'est pas bornée) | 1 à 32 identifiants, sans zéro en tête | `-backup-guest` | `backup.produce` |
| `restic.target-cert` | le certificat de la cible que `restic.provision` accepte (`certificate`) | 1 à 4 empreintes SHA-256 du certificat (64 hexadécimaux minuscules) | `-restic-target-cert` | `restic.produce` |

- **Un registre, pas des `if`.** `internal/fact/anchor` déclare chaque type une
  fois : nom, drapeau, droit utile, nombre de valeurs, forme d'une valeur,
  clés de refus. Ce qu'un type borne se déclare avec le genre d'ordre, au
  registre des genres (`agentwire.Spec.Anchors`) : une fonction tire la valeur
  des paramètres **décodés** (l'empreinte du certificat pour
  `restic.provision`). Le juge des ordres de l'agent juge ces valeurs
  (`anchor.Judge`) ; le serveur, la ligne d'installation, les
  drapeaux et la commande locale le lisent aussi. Un test échoue dès qu'un
  type est ajouté ou retiré sans mise à jour de sa liste attendue. Le lot 2
  (clés d'opérateur, co-signature) ajoutera un type au même registre, avec la
  même commande.
- **Refus par défaut.** Sans ancre posée, l'ordre borné est refusé ; une
  valeur hors des ancres aussi ; des ancres illisibles aussi. Le juge de
  l'agent le dit après le droit et avant d'écrire le rang :
  `anchor_missing:<type>`, `anchor_outside:<type>`, `anchor_unreadable:<type>`.
  Les autres ordres (observer, Docker, `agent.update`…) n'en dépendent pas.
- **Poser une ancre.** Au premier lancement, un drapeau par type, à côté de
  `-rights` (valeurs séparées par des virgules) : une valeur mal écrite refuse
  l'agent avant l'enrôlement (code 2, `agent.anchor_invalid`), le jeton n'est
  pas consommé ; un agent déjà enrôlé les ignore. Ensuite, une seule voie :
  `sudo kagu agent trust list | add <type> <valeur> | remove <type> <valeur>`
  (et la clé du serveur, « La rotation de la clé du serveur »),
  **en root**, depuis `/usr/local/bin/kagu` (un autre compte : refus, rien n'est écrit). `add` et `remove`
  **disent ce qu'ils changent** (type, valeur, empreinte courte d'un certificat)
  puis demandent `[o/N]` sur `/dev/tty` ; `-yes` ne vaut que sans terminal,
  sinon refus sans rien écrire (R-A3-15, « La question `[o/N]` »). Elle écrit la politique comme `grant` :
  sous le verrou `policy.toml.lock`, d'un seul coup, et **écrit le
  changement au journal du système** (`syslog`, facilité `authpriv`, lu par
  journald). Un journal injoignable n'annule pas le changement : la commande
  le dit.
- **Pas de redémarrage.** L'agent relit ses ancres **avant chaque ordre**. Ses
  propres écritures d'`identity.json` (le rang) gardent du disque les ancres,
  les droits et la clé du serveur (`saveKeepingRootFields`) : après
  `policy migrate`, il ne les y réécrit jamais. Au signal suivant (30 s), s'il voit un écart avec ce qu'il a
  rapporté, il rouvre le flux pour le redire.
- **Rapportées au serveur** : en-tête `Kagu-Agent-Anchors`
  (`backup.recipient=age1…,backup.guest=101:102,restic.target-cert=!` ; `!` : le
  fichier porte des valeurs illisibles ; `none` : rien de posé), à chaque
  ouverture du flux, gardé dans `agents.anchors` (migration 036 : **NULL** tant
  que l'agent n'a rien dit). Un texte illisible est ignoré en entier. Un
  champ de plus, optionnel : il ne change pas le protocole.
- **Le serveur n'envoie pas un ordre qu'il sait refusé** (`action.send`, comme
  pour les droits) : `409 anchor.<type>_{missing,outside,unreadable}`, avec la
  commande exacte à lancer sur la machine dans le corps (`fix.command`). Un agent
  qui n'a rien dit de ses ancres (v0.6.0 et avant) ne les applique pas : le
  serveur ne juge rien pour lui. Un run refusé par l'agent porte la même
  commande (`fix`, avec sa machine).
- **Ce que l'écran montre.** La ligne d'installation et la fenêtre
  « Ré-enrôler » demandent les ancres des droits cochés (la clé du trousseau est
  proposée ; sur une machine d'avant la politique, un ré-enrôlement efface le
  fichier, les ancres posées se redonnent ; passée à la politique, elles y
  restent et les drapeaux sont ignorés)
  et la ligne porte les drapeaux. La fiche, onglet Agent, montre chaque type
  dans l'un de ses trois états (**posées**, **aucune posée**, **illisibles**),
  ou dit que l'agent n'est pas à jour. Le bloc « À faire » signale un droit coché
  dont l'ancre manque. Partout où une raison `anchor_*` s'affiche, la commande à coller en
  root l'accompagne (`AnchorFix`, que `LockedAction` compose), lue dans le même
  champ `fix` qu'un droit (`command`, `exact`) : le refus d'une requête, un
  ordre refusé de la fiche, la carte d'une source de la page Sauvegardes, dont
  la dernière passe du plan est refusée (la VM de la source et la clé du
  trousseau, refaites en paramètres de l'ordre). Le serveur la
  calcule (`anchor.FixFor`) : « add <type> <valeur> » quand il connaît la valeur,
  sinon « trust list » et un lien vers la fiche, onglet Agent. Les textes disent
  « ordre refusé » sans dire par qui : l'agent le refuse, ou le serveur, qui le
  sait, ne l'envoie pas.
- **Le journal local de l'agent** (journald) reçoit, pour chaque ordre reçu,
  refusé ou fini : `run_id`, `kind`, `seq`, `body_sha256` (le corps tel que
  signé), `signing_key` (l'empreinte de la clé qui a signé ; absente si la
  signature est fausse) et les paramètres **non secrets**, d'après une liste
  blanche de champs déclarée avec chaque genre (`agentwire.Spec.Journal` ; un
  test vérifie que chaque champ est un champ du type). Les valeurs sont celles
  de l'ordre décodé par le juge (`agentwire.Order.JournalValues`), jamais les
  octets reçus : un ordre refusé `bad_order` n'a que ses empreintes. Jamais le
  secret de l'ordre ni un champ hors de la liste : ni mot de passe, ni clé
  privée, ni `.env`, ni certificat.

Ce qui protège de quoi, si le serveur est compromis :

| Geste du serveur compromis | Protégé ? | Par quoi |
| --- | --- | --- |
| Copier une VM qu'on ne lui a pas confiée (Vaultwarden…) par `backup.produce` ou `restic.backup` | oui | `backup.guest` |
| La faire chiffrer pour sa propre clé | oui | `backup.recipient` |
| Rediriger une source restic vers une cible à lui (`restic.provision`) | oui | `restic.target-cert` |
| Se donner une ancre par un ordre | oui | aucun genre ne les écrit (test sur tous les genres, test statique des écritures) |
| Effacer ou fausser ses traces côté agent | partiellement | le journal local de l'agent garde ce qui a été signé |
| La même chose avec un accès **root** à la machine de l'agent | non | root écrit la politique : les ancres bornent le serveur, pas la machine |
| Lire une sauvegarde restic qui passe par son **relais** | non | le serveur détient les mots de passe des dépôts : lot 2 |

Coûts, dits franchement :

- Chaque VM à sauvegarder, chaque clé de trousseau changée, chaque cible dont le
  certificat est renouvelé demande **un geste de root sur la machine** avant que
  l'ordre passe. C'est le but ; ce n'est pas gratuit.
- Un agent v0.6.0 **n'est pas protégé** : il ne les applique pas. La fiche le dit.
- Aucune ancre n'est posée tant que l'administrateur ne l'a pas fait : une
  installation qui cochait `backup.produce` voit ses sauvegardes de VM refusées
  jusqu'à la pose, avec la commande à copier.
- Une politique (ou, avant elle, un fichier d'identité) modifiée à la main
  avec des valeurs fausses ferme l'ordre concerné : état « illisibles », corrigé par `agent trust remove`.

### Supprimer une machine

`DELETE /api/machines/{id}`, bouton **Supprimer la machine** de la fiche (un seul
geste, c'est le verbe `machine.delete`, à confirmation ; une infobulle dit en une phrase qu'un agent IA peut aussi le faire, il n'y a plus de puce).
Corps `{keep_history}` ; vide, `keep_history` vaut faux. La fenêtre
(`DeleteMachineDialog`) propose **Garder l'historique**, coché d'avance, parce
que c'est ce qui se défait.

| | Garder l'historique | Sans historique |
| --- | --- | --- |
| Effet | La machine est **archivée** : `agents.revoked_at` posé sur l'agent actif, son flux coupé (`session_closed`), les jetons de ré-enrôlement en attente annulés, dans la même transaction | La machine est effacée, avec ses agents, ses mesures, ses conteneurs et ses clés SSH ; ses alertes restent, détachées |
| Reste | La machine, son historique, ses services déclarés, ses sondes et tâches ; la fiche montre l'agent révoqué et sa date | Rien de ce qui la nommait : le plan dit ce qui part |
| Ce qui la retient | Rien : l'archive n'efface rien | Services, sondes, tâches, composants de page publique, plans de sauvegarde : `409` avec le plan (`GET …/delete-plan`) |
| Confirmation | Un clic | Le nom de la machine, tapé tel quel |
| Retour arrière | **Ré-enrôler** : même id, même historique, nouvel agent, nouvelle clé ; l'ancien reste révoqué | Aucun |
| Audit | `agent.revoke` | `machine.delete` |

Une machine archivée reste **dans la liste**, avec la pastille « Archivée »
(neutre, ni en ligne ni hors ligne) ; elle ne compte plus dans « N machines, M
en ligne », ni dans le compteur du menu, et n'est jamais déclarée **perdue** :
sans agent actif il n'y a rien à perdre, et son alerte « perdue » ouverte se
résout à l'archivage. Sur la fiche d'une machine archivée, la fenêtre ne propose
plus que l'issue définitive. La machine Kagu s'archive et se supprime comme
les autres.

**L'état de présence est jugé une fois, côté serveur** (`machine.Status.PresenceState`)
et rendu par `GET /api/machines` et la carte du réseau (`presence`) ; l'écran le
lit sans le recalculer.

| `presence` | Quand | Pastille | Ton |
|---|---|---|---|
| `online` | agent actif, flux ouvert | En ligne | ok |
| `offline` | agent actif, flux fermé : attendue et absente | Hors ligne | danger |
| `unexpected` | aucun agent enrôlé : personne ne l'attend | Sans agent | neutre |
| `archived` | agent révoqué, quel que soit le flux | Archivée | neutre |

Seule `offline` ouvre une ligne « hors ligne » dans la liste à traiter et compte
parmi les machines qui manquent. La table de parité est
`internal/fact/machine/testdata/presence_parity.json`, jouée côté Go
(`TestR_ARB19_N8_PresenceParity`) et côté écran (`machines.test.ts`). `online`
(le flux ouvert) reste rendu : c'est un fait, pas un état.

Refus : `409 machine.no_agent` pour une archive déjà archivée, `404` pour une
machine inconnue, `400` pour un champ inconnu. **La route
`POST /api/machines/{id}/actions/revoke` n'existe plus** : « Révoquer l'agent »
et « Retirer » étaient deux boutons pour deux issues d'un même geste.

Ce que l'agent détenait, il le détient encore (sa clé, désormais refusée ; les
`.env` des services de la machine) : après une compromission, tourner les
secrets des services de cette machine reste à faire à la main.

### La machine Kagu

Une machine comme les autres, avec un agent comme les autres : `serve`
n'observe rien de sa propre machine, ni ses mesures, ni son Docker, ni ses
sondes, ni ses images. Son identifiant reste `local`, la ligne qu'elle a
toujours eue : c'est par lui qu'elle garde son historique.

| Étape | Ce qui se passe |
| --- | --- |
| Premier démarrage | Tant que la machine Kagu n'a **jamais** eu d'agent (pas de ligne `local`, ou une ligne sans agent), `serve` émet le jeton de son agent (`OfferLocalEnrollment`) : `observe` et `probe.lan` (ses sondes visent d'abord ses propres services), nommé d'après le nom d'hôte (sans le domaine ; un nom d'hôte qui ne fait pas un nom de machine laisse `kagu`), un jeton de ré-enrôlement si la ligne existe. Le clair ne vit qu'en mémoire. Le journal dit, en `INFO` et dans la langue de l'interface, qu'un jeton attend pour cette machine et où trouver la ligne ; **jamais le jeton** |
| Première configuration | Le compte créé, l'écran montre les étapes d'installation de l'agent de cette machine (`POST /api/machines/local-enrollment` : le jeton déjà émis s'il attend encore, un neuf sinon) : préparation (le compte `kagu-agent`, son état, le binaire pris de `/usr/local/bin/kagu`, sans lien dans `/usr/local/bin`), enrôlement, unité : la même installation que les autres machines, sans l'étape du binaire. « Ouvrir l'interface » passe à la suite. Si la ligne ne s'obtient pas, l'interface s'ouvre directement |
| Ensuite | `409 machine.local_enrolled` dès que la machine a, ou a eu, un agent : un agent révoqué ne se réinstalle pas de lui-même. La ligne se redonne par la fiche › **Ré-enrôler**, ou par Ajouter une machine, jouée sur elle par la socket des agents locaux (`-server unix:/run/kagu/agent.sock` : l'empreinte la rattache à `local` ; par l'adresse publique, elle devient une machine neuve) |
| À chaque démarrage | Le jeton est émis de nouveau tant que la machine n'a jamais eu d'agent : celui d'avant, dont le clair est perdu, expire seul dans l'heure |
| Hors ligne | Sans le flux de son agent, la machine Kagu est hors ligne, comme les autres ; tant qu'elle n'a pas d'agent actif, elle n'est jamais déclarée **perdue** |
| Suppression | Comme les autres : archivée (agent coupé) ou effacée par son plan, qui emporte son agent. Au démarrage suivant, sans ligne `local`, le jeton est de nouveau offert |

#### La socket des agents locaux

`serve` écoute aussi `/run/kagu/agent.sock`, pour l'agent de la machine
Kagu (R-B1-7). Rien ne passe par le réseau ni par Traefik.

| Quoi | Comment |
| --- | --- |
| Le dossier | `/run/kagu`, `0755`, au compte du serveur, recréé à chaque démarrage par l'unité (`RuntimeDirectory=`) |
| La socket | `0660`, groupe `kagu-agent`, que l'unité donne à `serve` (`SupplementaryGroups=`) pour ce seul usage ; l'état de l'agent est en `0700`, ce groupe n'y ouvre rien. Une socket orpheline est remplacée au démarrage, celle d'un `serve` vivant jamais touchée, comme `control.sock` |
| Qui passe | Le seul pair dont l'uid est celui du compte `kagu-agent`, lu par `SO_PEERCRED` (`peercred.OnlyUID`) ; tout autre reçoit `403` sans atteindre une route. **Jamais le groupe** : `serve` le porte, et un membre du groupe qui n'est pas ce compte est refusé (R-A5-5) |
| Ce qui est servi | Les routes de l'agent (`/agent/…`), et elles seules, avec les durées du port ; `/api/…`, `/control/…`, `/ping/…`, `/statut` et l'interface y répondent `404`. Enrôlement, preuve signée, ordres signés et flux sont ceux de HTTPS : seul le transport change |
| Sans elle | Pas de compte `kagu-agent` sur la machine, ou pas de dossier (`serve` lancé hors de l'unité) : `serve` démarre sans la socket et le dit au journal (`agent socket unavailable`). L'unité, elle, ne démarre pas sans le groupe (`216/GROUP`) : le compte de l'agent se crée avant elle |

L'agent la joint par `-server unix:/run/kagu/agent.sock`. C'est le seul
chemin qui rattache un agent à `local` (R-B1-7). `kagu setup` l'installe
ainsi (ci-dessous). La ligne de la première configuration, elle, passe
encore par l'adresse publique et donne une machine neuve, pas `local` : elle
ne sert plus qu'à une installation faite à la main.

#### Le script d'installation

`install.sh` (racine du dépôt, publié avec chaque version ; fiche B1,
R-B1-14, T04-10) amène la version jusqu'à setup. Il porte `MIN_VERSION`
(écrite à la publication ; vide, le script refuse) et les deux clés de
`key.go`, la courante et la secours (un test les compare). Rien ne s'écrit
avant que le système soit reconnu, puis rien hors du verrou et d'un dossier
temporaire avant la fin des vérifications.

| Pas | Ce que fait le script |
| --- | --- |
| Système | `NAME` et `VERSION_ID` de `/etc/os-release` (comme `hostinfo.OSName`) dans `SUPPORTED_SYSTEMS`, et `/run/systemd/system` présent : le jugement de « Système reconnu » de setup et join (`supportedSystems`, `systemdRunDir`, un test compare). Sinon « système non pris en charge » et `brand.InstallDocURL`, sans rien écrire (E04-16). La place libre reste à setup |
| Verrou | `flock -n` sur `brand.SetupLockPath`, celui de `holdLock` (setup, join) : un second `install.sh`, ou un setup en cours, l'arrête avant toute écriture (E04-12). Rendu juste avant `exec` ; setup ou join le reprennent aussitôt |
| Télécharger | `SHA256SUMS` et `SHA256SUMS.minisig` depuis `$KAGU_RELEASES/v<MIN_VERSION>` (`KAGU_RELEASES` : défaut `brand.ReleaseBaseURL`) |
| Signature globale | La forme du `.minisig` (quatre lignes, préfixes, algorithme `ED`), la clé choisie par l'identifiant de la signature ; puis `minisign -V -Q` s'il est là, sinon `openssl` : Ed25519 sur le BLAKE2b-512 des sommes, puis Ed25519 sur la signature suivie du commentaire de confiance. Le même jugement que `release.VerifySums` (le test le compare) |
| Version | `file:SHA256SUMS` et `version:vX.Y.Z` lus dans le commentaire de confiance, le seul texte signé ; plus ancienne que `MIN_VERSION`, refus. Un `floor:vX.Y.Z` (facultatif, R-B2-11) mal écrit ou au-dessus de la version : refus, comme `release.VerifySums` |
| Binaires | Chaque nom de `SHA256SUMS` (`kagu-linux-<arch>`, ou exactement `catalog.tar.gz`) téléchargé, sa somme (`sha256sum` sans option : celui de BusyBox n'a pas `--strict`) comparée à la ligne signée |
| Poser | `/var/lib/kagu-setup/release/` (`0755`, fichiers `0644` : `serve` les lit sous son compte) reçoit sommes, signature, binaires et catalogue ; `/usr/local/bin/kagu` le binaire de `uname -m` ; puis `exec kagu setup --releases-url "$KAGU_RELEASES" "$@"`, sur `/dev/tty` (sous `curl \| sh`, l'entrée est le script), sur `/dev/null` sans terminal |

Tous les binaires sont téléchargés, pas seulement celui de la machine :
`Library.Import` exige chaque binaire listé, et la bibliothèque sert alors
aussi un agent d'une autre architecture (décision de Lucas, T04-10). Coût :
un binaire de plus à télécharger.

#### Le catalogue dans l'archive signée

Chaque version porte `catalog.tar.gz` : un dossier `<modèle>/` par modèle du
dossier `catalog/` du dépôt, chacun avec son `model.yml` (R-D6-4).

| Étape | Ce qui se passe |
| --- | --- |
| Construire | `make release-binaries` appelle `make release-catalog`, sans Node : archive stable (`--sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner`, `gzip -n`, `LC_ALL=C`), entrées nommées `<modèle>/…`, seuls `<modèle>/` et `<modèle>/model.yml` entrent. Sans modèle, une archive vide. Le job `rebuild` la refait et la compare octet par octet |
| Signer | `SHA256SUMS` la liste : `ParseSums` admet le nom exact `catalog.tar.gz` à côté des binaires, rien d'autre ; la signature la couvre. `release.IsBinaryName` ne l'admet pas : un agent ne reçoit jamais l'ordre de l'installer |
| Importer | `release import`, `upgrade` et `install.sh` la vérifient avec les binaires (`ReadVerified`, borne 32 Mio) : une somme fausse n'importe rien, ni binaire ni catalogue (`release.ErrCatalogDamaged`, « catalogue abîmé »). Rangée avant la signature, les sommes en dernier. Une version d'avant le catalogue ne la liste pas : elle s'importe comme avant. La route des versions ne la sert à aucune machine |
| Lire | `serve` relit la bibliothèque au démarrage et après `POST /control/admin/releases/import` (`catalog.Service.Sync`) : `release import` n'ouvre pas la base. `Library.Catalog` revérifie signature et somme à chaque lecture ; `catalog.ReadArchive` lit l'archive en mémoire (rien n'est écrit sur le disque) |
| Ranger | `catalog_models`, une ligne par `(nom, version)`, `source = 'release'`, `source_ref` = la version livrée, `digest` = SHA-256 de `model.yml`, `fragment` = `model.yml` tel qu'écrit. Une version d'un modèle ne se réécrit pas : redite avec un autre contenu, ou déjà prise par un import, elle est refusée et dite au journal. Un modèle importé y entre aussi (`source = 'import'`, voir « Les modèles importés à la main ») |

L'archive est refusée **entière** quand elle est hostile ou abîmée : une entrée
qui n'est pas un dossier `<modèle>/` ou son `model.yml`, un lien, un chemin
qui sort, un doublon, plus de 2 000 entrées, un `model.yml` de plus de 256 Kio,
plus de 64 Mio une fois lue, un flux tronqué. Un modèle que la lecture refuse
(nom différent de son dossier, ligne invalide) n'est refusé que lui : les
autres entrent, la ligne fautive est au journal (`catalog model refused`).
Une version sans catalogue laisse celui d'avant. Coût : l'archive est signée
par nous, donc une entrée hostile est un défaut de construction qui coûte le
catalogue de cette version, pas un modèle de moins ; un import fait à la main
par `release import` sur un `serve` qui tourne n'est lu qu'au prochain
démarrage ou à la prochaine montée.

#### Le catalogue en lecture : ce que ça ajoute

`GET /api/catalog` (la dernière version de chaque modèle, par nom, avec les
quatre catégories du filtre : `files`, `web`, `tools`, `security`) et
`GET /api/catalog/{name}[?machine=<id>]` (la fiche) sont des lectures de session :
**fermées aux jetons** (403, R-A4-15, R-D6-13 : textes de modèle sans la marque
`model_text` jusqu'à T11-02). **Rien n'est écrit** : `TestCatalogDetailChangesNoTable`
compare la base entière avant et après. La grille et la fiche écartent les
imports masqués (`importSetAside`) avant de prendre la plus haute version.

« Ce que ça ajoute » est calculé par `manifest.WhatItAdds`, qui demande le plan
d'`apply` du modèle déclaré sur la machine (la machine Kagu sans `?machine=`),
puis y joint ce que la machine dit :

| Ligne | D'où elle vient | Sans machine choisie |
| --- | --- | --- |
| Unités, images, dossiers `data/…`, ports publiés | La définition que le plan crée (`directory.ServiceDefinition`) | Rendues (plan sur la machine Kagu) |
| Mémoire | Demande du modèle (`needs.memory`, K/M/G binaires) contre le **plus bas libre sur 24 h**, lu dans le brut `machine_samples` (`MIN(mem_total - mem_used)`) : les étages horaire et journalier ne gardent que des moyennes. Orange au-delà de 70 % du libre, rouge au-delà du libre, « inconnue » sans échantillon de moins de 90 s ; **n'empêche jamais** | Absente |
| Disque | Libre du volume « / » du dernier échantillon frais (la somme des volumes s'il n'est pas listé). **Bloque** sous `agentwire.MinFreeDiskBytes` (2 Gio), avec la raison `disk_full` de l'agent ; sans échantillon frais, ne bloque pas (l'agent jugera) | Absent |
| Adresse | `url` si un proxy sert la machine et qu'elle a un domaine de base ; `port` (premier libre à partir de 8081, jamais 8080) sans proxy ; `none` sinon | Absente |
| Sauvegarde | `none` (« sans sauvegarde », R-SAUV-5) tant qu'aucune destination externe n'existe, `planned` ensuite | Rendue |

Coûts : le plan est calculé sur l'état d'aujourd'hui, un modèle que le plan
refuserait (nom ou port pris) garde sa fiche (200) et porte ce refus dans
`adds.refusal` ; le serveur ne sait
pas quel volume porte la racine des services de l'agent, il lit « / » ; une
`needs` qui n'est pas lisible compte comme « ne dit rien ». La ligne des
variables (tirées, à saisir ; `adds.variables`) est rendue : vide, avec
« Aucune variable à tirer ni à saisir », tant que le modèle n'a pas de
`variables:`.

#### Les modèles importés à la main

Un modèle peut aussi entrer **sans signature**, par une personne (R-D6-4). Un
modèle importé fait tourner les images qu'il nomme : le geste est de niveau 3,
fermé à tout jeton, et le modèle porte la marque « importé » (`source =
'import'`).

| Étape | Ce qui se passe |
| --- | --- |
| Geste | `sudo kagu catalog import <archive>` (root, par `POST /control/admin/catalog/import`, `{"archive": <base64>}` ; lancer la commande est la confirmation), ou le dépôt de Paramètres › Catalogue (`POST /api/catalog/import`, session seule, verbe `catalog.import`, niveau 3) |
| Confirmer | Le dépôt se fait en deux temps, sur la même route : sans `confirm_hash`, la réponse dit ce qui entrerait et ce qui est refusé, et n'écrit rien ; avec `confirm_hash` = l'empreinte (`sha256:`) de l'archive vue, les modèles sont rangés. Une autre empreinte : `422 catalog.import_not_confirmed`, rien d'écrit |
| Lire | `catalog.ReadImport` : la lecture d'une version (`ReadArchive`), et les images d'un dossier (`icon.png`, `icon.svg`, `cover`). La lecture d'une version, elle, n'en admet toujours aucune |
| Refuser | Un modèle seul : sa ligne (`model.yml`) ou sa clé ; les autres entrent. Une icône SVG, une icône de plus de 64 Kio, un aperçu de plus de 512 Kio, une image dont les octets ne sont pas ceux d'un PNG (R-D6-15). Un nom qui est celui d'un modèle officiel, quelle que soit sa version, ou celui du modèle que le binaire porte (le proxy) ; une version déjà importée avec un autre contenu. L'archive entière, si elle n'est pas lisible ou passe 16 Mio (`catalog.archive_refused`, `catalog.import_too_large`) |
| Ranger | `catalog_models`, `source = 'import'`, `source_ref` nul, `icon` et `cover` en PNG (`icon_type`, `cover_type` : `image/png`), dans une transaction qui rejuge le nom. Importer deux fois la même archive ne change rien |
| Journal | Une ligne `catalog.import` : l'empreinte de l'archive et les noms des modèles rangés, jamais leurs textes. Rien n'est écrit si aucun modèle n'entre |

Les textes d'un modèle importé (titre, résumé, `help` d'une variable) sont ceux
d'un tiers (R-D6-13) : l'écran les montre en texte brut. **Aucune route
qu'un jeton lit ne les livre aujourd'hui**, et un test le tient ; la lecture du
catalogue par jeton naît avec la marque `source: "model_text"` (T08-03,
T11-02). Coût : tant que la marque n'existe pas, le catalogue ne se lit pas par
jeton ; un SVG d'un tiers ne s'importe pas du tout, même sain, parce qu'il
serait servi depuis l'adresse de l'interface.

Un modèle officiel qui arrive dans une version **après** un modèle importé de
même nom entre toujours (R-D6-4, ARB-103, #1173) :

| Cas | Ce qui se passe |
| --- | --- |
| Import de même nom et de même version | L'officiel prend sa place (la ligne importée est effacée : la clé est le couple nom, version). Aucune table ne la référence, un test le tient |
| Autres versions importées de ce nom | Écartées, jamais effacées. Le masque a une seule définition, `importSetAside` (`internal/edge/store/catalog.go`) : un import dont le nom est celui d'un officiel. Il se dérive des lignes, sans colonne : un import n'entre jamais sous un nom officiel, donc le nom suffit |
| Journal de `serve` | Une ligne par version remplacée ou écartée, nom et version, à chaque relecture |
| « À traiter » | L'alerte `catalog_import_set_aside`, une par nom |
| Lectures | Aucune lecture ne propose encore un modèle (T08-03, T08-04). Un garde (`TestR_D6_4_NoCatalogReadOffersAnImportSetAside`) rougit à toute fonction ou constante nouvelle qui cite `catalog_models` : elle doit écarter le masque avant d'y être ajoutée |

Coût : la personne ré-importe sous un autre nom ; l'import de même version est
perdu (son contenu n'est plus en base) ; la ligne de journal se répète à chaque
relecture ; un service installé depuis l'import (T08-04, pas encore) se
comparera à l'officiel.

#### L'installation par setup

`sudo kagu setup [--domain nom] [--proxy managed|existing] [--sso https://…] [--rights observe|manage|root] [--no-docker] [--releases-url https://…]` installe la machine Kagu
(fiche B1, T04-08, T04-09, T07-11). Trois questions au plus : le domaine d'abord (Entrée : accès local) puis ce qui suit, lues sur `/dev/tty`. Le
jeu de l'agent de cette machine ; sans terminal, « Gérer ». Sous l'option
« Gérer en root », en retrait, la phrase de sens (`agent.policy_root_on_server`),
avant qu'on choisisse ; le choix vaut accord, sans `[o/N]` (R-DROIT-5). Puis, si
Docker (`/usr/bin/docker`) ou restic (`/usr/local/bin/restic`,
`/usr/bin/restic`) manque : « Docker n'est
pas installé. L'installer ? [O/n] » (« Docker et restic ne sont pas
installés. Les installer ? » si les deux manquent, la question de restic s'il
manque seul). Sous « Observer », Docker ne se pose jamais : seule la
question de restic se pose (`setup.restic_question`, défaut oui, ARB-69 §3.2) ;
son oui n'entre pas dans `setup.json` et ne vaut donc pas pour Docker, que
« Gérer » redemande ; un non, ou `--no-docker`, laisse la ligne « restic installé » en
`–` (« refusé ») et la page Sauvegardes dit « restic absent », sans alerte. Un oui vaut pour ce qui manque ; Entrée et l'absence de terminal
valent oui ; `--no-docker` vaut non (R-B1-4). La réponse est gardée dans
`setup.json` (`tools`) ; un non ne revaut pas : le setup suivant, sans
`--no-docker`, repose la question (Lucas, E04-17). `grant --set manage` ne pose pas Docker et le redit : sur une machine posée par `setup` (`setup.json` présent), il nomme `setup --rights manage` ; sur une machine arrivée par `join`, qui ne pose pas Docker, il dit d'installer Docker puis de relancer la même commande. `apt-get` en échec dit ce qui a échoué en clair, sans l'erreur brute. Docker refusé alors qu'il manque, sous « Gérer » ou
« Gérer en root » : le jeu posé est « Observer », et la ligne de l'agent le dit
(ci-dessous). Sans domaine, l'interface n'écoute que la
boucle locale ; avec un domaine (T07-11), `listen` vaut l'adresse de `docker0`
(lue par la socket de Docker, jamais une adresse publique), `public_url` passe
en HTTPS et `trusted_proxies` ne croit que le proxy de Kagu. Les ports 80 et
443 sont lus par `hostconn` (le compte qui les tient, pas le processus) :
libres, l'agent de cette machine déploie le proxy de Kagu et la route fixe
`routes/kagu.yml` vise `http://host.docker.internal:8080` ; pris, rien n'est
installé, `setup` affiche la route à coller et note `proxy = existing`. Le nom
se vérifie avant toute demande de certificat. `--sso` tire
`/etc/kagu/forward.secret` et l'écrit aussi dans l'`.env` du proxy ; le secret
n'est ni dans la route ni dans la base (R-D5-9), la route le cite par
`{{kagu:KAGU_FORWARD_SECRET}}`. En SSO, la route fixe a deux routeurs par
hôte, tous deux à la priorité maximale (R-D5-16), aux règles complémentaires :
les chemins ouverts sans SSO ni secret (`/agent/`, `/ping/`, `/statut`,
`/releases/` qu'`install.sh` télécharge (R-B1-12), et `/assets/`, `/theme.js`,
`/favicon.svg` que charge la page de statut, déjà servis sans session),
l'interface sur `Host(…) && !PathPrefix(…)…`. Coût : la règle de l'interface
n'est pas `Host(…)` seule, ce que la lettre d'ARB-117 décrit ; `reservedHosts`
y lit le même hôte. **Écart** : l'agent ne remplace pas encore la référence
(T06-33, absent de « Dépend de ») ; le proxy de Kagu en SSO envoie donc la
référence et `serve` refuse chaque requête de l'interface (échec fermé)
jusqu'à T06-33 ; l'`.env` n'est écrit qu'après le premier déploiement.
Un nom sous `sslip.io` ou
`nip.io` est refusé (R-B1-17). Chaque ligne se coche par `step.Print`, avec les clés et les
libellés de l'écran, et regarde d'abord l'état réel : relancé, setup coche
« déjà fait » ce qui l'est, sans rien refaire (R-B1-3). Une ligne en échec
s'écrit avec sa raison, le refus dit quoi faire, et setup s'arrête là
(R-B1-2). Après chaque ligne, setup envoie son parcours au serveur
pour la fiche de la machine Kagu (voir « L'arrivée d'une machine »).

| Ligne (clé) | Ce que setup vérifie, puis fait s'il le faut |
| --- | --- |
| Système reconnu (`step.enroll.system`) | Debian 12 ou 13, Ubuntu 22.04 ou 24.04 (`hostinfo.OSName`), systemd, 1 Gio libre sous `/var/lib`. Rejouée à chaque fois |
| Docker installé (`step.enroll.docker`) | Docker là : le plafond des journaux seul (ci-dessous). Sous « Observer » ou après un non : sautée (`–`). Sinon : le plafond écrit d'abord (le démon le lit à son premier démarrage), puis la clé du dépôt APT officiel (`https://download.docker.com/linux/<debian\|ubuntu>/gpg`, 64 Kio au plus), dont l'empreinte OpenPGP doit être celle du binaire (`brand.DockerKeyFingerprint`, `9DC858229FC7DD38854AE2D88D81803C0EBFCD88`) : un seul bloc, une seule clé principale, sinon refus et rien n'est posé (`kit/pgpkey`). Clé injoignable : la ligne dit « dépôt de Docker injoignable » et l'adresse, et le refus « relancez setup quand cette adresse répond, ou relancez-le avec --no-docker » (`setup.docker_unreachable`), sans l'erreur de Go. Posée en `/etc/apt/keyrings/docker.asc`, la source en `/etc/apt/sources.list.d/docker.list` (`deb [arch=<arch> signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/<id> <nom de code> stable`), puis `apt-get update` et `apt-get install -y --no-install-recommends` de `docker-ce` et `docker-ce-cli` (`5:29.10.0-1`), `containerd.io` (`2.4.2-3`), `docker-compose-plugin` (`5.7.2-1`), chacun avec le suffixe du système (`~debian.12~bookworm`). apt vérifie les paquets avec la clé posée. La ligne dit la version de Docker |
| restic installé (`step.enroll.restic`) | Déjà là (`/usr/local/bin/restic` ou `/usr/bin/restic`) : « déjà fait ». Sous « Observer » ou après un non : sautée. Sinon : `https://github.com/restic/restic/releases/download/v0.19.1/restic_0.19.1_linux_<arch>.bz2`, sa somme SHA-256 comparée à celle du binaire (`brand.ResticArchiveSums`, amd64 et arm64 ; une autre architecture est refusée), décompressé, posé d'un coup en `/usr/local/bin/restic` (`0755`). L'agent, lui, ne télécharge jamais restic |
| Compte kagu créé (`step.setup.account`) | Après Docker : le compte de l'agent n'entre dans le groupe `docker` que si le groupe existe (R-B1-5). Les comptes `kagu` et `kagu-agent` (`useradd --system`) ; `/etc/kagu-agent` (root, `0755`) ; `/etc/kagu` (`root:kagu`, `0750`) et `config.toml` (`0640`) s'il manque : `listen = "127.0.0.1:8080"`, `state_dir` et, avec `--releases-url`, `releases_url` (`https://` seulement) (`config.RenderForSetup`, qui refuse une adresse publique sans HTTPS, R-CNX-5) ; un `config.toml` présent n'est pas réécrit, mais setup s'arrête s'il sert l'interface en clair hors de la machine. `state_dir` et l'état de l'agent créés ou remis en `0700` à leur compte |
| Serveur démarré (`step.setup.server`) | Déjà fait si `GET /control/admin/health` répond. Sinon : le binaire `/usr/local/bin/kagu` présent, `state_dir` fermé (la règle de `serve`), l'unité `kagu.service` écrite si elle diffère (`machine.ServerUnitLines`, le texte de `docs/installation/kagu.service`), `systemctl enable --now`, puis 60 s d'attente de la socket de contrôle. Puis, si `/var/lib/kagu-setup/release/` existe (laissé par `install.sh`), `POST /control/admin/releases/import` : `serve` le revérifie avec ses clés et le range dans la bibliothèque ; la ligne dit « version vX.Y.Z dans la bibliothèque ». Rejoué à chaque setup, sans effet sur une version déjà là ; un refus arrête setup sur cette ligne, avec la raison de `serve` |
| Agent de cette machine (`step.setup.agent`) | `bin/kagu-<version>` et `bin/current` dans l'état de l'agent, le lanceur stable ; sans identité, le jeton par `POST /control/admin/local-enrollment`, passé **sur l'entrée standard** à `bin/current agent -enroll-only -server unix:/run/kagu/agent.sock`, lancé sous le compte de l'agent ; puis, par le chemin de `agent grant` : le jeu, `backup.receive=/var/lib/kagu-agent/database-backups` et `restic.database` quel que soit le jeu (R-SAUV-2), et la clé du serveur que l'agent a reçue par la socket (`trust set server-key`). « Gérer en root » se dit avant d'être posé quand la question ne l'a pas dit (`--rights root`, reprise par `setup.json`) (R-DROIT-5). L'unité de l'agent (`machine.AgentUnitLines`), puis 60 s d'attente de son premier rapport (`GET /control/admin/local-agent`). Docker refusé alors qu'il manquait : la ligne est jaune (`!`) : « droits : Observer (Docker absent) ; plus tard : » et la ligne du jeu demandé (`agentpolicy.GrantSetLine` : `sudo kagu agent grant --set manage`, ou `--set root`) |
| Dossier des services (`step.enroll.workspace`) | Sous « Observer », sautée. Sinon verte quand l'agent rapporte `docker.deploy` exerçable (`deploy.state = ok`) ; inexerçable au bout de 60 s, rouge avec la raison de l'agent |

La fin donne le tunnel (`ssh -L 8080:127.0.0.1:8080 root@<adresse>`),
`http://localhost:8080`, puis le code de première configuration, en dernier
(`POST /control/admin/setup-code`) : un setup relancé en tire un neuf, qui
annule l'ancien (R-B1-9). Le compte créé, setup le dit et ne donne plus de
code.

**Le jeton** ne passe ni dans les arguments d'un processus, ni au journal
de `serve`, ni dans `setup.json` : il va de la socket de contrôle, à root, à
l'entrée standard de l'agent. **Deux setup** en même temps : le second
s'arrête sur le verrou `/run/kagu-setup.lock` (`flock`, sans attendre).
**Le plafond des journaux de Docker** (R-B1-15) : `/etc/docker/daemon.json`
absent, setup l'écrit par création exclusive (`O_EXCL` : un fichier apparu
entre-temps n'est pas écrasé), avec `"log-driver": "local"` et
`"log-opts": {"max-size": "10m", "max-file": "3"}`. Sur un Docker déjà là, il
vaut au prochain redémarrage de Docker : setup ne redémarre pas Docker. Un
`daemon.json` présent n'est **jamais réécrit** : s'il plafonne déjà (pilote
`local`, ou un `max-size`), « déjà fait » ; sinon la ligne « Docker installé »
est jaune et donne ce qu'il faut ajouter
(`"log-driver":"local","log-opts":{"max-file":"3","max-size":"10m"}`).
Réécrire ferait perdre un réglage de l'opérateur (miroir, pont) ; le coût est
un geste à la main.

**Les versions** de Docker, de ses paquets et de restic, l'empreinte de la clé
de Docker et les sommes de restic sont dans `internal/kit/brand`, donc dans la
version signée de Kagu, jamais « la dernière » (décision de sécurité 15). Ce
que ça rapporte : un dépôt ou une page de versions changés ne passent pas.
Ce que ça coûte : une version de Docker ou de restic plus récente demande
une version de Kagu, et un dépôt qui retire l'ancienne version fait échouer
« Docker installé ». `kagu join` n'installe pas Docker.

#### La montée du serveur : upgrade

`sudo kagu upgrade [--to <version>] [--from <dossier>]` monte le serveur de
la machine Kagu (B2). Lancé dans un terminal, il pose d'abord, s'il le
faut, la question de la politique de l'agent (ci-dessous), puis se relance par
`systemd-run --unit=kagu-upgrade --pipe --wait --collect` : l'unité
transitoire ne dépend pas de la session SSH, la sortie suit tant que le
terminal est ouvert, et l'outil, dans l'unité, ignore `SIGHUP` et `SIGPIPE`
(R-B2-5). Le verrou `/run/kagu-upgrade.lock` (`flock`, sans attendre) est
essayé dans le terminal, avant la question et avant `systemd-run` : une
seconde montée s'arrête sur lui, pas sur l'unité déjà chargée (E04-40) ; il
est relâché aussitôt. Dans l'unité, l'outil le prend pour de bon, puis
coche ses lignes par `step.Print` (clés `step.upgrade.*`) et les écrit une à
une dans `/var/lib/kagu-upgrade/state.json`. `upgrade --status` relit ce
fichier, et dit si la montée tourne encore (le verrou est tenu).

| Ligne (clé) | Ce que fait upgrade |
| --- | --- |
| Version trouvée (`step.upgrade.found`) | L'installation : avec `setup.json`, `/usr/local/bin/kagu` et `/etc/kagu/config.toml` ; sans lui, l'`ExecStart` de `kagu.service` (binaire et `-config`). La version : `--from`, sinon la plus haute de la bibliothèque de `serve` au-dessus de celle en place (lue par root, jamais écrite), sinon l'adresse des versions, `releases_url` de `config.toml` ; **sans `--to`, une version notée dans `failed.json` est passée**, de la bibliothèque comme de `latest` (R-B2-14) : s'il ne reste rien (y compris quand `latest` ne publie rien), `upgrade` le dit et nomme `--to`, qui la rejoue en le disant (sa voisine `latest`, `release.LatestURL`, renvoie vers une adresse dont le dernier segment est le numéro ; les fichiers viennent de `<releases_url>/<version>/` ; une redirection n'est suivie que vers une adresse https, dix au plus, comme `install.sh`). Une page `latest` sans redirection, un `404` ou une redirection qui ne nomme pas de version : « aucune version publiée à <adresse> » (`upgrade.no_release`), avec `upgrade.no_release_todo` (rien à faire, ou vérifier `releases_url`) ; `upgrade.download_todo` reste pour la panne d'accès (réseau, 5xx). Tout est lu en mémoire et vérifié par `release.ReadVerified` avec les **clés du binaire en place** (R-B2-1), moins celles que `state_dir/release-keys-retired` retire (R-B2-10). Une version sans `SHA256SUMS.minisig` : `release.signature_missing`. Rien n'est encore posé : la version reste en mémoire |
| Place libre (`step.upgrade.space`) | Deux fois la base avec ses `-wal` et `-shm` (tailles lues par `Lstat`, jamais la base) plus deux fois la version (ses sommes, sa signature, ses binaires : posée par root, importée par `serve`), libres sous `state_dir`, sous `/var/lib/kagu-upgrade` et sous le dossier du binaire, comptées pour un compte qui n'est pas root (`Bavail`, sans les blocs réservés à root) : `serve` écrit sous le sien. Elle vue, la version est posée dans `/var/lib/kagu-upgrade/<version>/`, faite des octets vérifiés, puis importée par `serve` (`releases/import`) quand elle ne vient pas de sa bibliothèque ; `state.json` note `retired_key` quand la version retire la clé courante de l'ancien binaire : la note des clés retirées de `state_dir` la retire déjà (remède importée avant par `release import`, prise à la bibliothèque), ou l'import de `serve` vient de la retirer. Une pose ou un import raté efface la version posée. Un disque plein pendant l'import (`409 release.no_space`) se dit par la place libre sous `state_dir` et ce qu'il en faut, jamais par la version. Coût : un refus de `serve` à l'import se coche sur cette ligne, pas sur « Version trouvée » ; la place est comptée pour chaque dossier comme s'il portait tout, trop large quand ils sont sur des disques différents |
| Base copiée (`step.upgrade.copied`) | `POST /control/admin/backup/pre-upgrade` : `serve` copie, sous son compte (R-B2-2) |
| Binaire remplacé (`step.upgrade.replaced`) | L'ancien recopié en `/usr/local/lib/kagu/kagu.previous`, le nouveau posé par `rename` |
| Serveur redémarré (`step.upgrade.restarted`) | `systemctl restart kagu.service` |
| Serveur répond (`step.upgrade.answers`) | `GET /control/admin/health` rend la version visée, 60 s au plus. Puis la main passe au **nouveau binaire** (`exec`, même unité) : `upgrade --finish` relit `state.json` |
| Unités à jour (`step.upgrade.units`) | Avec `setup.json` : `kagu.service` et `kagu-agent.service` comparées à celles du nouveau binaire (`machine.ServerUnitLines`, `machine.AgentUnitLines`), réécrites si elles diffèrent, `daemon-reload`. Drop-ins jamais touchés. Sans `setup.json` : sautée |
| Politique de l'agent (`step.upgrade.policy`) | Un agent enrôlé dont le dossier de la politique n'existe pas : `agent.MigratePolicy`, si root a dit oui avant la relance : le oui est écrit dans `state.json` (`policy_consent`), jamais passé en option, et l'unité le consomme (remis à faux, migration faite ou refusée, ou montée arrêtée) ; ce qui est recopié est redit, la question ne se repose pas. Sans ce oui dans l'état : non migrée, la ligne dite. Le lanceur stable, s'il est posé : recopié depuis la version posée, **revérifiée au moment de la copie** avec les clés du nouveau binaire, jamais depuis `bin/` de l'agent (R-B2-12). Puis `restic.database` est posé sur la machine Kagu installée avant T09-09 (`layDatabaseRight`, `GrantRightsAlone` : sans plan système, le droit n'en demande aucun), seulement si `bin/current` de l'agent vise déjà la version posée ; sinon rien n'est écrit et la ligne `sudo kagu agent grant restic.database` est dite, à lancer après la mise à jour de l'agent (R-A3-6). Déjà posé : rien. Ensuite, sans ligne à elle, `kagu.previous` est effacé si la version d'avant (`running`) est sous `Release.FloorOnceInstalled(retired_key)` de la version posée, revérifiée comme pour le lanceur (`release.IsBelowFloor`) ; le détail le dit (« Ancien binaire effacé »). Jamais avant « Serveur répond » : le retour automatique le relit (R-B2-11). La version posée est ensuite effacée |
| Retour arrière (`step.upgrade.rolled_back`) | Seulement quand une ligne échoue entre « Binaire remplacé » et « Serveur répond » (R-B2-3). La version fautive est notée dans `failed.json` (une note illisible est remplacée par une neuve ; si elle ne s'écrit pas, le retour se fait et le texte final le dit, `upgrade.failure_not_noted`), puis `rollback_started` écrit dans `state.json` : un retour ne se rejoue jamais. Sur la ligne « Serveur répond », la dernière ligne fatale (`kagu : …`) du journal de la version fautive depuis son redémarrage est citée, nettoyée et bornée (`internal/kit/untrusted`). Puis, dans l'ordre : `systemctl stop kagu.service` ; `kagu.previous` remis à la place du binaire (root) ; un **enfant sous le compte du service** (ARB-5) : le binaire remis, `upgrade --in-unit --restore-database <state_dir> <version d'avant> <version visée>`, lancé comme l'enrôlement de `setup` (`runAsAccount` : uid et gid de `kagu` lus par son nom, sans groupe en plus, `PATH` fixe, `LC_ALL=C`, depuis `/` ; en root, il refuse). L'enfant déplace par `rename` la base et ses `-wal`, `-shm` en `upgrade/echec-<version visée>.db` (le premier nom libre, `store.FailedUpgradeName`, R-B2-4), puis copie en flux la copie `store.UpgradeCopyName(<version d'avant>)` (nom recalculé, jamais lu de la réponse de `serve` ; ouverte en `O_NOFOLLOW`, régulière exigée) vers un temporaire `O_EXCL` qui prend le nom de la base (`fsx.CreateExclusiveFrom`, `0600`, au compte de l'enfant), refusée si un `-wal` ou `-shm` reste à côté ; il écrit le nom de la base fautive, que root ne prend que s'il a la forme attendue. Enfin `systemctl start`, et `health` doit rendre la version d'avant, 60 s au plus. Root n'ouvre rien sous `state_dir` (R-B2-2). Le détail dit ce qui est perdu : les secondes entre « Base copiée » et l'arrêt. En échec : la ligne ✗, et `upgrade` s'arrête sur les trois commandes à jouer à la main (`stop`, `install` du binaire, `install -o kagu` de la copie), sans plus rien toucher |

**Ce qui est refusé avant toute copie** : une signature fausse ou d'une autre
clé, un binaire qui n'a pas sa somme, une version téléchargée qui n'est pas
celle demandée, une redirection vers une adresse qui n'est pas https, un
binaire sans clé de version (la `v0.0.1` : installation à la main, une
fois), `--to` qui ne monte pas ; sous le plancher de la version en place (lu
dans sa signature, dans la bibliothèque de `serve`), le refus le nomme
(R-B2-11). La version choisie dans la bibliothèque ou téléchargée est
au-dessus de celle en place, donc jamais sous son plancher. **Une montée arrêtée après « Binaire
remplacé »** (une machine éteinte, l'unité tuée), ni finie ni revenue :
`upgrade` refuse d'en lancer une autre et renvoie à `upgrade --resume`, comme
`serve` qui trouve une base plus récente que lui (`store.ErrUnknownSchema`).
`--resume` se relance dans l'unité, sans question, et repart de l'étape
écrite : « Serveur répond » faite, la main passe au nouveau binaire
(`--finish`) ; sinon il redémarre si « Serveur redémarré » manque, attend la
version visée, et revient si elle reste muette ; un retour commencé n'est
jamais rejoué : si la version d'avant répond, il est noté fait (« revenu à la
main »), sinon les trois commandes sont redites. Le retour remet la version
en place avant la montée, même si elle est sous le plancher de la version
visée (R-B2-11) : il ne descend jamais plus bas que ce qui tournait. **Le coût** : un processus
root parle à l'adresse des versions (décision de Lucas, QA-16) ; `--from`
s'en passe. Les unités réécrites ne valent qu'au prochain redémarrage du
service. L'attente de 10 minutes pour des migrations lentes n'est pas
faite : l'archive ne les déclare pas encore (#907).

**La politique de l'agent** (décision de Lucas du 25/11, ARB-1) : un agent
de la machine Kagu qui lit encore ses droits dans `identity.json` fait
calculer la migration **avant** la relance, dans le terminal de root : le
changement imprimé (`printPolicyChange`), puis `[o/N]` par `confirmChange`,
N par défaut, réponse lue sur `/dev/tty`. Non, ou pas de terminal :
`upgrade` s'arrête avant la première coche, rien n'est touché, et dit de
lancer `sudo kagu agent policy migrate`. Oui : le oui est écrit dans
`state.json` (root, `0600`, sous le verrou) juste avant `systemd-run`.
Aucune option ne le pose, pas même une option interne : `--yes` n'existe
pas, et `--in-unit` lancé à la main ne migre rien sans ce oui.

## Comment les modules et le rôle d'une machine décident de l'écran

Le menu, les onglets d'une fiche et Paramètres › Modules ne devinent plus
chacun leur condition : ils lisent un registre de modules.

| Pièce | Rôle | Où |
| --- | --- | --- |
| Liste fermée | `module.ID` (`containers`, `hypervisor`, `guest`, `ssh_keys`, `systemd_units`, `probes`, `firewall`, `backups`, `jobs`) et sa portée (`machine`, `installation` ; les sondes vivent dans les deux) ; `probes` est le module **Disponibilité** : les sondes et les pages publiques des projets. Libellé et phrase : clés `module.<id>` et `module.<id>_text` des catalogues | `internal/kit/module` |
| Rôle d'une machine | `machines.role`, liste fermée `machine.Roles()` : `generic`, `docker`, `proxmox`. **Choisi à l'ajout** : le jeton d'enrôlement le porte (`enrollment_tokens.role`), l'enrôlement l'inscrit sur la machine, un ré-enrôlement garde celui de la machine. Il se change sur la fiche (`PUT /api/machines/{id}/role`, carte « Rôle de la machine ») ; l'opérateur seul, aucun jeton d'API ; journal `machine.role` (rôle, rôle d'avant) | `internal/fact/machine/role.go`, migration `024_machine_role.sql` |
| Préréglage des droits | `machine.RolePreset(rôle)` : `generic` coche `probe.lan` ; `docker` y ajoute `docker.deploy` et `docker.update` ; `proxmox` y ajoute `proxmox.power` et `proxmox.snapshot`. Écrit **une fois**, en Go, et servi par `GET /api/session` (`roles: [{id, capabilities}]`) : l'ajout d'une machine coche ces droits d'avance, l'opérateur les ajuste sous « Avancé ». Le serveur n'ajoute rien de lui-même à ce que la demande porte | `internal/fact/machine/role.go`, `api_session.go` |
| Présence d'un module de machine | Une règle SQL par module, lue pour toutes les machines à la fois : `containers` = rôle `docker` **ou** un conteneur observé ; `hypervisor` = rôle `proxmox` **ou** un hôte Proxmox déclaré (un hôte déclaré ne perd jamais son onglet) ; `guest` = un invité d'hôte lui est lié ; `ssh_keys` = l'agent a rapporté ses clés ; `systemd_units` = l'agent a **lu** systemd (un relevé « illisible » ne porte pas le module) ; `probes` = une sonde la vise. Rendue par `GET /api/machines` et `/{id}` (`role`, `modules`) | `internal/edge/store/modules.go` (`MachineModules`) |
| Configuré (module de l'installation) | Au moins un objet du module existe : un pare-feu, un trousseau ou un plan de sauvegarde, une tâche, une sonde ou un projet publié (Disponibilité). Rendu par `GET /api/counts` (`modules: [{id, configured}]`), **pas** par la session : la session se lit une fois, et le menu doit suivre le premier objet créé (le compteur est relu sur les sujets `machines`, `jobs`, `probes`, `status`, `alerts`, `directory`, `firewalls`, `backups`) | `internal/edge/store/modules.go` (`InstallationModules`) |

Ce que l'écran en fait (`web/src/lib/modules.ts`, le seul lieu qui sait qu'un
module a une entrée de menu, un onglet ou un premier geste) :

- **La barre** (06 §1.1, T05-16) : la recherche en tête, puis Accueil, les
  deux portes **Projets** et **Machines**, Sauvegardes ; en bas, Paramètres,
  la langue et le thème. Le chiffre de Projets est `projects` de `GET
  /api/counts`, compté sur la même lecture que la liste Projets, jamais en
  rouge ; celui de Machines rougit dès qu'une ne répond pas. Catalogue y est entré avec son écran
  (T08-03) ; Agents IA y entrera avec le sien (QA-30). « Services » n'est plus une entrée (voir « Comment on se repère »).
  Disponibilité, Pare-feu, Tâches planifiées, Alertes et Journal gardent leur
  adresse et s'ouvrent sous Paramètres › Modules ; un pare-feu réglé a aussi
  sa tuile dans Machines. Un module qu'on n'utilise pas ne réclame rien : plus
  de point « à configurer » (01 §11 ; remplace la décision du 01/11/2026).
- **Les onglets d'une fiche** : Résumé, Réseau, Journaux, Agent (la carte de
  l'agent et ses ordres), et ceux des modules que la machine porte (Conteneurs,
  Disponibilité, Accès SSH, Hyperviseur). L'adresse d'un onglet reste servie sans
  son module : un lien gardé ne tombe pas sur une page introuvable.
- **Les onglets de Machines** : la liste, puis la vue globale de chaque module que
  l'une des machines porte (aujourd'hui « Accès SSH », `/machines/acces-ssh`).
  `/cles-ssh` y mène. La liste a trois vues (`ViewToggle`, `machineViews`) :
  **Tuiles** par défaut (dessin, type, état, nom, système, mémoire et disque,
  pied « n services » compté sur `GET /api/directory/services` ; une machine
  qui ne répond pas prend deux colonnes ; les machines d'un hôte sous son nom),
  **Tableau** (l'arbre des hôtes et des invités sans agent) et **Carte** (la
  carte du réseau, `GET /api/network`). La carte n'est plus sur l'accueil. La
  liste se montre même pour une seule machine : c'est par elle qu'on ajoute
  (R-OBJ-10).
- **Paramètres › Modules** (`/parametres#modules`) : les modules de
  l'installation, configuré ou « à configurer », avec un bouton vers leur page
  ou vers leur premier geste ; puis les pages sans entrée de barre : Alertes,
  Journal, et l'annuaire en YAML (exporter, journal des fichiers appliqués).
- **La bande de chiffres de l'accueil** (Machines, Conteneurs, Disponibilité,
  Tâches planifiées, Sauvegardes quand une source existe, Alertes) : des liens
  vers leur liste (`Stat`, propriété `to`) : `/machines`, `/services`,
  `/disponibilite`, `/taches`, `/sauvegardes`, `/alertes`. Voir « Comment
  l'accueil se lit ».
- **Aucune carte « à configurer »** sur la vue d'ensemble (06 §4.3) : un
  module sans objet se voit dans Paramètres › Modules ;
  l'hôte Proxmox non déclaré, sur la fiche de sa machine (bloc « À faire »,
  `web/src/lib/machineTodo.ts`). La carte « À traiter » ne liste que ce qui a
  cassé ou attend une personne (« Comment la liste « à traiter » se lit »).

Un rôle ne donne aucun droit et ne déclare rien : il décide de ce que l'écran
montre. À ne pas confondre avec les `roles` d'une machine (`proxmox_ve`), que
l'agent reconnaît de lui-même et que l'écran **propose** en bloc « Proxmox
reconnu » : celui-là se constate, celui-ci se choisit.

**Migration `024`.** `machines.role` et `enrollment_tokens.role`
(`CHECK (role IN ('generic', 'docker', 'proxmox'))`, défaut `generic`). Les
machines déjà enrôlées reçoivent leur rôle des faits : `proxmox` si un hôte est
déclaré (`machine_proxmox`) ou si l'agent a reconnu Proxmox VE
(`machine_roles`), `docker` sinon si l'agent a trouvé Docker
(`machine_engines.present`), `generic` sinon. Proxmox l'emporte sur Docker :
un hôte Proxmox fait souvent tourner Docker aussi. Le test
`TestMigration024_DeducesTheRoleFromTheFacts` la joue sur une base d'avant.

## Comment Kagu sait où tourne une machine

Une machine peut être du matériel, une VM, un conteneur LXC ou un VPS ; une VM
a un hôte, et un hôte fait parfois partie d'une grappe. Rien de cela n'est saisi
à la main : l'agent le rapporte, l'hôte le confirme, l'opérateur corrige.

| Fait | Décidé par | Stocké | Où |
| --- | --- | --- | --- |
| Le **type** rapporté (`physical`, `vm`, `lxc`, `unknown`) | L'agent : réponse de `systemd-detect-virt`, traduite par `machine.KindOfVirt`. Absent (Alpine, hors systemd, agent ancien) : `unknown`, jamais deviné | `machines.kind` | `internal/kit/hostinfo`, `internal/fact/machine/kind.go` |
| Le **type retenu**, rendu à l'écran (`kind`) | Dans l'ordre : la correction de l'opérateur, puis le type de l'invité que l'hôte rapproche (`qemu` = VM, `lxc` = LXC), puis le type rapporté. Une machine rapportée `vm` **sans hôte connu** est un `vps` si l'adresse par laquelle elle se présente est **publique** (hors RFC 1918, RFC 6598, ULA, boucle, lien-local), sinon une `vm` : une VM chez soi n'est pas un VPS. Le VPS d'une adresse privée (VPN) se corrige à la main. `unknown` reste pour l'agent qui ne rapporte rien | calculé à la lecture, jamais stocké | `machine.EffectiveKind` |
| La **correction** du type et de l'hôte | L'opérateur seul : `PUT /api/machines/{id}/placement` (`kind_override`, `host_override`), aucun jeton d'API, journal `machine.placement`. Un hôte désigné est une autre machine, jamais elle-même ni une machine qu'elle porte (`machine.host_invalid`). L'agent ne la défait pas : son rapport ne touche que `machines.kind` | `machines.kind_override`, `machines.host_override` | `Service.SetPlacement` |
| Les **cartes réseau** de l'agent | L'agent : `/sys/class/net/*/address`, lisible sans root. Les cartes que la machine fabrique (loopback, `docker0`, `veth*`, `br-*`, `virbr*`, `tap*`, `fw*`…) sont écartées : leur adresse change à chaque conteneur | `machine_interfaces` | `hostinfo.Detect` |
| Les **disques physiques** et les **pools** | L'agent : `/sys/block` (nom, modèle, taille, nature `nvme`/`ssd`/`hdd`/`virtual`/`unknown`, amovible) ; pools = grappes RAID du noyau (`md*`), groupes LVM (taille = disques ou partitions qui les portent) et pools ZFS (état seul). **Aucun relevé SMART** : il viendra comme un droit à part de l'agent (`disks.smart`, `sudo` limité à `smartctl`) | `machine_block_devices`, `machine_storage_pools` ; lus par `GET /api/machines/{id}/storage` | `internal/kit/hostinfo/storage.go` |
| La **grappe** d'un hôte Proxmox | L'API : `/cluster/status`, entrée `cluster`. Un nœud seul n'en a pas ; un jeton qui ne peut pas la lire laisse le relevé entier, sans niveau « grappe ». Deux hôtes d'une même grappe partagent une ligne | `hypervisor_clusters`, `machine_proxmox.cluster_id` ; une grappe sans hôte est retirée | `internal/domain/proxmox/placement.go` |

**Le signal.** Les cartes, le type, les disques et les pools voyagent dans une
section du signal, `host`, relue toutes les dix minutes, envoyée quand elle
change et **à chaque ouverture du flux** (comme `roles` et `ssh_keys`). Un
rapport hors bornes (`hostinfo.Report.Validate` : adresses MAC en minuscules,
listes fermées de natures, d'états et de genres de pool, noms de noyau, tailles
positives, 32 cartes, 128 disques, 64 pools) est refusé **en entier**
(`bad_host`) et l'ancien reste. Un agent plus ancien ne l'envoie pas : le type
reste `unknown`, aucun protocole ne change (`ProtocolVersion` inchangé). Rien
n'est journalisé : c'est une lecture, pas un réglage.

**Le rapprochement agent ↔ invité.** À chaque relevé de l'hôte, chaque invité
est lié à une machine enrôlée par la clé la plus forte :

1. **La correction de l'opérateur** : une machine posée sur un autre hôte n'est
   jamais l'invité de celui-ci (elle sort des candidates) ; posée sur cet hôte,
   elle reste candidate. La correction dit *où* la machine tourne, pas *quelle*
   VM elle est : elle ne choisit pas l'invité.
2. **L'adresse MAC** : une adresse d'une carte de l'agent est celle d'une carte
   de l'invité (`net0: virtio=BC:24:…` d'une VM, `hwaddr=…` d'un conteneur, lus
   dans `/nodes/{nœud}/{qemu|lxc}/{vmid}/config`). Deux machines pour une même
   adresse : adresse copiée, elle ne prouve rien et on passe au nom.
3. **Le nom d'hôte**, gardé en repli (exact d'abord, puis casse différente si une
   seule machine convient).

Le coût : un appel de plus **par invité** à chaque relevé (une connexion neuve
chacun, `DisableKeepAlives`), au plus 500 par relevé ; un jeton qui n'a pas
`VM.Audit` s'arrête au premier refus et le lien retombe sur le nom. Le lien
suit l'agent avec cinq minutes de retard au plus (le relevé de l'hôte), pas
instantanément quand un agent rapporte ses cartes.

**Ce que `GET /api/machines` et `/{id}` ajoutent** : `kind` (le type retenu),
`kind_override` (la correction seule, vide sans), `host` (`{machine_id,
machine_name, node, source}` — `override` si l'opérateur l'a désigné, `guest` si
l'hôte la rapproche d'un invité —, ou `null`), et dans `proxmox` : `node`,
`cluster` (`{id, name}` ou `null`) et `guest_list` (les invités de l'hôte,
dont ceux qu'aucune machine enrôlée ne porte). L'arbre des machines se construit
côté navigateur avec cela (`web/src/lib/machineTree.ts`), sans route de plus.

**Ce que l'écran en fait.**

| Écran | Ce qu'il montre | Où |
| --- | --- | --- |
| Liste des machines | Un **arbre** : l'hôte, ses invités en retrait (machines enrôlées, puis invités que nul agent ne suit, grisés « sans agent », avec « Enrôler »), la grappe et ses nœuds à partir de **deux nœuds** (un nœud sans agent est une ligne). Une pastille de type, les jauges processeur, mémoire, disque. Ce qui ne répond pas passe en tête avec sa branche. Au-dessus, le **verdict** : teinté seulement si une machine ne répond pas ; les invités sans agent se disent sans alarmer. Les modèles de VM n'entrent pas dans l'arbre. Une boucle d'hôtes désignés à la main ne fait disparaître aucune machine | `web/src/lib/machineTree.ts`, `pages/machines/MachineTree.tsx` |
| Fiche, colonne de droite | L'**identité** fixe : type (et « corrigé »), hôte (lien, « désigné à la main »), grappe, nœud, adresse, système, agent, et, pour une VM d'un hôte, l'invité, ce que l'hôte lui alloue et sa dernière sauvegarde ; « Corriger » ouvre la fenêtre `/machines/{id}/emplacement` (type, hôte) | `components/MachineIdentity.tsx`, `pages/machines/PlacementMachine.tsx` |
| Type de machine, partout | La pastille du type sur la liste, les cartes de la vue d'ensemble et l'identité ; le mot en discret dans chaque menu de machine (assistants, filtres, hôte à désigner) et la liste des machines d'un jeton. Un type **inconnu** propose le geste qui le résout, le premier qui s'applique : sans agent, **ré-enrôler** ; agent en retard sur le serveur (il ne rapporte pas `virt`), **mettre à jour l'agent** ; un hôte Proxmox reconnu mais non déclaré sur une autre machine, **le déclarer** ; sinon **corriger** à la main | `components/MachineKind.tsx`, `lib/machineKind.ts`, `lib/machines.ts` (`machineOption`) |
| Fiche, résumé | Le bloc **À faire** en tête (agent absent ; agent en retard sur le serveur ; droits cochés que le compte ne peut pas exercer ; système en fin de support ; type inconnu hors agent en retard, dont le geste est déjà celui de l'agent ; hôte Proxmox à déclarer ou dont le relevé échoue), un bouton chacun ; sans rien à faire, il n'est pas là. Une machine archivée n'a rien à faire. Puis les tuiles et l'historique, la carte **Stockage** | `lib/machineTodo.ts`, `components/MachineTodoCard.tsx` |
| Fiche, carte Stockage | Les volumes montés, les **disques physiques** (nom, modèle, nature, taille, amovible), les **pools** (genre, niveau, état, disques, taille ; « — » quand le noyau ne la dit pas), et, pour un hôte, le disque que chaque invité se fait allouer. **Aucun relevé SMART** | `components/MachineStorage.tsx`, `GET /api/machines/{id}/storage` |
| Fiche, onglet Agent | La carte de l'agent et ses ordres, qui étaient dans le résumé | `pages/Machine.tsx` |
| Fiche, onglet Droits (T03-08) | D'où l'agent tient ses droits, puis le jeu et les cinq groupes avec leurs lignes à coller (« Les droits d'un agent ») | `components/RightsList.tsx`, `pages/Machine.tsx` |
| Fiche, onglet Hyperviseur (v0.5.2 P1, #459) | L'hôte en bande de faits ; si le jeton ne lit pas les archives, la carte « Les sauvegardes ne sont pas lisibles avec ce jeton » (deux commandes `pveum`, « Relire maintenant ») ; les **stockages** en cartes à jauge ; les **VM et conteneurs** en cartes (état, type, ressources allouées en jauges relatives à la plus grosse VM, machine liée, dernière sauvegarde en pastille : récente / ancienne / perdue de vue au-delà de 48 h et 7 j, « Aucune », « Inconnue »), les arrêtées repliées, les modèles à part ; les gestes au menu « … » de chaque carte. Le bloc « À faire » de la machine ajoute « jeton qui ne lit pas les sauvegardes » | `components/MachineHypervisor.tsx`, `Tile` (`to` facultatif, `children`, fait `wide`), `lib/proxmox.ts` (`groupGuests`, `allocationShares`, `backupTone`) ; maquette `docs/projet/maquettes/hyperviseur.html` |

**Migration `026`** (`machine_placement`) : les colonnes `kind`, `kind_override`,
`host_override`, les tables `machine_interfaces`, `machine_block_devices`,
`machine_storage_pools`, `hypervisor_clusters`, et `machine_proxmox.cluster_id`.
Les machines déjà rapprochées d'un invité reçoivent leur type de l'hôte
(`qemu` → `vm`, `lxc` → `lxc`) ; les autres restent `unknown` jusqu'au premier
rapport de leur agent. Le test `TestMigration026_DeducesTheKindOfAlreadyLinkedMachines`
la joue sur une base d'avant.

## Comment un hôte Proxmox se lit

C'est la première étape de #266 : **lire**, jamais écrire (la sauvegarde d'une
VM est un autre geste, qui ne passe pas par cette lecture : l'agent de l'hôte
lance `vzdump`, « Comment une sauvegarde se fait » ; la lecture lui donne la
liste des VM du sélecteur `all`). L'opérateur déclare,
sur la fiche d'une machine, l'hôte Proxmox qu'elle porte ; Kagu interroge
l'API de l'hyperviseur et montre ses VM et conteneurs, ses stockages et la
dernière sauvegarde de chaque VM (onglet « Hyperviseur » de la machine), et, sur
la fiche d'une machine qui est une de ces VM, son identité (« Comment Kagu
sait où tourne une machine » : hôte, nœud, invité 312, « 2 vCPU · 2 Gio · 32 Gio »
alloués, dernière sauvegarde (233 Mio)). **Le
serveur ne donne aucun ordre à Proxmox** (ses gestes passent par l'agent de
l'hôte, « Comment un hôte Proxmox agit ») : ni démarrage, ni arrêt, ni sauvegarde lancée, ni
fichier écrit. **Aucune alerte** ne naît d'un relevé : une VM arrêtée, un
stockage plein ou une sauvegarde ancienne se lisent, rien ne sonne. Le droit
d'agir ou d'alerter viendra, s'il vient, d'une décision à part.

**Ce qui est lu.** Six appels, tous en `GET` sur `/api2/json` :

| Appel | Ce qu'on en garde |
| --- | --- |
| `/version` | La version de Proxmox VE. C'est aussi la plus petite lecture qui exige un jeton valide : la déclaration s'en sert |
| `/cluster/resources?type=vm` | Chaque VM (`qemu`) et conteneur (`lxc`) de toute la grappe : numéro, nom, nœud, état, modèle ou non, vCPU, mémoire et disque **alloués** (pas ce qu'ils consomment) |
| `/cluster/resources?type=storage` | Chaque stockage, un par nœud pour un stockage local : type, taille, utilisé, libre, contenus acceptés, actif ou non |
| `/cluster/status` | Le nom de la grappe (entrée de type `cluster`) ; un nœud seul n'en a pas. Un refus n'arrête pas le relevé |
| `/nodes/{nœud}/{qemu\|lxc}/{vmid}/config` | Les adresses MAC des cartes de l'invité, pour le rapprochement (« Comment Kagu sait où tourne une machine »). Un invité illisible garde ses adresses vides ; un refus arrête ces lectures |
| `/access/permissions?path=/storage/{stockage}` (et `path=/vms` si besoin) | Les privilèges **du jeton lui-même**, avant de croire une liste d'archives (ouvert à tout jeton pour ses propres droits). Une panne de cette lecture fait échouer le relevé |
| `/nodes/{nœud}/storage/{stockage}/content?content=backup` | Les archives de sauvegarde, pour chaque stockage **actif qui accepte les sauvegardes et que le jeton sait lister** ; on retient, par VM, la plus récente et sa taille. Le nœud et le stockage viennent de l'API : ils sont échappés avant d'entrer dans le chemin |

**Lire les sauvegardes** (chantier P1, v0.5.2). Avec `PVEAuditor`, Proxmox
répond `200` et une **liste vide**, sans erreur : v0.5.1 en tirait « Aucune »
pour chaque VM. Cause, dans le source de Proxmox (`pve-storage`,
`src/PVE/API2/Storage/Content.pm`, route « index » ; `src/PVE/Storage.pm`,
`check_volume_access`) : la route n'exige que `Datastore.Audit` pour répondre,
puis **retire en silence** chaque archive dont `check_volume_access` refuse
l'accès. Une archive de sauvegarde d'une VM n'y passe que par
`Datastore.Allocate` sur `/storage/<id>`, ou par `Datastore.AllocateSpace` sur
`/storage/<id>` **et** `VM.Backup` sur `/vms/<vmid>`. `PVEAuditor` n'a aucun
des deux.

| Ce que fait Kagu | Pourquoi |
| --- | --- |
| Lit les droits du jeton sur chaque stockage de sauvegardes avant de lister (`internal/domain/proxmox/backup_access.go`) | Une liste vide ne dit pas si elle est vide ou filtrée |
| Un stockage dont le jeton n'a ni `Datastore.Allocate`, ni `AllocateSpace` + `VM.Backup` sur `/vms` n'est **pas listé** : il est nommé « illisible » | Jamais de « Aucune » faux |
| Les VM sans archive connue disent **Inconnue** (pastille neutre), pas « Aucune » ; l'écran Sauvegardes dit « Inconnue » à la place de « Aucune sauvegarde » | « Inconnue » n'est ni une alerte ni une absence (DA) |
| La fiche de l'hôte montre la carte « Les sauvegardes ne sont pas lisibles avec ce jeton », avec deux commandes `pveum` à coller et « Relire maintenant » (`POST /api/machines/{id}/actions/refresh-proxmox`) | Le plus petit droit, sur `/storage/<id>` seulement |

Les commandes écrites par l'écran (jeton et stockages tels que Proxmox les
nomme, écartés s'ils n'ont pas la forme d'un identifiant) :

```sh
pveum role add LectureSauvegardes --privs "Datastore.Audit Datastore.Allocate"
pveum acl modify /storage/<stockage> --roles LectureSauvegardes --tokens '<utilisateur>@<domaine>!<nom>'
```

**Le coût, dit franchement.** Aucun privilège de pure lecture ne fait lister les
archives : `Datastore.Allocate` permet aussi de **supprimer** des archives de ce
stockage (Kagu ne fait que `GET`, mais un jeton volé le pourrait ; le
secret est chiffré en base). L'autre voie, `Datastore.AllocateSpace` sur le
stockage et `VM.Backup` sur `/vms`, ne supprime rien mais permet de **lancer**
des sauvegardes de toutes les VM : ni plus petite, ni sur le stockage seul. Le
choix est à Lucas ; l'écran propose la première. L'identifiant complet du jeton
figure dans ces commandes (`backup_grant.commands`) : ce n'est pas un secret, le
secret ne sort jamais.

**Où l'état est gardé.** Migration `035_proxmox_backups_unreadable.sql` :
`proxmox_storages.backups_unreadable` (0 ou 1, défaut 0), écrite à chaque relevé
réussi pour chaque stockage (1 : le jeton ne lit pas ses archives). C'est une
donnée du stockage, pas de l'hôte : `last_error` reste la seule clé du refus, et
un relevé qui échoue ne touche pas aux stockages, donc garde l'illisibilité
connue. Les lignes d'avant la 035 valent 0 (« lisible ») jusqu'au relevé suivant,
au démarrage de `serve`. Une VM sans archive connue est « inconnue » quand un
stockage de son hôte est illisible. Le serveur rend `backup_blind_storages` et
`backup_grant` (fiche de l'hôte), `backup_unknown` (par invité), `backup_blind`
(résumé de machine), `observed_unknown` (inventaire des sauvegardes).

**Décisions de Lucas (chantier P1).** `Datastore.Allocate` sur `/storage/<id>`
seul est retenu : c'est la seule voie limitée au stockage, et son coût
(suppression d'archives possible) est dit à l'écran. L'identifiant du jeton en
entier figure dans les commandes (pas un secret). La pastille de sauvegarde passe
du vert à l'orange après 48 h, au rouge après 7 jours.

**Le rythme.** Un premier relevé part dès la déclaration, puis la boucle
`proxmox` relit chaque hôte au démarrage de `serve` et toutes les cinq minutes
(`watchPeriod`), un hôte à la fois. Un relevé entier est borné à deux minutes ;
chaque appel à vingt secondes et à 8 Mio de réponse. Chaque texte rendu par
l'API (nom, état, nœud, stockage, type, contenu) est coupé à 128 octets avant
d'entrer en base ; un numéro de VM vu deux fois ne compte qu'une ; plus de 5 000
VM ou de 1 000 stockages est une réponse refusée (`proxmox.bad_response`). Ce qui revient du relevé est
écrit d'un bloc (« Ce qui est stocké, et où ») et prévient le direct (sujet
`machines`).

**Un relevé qui échoue** ne remplace rien : la fiche garde ce que le dernier
relevé réussi a montré et dit la raison d'en haut (`last_error`), parmi quatre
refus : `proxmox.unreachable` (l'hôte ne répond pas : adresse, port 8006,
pare-feu), `proxmox.certificate` (le certificat n'est pas reconnu, ou n'est pas
celui de l'empreinte), `proxmox.unauthorized` (`401` ou `403` : le jeton est
refusé ou n'a pas le droit), `proxmox.bad_response` (statut inattendu, réponse
qui n'est pas celle de l'API, plus de 8 Mio). Le prochain relevé réussi efface la
raison. Un secret que la perte de `secret.key` a vidé est lu comme un jeton
refusé : l'hôte reste déclaré, l'opérateur ressaisit le jeton.

**Le jeton.** Un jeton d'API Proxmox, créé pour Kagu, **en lecture seule** :
le rôle `PVEAuditor` sur `/` (`Sys.Audit`, `VM.Audit`, `Datastore.Audit`) suffit
pour les VM et les stockages, **pas pour les sauvegardes** : voir « Lire les
sauvegardes » ci-dessous. Sa création est décrite dans
`installation.md`, « Déclarer un hôte Proxmox ». Il part dans l'en-tête
`Authorization: PVEAPIToken=<identifiant>=<secret>` et nulle part ailleurs : ni
dans l'adresse, ni dans une erreur, ni dans un journal, ni dans l'audit. Son
**secret est chiffré** dans la base (`machine_proxmox.token_secret`, lié à sa
machine), et **l'API ne le rend jamais** : la fiche de l'hôte montre l'adresse,
l'identifiant du jeton, l'empreinte, jamais le secret ; pour le changer on le
ressaisit.

**Le certificat.** Sans empreinte, le magasin du système juge le certificat de
l'hôte (un Proxmox avec un certificat d'une autorité reconnue, par exemple
Let's Encrypt par ACME). Avec une empreinte SHA-256, **elle seule juge** : la
chaîne n'est pas vérifiée, mais le certificat présenté doit avoir exactement
cette empreinte, sans quoi rien n'est envoyé à l'hôte, jeton compris. C'est le
cas d'un Proxmox livré avec son certificat auto-signé. L'empreinte se saisit
avec ou sans deux-points, avec ou sans `sha256:`, ou en collant la ligne
d'openssl entière (`sha256 Fingerprint=AA:BB:…`). Aucune redirection n'est
suivie : une API qui redirige n'est pas celle qu'on a déclarée. **L'assistant
relève l'empreinte lui-même** : « Tester l'accès » à l'étape de l'adresse, puis,
à l'étape Certificat, l'empreinte que le serveur voit (`POST
/api/certificate/inspect`, voir « Comment un pare-feu se lit ») ; l'opérateur la
compare à celle de Proxmox (*Nœud › Système › Certificats*) et confirme d'un clic.
La saisie à la main reste en repli. Le fichier du jeton local de l'agent est
l'exception : l'empreinte s'y écrit à la main, sur la machine.

**Les destinations.** Le client sort par la garde d'`egress` (`DialWith`, réseau
local ouvert : c'est le cas normal d'un Proxmox ; le lien-local, qui porte les
métadonnées des hébergeurs, reste fermé) et n'utilise pas de mandataire
d'environnement. La machine Kagu doit joindre le port 8006 de l'hôte.

**Déclarer, modifier, retirer.** `PUT /api/machines/{id}/proxmox` déclare ou
remplace l'hôte (adresse en `https://hôte[:port]` sans chemin, identifiant de
jeton `utilisateur@domaine!nom`, secret, empreinte facultative). **Le jeton
répond à `/version` avant que rien ne s'écrive** : une adresse muette, un
certificat refusé ou un jeton faux répondent `422` (`proxmox.unreachable`,
`proxmox.certificate`, `proxmox.unauthorized`, `proxmox.bad_response`) et la
base ne change pas ; une saisie mal formée répond `422` aussi
(`proxmox.url_invalid`, `proxmox.token_id_invalid`, `proxmox.secret_invalid`,
`proxmox.pin_invalid`), sans appeler l'hôte. La réponse est la fiche de l'hôte
après un premier relevé ; si ce relevé échoue, l'hôte est déclaré et la fiche
dit pourquoi. Redéclarer avec une autre adresse est un autre hôte : ce que
l'ancien avait relevé part. `POST /api/machines/{id}/actions/remove-proxmox`
retire l'hôte (`204`, `404` si la machine n'en porte pas) : un retrait en action
et non en `DELETE …/proxmox`, parce que ce motif recoupe
`DELETE /api/machines/tokens/{id}` et que le multiplexeur de Go refuse deux
motifs dont aucun n'est plus précis. `GET /api/machines/{id}/proxmox` rend la
fiche (`404` sans hôte). Chaque machine de `GET /api/machines` et
`GET /api/machines/{id}` porte un résumé `proxmox` : `declared`, `guests`,
`last_error`, et `hosted` quand la machine est la VM d'un hôte. Journal d'audit :
`machine.proxmox_set` (hôte, identifiant du jeton, épinglé ou non ; **ni
l'adresse complète ni le secret**) et `machine.proxmox_unset`.

**Un hôte reconnu par l'agent.** L'opérateur n'a pas à savoir qu'une machine est un
hôte Proxmox : son agent le voit. Toutes les dix minutes (et au démarrage), il
lit deux fichiers du système, **sans droit particulier et sans lancer de
commande** (`internal/fact/role/detect.go`), et le serveur garde le résultat comme
un **rôle détecté** de la machine (`roles` dans `GET /api/machines` et
`GET /api/machines/{id}` : une liste, `proxmox_ve` et sa version aujourd'hui,
d'autres rôles viendront).

| Signe | Où | Ce qu'il prouve |
| --- | --- | --- |
| `pve-manager` installé | la base de dpkg, `/var/lib/dpkg/status` : un paquet à l'état « installed » | C'est le paquet qui fait un Proxmox VE ; il donne la version |
| `/etc/pve` monté en `fuse` | la table des montages, `/proc/self/mountinfo` | Le système de fichiers du cluster (pmxcfs) tourne |

**Les deux sont exigés.** Un faux positif demande d'écrire dans la base de dpkg
et de monter un système de fichiers : **root**, que le compte de l'agent n'est
pas. Le coût : tant que `pve-cluster` est arrêté (démarrage, arrêt à la main), le
rôle n'est pas vu, et le relevé suivant le retrouve ; une VM ou un conteneur d'un
hôte n'a ni l'un ni l'autre et n'est jamais pris pour un hôte. Une version qui
n'a pas la forme d'une version de paquet n'est pas rapportée (le rôle l'est,
sans version).

Le rapport part dans le signal, section `roles`, **seulement s'il a changé** et
une fois à chaque ouverture du flux, comme les clés SSH ; un rapport **vide**
part aussi, c'est lui qui efface un rôle perdu. Le serveur borne tout (liste
fermée des rôles, pas de doublon, huit au plus, version en caractères de
paquet) et **refuse le rapport entier** s'il en sort (`bad_roles` dans l'en-tête
des sections refusées ; le reste du signal passe, l'ancien reflet reste). Un
changement prévient le direct (sujet `machines`), un rapport identique non.
**La détection ne donne aucun droit, n'active aucun ordre et ne déclare rien** :
elle ne demande pas de droit à l'agent, et l'hôte reste « non déclaré » tant que
l'opérateur n'a pas fourni le jeton.

Sur la fiche d'une machine où Proxmox est reconnu (ou que son rôle annonce) mais
non déclaré, le bloc « À faire » du résumé dit « {product} a reconnu un hôte Proxmox
VE sur cette machine (version …) », explique en une phrase le jeton à créer (rôle
`PVEAuditor`, lecture seule) et propose « Déclarer l'hôte ». La fenêtre s'ouvre avec
l'adresse de la machine sur le port 8006 déjà remplie ; l'identifiant du jeton, son
secret et l'empreinte restent à l'opérateur. Un hôte déclaré dont le dernier relevé
a échoué y dit pourquoi, avec un bouton vers l'onglet Hyperviseur. Une VM d'un hôte
déjà déclaré ne se voit pas proposer d'être un hyperviseur. Une fois l'hôte
déclaré, le relevé est celui d'avant.

**Qui est quelle machine.** Une VM est rapprochée de la machine enrôlée dont le
**nom d'hôte** (`hostname`, relevé par l'agent) est égal à son nom : l'égalité
exacte d'abord, puis, à défaut, une casse différente **si une seule machine
convient** ; deux candidates qui ne diffèrent que par la casse ne rapprochent
rien. La machine de l'hôte n'est jamais sa propre VM. Le rapprochement est
recalculé à chaque relevé ; la machine Kagu elle-même (`local`) peut porter
un hôte comme toute autre. Si deux hôtes montrent une VM de même nom, la
première (par nom de machine) décrit la machine.

**Le jeton d'API.** `GET /api/machines/{id}/proxmox` (l'hôte, ses VM et ses
stockages) est dans la liste fermée de « Comment un agent IA lit Kagu » :
elle ne rend aucun secret, et un test le parcourt clé par clé. Les rôles
détectés passent par `GET /api/machines` et `GET /api/machines/{id}`, déjà dans
la liste. La déclaration et le retrait n'y sont pas : `403` à un Bearer.

**La clé perdue.** `kagu secrets forget` vide le secret de chaque hôte
Proxmox (il ne se relit plus) et dit combien : les hôtes restent déclarés, leur
dernier relevé reste affiché, le relevé suivant échoue en `proxmox.unauthorized`
jusqu'à ce que l'opérateur ressaisisse le jeton.

**Ce qui n'est pas fait.** Aucun ordre à Proxmox **depuis le serveur** (les gestes passent par l'agent de l'hôte, section suivante) ; aucune alerte sur ses VM ou ses
stockages ; pas de consommation (CPU, mémoire, disque réellement utilisés) ; pas
d'historique des relevés ; pas de découverte d'une grappe par ses nœuds (un hôte
est déclaré par l'adresse d'un seul nœud, l'API de la grappe est la même) ; pas
de Proxmox Backup Server.

## Comment un hôte Proxmox agit

Premiers gestes d'écriture sur Proxmox, tous **réversibles**, faits **par l'agent
de l'hôte** et non par le serveur (décision 18, `23-direction.md`) : démarrer,
arrêter proprement, prendre un instantané, supprimer un instantané qu'il a pris.
Le jeton d'API Proxmox du serveur reste en lecture seule (`PVEAuditor`) : le
serveur n'a **jamais** de jeton d'écriture.

| Ordre | Droit | Ce que l'agent fait |
| --- | --- | --- |
| `proxmox.vm.start` | `proxmox.power` | `POST …/status/start` sur une VM arrêtée |
| `proxmox.vm.shutdown` | `proxmox.power` | `POST …/status/shutdown` sur une VM en marche : arrêt ACPI, **sans** `forceStop` ni délai donné |
| `proxmox.vm.snapshot` | `proxmox.snapshot` | `POST …/snapshot` avec le seul `snapname` `kg-AAAAMMJJ-HHMMSS` (UTC) tiré par l'agent : sans état de mémoire, sans description |
| `proxmox.vm.snapshot_delete` | `proxmox.snapshot` | `DELETE …/snapshot/<nom>`, seulement si le nom est exactement de la forme ci-dessus et qu'il existe sur l'invité |

Paramètres (`agentwire.ProxmoxGuestParams`) : `vmid` (100 à 999999999), `type`
(`qemu` ou `lxc`), et `snapshot` pour la suppression seule. Lecture stricte : un
champ inconnu, un numéro faux ou un nom d'instantané sur un autre ordre est
`bad_order`. **Il n'existe aucun ordre** pour un arrêt forcé, un redémarrage, un
retour en arrière ni la suppression d'une VM, et un test garde la liste des
appels que l'agent fait à Proxmox (quatre gestes, jamais `stop`, `reset`,
`rollback`, `vmstate`).

**Le jeton local.** Un jeton d'API Proxmox que root pose **sur l'hôte** par
`sudo kagu agent proxmox-token` (décision de Lucas du 26/11/2026, #902 ;
`internal/edge/agent/proxmox_setup.go`). Ce qu'il crée vit une fois, dans
`internal/fact/machine/proxmox.go` :

| Quoi | Valeur |
| --- | --- |
| Rôle | `KaguAgent` : `VM.PowerMgmt`, `VM.Snapshot`, plus `VM.Audit`, en lecture seule, que l'API exige pour lire l'état d'un invité et ses instantanés ; rien d'autre (un test tombe sur un privilège en trop ou en moins). Un rôle déjà là est remis à ces privilèges (`role modify`) |
| Compte | `kagu-agent@pve`, qui ne sert qu'au jeton ; un rôle du compte ailleurs que sur `/vms` (une pose à la main d'avant, sur `/`) est retiré |
| Droit | le rôle sur `/vms`, pas sur `/` |
| Jeton | `kagu-agent@pve!agent`, `--privsep 0` : les droits du compte, et eux seuls. Un jeton déjà là est remplacé (son secret n'est lisible nulle part) |
| Fichier | `proxmox.json` dans l'état de l'agent, voir plus bas |

La commande lit d'abord ce qui existe (`pveum … list`) et l'empreinte du
certificat de `https://127.0.0.1:8006` (`tlsinspect`), dit le plan, demande
`[o/N]` (R-DROIT-8 : `--yes` ne vaut que sans terminal), puis pose, et relance
l'agent : il juge ses droits à l'ouverture du flux et redit `proxmox.*`
exerçable. Elle refuse hors d'un hôte Proxmox VE, sans root, et sans
`proxmox.power` ni `proxmox.snapshot` dans la politique (le prochain `grant` ou
`revoke` retirerait le jeton). `grant` d'un droit `proxmox.*` sur un hôte sans
fichier dit la commande. `revoke` du dernier des deux (ou `grant --set
observe`) retire le jeton, le compte, le rôle et le fichier, dans le plan des
prérequis (`planProxmoxToken`), dit avant la question. Le secret :

| Où | Règle |
| --- | --- |
| Fichier | `proxmox.json` dans l'état de l'agent, `0600`, au compte de l'agent : `{"token_id","secret","fingerprint"}`. Un champ inconnu, un fichier de plus de 4 Kio, lisible d'un autre compte ou qui est un lien sortant de l'état est refusé (`os.Root`) |
| Pose | lu sur la sortie de `pveum user token add --output-format json`, gardé en mémoire, jugé comme l'agent le juge, écrit d'un coup : jamais en argument de commande, jamais à l'écran ni dans le journal du système (la trace dit le rôle, le compte, le jeton et le fichier) ; une sortie illisible n'entre pas dans le message d'erreur |
| Serveur | ne le voit jamais : ni dans un ordre, ni en base, ni dans l'API, le journal ou l'audit |
| Agent | l'envoie dans l'en-tête `Authorization` seulement ; ni journal, ni résultat d'ordre, ni message d'erreur ne le portent (un test relit tout) |

**Le certificat.** Celui de Proxmox est auto-signé : l'agent parle à
`https://127.0.0.1:8006` et le juge **par l'empreinte SHA-256 du fichier, seule**
(la même vérification que le relevé du serveur, `proxmox.PinnedTLSConfig`). Sans
empreinte valide l'agent ne se connecte pas : il n'y a **aucun
`InsecureSkipVerify` sans empreinte**. Une empreinte fausse arrête la connexion
avant que le jeton ne parte. Aucune redirection n'est suivie, aucun mandataire
d'environnement.

**Ce que l'agent vérifie, dans l'ordre**, avec ses propres appels à l'API (le
relevé du serveur peut dater de cinq minutes) : le droit du genre ; les
paramètres ; le fichier du jeton (`proxmox_token_missing`, `_unsafe`,
`proxmox_pin_missing`, refus avant tout appel) ; puis, une fois l'ordre accepté,
l'invité existe et est de la sorte demandée (`proxmox_guest_missing`) ; ce n'est
pas un modèle (`proxmox_template`) ; son état convient, démarrer demande
`stopped`, arrêter `running` (`proxmox_state_mismatch`) ; pour la suppression,
l'instantané est de ce produit (`proxmox_snapshot_not_ours`) et présent
(`proxmox_snapshot_missing`). Chaque refus laisse Proxmox intact (état
« refusé »). Puis la **tâche** : l'agent suit l'UPID jusqu'à son code de sortie
(`OK` ou `WARNINGS…` : fait ; autre : `proxmox_task_failed` avec le code), borné
à dix minutes (`proxmox_task_timeout` : la tâche peut courir encore, l'agent ne
sait pas l'annuler et ne force rien). Le résultat dit l'issue réelle, pas
« accepté ». Sortie : `task <UPID>` puis `started|shutdown qemu/105`, ou
`snapshot qemu/105 kg-…`, `snapshot_deleted qemu/105 kg-…`. Un transport en échec
est `proxmox_unreachable`, `proxmox_certificate` ou `proxmox_unauthorized` (401,
403), tout autre statut `proxmox_bad_response`.

**Ce que le serveur fait.** `POST /api/machines/{id}/proxmox/guests/{vmid}/actions/{start|shutdown|snapshot|snapshot-delete}`
(`{id}` : la machine qui porte l'hôte ; corps `{}`, ou `{"snapshot":"kg-…"}` pour
la suppression). Ce sont **quatre routes explicites**, pas un joker : chacune
est la route d'un verbe d'un jeton d'API (`proxmox.vm.start`, `.shutdown`,
`.snapshot`, `.snapshot_delete`, « Les verbes d'un jeton en écriture »), et
tout autre mot reste un `404`. Un jeton `write` qui porte le verbe passe par
le même handler, les mêmes refus et le même audit ; sinon `403`. Il refuse
**avant d'envoyer**, sans rien écrire :

| Refus | Cause |
| --- | --- |
| `404` | hôte non déclaré, geste inconnu (`stop`, `reboot`… : aucune route), numéro illisible |
| `409 machine.no_agent`, `machine.offline`, `action.right_missing` | comme tout ordre : pas d'agent actif, hors ligne, droit rapporté absent |
| `409 proxmox.guest_unknown` | l'invité n'est pas dans le dernier relevé |
| `409 proxmox.guest_template` | un modèle |
| `409 proxmox.state_mismatch` | démarrer une VM qui n'est pas arrêtée, arrêter celle qui n'est pas en marche |
| `409 proxmox.self_target` | **arrêter** l'invité rapproché de la machine `local`, celle qui porte ce serveur |
| `422 proxmox.snapshot_invalid` | un nom d'instantané qui n'est pas `kg-AAAAMMJJ-HHMMSS` |
| `422 proxmox.guest_invalid` | numéro hors de la plage de Proxmox |

Sinon le run est écrit dans `action_runs` et l'événement `action.order` au
journal d'audit **avant l'envoi** (« Comment un ordre part et revient »), puis
`machine.proxmox_guest` (geste, numéro, sorte, run ; acteur : l'opérateur, ou
`api:<id>` avec `on_behalf_of` pour un jeton) ;
la réponse est le run (`201` ; un jeton reçoit le contrat des verbes, `200`). Quand le run réussit, le serveur relit l'hôte
(le suivi vit avec `serve`). L'interface suit le run par le direct. Le serveur
ne sait **pas** qu'une VM est la sienne si le nom d'hôte de l'invité n'est pas
celui de la machine `local` (rapprochement, « Comment un hôte Proxmox se
lit ») : `proxmox.self_target` ne couvre que ce cas.

**Les instantanés à supprimer.** Le relevé ne liste pas les instantanés (le jeton
du serveur ne fait que lire l'hôte). Chaque invité de `GET
/api/machines/{id}/proxmox` porte `own_snapshots` : les noms créés par un ordre
réussi, moins ceux qu'un ordre réussi a supprimés, lus dans les 500 derniers
ordres de snapshot de l'hôte. Un instantané supprimé dans Proxmox reste proposé
jusqu'à ce que l'agent le refuse (`proxmox_snapshot_missing`), un instantané pris
hors de ce produit n'est jamais proposé.

**Ce que ça coûte.** Le rôle limite le jeton aux privilèges `VM.PowerMgmt` et
`VM.Snapshot`, **pas aux gestes** : Proxmox n'a pas de privilège « arrêter
proprement seulement ». Un jeton volé, ou un agent compromis (le fichier est à
son compte), peut **couper de force ou redémarrer** les VM de l'hôte et
**supprimer n'importe quel instantané**, ceux de l'opérateur compris. C'est
l'agent qui s'en abstient, pas Proxmox. La limite tient à la lisibilité du
fichier (`0600`) et à l'agent qui n'obéit qu'à des ordres signés. `VM.Audit` est
ajouté au rôle pour lire l'état d'une VM : lecture seule. Le droit ne se
propose que si le rôle `proxmox_ve` est détecté (une machine neuve l'obtient
en ré-enrôlant la machine une fois enrôlée), et le serveur ne l'impose pas.

**Ce qui n'est pas fait.** Pas de retour en arrière, de redémarrage, d'arrêt
forcé, de suppression d'invité ni d'instantané qui garde la mémoire ; pas
d'ouverture de ces ordres aux jetons d'API (chantier à part) ; commandes
`pveum` non éprouvées sur un vrai Proxmox.

## Comment un pare-feu se lit

Un module **générique** : l'interface et l'API ne parlent d'aucune marque, seul
le **connecteur** (`internal/fact/firewall/opnsense`) connaît l'API d'OPNsense. Un
autre pare-feu ajoute son genre (`firewall.Kind…`) et son connecteur, sans
toucher à la page. L'opérateur déclare un pare-feu (Paramètres › Modules, puis la page « Pare-feu » qui entre au menu avec le premier) ;
Kagu lit sa version, ses interfaces, ses règles, ses baux DHCP et ses
passerelles, pour l'opérateur et pour les agents IA (jeton d'API, donc
mcp-maison). **Lecture seule** : aucun ordre n'est donné au pare-feu, aucune
alerte ne naît d'un relevé. Un pare-feu n'est lié à aucune machine.

| Acteur | Ce qu'il fait |
| --- | --- |
| L'opérateur | Déclare, redéclare, retire (assistant en quatre étapes ; retrait par confirmation en ligne). Seul à écrire : les routes d'écriture ne sont pas dans la liste fermée d'un jeton |
| `firewall.Service` | Vérifie la paire de clés auprès du pare-feu **avant** d'écrire, journalise, relit toutes les cinq minutes (boucle de `serve`) |
| Le connecteur | Parle à l'API, en `GET` seulement, et rend un `firewall.Snapshot` indépendant du constructeur |
| Un agent IA | Lit les six `GET` par son jeton, sans clé ni empreinte |

**Ce qui est lu (OPNsense).** Points d'accès retenus, tirés de la documentation
(`docs.opnsense.org/development/api`) et des contrôleurs de `opnsense/core`, tous
en `GET`, authentifiés par HTTP Basic (clé et secret de l'utilisateur d'API) :

| Appel | Ce qu'on en garde | Privilège demandé (nom OPNsense, en anglais) |
| --- | --- | --- |
| `/api/diagnostics/system/system_information` | La version : `versions[0]` (« OPNsense 25.1.6-amd64 »). La plus petite lecture qui exige une paire valide : la déclaration s'en sert | `Lobby: Dashboard` |
| `/api/interfaces/overview/interfacesInfo` | Par interface assignée : identifiant, carte, description (le **rôle** : WAN, LAN…), adresse IPv4 sinon IPv6, état | `Status: Interfaces` |
| `/api/firewall/filter/searchRule` | Les règles écrites par l'opérateur : interface, action, sens, protocole, source, destination, ports, description, activée | `Firewall: Rules [new]` |
| `/api/routes/gateway/status` | Par passerelle : nom, adresse, état (`none` = en ligne, `down` = hors ligne, `delay`/`loss` = dégradée), délai, perte ; `~` = non sondée | `System: Gateways` |
| `/api/dnsmasq/leases/search`, `/api/kea/leases4/search`, `/api/dhcpv4/leases/searchLease` | Les baux DHCP du serveur que le pare-feu fait tourner (dnsmasq, Kea, ou le greffon ISC d'un OPNsense plus ancien) : adresse, MAC, nom d'hôte, interface, réservé ou non, échéance | **Un seul**, celui du serveur DHCP : `Services: Dnsmasq DNS/DHCP: Settings` ou `Services: DHCP: Kea(v4)`. L'assistant ne propose pas ISC (voir plus bas) |

Un serveur DHCP absent (`404`) ou non couvert par le privilège (`403`) n'a rien à
dire ; si aucun ne répond et qu'un a refusé, le relevé est refusé
(`firewall.unauthorized`). Aucun appel d'écriture n'existe : pas de `POST`, pas
d'`add`, `del`, `set`, `toggle`, `apply`, `revert`, `reconfigure`. Un test le garantit
(`TestSource_HasNoWritingCallToOPNsense`, `TestRead_OnlyEverSendsGETsToTheReadingEndpoints`),
et l'interface `firewall.Connector` n'a aucune méthode d'écriture.

**L'export de la configuration** (B3, #371) est un neuvième `GET`, hors du
relevé : il n'entre ni dans `firewall.Snapshot` ni dans `firewall.Connector`, mais
dans `firewall.Exporter`, que seul un connecteur qui sait l'exporter implémente.

| Appel | Ce qu'on en garde | Privilège demandé (nom OPNsense, en anglais) |
| --- | --- | --- |
| `/api/core/backup/download/this` | Le `config.xml` tel que le pare-feu le livre : **la dernière version enregistrée** de sa configuration (celle que Système → Configuration → Sauvegardes télécharge), pas l'état en mémoire. Le corps doit contenir `<opnsense` (sinon `firewall.bad_response`) ; 64 Mio au plus | `Diagnostics: Configuration History` (`page-diagnostics-configurationhistory`, motif `api/core/backup/*`) |

Un `403` sur cet appel, alors que les relevés passent, est le privilège
manquant : `firewall.export_forbidden`, dont le texte nomme le libellé exact. Un
`401` reste `firewall.unauthorized` (la paire est fausse). Le fichier contient
des secrets (empreintes de mots de passe, clés VPN, certificats) : il ne se
journalise ni ne s'affiche, il n'existe qu'en mémoire du serveur avant d'être
chiffré (« Une configuration de pare-feu », sous « Comment une sauvegarde se fait »).

**Le coût, dit franchement.** OPNsense n'a **pas de privilège en lecture seule**
pour ces pages : celui qui ouvre `searchRule` ouvre aussi l'ajout et la
suppression de règles. L'utilisateur d'API créé pour Kagu **pourrait donc
écrire** si quelqu'un détenait sa clé. Kagu ne fait que lire, mais la clé
se garde comme un secret (chiffrée dans la base, jamais rendue). Les noms de
privilèges sont ceux d'OPNsense, **affichés en anglais même en interface
française** (ils ne sont pas dans son catalogue de traduction). **Non vérifié sur
un OPNsense réel** : les formes de réponse viennent de la documentation et des
sources ; les tests jouent un faux serveur.

**Les gestes dans OPNsense, et d'où viennent leurs libellés.** L'assistant
construit chaque lien depuis l'origine de l'adresse saisie (hôte et port ; ni
chemin ni identifiants) et ouvre la page dans un autre onglet. Tout est relevé
dans les sources d'OPNsense (`opnsense/core`, étiquettes `26.1` et `26.7`) :

| Quoi | Où | Source |
| --- | --- | --- |
| Le chemin de la page des utilisateurs, `/ui/auth/user` | Menu *System › Access › Users* | `Core/Menu/Menu.xml` |
| Les **libellés de menu et de champ** | **Dans la langue de l'interface Kagu** (français ou anglais) : `Système : Accès : Utilisateurs`, `Système : Gestion des certificats : Certificats`, champs `Nom d'utilisateur`, `Mot de passe`, `Privilèges`, onglet `Clés Api`, bouton `Créer et télécharger la clé API pour cet utilisateur`, puis `Oui`. Catalogues : `firewall.menu_*`, `firewall.label_*` | Traductions officielles d'OPNsense : dépôt `opnsense/lang`, `fr_FR.po` (étiquette `26.1`, msgid `Users`, `Access`, `Trust`, `Certificates`, `Privileges`, `Username`, `Password`, `ApiKeys`, `Create and download API key for this user`, `Yes`) ; vues `views/OPNsense/Auth/user.volt` |
| La clé | Sur la ligne de l'utilisateur, bouton « Create and download API key for this user », puis confirmation ; le fichier téléchargé s'appelle `<hôte>_<utilisateur>_apikey.txt` et porte `key=` et `secret=` ; les clés créées se listent dans l'onglet `ApiKeys` | `views/OPNsense/Auth/user.volt` |
| Les **noms de privilèges** : `Lobby: Dashboard`, `Status: Interfaces`, `System: Gateways` | **En anglais, tels que le champ « Privilèges » les affiche** : `PrivField` rend le `<name>` de chaque `ACL.xml` sans le traduire, et aucun n'est dans `fr_FR.po` | `Core/ACL/ACL.xml` ; `Auth/FieldTypes/PrivField.php` |
| `Firewall: Rules [new]` | Idem. Existe en `26.1` et `26.7` (en `25.7`, la même page s'appelait `Firewall: Automation: Filter`) | `Firewall/ACL/ACL.xml` |
| `Services: Dnsmasq DNS/DHCP: Settings` (couvre `api/dnsmasq/*`, donc les baux), `Services: DHCP: Kea(v4)` (couvre `api/kea/leases4/*`) | Idem. **Un seul des deux**, selon le serveur DHCP : Dnsmasq par défaut dans la configuration d'un OPNsense neuf (`config.xml.sample`, section `dnsmasq` avec `dhcp_ranges`, depuis `25.7`), sinon Kea | `Dnsmasq/ACL/ACL.xml`, `Kea/ACL/ACL.xml` ; `config.xml.sample` |
| **`Services: ISC DHCPv4: Leases` n'est plus proposé** | ISC DHCP n'est plus dans le cœur depuis `26.1` : `api/dhcpv4/leases/*` et « Status: DHCP leases » ont disparu de `opnsense/core`. Le privilège n'existe que si le greffon `os-isc-dhcp` est installé ; sans lui, OPNsense ne l'offre pas dans la liste, d'où « No results matched ». Le connecteur lit encore ce point d'accès en repli, pour un OPNsense plus ancien | `opnsense/plugins`, `net/isc-dhcp/…/DHCPv4/ACL/ACL.xml` ; `opnsense/core` `25.7` (`DHCPv4/Api/LeasesController.php`), absent en `26.1` |

L'assistant dit aussi que l'utilisateur est **dédié** à Kagu (jamais un
compte existant) et que l'adresse est **celle par laquelle la machine Kagu
joint** OPNsense. Les menus suivent la langue de l'interface Kagu, pas
celle du compte OPNsense : un OPNsense réglé dans l'autre langue montre d'autres
mots. Les pages ne s'ouvrent que si l'adresse saisie est celle que le
navigateur de l'opérateur atteint aussi.

**Tester l'accès, et l'empreinte du certificat.** `POST /api/certificate/inspect`
(`{url}`, composant `internal/kit/tlsinspect`, réservé à l'opérateur : pas dans la
liste d'un jeton) joint l'adresse **depuis le serveur, sans clé** : un handshake
TLS, aucune requête HTTP. Joignable ou non, la réponse est un `200` ; une adresse
mal formée est refusée (`certificate.url_invalid`).

| `outcome` | Sens | Ce que l'assistant dit |
| --- | --- | --- |
| `trusted` | Le magasin du système reconnaît le certificat pour cet hôte | « L'adresse répond et son certificat est reconnu » ; rien à confirmer |
| `untrusted` | Joint, certificat non reconnu (auto-signé, autorité inconnue, autre nom) | L'empreinte SHA-256 relevée (`fingerprint`, hexadécimal), affichée par paires ; l'opérateur la compare à celle d'OPNsense (ou de Proxmox), puis **confirme d'un clic** : elle devient l'empreinte épinglée. La saisie à la main reste en repli |
| `unreachable` + `cause` | `timeout` (filtrage : règle de pare-feu manquante, mauvaise interface), `refused` (rien n'écoute sur ce port), `unresolved`, `no_route`, `forbidden` (lien-local), `not_tls` (port http) | Une phrase par cause |

**Le coût, dit franchement.** Relever l'empreinte par le réseau, c'est faire
confiance à ce que l'adresse présente *à cet instant* : seule la comparaison par
l'opérateur avec l'empreinte affichée dans OPNsense prouve que c'est le bon
appareil. Le même traitement vaut pour l'hôte Proxmox (étape Certificat de
« Déclarer l'hôte Proxmox ») ; l'empreinte du fichier du jeton de l'agent
Proxmox local reste une saisie hors de l'application (fichier sur la machine).

**Clés et jetons relus.** Le serveur ne rend jamais une clé ou un identifiant
de jeton en entier : `api_key_hint` (pare-feu) et `token_id_hint` (hôte Proxmox)
portent leurs **quatre premiers caractères** (`AbCd…`, `credential.Mask`).
Le récapitulatif de l'assistant et les fiches font de même. Une modification
redemande donc la clé (ou l'identifiant) **avec** son secret : le champ est vide,
le début enregistré est rappelé sous le champ. Un jeton d'API ne voit même pas ce
début pour un pare-feu.

**Le transport.** HTTPS seulement. Sans empreinte, le magasin du système juge le
certificat ; avec une empreinte SHA-256 (la ligne d'openssl se colle telle
quelle), **elle seule** juge (un OPNsense livre un certificat auto-signé). Aucune
redirection n'est suivie (elle enverrait la paire ailleurs) ; pas de mandataire
d'environnement ; le réseau local est admis, le lien-local non (garde `egress`).
Chaque appel est borné à 20 s et 8 Mio, un relevé entier à 2 minutes, la
déclaration à 30 s. Chaque texte est coupé à 256 octets ; plus de 500 interfaces,
10 000 règles, 20 000 baux ou 200 passerelles est une réponse refusée.

**Déclarer.** `POST /api/firewalls` crée, `PUT /api/firewalls/{id}` redéclare (le
secret se ressaisit), `DELETE /api/firewalls/{id}` retire. Le serveur normalise
(adresse `https://hôte[:port]`, empreinte en minuscules), puis interroge la
version avec la paire : une paire fausse ou une adresse muette n'écrit rien. Un
premier relevé part tout de suite ; s'il échoue, le pare-feu reste déclaré et sa
fiche dit pourquoi. Refus à clé : `firewall.name_invalid`, `name_taken` (409),
`kind_invalid`, `url_invalid`, `key_invalid`, `secret_invalid`, `pin_invalid`,
`too_many` (409), et les quatre de l'API : `unreachable`, `certificate`,
`unauthorized` (`401`/`403`), `bad_response` (statut inattendu, réponse qui n'est
pas celle de l'API, plus de 8 Mio).

**Lire.** `GET /api/firewalls` (liste et compteurs), `/{id}` (la fiche et ses
passerelles), `/{id}/rules`, `/{id}/interfaces`, `/{id}/leases`, `/{id}/flows`
(la grille « qui parle à qui », voir plus bas). Chaque relevé
rappelle `last_read_at` et `last_error`. Un relevé qui échoue **ne remplace
rien** : la fiche garde le dernier relevé réussi et dit la raison (`last_error`) ;
le suivant, réussi, l'efface. Un secret vidé par la perte de `secret.key`
(`kagu secrets forget`) est lu comme une paire refusée : le pare-feu reste
déclaré, l'opérateur ressaisit le secret. Le direct publie le sujet `firewalls`.

**La fiche.** Deux onglets, `/pare-feu/{id}` (Résumé) et `/pare-feu/{id}/flux`
(Qui parle à qui). Le Résumé, de haut en bas :

| Bloc | Ce qu'il montre | D'où ça vient |
| --- | --- | --- |
| Quatre tuiles | Version et adresse de l'API ; dernier relevé et son état ; passerelles (en ligne sur le total, coupées, à surveiller) ; règles actives (passantes, bloquantes, éteintes). Chaque tuile mène à son bloc (`#connexion`, `#passerelles`, `#regles`) | `GET /{id}`, `/rules` |
| Passerelles | Une pastille par passerelle : état, adresse, délai et perte (« non sondée » sinon) | `GET /{id}` |
| Interfaces | Une carte par zone : nom, réseau, état (le trait de gauche), nombre de règles et de bloquantes. Un clic ouvre le groupe de règles de la zone | `GET /{id}/interfaces`, `/rules` |
| Règles | Groupées par interface, **repliées**. Recherche (description, adresses, ports, protocole) et filtres Toutes / Passantes / Bloquantes / Désactivées, chacun avec son compte ; chercher ou filtrer ouvre les groupes qui répondent. Les règles sans interface (flottantes) ont leur groupe | `GET /{id}/rules` |
| Baux DHCP | Un bail dont **la carte réseau (MAC) ou l'adresse** est celle d'une machine de Kagu nomme cette machine, avec un lien vers sa fiche ; sinon un tiret. Deux machines qui se disputent l'adresse : rien n'est dit | `GET /{id}/leases` (`machine: {id, name}` ou `null`), `firewall.MatchMachine` |
| Connexion | Repliée : connecteur, adresse, version, clé (**quatre premiers caractères**, `api_key_hint`), dernier relevé, certificat. Le secret n'y est jamais | `GET /{id}` |

**Qui parle à qui.** La grille se lit dans un **modèle des échanges** que
chaque connecteur remplit, indépendant du constructeur (`internal/fact/policy`) :
des **zones** (une par interface, plus le pare-feu lui-même et Internet), des
**objets** (`any`, `self`, une zone entière, une adresse, un bloc, un groupe nommé) et des **règles** « de → vers : quoi, pourquoi » (`Rule` : `From`, `To`,
`What` = protocole et ports, `Why` = la description, `Effect` = `allow` ou
`deny`). `opnsense.Policy` traduit le relevé vers ce modèle (`firewall.Service.Policy`, choisi par genre) ; `Model.Grid()` bâtit la grille : une ligne par zone de départ,
une colonne par zone d'arrivée, une case = les règles actives de l'une vers l'autre.
**Une case sans règle est une case vide : refusé.** Rien n'est stocké : la grille se
recalcule à chaque lecture depuis les règles du dernier relevé (aucune migration).

| Règle de traduction (OPNsense) | Effet |
| --- | --- |
| Une interface = une zone ; celle qui porte une adresse **publique** est la zone Internet (sinon, une zone Internet est ajoutée à part) | Le réseau d'une zone est le bloc de l'adresse de l'interface |
| `(self)`, `<interface>ip`, l'adresse même de l'interface | Le pare-feu |
| Le nom d'une interface | Tout son réseau |
| Une adresse ou un bloc | La zone dont le réseau le contient (le plus précis) ; le pare-feu si c'est son adresse ; Internet si le bloc est public ; **inconnu** si privé et hors zones |
| `any` en destination | Toutes les zones sauf celle de départ (le trafic d'une zone vers elle-même ne passe pas par le pare-feu) |
| Une règle sur plusieurs interfaces (`lan,opt1`) | Une règle du modèle par zone de départ |
| « Tout sauf » (source ou destination niée) | Le connecteur marque la cible `!` (`source_not`, `destination_not` de `searchRule`) ; la destination niée couvre toutes les zones sauf la sienne |

**Ce que la grille ne fait pas.** L'**ordre d'évaluation n'est pas rejoué** : une
règle de refus placée avant une règle passante est montrée dans la même case (en rouge), sans
dire laquelle l'emporte. Les règles **éteintes** ne comptent pas (leur nombre est dit). Sont **non placées**, donc à part sous la grille : les règles flottantes (sans interface), les règles sortantes (`direction: out`) et celles qui visent un **alias** (le connecteur ne lit pas les alias : un appel et un privilège de plus, à décider). Lecture seule : l'écriture de règles
depuis Kagu, plus tard, partira de ces mêmes types (`internal/fact/policy`).

**Audit.** `firewall.create`, `firewall.update`, `firewall.delete` passent au
journal, avec l'hôte de l'API, le connecteur et « empreinte épinglée oui/non » ;
**ni la clé ni le secret**. Les relevés, réussis ou non, n'y sont pas (ils vont
au journal du serveur, sans secret).

**Ce qui n'est pas fait.** Aucun ordre au pare-feu ; aucune alerte ; pas de
journal de filtrage ni de trafic ; pas d'historique des relevés ; pas de règles
générées automatiquement par OPNsense ; pas de second connecteur ; le plan de
suppression d'une machine ne compte pas les pare-feu (aucun lien).

## Comment un ordre part et revient

Un **ordre** agit sur une machine ; une **commande d'observation** la lit.
Les deux passent par le flux de l'agent, pas par la même porte. La liste est
fermée et vit dans le protocole (`agentwire.Kind`) : jamais une chaîne shell.

| | Commandes d'observation | Ordres |
| --- | --- | --- |
| Genres | `logs`, `logs_stop`, `probes`, `image_checks` (noms figés par les agents installés) | `agent.ping` : il ne change rien et prouve le chemin ; `backup.receive` et `backup.prune`, les ordres longs de la sauvegarde (« Comment une sauvegarde se fait »). `agent.update`, l'ordre long qui change le binaire de l'agent (« Comment un agent se met à jour »). `docker.deploy` et `docker.update`, les ordres longs du déploiement, et `docker.stop`, `docker.start`, `docker.remove`, `docker.purge`, `docker.health` (T09-16), ceux d'un service déployé (« Comment un service se déploie »). `backup.produce`, l'ordre long qui fait produire une sauvegarde par la machine elle-même (voir plus bas). Les autres gestes (`files.write`…) viendront avec #153 étape 5 |
| Sur le fil | un événement SSE à leur nom, au contenu typé (`agentwire.Command`) | l'événement `order` : le corps JSON tel qu'il a été signé, sa signature, l'empreinte de la clé |
| Signées | **non** : elles ne font que lire, et ne partent que du serveur qui tient le flux | **oui**, Ed25519, par `server.key` |
| Écrites avant l'envoi | non | oui : le run dans `action_runs`, l'événement `action.order` au journal d'audit |
| Droits | `observe`, toujours là | celui de son genre (`agentwire.Spec.Right`), appliqué par l'agent ; et, pour deux genres, les ancres de confiance locales (« Les ancres de confiance locales ») |

1. **L'opérateur demande** : `POST /api/machines/{id}/actions/ping`, bouton
   « Éprouver l'agent » de la carte Ordres de la fiche. Refus, sans rien
   écrire : `404` machine inconnue, `409 machine.no_agent` sans agent actif,
   `409 action.right_missing` quand l'agent a rapporté ses droits sans celui
   de l'ordre, `409 action.machine_offline` sans flux ouvert,
   `409 action.agent_outdated` (« Mettre à jour l'agent ») quand l'agent n'a
   pas annoncé le genre de l'ordre à ce numéro, ou parle encore le protocole 2
   et que l'ordre n'est pas `agent.update` (R-B2-8). Tous les ordres passent
   par ce même jugement (`action.Service.send`), avant que rien ne soit écrit,
   signé ni mis en file.
2. **Le serveur écrit le run**, état `queued`, et prend dans la même
   transaction le **rang** suivant de l'agent (`agents.last_order_seq`, qui ne
   recule jamais, même quand les runs sont purgés ; un agent révoqué entre-temps
   n'en reçoit pas). Puis l'événement `action.order` (acteur, genre, machine,
   agent ; l'objet est le run, nommé par sa machine). `requested_by` recopie
   l'acteur (`operator:<session>`, `api:<jeton>`), `requested_by_label` son
   nom lisible à cet instant (le compte, le nom du jeton) : c'est lui que
   « Demandé par » montre, jamais l'identifiant de la session.
3. **Il scelle, puis signe.** Un ordre qui porte un secret (`Spec.CarriesSecret` :
   les genres déclarés `WithSecret`) voit son champ `secret` **scellé pour
   l'agent** (`agentwire.SealSecret`) : boîte scellée anonyme HPKE (RFC 9180 ;
   clé éphémère X25519, HKDF-SHA256, ChaCha20-Poly1305) pour la moitié publique
   X25519 que l'agent a tirée à l'enrôlement (`agents.seal_public_key`). Qui
   termine TLS entre l'agent et `serve` (proxy de la machine Kagu, CDN,
   inspection d'entreprise) n'y lit ni `.env` ni mot de passe (R-D3-10). Le
   scellement vient **avant** la signature : elle couvre les octets qui
   voyagent, champ scellé compris. Deux faits, deux refus `409`, avant que rien
   ne soit écrit, dans cet ordre : l'agent n'annonce pas `sealed_secret@1`
   → `action.agent_outdated` (« Mettre à jour l'agent ») ; il l'annonce mais
   le serveur n'a pas sa clé de scellement (`agents.seal_public_key` nulle :
   enrôlé avant R-B1-18) → `action.agent_unsealed` (« Ré-enrôler la machine »).
   Les deux portes sont uniques : `agentwire.SealSecret` et `OpenSecret` sont
   les seules à importer `crypto/hpke` (un vecteur fixe tient la forme de la
   boîte ; `TestOneDefinition_SealingLibrariesHaveOneHome` tient l'import).
   Coût :
   l'ordre grossit d'un tiers environ (base64) plus 48 octets ; le secret reste
   borné à 64 Kio en clair (`agentwire.MaxSecretBytes`). La moitié privée vit
   dans `identity.json` de l'agent (`seal_private_key`, `0600`) ; un agent
   ré-enrôlé tire une autre paire : un ancien champ ne s'ouvre plus chez lui.
   **Risque restant** (ARB-24 §5) : un binaire d'agent d'avant T04-11 posé à la
   main relit `identity.json` sans connaître `seal_private_key` et l'efface à
   sa première réécriture ; remis à jour, il annonce `sealed_secret@1` sans
   clé, et chaque ordre à secret finit `bad_order` jusqu'au ré-enrôlement.
   Échec fermé, remède connu, rare.
   **Il signe** le corps `{v, run_id, machine_id, agent_id, kind, params,
   secret, not_after, seq, actor, level}` (enveloppe v2, `v` vaut 2) avec
   `server.key`, précédé de l'étiquette `<brand.ID>-order/v2`
   (`kagu-order/v2`) et d'un octet nul : la signature d'un ordre ne vaut
   pour rien d'autre. `actor` recopie `requested_by` ; `level` vaut 0 tant
   que les gestes ne portent pas de niveau. `not_after` vaut l'instant plus
   2 min (`action.OrderLifetime`). **L'exception v1** : vers un agent du
   protocole 2, `agent.update` part dans l'enveloppe d'avant
   (`agentwire.OrderBodyV1`, sans `v`, `actor` ni `level`), sous l'étiquette
   `kagu-order/v1`, la seule qu'il sait lire ; tout autre ordre vers lui
   est refusé à l'étape 1. Le protocole est celui que la session a lu à
   l'ouverture du flux : un ordre signé v2 pour un agent revenu entre-temps en
   protocole 2 est refusé par lui. L'exception disparaît à la version
   suivante.
4. **Il marque le run `sent`, puis le pousse** sur le flux : la réponse de
   l'agent trouve toujours un run envoyé. Un flux tombé ou une file pleine :
   le run finit `failed`, raison `undelivered`. L'API rend le run (`201`).
5. **L'agent juge**, par `judge.Judge` (`internal/wire/judge`, le seul juge
   d'un ordre signé, qui reçoit la politique avec ses clés du serveur
   acceptées, `Policy.ServerKeys`, les échues déjà retirées par l'agent, et
   ne lit aucun fichier), plus l'agent visé et le rang, qu'il juge lui-même à
   leur place. Dans cet ordre, il refuse au premier écart : il accepte une
   clé du serveur au moins (`server_key_missing`) ; la signature est de l'une
   d'elles, sur ces octets, sous l'étiquette v2 seule, vérifiée avant de lire un
   champ (`bad_signature` : un corps v1 signé sous la sienne ne passe pas) ;
   le corps se lit **strictement** et porte `v: 2` (`bad_order` sans `v` ou
   d'une autre version, voir « Le registre des genres » plus bas) ; il vise cette machine (`wrong_machine`) et
   cet agent : un ordre fait pour l'agent d'avant un ré-enrôlement est refusé
   (`wrong_agent`) ; il n'est pas périmé (`expired`) ; son rang dépasse
   strictement le dernier exécuté (`replayed`) ; son genre est connu
   (`unknown_kind`, même signé : un genre hors du registre n'existe pas) ; son
   fichier porte le droit du genre (`right_missing:<droit>`) ; ses paramètres et
   son secret se lisent strictement dans leur type (`bad_order`) ; pour
   `backup.produce` et `restic.provision`, les valeurs décodées sont dans les
   ancres de confiance locales posées par
   l'administrateur de la machine (`anchor_*:<type>`, « Les ancres de confiance
   locales »). Il **écrit le rang** dans `identity.json` avant
   d'exécuter (`state_unwritable` s'il ne le peut pas) : un rejeu reste
   refusé après un redémarrage. Un refus se rapporte au run que le corps
   nomme ; une enveloppe illisible ne se rapporte pas, elle se journalise.

**Le registre des genres** (`internal/wire/agentwire/registry.go`). Chaque
genre d'ordre s'y déclare **une fois**, par une ligne `Define[P]` : le type
de ses paramètres, son droit (une constante d'`agentpolicy`, jamais une
chaîne ni une constante d'ailleurs : `TestR_A1_14_ARightOfTheRegistryIsAnAgentpolicyConstant`), le type de son secret s'il en porte un,
les ancres qui le bornent et ses champs de journal. `OrderKinds`,
le journal local et les ancres le lisent ; le serveur (`action.Service`,
avant l'envoi) et l'agent (à la réception) y lisent le droit du genre, et
aucune autre table ne le dit (`TestR_A1_1_NoOtherTableSaysTheRightOfAKind`).
L'agent n'importe pas `action` (`TestLayers_AgentStaysOffTheServer`). Les observations (`logs`, `logs_stop`, `probes`,
`image_checks`, `restic_relay`) n'y sont pas : elles ne sont pas signées.

| Lu strictement | Comment | Refus |
| --- | --- | --- |
| L'enveloppe signée (`OrderBody`, `v`, `actor` et `level` compris) | `agentwire.StrictDecode` : décodé avec `DisallowUnknownFields`, réencodé par `json.Marshal`, comparé octet pour octet ; `v` doit valoir `agentwire.OrderVersion` (2) | `bad_order` |
| Les paramètres | `agentwire.Decode(genre, octets)` : la même lecture, dans le type du genre | `bad_order`, avant toute ancre |
| Le secret | `agentwire.OpenSecret` ouvre le champ scellé avec la clé de l'agent, **après** la vérification de la signature ; puis `agentwire.DecodeSecret` : la même lecture ; un champ qui ne s'ouvre pas (changé d'un octet et re-signé, en clair, scellé pour un autre agent), ou un secret sur un genre qui n'en porte pas, est refusé | `bad_order` |

Une clé inconnue, répétée, d'une autre casse, échappée, un espace ou un autre
ordre des clés ne passent donc pas : ce que l'agent juge et exécute est
exactement ce que le serveur a signé. Le serveur fabrique toujours les
paramètres par `json.Marshal` du même type, échappement HTML compris ; un test
fait l'aller-retour pour chaque genre sur ce qu'il produit. Coût : une chaîne
qui n'est pas de l'UTF-8 valide ne fait plus l'aller-retour (`json.Marshal`
l'écrit `\ufffd`, relue puis réécrite autrement) : l'ordre est refusé
`bad_order` au lieu d'être exécuté avec le caractère remplacé.

**Une lecture, un objet** (R-A1-5). L'agent lit les paramètres et le secret
une seule fois, dans le juge (`decodeOrder`). Les ancres, le journal local et
l'exécuteur du genre reçoivent cet ordre décodé, sans ses octets : aucun ne
relit le JSON, un test le vérifie dans le source. Chaque genre du registre a
son exécuteur dans la table `executors` de l'agent, et la table n'en a pas
d'autre (test). Un ordre qui ne se décode pas n'atteint aucun exécuteur.
6. **Il exécute** : `agent.ping` finit `succeeded`, sortie `pong <version>`.
   `agent.update` télécharge, vérifie, change son binaire et s'arrête (code 3) ;
   `agent.rollback` rebascule sur la version d'avant et s'arrête de même ; le
   run reste « accepté » jusqu'au retour de l'agent (« Comment un agent se met
   à jour »).
7. **Il répond par le signal**, section `actions`, sans attendre les 30 s :
   un résultat réveille la boucle du flux. Un signal raté remet les résultats
   en tampon (32 au plus). Le serveur fait avancer le run : `accepted`, puis
   `succeeded` ou `failed`, ou `refused` avec la raison ; la sortie va dans
   `run_logs`, 64 lignes de 4 Kio au plus par run. Un run inconnu, d'une
   autre machine ou déjà fini est ignoré : un rapport rejoué ne double rien,
   une réponse arrivée après l'expiration ne la défait pas. Un rapport hors
   de ces bornes (plus de 32 résultats, un état que seul le serveur pose,
   une raison sur deux lignes) refuse la section, `bad_actions` ; les autres
   s'écrivent.
   Un résultat peut porter les **étapes cochées** du run (`steps`, brique
   B-1, R-GESTE-4) : le parcours entier à chaque rapport, qui remplace le
   précédent dans `gesture_steps` sous `run:<id>`, dans la même transaction
   que l'état. Un run accepté qui avance ne change que ses étapes ; un run
   fini n'en reçoit plus. 32 étapes au plus, une clé `step.…`, un des quatre
   états, une heure, un détail passé par `untrusted.Strip` et de 200
   caractères au plus ; sinon la section est refusée comme ci-dessus.
8. **La boucle des ordres** (toutes les 30 s) passe `expired` ce qui attend
   encore (`queued`, `sent`) après `not_after`, passe `failed` (raison
   `timeout`) un run `accepted` depuis plus d'une heure
   (`action.MaxRunDuration` : l'agent a pris l'ordre et n'a jamais répondu),
   et purge les runs de plus de 90 jours avec leur sortie et leurs étapes.
   Avant, un run accepté n'expirait jamais.

**Les étapes cochées.** Une étape a une clé déclarée une fois par
`step.Define` (`internal/kit/step`), dont le libellé vit dans
`internal/kit/lang` : le terminal l'imprime par `step.Print`, l'écran la
dessine par `StepTrail`, avec le même libellé (un test refuse une clé sans
libellé). Une clé bien formée que le serveur ne connaît pas (agent plus
récent) s'écrit, et s'affiche entre crochets. Les neuf
étapes d'arrivée d'une machine (`step.enroll.*`) vivent sur son jeton, puis
sa fiche (voir « L'arrivée d'une machine ») ; aucun ordre n'en rapporte
encore.

| État | Posé par | Fini |
| --- | --- | --- |
| `queued` | le serveur, à l'écriture | non |
| `sent` | le serveur, juste avant de pousser | non |
| `accepted` | l'agent, quand un ordre dure (`backup.receive`, `backup.prune`, `backup.produce`, `docker.deploy`, `docker.update`, `docker.stop`, `docker.start`, `docker.remove`, `docker.purge`, `docker.health`) | non |
| `refused` | l'agent, avec sa raison ; aussi après `accepted` pour un déploiement ou une production que le worker arrête avant d'écrire (dossier, racine, prérequis, producteur indisponible, moins de 1 Gio libre) : rien n'a changé sur la machine | oui |
| `succeeded`, `failed` | l'agent ; `failed` aussi par le serveur (`undelivered`, `timeout`) | oui |
| `expired` | la boucle des ordres, après `not_after` | oui |

**Les ordres enchaînés** (brique B-2, `action.Chain`). Un geste qui envoie un
ordre, attend son issue, la juge, puis envoie le suivant passe par
`Chain(ctx, sujet, maillons)` ; aucun domaine n'écrit son propre enchaînement.
Chaque maillon a une étape sous `chain:<sujet>` dans `gesture_steps` :

| Moment | Étape du maillon |
| --- | --- |
| Avant l'envoi | `running`, `run_id` nul : l'ordre n'est pas connu parti |
| L'ordre est parti (`Send`) | `running`, le run de l'ordre en `run_id`, **avant** d'attendre ; `detail` reste vide |
| L'ordre n'a pas pu partir | `failed`, `run_id` nul ; la chaîne s'arrête |
| Le run est fini (`Wait`), `Judge` passe | `done` ; le maillon suivant part |
| `Judge` refuse | `failed` ; la chaîne s'arrête, le maillon suivant ne part pas |

Le sujet nomme **une** exécution du geste (un identifiant frais, une
version), jamais un objet stable : rappelée sous un sujet déjà fini, la
chaîne n'envoie rien. Rappelée avec le même sujet après un redémarrage de
`serve`, elle passe les maillons `done`, relit par `Wait` le run d'un
maillon `running` qui a son `run_id`, et s'arrête sur un maillon `failed`
(`action.ErrLinkFailed`) : **aucun ordre n'est renvoyé** (critère 18 d'E3).
Un maillon `running` sans `run_id` (arrêt entre l'écriture de l'étape et
l'envoi, ou entre l'envoi et l'écriture de son run) passe `failed` et arrête
la chaîne (`action.ErrLinkInterrupted`) : **échec fermé**. Chaque envoi crée
un run neuf, que l'agent exécuterait ; un faux arrêt, visible, vaut mieux
qu'une sauvegarde ou un déploiement faits deux fois. L'opérateur relance le
geste ; le run de l'ordre, s'il est parti, reste sur la fiche machine. Les
écritures qui suivent un envoi se font même si l'arrêt de `serve` a annulé le
geste. La purge des runs (`PurgeRuns`, 90 jours) efface un sujet `chain:`
entier quand sa dernière étape est d'avant la borne, jamais une partie.

**Les ordres longs.** Un ordre qui dure plus que le temps d'un signal ne se
fait pas dans le juge. L'agent pousse d'abord `accepted` (avant de commencer :
le résultat final ne peut pas arriver avant), puis confie l'ordre à un
**worker** qui les exécute **un à la fois, dans l'ordre du rang** : une file de
16, au-delà l'ordre est refusé `busy`. C'est ce qui range `backup.prune`
après `backup.receive`. Le juge, lui, ne les attend pas : un `agent.ping`
passe pendant qu'une sauvegarde s'écrit.

**Les colis.** Un événement du flux est borné à 1 Mio (`MaxEventBytes`) ; une
base fait des dizaines de Mio. L'ordre signé ne porte donc que le **colis** :
son identifiant et, pour chaque fichier, nom, taille et SHA-256
(`agentwire.ParcelFile`). Le serveur écrit les fichiers sous
`state_dir/outgoing/<colis>/` (`action.Outbox`) ; l'agent les télécharge par
`GET /agent/parcels/{colis}/{nom}` sous le **jeton de session** de son flux
(`Authorization: Bearer`, en-tête de protocole obligatoire : `426` sinon),
vérifie taille et somme **telles que l'ordre les a signées**, puis écrit. Le
colis ne se sert qu'à la machine pour laquelle il a été préparé : un autre
colis, un colis échu (la vie de son ordre, un peu plus d'une heure), un nom absent répondent tous `404
parcel_not_found`, 30 requêtes par minute et par machine (`429`). Le jeton
de session change à chaque reconnexion : un téléchargement commencé sur une
session tombée échoue (`download_failed`), il n'est pas repris. Le même
mécanisme sert aussi à `agent.update`, qui y trouve le binaire et sa signature.

**Le colis qu'un agent remplit** (`backup.produce`). Le sens inverse existe :
le serveur ouvre un colis vide pour une machine de destination
(`Outbox.CreateForUpload`), l'agent producteur y **téléverse** son fichier par
`PUT /agent/parcels/{colis}/{nom}` (même jeton de session, même en-tête de
protocole, mêmes 30 requêtes par minute), puis l'agent de destination le
télécharge comme n'importe quel colis. Le corps est le fichier, de la taille de
`Content-Length` (obligatoire), et la somme est dans l'en-tête
`Kagu-SHA256` ; le client demande `Expect: 100-continue`, pour qu'un refus
arrive avant l'envoi. Le serveur juge la taille annoncée **avant** d'ouvrir le
corps, écrit un `.part` `0600`, ne lit pas un octet de plus que la taille
annoncée, vérifie taille et somme, puis renomme. Le nom doit être celui d'une
sauvegarde (`<préfixe>-AAAAMMJJ-HHMMSS.tar.age`, `agentwire.IsBackupFile`). Un fichier à la fois par
colis, huit au plus, jamais deux fois le même nom. La limite de corps de 1 Mio
du serveur ne vaut pas pour cette seule route.

| Réponse | Quand |
| --- | --- |
| `201` | le fichier est écrit et vérifié |
| `404 parcel_not_found` | le colis n'existe pas, est échu, ou attend une autre machine |
| `409 parcel_conflict` | ce nom est déjà écrit, ou un autre fichier arrive dans ce colis |
| `411 length_required` | pas de `Content-Length` |
| `413 parcel_too_large` | plus de 64 Gio (`action.MaxUploadBytes`) |
| `413 disk_full` | moins de 1 Gio libre sous `state_dir` une fois le fichier écrit |
| `422 bad_name` / `bad_digest` | un nom qui n'est pas celui d'une sauvegarde, une somme qui n'est pas 64 hexadécimaux, ou un fichier arrivé qui n'a ni la taille ni la somme annoncées |
| `400 upload_interrupted` | l'envoi s'est coupé avant la taille annoncée, ou a duré plus que le colis (`action.ParcelLifetime` : le serveur n'a pas de délai de lecture général, cette route borne le sien) ; rien n'est gardé |

**L'ordre `backup.produce`.** Paramètres (`agentwire.BackupProduceParams`) :
`producer` (le producteur, `proxmox-vzdump`), `target` (la cible : des chiffres,
l'identifiant de l'invité), `prefix` (le préfixe du nom de l'archive), `recipient`
(la clé publique `age1…` de sauvegarde) et `parcel` (le colis où téléverser).
Rien ici n'est un secret. Le droit est `backup.produce=<producteur>` ; le
serveur refuse d'envoyer l'ordre à un agent qui a rapporté ses droits sans
`backup.produce` (`409 action.right_missing`) ; le producteur, `backup` le juge
avant le premier ordre (`409 backup.source_right_missing`), et l'agent le juge à
son tour. Il
refuse tout de suite, sans rien lancer : `right_missing:backup.produce` (le
droit ne nomme pas ce producteur), `producer_unknown` (le droit le nomme, cet
agent ne sait pas le lancer), `bad_order` (cible, préfixe, clé ou colis mal
formés, ou le préfixe de la base, `database` ou `kagu` : une cible qui n'est pas faite de chiffres ne devient jamais un argument
de ligne de commande). Accepté, l'ordre passe au worker, qui d'abord vérifie ce
que le droit exige de la machine (`producer_missing`, `gate_missing`,
`gate_denied`) et 1 Gio libre sous l'état (`disk_full`) : des refus avant la
première écriture. Puis :

1. le producteur `proxmox-vzdump` demande `<cible> zstd` à la porte vzdump
   (« `backup.produce=proxmox-vzdump` : la porte vzdump »), qui lance
   `vzdump <cible> --mode snapshot --compress zstd --stdout --quiet 1` en
   root ; l'agent écrit le flux rendu dans `produce/<nom>.raw` : un fichier,
   jamais la mémoire. La fin de la sortie d'erreur de `vzdump` (32 lignes),
   que la porte rend avec son code de sortie, est gardée pour le résultat ; un
   code autre que 0, ou une porte qui refuse à ce stade, est un échec
   (`producer_failed`) ;
2. l'agent emballe le flux dans un tar d'une seule entrée (nommée comme vzdump
   nomme ses archives : `vzdump-qemu-<cible>-AAAA_MM_JJ-HH_MM_SS.vma.zst`, ou
   `…lxc….tar.zst`) et le chiffre pour `recipient`, vers `<nom>.part`, puis efface le
   brut : deux archives de la taille d'une machine virtuelle ne restent pas
   ensemble pendant l'envoi ;
3. il renomme, `fsync`, relit le fichier du disque (taille, somme, en-tête
   `age-encryption.org/v1`, comme `backup.receive`), puis le téléverse, trois
   essais au plus sur une coupure du réseau (pas de nouvel essai sur un refus
   du serveur, il dirait la même chose) ;
4. `produce/` est vidé à la fin, réussie ou non, et au démarrage de l'agent : un
   arrêt en pleine production y laisse un fichier de la taille d'une machine.
   Un `produce/` qui serait un lien symbolique n'est ni vidé ni écrit
   (`path_unwritable`) : vider un lien vers l'état emporterait la clé de l'agent.

Le résultat : `written <nom> <taille> sha256:<hex>` puis `uploaded <nom>`, ou en
cas d'échec ces mêmes lignes jusqu'où l'ordre est allé, et la fin de la sortie
d'erreur du producteur. Les raisons d'échec : `producer_failed` (le producteur
sort en erreur ou n'écrit rien), `upload_failed` (le serveur refuse ou ne répond
pas après les essais), `disk_full` (le disque se remplit en route),
`path_unwritable` (le reste). Le nom est `<préfixe>-AAAAMMJJ-HHMMSS.tar.age`
(UTC), comme celui de la base. L'agent n'a que la clé publique : **il ne peut pas
relire ce qu'il a produit**, la vérification est celle du fichier, jamais un
déchiffrement. Le droit ne vaut pas root : un agent compromis obtient
l'archive de n'importe quel invité de l'hôte (« `backup.produce=proxmox-vzdump` :
la porte vzdump »).

**Le champ write-only.** `OrderBody.Secret` est **signé avec l'ordre** (64 Kio
au plus, `agentwire.MaxSecretBytes`) mais **jamais écrit** : ni dans
`action_runs.params`, ni dans le journal d'audit, ni dans un journal `slog`.
`action.SendWithSecret(…, secret, label)` l'envoie ; l'audit `action.order`
porte seulement `<label>: sent` (le `.env` d'un déploiement : `env:
sent` ; les mots de passe d'un lien restic : `passwords: sent`). L'agent le
garde dans le corps jugé et le passe à l'exécuteur du genre, rien d'autre.
Seuls `docker.deploy`, `docker.update`, `restic.provision`, `restic.user.add`
et `restic.retain` le lisent (« Comment restic sauvegarde »).

**La clé du serveur.** `server.key` (Ed25519) naît au premier démarrage de
`serve`, à côté de `secret.key`, sous les mêmes règles (« Ce qui est stocké,
et où »). Sa moitié publique part dans la réponse à l'enrôlement
(`server_key`), avec l'identifiant de l'agent ; l'agent l'épingle dans
`identity.json`, et `agent policy migrate` la passe dans sa politique
(`[[server_key]]`). C'est une confiance au premier usage, prise au seul moment
où l'intention de l'opérateur est prouvée : le jeton d'enrôlement, consommé
par cette même requête. Un serveur sans clé refuse l'enrôlement
(`503 server_key_missing`) avant de consommer le jeton. L'agent redit
l'empreinte de la clé qu'il accepte (la première) à chaque ouverture du flux
(en-tête `Kagu-Server-Key`) ; le serveur la garde sur l'agent
(`server_key_fingerprint`, vide si la forme n'est pas une empreinte), et la
carte Ordres la compare à `GET /api/agents/server-key` : un agent qui
accepte une autre clé, ou aucune, refusera chaque ordre, et la carte le dit.
Ensuite, **aucun ordre ne change la clé** (R-A3-9) : seul root, sur la
machine, par `agent trust`. `kagu secrets server-key` imprime
l'empreinte (`SHA256:…`) de la clé qui signe, en ne lisant que `server.key`
(sans base, serveur en marche ou non) : c'est à elle que root compare ce que
`trust` imprime, jamais à un écran.

**La rotation de la clé du serveur.** `kagu secrets rotate-server-key`
refuse d'abord, sans rien changer et sans option pour passer outre, tant
qu'une machine enrôlée (agent actif) est à un protocole plus ancien que le
serveur (décision de Lucas, #588) : un tel agent ne suivrait pas la
rotation. Le protocole est celui que l'agent annonce à chaque ouverture du
flux (`Kagu-Agent-Protocol`), gardé dans `agents.protocol`
(`machine.Service.NoteProtocol`, un à trois chiffres, sinon vide) ; la
comparaison est `agentwire.ProtocolBehind`, seule définition. Une machine qui
ne l'a pas encore dit (pas revenue depuis la migration `052`) compte en
retard : on ne sait pas, donc on refuse. Le refus nomme chaque machine
(« protocole 2 », « protocole inconnu ») et dit de la mettre à jour d'abord.
Le protocole de la session (`AgentProtocol`, en mémoire) ne sert qu'à choisir
l'enveloppe d'un ordre. Puis la commande tire une clé neuve, garde l'ancienne en seconde ligne de `server.key` et
imprime la ligne à coller en root sur chaque machine :
`sudo kagu agent trust set server-key <clé publique base64>`
(`agentpolicy.ServerKeyLine`, que `GET /api/agents/server-key` rend aussi,
`trust_line`). Au redémarrage, le serveur signe chaque ordre avec la clé que
son agent dit accepter (`server_key_fingerprint`) : les deux sont valables.
La carte Ordres d'une machine restée sur la précédente, ou sur une autre clé,
montre la ligne à copier et dit de comparer l'empreinte avec `secrets
server-key` sur la machine Kagu ; elle ne montre pas l'empreinte à comparer.
`kagu secrets finish-server-key` retire la précédente ; il refuse tant
qu'un agent actif l'accepte encore, en le nommant et en donnant la ligne
`trust set`, sauf `-force` (l'agent refusera chaque ordre jusqu'à la ligne).
Une seule rotation à la fois.

Sur la machine, `agent trust` écrit la politique sous son verrou, dit ce qui
change et demande `[o/N]`, comme `grant` :

| Ligne | Effet |
| --- | --- |
| `trust set server-key <clé>` | Remplace la clé acceptée : l'ancienne est refusée dès l'ordre suivant (`bad_signature`) |
| `trust add server-key <clé> -keep-old <durée>` | Accepte la neuve, garde l'ancienne de 5m à 168h. Elle tombe seule, même sans serveur, à l'heure **ou** quand l'horloge monotone (même démarrage : `boot_id`, `/proc/uptime`) a mesuré la durée : un recul de l'horloge (NTP) ne la prolonge pas (QA-12, la règle des droits à durée de R-A3-5, `agentpolicy.Lapsed`). Après un redémarrage, seule l'heure compte ; une pose datée dans le futur tombe |
| `trust add server-key <clé>` sans `-keep-old` | Refusé, la ligne `set` proposée : deux clés sans échéance laisseraient une clé volée signer après la rotation (N-M2) |

`set` et `add server-key` impriment l'empreinte de l'ancienne (« retirée » ou
« gardée jusqu'au … ») et de la neuve ; `trust list` montre celles des clés
acceptées. Une clé gardée qui échoit change ce que l'agent rapporte : il
rouvre son flux et ne redit qu'une clé. Le journal local des ordres nomme
l'empreinte de la clé qui a signé (`signing_key`).

**Une clé volée** se remplace sans ré-enrôler : supprimer `server.key` (ou
la faire tourner), redémarrer, puis `trust set server-key <neuve>` sur chaque
machine. La neuve n'est jamais livrée sous la signature de l'ancienne, donc
qui tient l'ancienne ne peut pas livrer la sienne. Le vidage des pairs
`kagu0` par `trust set` n'existe pas encore (T14-09).

Ce que ça coûte : une rotation demande de **coller une ligne sur chaque
machine**, en root ; aucun ordre ne livre la clé. C'est le prix de N-M2 : une
clé volée ne se donne plus sa remplaçante. Une machine sans politique doit
d'abord passer par `policy migrate`.

**Ce que la signature prouve, et ce qu'elle ne prouve pas.** Un ordre exécuté
a été écrit par le serveur qui détient `server.key`, pour cette machine et cet
agent, il y a moins de deux minutes, et jamais exécuté avant. Qui tient le
flux sans la clé (Traefik compromis, un faux serveur derrière un certificat
accepté) peut couper, retarder (dans la limite de `not_after`) ou rejouer
(refusé par le rang), pas fabriquer. Il peut en revanche forger une commande
d'observation : faire lire des journaux, changer le jeu de sondes, rien
d'autre. Qui a `server.key` commande toutes les machines.

**Lire.** `GET /api/actions?machine=&limit=` (20 par défaut, 100 au plus, du
plus récent au plus ancien, avec la sortie ; `400 bad_query` sur un nombre
illisible, un jeton d'API la lit aussi), la carte « Ordres » de la fiche
d'une machine, relue sur le sujet du direct `actions`.

## Comment une sauvegarde se fait

Une installation porte **plusieurs plans** de sauvegarde. Chacun a un
**sujet** (son nom, qui préfixe ses fichiers), une **source** (ce qu'il
sauvegarde), une **destination** et un nombre de copies à garder. Le plan
`database` est celui de la base : chaque nuit, `serve` prend un instantané
cohérent de sa base, l'emballe avec `secret.key`, le chiffre pour une clé
publique, et l'envoie à l'agent d'une **autre machine** (« La base vers une
destination externe » plus bas : l'agent de la machine Kagu elle-même, quand une
destination externe porte la base). Lui-même ne garde aucune copie. Un plan dont la source est une **machine** (`agent`) dit quelle machine
produit la sauvegarde, avec quel producteur et quelle sélection : la machine
source chiffre elle-même ce qu'elle produit, et `serve` ne fait que le
transporter (« Une source produite par un agent », plus bas). Le
`data/` et le `.env` d'un service déployé ne sont pas emportés (« Comment un service se déploie »).

| | |
| --- | --- |
| Ce qui part | Un tar sans compression de deux entrées exactement : `kagu.db` (l'instantané `VACUUM INTO`), `secret.key`, en `0600`. Une archive d'avant, à trois entrées, porte encore `server.key` : la restauration la lit sous sa borne et ne l'écrit pas (R-SAUV-3), une clé de sauvegarde étant peut-être volée. Nom : `<préfixe>-AAAAMMJJ-HHMMSS.tar.age` (UTC), le préfixe étant `kagu` pour le plan `database` (`brand.ID`) et le sujet du plan pour les autres. À côté, `kagu-key-<empreinte>.age` : la clé privée scellée |
| Chiffré comment | [age](https://age-encryption.org) : la clé publique `age1…` (X25519) chiffre ; la privée est scellée par `age.NewScryptRecipient(phrase)` (scrypt, facteur 2^18). L'empreinte est les 16 premiers hexadécimaux du SHA-256 de la clé publique. La bibliothèque est `filippo.io/age` : le format est lu par l'outil `age` courant, on restaure sans Kagu |
| La phrase | 16 caractères au moins (runes, espaces de bord retirés), 1024 au plus. Saisie deux fois dans le navigateur, **une** reçue par le serveur, le temps de sceller la clé ; **jamais écrite**. Perdue, aucune sauvegarde ne se relit |
| Une paire à la fois | `POST /api/backups/keyring` refuse si elle existe (`409 backup.keyring_exists`), sauf `replace: true`. Remplacer ne rend rien illisible : chaque sauvegarde a sa clé scellée à côté d'elle, nommée par empreinte |
| Pas de copie locale | L'instantané en clair n'existe que le temps de l'emballer, dans `outgoing/<colis>/`, et il est effacé **avant** l'envoi. L'archive chiffrée y reste jusqu'au téléchargement par l'agent, le temps que son ordre peut vivre au plus (un peu plus d'une heure), puis part ; `serve` vide `outgoing/` au démarrage |
| Où | Une **destination** : une machine dont l'agent a le droit `backup.receive`, et un dossier, celui du droit ou un sous-dossier. Jugé à la création si l'agent a rapporté ses droits (`409 backup.right_missing`), et toujours par l'agent à l'exécution (`path_outside_right`, puis `path_denied` ou `path_unwritable` si son compte ne peut pas écrire le dossier, avant d'accepter l'ordre ; la vue dit alors `unavailable`). Huit destinations au plus. Une machine qui en porte une ne se supprime pas (`restrict`, `machine.has_backup_destinations`) |
| Les plans | Un **plan** (`backup_plans`) se nomme par son **sujet**, un mot de `a-z`, `0-9` et `-` (40 caractères au plus, pas de `-` en tête), unique : c'est son identité dans l'API et dans le journal. `database` est le plan de la base (source `database`, sans machine ni producteur ni sélection) ; il n'y en a qu'un. Tous les autres ont une source `agent` et un sujet autre que `database` et `kagu` (le préfixe des fichiers de la base : un plan machine ne peut pas venir marcher dessus), et qui ne finit pas par `-vm-<chiffres>` (le suffixe des archives par machine virtuelle : `x-vm-100` se confondrait avec la VM 100 du plan `x`). Un libellé facultatif (80 caractères au plus) est affiché à la place du sujet. Le nombre de plans n'est pas borné par le code |
| Quand | Chaque plan : la boucle de 15 minutes lance la sauvegarde de **chacun** à son premier tour après **l'heure de la nuit** si aucune tentative n'a eu lieu depuis cette heure-là ; un serveur éteint à cette heure rattrape à son retour. L'heure : `night_hour` de `config.toml` (0 à 23, **3 h** par défaut, heure du serveur), lue une fois au démarrage, la même pour restic ; une heure de l'horloge, pas une durée depuis minuit (le jour d'un changement d'heure, la nuit suivante vient 23 ou 25 heures après). Une seule règle, `schedule.Daily` (`internal/kit/schedule`), dit si la nuit est due et quand vient la prochaine tentative montrée. Un plan refusé n'arrête pas les autres. « Sauvegarder maintenant » lance un plan tout de suite. Une tentative qui échoue avant l'ordre (machine hors ligne, pas de clé, droit absent, archive non préparée, machine source hors ligne ou sans le droit de produire, agent de destination trop ancien) s'écrit dans `last_error`, une clé de refus ; elle n'est pas rejouée avant la nuit suivante ou le bouton |
| Combien | `keep` (14 par défaut, 1 à 365) : `backup.prune`, envoyé juste après `backup.receive`, garde les plus récentes **du préfixe du plan** ; pour un plan machine, du préfixe de **chaque machine virtuelle** |
| Une copie de plus | Deux plans de même source (même type, même machine, même producteur, même sélection) **et** de même destination sont refusés (`409 backup.plan_exists`) : le second referait le travail du premier, sous un autre nom. Le même contenu vers une autre destination est permis, c'est une seconde copie |

**Ce que fait l'agent.** `backup.receive` est le premier ordre qui **écrit
sur une machine** : l'agent n'écrit que ce que son compte possède (ou tout, s'il est
root), et ce sont ses droits et un `os.Root`
ouvert sur le **chemin du droit** qui le bornent : le sous-dossier demandé
s'ouvre sous lui, un lien symbolique sur le chemin est refusé
(`path_outside_right`), et aucune écriture ne sort du droit, liens compris. Il crée le dossier s'il manque (`0700`), télécharge chaque fichier
du colis (borné à la taille signée, plus un octet pour voir un dépassement),
écrit `.<nom>.part` en `0600`, vérifie taille et somme (`digest_mismatch`),
`fsync`, donne son nom au fichier **sans jamais en remplacer un** (lien dur
exclusif : un nom déjà présent est refusé `path_exists`, l'archive gardée reste
intacte), `fsync` du dossier, puis **relit** le fichier : somme
recalculée sur le disque, et en-tête `age-encryption.org/v1` pour un `.age`
(`not_an_age_file`). **Plafond** : l'ordre porte un type d'archive (`archive` :
`database`, `firewall` ou `guest`, posé par `serve`, jamais lu dans le nom du
fichier ; absent, c'est la base). La base et le pare-feu annoncent 2 Gio au plus
(`archive_too_large`, refus avant d'écrire) ; l'archive d'un invité (vzdump) n'a
pas de plafond. **Place** : avant tout téléchargement, la somme des tailles
annoncées (clé scellée comprise) doit tenir dans la place libre d'un compte
sans privilège (`Bavail`), mesurée sous le chemin du droit : sinon `disk_full`,
refus immédiat, aucun `.part` écrit ; une place illisible est refusée
`path_unwritable`, jamais acceptée par défaut. Tous les types : un fichier plus long que sa taille annoncée est
coupé et refusé (`digest_mismatch`). Un agent d'avant ignore `archive` : il
garde son ancien comportement (renommer par-dessus). **La clé scellée ne se
remplace ni ne s'efface jamais** (TU-19) : le serveur la renvoie avec chaque
sauvegarde, et un serveur compromis enverrait d'autres octets sous le même nom.
Nom libre : lien dur exclusif, comme une archive. Mêmes octets qu'une clé gardée
sous ce nom ou l'une de ses versions : rien ne s'écrit, `unchanged <nom> <taille>
sha256:<hex>`. Octets différents : la clé gardée reste, la reçue se pose sous
la première version libre `kagu-key-<empreinte>.<n>.age` (`n` ≥ 1, lien
exclusif, jamais réutilisé), ligne `kept <nom> sha256:<hex>: the received key
differs`, et `WARN` au journal de l'agent (empreinte, deux sommes, aucun
contenu) ; la réception réussit. Un ordre ne nomme jamais une version
(`bad_order`) : seul l'agent numérote. Coût : aucune borne de nombre, un serveur
compromis peut accumuler des versions, chacune bornée par la taille annoncée et
la place libre ; chaque réception relit (somme) les versions déjà là. Il rend
une ligne par fichier, `written <nom> <taille> sha256:<hex>`, et n'envoie aucun
contenu. `backup.prune` porte un
`Prefix` obligatoire (le préfixe du plan : un sujet ou `kagu`) ; sans lui,
ou s'il n'a pas la forme d'un préfixe, l'ordre est refusé `bad_order`. Il ne
supprime que les fichiers de la forme exacte `<préfixe>-AAAAMMJJ-HHMMSS.tar.age` :
après `<préfixe>-`, le reste doit être **exactement** l'horodatage. Le plan `pve`
ne prend donc jamais un fichier `pve-vm-100-…` ni `kagu-…`. Il garde les
`keep` plus récents (tri par nom), ne touche jamais une clé `-key-` (versions
comprises) ni autre
chose, et rend `removed <nom>` puis `kept <n>`. Aucune compatibilité avec un
ancien ordre sans `Prefix` n'est gardée : aucun agent installé n'a reçu de
`backup.prune` d'un serveur de cette version. Dans l'autre sens, un agent
d'avant ignore `prefix` et n'élague que `kagu-…` : sans danger pour le
plan `database`, mais un plan machine ne doit pas élaguer chez lui (il
élaguerait la base avec le `keep` de ce plan) : `serve` refuse donc de le
lancer vers un agent d'avant `agentwire.PrefixSinceVersion`
(`backup.destination_agent_outdated`, « Une source produite par un agent »).

**La vérification** est cette relecture, faite à chaque sauvegarde : jamais un
déchiffrement, l'agent n'a pas la clé. L'état affiché par la page est celui du
dernier ordre `backup.receive` (`last_run_id`, que la purge des runs peut
emporter).

**La restauration** se fait hors ligne, `serve` arrêté :
`kagu backup restore -key <clé.age> -state <dossier> <sauvegarde.tar.age>`.
La phrase se lit sur l'entrée standard (une ligne, jamais en argument) ; le
dossier doit être vide ou absent (créé `0700`) ; seules `kagu.db` et
`secret.key` sont écrites, chacune bornée (base 64 Gio, clé 64 Kio), en `0600`
(le `server.key` d'une archive ancienne est lu sous sa borne et jeté, R-SAUV-3 :
`serve` tire une clé neuve, à accepter par `agent trust set server-key`),
et rien n'apparaît sous son nom définitif tant que l'archive n'est pas lue
jusqu'au bout. La commande imprime la suite (`chown`, démarrer `serve`).

**Les plans à source machine.** Un plan `agent` dit : la machine
(`source_machine_id`, qui existe), le producteur (`proxmox-vzdump`, la seule
valeur de la liste fermée `agentpolicy.Producers()`, la même que juge le droit `backup.produce`) et la sélection (`all`, ou des
identifiants séparés par des virgules comme `100,101`, 255 caractères au plus).
La machine source d'un plan ne se supprime pas (`restrict`,
`machine.has_backup_plans`) : on retire d'abord le plan.

**Une source produite par un agent.** Le passage d'un plan `agent` (la nuit,
ou « Sauvegarder maintenant ») sauvegarde **une cible à la fois**, c'est-à-dire
une machine virtuelle ou un conteneur, et **un seul colis vit** sur la machine
Kagu à chaque instant, quelle que soit la taille de la cible.

*Avant le moindre ordre*, `serve` juge, dans cet ordre : la clé de sauvegarde
(`backup.keyring_missing`), la destination en ligne et son droit
(`machine.offline`, `backup.right_missing`), **l'agent de la
destination**, la machine source, puis les cibles. Un refus ici ne crée ni
ordre ni colis ; sa clé s'écrit dans `last_error`.

| Refus | Quand |
| --- | --- |
| `409 backup.destination_agent_outdated` | l'agent de la destination est plus ancien que `agentwire.PrefixSinceVersion` (`v0.2.0`), ou sa version ne se lit pas (`dev`, vide). Les agents d'avant ignorent `prefix` dans `backup.prune` et élagueraient `kagu-…` avec le `keep` du plan : un plan machine ne part pas vers eux. Le plan `database` n'est pas concerné, il part toujours |
| `409 backup.source_offline` | la machine source n'a pas d'agent en ligne |
| `409 backup.source_right_missing` | pas d'agent actif, ou l'agent a rapporté ses droits et `backup.produce` ne nomme pas le producteur du plan |
| `409 backup.selector_needs_list` | `all`, alors que la source n'a pas d'hôte Proxmox déclaré avec au moins un invité relevé (les modèles sont écartés) : `serve` n'invente pas de liste, l'opérateur donne les numéros |
| `409 backup.run_in_progress` | un passage court déjà, de ce plan ou de n'importe lequel : un seul à la fois sur la machine Kagu. Le plan n'est pas touché |

*Par cible*, dans l'ordre :

1. `serve` ouvre un colis pour la machine de destination, que seule la machine
   source remplit (`Outbox.CreateForUpload`), et y dépose la **clé privée
   scellée**, nommée par empreinte, comme pour la base ;
2. il envoie `backup.produce` à la machine source (`producer`, `target`,
   `prefix` = `<sujet>-vm-<numéro>`, la clé publique, le colis) et **attend la
   fin de l'ordre** (réponse de l'agent, expiration à `not_after`, ou échec
   `timeout` au bout de `MaxRunDuration`, une heure). L'agent produit, chiffre,
   téléverse (voir plus haut) ;
3. l'archive est là : `serve` **remet** le colis (`Upload.Handover` : la source
   n'y écrit plus, et la destination a toute la durée d'un colis pour le
   télécharger, comptée d'ici et non de sa création), refuse la cible
   `upload_failed` si le colis ne porte pas **exactement** une archive du
   préfixe de la cible et la clé scellée (une source compromise qui glisserait
   `kagu-2099…` ou l'archive d'une autre machine virtuelle ferait chasser
   les vraies sauvegardes par l'élagage : rien ne part), puis envoie
   `backup.receive` à la destination avec la liste des fichiers (archive et
   clé) et **attend** ;
4. `serve` **jette le colis**, puis envoie `backup.prune{Path, Prefix, Keep}`
   (le préfixe de **cette** machine virtuelle) et attend : l'élagage d'une
   cible ne touche jamais celles des autres ;
5. la cible suivante commence. Le colis de la précédente n'existe plus.

Les ordres d'un passage sont ceux de tout ordre : signés, deux minutes pour
être pris, un rang par agent, une ligne d'audit `action.order` chacun
(sous `rule:backup` la nuit, ou l'opérateur qui a cliqué).

*Ce que `serve` voit.* Des noms, des tailles, des sommes, des octets chiffrés :
**jamais le clair** d'une machine virtuelle, ni de son archive ni de sa
sortie ; la clé publique chiffre sur la machine source, la privée n'est sur
`serve` que scellée par la phrase, et jamais sur la source. Un agent compromis n'apporte au serveur
que du chiffré. À côté de chaque archive, sur la destination, la clé privée
scellée : `<sujet>-vm-<numéro>-AAAAMMJJ-HHMMSS.tar.age` et
`kagu-key-<empreinte>.age`.

*Un échec n'arrête pas le passage.* Une cible qui échoue (le producteur sort
en erreur, un droit manque, l'ordre expire ou se perd, la destination refuse)
est comptée en échec, son colis est jeté, **la suivante part**. `last_error`
garde le **premier** souci du passage, sous une forme fermée :

| `last_error` | Sens |
| --- | --- |
| `backup.target_failed:<numéro>:<raison>` | la cible n'est pas arrivée sur la destination |
| `backup.prune_failed:<numéro>:<raison>` | la cible est arrivée, mais ses anciennes copies n'ont pas été élaguées |
| `backup.destination_agent_outdated` | l'agent de la destination a été remplacé par un plus ancien pendant le passage : les cibles arrivent, rien n'est élagué |

La `<raison>` est l'un des mots fermés que les ordres connaissent
(`producer_failed`, `upload_failed`, `disk_full`, `right_missing:<droit>`,
`expired`, `timeout`, `undelivered`, les refus de l'agent…), **jamais le texte
qu'un agent a écrit** : tout ce que `serve` ne reconnaît pas devient `unknown`
(« raison non rapportée » sur la page). La sortie de l'agent reste sur son ordre,
pas dans `last_error`. Aucun secret n'y entre : ni la phrase, ni la clé, ni une
ligne de `vzdump`. Le plan ajoute à son état le **nombre de cibles reçues et en
échec** du dernier passage (`last_targets_ok`, `last_targets_failed`).
Ces deux nombres **se lisent dans l'historique** (`backup_runs`, « L'inventaire
et l'historique ») : les lignes dont l'instant de passage est celui de la
dernière tentative du plan. Ils survivent à un redémarrage de `serve` ; ils
valent 0 et 0 pour la base et pour un plan qui n'a pas encore passé.

*Le rythme.* « Sauvegarder maintenant » rend le premier ordre `backup.produce`
dès qu'il est parti et mène la suite derrière la requête ; la page suit
l'avancement sur le sujet `backups`. La nuit, la boucle mène un plan machine
jusqu'au bout avant le suivant : un plan de plusieurs heures retarde ceux qui
passent après lui. Si `serve` s'arrête au milieu, le passage s'interrompt sans
rien noter, le colis en cours est jeté, et les cibles restantes attendent la
nuit suivante.

*La restauration* d'une machine virtuelle se fait **sans Kagu** : on
déchiffre la clé scellée (`age -d -o cle.txt kagu-key-<empreinte>.age`, la
phrase est demandée), on s'en sert pour l'archive (`age -d -i cle.txt
<préfixe>-….tar.age | tar -x`), qui rend une seule entrée, l'archive de
`vzdump` ; puis
`qmrestore vzdump-qemu-<numéro>-….vma.zst <numéro>` pour une machine
virtuelle, ou `pct restore <numéro> vzdump-lxc-<numéro>-….tar.zst` pour un
conteneur.

**Les refus d'un plan** : `422 backup.plan_invalid` (sujet, libellé ou type de
source illisibles, ou un plan `database` qui porte une machine), `422
backup.keep_invalid` (nombre à garder), `422 backup.source_machine_unknown`, `422 backup.producer_unknown`,
`422 backup.selector_invalid`, `409 backup.plan_exists`, `409
backup.plan_missing` (lancer un sujet qui n'existe pas ; supprimer un sujet
inconnu répond `404`), et, au lancement d'un plan machine, `409
backup.source_offline`, `backup.source_right_missing`, `backup.selector_needs_list`,
`backup.destination_agent_outdated` et `backup.run_in_progress` (« Une source
produite par un agent »).

**L'interface** : la page **Sauvegardes** (`/sauvegardes`, au menu une fois
le module configuré) : la clé, les destinations (avec la pastille du droit de
leur agent), puis la liste des plans, chacun avec son état, « Sauvegarder
maintenant », « Modifier » et « Supprimer le plan ». La clé, une destination
et un plan s'ajoutent ou se modifient dans une fenêtre (« Les fenêtres d'une
saisie »), le plan par le bouton principal de l'en-tête ; le sujet et le type
de source ne changent plus une fois le plan créé. Routes : `GET /api/backups` (`plans: []`, et `night_hour`, l'heure de la nuit que la fenêtre d'un plan affiche), `POST
/api/backups/keyring`, `POST`/`DELETE /api/backups/destinations[/{id}]`,
`PUT`/`DELETE /api/backups/plans/{subject}`, `POST
/api/backups/plans/{subject}/actions/run`. Sujet du direct : `backups` (et
`actions`, car l'état d'une sauvegarde est celui de son dernier ordre).

**Au journal** : `backup_keyring.create` et `.replace` (`fingerprint`),
`backup_destination.create` et `.delete` (`name`, `machine_id`, `path`),
`backup_plan.update` (`source_kind`, `destination_id`, `keep`, et pour une
source machine `source_machine_id`, `producer`, `selector`), `.delete`, et `.run`
(`run_id`, `destination_id`, sous la règle `rule:backup` la nuit), le sujet du
plan servant de nom d'objet, plus les deux
`action.order` de chaque sauvegarde. Jamais la phrase (`passphrase` rejoint les
noms de détail interdits), jamais `identity_sealed`.

**Ce que cela ne garantit pas.** Qui a la phrase **et** une archive lit la
base et `secret.key` (et `server.key` pour une archive d'avant) : la phrase se garde dans un coffre, ailleurs
que les sauvegardes. Qui a la machine Kagu n'a pas besoin des
sauvegardes. Une destination qui perd son disque perd ses sauvegardes : en
avoir deux est à la charge de l'opérateur (huit au plus ; plusieurs plans
peuvent viser des destinations différentes).

### Une configuration de pare-feu

Le **producteur `opnsense-config`** sauvegarde le `config.xml` d'un pare-feu
déclaré (module Pare-feu). **C'est `serve` qui le joue, pas un agent** : la clé
d'API ne quitte pas la machine Kagu, et le fichier n'en sort que chiffré.

| | |
| --- | --- |
| Le plan | Un plan `agent` (aucune migration : `producer` et `selector` sont libres en base). Producteur `opnsense-config`, machine source **la machine Kagu** (posée par le serveur si le formulaire ne la donne pas ; toute autre est refusée, `backup.source_machine_unknown`), sélecteur **l'identifiant du pare-feu** (jamais `all`). L'écran en fait une source à part : « La configuration d'un pare-feu » |
| À la création | Le pare-feu doit être déclaré (`422 backup.firewall_unknown`) et sa clé doit pouvoir **exporter** : `serve` lit la configuration une fois. Sans le privilège, `422 firewall.export_forbidden` nomme `Diagnostics: Configuration History`, et **rien n'est créé**. Modifier un plan existant ne relit pas le pare-feu |
| Chaque nuit | `serve` lit le fichier (`firewall.Service.ExportConfiguration`), l'emballe dans un tar d'une entrée `config.xml`, le chiffre age pour la clé publique du trousseau **dans le colis**, dépose la clé scellée à côté, envoie `backup.receive` puis `backup.prune` à la destination, comme pour la base. Le clair n'est jamais écrit sur le disque. Nom : `<sujet>-AAAAMMJJ-HHMMSS.tar.age` ; l'élagage garde `keep` copies du préfixe du plan |
| Aucun droit d'agent | L'agent de la machine Kagu ne reçoit ni ordre ni fichier ; la destination reçoit de l'age, comme toujours. Aucune nouvelle ligne dans l'enrôlement |
| Un refus | Pare-feu retiré ou illisible (`backup.firewall_unknown`, `backup.firewall_unreadable`), clé sans le privilège (`firewall.export_forbidden`) : la clé du refus est écrite sur le plan (`last_error`), l'historique garde une ligne `firewall:<id>`, rien ne part |
| Dans l'inventaire | Chaque pare-feu déclaré est une source (`kind: firewall`, clé `firewall:<id>`) couverte par le plan qui vise son identifiant |
| Restaurer | Déchiffrer l'archive comme celle de la base (clé scellée à côté, phrase du trousseau), puis Système → Configuration → Sauvegardes → Restaurer sur `config.xml` |

**Ce que ça coûte.** Le serveur lit un fichier qui contient des secrets du
pare-feu, et le tient en mémoire le temps de le chiffrer. Un pare-feu retiré du
module laisse son plan en place : il échoue chaque nuit (`backup.firewall_unknown`)
jusqu'à ce qu'on le supprime. La clé d'API a un privilège de plus, et OPNsense
n'a toujours pas de privilège en lecture seule pour cet appel (« Le coût, dit
franchement », plus haut). Les noms et chemins viennent des sources d'OPNsense
(`opnsense/core`) : **non vérifié sur un OPNsense réel**.

### L'inventaire et l'historique

Deux lectures, sans geste : ce qui existe à sauvegarder avec où cela peut aller
(l'**inventaire**), et ce qui s'est réellement passé (l'**historique**). Elles
fondent la matrice « quoi → où » qui viendra ensuite. Rien n'est demandé à une
machine ni à Proxmox quand on les lit : tout vient de ce que `serve` a déjà en
base (le dernier relevé de chaque hôte, le dernier inventaire Docker de chaque
agent, les plans, les destinations, l'historique).

**Les sources** sont calculées, jamais saisies :

| Genre | D'où elle vient | Clé |
| --- | --- | --- |
| `database` | la base de Kagu ; toujours présente | `database` |
| `vm`, `lxc` | les invités du dernier relevé de chaque hôte Proxmox déclaré, **modèles exclus** (vzdump n'en sauvegarde pas ; c'est aussi la règle du sélecteur `all`) | `guest:<machine de l'hôte>:<numéro>` |
| `docker_volume` | les volumes nommés que l'agent d'une machine a listés : nom, pilote, noms des conteneurs qui le montent. **Ni le contenu, ni la taille, ni le point de montage** | `volume:<machine>:<nom>` |

**La couverture** dit quels plans de Kagu couvrent la source aujourd'hui :
le plan `database` couvre la base ; un plan `agent` `proxmox-vzdump` couvre les
invités de l'hôte qu'il nomme, tous pour `all` (ceux du dernier relevé), ceux de
la liste sinon. Aucun producteur ne sauvegarde encore un volume Docker : un
volume n'est couvert par rien.

**Les archives vues sur Proxmox.** Chaque relevé d'hôte liste les fichiers
vzdump des stockages qui acceptent des sauvegardes et les rattache à l'invité de
leur numéro (`vmid`, que l'API donne). Par invité, il garde le nombre d'archives,
leur taille totale, la date et la taille de la plus récente et **le stockage**
qui la porte (`proxmox_guests`, migration `020`). C'est ainsi qu'une tâche vzdump
nocturne de l'hôte apparaît sans y toucher. Une archive dont le numéro ne
correspond à aucun invité du relevé n'est rattachée à personne et ne s'affiche
pas. La limite : on voit les fichiers, pas la tâche qui les a faits.

**Les cibles** sont de deux genres, **séparés** : les **destinations** de Kagu
(une machine avec agent et un dossier, avec l'état du droit de réception) et les
**stockages Proxmox** qui acceptent des sauvegardes (nœud, type, capacité, s'ils
répondent). Un même endroit physique peut figurer sous les deux formes (un
partage NFS monté sur l'hôte Proxmox **et** destination d'un plan) : l'inventaire
ne les fusionne pas, rien dans ce que `serve` sait ne dit qu'ils sont le même.
Les rapprocher est une décision à prendre ensuite.

**L'ordre.** Les sources dont rien ne répond viennent en tête (ni plan, ni archive
vue), puis celles que seul Proxmox sauvegarde, puis celles qu'un plan couvre.
Coût : une VM sauvegardée chaque nuit par Proxmox seul n'est pas « non couverte »
mais n'est pas non plus parmi les couvertes ; la page la marque « Proxmox
seulement ».

**L'historique** (`backup_runs`, migration `019`) a une ligne par cible d'un
passage, écrite par le service des sauvegardes à la fin de la cible :

| Colonne | Sens |
| --- | --- |
| `subject`, `pass_at` | le plan, et l'instant de sa tentative (`backup_plans.last_attempt_at`) : les lignes d'un passage le partagent, c'est ce qui compte les cibles du dernier passage |
| `source` | la clé de la source (`database`, `guest:…`) ; **vide** quand le plan entier est refusé avant toute cible |
| `started_at`, `finished_at` | le début et la fin de la cible |
| `result` | `ok` (reçue ; l'élagage manqué laisse `ok` et pose sa clé dans `reason`), `failed` (l'ordre est parti, quelque chose a manqué), `refused` (rien n'est parti) |
| `reason` | la clé d'un refus (`machine.offline`, `backup.prepare_failed`…) ou un mot fermé des ordres ; jamais le texte d'un agent |
| `size_bytes` | la taille de l'archive remise ; NULL quand elle n'est pas connue |
| `destination_id`, `destination_name` | la cible, nom recopié (la destination peut disparaître) |
| `action_run_id` | l'ordre `backup.receive` (à défaut `backup.produce`) |

*Pour la base, la ligne attend la réponse.* L'ordre `backup.receive` part, puis
`serve` suit son état derrière la requête : la ligne n'est écrite qu'à sa fin, `ok`
seulement si l'agent de la destination a écrit l'archive. Un `serve` arrêté
entre-temps n'écrit pas de ligne (comme un passage machine interrompu).

*La purge.* Chaque écriture garde les **400 dernières lignes du plan**
(`backup.MaxRunsPerPlan`) et efface les plus anciennes dans la même transaction.
Aucune autre purge, aucune jointure : l'historique survit au plan supprimé et à la
destination retirée, avec ses 400 lignes au plus.

**Les routes** (lecture seule, ouvertes à l'opérateur **et** au jeton d'API en
lecture ; aucune n'accepte d'écriture) :

| Route | Rend |
| --- | --- |
| `GET /api/backups/inventory` | `sources` (clé, genre, nom, machine, numéro, pilote et conteneurs d'un volume, plans qui la couvrent, archives vues sur Proxmox, dernière exécution et dernière réussie) et `targets` |
| `GET /api/backups/runs?plan=&source=&limit=` | `runs`, les plus récentes d'abord ; `limit` 50 par défaut, 400 au plus ; `limit` < 1 ou illisible : `400 bad_query` |

`GET /api/backups` (la clé publique, les plans) reste fermé aux jetons.

**L'interface** : la page Sauvegardes (v0.5.2 B1 à B5) montre une **carte par
source** ou une **matrice** sources × endroits (bascule « Cartes / Matrice »),
les moins protégées en tête, puis les cibles. « Dernière
sauvegarde » est la plus récente entre la dernière exécution réussie d'un plan et
la plus récente archive vue sur un stockage Proxmox, avec son origine. Un dernier
essai échoué ou refusé après la dernière réussite s'y lit.

**Les volumes dans l'agent.** Le rapport de l'agent (section `services` du signal)
porte, à côté des réseaux, `volumes_complete` et `volumes` : chaque inventaire
(au démarrage, à chaque volume créé ou détruit) liste les volumes et les noms des
conteneurs qui les montent, lus à l'inspection des conteneurs (`Mounts`, type
`volume`). Un dossier de l'hôte monté n'en est pas un. La liste complète remplace
celle de la machine (`machine_volumes`, migration `021`), comme les réseaux. Un
démon qui ne liste pas les volumes ne fait pas perdre l'inventaire : la liste
n'est pas dite complète et `serve` garde celle qu'il avait. Compatibilité : un
agent plus ancien n'envoie pas de volumes (la machine n'en montre aucun jusqu'à sa
mise à jour) ; un serveur plus ancien ignore le champ (`installation.md`).

## Comment restic sauvegarde

Un autre chemin que les archives `age` : la source garde ses sauvegardes
**dans un dépôt restic** sur une machine **cible**. Écran : Sauvegardes.

| Acteur | Rôle | Droit |
| --- | --- | --- |
| La source | Son agent lance `restic backup` (un service : son dossier sous la racine de l'agent ; une VM : `vzdump` en flux, par la porte vzdump). Il reçoit du serveur les deux mots de passe du lien (`restic.provision`) et les garde en `0600` | `restic.produce` (+ `backup.produce` pour une VM) |
| La cible | Son agent lance et surveille **une seule instance** `rest-server --append-only --private-repos --tls` (certificat auto-signé, un an, épinglé par la source, refait si ses noms changent). Il reçoit le mot de passe REST (`restic.user.add`) et en calcule l'empreinte bcrypt ; il applique la rétention chez lui (`restic.retain`), jamais sous son plancher, et vérifie les dépôts (`restic.verify`) | `restic.target` (+ `restic.verify` pour vérifier) |
| Le serveur | Tire, scelle et distribue les mots de passe de chaque lien ; garde les sauvegardes déclarées, leur historique, ce que les agents rapportent ; envoie `restic.target.setup`, `restic.provision`, `restic.user.add`, `restic.user.remove`, `restic.backup`, `restic.retain`, `restic.verify` ; juge la supervision et ouvre les alertes ; porte le relais | — |

### La nuit

La boucle de 15 minutes lance chaque sauvegarde restic qui n'a eu aucune
tentative depuis **l'heure de la nuit**, la même que celle des plans par
archives (`night_hour`, 3 h par défaut : « Quand » du tableau des plans). Une
file par source, les sauvegardes d'une source l'une après l'autre, puis la
rétention de chaque dépôt sauvegardé.

| Ce que ça rapporte | Ce que ça coûte |
| --- | --- |
| Une seule heure à régler ; la base partira par restic (T09-09) à l'heure qu'elle a aujourd'hui | Restic partait à 2 h, **avant** les plans par archives et les tâches vzdump usuelles de 3 h. Depuis T09-02 il part à 3 h **avec** eux : la base, les vzdump de Proxmox et restic se partagent le disque et le réseau à la même heure. Une tâche vzdump de 3 h se déplace dans Proxmox si la charge gêne |

### Un service entier

Une sauvegarde de portée `service` sauvegarde **tout le service**, relu à
chaque envoi (un volume ajouté hier part ce soir) : son dossier Compose, ses
volumes nommés, ses bases détectées. Chaque partie est son **propre instantané**
restic, dans le dépôt de la source, sous un nom de fichier stable.

| Partie | Détectée par | Comment elle part | Instantané |
| --- | --- | --- | --- |
| Dossier | Le projet Compose du service | `restic backup` du dossier sous la racine de l'agent | le dossier |
| Volume | `machine_volumes` (un conteneur du service le monte) | `docker cp <conteneur>:<point de montage>/. -` en flux : l'agent retrouve **lui-même** le conteneur et le point de montage | `volume-<nom>.tar` |
| Base | L'image d'un conteneur du service (`postgres`, `mariadb`, `mysql`, `mongo`) | `docker exec <conteneur> sh -c '<script fixe du moteur>'` : le dump se fait **dans** le conteneur, qui lit lui-même ses identifiants | `database-<conteneur>.sql` (`.archive` pour mongo) |

| Règle | Pourquoi |
| --- | --- |
| Une partie en échec n'arrête pas les autres ; l'ordre est « Échouée » si une seule a échoué, et l'écran montre laquelle (`parts`) | Un dump qui plante ne doit pas faire perdre le dossier et les volumes |
| Une partie « ignorée » (conteneur ou volume absent) n'est pas un échec ; tout ignoré est un échec | Un service sans rien à sauvegarder ne doit pas se dire « à jour » |
| **Aucun secret ne quitte la machine** : l'agent ne lit pas l'environnement des conteneurs pour ça, les scripts de dump sont des constantes du code, le mot de passe d'une base reste dans son conteneur | Banc de non-fuite : une valeur semée dans l'environnement simulé n'apparaît dans aucun argument, sortie, journal, rapport |
| Le serveur n'apprend que `kind`, `name` (nom d'un volume ou d'un conteneur), `state`, une raison de la liste fermée et `bytes_added` | Liste blanche dans `agentwire` (`ResticPartReport`), rejugée côté serveur |
| Un volume copié en marche peut être incohérent ; pour une base, c'est le dump qui compte, pas les fichiers de son volume | Coût dit à l'écran (assistant) |
| Une VM entière : `vzdump` lancé par l'agent de l'hôte Proxmox (`backup.produce`), plus par une tâche Datacenter | Décision de Lucas du 01/11/2026 |

**La supervision se fait sur la page Sauvegardes** : dernière réussite
(gardée même quand le dernier essai échoue : `last_success_at`), retard
(plus de 36 h sans réussite : « En retard »), échec et refus avec leur raison.
Les tâches vzdump que Proxmox mène encore de lui-même (« nuit-pi ») restent
**observées** : la carte le dit (« À remplacer par un plan Kagu ») et
porte le bouton **Remplacer par Kagu**. En tête de page, la carte
**Surveillance** montre les alertes de sauvegarde ouvertes, chacune avec son
geste (« La supervision des sauvegardes ») ; chaque carte de sauvegarde restic
porte son **Test de restauration** (réussi, jamais testé, périmé, ou ce qui
l'empêche, avec la ligne `grant` quand la cible n'a pas
`restic.verify`) et le geste **Vérifier maintenant** au menu « … ».

### Les mots de passe d'un lien

Un lien est une source vers une cible : un dépôt, partagé par toutes les
sauvegardes de cette source vers cette cible.

| Étape | Ce qui se passe |
| --- | --- |
| Première sauvegarde du lien | Le serveur tire deux mots de passe (`crypto/rand`, 32 octets, base64url : 43 caractères) : celui de REST et celui du dépôt. Il les **scelle** avec `secret.key` (`internal/kit/seal`, liés à `restic_links`, à leur colonne et à leur ligne) |
| Distribution | Dans le **secret signé** d'un ordre (`action.SendWithSecret`), jamais dans ses paramètres : `restic.provision` à la source (les deux), `restic.user.add` à la cible (REST seul), `restic.retain` et `restic.verify` à la cible (dépôt seul, le temps de la commande) |
| Sauvegarde suivante du même lien | Les mêmes mots de passe, relus en base |
| Certificat, adresse ou port de la cible changés | `restic.provision` repart à chaque source liée, mêmes mots de passe |
| Utilisateur d'un lien absent du rapport de la cible | `restic.user.add` repart ; un utilisateur sans lien est fermé (`restic.user.remove`) |
| Lien absent du rapport de la source | `restic.provision` repart (état de l'agent refait) |
| Dernière sauvegarde du lien supprimée | `restic.user.remove` à la cible (sans secret) : l'accès est coupé. Le lien est **retiré** (`restic_links.retired_at`) : ni sauvegarde, ni rétention, invisible dans l'API et l'aperçu, mais ses deux mots de passe **restent scellés**. Les données restent sur la cible |
| Même couple source → cible redéclaré | Le lien retiré se remet en service : `restic.provision` et `restic.user.add` repartent avec **les mêmes mots de passe**, le dépôt existant se rouvre |

**Ce que ça coûte, accepté par Lucas le 30/10 :** le serveur détient les clés
des dépôts. Une compromission du serveur (sa base **et** `secret.key`) ouvre
toutes les sauvegardes restic. Ce que ça rapporte : la purge tourne sans
saisie, et une source perdue ne rend pas son dépôt illisible. Une copie de la
base seule ne livre rien : les mots de passe y sont scellés.

### Le chemin se choisit seul, à chaque exécution

| Étape | Ce qui se passe |
| --- | --- |
| 1 | L'agent source teste la cible : TCP, puis TLS avec le certificat épinglé |
| 2 | Joignable : **direct**, restic parle à `rest-server` sans passer par le serveur |
| 3 | Injoignable : **relais** par le serveur (flux SSE de la cible), sans erreur. Raison fermée : `tcp_unreachable`, `tls_failed`, `target_not_provisioned` |
| 4 | Le chemin pris et sa raison sont gardés avec l'exécution. Pour un relais, l'écran dit « pour passer en direct : *source* doit joindre *cible*:*port* » |

Jamais de tunnel entre agents. Aucun module n'ouvre de règle de pare-feu : il
dit ce qu'il faut ouvrir. Le relais est pour de petits volumes : chaque octet
traverse le serveur deux fois (essai #367, limite 9). L'exécuteur du relais
écrit dans **le même `rest-server`**, sous l'utilisateur du producteur (son
mot de passe REST, reçu par `restic.user.add`) : `--private-repos` le borne à
son dépôt.

### La rétention, appliquée par la cible

| Fait | Comment |
| --- | --- |
| Quand | Après les sauvegardes de la nuit, pour chaque dépôt qui a reçu un instantané. **Une seule à la fois**, et jamais pendant une sauvegarde du même dépôt (le verrou par dépôt du serveur ; une sauvegarde lancée pendant ce temps : `restic.backup_running`) |
| Quoi | `restic forget --prune --group-by host,paths`, local à la cible, avec le mot de passe du dépôt écrit le temps de la commande. Plusieurs sauvegardes sur un dépôt : chaque compte prend **le plus large** d'entre elles |
| Défaut | 14 nuits, 8 semaines, 3 mois. Une rétention toute à zéro est refusée (`restic.retention_invalid`) |
| Plancher | Tenu par la cible (`retention-floor.json`), sept nuits par défaut, relevé par `restic.target.setup` (`retention_floor`), **jamais abaissé par un ordre** : l'effacer sur la machine. Rapporté dans le signal de la cible |
| Sous le plancher | Refusé à la saisie (`restic.retention_below_floor`) ; la nuit ne l'envoie pas et le note refusé (`retention_below_floor`). La cible reste juge : son propre refus est le résultat gardé |
| Baisser une rétention | **Interface seule** (`PUT …/restic-backups/{backup}`, jamais un verbe). Si un compte baisse, la fenêtre exige le **nom de la sauvegarde**, tapé tel quel, et le serveur le redemande (`confirm_name`, sinon `restic.retention_confirm_name`) ; une hausse ou un renommage ne demande rien. La baisse faite écrit une ligne d'audit `restic_backup.retention_lower` (comptes d'avant et d'après). Coût : un champ de plus à taper, pour un geste qui fait effacer plus de nuits à la cible |
| Résultat | Sur le lien (`restic_links.retain_*`) ; l'aperçu le montre sous `retention.last_forget` |

Ce que ça rapporte : un serveur compromis ne vide pas un dépôt par une
rétention vide ; il garde au moins le plancher.

### Ce qui est chiffré, ce qui est stocké

| Fait | Où |
| --- | --- |
| Mots de passe REST et du dépôt | Base, **scellés** (`restic_links`, `secret.key`) ; la source en `0600` ; la cible garde le REST (`0600`, pour le relais) et son empreinte bcrypt. Jamais dans un paramètre d'ordre, un run, l'audit, un journal, une réponse d'API, un événement vers un autre agent. Banc de non-fuite dans les tests de l'agent et du serveur |
| Certificat public de la cible | Rapporté par la cible, envoyé aux sources |
| Clé privée du certificat | Sur la cible, jamais rapportée |
| Plancher de rétention | Sur la cible ; rapporté, gardé en base pour juger la saisie |
| Cibles, liens (retirés compris), sauvegardes, 60 dernières exécutions par sauvegarde, dernière rétention par dépôt, tâches vzdump observées | Base, migration `032_restic` |
| Les parties de la dernière exécution d'un service (`kind`, `name`, `state`, raison fermée, octets), par sauvegarde et par exécution | Base, migration `033_restic_parts` |
| La dernière vérification de chaque dépôt (ordre, état, raison fermée, instant, **comptes** : instantanés, fichiers, octets) et sa dernière réussite, gardée quand un essai échoue | Base, migration `034_restic_verify` (colonnes `verify_*` de `restic_links`). Jamais un nom de fichier, un chemin ni un contenu |
| Une sauvegarde vise **une cible ou une destination externe, exactement un** (`CHECK`) | Base, migration `064_restic_backups_destination` (`restic_backups` refaite : `target_machine_id` nullable, `destination_id`) |
| Une destination externe : nom, adresse, seau, région, préfixe, rétention, case « base », état de « Tester » et son verdict (`scoped`, `locked`, `single_machine` : NULL tant que rien n'est éprouvé ; `unlocked_reason`) ; **clé de secours scellée** (jamais relue par une route) | Base, tables `external_destinations` (064 pour la table, 068 pour ses colonnes, 074 pour le verdict, 075 pour `database_included`, la case « base », 082 pour le genre `sftp` et `sftp_host_key_fp`) |
| Une source par machine et par destination : son chemin de dépôt, ses **trois secrets scellés** (clé d'accès, clé secrète, mot de passe du dépôt), sa mise à disposition, ses deux essais du dernier « Tester » (ordre, état, issue fermée), sa dernière rétention et sa dernière vérification (comptes, dernière réussite gardée) | Base, `external_sources` (068, 074 pour les essais), secrets scellés **par ligne** (`secretColumns`, clé de ligne `destination_id/machine_id`) ; `sftp_public_key` (082) : la clé **publique** tirée par la machine, en clair (rien de secret) |
| L'objet témoin `kagu-witness-<aléa>` de chaque « Tester » | Chez le fournisseur, sous le dépôt de la source, en version : il part avec la rétention du seau |
| Les services sortis du plan d'une destination, par qui et quand | Base, `external_exclusions` (068), ligne emportée avec son service ou sa destination |
| La case « sauvegarder cet environnement » | Base, `environments.backup` (068), cochée par défaut : la migration ne décoche personne |
| Les identifiants et le mot de passe du dépôt, chez la source | État de l'agent, `restic/external/<id>/` : trois fichiers `0600` et un `state.json` sans secret, écrit en dernier |
| Suppression | Impossible depuis la source : `--append-only`, et le relais n'accepte `DELETE` que sur `locks/` (deux barrières de plus : courtier et exécuteur de la cible). Aucune route ni aucun verbe ne lance `restic.retain` (un test du code le garde) (le verbe `restic.backup.verify` lance `restic.verify`, qui n'écrit ni n'efface rien) : seule la nuit du serveur, vers une machine qui tient `restic.target` |
| Clé perdue (`kagu secrets forget`) | Les mots de passe des liens sont vidés : les sources sauvegardent encore avec les leurs, la cible ne purge plus ces dépôts (`restic.link_secret_lost`) |
| Clé perdue, destinations externes | Les identifiants, les mots de passe et la clé de secours sont vidés en base : les sources sauvegardent encore avec ceux qu'elles gardent, mais « Tester » ne peut plus les leur renvoyer (`restic.destination_secret_lost`) |

### Comment restic se vérifie

Un dépôt n'est sûr que s'il se relit. La cible le vérifie **chez elle, sans
que personne saisisse rien** : le mot de passe du dépôt est celui que le
serveur détient (même chemin que la rétention).

| Étape | Ce qui se passe |
| --- | --- |
| Quand | Chaque dépôt (une source vers une cible) **une fois par semaine**, à la suite de la nuit ; un essai raté est rejoué dès la nuit suivante. À la main : menu « … » de la carte → **Vérifier maintenant** (`POST /api/machines/{id}/restic-backups/{backup}/actions/verify`, verbe `restic.backup.verify`). Une cible sans `restic.verify` est passée sans bruit : l'alerte « test de restauration périmé » dit pourquoi |
| Verrou | Le dépôt est réservé comme pour une sauvegarde ou une rétention : jamais deux à la fois (`restic.backup_running`) |
| 1. Structure | `restic check --read-data-subset 5%` : la structure, et une tranche des données relue. Un dépôt abîmé : `check_failed`, avec la fin de la sortie de restic (des noms de paquets) |
| 2. Relecture | Pour le dernier instantané de chaque ensemble de chemins (8 au plus), le **plus petit** fichier non vide et le **plus gros** sont relus par `restic dump`, jusqu'à 16 Mio chacun, vers une sortie qui compte les octets et les jette. Un fichier qui ne se relit pas en entier : `restore_failed`. Aucun fichier à relire : `repo_empty` |
| Rapport | La cible rapporte **trois comptes** (`ResticVerifyReport` : instantanés, fichiers, octets), rejugés contre leurs bornes ; hors bornes, la vérification compte pour un échec `unknown` |

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| Une relecture en mémoire n'est pas une restauration complète : elle prouve que les blocs se trouvent, se déchiffrent et se reconstituent, pas que l'application relira ses fichiers | Rien n'est écrit sur le disque de la cible : pas de dossier temporaire, pas de clair qui traîne, pas de disque plein |
| 5 % des données sont relues à chaque passage, pas tout | Un passage dure des secondes à quelques minutes, même pour un dépôt de plusieurs Gio ; une image de VM n'est jamais restaurée en entier |
| Le droit `restic.verify` s'ajoute à `restic.target` | La cible garde les mots de passe qu'elle avait déjà : le droit rend visible ce qu'elle en fait |

**Aucun secret ne quitte la machine** : le mot de passe est un fichier `0600`
le temps de l'ordre, jamais un argument ni une variable, effacé quoi qu'il
arrive et masqué dans toute sortie. Le serveur n'apprend que les comptes, la
raison fermée et l'état. Banc de non-fuite : `restic_verify_test.go` (agent :
mot de passe, nom de fichier et contenu semés, absents du résultat et du
journal) et `api_restic_verify_test.go` (serveur : mot de passe absent de la
base en clair, de l'API, de l'audit, du journal).

### Comment on parcourt une sauvegarde

La page Sauvegardes ouvre les sauvegardes restic dans un **explorateur de
fichiers** (fenêtre `/sauvegardes/parcourir/{machine}/{sauvegarde}`, depuis le
menu « … » de la carte, la matrice ou « Accéder à mes sauvegardes »). Il lit ; son bouton
**Restaurer** envoie la restauration à la machine source.

| Étape | Ce qui se passe |
| --- | --- |
| Ordre | `POST /api/machines/{id}/restic-backups/{backup}/actions/browse` (verbe `restic.backup.browse`), corps `{snapshot, path}`. Sans `snapshot` : la liste des instantanés ; sinon le contenu du dossier `path` de cet instantané. La requête **attend** la cible (45 s au plus) : l'ordre `restic.browse` part à la cible avec le mot de passe du dépôt dans son secret signé |
| Cible | `restic snapshots --json`, ou `restic ls --json <instantané> <dossier>` ; le mot de passe est un fichier `0600` effacé après. Seuls les **fils directs** du dossier sont gardés, 2 000 au plus (`truncated` sinon) ; l'identifiant et le chemin demandés sont jugés avant tout lancement |
| Liste blanche | `ResticBrowseReport` : par instantané l'identifiant, l'instant, 8 dossiers au plus ; par fichier le nom (jamais un chemin), la nature (`dir`, `file`, `link`, `other`), la taille, la date. **Rien d'autre** : ni hôte, ni étiquettes, ni propriétaire, ni cible d'un lien, ni contenu, ni sortie brute de restic. Rejugé par le serveur contre ses bornes |
| Gardé ? | **Non** : les noms vont à l'écran qui les demande, dans un créneau en mémoire le temps de la requête. Ni base, ni journal, ni run (`GET /api/actions` ne montre ni nom ni mot de passe). L'audit note `restic_backup.browse` avec l'instantané et le dossier, jamais un nom de fichier |
| Sorties | Aujourd'hui une seule : le bouton **Restaurer** (« Comment on restaure »). L'explorateur lui-même ne modifie rien |

L'explorateur est un **composant générique** (`web/src/components/FileExplorer.tsx`) :
il reçoit une **source** (`loadViews` : les vues, ici les instantanés ; `list(vue,
dossier)` : le contenu d'un dossier) et des **sorties** (ce qu'on peut faire de
la sélection). Il ne sait rien de restic. Le futur module **Fichiers** (éditer
les configurations Traefik ou Authelia d'une machine) lui donnera une source
« système de fichiers vivant » lue par l'agent, sans réécriture ; cette source,
l'édition et tout droit d'écriture restent à faire. Clavier : ↑ ↓ bouger, Entrée
ouvrir, Espace cocher, Retour arrière remonter, Échap fermer.

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| Un droit d'agent de plus (`restic.browse`), et des noms de fichiers qui passent par le serveur, même sans y rester | On parcourt ses sauvegardes sans mot de passe ni ligne de commande : « où est mon fichier, dans quelle nuit » se lit à l'écran |
| Une cible hors ligne ou sans le droit ne répond pas (refus dit, avec la ligne `grant` du droit) | Les autres parties de la page ne dépendent pas d'elle |
| La réponse de la cible suit le débit des signaux d'une machine (0,5 par seconde, rafale de 30) : un parcours très rapide peut attendre quelques secondes | Le serveur n'ouvre aucune voie de plus vers la cible ; la requête abandonne à 45 s (`restic.browse_timeout`) |

Banc de non-fuite : `agent/restic_browse_test.go` (mot de passe, nom d'hôte,
étiquette, propriétaire, cible de lien semés, absents du résultat et du journal)
et `server/api_restic_browse_test.go` (mot de passe et nom de fichier absents de
la base, de l'aperçu, des runs, de l'audit et du journal).

### Comment on restaure

Le bouton **Restaurer** de l'explorateur remet **un fichier ou un dossier** d'un
instantané **à côté de l'original**, sur la machine source.

| Étape | Ce qui se passe |
| --- | --- |
| Écran | Un seul nom coché (ou le dossier ouvert, jamais la racine). **Restaurer** pose la confirmation en ligne, qui dit le **chemin exact** : `<chemin>.restaure-<AAAAMMJJ-HHMMSS>`. L'horodatage est celui du navigateur, montré puis envoyé tel quel |
| Ordre | `POST /api/machines/{id}/restic-backups/{backup}/actions/restore` (verbe `restic.backup.restore`, **à confirmation** : un jeton dépose une demande que l'opérateur confirme dans l'interface), corps `{snapshot, path, stamp}`. Le serveur juge la forme, le droit `restic.restore` de la **source** et la couverture de `files.write`, puis envoie `restic.restore` à la source et rend l'ordre ; son état et sa raison se lisent sur l'ordre |
| Agent | Jugé avant d'écrire : forme, droit, restic présent, lien provisionné, destination sous `files.write` après résolution des liens, **destination absente** (`path_exists` sinon : ni écrasement, ni suffixe numéroté). restic restaure (`--no-lock`) dans un dossier temporaire **créé à côté** de la destination, l'agent le déplace à sa place et efface **ce seul dossier temporaire** (le sien). Un chemin absent de l'instantané : `path_not_in_snapshot` |
| Écriture | Rejugée sous **la racine du droit `files.write`, ouverte une fois** (`os.OpenRoot`) : aucun lien suivi entre elle et le dossier de la destination, un lien posé après l'acceptation est refusé `path_outside_right`. Le dossier temporaire se crée, le déplacement se fait sous cette racine ; restic reçoit le dossier temporaire **ouvert** et y écrit par `/proc/self/fd/3` : son chemin n'est plus relu. Coût : un lien qui reste dans le droit, accepté à l'acceptation, est refusé à l'écriture |
| Chemin | Le même que la sauvegarde : direct si la cible répond, par le relais sinon |
| Mot de passe | **L'ordre n'en porte aucun** : la source relit le mot de passe du dépôt dans le fichier de son lien (`0600`), qu'elle détient déjà pour sauvegarder. Il ne voyage pas, donc ne peut fuir ni d'un ordre, ni de l'audit, ni d'une réponse ; masqué dans toute sortie de restic |
| Dépôt | Lu seulement : `--no-lock` (aucun verrou posé, donc aucun `DELETE`), et la règle du dépôt refuse de toute façon un `DELETE` sur les données et les instantanés |
| Audit | `restic_backup.restore` : qui, la sauvegarde, l'instantané, le chemin source, la **destination exacte**, la machine source et la cible. Jamais un mot de passe |

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| Un droit d'agent de plus (`restic.restore`), en plus de `files.write` pour dire où | On remet un fichier d'un clic, sans ligne de commande ni mot de passe |
| L'agent écrit sur sa machine, dans un dossier voisin de l'original | Jamais par-dessus, jamais de suppression : le pire cas est une copie en trop, à effacer à la main (il n'y a pas de verbe qui la défasse) |
| Une copie déjà présente refuse la suivante tant que l'horodatage ne change pas | Aucun suffixe numéroté en silence : on sait toujours quelle copie est laquelle |
| Les restaurations de base, de volume et de VM restent des commandes (« Accéder à mes sauvegardes ») | Elles remplacent des choses vivantes : hors de ce droit |

Banc de non-fuite : `agent/restic_restore_test.go` (mot de passe semé absent
des résultats et du journal ; original intact ; destination existante refusée ;
chemin hors `files.write`, lien symbolique et `..` refusés ; rien d'écrit en
cas d'échec ; lien posé entre l'acceptation et l'écriture, R-A1-10) et `server/api_restic_restore_test.go` (aucun secret dans l'ordre,
la réponse, l'audit, le journal, la base ; droit absent ; audit de la
destination).

### Restaurer un service : l'essai et la restauration en place

Deux gestes du menu « … » de la carte d'une sauvegarde restic **de portée
service** (R-E3-9, R-SAUV-4, R-E3-20). Par défaut on restaure **à côté**
(« Comment on restaure ») ; ici, ce sont les **dernières parties réussies** du
service, chacune par **l'identifiant complet de son instantané**, jamais
`latest` : avec l'instantané de sûreté pris juste avant, « le dernier » serait
celui-là.

| Ce que la source rapporte | Où ça vit |
| --- | --- |
| `snapshot_id` de chaque partie réussie (`ResticPartReport`) | Dans le JSON des parties de `restic_runs.parts` et `restic_backups.last_parts` : aucune colonne, aucune migration |
| Un passage d'avant ce champ, ou sans l'instantané du dossier | **Ne se restaure ni en place ni à l'essai** : le geste est grisé, avec sa raison (`restic.restore_no_snapshot`). La vue la lit (`trial_blocked`, `in_place_blocked`), l'écran ne la recalcule pas |

| | Essayer la restauration | Restaurer en place |
| --- | --- | --- |
| Niveau | 2 : un jeton dépose une demande, la personne la confirme | **3** : la personne seule, en **tapant le nom du service** |
| Route | `POST …/restic-backups/{backup}/actions/restore`, corps `{trial: true}` (verbe `restic.backup.restore`) | Sa propre route `POST …/restic-backups/{backup}/actions/restore-in-place`, corps `{name}` : verbe `restic.backup.restore_in_place` du registre, niveau 3, `Token: false` avec sa raison ; **403 à tout jeton**, rendu par la liste blanche avant le handler, et une demande de `restic.backup.restore` qui porterait `in_place` est refusée au dépôt comme champ inconnu ; sans le nom exact, 422 `restic.restore_name_mismatch`, rien ne part |
| Ce qui part | Un seul ordre `restic.restore@2` : mode `beside`, `trial`, une partie par instantané | Une **chaîne** (`action.Chain`, sujet `restore:<sauvegarde>:<id>`) : arrêter le service (s'il tourne), **instantané de sûreté**, restaurer, relancer, **juger la santé** (`step.restore.health`, T09-16). Chaque maillon est une étape cochée de `gesture_steps` ; `GET …/restorations/{subject}` les rend, avec `finished` et `note` (la clé de la phrase que l'écran ajoute quand la santé a arrêté la chaîne, vide sinon) |
| Ce que l'agent fait | Restaure chaque partie dans un dossier temporaire voisin, **mesure** (fichiers, octets), lit **la fin de chaque export SQL** (le marqueur de l'outil, `pg_dumpall` ou `mariadb-dump`, en dernière ligne qui dit quelque chose : les lignes `--` vides de clôture de `pg_dumpall` ne comptent pas ; complet, coupé, ou « non vérifiable » pour une archive mongo), puis **efface la copie**. Un export coupé fait échouer l'essai (`dump_failed`) | Remplace le dossier du service par celui de l'instantané (l'ancien est déplacé, effacé seulement quand le nouveau est en place) et dépose les exports des bases **dans** ce dossier |
| Place libre | `restic stats --mode restore-size` contre `fsx.FreeBytesUnder` : sans la place, **refusé** avec `disk_full`, avant de restaurer | Pareil : le dossier d'avant reste |
| Où | La destination vient **du service** (l'agent déduit son dossier sous la racine des services), jamais d'un chemin de l'ordre : l'écrasement d'un chemin libre n'existe pas. Il faut `files.write` sur la racine des services (on écrit dans le parent du dossier) | |
| Audit | `restic_backup.restore` avec `mode` (`trial` ou `in_place`), les instantanés `genre:identifiant`, le sujet ou l'ordre | |

L'ordre de la chaîne est celui de R-VIE-10 **pour la restauration seule** :
jamais des données restaurées sous un service qui tourne. Un maillon en échec
**arrête la chaîne** : le service reste arrêté (ou, si c'est la santé, **tel
quel**, relancé), l'instantané de sûreté est gardé, l'écran montre l'étape en
échec. Un agent qui n'annonce pas `restic.restore@2` est refusé avant que le
service soit arrêté (409 `action.agent_outdated`, R-B2-8), à l'essai comme en
place ; en place, il l'est aussi sans `docker.health`.

**La santé** (R-E3-9, T09-16). Dernier maillon : l'ordre `docker.health`
(`deploy.Service.Health`, droit `docker.update`, `ServiceParams`, porte
l'identifiant du service : le verrou de R-D1-6 tient la chaîne jusqu'au bout).
L'agent le juge par `watchHealth` et `judgeContainers`, **la règle de la fenêtre
d'une montée** (une seule définition) : avec le filet par défaut, 5 minutes pour
que chaque conteneur soit sain (`healthy`) ou, sans `HEALTHCHECK`, tienne en
marche 2 minutes sans redémarrer. Sain : étape cochée, chaîne finie. Pas sain à
temps : `service_unhealthy`, étape rouge, **rien n'est relancé, remis ni
retiré** (pas de retour en arrière : il n'y a pas de version d'avant à
reprendre), le journal des conteneurs en défaut part avec l'échec (valeurs de
l'`.env` masquées), et l'écran dit que le service est laissé tel quel et que
l'instantané de sûreté est gardé. L'ordre ne change pas la vie du service. T09-15
réemploie ce maillon.

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| Un maillon de plus : jusqu'à 5 minutes de service tenu par le verrou (aucun geste ne passe) ; la file des ordres longs de la machine n'attend pas (R-D1-6), comme pour la fenêtre d'une montée | La restauration ne finit pas « réussie » sur un service qui boucle |
| Pas de reprise automatique : un service malsain reste malsain | L'état restauré est gardé tel quel pour qu'on le regarde ; l'instantané de sûreté reste là | « Revenir aussi aux données d'avant »
(R-D2-14) n'en fait pas partie : c'est T09-15.

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| Le service est **arrêté** le temps de la restauration | Jamais des données restaurées sous un service qui tourne |
| L'instantané de sûreté est pris service arrêté : **sans l'export des bases** (un export se fait dans un conteneur qui tourne) ; les fichiers de la base sont dans le dossier du service s'il les y a | Il existe avant l'écrasement : un échec du maillon arrête tout avant d'écraser |
| Les exports de bases sont **déposés** dans le dossier, **pas importés** (l'agent ne sait pas importer dans un conteneur) ; les **volumes nommés** ne sont pas restaurés en place | On ne casse pas une base en marche ; l'essai les contrôle quand même |
| Un dossier de service qui est, ou contient, **un point de montage** (`data/` sur un autre disque, un bind) ne se restaure **pas en place** : l'agent lit `/proc/self/mountinfo` (`fsx.MountPointsAtOrBelow`) sur le dossier résolu et refuse `path_mounted` avant d'écrire, ou `path_unwritable` si la table est illisible. Le refus tombe **après** l'arrêt du service et l'instantané de sûreté (le serveur ne voit pas les montages) : le service reste arrêté, comme pour tout échec de la chaîne. À la main : démonter, restaurer, remonter | L'ancien dossier n'est pas effacé à travers le montage (l'autre disque vidé), et le montage ne recouvre pas la copie au démarrage suivant. L'essai reste permis (restaure à côté). `TestR_E3_21_*` |
| Sur un stockage non verrouillé, le serveur peut oublier l'instantané de sûreté puis le purger | Sur un stockage verrouillé, il se restaure depuis sa version (R-E3-15, essai E09-06) |

Bancs : `agent/restic_restore_service_test.go` (remplacement, essai, export
coupé, place, partie en échec, `files.write`), `agent/service_health_test.go` (`TestR_E3_9_*` : sain, en défaut, jamais sain, agent qui s'arrête), `server/api_restic_restore_service_test.go`
(nom exact, instantané de sûreté **avant** l'écrasement, chaîne arrêtée, `TestR_VIE_10` (échec des données : service resté arrêté), jeton
refusé, rejeu refusé au dépôt (400, `in_place` est un champ inconnu), passage sans instantanés de parties).

### Remplacer une machine perdue

| Étape | Ce qui se passe |
|---|---|
| Geste | `POST /api/machines/{id}/actions/replace`, niveau 3, nom de la machine perdue tapé ; fermé aux jetons. |
| Refus | Machine encore en ligne ; machine neuve qui a déjà des services ou une sauvegarde externe ; machine Kagu (elle se remplace par `setup --restore`). |
| Annuaire | Seul geste qui change `machine_id` d'un service (R-OBJ-12) : `PUT` et `apply` le refusent (`directory.machine_fixed`). |
| Par service | Dépôt de l'ancienne machine ouvert, `data/` et `.env` restaurés dans le dossier absent (`restic.restore` en place), puis `docker.update` sans `.env` envoyé : aucun secret tiré (R-E3-11). |
| Clé du serveur | Une ligne `agent trust set server-key` par machine qui ne l'a pas ; jamais `add` (R-A3-14). |

| Machine Kagu | `setup --restore` (S3 seulement) : base et `secret.key` de la dernière archive du dépôt `…-local`, ouvert par le mot de passe que la clé de secours dérive ; `server.key` neuve tirée par `serve` ; agent local ré-enrôlé sur `local` (`local-enrollment/replacement`, l'ancien révoqué) ; puis le geste sur `local` lui-même (`local-machine/replace`), qui ne déplace rien. |
| Secrets des dépôts | Les identifiants et le mot de passe du dépôt de la machine perdue sont rescellés pour la ligne de la nouvelle, dans la transaction. |

Coût : une destination SFTP ne se relit pas par `setup --restore` (la clé SSH
de la machine perdue est partie avec elle) ; la base se restaure alors à la
main (`backup restore`).

### La supervision des sauvegardes

Décision de Lucas du 01/11/2026 : **elle vit dans ce module**, pas dans
« Tâches », pas par des webhooks Proxmox. Un passage lit l'aperçu de la page
Sauvegardes (la même source que l'écran), en tire des **constats**
(`restic.Finding`) et les donne au moteur des alertes
(`alert.Engine.BackupsJudged`), qui ouvre, aggrave et reprend. Il tourne à
chaque tour de la boucle (15 min) et à chaque fin de vérification. Les
alertes sont celles de la boîte « Alertes » : canaux, silences et lecture
y sont les mêmes ; la page Sauvegardes en montre les ouvertes dans sa carte
**Surveillance**, avec leur geste.

| Alerte | S'ouvre quand | Se résout quand | Gravité |
| --- | --- | --- | --- |
| `backup_stale` « Aucune sauvegarde réussie depuis… » | Une sauvegarde restic ou un plan d'archives n'a pas réussi depuis **36 h** (depuis sa création, si elle n'a jamais réussi). Les tâches vzdump que Proxmox mène encore ne sont pas jugées | Une réussite | attention ; danger au-delà de **7 j** |
| `backup_failed` « Sauvegarde en échec » | Le **dernier essai** d'une sauvegarde (de service, ou la base) a échoué, sans attendre les 36 h de `backup_stale` (R-E3-7). Un refus d'agent n'en est pas un : il a son état « refusée » et sa raison. Une alerte par sauvegarde | Une réussite | attention |
| `restore_test_stale` « Test de restauration périmé » | Le dernier test réussi d'un **dépôt** date de plus de **14 j** (depuis la plus ancienne sauvegarde du dépôt, s'il n'a jamais réussi). Une alerte par dépôt, nommé « source → cible », ou « source → destination » (objet `repo:<source>>external:<id>`) | Une vérification réussie | attention ; danger au-delà de **30 j** |
| `source_unprotected` « Source sans plan » | Une base, un invité ou un service déclaré n'a aucune protection (ni restic, ni archive, ni tâche Proxmox). Pas un volume (il suit son service), pas une source que l'hôte n'a pas su lire (« inconnue » n'est pas « aucune »). **Seulement quand le module est en service** (au moins une protection existe) : une installation neuve ne sonne pas | La source est couverte | attention |
| `target_full` « Cible presque pleine » | La cible, en marche, garde des sauvegardes et a moins de place libre que le plus grand de ses ajouts récents ×2 (1 Gio au moins) | Plus de place | attention ; danger sous le plus grand ajout (ou 256 Mio) |
| `target_unreachable` « Cible injoignable » | La cible garde des sauvegardes et sa machine est hors ligne, ou `rest-server` est arrêté ou en erreur | Elle reçoit de nouveau | danger |

Les seuils sont des constantes du code (`restic/supervise.go`), non réglables :
le réglage est une décision à prendre (voir le rapport). `target_full` ne
double pas « Disque presque plein » : celle-ci mesure un volume à 85 %, celle-là
dit que la prochaine nuit ne tient pas, et nomme les sauvegardes touchées ; les
deux peuvent sonner pour le même disque. Une alerte part avec sa machine
(source ou cible) retirée.

### La base vers une destination externe

Quand la base est cochée pour une destination, la nuit de la **machine Kagu**
fait : archive → dossier. Deux ordres, deux maillons d'un `action.Chain`
(`restic.runDatabaseRow`), menés dans le passage de la machine, avec ses
services :

| Étape | Ce qui se passe |
| --- | --- |
| 1. L'archive | `backup.Service.SendDatabaseArchive` prépare l'archive du plan `database` (clé, `kagu.db`, `secret.key`) et l'envoie par `backup.receive` à l'agent de **la machine Kagu**, dans son dossier fixe `/var/lib/kagu-agent/database-backups` (`brand.AgentDatabaseBackupsDir`), puis `backup.prune` (`Plan.Keep`). **Une archive chiffrée reste donc sur la machine Kagu**, dans ce dossier de l'agent. La destination du plan n'est pas lue : tant qu'une destination externe porte la base, la nuit du plan est menée une seule fois, par restic (`RunIfDue` saute le plan) |
| 2. Le dossier | Le maillon suivant ne part que quand `backup.receive` est fini : `restic.backup` de portée `database`, vers `external:<id>`. L'ordre ne porte **aucun chemin** : l'agent sauvegarde son dossier `database-backups`, celui que couvre son `backup.receive`, jugé étage par étage (un lien n'est pas suivi). Droit `restic.database` ; l'ordre est au numéro 3, refusé avant l'envoi à un agent qui ne l'annonce pas (`action.agent_outdated`). Le serveur ne l'envoie qu'à la machine Kagu |
| Un échec | L'archive refusée ou échouée (nom présent, `archive_too_large`, `disk_full`…) arrête la chaîne : restic ne part pas (le dossier d'hier est déjà dans l'instantané d'hier), la ligne de la base chez la destination est « refusée » sous la raison de l'archive, et **une** `backup_failed` s'ouvre, celle de l'archive. Un échec de `restic.backup` ouvre la sienne ; la réussite suivante la reprend. Un refus avant l'ordre (machine hors ligne, droit, clé manquante) ne dit que `backup_stale` à 36 h |
| Lancer maintenant | `backup.plan.run` lance la même chaîne (`backup.RunNow` délègue au porteur tant que la base est portée) : pas de seconde route |
| Le plan | Une ligne de `restic_backups` de portée `database` (migration `075`) par destination qui porte la base, créée par `SyncPlan` comme celle d'un service : elle porte l'état, l'historique et l'alerte |

**Ce que ça coûte** : un disque de plus utilisé sur la machine Kagu (`Plan.Keep`
archives, 2 Gio au plus chacune) et une archive chiffrée (`age`, la phrase n'y
est pas) de plus sur la machine qu'on veut pouvoir perdre. **Ce que ça rapporte** :
la base part hors de la machine Kagu sans seconde machine à entretenir, y
compris sous « Observer », **à condition que restic soit présent sur la machine
Kagu** : `setup` ne l'installe pas sous « Observer » (`toolsSkipped`) ; sans lui,
la destination externe est refusée (`restic_missing`) et la base ne part pas. Sous
« Observer », restic se pose à la main ; la question restic de `setup` sous
« Observer » attend une décision de Lucas (ARB-69 §3.2). Le plan de la base doit
exister (clé, plan) : sans lui, la nuit est refusée (`backup.plan_missing`) et la
ligne le dit. La case « la base de Kagu » est la première ligne du plan de la
destination ; décochée, elle dit « sortie du plan », sans alerte.

### La destination externe (S3)

Un stockage S3 loué, où **chaque machine source a son dépôt restic**. Il n'y a
pas de machine cible : la **source** sauvegarde, purge et vérifie seule son
dépôt, au droit `restic.database`, que `restic.produce` couvre. Écran : Sauvegardes › « Destinations
externes ». Les gestes ci-dessous sont de **niveau 3** : on y saisit un secret,
aucun jeton n'y va (registre `internal/gesture/verb`, `Level: 3`).

| Acteur | Rôle | Droit |
| --- | --- | --- |
| La source | Reçoit ses identifiants et le mot de passe de son dépôt (`restic.external.provision`), les garde en `0600`, sauvegarde (`restic.backup` vers `external:<id>`), purge (`restic.retain`) et vérifie (`restic.verify`) **son** dépôt | `restic.database` (`restic.produce` le couvre) ; `restic.produce` pour un service |
| Le serveur | Tire la clé de secours, dérive les mots de passe, scelle tout en base, calcule le plan d'office, envoie les ordres à la source, juge la supervision | — |
| Le stockage | Garde les dépôts, un par machine source | — |

| Étape | Ce qui se passe |
| --- | --- |
| Créer | `POST /api/backups/external-destinations` : nom, adresse (`https://`, ou `http://` vers la boucle locale), seau, région, préfixe (le nom du produit par défaut) et, **par machine source**, sa clé d'accès et sa clé secrète, bornées à son préfixe. Le serveur tire la **clé de secours** (256 bits, `crypto/rand`), la **scelle** en base et la rend **une seule fois** dans la réponse : aucune route ne la rend ensuite, ni à l'opérateur ni à un jeton. Le chemin du dépôt d'une machine est calculé une fois par le serveur, `<préfixe>/<nom de la machine>-<8 premiers caractères de son id>` : un renommage ne change pas son dépôt |
| Le mot de passe du dépôt | **Dérivé**, jamais tiré : HKDF-SHA-256 de la clé de secours, sans sel, étiquette `kagu/restic/<id machine>` (celle de la base : `kagu/database`) ; 43 caractères en base64url. Les étiquettes sont **figées**, écrites en clair dans `brand` (`RecoveryMachineLabelPrefix`, `RecoveryDatabaseLabel`) et épinglées par un test à valeur connue : elles ne suivent jamais le nom du produit. Raison : elles lient des données **au repos** (des dépôts) que la clé de secours doit rouvrir après un renommage ou une réinstallation ; seules les étiquettes qui lient deux parties d'une même version (signature d'ordre, preuve d'agent, secret scellé) suivent `ID`. Avec la clé, on retrouve le mot de passe de chaque dépôt |
| Tester | `POST …/{id}/actions/test` : trois étapes, chacune quand **toutes** les sources ont fini la précédente (`restic.Service.advanceTest`), puis le jugement. Le verdict d'avant s'efface d'abord (« non vérifié »). **1. Mise à disposition** : l'ordre `restic.external.provision` part à chaque source. Paramètres : destination, sorte, adresse, seau, région, chemin du dépôt. **Secret scellé pour l'agent** : clé d'accès, clé secrète, mot de passe du dépôt. L'agent les écrit en `0600` sous `restic/external/<id>/`, crée le dépôt (`restic init`, qui crée aussi le seau absent ; un dépôt déjà là n'est pas un échec) puis le relit (`restic cat config`) : on ne relit pas d'abord, restic réessaie un seau absent pendant des minutes. L'état n'est écrit qu'après la relecture réussie. **2. L'objet témoin** (R-E3-15) : `restic.external.witness`, **sans secret** ; la source joue l'essai avec **ses** identifiants, relus dans son état `0600` (jamais ceux d'administration du seau : l'ordre n'a aucun champ pour en porter). Elle écrit `<son dépôt>/kagu-witness-<aléa>`, l'efface, cherche la version qui demeure (`GET ?versions&prefix=`), la relit (`HEAD ?versionId=`, 200 exigé : un 403 qui suivrait une signature fausse n'est pas un verrou), puis tente de l'effacer (`DELETE ?versionId=`). Seul un **403** fait `version_protected` ; sinon `version_deletable`, `versions_off`, `versions_unreadable` ou `inconclusive` (réseau, 5xx, tout autre statut). Le corps de la réponse n'entre pas dans le verdict. Une écriture refusée fait échouer le test (`restic.destination_write_refused`), sans verdict. Le témoin reste chez le fournisseur, en version, et part avec la rétention du seau. **3. Le voisin** (R-E3-14), avec deux sources ou plus : `restic.external.neighbour`, sans secret, un ordre par source qui porte les dépôts de **toutes les autres** (chacun jugé par `IsExternalRepoPath`, jamais le sien) ; la source liste chacun (`GET ?list-type=2&prefix=`), sans rien lire, écrire ni effacer : un seul qui répond fait `listed`, `refused` ne se dit que si tous refusent (403). **Le jugement** (`restic.judgeVerdict`, la seule définition) : `locked = 1` si chaque source a vu l'effacement refusé, sinon `0` avec ce qui a manqué ; `scoped = 1` si chaque source a été refusée partout, `single_machine = 1` dès qu'une liste répond ; un essai inconclusif ou une seule source laisse `scoped` à NULL. Les rapports se rattachent à l'ordre par son numéro **et** sa machine. Le client S3 de l'agent est `internal/kit/s3probe` (bibliothèque standard, signature V4, aucun journal d'URL ni d'en-tête). **La durée de rétention n'est pas vérifiée** : elle ne se lit qu'avec un droit d'administration du seau, que « Tester » n'emploie jamais |
| Le verdict à l'écran | L'aperçu rend `verdict = { locked, scoped, single_machine, unlocked_reason }` en `true`/`false`/`null` et `closed`. La bande orange se montre dès que `locked` n'est pas vrai : « non verrouillé » avec la raison pour `false`, « verrou non vérifié : relancez « Tester » » pour `null` (une destination jamais re-testée n'est jamais montrée verrouillée). `true` se dit « verrouillé pour cette machine », avec la durée non vérifiée à côté. Le réglage à faire chez le fournisseur se dit **avant** le test, dans la fenêtre de création |
| Une destination qui ne sert qu'une machine | `single_machine = 1` avec deux sources ou plus : la destination est **fermée** (`Destination.JudgeSources`, la seule porte) : « Tester » la dit refusée (`restic.destination_single_machine`), et aucun ordre ne part plus vers **aucune** de ses sources (sauvegarde, rétention, vérification : `judgeDestinationOpen`). Rien n'est effacé ; l'écran dit de **révoquer ces identifiants chez le fournisseur** (Kagu ne peut pas les reprendre aux agents) puis de recréer la destination. Deux sources ne peuvent pas porter la même clé d'accès : refus à la saisie (`restic.destination_same_credential`) |
| Ajouter une machine | `POST …/{id}/sources` (niveau 3) : la machine et **ses** identifiants ; le mot de passe de son dépôt dérive de la clé de secours, rouverte pour l'occasion (`ExternalRecoveryKey`, jamais par une route). Le store relit le verdict et le nombre de sources **dans la transaction d'écriture** : une destination `single_machine` refuse la ligne. L'ajout efface le verdict et le test : la nouvelle source n'a rien éprouvé |
| Le plan d'office | Tout service **géré** qui a des **données**, moins ceux d'un environnement dont la case est décochée, moins les exclusions de la destination (`restic.PlanOf`, la seule définition : la nuit, la page et les pastilles la lisent). Un service déclaré plus tard y entre sans geste ; une ligne de `restic_backups` porte l'état de chaque sauvegarde d'office, écrite à l'entrée dans le plan, retirée à la sortie. Un service dont la machine n'a pas de dépôt chez la destination n'y entre pas |
| Sortir un service du plan, l'y remettre | `PUT` / `DELETE …/{id}/exclusions/{service}` : niveau 3. Ses sauvegardes d'office partent ; ce qui est déjà dans le dépôt reste jusqu'à la fin de sa rétention |
| La case par environnement | `PUT /api/environments/{id}/backup` : niveau 3, cochée par défaut. Décochée, les services de l'environnement sortent du plan de **chaque** destination ; leur pastille dit « non sauvegardé, par choix » (`backup.env_off`), **sans alerte** |
| La nuit | Comme pour une cible : une file par source, les services l'un après l'autre, puis la rétention, puis la vérification. Le plan est remis d'accord avant (`SyncPlan`). Une source que « Tester » n'a pas mise à disposition est refusée (`restic.destination_not_tested`) ; une destination fermée aussi (`restic.destination_single_machine`) |
| Rétention | Le serveur envoie `restic.retain` à la **source**, qui lance `restic forget --prune` avec ses identifiants (R-E3-6). **Plancher tenu par l'agent** (décision de Lucas, Q-T09-06-2) : jamais moins des **3 derniers instantanés**, quoi que le serveur demande (`--keep-last` vaut au moins 3, **en plus** des autres comptes). Le plancher est une constante de l'agent : aucun fichier, aucun ordre ne l'abaisse. C'est ce qui permet `restic.produce` pour cet ordre, au lieu d'un droit à part. Sur un stockage non verrouillé, ce que la purge efface est perdu |
| Vérification | Une fois par semaine, **la source vérifie son propre dépôt** (`restic.verify` vers `external:<id>`, **sans secret** : l'agent a les siens) : `restic check`, puis relecture d'un échantillon du dernier instantané, comme pour une cible. Même cadence, même alerte `restore_test_stale` (14 j attention, 30 j danger, `VerifyStaleAfter` et `VerifyDangerAfter`), même ligne sur la page (« vérifiée il y a 3 jours »). L'objet de l'alerte est le dépôt, `repo:<source>>external:<id>` |
| La case « base » | `PUT …/{id}/database` (`included`) : niveau 3, cochée d'avance (colonne `external_destinations.database_included`, migration `075`). Cochée, la base de Kagu a sa sauvegarde de portée `database` au plan de la destination (« La base vers une destination externe ») ; décochée, elle en sort, **sans alerte** (un choix, comme R-E3-18) |
| Un échec | Le dernier essai en échec ouvre `backup_failed`, une alerte par sauvegarde |
| Supprimer | `DELETE …/{id}` avec le nom retapé (`confirm_name`) ; le plan (`GET …/{id}/delete-plan`) dit combien de sauvegardes d'office partent et combien de dépôts restent chez le fournisseur. Kagu n'efface jamais un dépôt chez lui |

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| La source tient des identifiants qui **effacent** (la purge se fait chez elle) : une machine prise (« Gérer » vaut root) peut purger son dépôt, et lire dans son état de quoi le faire. Elle ne purge pas sous 3 instantanés par un ordre, mais purge ce qui est plus vieux | Un VPS seul a une sauvegarde hors de lui-même, sans seconde machine à entretenir |
| Le serveur garde, scellés, les identifiants de toutes les sources et la clé de secours : un serveur pris les lit | Sans la clé de secours, rien ne se relit ; avec elle (gardée hors de la base), un serveur perdu se reconstruit |
| `restic.retain` et `restic.verify` passent au numéro 2, `restic.backup` au numéro 3 (la portée `database`) : un agent plus ancien n'en reçoit plus, **même vers une cible** (R-B2-8) | Un agent qui ne sait pas lire `external:<id>` ne reçoit jamais l'ordre |
| Une destination supprimée ne retire rien de l'état de la source : ses fichiers `0600` restent sur la machine (aucun ordre ne les efface) | La suppression côté serveur est sûre même si la source est hors ligne |
| « Verrouillé » ne prouve que l'épreuve de la source : la version du témoin demeure et ne s'efface pas avec ses identifiants. La **durée** de rétention n'est pas vérifiée ; l'administrateur du compte chez le fournisseur peut tout lever | Aucun identifiant d'administration n'entre dans Kagu, et la menace visée (une machine prise) est exactement celle qu'on éprouve |
| Seul un 403 vaut refus : un fournisseur qui refuse autrement est dit « non verrouillé » à tort (bande orange de trop). MinIO rend un **400** quand le compte a le droit d'effacer une version et que seul Object Lock l'arrête ; réglé comme demandé (compte sans ce droit), il rend 403 | Jamais un faux « verrouillé » sur un doute, un 5xx ou un réseau coupé |
| Une destination fermée ne sauvegarde plus **aucune** machine jusqu'à sa recréation, et les identifiants déjà partis restent chez les agents tant qu'ils ne sont pas révoqués chez le fournisseur | Deux machines ne partagent jamais un dépôt qu'une seule d'entre elles pourrait vider |
| Le voisin coûte N² − N listages au seul moment de « Tester » | Un identifiant trop large pour un seul dépôt voisin se voit, ce qu'un anneau manquerait |
| Le client S3 de l'agent est du code de signature maison (`internal/kit/s3probe`) | Aucune dépendance lourde dans le binaire de l'agent ; la signature est éprouvée par l'exemple d'AWS et sur MinIO |

**Aucun secret ne sort** : les identifiants et le mot de passe du dépôt ne sont
ni un paramètre d'ordre, ni une ligne d'audit, ni un journal, ni une réponse
d'API (l'aperçu n'en porte aucun), ni l'événement d'un autre agent ; sur le
flux ils sont dans le champ secret, **scellé pour l'agent**. Banc de
non-fuite : `server/api_backups_external_test.go` (clé de secours, identifiants
et mot de passe dérivé cherchés dans la base, l'audit, les ordres, l'API, le
journal : zéro) et `agent/restic_external_test.go` (identifiants absents des
arguments, des résultats et du journal ; fichiers en `0600`).

**Pas encore** : la restauration depuis SFTP en place (T09-10 la joue vers S3).

### La destination externe (SFTP)

Un serveur SFTP loué ou à soi : même destination, même dépôt par machine,
**autre accès**. La machine source ne se présente pas avec des clés S3 mais
avec **son compte** et **sa propre clé SSH**, tirée sur elle. Le genre est
`kind = sftp` ; tout le reste (plan d'office, nuit, rétention, vérification,
suppression, clé de secours) est celui de « La destination externe (S3) ».

| Étape | Ce qui se passe |
| --- | --- |
| Créer | `POST /api/backups/external-destinations` avec `kind: "sftp"` : nom, **adresse du serveur** (`hôte` ou `hôte:port`, port 22 par défaut ; `agentwire.ParseSFTPAddress`), préfixe et, **par machine source**, **son compte** (`access_key`, `agentpolicy.IsAccountName` : minuscules, chiffres, `_`, `-`, 32 signes au plus) ; ni seau, ni région, ni clé secrète (refus `restic.destination_sftp_fields`, `restic.destination_sftp_account_invalid`). Deux machines ne partagent pas un compte (`restic.destination_same_credential`) : **un compte par machine** (R-E3-14). Le dépôt est `<préfixe>/<nom de la machine>-<8 premiers caractères de son id>` (R-E3-1), **relatif à la racine du compte** |
| Le compte enfermé | **C'est le fournisseur qui l'enferme** : un compte par machine, dont la racine est son dossier, qui ne voit ni n'ouvre celui des autres. Kagu ne règle rien chez lui ; il l'éprouve (« Le voisin ») |
| Tester, la mise à disposition | `restic.external.provision` : paramètres `kind`, `endpoint`, `repo_path`, `sftp_user`, `host_key_fp` (vide au premier test, l'empreinte épinglée ensuite) ; **secret** : le seul mot de passe du dépôt (`ResticExternalProvisionSecret.ValidateFor`). L'agent : **1.** tire une clé ed25519 si la machine n'en a pas pour cette destination (`restic/external/<id>/ssh-key`, `0600`) et **la reprend ensuite** ; **2.** voit la clé de l'hôte sans rien envoyer (`sftpaccess.ScanHostKey`, fermé avant toute authentification) ; **3.** compare son empreinte à `host_key_fp` : différente, l'ordre échoue `sftp_host_key_changed`, rien n'est écrit ; **4.** écrit `known_hosts` (une ligne) ; **5.** se connecte avec la clé : refusée, l'ordre échoue `sftp_key_refused` ; **6.** `restic init` puis `restic cat config` par `ssh` ; l'état n'est écrit qu'ensuite |
| La clé publique | **Seule la publique sort** : le résultat de l'ordre porte `sftp = { public_key, host_key_fp }`, **réussi ou non** (`ExternalSFTPReport`). Le serveur la garde sur la ligne de la source (`external_sources.sftp_public_key`) ; l'écran la montre à copier sous le dépôt de la machine : l'opérateur la pose sur le compte chez le fournisseur, puis relance « Tester ». Le premier test d'une destination neuve échoue donc `sftp_key_refused` : c'est le déroulé prévu, pas une panne. **Le serveur ne tire aucune clé SSH** et n'en reçoit aucune privée ; le rapport est jugé par `ExternalSFTPReport.Validate` (ed25519, une ligne, sans commentaire) |
| L'empreinte épinglée | Le premier rapport épingle `external_destinations.sftp_host_key_fp`, **une seule fois** (`NoteExternalSFTP`, `WHERE sftp_host_key_fp IN ('', <empreinte>)`, dans la transaction). Les tests suivants l'envoient à chaque source ; un rapport d'une autre empreinte échoue `sftp_host_key_changed` et n'est **pas gardé** (`judgeSFTPReport`) ; deux rapports simultanés d'empreintes différentes : un seul épingle, l'autre est refusé de même (`ErrHostKeyPinnedOther`, rendue par la base, pas par une lecture d'avant). Ensuite, **chaque connexion** est refusée par `ssh` (restic) ou par `sftpaccess.Dial` si l'hôte présente une autre clé : rétention, vérification, nuit et voisin échouent avec lui |
| Le voisin | Avec deux sources ou plus : `restic.external.neighbour`, comme chez S3, mais l'agent **ouvre le dossier** de chaque autre dépôt avec son compte (`SSH_FXP_OPENDIR`, `sftpaccess.Client.OpenDir`) : un dossier qui s'ouvre fait `listed` (compte mal enfermé, `single_machine`, destination fermée). **Échec fermé** : `refused` (`scoped = 1`) exige que tous les dossiers soient « inconnus » ou « refusés » **et** que l'enfermement soit prouvé (`sftpaccess.Client.Confined` : `SSH_FXP_REALPATH` de « . » rend « / »). Un compte Unix ordinaire (dossier personnel, `/home/a`) ne le prouve pas : le chemin de l'autre, relatif à sa racine, y est « inconnu » sans que rien soit essayé sur le vrai dossier ; l'issue est `inconclusive`, `scoped` reste « non vérifié », et l'écran ne dit pas « chaque machine s'est vu refuser le dossier des autres » |
| Jamais verrouillé | **Pas d'objet témoin** : l'ordre `restic.external.witness` n'est jamais envoyé à une destination SFTP et l'agent le refuse. `locked` vaut toujours `0` avec la raison `sftp` (`Verdict.markNeverLocked`, la seule définition : le jugement et la vue la lisent) ; la **base** le refuse aussi (`CHECK (kind = 's3' OR locked IS NOT 1)`, migration `082`). La bande orange dit « non verrouillé » avec « un serveur SFTP ne garde aucune version : une machine prise peut effacer ses propres sauvegardes » **dès la création**, sans attendre un test |
| Les commandes de restic | `RESTIC_REPOSITORY=sftp://compte@hôte:port/<dépôt>` et `-o sftp.args=…` : `-F /dev/null -i <ssh-key> -o IdentitiesOnly=yes -o BatchMode=yes -o UserKnownHostsFile=<known_hosts> -o GlobalKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes -o PasswordAuthentication=no`. Des **chemins** seulement (`SFTPRepository`, bornés : absolus, sans espace ni guillemet) ; aucune clé S3, aucun secret en argument ni en variable |

| Ce que ça coûte | Ce que ça rapporte |
| --- | --- |
| **Jamais verrouillé** : une machine prise lit sa clé SSH (fichier `0600` de l'état, lisible de root) et efface ses propres sauvegardes sur le serveur ; rien chez SFTP ne retient une version | Un hébergeur sans S3 (un NAS, un Hetzner Storage Box, un VPS) devient une destination, avec la même nuit, la même rétention et la même vérification |
| **L'enfermement n'est prouvé qu'avec deux machines, chez un fournisseur qui enferme réellement** : avec une seule source, ou un compte sans racine « / » (comptes Unix ordinaires), `scoped` reste « non vérifié » | Avec deux, un compte qui voit le dossier d'un autre ferme la destination (R-SAUV-9), comme chez S3 |
| **Un hôte légitimement réinstallé est refusé** : l'empreinte épinglée ne change pas ; il faut supprimer la destination et la recréer (ses dépôts restent chez le fournisseur, que Kagu n'efface jamais), puis reposer les clés | Un serveur pris, ou un homme du milieu, ne reçoit ni la clé ni une sauvegarde : le premier hôte vu est le seul admis |
| **La première connexion fait confiance à ce que l'hôte présente** (épinglage au premier usage) : l'empreinte vue n'est pas comparée à une valeur donnée d'avance | Aucune saisie d'empreinte pour l'opérateur ; l'empreinte épinglée se lit sur l'écran, il peut la comparer à celle du fournisseur |
| `ssh` doit être sur la machine source (restic le lance) ; **une mise à disposition exige un agent à jour** : `restic.external.provision` monte au numéro 2 (`ResticExternalSFTPRevision`) ; le serveur refuse l'envoi à un agent du numéro 1 (`action.agent_outdated`, avant tout ordre), pour SFTP comme pour S3, jusqu'à la mise à jour de l'agent | Aucune bibliothèque SFTP complète dans le binaire de l'agent : `x/crypto/ssh`, déjà présent, et un client qui ne sait qu'ouvrir un dossier (`internal/kit/sftpaccess`) |
| Une clé SSH par machine et par destination : 32 octets de plus à garder, perdus avec l'état de l'agent (il en tire une neuve, à reposer chez le fournisseur) | Une machine prise ne compromet que **son** compte chez le fournisseur |

### Installer restic et rest-server

L'agent **ne télécharge ni restic ni rest-server** : aucune somme vérifiable
sans réseau. Il les cherche dans le `PATH` ou aux chemins `-restic` /
`-rest-server`, et dit ce qui manque : `restic_missing` (droit `restic.produce`
indisponible), `rest_server_missing` (droit `restic.target` indisponible), et
l'état `error`/`binary_missing` de la cible. L'aperçu donne, par machine, son
système et son architecture enrôlés (`os`, `arch`) et `restic_available` :
l'écran dit quoi installer. La création d'une sauvegarde est refusée tant
qu'il manque (`restic.restic_missing`, `restic.rest_server_missing`).

### Risques connus, acceptés

| Risque | Pourquoi on l'accepte |
| --- | --- |
| Événement de relais non signé par le serveur | Comme les observations. Le serveur détient déjà les clés des dépôts : signer cet événement n'ôterait rien à un serveur compromis. La cible rejuge la requête, et `rest-server` en ajout seul décide en dernier |
| Un lien retiré garde ses mots de passe | Décision de Lucas (02/11) : c'est ce qui rouvre le dépôt, toujours sur la cible sous le même utilisateur, si le couple est redéclaré. Coût : des secrets restent scellés en base pour un dépôt que plus personne ne sauvegarde. Ils suivent `kagu secrets rotate` et la vérification au démarrage ; l'opérateur peut les oublier avec `kagu secrets forget` (le dépôt ne se rouvrira plus depuis Kagu) |
| Volumes nommés Docker | Non couverts : l'écran le dit |

### Les sauvegardes que Proxmox fait déjà

Le serveur lit `/cluster/backup` (tâches vzdump) avec le jeton en lecture seule
de l'hôte, comme les stockages. Chaque invité couvert affiche, **sans plan
Kagu**, sa prochaine sauvegarde, son stockage et sa rétention
(`prune-backups`). Un refus (403) se lit « inconnu », pas « aucune ».

## Comment un service se déploie

Depuis la fiche d'un service déclaré d'origine **Compose**, l'opérateur
**déploie** (la première fois) puis **redéploie** (versions changées, `.env`
remplacé) le service sur sa machine. Kagu écrit le `compose.yml` qu'il
**génère** de l'annuaire, et l'`.env` qu'il transmet une fois sans le garder,
dans `<racine de l'agent>/<dossier>/`, puis l'agent lance `docker compose up -d`.
L'état du service se lit comme avant, par le rapport des conteneurs
(rattachement par label, niveau 1).

**Le dossier n'est plus le projet Compose** (R-D1-7, migration `062`). Un
service neuf a le dossier `<projet>/<service>-<environnement>`
(`acme/wordpress-production`) et le projet Compose qui s'en déduit, la barre
remplacée par « _ » (`acme_wordpress-production`) : `agentwire.ServiceFolder`
et `ComposeProjectOf`, une seule définition. Le dossier se fige à la
prise en main (`Directory.ManageService`, une seule définition), déclenchée
par le premier « Déployer » d'un service Compose jamais déployé (R-D1-1,
ARB-18) : le service passe alors en `mode = managed`, `life = declared`, son
projet Compose devient celui du dossier, et l'audit écrit `service.manage`
(dossier, projet Compose, déclencheur `deploy`) avant que l'ordre parte.
Il ne change plus ensuite, ni par un renommage ni par un déplacement
(R-OBJ-7). Un service déployé avant la `062` garde son dossier à un étage,
son ancien projet Compose.

| | |
| --- | --- |
| Mode et vie | `declared_services.mode` (`observed`, `managed`, `free` ; R-D1-1) et `life` (`declared`, `running`, `rolled_back`, `failed`, `awaiting_decision`, `stopped`, `removed`). Un service naît `observed`. Seul un service `managed` ou `free` a un dossier à lui (`folder`) ; l'index `declared_services_folder` tient (machine, dossier) unique parmi eux. Aucun écran n'affiche ces mots (R-MODE-7) |
| La migration `062` | Passe en `managed`, `running`, dossier = projet Compose, un service Compose déployé : par ses runs (`deploy.Deployed` sur le dernier ordre qui a parlé du dossier), ou par un conteneur à son label lancé de `<racine de l'agent>/<projet>`. Deux services qui tomberaient dans le même dossier d'une machine restent `observed`. Un service passé en `managed` sans environnement est rangé dans la même transaction, comme au pas 3 de la `061` ; un choix qui l'attendait est appliqué. Elle échoue si un `managed` reste non rangé (R-D1-9) |
| « Déployé » | Se lit dans le mode et la vie : `managed` ou `free`, et `life` autre que `declared`. `life` est posé par le résultat de chaque `docker.deploy` et `docker.update` (`deploy.LifeAfter`, appelé par `action.Record` et par la boucle qui coupe les ordres) : `running` au succès, `rolled_back` sur `rolled_back_version`, `awaiting_decision` sur `unhealthy_kept` d'un `docker.update`, `failed` sur `compose_failed`, `timeout`, `rollback_failed`, `unhealthy_kept` d'un premier déploiement, `first_deploy_unhealthy` ou `first_start_failed`, `declared` sur `service_dir_missing`, inchangé sinon (`pre_deploy_failed` compris) ; et par le succès d'un geste (`stopped`, `running`, `removed`, ci-dessous) ; jamais relu dans les runs (R-D1-1, ARB-18). Les runs partent à 90 jours : un service migré qui a tourné il y a 100 jours reste déployé. Un service `observed` ne l'est jamais. R-C1-2 (un service déployé reste rangé) se lit aussi dans le mode |
| Le projet Compose | Un projet Compose d'un service `managed` ou `free` n'est qu'à lui sur sa machine : une déclaration qui le reprend est refusée (`directory.compose_project_taken`, 409) ; un dossier déjà pris à la prise en main, `directory.folder_taken` (409). Le dossier d'un projet n'est jamais celui d'un service : la prise en main est refusée quand le premier étage du dossier est le dossier à un étage d'un service `managed` ou `free` de la machine, un service d'avant la `062` (`directory.project_folder_taken`, 409 ; renommer le projet). Sur une autre machine, le même nom est libre (FIX-T0604-DOSSIER) |
| L'agent | Annonce `docker.deploy@6` et `docker.update@6` : @2 a ajouté `folder` (QA-33, ARB-40), @3 `files` (T06-31, ARB-97), @4 `prepare` sur `docker.deploy` seul (T06-14, ARB-77), @5 les commandes d'avant, `migrates_on_start`, `first_start` et le filet du premier déploiement (T06-20, ARB-104), @6 `addresses` et `route` (T07-07, « La route d'un service »). Le serveur n'envoie **aucun** déploiement, préparation, redéploiement, montée ni retour à un agent qui annonce moins (`deploy.agent_too_old`, 409, avant l'envoi et avant que le dossier se fige ; à défaut `action.agent_outdated`), **commande ou non**. Coût dit franchement : après la montée du serveur, tout agent des trains 106 à 126 ne déploie plus rien jusqu'à « Mettre à jour l'agent » (R-B2-13) |

| | |
| --- | --- |
| Deux ordres | `docker.deploy` (le dossier du service ne doit **pas** exister : `service_dir_exists`) et `docker.update` (il doit exister : `service_dir_missing`), avec le droit homonyme. Ordres longs : acceptés tout de suite, exécutés par le worker, une heure au plus. Un dossier que Kagu ne sait pas avoir écrit se retire à la main |
| Qui décide « Déployer » ou « Redéployer » | **La vie du service** (`declared_services.life`), posée par **le dernier constat de l'agent sur le dossier** : le résultat de chaque ordre de ce service qui dit quelque chose du dossier. La migration `062` a lu une fois ce constat dans les runs (`action_runs.service_id`, le plus récent) pour les services d'avant. Réussi, `compose_failed` (Compose a échoué après l'écriture) et `timeout` (accepté puis plus de nouvelles : le dossier a pu être écrit, l'agent ne retire pas un dossier qu'il n'a pas fini) disent « déployé » ; `service_dir_missing` (l'agent a regardé) dit « pas déployé ». Le reste ne compte pas : un refus d'avant l'écriture, un ordre expiré, et `service_dir_exists`, pour ne jamais proposer « Redéployer » par-dessus un dossier que Kagu ne sait pas avoir écrit. Un déploiement coupé se reprend donc en un geste au plus : « Redéployer », et si le dossier n'existait pas, l'agent répond `service_dir_missing` et « Déployer » revient |
| Un geste à la fois par service | **Tenu par la base** (R-D1-6) : l'index unique `action_runs_service_busy` (migration `066`) n'admet qu'un run `queued`, `sent` ou `accepted` par service, hors `docker.rollback`. Il est pris par l'écriture du run (`InsertServiceRun`, dans la transaction qui prend le rang et écrit la version) : deux « Déployer » simultanés n'en écrivent qu'un, le second reçoit `409 deploy.service_busy` (« un geste est en cours sur ce service ») sans run, sans audit, sans ordre, sans rien écrire dans l'annuaire (une montée écrit sa version seulement une fois son run écrit). Deux services d'une machine avancent ensemble (R-VIE-5) : il n'y a plus de verrou par machine. Ce qui le libère : la fin du run, l'ordre non livré (`failed` tout de suite), l'ordre jamais pris (`expired` après `OrderLifetime`), l'ordre accepté resté sans nouvelles (`failed`, `timeout`, après `MaxRunDuration`, une heure). Le veto (`docker.rollback`) n'est jamais tenu. La `066` a d'abord fermé (`expired`) les runs ouverts en double d'une base en marche, en gardant le plus récent. L'écran grise « Redéployer » et « Passer à » tant que le plan dit `service_busy` (le verrou, lu à la base) : une machine muette (dernier signal plus vieux que `LostAfter`, flux ouvert) tait son `state`, mais pas le verrou (« Comment l'état d'un service se calcule ») |
| Les versions | Chaque ordre envoyé (`docker.deploy`, `docker.update`, par « Déployer », « Redéployer » ou une montée) écrit sa version `pending` **dans la transaction de son run** (`InsertServiceRun`), donc après tous les refus d'avant l'envoi : machine hors ligne (409), droit, agent trop vieux, verrou pris n'écrivent rien (R-D2-2). L'instantané est `deploy.SnapshotOf`, appelé par `deploy.Service.send`, seul chemin vers l'ordre. Chaque écriture qui finit le run clôt la version dans **sa** transaction, par une seule table (`deploy.ReleaseStateOf`) : réussi → `active` (l'ancienne `active` passe `superseded`), refusé par l'agent → `refused`, échec, non livré, expiré, coupé → `failed`. Un rapport d'une autre machine, ou rejoué, ne change rien. La migration `069` écrit une version 1 `active`, `judged_by = none`, auteur `rule`/`migration`, pour chaque service `managed`. Lecture : `GET /api/directory/services/{id}/releases` (et `pending_changes`, les champs de la déclaration qui diffèrent de l'instantané actif, par `directory.Classify`) et `GET …/releases/{number}`, ouvertes aux jetons (niveau 0) ; aucune route n'écrit une version, hors son nom (ligne suivante). L'instantané porte les réglages de la déclaration (`units[].env`, valeurs visibles par R-D3-6, et `expose`, `depends_on`, `health`) : un jeton les lit au niveau 0 dans `…/releases`, comme il lit déjà le `compose` rendu dans `params` de `GET /api/actions` ; la fiche et la liste de l'annuaire les rendront au même format avec T06-36. Jamais le `.env`. L'écran : l'onglet Versions de la fiche (dès la première version, G-19), le bandeau « N modifications attendent le prochain déploiement », et sous les onglets, quand la dernière version est `failed` et le service « revenu à la version d'avant » ou « en échec », la bande d'échec, dont le serveur rend la sorte (`failure_band` de `…/releases`, `deploy.FailureBandOf` : `rolled_back`, `first_failed` sans version active, `failed` ; l'écran la lit en `service.rolled_back`, `service.first_failed`, sinon la raison du run) puis `FailureExits` (R-D2-11) : à l'étape 6, sa seule sortie « Voir pourquoi », qui déplie sur place la raison en une phrase et la sortie du run (celle du dernier ordre du service quand c'est le run de la version), en texte brut. « Ouvrir un terminal » et « Ton agent IA » ne s'affichent pas avant leur fiche |
| Le nom d'une version (R-D2-12, R-VIE-9) | Une version se montre par le nom de l'outil, jamais par son rang. À l'écriture, `deploy.ReleaseLabelOf` (appelé par `send`, avant tout envoi) garde le nom donné (champ replié « Nom de la version » de la fenêtre « Déployer », `label` du corps de `…/actions/deploy` et `…/redeploy`, session seule), coupé de ses espaces et jugé par `shape.Label` : plus de 64 caractères, un caractère de contrôle ou de sens d'écriture, de l'UTF-8 cassé → 422 `deploy.release_label_invalid`, ni version ni ordre. Blanc, le nom est `deploy.MainUnitTag` : la version déclarée de l'unité que vise la première adresse (hôte, chemin), sinon de la première unité, jamais l'image relue ; le plan la rend (`default_label`). Une montée prend la nouvelle version. À la lecture, `deploy.ShownLabels` rend `shown_label` dans la langue de l'interface, à l'heure de la machine Kagu : le nom seul ; « 5.96 · réglages du 12 nov. » pour un groupe de versions du même nom et des mêmes réglages (`directory.Classify` sur les instantanés) qu'une version plus ancienne du même nom précède avec d'autres réglages, daté par sa première version ; l'heure en plus quand deux tels groupes tombent le même jour. Un « Réessayer » sans changement rejoint le groupe de ce qu'il rejoue. « Renommer » (`service.release.label`, niveau 1, son propre inverse avec l'ancien nom, fermé aux jetons tant qu'un nom écrit par un jeton ne sort pas marqué, R-GESTE-7) : `PUT /api/directory/services/{id}/releases/{number}/label`, le nom seul, jugé comme au déploiement ; audit `service.release_label` (rang, nom, ancien nom). Tout ce qui vise une version garde le rang, jamais le nom : deux versions peuvent le porter. La migration `076` nomme les versions existantes depuis leur instantané (étape Go, `deploy.MainUnitTag`, unité de la première adresse d'aujourd'hui) ; un instantané illisible laisse le nom vide sans arrêter la montée (R-B2-3). Le front montre `shown_label` tel quel, sans refaire la date ; le fuseau est celui de la machine Kagu, pas du navigateur |
| Le `compose.yml` | **Généré**, jamais saisi, déterministe : le même annuaire donne le même texte. Il est **réécrit à chaque** (re)déploiement : une retouche faite à la main sur la machine est perdue |
| Les dossiers de données | `service_units.data_mounts` (migration `072`), liste JSON `[{name, path, dir}]`, 8 par unité (`directory.data_mount_invalid`) : un nom `^[a-z0-9][a-z0-9_-]{0,62}$` unique dans l'unité, un chemin absolu propre **dans le conteneur**, jamais `/`, une fois par unité (`directory.data_path_invalid`). Chacun rend `./data/<dir>:<chemin>`. `dir` est **figé par l'annuaire à l'ajout** (R-VIE-7, `frozenDataMounts`) : `<unité>` pour le premier dossier d'une unité à sa création (et pour celui que la migration `072` recopie), `<unité>.<nom>` pour tout dossier ajouté ensuite à une unité existante, même quand `./data/<unité>` est libre : un dossier retiré laisse ses données sur le disque, un nouveau ne les remonte jamais ; un dossier gardé (même nom) garde le sien, même si son chemin ou le nom de l'unité change ; le `dir` qu'une définition prétend n'est jamais lu. Retirer un dossier ne déplace aucun autre ; ses données restent sur le disque. Un `dir` qui tomberait sur un autre dossier du service ou sur le nom d'une autre unité est refusé (`directory.data_dir_clash`, R-D1-4) ; le rendu et l'agent le refusent aussi (`agentwire.IsDataDirFree`). La migration `072` a recopié `data_path` en un dossier nommé `data`, `dir` = le nom de l'unité tel quel (point et majuscule compris), puis retiré la colonne. Jamais de volume nommé. L'agent crée `data/<dir>` en `0755`, au compte de l'agent ; l'UID du conteneur reste à régler à la main. L'API (`data_mounts`, liste `[{name, path, dir}]` rendue par la fiche ; `unitRequest` reçoit `{name, path}` et **ne prend jamais le `dir`** d'une requête), l'export et le fichier d'`apply` (`data:`, une liste de blocs `name` et `path`, jamais `dir` ; `data_mounts` reste le nom de l'API et de la base) portent tous les dossiers. Un fichier de version 1 écrit encore `data_path`, lu comme le dossier nommé `directory.DataPathMount` (R-C1-9). Un premier dossier que l'API reçoit sans nom prend ce même nom (`dataMountsOf`) ; `Classify` juge un dossier ajouté, retiré ou changé de niveau 2 (un jeton reçoit 202), le plan le compare (`directory.DataMountsSummary`). L'écran n'édite que le chemin du premier dossier (sans nom, si l'unité n'en avait aucun : l'API le nomme) ; vidé devant d'autres dossiers, le champ garde le premier en place et l'enregistrement refuse (`directory.data_path_invalid`) et renvoie les autres tels quels : une édition par l'API, l'écran ou un fichier garde chaque dossier et son `dir` (R-D1-4) |
| Les fichiers déclarés | D4, R-D4-1. Un fichier texte d'une unité d'un service Compose (D7 : rien d'autre ne le monterait, `directory.file_invalid`) : un nom (un ou deux étages au motif d'un nom d'unité, jamais `..` ni nom caché), un chemin absolu propre **dans le conteneur** et un contenu. **Bornes** (R-D4-3, `agentwire.MaxConfFileBytes`, `MaxConfFiles`, `MaxConfBytes`) : UTF-8 sans caractère nul, 64 Kio par fichier (`directory.file_too_large`), 16 fichiers et 256 Kio par service (`directory.files_too_many`). **Montage**, au choix par unité : chaque fichier seul, `./conf/<unité>/<nom>:<chemin>:ro` ; ou avec `conf_dir` (`directory.conf_dir_invalid` : un chemin du conteneur, jamais `/`, jamais sans fichier) un seul montage `./conf/<unité>:<conf_dir>:ro`, un nom pouvant alors avoir un dossier (`routes/a.yml`) et aucun chemin. Toujours après les dossiers de données ; un fichier ou `conf_dir` sur ou sous un dossier de données, ou deux fichiers sur un chemin, sont refusés (`agentwire.CheckUnitFiles`, jugé par l'annuaire, le rendu et l'agent). Le **label `<préfixe>.conf`** porte l'empreinte des noms et contenus de l'unité (`agentwire.ConfDigest`) : un contenu changé change le `compose.yml`, `up` recrée le conteneur, qui sinon garderait l'ancien inode d'un fichier monté seul. **Stockage** (migration `080`) : `service_files` (service, unité par son nom, nom, `target_path`, `content_sha256`, `size`, `refs`, `position` ; uniques par unité et nom, et par unité et chemin) et `file_contents` (`sha256`, `content`, `size`), **un contenu gardé une fois** ; il part quand ni une déclaration ni l'instantané d'une version ne le cite (`store.purgeFileContents`, à chaque écriture du service, purge des versions, suppression). `refs` : les noms cités par `{{<produit>:NOM}}` (`agentwire.FileRefs`), que l'agent ne juge pas encore (T06-33). Un contenu n'a pas de secret (R-D4-5) : il part dans les paramètres de l'ordre (`files: [{unit, name, sha256, content, refs}]`, `content` en base64 : sa taille ne dépend pas des caractères ; 256 Kio en font 342 Kio ; un `compose.yml` fait presque tout de `<` avec 256 Kio de fichiers dépasserait l'événement de 1 Mio, que le serveur n'envoie pas), donc dans le run. **Posés par `apply`, ou par `files` et `conf_dir` d'une unité de `service.declare`** (T06-35, `name`, `path`, `content` en texte ; le `sha256` est recalculé, jamais lu) : une clé `files` absente garde ceux de l'unité gardée, présente elle remplace, `[]` compris (`directory.KeepingFilesOf`) ; `conf_dir` seul remplace le dossier et garde les fichiers ; `files` présent sans `conf_dir` retire le `conf_dir` (jugé de niveau 2, montré sur la carte) ; des fichiers sans chemin sont alors refusés (`directory.file_invalid`), rien ne se perd en silence ; l'onglet vient avec T06-34. Une remise après échec (T06-18) relit chaque contenu de l'instantané par son empreinte dans `file_contents` (`store.fillFileContents`) ; un contenu absent refuse la remise (`directory.file_content_missing`), jamais un fichier vide. L'agent, lui, garde les fichiers listés dans `conf/.<produit>-files` sous `conf.previous/` avant une montée et les remet avec le `compose.yml` d'avant (`restoreConfFiles`). `Classify` juge un fichier ajouté, retiré ou changé, et `conf_dir`, de niveau 2 |
| Commande et limite de mémoire | `service_units.command` et `entrypoint` (listes JSON, migration `072`) → `command:` et `entrypoint:` en listes, chaque argument entre guillemets : 16 arguments au plus, de 256 octets, non vides, sans retour, caractère de contrôle ni `$` (`directory.command_invalid`, `agentwire.IsComposeArguments`, la borne du test de santé aussi). `memory_limit_mb` (0 : aucune) → `mem_limit: "<n>m"`, de 16 Mio à 1 Tio (`agentwire.IsComposeMemoryLimit`, jugé par l'annuaire, le rendu et l'agent), et pas plus que la mémoire de la machine au dernier relevé (`directory.CheckMemoryLimit`, jugé au plan de déploiement ; sans relevé, seule la borne d'1 Tio tient ; `directory.memory_limit_invalid`). Rien pour un binaire. `command`, `entrypoint` et `memory_limit_mb` s'exportent, s'appliquent sous l'unité et passent par l'API (`unitRequest` et la fiche, mêmes clés) ; `Classify` les juge de niveau 2 et le plan les compare. L'écran les renvoie tels que le serveur les a rendus : aucune édition (API, écran, fichier) n'efface un champ de l'unité. Le signal d'une commande ajoutée ou changée : `manifest.warn_command` |
| Les ports | `port`, `hôte:port` ou `127.0.0.1:hôte:port`, avec `/tcp` ou `/udp` (`shape.Port`, une définition) : la boucle locale est la seule adresse admise. Une proposition tirée d'un conteneur publié sur `127.0.0.1` le reste. Le port hôte qu'une proposition écrit est celui que le conteneur observé publie déjà ; « Nouveau service › Une image » propose le premier port libre (R-D1-11, voir « Comment un service neuf se déclare par une image ») |
| Le vocabulaire d'une unité | Quatre champs facultatifs de l'unité (migration `067` : `service_units.env` objet JSON `{}`, `expose` et `depends_on` listes JSON `[]`, `health` objet JSON ou vide), rendus seulement s'ils sont posés : une unité sans eux rend les octets d'avant (R-D1-5, fichiers dorés `internal/wire/agentwire/testdata/compose/`, lus par le test d'agentwire, celui de l'agent et celui du serveur). `env` → `environment:`, trié, chaque valeur entre guillemets : 64 variables, nom `^[A-Za-z_][A-Za-z0-9_]{0,63}$`, valeur de 256 octets au plus, sans retour ni caractère de contrôle (`directory.env_invalid`). Une valeur secrète va dans le `.env`. `expose` → `expose:`, un port sans hôte, 64 au plus (`directory.expose_invalid`). `depends_on` → forme longue vers une autre unité du service, une fois chacune, `condition: service_healthy` si la cible a un contrôle de santé, sinon `service_started` (`directory.depends_on_invalid`). `health` → `healthcheck:` en forme `CMD` seulement (jamais `CMD-SHELL` ni `NONE`), 16 arguments de 256 octets au plus, intervalle 5-300 s, délai 1-60 s, essais 1-20, démarrage 0-600 s, écrits en secondes entières (`directory.health_invalid`). Les bornes ont une définition, dans agentwire (`IsComposeEnv`, `IsComposeExpose`, `IsComposeDependsOn`, `ComposeHealth.IsValid`) : l'annuaire, le rendu et l'agent les appellent. Un **cycle** de `depends_on` entre les unités du service est refusé des deux côtés par une seule fonction, `agentwire.IsComposeDependsOnAcyclic` : à la déclaration (`directory.depends_on_invalid`), au rendu (`ErrComposeDependsOn`, traduit par `deploy`) et, relu par l'agent, `bad_order`. L'API (`unitRequest` et la fiche, clés `env`, `expose`, `depends_on`, `health` à cinq clés `test`, `interval`, `timeout`, `retries`, `start_period`) et le fichier d'`apply` (mêmes clés sous l'unité, durées en secondes entières, valeurs d'`env` toujours entre guillemets) les portent ; `Classify` les juge de niveau 2 (un jeton qui les change reçoit 202) et le plan les compare (`diffUnit`). Un `health.test` ajouté ou changé par un fichier sort en tête du plan (`manifest.warn_command`). L'écran ne les édite pas encore : il renvoie ce que le serveur a rendu |
| Le réseau du proxy | `service_units.join_proxy` (migration `073`, 0 par défaut) : l'unité rend `networks: [default, kagu-proxy-<id du service>]` et le fichier `networks: kagu-proxy-<id du service>: external: true` ; le nom vient d'`agentwire.ProxyNetworkOf`, préfixe `brand.ProxyNetwork` (R-ADR-9). Chaque service a le sien : deux services exposés ne partagent aucun réseau. Seule l'unité du proxy porte une adresse fixe et `extra_hosts` : voir « Installer le proxy » (R-D5-15). Changer `join_proxy` est de niveau 2 (R-D1-15). Le serveur ne pose pas encore le champ (D5 le pose sur l'unité qui porte une adresse) ; l'agent ne crée pas encore les réseaux de service (T07-08) : un fichier qui en cite un ne démarre que là où il existe. Une édition par l'API ou par `apply` remet `join_proxy` à 0 |
| Un modèle, lu comme un fragment d'apply | T08-01, R-D6-1. Un dossier avec un `model.yml` : un en-tête (`model: 1`, `name`, `version`, `title`, `summary`, `category`, `nature`, `needs` facultatif) et un bloc `service` qui est celui d'un service d'`apply` **sans** `machine`, `name`, `id`, `title`, `nature`, `category`, `origin`, `compose_project`, `public_url` : l'en-tête ou la déclaration les posent. **Un seul lecteur** : `manifest.ReadModel` passe par `fileReader.readService` et `fields`, donc une clé inconnue (`privileged`, `network_mode`, `volumes`, `hooks`, `when`…), en double, une ancre ou une étiquette sont refusées avec leur ligne ; il n'y a pas de liste de clés interdites (R-D6-3, R-D6-10). **Ce que le modèle exige en plus** (R-D6-5) : chaque unité a une version qui n'est pas `latest` (`directory.CheckVersion`) et une empreinte de la forme `shape.Digest` (`manifest.model_digest_missing` si elle manque) ; un service écrit à la main garde l'empreinte facultative. La catégorie est `directory.Category` (R-D6-12, qui compte `files` et `tools` en plus des six d'un service ; la déduction depuis l'image ne les rend jamais) ; le reste se juge par `ServiceDefinition.Validate`. **`kagu apply --model <dossier> --machine <nom> --name <nom>`** lit le dossier **chez l'opérateur**, refuse sans rien envoyer (code 2), sinon écrit un fichier d'`apply` v2 (`Model.Declare` : `origin: compose`, `compose_project` = le nom du service, projet = le nom du modèle ou `socle` pour une infra, environnement `production`) et l'envoie au chemin ordinaire : le plan est celui du serveur, qui n'apprend rien d'un modèle. Le `title` de l'en-tête est celui de la tuile du catalogue, il ne devient pas le titre du service |
| Les quatre réglages fixes | Toute unité les porte (R-D1-13), rendus par `RenderCompose` pour chaque unité et jamais déclarés (R-MODE-2) : `cap_drop: [NET_RAW]` (un socket brut est refusé), `security_opt: ["no-new-privileges:true"]`, `pids_limit: 1024`, `logging` en pilote `local` (`max-size: 10m`, `max-file: "3"`). Seul `NET_RAW` part : `ALL` empêcherait les images qui changent d'utilisateur au démarrage (`SETUID`, `SETGID`, `CHOWN`). Ils font partie de `docker.deploy@2` (révision 2) : l'agent refuse `bad_order` un fichier où l'un manque ou diffère. Un service déjà déployé ne les gagne qu'à son prochain déploiement. Une image qui a besoin de `NET_RAW` échoue |
| `${address}` et `${proxy_subnet}` | Les deux seuls `$` admis dans une valeur d'`env` déclarée (`directory.HasEnvMarker`). Le serveur les remplace au rendu (`deploy.Render`), jamais l'agent. `${address}` devient l'hôte de la première adresse du service (par hôte et chemin) ; sans adresse, ou pour `${proxy_subnet}` (le réseau avec le proxy n'existe pas encore), le rendu refuse `deploy.env_marker_unknown` (409) et rien ne part. Le fichier rendu ne porte jamais de `$` ; la déclaration garde son marqueur, donc changer l'adresse demande un redéploiement |
| Le `.env` | **Write-only** : facultatif, 64 Kio au plus, UTF-8 sans octet nul, saisi dans la boîte de confirmation, signé dans `OrderBody.Secret` (`{"env": "…"}`), écrit par l'agent en `0600`. Jamais stocké, jamais journalisé : l'audit dit `env: sent`, `action_runs.params` dit `"env_sent": true`. Absent au déploiement : aucun `.env`. Vide au redéploiement : celui de la machine reste. Pas de relecture dans cette version |
| La racine | Celle de la politique (`services_root`, « La politique de l'agent ») ; sur une machine d'avant la politique, `-root-dir` au premier lancement (défaut `/srv/workspace`, `brand.WorkspaceRoot`), gardée dans `identity.json`. Redite à chaque ouverture du flux (`Kagu-Agent-Root`) et notée dans `agents.root_dir`. **L'ordre porte le dossier relatif à la racine** (`folder`, `agentwire.IsServiceFolder` : un étage, ou `<projet>/<service>-<environnement>` jugé par R-C1-13), jamais un chemin absolu. Racine absente : créée `0755` avec le fichier témoin `.kagu` ; existante, non vide et sans témoin : `root_not_ours` |
| Ce que l'agent vérifie | Dans l'ordre : le nom du projet et ceux des unités (rejugés par les mêmes expressions que l'annuaire) ; le `compose.yml` lui-même (`agentwire.CheckCompose`) : l'agent le relit, en tire image, commande, entrypoint, ports, dossiers de données, variables, ports internes, noms des unités attendues, contrôle de santé (`CMD` en tête, durées en secondes entières), limite de mémoire et place sur un réseau du proxy (`[default, <un nom>]` seulement ; le nom n'est pas relu, le rendu l'écrit depuis le service de l'ordre), le **rend à nouveau** par le même code que le serveur (`agentwire.RenderCompose`, chaque valeur rejugée) et compare les octets ; un fichier qui diffère (une clé de plus comme `privileged`, `network_mode`, `cap_add`, `pid`, `extra_hosts` hors de la place du proxy, une carte `networks` autre que celle de `kagu-proxy`, une adresse fixe autre que celle du proxy, un réseau d'un autre service ou qui n'est plus `external`, un montage autre que `./data/<dir>:<chemin>` ou un montage `./conf/…` en lecture seule de la liste de l'ordre, un dossier dans un autre, une ancre, une balise, un commentaire, un `$` que Compose interpolerait, un autre projet ou service, des dossiers de données qui ne sont pas ceux de l'ordre, un montage `conf/` sans `:ro`, un fichier monté hors de la liste ou de la liste non monté, un label `<préfixe>.conf` qui ne dit pas les contenus de la liste) est refusé `bad_order` avant d'être accepté ; la liste des fichiers elle-même (`agentwire.CheckFiles` : bornes de R-D4-3, chaque empreinte **recalculée**, une unité et un nom, une fois) : un ordre signé ne fait pas monter l'hôte ; pour un `docker.deploy`, un projet qui se déduit du dossier (`bad_order` sinon) ; la racine, le dossier, **étage par étage** (`serviceDir` : un `Lstat` par étage, parce qu'`os.Root` suit un lien qui reste sous la racine ; un lien à n'importe quel étage : `path_outside_right` ; existe ou non selon l'ordre), `/usr/bin/docker` exécutable (`docker_missing`), `docker compose version --short` au moins 2.24.0 (`compose_too_old`), au moins 2 Gio libres sous la racine (`disk_full`) |
| Ce que l'agent écrit | Par un `os.Root` ouvert étage par étage, jamais en suivant un lien. Le dossier du projet et celui du service sont créés en `0700` au compte de l'agent, et remis en `0700` à chaque `docker.deploy` et `docker.update` (R-D1-14, `chmod` du seul dossier, jamais récursif) ; un échec avant Compose retire le dossier du service, jamais celui du projet. `compose.yml` en `0644`, `.env` en `0600`, chacun atomique (fichier temporaire exclusif, `fsync`, renommage, `fsync` du dossier). Les fichiers déclarés sous `conf/<unité>/<nom>` (couverts par `docker.deploy`/`docker.update`, aucun droit de plus) : `conf/`, `conf/<unité>/` et un dossier d'un nom à dossier en `0750`, chaque fichier en `0644`, atomique, avant `up` ; jugés **avant toute écriture** (un lien à la place d'un dossier ou d'un fichier : `path_outside_right` ; un dossier à la place d'un fichier : `path_unwritable` ; l'ancien `compose.yml` et l'ancien `conf/` restent). L'agent tient `conf/.<produit>-files` (`0600`, JSON des clés `<unité>/<nom>` qu'il a écrites) et ne retire que ce que cette liste nomme et que l'ordre ne porte plus : un fichier posé à la main, les routes d'un autre service et leur marqueur (`.<produit>-routes`) restent ; une clé forgée (`..`, chemin absolu) ne fait rien retirer. Le rapport porte l'empreinte du contenu **déclaré** de chaque fichier écrit (`deploy.files`, `{"<unité>/<nom>":"<sha256>"}`), jamais le contenu. Un premier déploiement refusé ou échoué avant Compose retire le dossier qu'il vient de créer ; après `compose_failed`, il reste |
| Ce que l'agent lance | `/usr/bin/docker compose --project-directory <dossier> -f <dossier>/compose.yml -p <projet> up -d --remove-orphans --pull missing`, programme constant, arguments en liste (jamais de shell ; le projet ne commence jamais par `-`), `-p` pour qu'un `COMPOSE_PROJECT_NAME` posé dans l'`.env` ne fasse pas viser (ni nettoyer par `--remove-orphans`) un autre projet, environnement **remplacé** (`PATH=/usr/sbin:/usr/bin:/sbin:/bin`, `LC_ALL=C`, `HOME` du compte de l'agent, `/root` pour root, pour les identifiants des registres), dix minutes au plus |
| La sortie | Les 58 dernières lignes de Compose (stdout et stderr entrelacés, 4 Kio par ligne, caractères de contrôle retirés), **les valeurs de l'`.env` masquées** (`[.env]`, celui de l'ordre ou, au redéploiement sans `.env`, celui de la machine ; la valeur est lue comme Compose la lit, par la bibliothèque `dotenv` de Compose (commentaire, guillemets, échappements, `${VAR}` d'une autre ligne du fichier ; rien de l'environnement de l'agent), et masquée aussi encodée pour une URL, en base64 et citée comme Compose la cite (`%q`, sans guillemets extérieurs) ; une valeur multiligne l'est entière et ligne par ligne ; une valeur de moins de 6 octets ne l'est pas, une valeur coupée par la borne de 4 Kio peut l'être à moitié ; un `.env` que `dotenv` refuse se lit ligne par ligne, tout ce qui suit le premier `=`, brut, et l'agent le note en WARN sans valeur) : Compose cite une ligne de l'`.env` dans ses erreurs de syntaxe ; plus au plus 6 lignes de l'agent : un résultat porte 64 lignes au plus, au-delà le serveur écarterait toute la section. Elle va dans `run_logs` et s'affiche sous le dernier ordre. Code de sortie ≠ 0 : `failed`, raison `compose_failed` ; un prérequis manquant : `refused` (après `accepted`), avec sa raison |
| Le rapport | Le résultat d'un `docker.deploy` ou d'un `docker.update` porte une section `deploy` (R-D2-1) : l'empreinte tirée de l'image de chaque unité (`{"app":"sha256:…"}`, lue après `up` par `InspectImage` sur l'image du conteneur, `RepoDigests` du dépôt que le conteneur nomme ; une image construite sur la machine n'en a pas, son unité est absente ; une lecture qui échoue aussi, sans faire échouer l'ordre), ce qui a jugé la santé (`healthcheck` quand chaque conteneur a le sien, `stable` dès qu'un a dû tenir sans ; vide quand l'ordre n'a pas jugé ou que la santé n'a pas tenu) et **les noms** de l'`.env` que Compose lit, triés, 128 au plus, par la même lecture `dotenv` que le masque (`envEntries`) : **jamais une valeur ni une longueur** ; un `.env` que `dotenv` refuse ne donne aucun nom. Le serveur borne la section (32 unités, `shape.UnitName`, `shape.Digest`, 128 noms à la forme d'une variable, `judged_by` vide, `healthcheck` ou `stable` : `probes` ne vient jamais d'un agent : le serveur le pose, « Le retour de version d'un service ») ou refuse le rapport entier ; il écrit dans la version que le run clôt les empreintes (`image_digests`, migration `077` ; nul sans empreinte rapportée) et `judged_by` (vide : elle reste `none`) ; les noms vont, dans la même transaction (`ApplyRunResult`), au relevé des variables du service (`service_variables`, « Comment les variables d'un service se lisent »), jamais à la version. `GET …/releases` rend `image_digests`. Les étapes cochées (`step.files`, `step.images`, `step.started`, `step.health`) partent dans `ActionReport.Steps`, le parcours entier à chaque rapport, et s'écrivent dans `gesture_steps` sous `run:<id>` : aucune table de D2 ne les recopie. `up -d --pull missing` tire et démarre d'un coup : les images et les conteneurs se cochent ensemble. Sans filet, la santé est sautée ; avec, l'agent envoie un résultat `accepted` aux trois premières cochées quand la fenêtre s'ouvre, et garde les étapes et le rapport dans le marqueur de la montée : la reprise après un redémarrage rend le parcours entier |

Le fichier généré pour un service `nextcloud` de deux unités, dont la première
monte un dossier de données :

```yaml
name: nextcloud
services:
  app:
    image: nextcloud:29.0.4
    restart: unless-stopped
    cap_drop:
      - NET_RAW
    security_opt:
      - "no-new-privileges:true"
    pids_limit: 1024
    logging:
      driver: local
      options:
        max-size: "10m"
        max-file: "3"
    ports:
      - "8080:80"
    volumes:
      - ./data/app:/var/www/html
    env_file:
      - path: .env
        required: false
    labels:
      kagu.service: svc_…
      kagu.unit: app
  db:
    image: postgres:16.4
    restart: unless-stopped
    cap_drop:
      - NET_RAW
    security_opt:
      - "no-new-privileges:true"
    pids_limit: 1024
    logging:
      driver: local
      options:
        max-size: "10m"
        max-file: "3"
    env_file:
      - path: .env
        required: false
    labels:
      kagu.service: svc_…
      kagu.unit: db
```

L'image est celle de l'annuaire, **version épinglée** (`image:version`, et
`@sha256:…` quand l'unité porte une empreinte) : `latest` est déjà refusé à la
déclaration, et une unité sans version ne se déploie pas
(`deploy.version_unpinned`). Les labels
`kagu.service` et `kagu.unit` rattachent les conteneurs à leur unité
au niveau 1 du rapprochement. Le nom du projet (`name:`) est le projet Compose
de l'annuaire. Le texte est limité à 64 Kio (`deploy.compose_too_large`) ;
chaque valeur est d'abord rejugée par une expression stricte (projet, nom
d'unité, référence d'image épinglée, ports, dossier de données : ni `$`, ni
`#`, ni `{`, ni guillemet, ni retour à la ligne ; refus avec la clé de
l'annuaire du champ, `directory.image_invalid` par exemple, si une valeur
gardée par la base ne la passe pas), puis encodée par l'encodeur YAML, jamais
concaténée : aucune ne peut ajouter une clé ni être interpolée par Compose.

**Ce que le serveur refuse avant d'envoyer**, sans run : un service non rangé
(422, `deploy.unplaced` : son dossier porte le nom de son projet), un agent
qui n'annonce pas `docker.deploy@6` et `docker.update@6` (409, `deploy.agent_too_old` ;
à défaut, l'enveloppe refuse `action.agent_outdated`), un service
qui n'est pas d'origine Compose, sans projet, sans unité, avec une unité binaire ou sans
version épinglée (422, `deploy.*`) ; un `.env` illisible ou trop gros (422,
`deploy.env_invalid`, `deploy.env_too_large`) ; l'agent qui a rapporté ses
droits sans celui du geste (409 `deploy.right_missing`) ; « Déployer » sur un
service déjà déployé (409 `deploy.already_deployed`) et « Redéployer » sur un
service qui ne l'est pas (409 `deploy.not_deployed`) ; une machine sans agent
actif (409 `machine.no_agent`) ; un service qui a déjà un geste en cours (409
`deploy.service_busy`, jugé par la base à l'écriture du run). Tant que l'agent n'a pas rapporté ses droits,
l'ordre part et l'agent juge. Un droit coché que le compte de
l'agent ne peut pas exercer n'est pas refusé d'avance non plus : le plan dit
`unavailable` et sa raison (`right_reason`), l'ordre part, et l'agent le refuse
avant d'écrire (`docker_denied`, `path_denied`…, « Les droits d'un agent »).

**L'interface** : la carte **Déploiement** de la fiche d'un service Compose
montre le dossier, les unités qui montent un dossier de données, le
`compose.yml` tel qu'il sera écrit (replié), le dernier ordre avec son état et
sa sortie, et le bouton « Déployer » ou « Redéployer », qui ouvre la boîte où
l'`.env` se tape. Elle suit les sujets `directory`, `actions` et `machines`.
Routes : `GET /api/directory/services/{id}/deploy-plan`, `POST
/api/directory/services/{id}/actions/deploy` et `…/actions/redeploy`, corps
`{"env": null}` ou `{"env": "CLE=valeur\n"}`, `201` avec l'ordre. Le champ
`service_id` des ordres (`GET /api/actions`) nomme le service visé. Le corps
d'un déploiement a sa propre borne (256 Kio) : un `.env` de 64 Kio écrit en
JSON dépasse celle d'un formulaire.

**La sauvegarde d'avant** (R-SAUV-7, R-E3-13, R-D2-10). Avant d'envoyer
l'ordre d'un service qui a une base, `send` (le seul chemin de Déployer,
Redéployer, Passer à et Revenir) demande à restic ce qui précède
(`restic.BeforeDeploy`, une seule définition) :

| Cas | Ce qui se passe |
| --- | --- |
| Une base (`databasesOf`), une destination externe, et son plan d'office le sauvegarde (`planStateOf` : géré, environnement coché, pas sorti du plan) | Le plan rend `backup_before: "backup"`. Tout est jugé d'abord ; puis le geste est une chaîne `action.Chain` sous `chain:deploy:<service>:<id>` : `step.backup_before` lance `restic.backup` de la sauvegarde d'office (la première destination qui le porte), puis `step.files` envoie l'ordre. La requête rend le run de la sauvegarde (ou le refus de son envoi) ; la chaîne continue derrière elle, pour la vie de `serve` |
| La sauvegarde ne réussit pas | La chaîne s'arrête : **aucun ordre de déploiement**. Le plan rend `backup_before_failed` (le run, sa raison) tant qu'aucun ordre du dossier n'est parti depuis ; la boîte offre « Déployer sans sauvegarde » (`without_backup: true` dans le corps), qui dit ce qu'il coûte ; l'audit de l'ordre porte alors `backup_before: skipped` |
| Une base, aucune destination | Le plan rend `no_destination` : l'ordre part seul, la boîte affiche `service.no_backup_warning` et « Ajouter une destination » |
| Pas de base, environnement décoché, sorti du plan | Rien : l'ordre part seul |

Le run de la sauvegarde porte le service (`service_id`) : le verrou du
service tient pendant la sauvegarde (ARB-93). Aucune colonne ne note la
sauvegarde d'avant : elle a son run, `restic_backups` son dernier passage.
**Coût** : `serve` arrêté entre les deux maillons, rien n'est renvoyé, mais
rien ne reprend le geste au démarrage (le `.env` tapé n'est gardé nulle
part) : l'opérateur relance « Redéployer », qui refait une sauvegarde.

**Arrêter, relancer, retirer, purger** (R-VIE-6, R-D1-8) : quatre ordres sur
le dossier d'un service déployé, chacun avec `service_id`, `project` et
`folder` et rien d'autre (`agentwire.ServiceParams`, journal de ces trois
champs), droit `docker.update`, sans secret.

| Geste | Ordre, ce que l'agent lance | Depuis (`life`) | Après un succès | Verbe, niveau |
| --- | --- | --- | --- | --- |
| Arrêter | `docker.stop` : `compose … -p <projet> stop` | `running`, `failed`, `rolled_back`, `awaiting_decision` | `stopped` | `service.stop`, 1 (inverse : `service.start`) |
| Relancer | `docker.start` : `compose … start` | `stopped` | `running` | `service.start`, 1 |
| Retirer | `docker.remove` : `compose … down --remove-orphans`, **jamais** `-v` ni `--rmi` : le dossier, `data/`, `conf/`, l'`.env` et les volumes restent | tout sauf `declared` et `removed` | `removed` | `service.remove`, 2 (un jeton dépose une demande) |
| Purger | `docker.purge` : efface le dossier du service | `removed` seulement | la déclaration part | `service.purge`, 3 : interface seulement, aucun jeton |

- **Une table** : `deploy.lifeGestures` dit la vie que chaque geste exige, son
  refus (409 `deploy.not_running`, `deploy.not_stopped`,
  `deploy.already_removed`, `deploy.not_removed`) et la vie qu'il pose. Un
  service sans dossier (observé) : 409 `deploy.not_deployed`. Le plan de
  déploiement rend `gestures`, ceux que la vie permet ; la carte montre leurs
  boutons d'après lui. Un projet Compose partagé : 409 `deploy.project_shared`
  (un `down` retirerait les conteneurs de l'autre). L'agent, son droit, la
  machine en ligne et le verrou du service se jugent comme pour tout ordre.
  Depuis `removed` : « Redéployer » (`docker.update`, le dossier existe) ou
  « Purger ».
- **Ce que l'agent juge** : le dossier est celui d'un service
  (`IsServiceFolder`) et le projet celui qui s'en déduit (`ComposeProjectOf`),
  sinon `bad_order` avant tout appel ; puis la racine et chaque étage du
  dossier sans suivre de lien (`serviceDir` : `path_outside_right`). Un dossier
  absent : `service_dir_missing` (refusé), sauf pour purger, qui réussit (« déjà
  effacé »).
- **Purger, dans l'ordre** : l'agent efface le dossier du service par son
  parent ouvert (jamais celui du projet). Ce que son compte ne peut pas
  retirer (`EACCES`, écrit par un conteneur root) part par un conteneur
  jetable : `docker run --rm --network none --mount
  type=bind,source=<dossier>,target=/purge <image> find /purge -xdev
  -mindepth 1 -delete`, l'image busybox 1.37.0 **fixée par empreinte** dans
  le binaire (`agent.purgeImage`), qui ne monte que ce dossier et ne traverse
  aucun montage (`-xdev` : un système de fichiers monté dans le dossier fait
  échouer la purge, rien hors du dossier ne bouge) ; puis l'agent retire le
  reste. Un dossier qui ne part pas en entier : `failed`, `path_unwritable`.
  Au rapport réussi, et **seulement là** (`deploy.SettleServiceLife` →
  `Directory.PurgeService`), le serveur efface dans **une** transaction les
  membres de page de statut du service, détache ses sondes et les met en
  pause (`service_id` nul : elles restent, avec leur historique, sous
  Réglages › Sondes), puis la déclaration (`CASCADE` : unités, variables,
  silences…). Audit `service.purge` : nom, `machine_id`, `folder`, `last_release`
  (dernier numéro de version, lu avant l'effacement). Les lignes
  d'avant restent. Un échec, un refus ou un ordre expiré
  laissent la déclaration en `removed` ; la raison se lit sous le dernier ordre
  du plan (qui lit désormais tous les ordres du service). Un projet dont les
  services sont purgés ne les compte plus : il peut se retirer.
- **Le plan** : `GET …/delete-plan` d'un service retiré rend le plan de la
  purge (`DeclaredServicePurgePlan`) : membres de page de statut emportés,
  sondes détachées et mises en pause, rien qui retienne. Pour un autre service, le plan de la
  suppression, inchangé.
- **L'interface** : « Arrêter » et « Relancer » partent au clic ; « Retirer »
  se confirme (`ConfirmGesture`, `click`) ; « Purger » est `ConfirmGesture` en
  mode `typeName` : le plan d'abord, puis le nom du service tapé à
  l'identique (`typedNameMatches`) ; le bouton reste fermé tant que le nom
  n'est pas exact ou que le plan n'est pas montré (`blocked` : chargement ou
  erreur).
- **Routes** : `POST /api/directory/services/{id}/actions/stop`, `…/start`,
  `…/remove`, `…/purge`, sans corps, `201` avec l'ordre.

**Passer à la version proposée** (`POST /api/directory/units/{id}/actions/upgrade`,
corps `{"version": "<tag>"}`, `201` avec l'ordre, comme `redeploy`) : depuis
la carte « Mise à jour de l'image » d'un conteneur, un geste change la
version déclarée de l'unité puis redéploie son service.

- **La version est celle que l'agent propose, rien d'autre.** Elle doit être
  **égale** au `newer_tag` du constat le plus récent parmi les conteneurs
  rattachés à l'unité (`Directory.OfferedVersion`), sinon 409
  `deploy.version_not_offered`. Une unité `hold` ou `ignore` n'a pas d'offre.
  Seuls comptent les conteneurs qui tournent l'image déclarée (même registre,
  même dépôt) ; un tag venu du registre qui n'a pas la forme d'une version de
  l'annuaire (« $ », « # », « : », « / », « @ », retour, `latest`, plus de 128
  caractères) n'est jamais offert.
  Pour une autre version, ou une empreinte changée sous le même tag : modifier
  le service, puis « Redéployer » (deux gestes, comme avant).
- **Tout se vérifie avant d'écrire, et un refus n'écrit rien** : l'unité
  existe (404 `directory.unit_not_found`) et est un conteneur (422
  `directory.unit_not_container`) ; le service est déployé (409
  `deploy.not_deployed`) ; l'agent n'a pas rapporté son droit sans
  `docker.update` (409 `deploy.right_missing`) ; la machine est en ligne (409
  `machine.offline`) ; l'unité n'épingle pas d'empreinte (409
  `deploy.unit_pinned_digest` : l'empreinte appartient à l'ancien tag,
  l'opérateur la retire à la main) ; la version est offerte ; elle a la forme
  d'une version de l'annuaire (422 `directory.version_invalid` ou
  `directory.version_latest`, jugé **avant** le rendu : le motif du compose
  lirait un « : » ou un « / » comme une partie du nom de l'image) ; et le
  `compose.yml` de la nouvelle version **se rend** (un tag que le rendu refuse,
  `directory.image_invalid`, n'est jamais écrit).
- **Puis, dans cet ordre** : `Directory.SetUnitVersion` (le composant de
  l'annuaire : une transaction pour la version et la date du service, puis le
  rapprochement, les images à ne plus interroger et le direct, comme pour toute
  écriture de l'annuaire) ; ensuite `Redeploy` (`docker.update`, `.env` de la
  machine inchangé).
- **Pas de transaction entre l'annuaire et l'ordre** : si l'envoi échoue après
  l'écriture (la machine tombe entre les deux), la version reste changée et
  l'erreur revient à l'opérateur, qui redéploie. C'est le découpage des deux
  gestes d'avant, en plus court.
- **Au journal** : `service.update` sur le service, avec `unit`,
  `version_before`, `version_after` et `via: upgrade`, puis le `action.order`
  habituel du redéploiement.
- **Le retour de version est automatique** (voir « Le retour de version d'un
  service » plus bas) : la montée part avec un filet, l'agent juge la santé et
  revient seul à la version d'avant. **Les données ne sont pas restaurées.**
  Tout redéploiement d'un service qui a une version active a le même filet.

### Prendre en main un service lancé à la main

Un service lancé à la main porte la marque « non géré » (`mark =
"unmanaged"` dans l'API : mode `observed` et des conteneurs rattachés,
`directory.MarkOf` ; `free` : « Compose à vous ») ; son bouton principal est
« Prendre en main » (R-MODE-5, R-MODE-7, D1 §3, T06-14, ARB-77). Trois gestes,
des commandes à copier, aucune à écrire.

| Temps | Ce qui se passe |
| --- | --- |
| Ouvrir | `POST …/actions/propose-adoption` (`service.adopt.propose`, niveau 1, jamais un `GET`). L'annuaire lit, sans rien écrire, les conteneurs rattachés et leur relevé (`directory.ProposeAdoption`) : les unités, un dossier de données par montage copiable (le premier à `data/<unité>`, les autres à `data/<unité>.<nom>`), les refus clé par clé avec le chemin fautif. Puis l'agent lit **une fois** les noms du `.env` du dossier Compose : ordre `docker.env_names` (paramètre : l'identifiant du conteneur, droit `docker.deploy`) ; l'agent relit lui-même le label chez Docker, juge le chemin (`shape.CleanDataPath`), ouvre le `.env` sans suivre de lien ni bloquer sur un tube, 128 Kio au plus, et rend les noms par la lecture du rapport de déploiement (`envEntries`, `envNamesFrom`). Les noms vont à la page par `action.SendAndAwait` (20 s au plus), **jamais en base** ; sans réponse, la page dit « noms non lus » et laisse confirmer |
| Confirmer | `POST …/actions/adopt` (`service.adopt`, niveau 1). Refusé avant toute écriture si l'agent n'annonce pas `docker.deploy@6` et `docker.update@6` (`deploy.agent_too_old`), n'a pas le droit, ou si la proposition porte un refus. Puis, dans **une** transaction (`store.AdoptDeclaredService`) : le rangement (le projet neuf s'il y en a un), les dossiers de données relevés, la prise en main (`mode = managed`, `life = declared`, dossier `<projet>/<service>-<environnement>`, projet Compose qui s'en déduit) ; l'ancien projet Compose et l'ancien dossier se gardent dans `former_compose_project`, `former_compose_dir`. Audit `service.manage` (déclencheur `adopt`). Ensuite l'ordre `docker.deploy` avec `prepare` (sans secret, sans version) : l'agent écrit le dossier et `data/`, y pose le témoin `.kagu-prepared` (fichier ordinaire à lui, qui contient l'identifiant du service : un autre service ne s'y déploie pas) et ne lance rien. L'ancien service tourne toujours |
| Les commandes | Rendues par l'API, une fois le service pris en main : `docker compose -p <ancien projet> down` (le projet relevé, `former_compose_project`, jugé par la forme d'un nom de projet ; vide sinon) ; `sudo cp -a <source>/. <racine>/<dossier>/data/<dir>/` par montage ; `sudo install -m 600 -o kagu-agent <ancien dossier>/.env <racine>/<dossier>/.env`. Un chemin n'y entre que s'il passe `shape.CleanDataPath` (lettres, chiffres, « . _ / - », 254 au plus, propre) ; aucune citation shell |
| Revenir à la page | Pris en main, pas encore démarré (`directory.IsAdopted` : géré, `life = declared`, `former_compose_project` posé), le service n'a plus de marque ; l'API rend `adopting: true` et la fiche garde le bouton « Prendre en main » vers la page (Rendre la main, les commandes) |
| Démarrer | Le `docker.deploy` ordinaire (`…/actions/deploy`). Refusé tant qu'un conteneur rattaché au service tourne sous un autre projet Compose (`deploy.foreign_project_running`, lu au dernier relevé) : l'ancien conteneur reste rattaché par `former_compose_project` tant que `life = declared`. L'agent accepte ce dossier qui existe déjà **seulement** s'il porte son témoin, rejuge `data/`, ne retire jamais ce dossier sur un échec, et ôte le témoin après `docker compose up`. Le premier « Démarrer » réussi (`life = running`) efface `former_*` |
| Rendre la main | `POST …/actions/unadopt` (`service.unadopt`, niveau 1, audit `service.unadopt`) tant que `life = declared` : le service redevient observé, son projet Compose d'avant rendu, son dossier vidé dans la base ; il reste rangé. Rien ne bouge sur la machine. Pendant un « Démarrer » en vol (run `docker.deploy` hors `prepare` ouvert) : `directory.unadopt_starting`. Après « Démarrer » : `directory.unadopt_started` |

Ce qui ne se prend pas en main reste non géré, une clé par cause :
`directory.adopt_privileged`, `_cap_add`, `_devices`, `_docker_socket`
(`/var/run/docker.sock`, `/run/docker.sock`), `_host_network`,
`_mount_outside` (une source `bind` hors de `directory.AdoptableRoots` :
`/opt`, `/srv`, `/home`, `/mnt`, `/data` ; les volumes nommés se copient),
`_mount_shared` (une source qu'un conteneur d'un autre service monte aussi),
`_mount_file` (un fichier monté seul, même sous une racine admise : l'agent
relève la nature de la source par `Lstat`, sans l'ouvrir ; un lien compte
comme fichier),
`_dollar`, `_built_here` (image sans `RepoDigests`), `_path_unsafe`,
`_too_many_mounts`, et `deploy.project_shared` (le juge est
`directory.ServicesSharingProject`, que le déploiement appelle aussi).

Le coût : une lecture d'image par image et par inventaire (`image_built_here`) ;
une attente de quelques secondes à l'ouverture de la page ; un `Lstat` par
chemin monté et par inventaire. Une source que l'agent ne peut pas lire (ou
un agent plus vieux) n'a pas de nature : elle se propose comme un dossier, et
si c'est un fichier la commande `cp` échoue sous les yeux de la personne. Le
témoin est forgeable par root sur la machine, qui peut déjà tout.

### Le retour de version d'un service

> Lot A du cadrage « mise à jour sûre d'un service » (#493). Le retour des
> **données** (restauration d'une sauvegarde) n'existe pas encore : ce lot ne
> remet que la **version**.

**Le filet sur tout redéploiement** (R-D2-4). Une montée de version, et tout
`docker.update` d'un service qui a une version `active` (« Redéployer », même
sans rien changer), partent avec le filet (`deploy.Service.safetyNet`, appelé
par `send`). Un premier déploiement, ou un service sans version active (le
premier a raté), part sans : il n'y a rien à retrouver. « Montée » vaut
ci-dessous pour les deux ; seule une montée de version écrit
`service_updates` et sa version d'unité.

**Qui fait quoi.** La montée est une transaction de l'**agent** : il garde
l'ancien compose, note qu'il va écrire, juge la santé **lui-même**, revient
**seul** si besoin, **une seule fois**. Le serveur n'est pas nécessaire pour
revenir ; il pose le filet, range le résultat et prévient.

| # | Qui | Ce qui se passe | Si ça échoue |
| --- | --- | --- | --- |
| 1 | Serveur | `Upgrade` juge : agent capable (`deploy.rollback_unavailable`), rend le compose à la nouvelle version, écrit le run `docker.update` avec `rollback{health_window_seconds, stable_seconds}` (300 s et 120 s), ce qui prend le verrou du service, **puis** écrit la version dans l'annuaire (`ServiceOrder.Locked`), **puis** livre l'ordre ; la ligne `service_updates` (version d'avant, d'après, `pending`) est écrite avec le run. Une montée sur un autre service de la machine ne bloque pas. Deux montées simultanées d'un service : une seule a son run, elle seule écrit sa version | Refus 409, rien d'écrit, `deploy.service_busy` compris. Une livraison qui échoue après le verrou laisse la version écrite, l'erreur revient à l'opérateur, qui redéploie. Une écriture de la version qui échoue sous le verrou se dit au journal (`write upgraded version`) sans annuler l'ordre : l'annuaire garde l'ancienne version, la machine monte |
| 2 | Agent | Rejuge les bornes (fenêtre 2 à 30 min, stabilité 1 à 10 min et plus courte que la fenêtre ; sinon `bad_order`). Copie `compose.yml` en `compose.previous.yml` (et `.env` en `.env.previous` si un `.env` part ; les fichiers que `conf/.<produit>-files` nomme, en `conf.previous/`, bornés à 64 Kio, jamais un lien, jamais le dossier des routes ; la liste d'avant, gardée dans le marqueur), note les redémarrages déjà comptés de chaque conteneur, écrit le **marqueur** `<état>/service-update-<projet>.json` (0600, atomique) **avant** d'écrire le nouveau compose | Refus avant écriture (`service_busy` au jugement, ou `busy` à l'armement, si une fenêtre est déjà ouverte pour ce projet, `no_previous`, `path_unwritable` si un fichier déclaré ne peut pas être gardé fidèlement ou si le fichier listé est un dossier, `path_outside_right` si le fichier listé est un lien, `state_unwritable`) ; une écriture qui échoue remet l'ancien fichier, sans Compose |
| 3 | Agent | Écrit le nouveau compose, lance `compose up`, puis relit toutes les 5 s la santé des conteneurs du projet jusqu'à l'échéance | `compose_failed` → étape 4 sans attendre |
| 4 | Agent | **Sain** : marqueur retiré, `compose.previous.yml` gardé jusqu'à la montée suivante, run `succeeded`. **Malsain** : lit les 20 dernières lignes de journal des conteneurs en défaut, remet `compose.previous.yml` (et l'`.env`, et les fichiers déclarés d'avant : ceux que la version ratée a ajoutés à la liste partent, le reste de `conf/` ne bouge pas), relance Compose, juge la version revenue sur la même fenêtre | — |
| 5 | Agent | Version d'avant saine : run `failed`, raison `rolled_back_version`. Malsaine aussi, ou impossible à remettre : `rollback_failed`, **jamais de seconde remise en état**, rien n'est arrêté de plus | — |
| 6 | Serveur | **Une seule transaction**, celle du run, clôt la version `failed` (`judged_by = probes` si un veto de sa fenêtre a été pris par l'agent, `deploy.JudgedByOf`) **et réécrit la déclaration entière depuis l'instantané de la version active** (`store.settleRelease` → `directory.RestoredService`, rejugée comme l'édition ; une unité retirée depuis revient comme nouvelle) : le bandeau s'éteint. Puis `Record` pose la vie (`rolled_back`, ou `failed` sur `rollback_failed`, `deploy.LifeAfter`) et `deploy.SettleUpdate` dit la remise (`directory.AnnounceRestored` : audit `service.update`, acteur `rule`/`deploy`, la déclaration remplacée étant l'instantané de la version ratée). Une montée de version ferme aussi `service_updates`, écrit `action.rolled_back` (acteur : l'agent) et ouvre l'alerte `service_rolled_back` | Un rapport arrivé après l'expiration du run (une heure) ne réécrit pas la déclaration. Une réécriture coupée (erreur de base) annule toute la transaction : rien ne bouge, le rapport est refusé, l'agent le renvoie. Une réécriture refusée (l'instantané rejugé ne passe plus : un nom ou une clé de rattachement pris depuis) clôt quand même la version `failed` et le run ; la déclaration reste, l'audit le dit (`service.restore_refused`, `rule`/`deploy`, avec `key`, `service_id`, `run_id`), et le bandeau des modifications en attente montre l'écart. Sans version active (le premier déploiement a raté), rien n'est réécrit : une montée revenue remet sa version d'unité d'avant, comme un refus de l'agent avant écriture |

**Ce qui est « sain »** (jugé par l'agent, tous les conteneurs du projet,
labels Compose, ceux d'un `compose run` exclus) :

| Conteneur | Sain si |
| --- | --- |
| Avec HEALTHCHECK | `healthy` avant l'échéance ; `unhealthy` : malsain tout de suite ; `starting` à l'échéance : malsain |
| Sans HEALTHCHECK | `running`, **sans redémarrage depuis la montée**, depuis au moins 120 s |
| Dans tous les cas | `restarting`, `dead` ou `exited` : malsain tout de suite. Aucun conteneur : on attend, puis malsain à l'échéance |

C'est la règle de `container.NeedsAttention`, recalculée par l'agent depuis
l'API Docker ; un test les tient égales pour ce qui tourne. **Sans HEALTHCHECK,
« sain » veut dire « ne plante pas »** : un service qui affiche une erreur sans
planter est jugé sain.

**Reprise.** Un agent qui redémarre pendant la fenêtre relit le marqueur et
juge ce qui tourne, avec le temps qui reste ; un marqueur illisible est écarté
**bruyamment** (journal de l'agent), sans aucune action sur le service. La
fenêtre **ne tient pas la file** des ordres longs : la file garde l'écriture et
`compose up`, puis une goroutine par projet, qui vit avec l'agent, juge la
santé et rapporte (le run reste « accepté » jusqu'au verdict). La reprise rouvre
la fenêtre directement, sans la file, avant que le flux n'accepte un ordre.
Tant que le projet est jugé (veille puis retour), l'agent refuse `service_busy`
tout ordre qui le vise (`docker.deploy`, `docker.update`, `restic.backup` du
service) et `busy` `agent.update` ; les ordres des autres services passent, et
`docker.rollback` aussi (c'est le veto ; son audit `action.order` porte `probe_id` et `probe_machine_id`, la sonde qui l'a causé). Arrêt de l'agent : pas de verdict, le
marqueur reste, la reprise juge. Le jugement est refait au début du travail : un ordre accepté avant
l'ouverture de la fenêtre (pendant l'écriture ou `compose up` de la montée)
attend dans la file, puis est refusé `service_busy` (`busy` pour `agent.update`)
quand son tour vient, sur son run, sans rien exécuter. Coût : il est d'abord
« accepté », puis refusé.

**L'ordre `docker.rollback`.** Sans autre paramètre que le projet, droit
`docker.update`. L'agent le refuse (`no_pending_update`) s'il n'y a pas de
fenêtre ouverte pour ce projet ; sinon la montée revient tout de suite à la
version d'avant (c'est elle qui rapporte). Le serveur sait l'envoyer
(`deploy.Service.RollBack`) : c'est le **veto des sondes** (R-VIE-3). Une sonde
liée au service (`probes.service_id`) qui **passe** « Hors ligne » (la
transition, pas chaque essai ; jamais une sonde en pause, suspendue, ou un
essai rejoué) appelle le crochet `probe.Vetoer`, branché sur le déploiement
dans `cmd/kagu` (`probe` ne connaît pas `deploy`). `deploy.Service.ProbeFailed`
envoie le veto si le dernier ordre qui écrit le dossier du service est un
`docker.update` encore ouvert (`sent` ou `accepted`) parti avec un filet, et
qu'aucun `docker.rollback` n'a été demandé depuis : **un veto par fenêtre**,
même si deux sondes tombent. Acteur de l'ordre : `rule`/`probes`. Un veto
refusé (`no_pending_update` : la fenêtre venait de se fermer) ne change rien ;
la version n'est « jugée par les sondes » que si l'agent l'a pris
(`succeeded`) et que la montée est revenue.

**Une sonde dont la cible change avec la version** (ARB-85, #1138). Si la
sonde qui tombe vise un **numéro de port publié** par la version active (quel
que soit l'hôte de la cible : l'hôte n'est pas comparé, il ne se lit pas sans
ambiguïté, ARB-90)
(`ServiceDefinition.DeclaredHostPorts`, relu des instantanés de `service_releases`)
et que la version de la fenêtre ne publie plus, la panne vient de la version :
`ProbeFailed` n'envoie **pas** de veto, il met la sonde en pause
(`probe.Service.PauseForTargetChange`, acteur `rule`/`probes`). Sa page montre le motif
`target_changed` ; l'audit `probe.pause` le porte (`reason`) ; l'alerte « Hors
ligne » se résout comme pour toute pause. La reprise efface le motif. Coût : une
sonde sur un port que la version abandonne n'est plus jugée pour ce service tant
que la personne n'a pas changé sa cible. Une sonde liée au service qui visait
une autre machine sur ce numéro est mise en pause de la même façon, avec le même
motif ; elle ne jugeait pas le service. Hors portée : l'adresse (hôte, chemin)
n'est pas dans l'instantané d'une version, elle n'est donc pas comparée.

**La capacité.** L'agent redit à chaque ouverture du flux
`Kagu-Agent-Service-Rollback: 2` (`agents.service_rollback_version`). Le 1
remettait `compose.yml` et `.env` ; le 2 remet aussi `conf/` (fichiers
déclarés). Le serveur ne lit que « supérieur à 0 » (`CanRollBackService`) : un
agent resté à 1 reçoit la montée, mais au retour son `conf/` n'est pas remis.
Sans elle (un agent d'avant ce lot), **la montée de version est refusée**
(`deploy.rollback_unavailable`), et le redéploiement d'un service qui a une
version active aussi : la version deviendrait active sans jugement. Le
premier déploiement reste permis. Le
protocole reste en version `2` : le champ `rollback` de `DockerParams`, le champ
`journal` d'`ActionResult` et le genre d'ordre sont optionnels.

**L'alerte `service_rolled_back`.** Objet : le **service** (une alerte par
service, `service_id` posé : taire le service la tait). Attention ; **danger** si
le retour a échoué aussi. Elle porte la version qui n'a pas tenu (`target`),
celle où le service est revenu (`version`) et `log` (20 lignes, 2 Kio au plus,
valeurs de l'`.env` masquées par l'agent). Elle se referme à la prochaine
montée confirmée du service.

**Le journal dans les notifications.** Une case par canal, « Joindre les
journaux » (`alert_channels.attach_logs`, **oui** pour les canaux existants et à
la création dans l'interface ; **non** pour un client d'API qui n'envoie pas le
champ). Éteinte, `Details.Log` est retiré avant le rendu : le journal ne quitte
la maison par aucun format. Allumée : bloc de code (Discord, Slack), texte
(ntfy, e-mail), `<pre>` (e-mail HTML, Matrix) ; le JSON de Kagu le porte
dans `alert.details.log`. **Le masquage ne connaît que les valeurs de l'`.env`** :
un journal peut contenir un secret qu'il ne reconnaît pas.

**Ce que ça coûte.**

| Coût | Pourquoi |
| --- | --- |
| **Les données ne sont pas restaurées** | Écrit pendant la fenêtre, une base migrée par la nouvelle version peut empêcher l'ancienne de démarrer : le retour échoue alors (`rollback_failed`, alerte de danger). La restauration d'une sauvegarde est le lot D |
| Un agent d'avant ce lot ne peut plus monter un service de version | Sans lui, rien ne revient seul ; il faut mettre l'agent à jour d'abord |
| Les autres ordres longs de la machine attendent la fin de la fenêtre | Un seul worker : c'est aussi ce qui garantit une montée à la fois |
| Une erreur sans plantage est jugée saine | Sans HEALTHCHECK, la santé est la stabilité |
| `compose.previous.yml`, `.env.previous` et `conf.previous/` restent dans le dossier du service | L'`.env.previous` garde les anciens secrets, en `0600`, jusqu'à la montée suivante ; une sauvegarde du dossier les emporte comme l'`.env`. `conf.previous/` garde en double les fichiers déclarés (pas un secret, R-D4-5) ; il est vidé à la montée suivante |
| Le journal sort de la maison | Voir la case par canal ci-dessus |

### Revenir à une version choisie

> T06-19. Une personne choisit la version ; l'agent ne revient seul qu'à
> l'active (ci-dessus). Les données ne reviennent pas : le second choix de la
> fenêtre attend la restauration en place (T09-15).

`POST /api/directory/services/{id}/actions/revert {"number": N}`, verbe
`service.revert` (niveau 1, inverse lui-même : revenir à la version quittée ;
**borné** par jeton, « Un retour par jeton »).

**L'écran le sait d'avance** : la liste des versions rend `revertible` et
`revert_refusal` (la clé du refus), jugés par `deploy.CheckRevertible` (état
puis empreintes), la même fonction que `Revert`. Une ancienne version sans
empreinte montre « Revenir » grisé avec sa raison. Le serveur ne rend
`revert_refusal` que pour une ancienne version (`superseded`) : pour l'active,
une version en cours ou en échec, il est vide et l'écran n'a pas de bouton.
L'écran affiche ce refus tel quel, il ne juge pas l'état.

| # | Qui | Ce qui se passe | Si ça échoue |
| --- | --- | --- | --- |
| 1 | Serveur | `deploy.Service.Revert` juge sans rien écrire : le plan (service, machine, agent), la version `N` **de ce service** (`GetServiceRelease`), la cible (`deploy.CheckRevertible` : `superseded` seulement, chaque unité avec son empreinte), la déclaration de `N` (`deploy.RevertedService` : l'instantané entier, sauf machine, nom, environnement et projet Compose, qui sont au service ; rejugé par `directory.RestoredService`), dont chaque fichier déclaré reprend son texte (`FillReleaseFiles` : l'instantané ne porte que l'empreinte ; `directory.file_content_missing` si un texte n'est plus là), l'empreinte de chaque unité de `N` (rejugée par `pinnedTo`), le rendu (`Render`, chaque image en `image:version@sha256:…`) | `404` : rang inconnu, `0`, négatif, d'un autre service. `409` : `deploy.release_failed` (`failed`, `refused`), `deploy.release_not_superseded` (l'active, une en cours), `deploy.release_unpinned` (une unité sans empreinte : version d'avant T06-17, la 1 de la migration). Rien d'écrit |
| 2 | Serveur | `send` comme un redéploiement (`docker.update`, filet de T06-18 toujours, `.env` jamais envoyé, `data_dirs` du rendu). **Une transaction** (`store.InsertServiceRun`) écrit le run (verrou du service), **réécrit la déclaration** depuis l'instantané de `N` (`store.revertDeclaration` → `fillFileContents`, puis `deploy.RevertedService`), puis la version `pending` : instantané de la déclaration écrite (identifiants des unités revenues compris), `reverts_number = N` | `deploy.service_busy`, refus de l'annuaire (un nom pris depuis), machine hors ligne : rien d'écrit, ni run, ni déclaration, ni version |
| 3 | Agent | Un `docker.update` ordinaire : remplace `compose.yml`, garde `.env`, ne touche pas `data/`, juge la santé, revient seul à l'active si besoin (ci-dessus) | Comme toute montée : `rolled_back_version` remet la déclaration à l'active |

**L'empreinte épingle le rendu, pas la déclaration** : la déclaration revient
égale à l'instantané de `N`, le redéploiement suivant reprend le tag, et
monter une unité reste permis (`deploy.unit_pinned_digest` ne s'applique pas).

**Par jeton**, le niveau se calcule sur ce que le retour exécute (R-D2-13) :
« Un retour par jeton ».

**À l'écran** : onglet Versions, « Revenir à cette version » sur une version
dont l'API dit `revertible` ; la fenêtre (`PickList`) a deux choix,
« Garder les données d'aujourd'hui » coché, « Revenir aussi aux données
d'avant » grisé avec sa raison. La fenêtre nomme la version par son nom
montré (`shown_label`, T06-21) ; le rang ne sert qu'à la viser. La nouvelle
version porte le nom de celle qu'elle reprend.

**Au journal** : `action.order` du `docker.update`, avec `reverts_number`,
puis `service.update` pour la déclaration réécrite (`directory.AnnounceRestored`,
acteur : la personne ; la différence avec la déclaration d'avant), qui fait
aussi le rapprochement et le direct de l'annuaire.

| Coût | Ce que ça rapporte |
| --- | --- |
| Une version d'avant T06-17 (sans empreinte) ne se reprend pas | Un tag déplacé ne rend jamais une autre image |
| La transaction du run écrit l'annuaire (store → `deploy.RevertedService`) | Un retour refusé ne laisse pas une déclaration réécrite sans version |
| La déclaration rendue est calculée deux fois (avant l'envoi, puis dans la transaction) | Le rendu est jugé avant toute écriture ; une édition entre les deux écrit la déclaration du moment, rendue un instant plus tôt |

### Commandes d'avant, migration au démarrage et premier démarrage

> T06-20. Une migration de base ne se défait pas en remettant l'ancienne
> image : quand la base a pu changer, l'agent ne revient pas seul, une
> personne tranche (R-VIE-4).

**Les champs** (migration `084`), jugés par l'annuaire, un service Compose
seulement (`directory.pre_deploy_invalid`, `directory.first_start_invalid`,
422) :

| Champ | Où | Forme |
| --- | --- | --- |
| `pre_deploy` | Unité (`service_units.pre_deploy`, JSON `[[…]]`) | 4 commandes au plus ; chacune une liste de 1 à 16 arguments non vides, 256 octets au plus, sans caractère de contrôle (`agentwire.IsUnitCommand`, une définition, rejugée par l'agent). Un `$` passe : rien ne l'interpole sur l'hôte |
| `migrates_on_start` | Unité (`service_units.migrates_on_start`, 0/1) | L'unité migre sa base au démarrage (R-D1-12) |
| `first_start` | Service (`declared_services.first_start`, JSON `{unit, command}`) | Une unité du service, une commande aux mêmes bornes (R-D2-15) |
| `first_start_done` | Service (`declared_services.first_start_done`, 0/1) | Posé par la clôture d'une version `active` (`store.settleRelease`), jamais par une déclaration. La migration le pose pour un service qui a déjà tenu une version |

**Posés par `apply` seulement** (clés `pre_deploy:` et `migrates_on_start:`
d'une unité, `first_start:` d'un service) : l'API et l'écran ne les portent
pas, et une édition par eux les garde (`directory.KeepingApplyFieldsOf`) ;
ils se lisent dans l'instantané des versions (`GET …/releases`). Les trois
premiers sont figés dans l'instantané de la version (R-D2-1). Par
jeton, les changer est de niveau 2 (`directory.Classify` ne garde sûrs que la
version et l'empreinte d'une image, R-D1-15) ; dans le plan d'`apply`,
`pre_deploy` et `first_start` ajoutés ou changés sonnent
`manifest.warn_command` (R-C1-11).

**L'ordre** (`deploy.commandsOf`, appelé par `send`) porte `pre_deploy` à
plat (`[{unit, command}]`, dans l'ordre des unités), `migrates_on_start` (les
noms) et `first_start` tant que `first_start_done` est faux. Un retour
(`Revert`) ne porte ni `pre_deploy` ni `first_start` (R-D2-3), seulement
`migrates_on_start`. Un ordre qui porte `first_start` part toujours avec la
fenêtre de santé, premier déploiement compris (`safetyNet`). Un agent qui ne
connaît pas ces champs refuse l'ordre `bad_order` (lecture stricte) : il ne
reviendrait jamais seul sur une base migrée sans le savoir.

| # | Qui | Ce qui se passe | Si ça échoue |
| --- | --- | --- | --- |
| 1 | Agent | Rejuge les commandes contre les unités du compose (`agentwire.CheckOrderCommands`) ; `first_start` sans fenêtre, ou une fenêtre sur `docker.deploy` sans `first_start` : `bad_order` | Rien n'est écrit |
| 2 | Agent | Sur **tout** déploiement, premier compris, avec ou sans fenêtre : garde la version d'avant s'il y a une fenêtre (un premier déploiement n'a que le marqueur), écrit les fichiers, puis lance chaque commande d'avant (`runPreDeploy`, une seule définition, appelée par `safeUpdate` et `writeAndUp`) par `docker compose … -p <projet> run --rm -T [--no-deps] <unité> <arguments>` (`--no-deps` dès qu'une version d'avant est là : les dépendances qui tournent ne sont ni recréées ni redémarrées) : même programme constant, même environnement remplacé qu'`up`, dix minutes au plus, dans un conteneur jetable de la **nouvelle** image ; jamais un shell de l'hôte | La première qui échoue arrête tout : `up` ne part pas, la version d'avant est remise s'il y a une fenêtre ; un premier déploiement retire son dossier ; un redéploiement sans version active (pas de fenêtre) garde les fichiers écrits, comme après un échec de Compose. `pre_deploy_failed`, sa sortie masquée comme celle de Compose (`[.env]`) ; version `failed`, vie inchangée |
| 3 | Agent | `up`, puis juge la santé ; le conteneur jetable d'un `compose run` n'est pas jugé (`IsOneOff`) | — |
| 4 | Agent | Avec `pre_deploy` ou `migrates_on_start` dans l'ordre (`DockerParams.KeepsOnFailure`), le marqueur garde « ne pas revenir » (`Keep`) : santé mauvaise, veto d'une sonde ou Compose en échec → **aucun retour**, `unhealthy_kept`, le journal des conteneurs en défaut. Un redémarrage de l'agent dans la fenêtre relit le marqueur et ne revient pas non plus. `first_start` seul ne garde pas : le jugement est ordinaire ; un premier déploiement jamais sain n'a rien où revenir (`first_deploy_unhealthy`), une montée revient | Version `awaiting_decision`, vie `awaiting_decision` (`docker.update`) ; `failed` sur un premier déploiement (`unhealthy_kept` ou `first_deploy_unhealthy`), sans décision. La déclaration n'est pas réécrite : la nouvelle version tourne |
| 5 | Agent | Santé bonne et `first_start` dans l'ordre : la lance de même (`run --rm`), coche `step.first_start` après `step.health`, avant que l'adresse soit écrite (QA-36 ; la route, T07-07) | `first_start_failed`, sortie masquée ; les conteneurs restent ; vie `failed`, « Réessayer » la rejoue (`first_start_done` reste faux) |

**Décider** (R-VIE-4). L'onglet Versions montre, quand la dernière version
attend : `service.no_auto_rollback`, `service.decision_data`, puis deux
boutons. « Garder cette version » (`service.keep`, `POST
…/actions/keep`, niveau 2, audit `service.keep` avec le rang) : la version
devient `active`, l'ancienne `superseded`, la vie `running`, d'une
transaction (`store.KeepAwaitingRelease`) ; **rien ne part**, elle tourne
déjà ; rien n'attend : `409 deploy.no_decision_awaits`. « Revenir à la … »
vise l'active, que le serveur rend `revertible` tant qu'une décision attend
(`deploy.CheckRevertible`, `DecisionAwaits`) : un retour ordinaire, ci-dessus.
Un nouveau déploiement, un retour compris, clôt la version qui attendait dans
la transaction de son run : `failed`, raison `abandoned`.

**Par jeton.** `service.keep` dépose une demande (202) ; une personne
confirme. `service.revert` dépose aussi une demande, quel que soit le diff
(R-A4-12, « Un retour par jeton »).

| Coût | Ce que ça rapporte |
| --- | --- |
| Un service qui migre ne revient jamais seul : il peut rester en échec jusqu'à ce qu'une personne tranche | Jamais une ancienne image sur une base déjà migrée |
| Le veto d'une sonde ne fait pas revenir non plus | Même raison ; la version attend |
| `compose run` démarre les dépendances de l'unité (`depends_on`) au **premier déploiement seulement** ; elles restent démarrées si la commande échoue (le dossier est retiré, pas les conteneurs) | Une migration trouve sa base dès le premier déploiement |
| Sur une montée, `run --no-deps` : une commande d'avant qui a besoin d'une dépendance **nouvelle** de la version, ou dont le service est **arrêté**, échoue (`pre_deploy_failed`, sa sortie le dit) ; rien n'a bougé ; `run --no-recreate` attend la décision de Lucas sur le plancher Compose (#1172) | « Rien n'a été lancé » reste vrai : la base de la version qui tourne n'est ni recréée ni changée d'image avant la commande (R-D2-6) |
| Un service qui a déjà tenu une version ne lancera jamais un `first_start` ajouté après | « Une seule fois, après le premier démarrage sain » (R-D2-15) |
| La sortie d'une commande d'avant réussie n'est pas gardée ; celle d'un échec l'est, bornée comme celle de Compose | Le résultat reste dans ses 64 lignes |

**Ce qui ne se fait pas.**

- **`apply` ne déploie pas.** Pas de `deploy: true` dans le fichier : le
  fichier écrit l'annuaire, un déploiement est un geste à part, confirmé à
  l'écran.
- **Rien ne retire un déploiement** dans cette version : supprimer le service
  de l'annuaire ne touche pas la machine (règle existante), et le dossier, les
  conteneurs et `data/` restent.
- **Pas de compose libre** : un fichier écrit à la main devrait être validé
  (images, volumes, privilèges) et stocké ; refusé pour cette première version.
- **Pas de relecture de l'`.env`**, ni de modification sans le remplacer.
- **L'unité systemd** de l'agent doit autoriser la racine
  (`ReadWritePaths=-/srv/workspace`) : la page du jeton donne le fichier quand
  `docker.deploy` ou `docker.update` est coché. Le dossier est celui que la
  préparation a créé au nom du compte de l'agent (`path_denied` sinon). Le
  compte dédié est dans le groupe `docker`, qui équivaut à root (décision 2,
  « Ce qui manque encore ») : ce sont les premiers ordres qui lancent un
  programme.

**Au journal** : les deux `action.order` de chaque geste, avec `service_id`
et `env: sent` quand un `.env` part. Jamais le contenu de l'`.env`.

## Comment une tâche est surveillée

**Vocabulaire.** Le code dit *heartbeat*, l'opérateur dit *tâche* (*job*
dans l'API) : deux noms pour un concept, gardés exprès. Les routes, les clés
du catalogue sont figées ; renommer le paquet et les tables
ne rapporterait rien.

| Sous le nom `heartbeat` | Sous le nom `job` ou tâche |
| --- | --- |
| Le paquet `internal/domain/heartbeat` (`Heartbeat`, `Service`), les tables `heartbeats`, `heartbeat_pings`, `heartbeat_runs`, la section `heartbeats` du fichier de l'annuaire, le genre d'objet `heartbeat` des alertes et des silences | Les routes `/api/jobs…`, les clés `job.*`, les types d'alerte `job_late` et `job_failed`, le sujet direct `jobs`, les outils MCP `list_jobs`, `get_job`, `pause_job`, `resume_job`, l'écran `/taches` |

1. L'opérateur crée une tâche : un nom, un intervalle, une grâce, une
   machine facultative. Kagu tire un identifiant pour la page et un
   jeton `hb_…` pour l'URL de ping, qu'elle garde chiffré (la page doit le
   réafficher) avec son empreinte SHA-256, par laquelle un ping retrouve la
   tâche sans déchiffrer. Son état est « Nouveau », avec déjà une
   première échéance : création + intervalle + grâce. Passé ce délai sans
   aucun ping, elle passe « En retard » et l'alerte « Tâche en retard »
   s'ouvre, avec sa propre phrase : « n'a jamais signalé de passage depuis sa
   création il y a … : vérifiez que la commande de ping est bien branchée ».
   Une sauvegarde mal branchée ne reste donc pas « Nouveau » pour toujours.
   Les tâches créées avant ce correctif reçoivent la même échéance au
   démarrage de la boucle des tâches (un rattrapage dans le composant, pas
   une migration : la règle reste en Go, à un seul endroit, et se rejoue
   sans effet) ; déjà dépassée, elles passent en retard au premier
   contrôle.
2. La tâche appelle l'URL, en GET ou en POST, sans authentification :
   `/ping/{jeton}` quand elle a fini, `/ping/{jeton}/start` quand elle
   démarre, `/ping/{jeton}/{code}` quand elle finit avec ce code de sortie.
   Chaque ping repousse l'échéance à maintenant + intervalle + grâce.
3. Un `start` ouvre une exécution ; la fin la clôt avec sa durée et son code.
   Un `start` sans fin est clos en « Dépassée » par le `start` suivant ou par
   l'échéance. Un code de sortie autre que 0 met la tâche « En échec ».
4. Toutes les 15 s, une boucle passe « En retard » les tâches dont
   l'échéance est dépassée. Le prochain ping les remet « À l'heure ». Un
   retard s'inscrit dans l'historique : **une ligne « Manquée » (`missed`) par
   épisode de retard**, écrite dans la transaction qui passe la tâche en
   retard. Elle n'a ni début, ni durée, ni code, et sa fin est **l'échéance
   dépassée**, pas l'instant du contrôle. Une tâche muette trois jours en
   fait donc une seule, pas une par échéance. Si une exécution était ouverte
   par un `start`, elle est close en « Dépassée » (un échec) et **aucune**
   ligne « Manquée » ne s'y ajoute : l'échéance compterait deux fois. Une
   tâche « Nouveau » qui n'a jamais pingé écrit sa ligne (c'est un vrai
   retard) ; une tâche en pause n'en écrit pas, et la reprise non plus. Elle
   est purgée avec les autres exécutions (90 jours). Le nombre d'échéances
   manquées n'est pas stocké : une estimation (durée ÷ intervalle) se dirait
   « environ ».
5. En pause, une tâche n'a plus d'échéance, et **un ping ne la reprend
   pas** : il est écrit tel quel dans les pings bruts, pour qu'on voie qu'un
   cron oublié tourne encore, et l'URL répond toujours 200 `ok`. Rien
   d'autre ne bouge : ni l'état, ni le dernier ping, ni l'échéance, ni les
   exécutions, ni les alertes. Seule la reprise la remet en surveillance :
   elle rouvre une échéance complète ; une tâche qui n'a jamais pingé
   redevient « Nouveau » avec cette échéance. Supprimé, son URL répond 404
   et son historique disparaît avec lui.
6. **L'édition se fait sur place** (`PUT /api/jobs/{id}`) : le nom, la
   machine (facultative), l'intervalle et la grâce. L'identifiant et le jeton
   ne changent jamais par là, l'historique reste. L'échéance n'est
   recalculée que si l'intervalle ou la grâce change :

   | La tâche est | L'échéance devient | L'état |
   | --- | --- | --- |
   | en cours d'attente (Nouveau, À l'heure, Démarré, En échec) | décalée de la différence entre le nouveau et l'ancien total intervalle + grâce | inchangé |
   | En retard | dernier ping (sa création si elle n'a jamais pingé) + nouvel intervalle + nouvelle grâce, si cette date est à venir | Nouveau (jamais pingée), En échec (dernier code autre que 0) ou À l'heure ; sinon elle reste en retard |
   | En pause | rien ne change | En pause |

   Une échéance devenue passée n'est pas jugée par l'édition : la boucle des
   15 s s'en charge. Côté alertes, une tâche encore en retard ou en échec
   voit son alerte **renommée** sans nouvelle notification ; une tâche sortie
   du retard (À l'heure, Nouveau) lève l'alerte « Tâche en retard » ; un
   retour à « En échec » la lève aussi, et ouvre l'alerte « Tâche en échec ».
   L'alerte suit aussi la machine de la tâche quand l'édition la change.
7. **La série et la phrase de tête** se calculent dans le navigateur, sur
   les 20 dernières exécutions que le serveur rend (il ne calcule aucune
   série). Une ligne « Manquée » coupe une série de réussites comme un échec,
   mais **n'est pas comptée comme un échec de suite** : ce n'est pas une
   exécution. Une série d'échecs ne compte que les échecs et les
   dépassements. Pour une tâche « À l'heure » :

   | La série de réussites | La phrase |
   | --- | --- |
   | remonte à une ligne « Manquée », la première réussite d'après date de moins de 24 h | « Repartie il y a 10 min après 5 h sans signal » (le trou va du dernier signal d'avant, réussite ou échec, à la réussite d'après ; sans signal d'avant dans les 20 : « après un retard ») |
   | remonte à une autre rupture, ou à un « Manquée » plus vieux | « À l'heure depuis 3 j » (depuis la première réussite après la rupture) |
   | ne rencontre aucune rupture dans les 20 rendues | « À l'heure depuis au moins 10 h » ; sans « au moins » si l'historique est plus court que 20 |
   | une seule exécution, réussie | « La dernière exécution a réussi » |

   « Dernière réussite : … » s'affiche **toujours** sous la phrase. Un ping
   sans code de sortie (le ping nu) part même si la commande d'avant a
   échoué : son exécution s'écrit « Passage signalé » et la ligne devient
   « Dernier passage signalé : … » ; ce n'est pas une réussite constatée. La
   frise dessine « Manquée » en trou hachuré. Au-delà des 20 exécutions, un
   « Manquée » ne se voit pas : c'est la limite que dit « au moins ».
8. **Le jeton se régénère** depuis la page de la tâche, section « URL de
   ping », après confirmation (`POST /api/jobs/{id}/actions/regenerate-token`,
   204). L'ancienne URL répond 404 aussitôt ; l'état, l'échéance et
   l'historique ne bougent pas ; c'est permis en pause. Le jeton neuf est
   chiffré avec son empreinte, en une seule écriture. Le journal note
   l'identifiant et le nom de la tâche, jamais le jeton. Le script qui
   appelait l'ancienne URL doit être mis à jour : l'interface le dit avant.

Le ping est écrit en une seule transaction : ping brut, exécution, état de la
tâche. La source notée est l'adresse résolue par `trusted_proxies` ; un
relais par l'agent, s'il vient un jour, y écrira `agent:<machine>` sans
changer le schéma.

Le jeton vient de l'URL, donc d'un anonyme : il est borné avant de coûter la
moindre mémoire. Au-delà de 256 octets (un vrai jeton en fait 29, la marge
laisse passer les jetons hérités en clair, dont le format n'a jamais été
garanti), le ping répond `404 unknown token` sans seau ni lecture de la
base, après avoir compté sur la source : un flot de faux jetons géants
s'arrête à la limite par adresse. Le seau par jeton est indexé par
l'empreinte du jeton, de taille fixe : ce qu'une requête fait retenir ne
dépend plus de sa taille. Le serveur HTTP borne aussi les en-têtes à 64 Kio
(`MaxHeaderBytes`, 1 Mio par défaut dans Go) : les plus gros en-têtes
légitimes, `Authorization`, `X-Forwarded-For` et la preuve signée de
l'agent, tiennent en quelques centaines d'octets ; l'interface ne pose aucun
cookie, et ceux qu'un SSO pose sur le domaine
parent pèsent quelques Kio. Au-delà, `431` avant même le routage.

## Comment une machine est mesurée

1. L'agent lit `/proc/stat`, `/proc/meminfo`, `/proc/loadavg`, `/proc/net/dev`
   et `/proc/mounts` toutes les 10 s, puis fait un `statfs` par volume. Le
   processeur et le réseau sont des deltas entre deux lectures : un
   pourcentage actif, un débit en octets par seconde hors boucle locale. La
   mémoire, le swap, la charge sur une minute, le nombre de cœurs et les
   volumes sont instantanés.
   **La mémoire utilisée** est `MemTotal − MemAvailable`, moins la part de
   l'ARC ZFS que ZFS rend à la demande (`size − c_min` dans
   `/proc/spl/kstat/zfs/arcstats`), comme `htop` : le noyau ne compte pas
   l'ARC dans `MemAvailable`, un Pi de sauvegarde en ZFS passerait sinon pour
   plein. Le champ `mem_used` porte cette valeur corrigée (les seuils
   d'alerte la lisent) ; la taille entière de l'ARC part dans `zfs_cache`,
   champ optionnel : sans ZFS (fichier absent), avec un fichier illisible ou
   sans ligne `size`, ou d'un agent ancien, il est absent et la mémoire se
   mesure comme avant. Le serveur le garde avec le brut seulement
   (`machine_samples.zfs_cache`, migration `038`, NULL si absent, 48 h) ; les
   moyennes par heure et par jour ne le portent pas. La fiche l'affiche à
   part dans la tuile mémoire (« 8 % utilisée, cache ZFS 9,2 Gio, … »), sans
   ligne de cache quand il est absent. Coût : le cache est retranché même s'il
   n'est pas tout rendable à l'instant (l'ARC ne se vide pas d'un coup), la
   valeur peut donc être un peu basse sous forte pression.
2. Un volume est un système de fichiers de disque monté : ext2 à ext4, xfs,
   btrfs, zfs, f2fs, jfs, vfat, exfat, ntfs, ntfs3, fuseblk. Le reste ne
   compte pas : les pseudo-systèmes du noyau et les tmpfs, l'overlay des
   conteneurs, les images en boucle (`/dev/loop…`, dont les snaps), les
   montages réseau (nfs, cifs), et tout ce qui est monté sous `/boot`,
   `/snap`, `/var/lib/docker` et `/var/lib/containers`. Un même
   périphérique monté plusieurs fois, `/` et `/home` sur un btrfs par
   exemple, fait un seul volume, nommé par son point de montage le plus
   court. Un volume qui ne se mesure pas est laissé de côté, jamais montré à
   zéro ; un volume dont le point de montage ou le périphérique porte un
   caractère de contrôle (`\012`, un saut de ligne) aussi, le serveur
   refuserait sinon toute la lecture. `disk_used` et `disk_total` font la somme des volumes.
3. Les lectures attendent dans un tampon en mémoire d'une heure au plus. Le
   signal de toutes les 30 s les emporte dans son corps, par lots de 120 ; un
   rattrapage après une coupure enchaîne les signaux jusqu'à vider le tampon
   (quatre au plus : 360 lectures gardées, trois lots pleins et un dernier).
   Un redémarrage de l'agent perd le tampon : pas de spool sur disque. Le
   serveur borne le débit des signaux de chaque machine (« Limitation de
   débit sur `/agent/signal` ») ; sur un `429`, l'agent garde son flux et son
   tampon, et réessaie au signal suivant.
4. La machine Kagu est mesurée par son agent, comme les autres :
   `kagu serve` ne mesure rien.
5. Kagu refuse en bloc un lot dont une lecture est hors de mesure
   (pourcentage hors de 0 à 100, nombre négatif, date à plus de cinq minutes
   dans le futur ou plus vieille que le brut gardé, volume sans point de
   montage absolu ou compté deux fois, point de montage ou périphérique qui
   porte un caractère de contrôle ou de l'UTF-8 invalide, plus de 32
   volumes) ; le signal de
   vie compte quand même. Une lecture déjà en base, rejouée, est ignorée,
   ses volumes avec. Chaque section du signal (lectures, services, sondes,
   images) s'écrit seule : une section refusée n'emporte pas les autres.
   Le serveur journalise le refus et répond `200` avec
   `{"rejected":{"<section>":"<clé>"}}` ; l'agent jette la section refusée
   et ne rejoue pas ce qui a été accepté. Seul un corps illisible vaut un
   `400` global. Un agent plus vieux, qui ne pose pas l'en-tête
   `Kagu-Signal-Sections`, reçoit toujours le `400` de la première
   section refusée, les autres étant écrites ; face à un serveur plus
   vieux, l'agent remet dans son tampon les sections qui suivaient la
   refusée.
6. Toutes les 5 min, le rollup rejoue tous les seaux horaires que le brut
   couvre encore, puis les seaux journaliers, en une instruction SQL par seau
   qui réécrit le seau s'il existe. Pas de curseur : un redémarrage ou un
   rattrapage se corrige seul. Le journalier est pondéré par le nombre
   d'échantillons de chaque heure.
7. La purge, au départ puis une fois par jour, efface chaque étage au-delà de
   sa rétention. Chaque fenêtre lit une table gardée strictement plus
   longtemps qu'elle : une purge ne tronque jamais une lecture en cours.

| Fenêtre | Table lue | Pas des points |
| --- | --- | --- |
| 1 h | brut | 10 s |
| 24 h | brut, groupé | 5 min |
| 7 j, 30 j | horaire | 1 h |
| 90 j | journalier | 1 jour, en UTC |

La valeur courante est le dernier échantillon en base. Passé 90 s sans
échantillon, la machine est « indisponible » : l'API dit `available: false`
et le front affiche un tiret et l'âge de la dernière mesure, jamais un zéro.
L'API rend des faits : octets, octets par seconde, pourcentage processeur ;
les pourcentages de mémoire et de disque et les unités lisibles se
calculent dans le navigateur.

## Comment les conteneurs sont suivis

Un conteneur est ce que Docker montre d'une machine : Kagu en garde une
fiche, l'observé. Le mot « service » est celui de l'annuaire, ce que
l'opérateur déclare (section suivante). La fiche porte un genre pour qu'une
application native en soit une aussi plus tard. Le projet Compose est un
groupe, pas une entité : `nextcloud` et `nextcloud-db` sont deux conteneurs
du groupe `nextcloud`, comme sur la planche « Machine ».

**Vocabulaire (annuaire 3b).** Les tables
`containers`, `container_events`, `container_samples` et `container_networks`,
les colonnes `container_id`, le paquet `internal/fact/container`, les routes
`/api/containers…` et `/api/machines/{id}/containers`, le sujet direct
`containers` et la clé `containers` de `/api/counts` portaient « service »
avant. Ce qui reste sous l'ancien mot l'est exprès : la section `services` du
signal et les codes `service.logs_*` que les agents installés envoient (clés
figées), et les types d'alerte `service_*` (des noms que lisent les canaux et
leurs récepteurs). Le genre d'objet d'une alerte de conteneur est
`container`.

**Observé ou inconnu.** Une fiche dit le dernier état que l'agent a rapporté ;
rien ne dit qu'il est encore vrai si la machine s'est tue. Le serveur calcule
donc, à la lecture et à un seul endroit (`machine.Observed`), si la machine
est **observée** : son agent est actif et son **dernier signal** (envoyé toutes
les 30 s) date de `machine.LostAfter` (2 min) au plus. C'est le signal qui
juge, pas le flux ouvert : une VM coupée à chaud garde son flux ouvert jusqu'au
délai de la connexion, ses signaux cessent tout de suite. Rien n'est écrit en
base. Chaque conteneur, chaque écart de service déclaré (`/api/directory/gaps`)
et la topologie rendent `observed` ; un conteneur rend aussi
`machine_last_seen_at`, le dernier signal de sa machine.

| Où | Machine non observée |
| --- | --- |
| Pastille | « Inconnu », neutre ; dessous « Dernier état : Actif, il y a 5 h » ; « actif depuis » disparaît |
| Filtres | « Actifs » et « Arrêtés » ne le gardent pas, « Tous » oui |
| Compteurs | compté au total, **jamais « à traiter »**, à part dans `unknown` (`/api/counts`) : la tuile de la vue d'ensemble dit « N d'état inconnu », jamais « Tous actifs » (le SQL joint l'agent actif et son dernier signal ; un test de parité tient le SQL et `machine.Observed`) ; l'alerte « machine perdue » porte l'information |
| Graphe | nœud neutre, même avec un constat d'exposition |
| Annuaire | l'écart d'un service de cette machine se lit « Inconnu » |
| Alertes | aucune alerte neuve ; celles déjà ouvertes restent telles quelles |

Une machine sans agent actif (jamais enrôlée, révoquée) est non observée ; elle
n'est jamais « perdue ». Pas encore « Inconnu » : **Docker muet sur une machine
en ligne** (voir « Ce qui manque encore »). La pastille « En ligne » de la
machine suit toujours le flux, pas cette règle.

1. L'agent sonde la socket Docker au départ puis toutes les 60 s tant
   qu'elle ne répond pas, en lecture seule, API Engine épinglée à `1.41`
   (Docker 20.10, celui de Debian 12) ; un démon plus vieux est refusé. Il
   dit à Kagu si Docker est présent, sinon pourquoi : pas de socket,
   pas le droit, démon muet, trop vieux. Ce n'est pas une erreur : la
   machine n'a aucun conteneur, et l'interface l'écrit.
2. Docker répond : l'agent liste et inspecte chaque conteneur (un
   `docker compose run` est laissé de côté), envoie l'inventaire complet,
   puis le redonne toutes les 5 min. Une fiche que l'inventaire ne nomme
   plus est archivée. Un conteneur qui réapparaît avec le même id
   retrouve sa fiche.
3. Entre deux inventaires, l'agent suit le flux d'événements de Docker et
   traduit `create`, `start`, `die`, `pause`, `unpause`, `destroy`,
   `health_status`, `rename` ; `kill` et `stop` ne changent rien par
   eux-mêmes, le `die` qui suit porte l'état et le code de sortie. Ils
   disent seulement qu'un arrêt est **demandé** : `docker stop`, `restart`
   et `compose down` envoient d'abord le signal d'arrêt (un `kill` dont le
   signal n'est pas 9), puis SIGKILL au bout du délai, et Docker émet
   `stop` ; `docker kill` n'envoie que SIGKILL. Un `die` en 137 sans
   demande d'arrêt dans le délai d'arrêt du conteneur plus une minute
   (10 s par défaut), sans manque de mémoire, et sur un conteneur qui
   n'est pas en train d'être retiré (`rm -f`, `compose down`), est
   marqué **tué** (`killed`). Un `die` précédé d'une demande d'arrêt dans
   cette même fenêtre (délai borné à 10 min, plus une minute) est marqué
   **arrêt demandé** (`stop_requested`), **quel que soit son code** : un
   service qui dépasse son propre délai d'arrêt sort en 1 après le signal,
   ce n'est pas un plantage. L'historique du conteneur garde le code et le
   dit : « arrêt demandé, sortie en code N : arrêt trop lent ». Le manque
   de mémoire passe avant. Docker émet `kill` (15), `die`, puis `stop` et
   `start` pour un `restart` : la demande est le `kill` ou, à défaut, le
   `stop`. Un agent plus vieux ne rapporte pas `stop_requested` : le code
   décide seul. Un `start` efface la demande en attente.
   Chaque événement repart avec le conteneur réinspecté. Sur un `die` à
   code hors 0, 137 ou 143, tué faute de mémoire ou tué, l'agent capture les 50
   dernières lignes du journal. Une coupure du flux repart de l'horodatage
   du dernier événement reçu ; un événement sans horodatage ne déplace
   jamais ce point de reprise, et une fin de flux ne le remet jamais à zéro
   (le démon rejouerait alors tout son tampon). Une ligne d'événement de
   plus de 256 Kio (les labels d'une image, que son auteur écrit) est
   **sautée**, jamais fatale : une ligne `WARN` sans son contenu, et le flux
   continue ; le démon la rejouerait sinon en tête de chaque reconnexion. Côté
   serveur, un événement plus vieux que l'état que la réinspection a lu
   (le conteneur a démarré depuis) est de l'histoire : il ne remet pas la
   fiche dans l'état qu'elle a quitté et sa transition est marquée
   rejouée. Cela vaut pour un événement déjà marqué rejoué par l'agent, ou
   de plus de six minutes (l'écart d'horloge toléré d'un agent, cinq
   minutes, plus une) ; un `die` tout frais qu'une relance a devancé
   garde son état, pour que la boucle de plantages d'un conteneur
   `restart: always` reste visible.
4. Toutes les 30 s, l'agent mesure chaque conteneur qui tourne en un appel
   (`stats?one-shot`) : le processeur est un delta entre deux mesures, en
   pourcentage d'un cœur (200 % = deux cœurs), la mémoire est l'usage moins
   le cache de fichiers, comme `docker stats`. Un compteur qui recule
   (conteneur relancé) vaut une première mesure : rien ce tour. La mesure a
   sa propre cadence, tant que le démon répond : un flux d'événements qui
   retombe sans cesse ne la prive pas. L'inventaire, lui, reste dans la
   boucle des événements, pour qu'un instantané plus vieux qu'un événement
   ne passe pas après lui.
5. Tout attend dans un tampon en mémoire et part dans le corps du signal,
   section `services` à côté des lectures (clé figée : les agents installés
   l'envoient sous ce nom). Après une reconnexion, ce qui
   attendait est marqué **rejoué** : le serveur l'écrit, mais la feature
   alertes n'y verra pas du neuf. Un agent plus vieux n'envoie pas de
   section : le serveur l'accepte.
6. Kagu refuse en bloc un rapport de forme absurde (plus de 256
   conteneurs, 512 événements ou 1 024 mesures, un Docker absent sans
   raison) ; le signal de vie compte quand même, et les autres sections du
   signal s'écrivent (« Comment une machine est mesurée », point 5). Un
   élément seul hors de mesure (un id qui n'est pas un id Docker, un état
   inconnu, une date dans le futur, un port hors bornes, un nom de
   conteneur qui porte un caractère de contrôle (un saut de ligne) ou de
   l'UTF-8 invalide, un rattachement
   réseau sans id : Docker n'en donne pas encore à un conteneur tout juste
   créé) est écarté, avec une ligne de journal qui le nomme et dit
   pourquoi ; le reste du rapport passe. Un conteneur écarté d'un
   inventaire complet est archivé comme absent, il revient au rapport
   suivant. Sinon il
   écrit tout en une transaction : fiches, transitions (une par changement
   d'état ou de santé, jamais par événement sans changement), mesures, état
   du Docker. L'instant d'une transition est celui de l'événement, **au plus
   tard l'heure du serveur** : la validation tolère cinq minutes d'avance aux
   horloges, la base ne les garde pas.
   Le volume que garde une machine est **plafonné**, quoi que son agent
   envoie ; la rétention borne la durée, ces plafonds le volume :

   | Plafond | Valeur | Au-delà |
   | --- | --- | --- |
   | Fiches vivantes (`MaxLiveContainersPerMachine`) | 512 : le double d'un inventaire complet (256) | L'événement qui décrirait une fiche neuve est écarté et la ligne de journal `container records refused` le dit ; l'inventaire suivant dit la vérité. Une fiche vivante déjà connue continue d'être suivie ; une archivée qu'un événement ranimerait compte comme une neuve |
   | Fiches archivées (`MaxArchivedPerMachine`) | 2 000 : un hôte qui redéploie une cinquantaine de services par jour en garde moins de 1 500 sur 30 jours | Les plus anciennes sont effacées à l'écriture, avant leurs 30 jours, avec leurs transitions et mesures |
   | Transitions (`MaxTransitionsPerMachine`) | 20 000, tous conteneurs confondus : plus de 200 par jour sur 90 jours | Les plus anciennes sont effacées à l'écriture. Au pire, avec des extraits pleins, environ 200 Mio par machine |
   | Mesures (`MinSampleSpacing`) | Une par conteneur toutes les 15 s au plus : l'agent mesure toutes les 30 s | Une mesure à moins de 15 s d'une autre du même conteneur n'est pas écrite. Au pire 11 520 mesures par conteneur vivant sur 48 h, là où la clé en laissait passer une par seconde |

   Les plafonds sont par machine, pas par conteneur : un plafond par
   conteneur ne borne rien tant que le nombre de conteneurs ne l'est pas. Le
   coût : une machine qui mentirait efface son propre historique le plus
   ancien ; celui des autres machines n'est jamais touché. Les durées de
   rétention ne changent pas. Les plafonds s'appliquent dans la transaction
   qui écrit le rapport (`internal/edge/store`).
   La machine Kagu passe par son agent, comme les autres.
7. Le serveur rend des faits : l'état Docker brut, le code de sortie, la
   santé, `oom_killed`, `killed` et `stop_requested`. Le navigateur en fait les pastilles :
   Actif, Démarre, Défaillant, Manque de mémoire, Tué, Redémarre, En pause,
   Arrêté ; un
   `exited` à 0, 137 ou 143, ou un arrêt demandé (`stop_requested`), est
   « Arrêté », tout autre code « Défaillant ».
   Un conteneur tué par le noyau faute de mémoire sort aussi en 137 :
   Docker le dit par `State.OOMKilled`, l'agent le remonte avec l'état
   (`oom_killed`, absent chez un agent plus vieux, lu comme faux), et la
   pastille est « Manque de mémoire », jamais « Arrêté ». Un conteneur
   tué sans arrêt demandé (point 3) est « Tué » ; un agent plus vieux ne
   le dit pas, et 137 reste « Arrêté ». Docker ne garde pas ce fait :
   l'inventaire le conserve tant que la fiche reste sur le même arrêt
   (même état, même fin). Le compteur de la barre
   latérale passe en rouge dès qu'un conteneur est défaillant ou redémarre.
8. Les journaux : l'opérateur ouvre une fiche, le serveur tire un
   identifiant de requête et pousse `logs` sur le flux de l'agent ; l'agent
   ouvre le journal (100 lignes par défaut, 500 au plus) et livre des lots
   toutes les secondes ou toutes les 64 lignes par `POST /agent/logs/{id}`,
   que le serveur relaie au navigateur en SSE. Une ligne de plus de 64 Kio
   est coupée, pas refusée, pour un conteneur sans TTY comme pour un
   conteneur TTY : le flux brut d'un TTY, comme un cadre multiplexé dont
   l'en-tête annonce une taille, est lu par morceaux, sans jamais garder
   plus que la borne, et le reste fait la ligne suivante. Un lot n'est
   accepté que
   de la machine à qui la requête a été poussée, et ne compte pas comme
   signe de vie : seul le signal en est un. L'onglet fermé, le
   serveur pousse `logs_stop`. Quatre suivis par machine ; seize lectures
   en tout, suivis, tirages uniques et `get_container_logs` confondus ;
   au-delà, refusé avec la clé du catalogue. Une file de commandes pleine
   est refusée aussi (`container.machine_busy`, 503). Le navigateur garde 1 200 lignes et
   retombe sur un tirage unique si le direct échoue avant la première
   ligne. Une machine hors ligne le dit, sans attendre.
   Le serveur ne fait pas confiance aux bornes de l'agent. Un lot de plus de
   64 lignes ou un nom de flux de plus de 16 octets est refusé en
   `413 batch_too_large` ; la requête reste ouverte, le lot suivant dans
   la limite passe. Une ligne de plus de 64 Kio (`MaxLogLineBytes`) est
   coupée à la réception, sur une limite de caractère, pas refusée : le
   lecteur de Docker des agents installés laisse passer un peu plus d'une
   ligne multiplexée et ne coupe pas celle d'un terminal, un refus
   arrêterait leur suivi. Un
   tirage unique ne garde que les `tail` dernières lignes (100 par défaut,
   500 au plus), quoi que l'agent envoie, et coupe la demande au-delà de
   4 Mio reçus (`MaxFetchLogBytes`) : il rend ce qu'il a gardé et dit à
   l'agent d'arrêter (`logs_stop`). Le coût : sur un agent qui déborde, la
   réponse est la fin de ce qui est arrivé d'abord, sans avertissement.
   **L'agent ne croit pas non plus la demande.** `logs` n'est pas signée :
   l'agent n'ouvre que le journal d'un conteneur qu'il a **lui-même rapporté**.
   Le veilleur garde l'ensemble des identifiants de son dernier inventaire
   complet, complété par les conteneurs qu'un événement lui a fait inspecter
   et amputé de ceux qui sont détruits ou introuvables. Un identifiant qui
   n'est pas 64 hexadécimaux minuscules, ou qui n'est pas dans l'ensemble,
   est refusé **avant tout appel à Docker** : un lot unique `service.logs_not_found`
   (clé figée, le front sait l'afficher). Sans cela, un serveur compromis
   lirait le journal de n'importe quel conteneur de la machine, même ceux que
   l'agent n'a jamais montrés. Le nombre de lignes est borné par la même règle
   que celle du serveur (`container.ClampLogTail` : 100 par défaut, 500 au
   plus) : un `tail` à zéro ou démesuré ne livre plus tout le journal. **Juste
   après le démarrage**, avant le premier inventaire, l'ensemble est vide :
   une demande attend l'inventaire, 10 s au plus, puis répond
   `service.logs_failed` si Docker ne l'a pas donné. Le journal de l'agent dit
   chaque ouverture (`INFO logs opened` : identifiant de requête, douze
   premiers caractères du conteneur, suivi ou non) et chaque refus
   (`WARN logs refused`, mêmes champs et la raison : `not_a_docker_id`,
   `not_inventoried`, `inventory_pending`, `busy`). Rien ne remonte au serveur
   (un champ de rapport de plus serait un changement de protocole).
9. La purge, au départ puis une fois par jour, efface les transitions de
   plus de 90 jours, les fiches archivées depuis plus de 30 jours (leurs
   transitions et mesures partent avec) et les mesures de plus de 48 h. Les
   plafonds du point 6 jouent à l'écriture, pas à la purge.

| Ce que l'agent lit | Où | Ce qu'il en garde |
| --- | --- | --- |
| `GET /_ping` | en-têtes `Api-Version`, `Server` | présent, version, version d'API |
| `GET /containers/json?all=1` | liste | id, labels Compose, état |
| `GET /containers/{id}/json` | inspect | nom, labels du produit, image et son empreinte, état, code de sortie, `OOMKilled`, délai d'arrêt (`Config.StopTimeout`), santé, redémarrages, ports publiés, dates |
| `GET /events?filters=container` | flux | action, id, instant, code de sortie, signal d'un `kill` (pour savoir si un arrêt était demandé) |
| `GET /containers/{id}/stats?one-shot` | mesure | compteurs processeur, mémoire, limite |
| `GET /containers/{id}/logs` | journal multiplexé | lignes horodatées, stdout et stderr |
| `GET /containers/{id}/json` (2ᵉ appel, **seulement avec `observe.env`**) | inspect, champ `Config.Env` | des **noms d'hôtes candidats**, jamais le nom d'une variable ni une valeur, et ensuite seulement les conteneurs de la machine qu'ils désignent (« Les liens de l'environnement ») |
| `/proc/net/tcp`, `/proc/net/tcp6` (**fichiers de l'hôte, pas de Docker**) | la table des connexions TCP de l'espace de noms réseau de l'agent, **sans droit élevé** | seulement : le **port** de l'hôte joint, et **qui** le joint (le nom du compte, l'adresse d'une machine du réseau local, ou « Internet »). Jamais l'inode, le processus, le port d'origine, une adresse publique ni un octet de la connexion (« Les connexions de l'hôte ») |
| `GET /images/{nom}/json` | inspect d'une image | `RepoDigests` : l'empreinte que la machine a tirée, pour les mises à jour |

Les labels de Compose sont lus : le projet, le service, le dossier et le
fichier du projet. Les labels du produit le sont aussi, et ceux-là seuls
parmi les autres : l'agent ne garde que les clés qui commencent par
`<préfixe>.` (le préfixe est celui de `brand.LabelPrefix`, dérivé de l'identifiant du produit),
sans le préfixe, et les borne. Le suffixe suit `^[a-z0-9][a-z0-9_.-]{0,62}$`, la valeur est
non vide et tient en 255 octets, 16 clés au plus ; `service` et `unit` passent avant la coupe.
Un label de Traefik, de Compose ou hérité de l'image ne quitte jamais la
machine. Le préfixe se reconnaît sans tenir compte de la casse, et une valeur
ne porte aucun caractère de contrôle. Un label de la marque hors bornes est
écarté sans perdre le conteneur ; si l'agent a écarté des labels de la marque
et qu'il ne reste pas la paire service et unité, il ajoute la clé réservée `invalid` (le
nombre de clés écartées), qu'une image ne peut pas écrire : le serveur sait
alors le conteneur étiqueté, mal, et ne le laisse pas retomber sur Compose ni
sur son nom. Le serveur refait la même garde à la réception : une carte hors
bornes, un `service` qui n'est pas `svc_` suivi de 16 hexadécimaux ou une
`unit` qui n'est pas un nom d'unité donnent le même constat (écart « labels of
container … » au journal). Ils voyagent dans le champ `labels` de
l'inventaire du signal ; un serveur plus ancien ignore ce champ, comme un
agent plus ancien ne l'envoie pas (le décodeur du signal est tolérant, un test le fige). Les ports publiés
s'affichent dans la colonne Domaine en attendant les domaines.

**Ce que la fiche ne porte plus : la politique de mise à jour.** Elle vivait
sur la fiche, donc sur l'identifiant Docker, et un conteneur recréé la
perdait. Elle vit sur l'unité de l'annuaire (section suivante) : la fiche la
lit par son unité, et une fiche qu'aucune unité ne rattache suit (`watch`).

## Comment l'annuaire se déclare

L'annuaire est ce que l'opérateur **dit** exister, par opposition aux conteneurs
que l'agent **voit** (section précédente). Déclarer ne lit rien sur les machines ;
le rapprochement des deux est dit dans la section suivante.

- **Un service déclaré** a son propre identifiant (`svc_` + 16 caractères
  hexadécimaux), jamais tiré de Docker : recréer un conteneur ne le change pas.
  Il porte un nom, un titre facultatif, une machine, une nature
  (`application` ou `infra`), une origine (`compose`, `container` ou `binary`),
  une adresse publique facultative et `declared_by` (`operator`, seule valeur :
  la découverte automatique en ajoutera une).
- **Le nom est unique dans son environnement, par machine** (R-C1-3) : index
  `declared_services_placed` (environnement, nom, machine) pour un service
  rangé, `declared_services_unplaced` (machine, nom) pour un non rangé ; qu'un
  non rangé ne porte pas le nom d'un rangé de sa machine, seul le code le voit
  (`isServiceNameTaken`). Trois `wordpress` sur vps-1 dans trois environnements
  entrent ; un quatrième dans l'un d'eux est refusé (`directory.name_taken`,
  409). Sont uniques par machine, eux, le service Compose (projet +
  nom de l'unité), le nom d'un conteneur et celui d'une unité systemd. Un
  projet Compose, lui, se partage : `edge` porte `traefik`, `authelia` et
  `crowdsec`, trois services (migration `028`). Un même nom peut vivre sur deux
  machines : la liste les regroupe (« Un service par service Compose »).
- **Son type** (`category` : `web`, `sso`, `database`, `security`,
  `monitoring`, `application`) dit ce que le service est. Vide en base, il se
  déduit de l'image de la première unité par la table des images (plus bas) ;
  l'opérateur le corrige en le posant. `application` ne vient que si l'image
  est inconnue. L'API rend `category` (la correction, vide si elle se déduit),
  `category_deduced` et `category_shown` (`ShownCategory`), la seule que
  l'écran affiche. Il est distinct de la nature (`application` ou `infra`),
  qui seule autorise à fournir `sso`, `proxy`…
  Coût : deux mots proches ; la nature décide d'un droit, le type d'un libellé.
- **La table des images** (`internal/kit/shape/image.go`, lue par le nom
  court : `traefik`, `authelia`, `postgres`, `crowdsec`…) est la seule
  réponse à « cette image est-elle une base ? ». Chaque image connue y porte
  sa catégorie et le moteur que la sauvegarde exporte (`DatabaseEngine`) :
  `postgres`, `postgresql`, `postgis`, `timescaledb`, `pgvector` → `postgres` ;
  `mariadb` ; `mysql` ; `mongo`, `mongodb` → `mongo`. `redis`, `valkey`,
  `memcached`, `influxdb`, `clickhouse-server`, `elasticsearch`, `opensearch`
  sont des bases sans export : leurs données partent avec les volumes. Un
  conteneur rend `image_is_database`, que son icône lit. Coût : une image
  absente de la table n'est ni catégorisée ni exportée.
- **Le nom court d'une image** se lit par `registry.Parse` seul
  (`Reference.ShortName`) : le dernier segment du dépôt, sans registre,
  `library/`, étiquette ni empreinte (`ghcr.io/lib/postgres:16.4` →
  `postgres`). La table des images, `DatabaseEngine` et l'API
  (`image_short_name` de chaque conteneur, que le sous-titre d'un nœud du
  réseau affiche) le lisent. Une image que `Parse` refuse (en majuscules,
  comme Docker) n'a ni nom court, ni catégorie, ni moteur : l'écran la
  montre telle quelle. Coût : une telle image n'a plus d'export de base ;
  Docker refuse déjà un tel nom de dépôt.
- **Ses unités** (une à 32) sont ce qui tourne : un service Compose, un
  conteneur ou un binaire. Le genre de l'unité se déduit de l'origine du
  service (`container` pour Compose comme pour un conteneur seul, `binary`
  pour un binaire). Une unité garde son identifiant (`unit_` + 16
  caractères) quand l'édition le renvoie ; une unité absente de la liste
  renvoyée est retirée, un identifiant inconnu, d'un autre service ou donné
  deux fois est refusé (`directory.unit_invalid`). Les noms d'unités, comme
  leurs noms de conteneur, peuvent s'échanger dans une même édition ; deux
  unités d'un même service ne déclarent pas le même conteneur ni la même
  unité systemd (`directory.unit_key_duplicate`).
- **Une version `latest`** est refusée ; l'image s'écrit sans étiquette ni
  empreinte, en référence lisible par le registre (minuscules : l'écart la lit
  avec le même analyseur, `directory.image_invalid` sinon) ; la version est facultative (sans elle, l'écart dira « version
  non vérifiable »). L'empreinte `sha256:` est facultative et ne s'attache
  qu'à une image, pas à un binaire.
- **Ce qu'il fournit** (`sso`, `proxy`, `tls`, `backup-target`) n'est admis que
  pour un outil d'infra ; une application n'en déclare aucun.
- **Un projet** (`prj_` + 16 caractères) naît avec son **environnement
  principal** (`env_` + 16 caractères), dans la même transaction : `production`
  (`directory.MainEnvironmentName`), ou le nom tapé dans « Environnement »
  (R-C1-1). `GET /api/directory/projects` rend ce nom
  (`main_environment_name`) : les formulaires de création le préremplissent
  sans l'écrire eux-mêmes. Un service est rangé dans **un
  seul** environnement (R-OBJ-2), sur sa machine, ou nulle part. L'écran et
  l'API rangent un service dans le principal du projet choisi ; l'API rend
  `environment_id` et `project_id` sur le service, `environments` (le
  principal d'abord) et `service_ids` sur le projet. Un service déployé
  (`isDeployedService` : `deploy.Deployed` ou le label, QA-24) ne se range
  nulle part (R-C1-2) : `directory.managed_unplaced`, 409. Retirer un projet
  retire ses environnements et laisse ses services observés non rangés ;
  refusé s'il a un service déployé (`project.has_managed_services`, 409), ou
  si l'un heurterait le nom d'un autre de sa machine (`directory.name_taken`).
  Le plan du retrait (`GET /api/directory/projects/{id}/delete-plan`,
  `projectDeletionPlan`) nomme les deux, `deployed_services` puis
  `name_clashes`, avant qu'on confirme ; le retrait relit ce plan dans sa
  transaction (`directory.RefuseProjectDeletion`) et le refus le porte. Les
  composants implicites d'une page publiée sont les services du principal.
- **Ranger** (« Ranger » sur la fiche d'un service, ou `service.move`) :
  `POST /api/directory/services/{id}/actions/move` avec `{"environment_id"}`
  (vide : nulle part) ou `{"project_name"}`, un projet créé avec son principal
  dans la même transaction (`MoveDeclaredService`). Les refus sont ceux d'une
  déclaration (`checkPlacement` : environnement, R-C1-2, R-C1-3), plus
  `directory.move_invalid` (422) pour un corps qui ne nomme rien ou nomme les
  deux. Rien ne part vers la machine (R-C1-4) ; le choix d'après la migration
  du service, s'il en a un, est retiré dans la même transaction. Audit
  `service.move` (environnement de départ et d'arrivée) quand l'environnement
  change.
- **Les noms courts** (R-C1-13, `internal/kit/shape/name.go`) : un projet
  `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`, 24 caractères au plus ; un service, la
  même forme, 21 ; un environnement `^[a-z0-9]{1,16}$`, sans tiret. Ils ne
  jugent que le nom saisi, à la création ou au renommage
  (`directory.CheckServiceName`, `CheckProjectName`, `CheckEnvironmentName`) :
  un nom d'avant (« _ », 63 caractères) reste tel quel tant qu'on ne le change
  pas (QA-25). Refus `directory.name_invalid`, `project.name_invalid`,
  `project.environment_name_invalid` (422), à l'API, au plan d'`apply` et sous
  le champ. Un nom proposé (accepter un conteneur) est raccourci
  (`shape.Shorten` : accents retirés, minuscules, chaque suite de signes
  devient un seul tiret, « Été » → `ete`) et suffixé dans la longueur
  (`shape.Suffixed`). L'écran propose la même forme (`shortenName`,
  `web/src/lib/names.ts`, le sujet d'un pare-feu) ; une seule table de cas,
  `internal/kit/shape/testdata/shorten.json`, tient les deux
  (`TestR_C1_13_ShortenProposesTheSameNameAsTheScreen`, `names.test.ts`).
  Un nom de machine est la même forme, 63 caractères (`shape.MachineName`).
- **Les formes de noms et d'empreintes ont une seule définition**
  (`internal/kit/shape/name.go`) : `UnitName` (le point reste admis, R-VIE-7),
  `FolderName` (sans point), `Slug` (l'adresse d'une page publique aussi,
  `api` réservé en plus), `PlainName` (conteneur ou volume Docker, colis d'un
  ordre), `Tag`, `Digest`, `Hex64`, `DataPath`, `SystemdUnit`, `Port`,
  `PrintableASCII`. L'annuaire, l'agent et les faits les appellent ; chacun
  refuse avec sa clé. La garde `TestOneDefinition_RegexpLiteralOnce` refuse un
  même littéral de `regexp.MustCompile` écrit deux fois hors tests, deux
  littéraux qui reconnaissent le même langage sur sa table de cas (toutes les
  chaînes de un à trois signes, puis des suites jusqu'à 300 : deux bornes
  différentes restent deux formes), et une boucle qui refait `[a-z0-9-]` à
  la main.
- **Une durée s'écrit d'une seule façon** (`shape.FormatDuration`) : une
  unité, la plus grande qui tombe juste (`2h`, `5m`, `90s`), zéro en `0s` ;
  `time.ParseDuration` la relit. Le manifeste (`interval`, `timeout`,
  `every`, `grace`) et `kagu agent grant` (le terme d'un droit déjà posé)
  l'écrivent ainsi.
- **La politique de mise à jour est sur l'unité** (`watch`, `hold`, `ignore` ;
  par défaut `watch`). `PUT /api/directory/units/{id}/update-policy` la règle ;
  un binaire n'a pas d'image à interroger et n'admet que `watch`
  (`directory.update_policy_invalid`, 422 ; 404 `directory.unit_not_found`).
  Éditer le service redit celle de chaque unité. Le détail est dans « Comment
  une image est comparée à son registre ».
- **Un service que des sondes ou des composants visent ne se supprime pas** :
  `DELETE` répond 409 `directory.service_linked`, avec le plan de la
  suppression (« Comment une suppression se décide »). La fiche du service
  donne la même liste (`links.probes` et `links.components`). Détachez la
  sonde ou le composant, puis supprimez.
- **Une machine qui porte un service déclaré ne se retire pas** (`restrict`) :
  l'API répond 409 `machine.has_declared_services`. La machine locale reste
  protégée comme avant (403). Cela vaut aussi pour les services que la montée
  de version a créés : pour retirer une machine, on retire dans l'ordre les
  sondes et les composants qui visent ses services, puis ses services, puis la
  machine (`restrict` à chaque étape, chacun avec son plan).
- **Les écritures** passent par `internal/domain/directory`, une transaction par
  opération dans `internal/edge/store/directory.go`. Chacune publie le sujet
  `directory` sur le bus.
- **L'API** : `GET/POST /api/directory/services`, `GET/PUT/DELETE
  /api/directory/services/{id}` (la liste accepte `?machine=` et `?project=`),
  `GET/POST /api/directory/projects`, `GET/PUT/DELETE
  /api/directory/projects/{id}`, et le plan de chaque suppression en `GET
  …/{id}/delete-plan`. Les refus sont des clés de catalogue
  (`directory.*`, `project.*`) en 422, 404 si l'objet n'existe pas ; un nom,
  un service Compose ou un conteneur déjà déclarés sur la machine
  (`directory.name_taken`, `compose_service_taken`, `match_key_taken`) sont un
  **409** : c'est un état, la même demande passerait ailleurs. `DELETE
  /api/directory/services/{id}?ignore=true` supprime le service puis ignore ce
  que ses conteneurs laissent (voir « Les propositions »).
  Un service qui a un dossier sur sa machine (géré ou libre) ne se supprime
  pas par là : **409** `directory.service_has_folder`, avec le plan (`folders`),
  déclaration et dossier intacts ; on le retire, puis on le purge (R-D1-8).
  Même refus pour `?ignore=true` et pour `apply --prune`.
- **L'interface** : la recherche à plat (`/services`) et la liste Projets
  (« Comment on se repère »), la fiche d'un service et l'assistant (déclaration et édition, « Les fenêtres
  d'une saisie »). **Il n'y a plus d'onglet Conteneurs** : la liste des
  services montre, par service, le nombre de ses conteneurs
  (`declared_service_id` de `GET /api/containers`, groupés par
  `lib/containers.ts`) et les déplie sous sa ligne ; un conteneur qu'aucun
  service ne porte est dans la section « Propositions ». `/services/conteneurs` mène à
  `/services` ; la fiche d'un conteneur (`/services/conteneurs/{id}`) reste.

**Un service par service Compose** (chantier L1, décisions 1 et 2 de
`etudes/services-modele.md`). Une ligne de la liste est un service Compose
(`traefik`, `authelia`, `crowdsec`), rangée sous son **projet Compose**, le
groupe d'exécution que la machine montre (`edge`), jamais déclaré lui-même.

| Sujet | Règle |
| --- | --- |
| Le même service sur plusieurs machines | Deux services déclarés, un par machine, **regroupés à l'écran** par le nom et les images des unités (`lib/serviceGroups.ts`). Une ligne qui dit « n machines » et le pire écart ; dépliée, une ligne par machine. Rien ne s'écrit : renommer un service, ou changer son image sur une machine, le sort du groupe |
| Les services existants | **Intacts** : la migration `028_service_per_compose_service.sql` lève l'index unique `(machine, projet Compose)` (il devient un index de lecture) et ajoute `category` (vide). Aucune fusion, aucune scission : un service `edge` de trois unités reste un service de trois unités ; son type se déduit de sa première unité (`traefik` : serveur web). Test : `TestMigration028_KeepsEdgeAndLiftsProjectIndex` |
| Le rattachement | Par (machine, projet, nom du service Compose = nom de l'unité), comme avant ; l'unicité qui l'assure est vérifiée à l'écriture (`directory.compose_service_taken`, 409) au lieu de l'index |
| Le déploiement | `GET …/deploy-plan` porte `shared_with` : les autres services déclarés de la machine qui ont le même projet Compose. Tant qu'il y en a, déployer, redéployer et passer de version sont refusés (`deploy.project_shared`, 422) : le `compose.yml` écrit ne décrirait que ce service et retirerait les autres. La fiche le dit à la place du bouton |
| Ce qui est lu sur la machine | **Rien de plus** : l'agent remonte déjà le projet et le service Compose (labels `com.docker.compose.*`). Aucun nouveau champ, aucun nouveau droit, aucune nouvelle classe de donnée |
| Ce qui est stocké en plus | `declared_services.category` (texte, vide par défaut) ; la clé `ignored_keys.kind = compose_service`. Aucun secret |

**La reprise de l'existant** (l'ancienne migration 024, qui repointait sur
l'annuaire les sondes, composants et politiques qui visaient un conteneur, et
créait pour eux des services « à vérifier ») a disparu avec le schéma unique :
une base neuve n'a rien à reprendre. `needs_review`, `declared_by = migration`,
la ligne `declared services to review` et l'action **Valider** ont été retirés
le 21 octobre 2026 (migration `003`).

Ce que devient chaque lien quand un conteneur est recréé (nouvel identifiant
Docker, même service) :

| Lien | Avant | Après |
| --- | --- | --- |
| Sonde | Restait sur l'ancienne fiche, archivée ; à la purge (30 jours), `service_id` passait à NULL : la sonde survivait, sans service | Garde son service déclaré |
| Membre d'un composant | Restait sur l'ancienne fiche : le composant la voyait « disparue » (panne), puis perdait le membre à la purge | Garde son service déclaré ; l'état se lit sur les conteneurs vivants de ses unités |
| Politique de mise à jour | Restait sur l'ancienne fiche ; la nouvelle repartait à « suivre » | Sur l'unité : le nouveau conteneur la suit |
| Alerte | Sur la fiche | Sur le conteneur, qui a son état ; elle porte le service déclaré de son unité (`service_id`) et se tait avec lui (voir « Comment une alerte naît ») |
| Silence | Sur la fiche | Sur le service déclaré, ou sur le conteneur s'il n'est pas déclaré (table `mutes`) |

Chaque écriture de l'annuaire demande ensuite à la machine concernée de
rapprocher ses conteneurs (section suivante).

## Comment la migration 061 range les services

Avant `061`, un service était dans 0 à N projets (`project_services`). La
migration (`migrations/061_environments.sql`, puis l'étape Go
`placeFormerMemberships` de `internal/edge/store/migration_environments.go`,
dans la même transaction) range chacun, sans rien demander pendant la mise à
jour. « Déployé » se lit comme le déploiement le lit (`deploy.Deployed` sur
`LastFolderRun`), ou par le label `containers.label_service` : les runs sont
purgés à 90 jours (QA-24, jusqu'au mode de D1).

| Pas | Cas | Ce qui se passe |
| --- | --- | --- |
| 1 | Chaque projet | Un principal `production` |
| 2 | Un service d'un projet | Rangé dans son principal |
| 3 | Aucun projet, déployé | Un projet à son nom, en forme courte (« _ » → « - », 24 caractères) ; nom pris : `-<machine>`, puis `-<8 car. de l'id>`, puis un numéro. Un projet qui ne s'appelle pas comme le service est écrit dans `placement_choices` (QA-25) |
| 4 | Aucun projet, jamais déployé | Non rangé, rien à choisir |
| 5 | Plusieurs projets | Une ligne `placement_choices` : « socle » pour l'infrastructure (nature `infra` ou une fourniture), sinon le plus petit projet, puis le premier par nom. Déployé : appliqué (`applied = 1`, « socle » créé au besoin) ; sinon non rangé jusqu'au choix. Nom pris sur la machine : `<nom>-2`, et `former_name` le dit |
| 6 | Page publiée sans composant saisi, qui perd un service au pas 5 | Ses composants implicites deviennent des composants saisis : mêmes noms, même ordre, nouveaux identifiants ; chacun porte `status_components.frozen_at`, l'instant de la migration (R-C1-14, voir « La page de statut ») |
| 7 | `project_services` | Copiée dans une table temporaire pour l'étape Go, puis retirée |

Avant de valider, l'étape vérifie que chaque ancienne appartenance est un
rangement ou un choix (R-C1-8) : sinon la migration échoue, rien n'est écrit,
et le retour arrière d'`upgrade` remet la base d'avant. La migration n'échoue
jamais pour un nom. Les noms existants ne changent pas, sauf le `-2`.

**La liste des choix** : `GET /api/directory/placement-choices` rend chaque
ligne de `placement_choices`, avec ses anciens projets, le projet proposé,
`applied`, `former_name` et `options` (le proposé d'abord, puis les anciens,
chacun avec son principal ; vide : le projet n'existe pas). Le bandeau de
Projets (« N services étaient dans plusieurs projets ») coche le proposé ;
« Valider » appelle `move` vers le projet coché (son principal, ou
`project_name` pour le créer), sans effet sur un service qui y est déjà, et la
ligne part ; « Tout valider » le fait pour chacun ; le bandeau disparaît avec
la liste vide. Un `PUT` de la déclaration ne retire pas la ligne : seul
`move` fait le choix.

## Comment on se repère : deux portes et R-OBJ-10

Un service se trouve par sa porte, **Projets** (le quoi) ou **Machines** (le
où), ou par la recherche (T05-16).

| Pièce | Ce qu'elle fait | Où |
| --- | --- | --- |
| Liste Projets | `GET /api/projects` : les projets dans l'ordre de l'écran, `base` pour ceux qui se rangent en dernier sous « Socle » (« socle » lui-même, ou un projet dont chaque service a la nature `infra`), et `unfiled`, le nombre de services non rangés : les déclarés sans environnement **et** les propositions (une pile vue sur une machine, non déclarée, ni ignorée ni toute en labels : `Directory.Proposals`), pour que le chemin 3 tienne en deux gestes depuis la tuile (décision de Lucas, E05-06). Le libellé de la tuile dit ce mélange. Coût : chaque lecture de la liste relit les conteneurs vivants, et une panne de cette lecture fait échouer la liste (jamais « aucune proposition »). `/api/counts` ne lit pas les propositions : le compteur Projets ne dépend pas d'elles et ne tombe pas avec les conteneurs (HC-COUNTS). **« socle » n'y est pas tant qu'il ne contient que le proxy** (chaque service fournit `proxy`, par `ServiceDefinition.ProvidesTheProxy`, la définition de la garde des jetons) : le proxy se voit sur la fiche de la machine. Le serveur juge, l'écran ne déduit rien de `provides`. `GET /api/directory/projects` garde tous les projets, pour les formulaires | `directory.ListShown`, `api_directory.go` |
| Un environnement | `GET /api/environments/{id}` : l'environnement et son projet ; 404 s'il n'existe pas | `directory.EnvironmentOf` |
| Recherche à plat | `GET /api/directory/services` filtre par `machine`, `project`, `environment` et `unplaced=1` (les non rangés). L'écran `/services` garde ces filtres dans l'adresse (`q`, `projet`, `environnement`, `machine`, `non-range`) et filtre le nom. Le filtre « non géré » attend le mode de D1 (T06-04) | `store.ListDeclaredServices`, `pages/Services.tsx` |
| Recherche de la barre | `Ctrl K`, ou « Chercher » dans la barre du haut d'un téléphone. Un nom tapé trouve services, projets, machines (cinq par sorte) ; chaque service dit où il est (`ghost — blog`, l'environnement en plus quand le projet en a plusieurs, la machine à partir de la deuxième). Entrée ouvre la recherche à plat. Rien ne se lit tant que rien n'est tapé | `lib/search.ts`, `SearchBox` |
| Les replis (R-OBJ-10, R-C1-10) | Un seul environnement : ni sélecteur, ni mot « production ». Une seule machine (compte de `GET /api/counts`) : ni puce « sur vps-1 », ni question de machine, ni pied de tuile. Un projet d'un seul service et d'un seul environnement n'a pas de page : sa tuile ouvre le service, ses gestes (modifier, page de statut, retirer) passent au menu de la fiche, sous « Projet <nom> ». Un projet vide garde sa page. Les listes Projets et Machines restent toujours, avec « Ajouter ». Exception : les formulaires de création gardent « Projet » et « Environnement », préremplis | `web/src/lib/hierarchy.ts`, seul lieu |
| Le fil d'un service | `Projets › <projet> › <environnement> › <service>`, le même d'où qu'on vienne ; la machine n'en est jamais un segment. Le projet se tait s'il n'a que ce service et en porte le nom, et n'est un lien que s'il a sa page ; l'environnement ne paraît qu'avec un second ; un non rangé passe par « Non rangés » | `serviceCrumbs`, `Breadcrumb` |

Adresses : `/projets` (la liste ; « Nouveau projet » à `/projets/nouveau`,
« Modifier le projet » à `/projets/{id}/modifier`), `/projets/{id}` (la page,
ou le service seul ; `?environnement=` choisit l'environnement). Les
anciennes adresses `/services/projets…` y mènent. La tuile « N services non
rangés » ouvre `/services?non-range=1`. Rien de neuf n'est stocké : ce sont
des lectures.

## Comment un service neuf se déclare par une image

`/services/nouveau` : quatre champs, puis « Déployer ».

| Champ | Valeur de départ | Qui la décide |
| --- | --- | --- |
| Image | vide ; l'exemple `ghcr.io/moi/app:1.4` | l'écran annonce `latest` et l'absence de version (`directory.version_latest`, `directory.version_invalid`) ; le serveur garde ses refus |
| Port | vide : celui où l'application écoute | l'opérateur |
| Projet | le nom du service (`app`) | l'écran ; créé par le serveur s'il n'existe pas |
| Environnement | le principal du projet, sinon `main_environment_name` (« production ») | le serveur ; créé s'il n'existe pas |

La machine ne se demande que s'il y en a plusieurs (R-OBJ-10). Sous « Plus de
réglages » : le nom, le dossier de données, les variables (une `NOM=valeur` par
ligne → `env`), le contrôle de santé (une commande et ses arguments → `health`,
durées de Compose : 30 s, 10 s, 3 essais, 0 s de démarrage), la mémoire (en Mio
→ `memory_limit_mb`), la commande (→ `command`), et le lien vers les
conteneurs déjà présents. L'écran coupe le texte en listes ; le serveur juge
(`directory.env_invalid`, `health_invalid`, `memory_limit_invalid`,
`command_invalid`).

**Écart** : l'écran n'a pas d'entrée pour les fichiers déclarés (D4), l'API en a une
(`files`, `conf_dir`) ; l'onglet vient avec T06-34, et la fiche, qui n'envoie pas
`files`, n'efface rien. Un jeu de variables propre au service (onglet
Variables, D3) non plus : « Variables » écrit ici les `env` de l'unité.

**Déployer** : la déclaration d'abord, puis le déploiement. Si le déploiement
échoue, l'écran ouvre la fiche du service avec le refus au-dessus de la carte
« Déployer » : le service existe, un second clic sur l'écran se heurterait à son
nom.

**Le projet et l'environnement absents** : un projet qui existe sans
l'environnement nommé le reçoit du serveur ; un projet inconnu est créé avec
son principal. `POST /api/directory/services` accepte `new_environment`
(`project_id`, `name`) ou `new_project` (`name`, `environment`), exclusifs entre
eux et avec `environment_id` ; ce sont des champs de l'écran, hors du corps de
`service.declare` (un jeton qui les envoie reçoit 400).
`CreateServiceInNewProject` fait de même pour le projet
(`InsertDeclaredServiceInNewProject`) ;
`CreateServiceInNewEnvironment` écrit l'environnement et le service dans une
seule transaction (`InsertDeclaredServiceInNewEnvironment`) : un service
refusé ne laisse ni projet ni environnement. Le nouvel environnement n'est pas le
principal.

**Le port publié** : `GET /api/directory/proposed-port?machine=` rend
`{host_port, via_proxy}`. `ProposedHostPortOn` (`internal/domain/directory`)
prend le premier port TCP libre à partir de 8081, jamais 8080 (R-D1-11).
« Pris » = déclaré par un service de la machine, ou publié par un conteneur
relevé, déclaré ou non, y compris lié à `127.0.0.1` ; un port du conteneur seul
(`80`) n'est pas publié. Sans proxy sur la machine (un service qui fournit
`proxy`), l'écran dit « Joignable sur le port N » (`service.port_only`) ; avec un
proxy, il se tait.

| Coût | Effet |
| --- | --- |
| Un port tenu hors Docker ne se voit pas avant T07-01 (QA-34) | il peut être proposé : `up` échoue et le journal le dit |
| Deux services déclarés en même temps peuvent recevoir le même port | le second échoue à `up` |
| « Déployer » déclare puis déploie : deux appels | une déclaration réussie dont le déploiement échoue reste déclarée ; la fiche s'ouvre avec le refus |

## Comment les variables d'un service se lisent

Le serveur sait **quelles** variables secrètes un service attend et lesquelles
l'agent a vues dans son `.env` ; il n'en connaît **jamais la valeur** (D3,
R-D3-1, R-SEC-1). Les réglages visibles restent dans `env` d'une unité.

| Pièce | Ce qu'elle fait | Où |
| --- | --- | --- |
| La table | `service_variables` (migration `085`) : `service_id` (`CASCADE`), `name`, `declared`, `required`, `birth` (`typed` ou `generated`), `generator` (`password`, `hex`, `base64url`, vide pour une saisie), `length` (16-128 pour une tirée, 0 sinon), `aliases` (JSON, 4 au plus), `source` (`operator` ou `model`), `help` (une ligne, 200 caractères), `present` et `seen_at` (nuls tant que l'agent n'a rien dit). Aucune colonne qui puisse garder une valeur : `TestR_D3_1_NoColumnCanHoldAValue` relit le schéma. Le `CHECK` du nom redit en `GLOB` le motif des clés d'env, pour une écriture qui contournerait l'annuaire | `migrations/085_service_variables.sql` |
| La déclaration | `ServiceDefinition.Variables` (corps `variables` de `POST`/`PUT /api/directory/services`, fichier d'`apply`, instantané d'une version). Le nom suit le motif d'`env`, une seule définition (`agentwire.IsComposeEnvKey`) ; 64 par service ; un alias n'est pas le nom d'une autre variable (`directory.variables_invalid`). Un même nom dans `env` d'une unité et parmi les variables ou leurs alias est refusé (`directory.variable_name_clash`, R-D3-6). Un champ `value` refuse le corps entier (400, champ inconnu). Déclarer ou retirer une variable est sûr pour `Classify` (champ `variables`, niveau 1 par jeton, R-D3-11) | `directory.validateVariables`, `Classify` |
| Le relevé | Au rapport d'un `docker.deploy` ou `docker.update` qui porte sa section `deploy`, dans la transaction d'`ApplyRunResult` : chaque déclarée devient posée ou non (`present`, `seen_at`) ; un nom vu et non déclaré entre avec `declared = 0` ; un nom non déclaré qui n'est plus vu s'efface. Un alias vu n'entre pas. Les déclarées passent avant, puis les vues par nom, 64 lignes au plus. Sans section (agent d'avant), rien ne bouge. Une variable retirée de la déclaration mais encore vue reste, non déclarée : sa valeur est toujours dans le `.env` | `directory.RowsAfterReport`, `RowsAfterDeclaration` |
| L'état | `set` (posée), `missing` (manquante), `generated_at_deploy` (tirée, naîtra au déploiement), `undeclared` (vue sur la machine, non déclarée). Une seule fonction le dit ; la route, la liste « à traiter » et l'écran la lisent | `directory.ServiceVariable.State` |
| La route | `GET /api/directory/services/{id}/variables` → `{"variables": [{name, state, required, birth}]}`, les déclarées puis les vues. Niveau 0, ouverte aux jetons (`apiTokenRoutes`) : un agent IA lit les noms et leur état, ni valeur ni longueur. La lecture d'un service (`variables` déclarées) porte `length` d'une tirée, réglage que l'édition renvoie | `api_variables.go` |

**Coût.** Une variable saisie n'est « posée » qu'après un déploiement : le
serveur ne voit jamais le `.env`, il ne sait que ce que l'agent a lu au dernier
rapport. Un `.env` changé à la main entre deux déploiements ne se voit pas
avant le suivant. Après un retour automatique, le relevé est celui du `.env`
déployé, pas de `.env.previous` remis par l'agent.

## Comment la fiche d'un service se lit

La fiche d'un service (`/services/annuaire/{id}`, maquette 06 §4.6, FIX-E0511)
est une lecture : rien de neuf n'est stocké, rien ne s'écrit en l'ouvrant.
Sous l'en-tête, une **bande de faits** de quatre cases, puis des **onglets**.

| Pièce | D'où elle vient | Où |
| --- | --- | --- |
| Adresse | La première **Adresse** du service (`addresses[0]` : l'hôte, puis le chemin s'il n'est pas `/`) ; sans Adresse, la `public_url` d'un service pas encore migré, réduite à son hôte (`addressHost`) ; « – » sans rien | `addressFactOf` |
| Version | Les versions non vides des conteneurs déclarés, sans doublon : une seule se lit, plusieurs se comptent (« 2 versions ») | `distinctVersions` |
| Mémoire | La somme de `current.mem_used` des conteneurs du service que le serveur dit mesurés ; « – » quand aucun ne l'est | `memoryOf`, `GET /api/containers` |
| Sauvegarde | La source `service` de l'aperçu `GET /api/backups/overview` portant cet identifiant, et son état tel que le serveur le juge (`sourceStatus`) ; sans source : « Pas sauvegardé » | `backupSourceOf`, `backupWord` |
| Onglet Vue | Les tuiles à gauche (alertes, conteneurs déclarés, écart, liens, déploiement), les faits du service à droite (280 px) ; sur un téléphone, les faits passent après | `ServiceOverview` |
| Onglet Journaux | Il ne se montre que si le service a un conteneur (G-19). Un choix de conteneur quand il y en a plusieurs, puis le même flux que la fiche du conteneur (`/api/containers/{id}/logs/stream`, quatre suivis au plus par agent, quinze minutes chacun) ; machine hors ligne, la carte le dit au lieu d'ouvrir un flux. Il a son adresse, `/services/annuaire/{id}/journaux` | `serviceTabsOf`, `LogsCard` |
| Onglet Adresses | Il se montre dès que le service a au moins une Adresse (G-19), après Journaux ; avant, la fiche n'a pas cet onglet. Chaque Adresse avec son verdict en trois lignes et ses phrases (« Comment l'adresse d'un service se vérifie »), et « Vérifier ». Il a son adresse, `/services/annuaire/{id}/adresses` ; la ligne « à traiter » d'une adresse en défaut y mène | `serviceTabsOf`, `AddressesTab`, `AddressVerdict` |
| Onglet Variables | Il se montre dès qu'une variable existe, déclarée ou vue sur la machine (G-19), après Adresses. En lecture : chaque nom et son état, traduit de `variables.<état>` (« posée », « manquante », « naîtra au déploiement », « vue sur la machine, non déclarée ») ; jamais une valeur. Il a son adresse, `/services/annuaire/{id}/variables` ; la ligne « à traiter » `variable_missing` y mène. Une lecture de plus par ouverture de la fiche (`…/variables`) pour savoir si l'onglet existe | `serviceTabsOf`, `VariablesTab`, `useServiceVariables` |

Les onglets de la maquette qui attendent leur étape (Sauvegarde,
Fichiers, Terminal) ne se montrent pas : un onglet sans
contenu n'existe pas (G-19).

**Coût.** La fiche lit la liste de **tous** les conteneurs et l'aperçu des
sauvegardes, puis filtre dans le navigateur : deux lectures de plus par
ouverture, pour ne pas ajouter de route. Avec beaucoup de conteneurs, une
lecture par service serait plus légère ; ce serait une route de plus à tenir.

## Comment un conteneur se rattache à l'annuaire

Le serveur rapproche ce que l'opérateur a déclaré de ce que l'agent voit. Le
résultat se garde sur la fiche du conteneur (`containers.unit_id`,
`containers.match_level`) ; l'écart, lui, ne se stocke jamais.

**Trois niveaux**, du plus fort au plus faible :

| Niveau | Clé | Pour | Force |
| --- | --- | --- | --- |
| `label` | machine de l'agent + `<préfixe>.service` = identifiant du service déclaré + `<préfixe>.unit` = nom d'une unité conteneur de ce service | tout service déclaré, de toute origine, par son unité conteneur | la plus forte : survit à un renommage du service, du projet Compose ou du conteneur |
| `compose` | machine + projet Compose du conteneur = `compose_project` du service + service Compose du conteneur = nom de l'unité | un service d'origine Compose | forte, tant que le projet garde son nom |
| `name` | machine + nom du conteneur = `container_name` d'une unité | un service d'origine « conteneur seul » | **faible**, signalée « rattachement faible » : un renommage le perd |

Les deux derniers niveaux sont choisis par l'origine du service déclaré, donc
disjoints. Un conteneur qui répond à deux niveaux est rattaché par le plus fort ;
l'unité « conteneur seul » qui portait son nom paraît alors absente.
Une unité binaire ne rapproche aucun conteneur : elle se rapproche du **relevé
systemd** de sa machine, par le nom de l'unité (« Comment les unités systemd se
relèvent »). Plusieurs conteneurs d'une même unité sont admis (répliques) et se
montrent tous.

**La priorité du label est sans repli.** Un conteneur qui porte au moins un
label du produit ne cherche que par label : si l'identifiant ne désigne aucune
unité conteneur d'un service déclaré **sur la machine de l'agent**, il reste
non déclaré. Il ne retombe ni sur son projet Compose ni sur son nom, car un
label faux qui se replierait en silence cacherait l'erreur à l'opérateur.
La clé de l'index est structurée (machine, service, unité), jamais une
concaténation : la valeur d'un label est libre, elle ne peut pas en imiter une autre. Le
label se lit à la machine de l'agent, et le service déclaré à sa propre
machine : un label vers un service d'une autre machine est donc orphelin.

**Un label orphelin** est un conteneur non déclaré, avec le motif que la fiche
et la section « Propositions » montrent (`label_problem`), dans l'ordre où il est vérifié :

| Motif | Quand |
| --- | --- |
| `invalid` | des labels de la marque sont là mais mal formés (clé en majuscules, valeur de plus de 255 octets, caractère de contrôle, identifiant ou nom illisible) et aucun n'est lisible |
| `incomplete` | `service` ou `unit` manque |
| `service_unknown` | aucun service déclaré de cette machine n'a cet identifiant (la fiche dit « sur la machine X » si le service existe ailleurs) |
| `unit_unknown` | le service existe, il n'a pas d'unité de ce nom |
| `unit_binary` | l'unité de ce nom est un binaire, qu'aucun conteneur ne rejoint |

Un groupe de conteneurs non déclarés qui n'est fait que d'orphelins n'est pas
adoptable (`adoptable: false`) : l'unité qu'on leur créerait ne les
rattacherait pas, le label continuerait de gagner. `GET /api/directory/proposal` répond
alors 409 `directory.container_labelled`, et la proposition d'un groupe mixte
part du premier conteneur sans label. L'opérateur corrige le label (ou
l'annuaire), puis le rapport suivant ou le rapprochement suivant rattache.

**Ce qu'un label ne peut pas faire.** Il ne crée rien dans l'annuaire, il ne
modifie rien dans l'annuaire, il ne rattache pas à un service d'une autre machine, il ne
rattache pas à une unité binaire, il ne se replie sur rien. Tout ce qu'il peut faire est de choisir,
parmi les unités déjà déclarées sur la machine de l'agent, celle d'un conteneur. Le
conteneur qui l'écrit est du côté de la machine, donc sous la main de qui la contrôle ; le
choix reste borné à ce que l'opérateur a déclaré. `TestLabels_NeverWriteTheDirectory`
(vrai store) le garde. Les labels que l'image elle-même porte (`LABEL` du
Dockerfile) sont lus comme les autres : une image qui écrirait
`<préfixe>.service` rattacherait ou serait orpheline, jamais plus.

**Passage de Compose à label.** Un agent plus ancien ne transmet pas les labels : tant qu'il n'est pas
mis à jour, un conteneur étiqueté reste rattaché par Compose ou par son nom. Dès que l'agent est mis à jour
(serveur d'abord), le niveau passe à `label` au rapport suivant ; si le label est faux, le conteneur devient
orphelin au même moment, sans repli.

- **Quand.** À chaque rapport de l'agent (les fiches que le rapport touche sont
  rapprochées dans la même écriture ; si le rapprochement échoue, le rapport
  passe quand même avec le rattachement que les fiches avaient), après chaque écriture de l'annuaire
  (création, édition et suppression d'un service, pour la machine concernée,
  ou les deux machines si le service en change) et une fois au démarrage de
  `serve`, pour rattraper ce qu'un arrêt a laissé en route. Seules les lignes
  qui changent sont écrites.
- **Sérialisation par machine.** Le suivi des conteneurs tient un verrou par
  machine : un rapport et un rapprochement de la même machine ne se chevauchent
  jamais, donc l'un ne défait pas l'autre en écrasant ses fiches avec un état
  lu avant lui. Le verrou est lâché avant les alertes et le bus. L'annuaire
  appelle le rapprochement **après** avoir validé sa transaction, jamais
  dedans : pas d'attente en cercle. Un rapprochement qui échoue est journalisé
  (`WARN`) sans défaire l'écriture de l'annuaire ; le rapport suivant, ou le
  prochain démarrage, le refait.
- **Une unité supprimée entre-temps.** L'écriture du rattachement vérifie que
  l'unité existe encore (sous-requête) et écrit sinon « non rattaché » : une
  course entre un rapport et une suppression ne laisse ni erreur de clé
  étrangère ni lien mort.
- **Un conteneur archivé garde son dernier rattachement** et n'est jamais
  recalculé : sa fiche dit « était rattaché à… » tant que l'unité existe. Un
  projet Compose renommé sur la machine perd ses conteneurs au rapport suivant
  (ils paraissent non déclarés, l'unité absente) ; renommer le projet dans
  l'annuaire les retrouve à l'écriture.
- **Une machine hors ligne montre son dernier inventaire** : l'écart ne sait
  pas que l'agent est parti, c'est l'alerte de machine qui le dit.

**L'écart se calcule à chaque lecture** (`GET /api/directory/gaps`, la fiche
d'un service) à partir des fiches, sans
relancer le rapprochement. Pour chaque conteneur rattaché, la première règle
qui s'applique décide :

| # | Règle | Verdict | Motif |
| --- | --- | --- | --- |
| 1 | L'image observée est illisible | non vérifiable | `image_unreadable` |
| 2 | L'image déclarée est illisible (la validation ne l'admet plus ; des lignes plus anciennes peuvent en porter) | non vérifiable | `image_unreadable` |
| 3 | Autre registre ou autre dépôt que l'image déclarée | divergent | `image_differs` |
| 4 | Une empreinte est épinglée, l'empreinte observée est connue et diffère | divergent | `digest_differs` |
| 5 | Une empreinte est épinglée et l'image observée l'écrit elle-même (`dépôt@sha256:…`), égale à l'épinglée | conforme, quel que soit le tag | |
| 6 | Le conteneur est sur `latest` ou sans tag | non vérifiable | `tag_latest` |
| 7 | Aucune version n'est déclarée | non vérifiable | `version_unpinned` |
| 8 | Le tag observé n'est pas la version déclarée | divergent | `tag_differs` |
| 9 | Une empreinte est épinglée, l'empreinte observée est inconnue | non vérifiable | `digest_unknown` |
| 10 | Sinon | conforme | |

L'empreinte observée est celle que l'image écrit (`dépôt@sha256:…`), à défaut
celle que le dernier constat sur l'image a lue localement (`RepoDigests`). La
règle 4 se contente de l'une ou de l'autre ; la règle 5 n'accepte que celle que
l'image écrit : l'empreinte lue localement ne dit pas ce que le conteneur a
démarré, et un tag mobile (`latest`) peut avoir bougé depuis. Une image
épinglée par son empreinte seule est donc conforme sans version déclarée ;
sur `latest` avec l'empreinte épinglée lue localement, elle reste « sur
`latest` ». Un conteneur arrêté **compte comme présent** : l'état de Docker
reste l'affaire de la pastille et des alertes, pas de l'écart.

Puis **l'unité** : un binaire est jugé par le relevé systemd de sa machine
(trouvée : conforme ; absente d'un relevé lu : « déclaré, absent » ; machine qui
n'a rien relevé : « non observé ») ; une unité sans conteneur vivant est « déclaré, absent » ; sinon
le pire verdict de ses conteneurs. **Le service** prend le pire de ses unités,
du plus grave au moins grave : absent, divergent, non vérifiable, non observé,
conforme. Le rattachement faible est le « ou » des conteneurs et des unités :
il se montre à côté de l'état, il ne le change pas.

**Les conteneurs non déclarés** sont les fiches vivantes sans unité, groupées
par la clé qu'on peut ignorer : le service Compose (`compose_service`, valeur
`projet/service` : les répliques d'un service ne font qu'un groupe), à défaut le
projet Compose (`compose_project`, un conteneur Compose sans service), à défaut
le nom du conteneur (`container_name`). Un groupe porte `project` et
`compose_service`, vides pour un conteneur seul. Une clé `compose_project` posée
avant la migration `028` ignore toujours tout son projet ; c'est elle que
« Ne plus ignorer » retire.

- **La proposition** (`GET /api/directory/proposal?container=<id de fiche>`) : le
  serveur lit le conteneur et rend une définition au format du corps de la
  création, **toujours une déclaration neuve** (plus de `service_id`). Rien
  n'est écrit. Conteneur Compose : un service d'origine Compose d'**une seule
  unité**, le service Compose du conteneur, nommé comme lui (`traefik`) ; si ce
  nom est pris sur la machine, le projet le précède (`edge-traefik`). Le projet
  reste le groupe d'exécution, jamais un service de plus. Conteneur sans
  projet : un service « conteneur seul ». L'image se propose sans tag ni
  empreinte, la version vient du tag sauf `latest`, les ports de ceux que
  Docker publie. Le type n'est pas proposé : il se déduit. 404 `directory.container_not_found` si la fiche a
  disparu, 409 `directory.container_declared` si elle est déjà rattachée,
  409 `directory.container_ignored` si l'opérateur l'ignore,
  409 `directory.container_labelled` si elle porte un label (orphelin, voir plus haut).
- **Accepter** : le front relit la proposition à l'instant d'écrire, puis
  l'envoie telle quelle à `POST /api/directory/services`. Il n'y a pas de route
  d'acceptation : c'est le chemin unique de la déclaration,
  `declared_by = operator`. La proposition ne se relit jamais d'elle-même après
  l'écriture (le conteneur est alors déclaré : 409). **Modifier avant
  d'accepter** ouvre l'assistant « Déclarer un service » pré-rempli par la même
  proposition (`/services/annuaire/nouveau?container=`). Sans `?container=`,
  l'assistant commence par **« Choisir un conteneur »** : la liste des
  conteneurs détectés qu'on peut accepter (un par service Compose, ni ignoré ni
  orphelin), puis les mêmes étapes, remplies ; « Autre chose : saisir à la
  main » ouvre l'assistant vide (binaire sous systemd, service pas encore
  vu). Sans rien à choisir, il s'ouvre directement vide. L'étape Projets est
  facultative et crée un projet sur place (`POST /api/directory/projects`, le
  nouveau projet est coché).
- **Ignorer** (`POST /api/directory/ignored`, corps `machine_id`, `kind`,
  `value`) : une ligne de `ignored_keys`, idempotente. Le groupe passe sous
  « Ignorés (n) », replié sous les propositions, et ne compte plus parmi les
  conteneurs à régler. `DELETE /api/directory/ignored?machine=&kind=&value=`
  le retire (404 `directory.ignore_not_found`) : il redevient une proposition. Un refus de forme est un 422
  `directory.ignore_invalid`.
- **L'interface** : la colonne « Écart » de l'onglet Annuaire, la section
  « Propositions » **au-dessus** (absente s'il n'y a ni proposition ni ignoré ;
  masquée quand un projet est choisi : un projet ne regroupe que du déclaré),
  l'écart par unité et les conteneurs rattachés sur la fiche
  d'un service déclaré, la carte « Annuaire » sur la fiche d'un conteneur
  (mêmes gestes). Sur la liste, une ligne montre « Accepter » ; « Modifier avant
  d'accepter » et « Ignorer » sont au menu « … ». « Tout accepter » (en-tête de
  la carte, dès deux propositions acceptables) n'a pas de route groupée : il
  accepte une à une, chacune relit sa proposition et peut être refusée seule ;
  l'écran dit combien sont passées et lesquelles ont été refusées.

**Une proposition ne revient ni ne disparaît par surprise.** Elle se calcule à
chaque lecture depuis les conteneurs observés ; aucune table ne la garde, et
**rien n'est écrit dans l'annuaire sans un geste de l'opérateur** (ni service,
ni projet, ni clé ignorée : l'agent ne fait que rapporter des conteneurs).

| Cas | Ce qui se passe |
| --- | --- |
| Proposition ignorée | Ne revient pas tant que la clé existe ; la clé suit le service Compose (ou le projet, ou le nom du conteneur), pas l'identifiant Docker : recréer le conteneur n'y change rien. Ignorer `traefik` ne touche pas `authelia` |
| Accepter une proposition ignorée entre-temps | 409 `directory.container_ignored`, la liste se relit |
| Accepter deux fois | Le second `POST` reçoit 409 (`directory.name_taken` ou `compose_service_taken`), aucun doublon ; la proposition relue dit 409 `container_declared` |
| `apply` d'un fichier qui ne liste pas une clé ignorée | Sans `--prune`, la clé est gardée et dite « hors fichier ». Avec `--prune`, le **plan nomme** la clé (`delete ignored/…`) et l'application la retire : la proposition revient, nommée avant |
| `apply` d'un fichier qui ne liste pas un service accepté | Un service comme les autres : gardé sans `--prune`, supprimé avec `--prune` et nommé au plan ; ses conteneurs tournent encore, il redevient une **proposition**, jamais un service |
| Supprimer un service accepté depuis l'interface | Il redevient une proposition ; **Supprimer et ignorer** (`DELETE …/services/{id}?ignore=true`) le supprime puis ignore sa clé (chaque service Compose de ses unités, ou chaque nom de conteneur ; rien pour un binaire ; les autres services du projet ne sont pas touchés). Le service part d'abord : un refus (des sondes le visent) n'ignore rien |
| La machine disparaît | Ses clés ignorées partent avec elle (`ON DELETE CASCADE`) |

- **Les sujets du direct** : l'écart croise l'annuaire et les conteneurs ; il se
  relit quand l'un ou l'autre change. La fiche d'un conteneur suit aussi
  l'annuaire.

## Comment l'annuaire s'exporte et s'applique

L'annuaire déclaré sort en un fichier YAML, `kagu.yaml`, que l'opérateur
relit, garde dans Git et rejoue avec `kagu apply`. Le format est un
contrat : ce qui l'écrit et ce qui le lit sont le même paquet,
`internal/view/manifest`, et un test exige qu'un export relu puis réécrit redonne
les mêmes octets, **commentaires exceptés** : ceux de l'export (en-tête,
propositions) sont régénérés, la lecture ne les lit pas.

- **Deux chemins, un seul code.** Le bouton « Exporter » de l'onglet Annuaire
  télécharge `GET /api/manifest/export` (même garde que le reste de l'API) ;
  `kagu export [-o fichier]` demande la même route à `serve` par la socket
  `state_dir/control.sock`. Un jeton d'API reçoit le même texte,
  mais **sans le mot de passe qu'une cible de sonde d'avant leur refus porte
  encore** (`https://user:…@hôte`) : le fichier de l'opérateur le garde tel qu'il est
  stocké, parce que l'apply le compare, un fichier masqué le remplacerait par
  « … ». Le texte rendu à un jeton se lit, il ne se réapplique pas tel quel. Les commentaires du fichier sont dans la langue de
  l'interface.
- **Avec propositions.** `kagu export -propose` (route `?propose=1`) ajoute à la fin du fichier
  ce que les conteneurs non déclarés laissent deviner, avec le calcul de
  « Accepter » (`directory.ProposeAll`) : un service nouveau par service Compose
  ou conteneur adoptable non ignoré, **sans `id`** et précédé d'un commentaire
  « Proposé depuis des conteneurs non déclarés : relisez avant apply ». L'entrée
  d'un service déjà déclaré n'est jamais touchée. Les propositions sont triées par machine puis par nom, et deux
  groupes ne reçoivent jamais le même nom. Un orphelin de label n'est pas proposé. Rien n'est écrit dans l'annuaire :
  c'est un fichier à relire, que `kagu apply` plane comme n'importe quel
  autre (`TestExport_ProposedFileGivesAnApplicablePlan` l'exige avec le vrai
  plan). Sans `-propose`, les octets sont ceux d'avant.
- **La socket.** `serve` ouvre son port principal d'abord, puis la socket dans
  `state_dir`. Ce qui la protège, exactement : `state_dir` doit être fermé au
  groupe et aux autres (`mode & 0o077 == 0`, vérifié avant d'écouter ; sinon un
  avertissement et pas de socket), car la socket naît avec les droits du umask
  et ne passe en `0600` (`chmod`) qu'un instant après ; puis son propre mode
  `0600`. Elle est retirée à l'arrêt. Au démarrage, une socket déjà là est
  essayée : si quelqu'un répond, c'est un autre `serve` vivant, on n'y touche
  pas et ce processus n'a pas de socket (avertissement) ; seule une socket que
  personne n'écoute (arrêt brutal) est remplacée, et tout autre fichier du même
  nom reste. Un échec à l'ouvrir est un avertissement, pas un refus :
  l'interface et les agents n'en dépendent pas.
  Serveur arrêté, la commande le dit (« le serveur ne tourne pas ») et sort en
  `1`. Un chemin de socket dépasse vite les 108 octets d'un `sockaddr_un` :
  les tests créent leur dossier sous `/tmp`.
- **Écriture déterministe.** Deux exports d'un annuaire inchangé donnent les
  mêmes octets : pas d'horodatage, des sections dans un ordre fixe, des
  éléments triés (machines et projets par nom, environnements le principal
  d'abord puis par nom, services d'un environnement par nom puis machine, non
  rangés par machine puis nom,
  sondes et tâches par nom, clés ignorées par machine, genre, valeur ; les
  unités gardent l'ordre saisi). Les versions (`"1.27"`) et les ports sont
  toujours entre guillemets, les autres textes seulement quand YAML les
  prendrait pour autre chose : un nombre, `true`, `null`, mais aussi les pièges
  de YAML 1.1 (`yes`, `no`, `on`, `off`, `y`, `n`, `1:30`) et la clé de fusion
  `<<`, que d'autres lecteurs liraient autrement. `kagu export -o` écrit le fichier en 0600,
  par un fichier temporaire renommé : le temporaire a un **nom aléatoire** et
  s'ouvre en création exclusive, dans le dossier du fichier. Un fichier posé
  d'avance sous `<fichier>.tmp` par un autre compte n'est donc jamais réutilisé
  (lancée en root, la commande lui aurait livré l'export, sur son inode). Même
  règle pour l'identité de l'agent, `secret.key` et `lifecycle.json`. Un échec
  supprime le temporaire ; une coupure en laisse un, que rien ne relit et que
  la prochaine écriture réussie du même fichier supprime (un temporaire garde
  une copie de ce qui s'écrivait : une clé oubliée par `secrets forget` n'y
  survit pas).
- **Borné comme la lecture.** Un annuaire dont le fichier dépasserait 256 Kio
  ne s'exporte pas : l'export répond 422 `manifest.export_too_large` (la
  commande affiche la clé), plutôt que d'écrire un
  fichier que la lecture refuserait.
- **Jamais un secret, jamais un état.** Le jeton d'une tâche s'écrit
  `token: {secret: kept}` : à la lecture, le serveur garde le sien. Ni le jeton,
  ni son empreinte, ni l'URL de ping ne sortent. L'état (pause, essais,
  conteneurs rattachés, historique) n'est pas dans le fichier.
- **Les identifiants** (`svc_…`, `prj_…`, et les 16 caractères des sondes et des
  tâches) sont toujours écrits : ils rattachent l'entrée à son objet quand on la
  renomme. Les unités n'en ont pas dans le fichier, elles se reconnaissent à
  leur nom dans le service ; les machines et les clés ignorées, à leur nom.

| Section | Ce qu'elle écrit | Identité |
| --- | --- | --- |
| `machines` | Le nom des machines que le fichier cite ; elles se lisent, jamais ne se créent | Le nom |
| `projects` | `id`, `name`, `title`, `environments` : `id`, `name` et les `services` qui y sont rangés, le principal en premier | `id`, sinon `name` ; un environnement, `id` sinon `name` dans son projet |
| `services` (sous un environnement, ou à la racine pour un non rangé) | `id`, `machine`, `name`, `title`, `nature`, `category` (vide : déduit), `origin`, `compose_project`, `public_url` (lue, jamais écrite : voir D5), `addresses` (`host`, `path`), `provides`, `variables` (`name`, `birth`, `generator` et `length` pour une tirée, `aliases`, `required` écrit seulement vrai, `help` ; jamais `value` ni `source`, refusés à la lecture ; absente : aucune), `units` (`name`, `image`, `version`, `digest`, `container_name`, `systemd_unit`, `ports`, `data`, `command`, `entrypoint`, `memory_limit_mb`, `env`, `expose`, `depends_on`, `health`, `files` (`name`, `path` sauf sous `conf_dir`, `content` en bloc littéral, entre guillemets doubles quand le bloc ne le redonnerait pas octet pour octet), `conf_dir`, `updates`) | `id`, sinon sa place, son nom et sa machine |
| `probes` | `id`, `name`, `runner` (la machine qui sonde, toujours écrite), `service` (une référence, voir plus bas), `kind`, `target`, `interval`, `timeout`, les seuils, les attentes HTTP, `tls` | `id`, sinon `name` |

**Le format, `version: 2`** (T05-14, C1 §5). L'export n'écrit que la
version 2 ; `apply` lit aussi la version 1 (R-C1-9).

- **La hiérarchie.** `projects` › `environments` › `services` › `units`. Un
  service se range par l'environnement qui le porte ; la racine `services:`
  porte les non rangés. Déplacer un bloc de service **avec son `id`** le range
  ailleurs : le plan montre `environment : avant → après`, le service n'est pas
  recréé.
- **Les environnements se citent, ils ne se créent pas.** Aucun geste ne crée,
  ne renomme ni ne retire un environnement (T12-06) : un environnement que le
  projet n'a pas, ou un `id` d'environnement sous un autre nom, est refusé
  `manifest.environment_fixed`. Seule exception : le premier environnement d'un
  projet neuf est son principal (R-C1-1), créé avec lui. Un environnement que
  le fichier ne cite pas reste, avec ses services.
- **Une référence** (la sonde vers son service) s'écrit
  `projet/environnement/nom`, plus `@machine` quand plusieurs services de
  l'environnement portent ce nom ; un non rangé s'écrit `machine/nom`. Un seul
  juge la lit (`resolveReference`, `internal/view/manifest/references.go`),
  sur l'état visé : mal écrite, `manifest.reference_invalid` ; elle ne vise
  rien, `manifest.service_unknown` ; plusieurs services,
  `manifest.reference_ambiguous`. L'export l'écrit par la même table
  (`referenceTexts`).
- **R-C1-3 dans le plan.** Le nom d'un service est unique par environnement et
  par machine pour un rangé, par machine pour un non rangé, et un non rangé ne
  porte pas le nom d'un rangé de sa machine : le plan refuse
  `directory.name_taken` à l'entrée qui s'écrirait, et l'ordre d'écriture
  libère le nom avant de le reprendre.
- **Pas de version de déploiement dans le fichier** (D2) : `apply` déclare, il
  ne déploie pas.

Un fichier `version: 1` se lit selon la table de C1 §5 :

| Ce qu'il dit | Ce qu'`apply` en fait |
| --- | --- |
| `projects: [a]` | L'environnement principal de `a` (un service déjà dans un environnement de `a` y reste) |
| `projects: []` ou absent | Non rangé |
| `projects: [a, b]` | Garde l'environnement actuel s'il est dans l'un d'eux ; sinon `manifest.service_projects_many` à la ligne |
| `service: machine/nom` | Le service de ce nom sur cette machine, rangé ou non, s'il est seul ; sinon `manifest.reference_ambiguous` |

Une entrée de version 1 sans `id` retrouve son service par `machine/nom`.
Le plan refuse `manifest.managed_unplaced`, avant toute écriture, un fichier
(version 1 ou 2) qui laisse sans environnement un service déployé (R-C1-2,
ARB-10 ; « déployé » est `isDeployedService` du store, QA-24, lu par
`DeployedServiceIDs`) ; la base le refuse aussi à l'écriture
(`directory.managed_unplaced`). Un service jamais déployé sort de son projet.

Un fichier `version: 1` relu après la migration des environnements (061) ne
défait pas ce qu'elle a tranché (E05-02) : le service garde sa place, et le
plan le compte « déjà tranché » (`Plan.Settled`, `settled` de
`/api/manifest/plan`, une ligne au pied du plan de `kagu apply`), quand :

| Le fichier dit | La base montre |
| --- | --- |
| Les projets que la migration a notés pour lui | Un choix d'après la migration (`placement_choices`), appliqué (« socle », le plus petit) ou en attente |
| Aucun projet, pour un service déployé | Un projet que le fichier ne nomme pas : celui que la migration lui a donné |

Sans cette trace, la table ci-dessus vaut : plusieurs projets sont refusés
(`manifest.service_projects_many`, E05-03), et aucun projet pour un service
déployé d'un projet que le fichier nomme est refusé
(`manifest.managed_unplaced`). Un choix fait depuis efface la trace.
| `heartbeats` | `id`, `name`, `machine`, `every`, `grace` (toujours écrit, `0s` par défaut), `token: {secret: kept}` | `id`, sinon `name` |
| `ignored` | `machine`, et `compose_service` (`projet/service`), `compose_project` ou `container_name` avec sa valeur | La paire |

**La lecture est stricte.** Le fichier est lu en arbre de nœuds, jamais
décodé d'un coup dans une structure, pour pouvoir citer une ligne. Sont
refusés, avec leur ligne et une clé du catalogue `manifest.*` : une clé
inconnue ou répétée (le décodage de nœuds ne voit pas les doublons : le
paquet les compte), une section que ce format ne porte pas encore (canaux,
pages, réglages, sauvegardes), une ancre ou un alias YAML (`&nom`, `*nom`), plusieurs
documents, une version absente ou autre que `1` et `2`, une clé qui n'est pas
de sa version (`projects` sur un service en version 2, `environments` en
version 1), un type qui n'est pas celui
attendu (une chaîne n'est jamais lue comme un nombre ou un booléen, un booléen s'écrit exactement `true` ou `false`, une étiquette personnalisée `!nom` est refusée sur un bloc, une liste ou une valeur), une clé ignorée sans machine, une
durée sans unité ou qui n'est pas ronde (une sonde en secondes entières, une
tâche en minutes entières), un secret qui n'est pas exactement
`{secret: kept}` ou qu'un fichier tente d'écrire en clair, plus de 256 Kio.
La lecture rend les refus d'un coup, cent au plus, pas le premier seulement.

### Le plan

`apply` ne lit pas le fichier lui-même : il l'envoie à `serve`, qui le juge.
Le plan est une fonction pure (`manifest.BuildPlan`) du fichier, de l'annuaire
tel qu'il est et de `--prune` : le même fichier face à la même base donne le
même plan, octet pour octet. Il liste, dans l'ordre où ils s'écriront, les
changements (créer, modifier, supprimer) avec, pour une modification, chaque
champ **avant → après** dans le vocabulaire du fichier, et les conséquences
(`probe_resets`, `heartbeat_deadline_moves`, `unit_removed`, `unit_added`,
`service_moves`, `token_generated`, `password_changed`). Il compte aussi ce qui est inchangé et ce
que la base garde sans que le fichier le nomme.

- **Reconnaître un objet.** Une entrée qui donne un `id` vise cet objet, et un
  `id` inconnu est refusé (`id_unknown`) : c'est ainsi qu'un renommage garde
  l'objet, son historique et ses liens. Sans `id`, l'entrée se reconnaît à son
  nom (pour un service, sa place, son nom et sa machine ; `machine/nom` en
  version 1) **parmi les objets que aucune autre
  entrée ne réclame** : deux sondes de même nom, dont l'une est réclamée par son
  `id`, ne sont pas ambiguës ; deux entrées sans `id` pour deux objets du même
  nom le sont (`name_ambiguous`). Un `id` donné deux fois est refusé
  (`id_duplicate`, avec la ligne de la première), un nom donné deux fois aussi
  (`name_duplicate`). Une entrée sans objet est une création.
- **Les références se résolvent sur l'état visé**, pas sur l'état d'avant : un
  projet, un service et la sonde qui vise ce service peuvent naître dans le
  même fichier, et un service renommé reste celui que sa sonde nomme. Une
  machine, un service ou un projet inconnus sont refusés à la ligne de
  l'entrée (`machine_unknown`, `service_unknown`, `project_unknown`).
- **La validation est celle des domaines.** Le parseur n'exige pas les champs
  obligatoires : le plan appelle `Complete` puis `Validate` du service, de la
  sonde, de la tâche et du projet, sur les seules entrées qu'il écrirait. Un
  seuil négatif, une durée `0s`, des fournitures sur une application, un nom
  invalide y sont refusés avec la clé de leur domaine (`directory.*`, `probe.*`,
  `job.*`, `project.*`), à la ligne de l'entrée. Les doublons de `machines`
  aussi. Cette clé est déclarée avec l'erreur, dans le domaine
  (`refusal.Invalid`, voir « Les refus » plus bas) : le plan la lit par
  `refusal.KeyOf` sans passer par le serveur. Une erreur qui n'est pas un
  refus devient `manifest.entry_invalid`, jamais son texte. **Un seul refus
  interdit tout** : un plan refusé n'écrit rien, il est rendu avec ses refus
  et `applicable: false`.
- **L'ordre.** Projets, services, puis sondes, tâches et clés ignorées ; les
  suppressions de ce que `--prune` retire viennent **après** ce qui les visait
  (sondes avant leur service, service avant son projet). Les clés d'unicité
  (nom, projet Compose, unité observée) se libèrent avant d'être reprises : un
  service qui prend le nom qu'un autre quitte passe après lui. Deux services qui
  se prennent la clé l'un de l'autre n'ont pas d'ordre : `swap_refused`, « en
  deux fois ». Une clé qu'un objet supprimé par `--prune` tient encore ne se
  reprend pas dans le même passage (`key_from_pruned`).
- **`--prune` ne touche jamais une machine**, et supprimer un service, une
  sonde ou une tâche que des composants de statut visent est refusé dans le
  plan, avec leur liste (`prune_blocked`) : le fichier ne porte pas les
  composants, il ne peut pas les détacher. De même, retirer un projet publié
  est refusé dans le plan (`prune_published`) : le fichier ne porte pas la
  publication, et la suppression emporterait sa page publique sans bruit. Le plan d'`apply` lit pour cela le
  plan de suppression du domaine (`DeletePlan`, `DeleteServicePlan`, `DeleteProjectPlan`), celui
  que le geste rejoue : `apply` supprime par le même `Delete`, qui refuserait
  de la même façon. Ce qu'une suppression emporte est affiché avant : les
  essais, les jours et les silences d'une sonde, les pings, les exécutions et
  les silences d'une tâche, les unités et les liens d'un service (le plan du
  domaine compte aussi ses silences). Ces comptes sont lus au moment du plan et **ne
  comptent pas dans l'empreinte** : l'historique grossit pendant qu'on lit.
- **Aucun secret dans un plan.** Un jeton existant n'est jamais régénéré
  (`token: {secret: kept}` ne fait rien) ; une tâche créée reçoit le jeton que le
  serveur tire, et le plan le dit sans le montrer. La cible d'une sonde est
  montrée sans son mot de passe.

**Les signaux** (R-C1-11, W-M8). Avant le diff, le plan liste `warnings` :
ce qu'un fichier venu d'un tiers change à ce que les machines exécutent ou
exposent. Une ligne par signal, avec l'objet (genre et nom) et la valeur qui
le déclenche, calculée par `BuildPlan` sur l'état qu'il a lu
(`internal/view/manifest/plan_warnings.go`). Seul ce que l'application
écrirait se signale :

| Signal | Quand | Valeur |
| --- | --- | --- |
| `manifest.warn_new_registry` | Une unité créée ou modifiée tire d'un dépôt qu'aucun service de la base n'utilise, registre compris (`registry.Parse`, nom de `Familiar`) : jugé contre l'annuaire, jamais contre le fichier | Le dépôt |
| `manifest.warn_command` | Une unité d'un service créé ou modifié dont `command`, `entrypoint` ou le test de santé apparaît ou change (`changedCommand`) ; un retrait ne se signale pas. Le fichier ne porte pas encore `health` (ticket d'entrée des champs de T06-08, ARB-48) : le juge le lit déjà | L'unité et la commande |
| `manifest.warn_file_secret` | Un fichier déclaré d'un service créé ou modifié, ajouté ou dont le contenu change, qui cite `{{<produit>:NOM}}` (lu par `agentwire.FileRefs`, seule lecture du motif ; ni `$host`, ni `${VAR}`, ni une forme approchée) ; rejoué tel quel, il ne sonne pas (ARB-19, R-C1-11, W-M8) | `<unité>/<nom>`, jamais le contenu |
| `manifest.warn_address` | Une adresse **ajoutée** par le fichier hors du domaine de base de la machine du service, et rien d'autre : le nom de l'interface et l'hôte d'un autre service sont des refus (`address.host_reserved`, `address.host_taken`), pas un signal. Même juge que R-D5-16 (`Directory.HostUnderBaseDomainOf`) ; une `public_url` dans un fichier est refusée, pas signalée | Le nom |
| `manifest.warn_registry_local` | Une unité créée, ou dont le registre change, tire d'un registre local : même juge que la déclaration (`directory.NewRegistries`, `Directory.RegistryIsLocal`, R-D1-16). Coût : une résolution DNS par registre nouveau à chaque plan | Le registre |
| `manifest.warn_probe_private` | Une sonde créée, ou dont la cible change, vers le réseau local ou la boucle locale : `egress.Private` sur une adresse littérale, et `localhost` ; un autre nom n'est pas résolu au plan | `hôte:port`, jamais d'identifiant |
| `manifest.warn_socle` | Un service du projet « socle » créé, modifié, supprimé, ou qui y entre ou en sort ; le socle se lit au nom du projet en base et à la place que le fichier donne | `socle` |
| `directory.env_looks_secret` | Une clé d'`env` d'une unité d'un service créé ou modifié, ajoutée ou dont la valeur change, dont le nom porte `PASSWORD`, `PASSWD`, `SECRET`, `KEY` ou `TOKEN`, sans égard à la casse (`directory.EnvNameLooksSecret`, R-SEC-8). La déclaration est acceptée (ARB-62 §3.3) : l'instantané rend `env` aux jetons au niveau 0, une valeur secrète va dans le `.env`. Coût : un nom comme `POSTGRES_PASSWORD_FILE` (un chemin) sonne aussi ; rejouée telle quelle, elle ne sonne pas | Le nom de la variable, jamais sa valeur |

Les commandes de D2 (`pre_deploy`, `first_start`) sont lues par le fichier et
sonnent `manifest.warn_command` (T06-20, « Commandes d'avant, migration au
démarrage et premier démarrage ») : rien ne passe sans signal, et un test
croise les champs que la lecture connaît avec les signaux nés.

L'**empreinte du plan** (`plan_hash`) est le sha256 du JSON de `--prune`, des
changements avec leurs valeurs d'avant, leurs conséquences et ce qu'une
suppression emporte **de structure** (unités, liens de projet), et des
signaux : un plan dont les signaux ont changé (l'adresse de l'interface, un
dépôt qui vient d'entrer dans l'annuaire) n'est pas celui que l'opérateur a
confirmé. L'historique (essais, jours, pings, exécutions) n'y est pas, il
grossit pendant qu'on lit.
Toute modification faite dans l'interface entre le plan et l'application la
change. Un fichier qui met des identifiants dans une cible est refusé
(`probe.target_credentials`), comme dans l'interface. L'export masque toujours le mot de
passe d'une cible (`user:…@hôte`), pour une personne comme pour un jeton ; une
sonde d'avant ce refus, que le démarrage n'a pas encore nettoyée, perd ses
identifiants par le fichier et la conséquence `password_changed` le dit.

### L'application

Il n'y a **pas de transaction unique** : chaque objet passe par le geste de son
domaine (`CreateService`, `UpdateProbe`, `Assign` des sondes, `Rematch` des
conteneurs, échéances des tâches, alertes), dans sa propre transaction. C'est
ce qui pousse aux agents leurs sondes et refait le rattachement des
conteneurs, comme une saisie dans l'interface ; un service modifié retrouve
d'abord ses unités **par leur nom** pour leur garder leur identifiant, leur
politique de mise à jour et leurs conteneurs rattachés. Ce qui tient lieu de
garantie :

1. **Le fichier est jugé en entier avant la première écriture.**
2. **Le plan est rejoué sous verrou** (un seul apply à la fois, un second
   répond `409 manifest.busy`) et comparé à l'empreinte que l'opérateur a
   confirmée ; s'il diffère, rien n'est écrit, la réponse est
   `409 manifest.plan_changed` avec le plan d'aujourd'hui.
3. **L'exécution est détachée du client** (`context.WithoutCancel`, bornée à
   deux minutes) : un Ctrl-C ou une connexion coupée ne laisse pas un
   fichier à moitié écrit sans journal.
4. **Chaque objet est relu juste avant d'être écrit.** Le plan garde la
   définition qu'il a vue (service, sonde, tâche, projet) ; l'écriture relit
   l'objet et la compare. Une édition faite dans l'interface *pendant*
   l'application (un titre, une unité renommée) arrête l'écriture avec
   `manifest.plan_changed` au lieu d'être écrasée sans bruit ; de même pour
   un nom que le plan avait trouvé libre et qu'une autre main a pris. La
   relance recalcule le plan sur l'annuaire d'aujourd'hui.
5. **Un refus au milieu arrête tout.** La ligne du journal passe `failed`
   avec `done` (les changements écrits), l'erreur et l'objet refusé. Ce qui est
   écrit reste écrit ; relancer le même fichier reprend où il s'est arrêté, car
   ce qui est fait ressort « inchangé ». Une panique ferme aussi la ligne.
6. **L'arrêt du serveur** (`SIGTERM`) est jugé entre deux changements : un
   changement commencé va jusqu'au bout, le suivant n'est pas écrit et la ligne
   dit `manifest.interrupted`. Si un changement dépasse le délai d'arrêt du
   processus, celui-ci s'arrête avant d'avoir fermé la ligne : elle reste
   `confirmed` et passe `failed` (`manifest.interrupted`) au démarrage suivant,
   comme tout arrêt brutal (voir « Ce qui est stocké »).

Le journal est écrit **avant** le premier changement (`confirmed`) et fermé
après le dernier, quoi qu'il arrive. Un plan qui n'a rien à changer n'ouvre
aucune ligne (`422 manifest.nothing_to_apply`).

### Les routes, la commande, l'interface

| Route | Ce qu'elle fait |
| --- | --- |
| `POST /api/manifest/plan` | Juge le fichier (`file`, `file_name`, `prune`), rend le plan, ses `warnings` avant ses `changes`. Un fichier refusé reste un `200` avec `applicable: false` et ses `problems` ; un corps illisible est un `422 manifest.request_invalid` |
| `POST /api/manifest/apply` | Écrit le fichier si `plan_hash` est celui d'aujourd'hui : `201` avec le passage et ses changements (`state` `applied` ou `failed`) ; `409 manifest.plan_changed` ou `manifest.busy` ; `422 manifest.not_applicable` (avec le plan) ou `manifest.nothing_to_apply` |
| `GET /api/manifest/applies?limit=` | Le journal, du plus récent au plus ancien, sans les plans (40 par défaut, 200 au plus) |
| `GET /api/manifest/applies/{id}` | Un passage avec son plan ; `404` sinon |

Le corps d'un plan ou d'un apply est borné à 1 Mio (le fichier, à 256 Kio,
dans une chaîne JSON). Les deux routes sont au registre des gestes, verbes
`manifest.plan` et `manifest.apply`, au **niveau 3** (R-A4-21) : aucun jeton
ne les appelle (`gesture.reason_apply`), même porteur de tous les verbes. Les
deux déclarent l'action `manifest.apply` ; seul un passage confirmé l'écrit,
après sa ligne `applies` et avant ses objets, `plan` n'écrit rien (ARB-14). Sur le port web, ces routes sont des routes d'opérateur
comme le reste de l'API (authentification, garde même-origine) ; sur la
socket, aucune garde. **L'acteur** d'un apply est `cli` sur la socket, sous le
compte système que la commande déclare (`actor_name`, indicatif, jamais une
preuve), et `operator` sur le port web, sous le compte de sa session ou l'identité
transmise par le SSO. Seules les quatre routes `/api/manifest/…` sont
servies sur la socket, et chacune avec sa méthode.

`kagu apply [-config] [-prune] [-yes] [-dry-run] <fichier>` :

- montre le plan dans la langue de l'interface (genres, conséquences et refus
  viennent des catalogues) : **les signaux d'abord**, sous « À lire avant les
  changements », en rouge seulement si la sortie est un terminal (jamais de
  séquence de couleur dans un tube ou un journal, sous `-yes`), puis le diff,
  puis `Appliquer ces changements ? [o/N]` ;
- **sans terminal et sans `-yes`, elle refuse** : rien ne s'applique jamais sans
  confirmation ; `-dry-run` montre le plan et s'arrête ;
- si l'empreinte a changé entre la question et l'écriture (`409`), elle montre
  le nouveau plan et redemande, **une fois, seulement en interactif** : c'est
  quelqu'un qui lit le nouveau plan et le confirme. Sous `-yes`, personne ne
  l'a lu (avec `-prune`, une suppression apparue entre-temps passerait) : le
  nouveau plan est montré, rien n'est écrit, et la commande sort en `1`
  (« l'annuaire a changé pendant la commande : relancez-la ») ;
- « Rien à changer. » sort en `0` sans appeler l'application ;
- codes de sortie : `0` appliqué ou rien à changer, `2` fichier refusé ou plan
  non confirmé, `1` erreur (serveur absent, application arrêtée) ;
- un arrêt au milieu dit où : `Arrêté au changement 3/5 (sonde wiki-http) : …
  Les 2 premiers sont écrits ; corrigez puis relancez`.

Dans l'interface, le lien « Journal des fichiers » de l'onglet Annuaire mène à
`/services/annuaire/journal` (date, acteur, fichier et empreinte courte, état,
`+1 ~2 −0`) et chaque ligne au détail d'un passage (`…/journal/:id`) : en tête,
en rouge, les signaux du plan confirmé (R-C1-11), puis ses faits, pourquoi il
s'est arrêté, et son plan, avec ce qui est écrit. **L'interface n'applique pas
de fichier** : le chemin est Git puis la commande, qui est la lecture avant
confirmation.


## Comment le réseau des services se lit

L'onglet Réseau d'une machine dessine ce qui relie ses services et ce
qui est exposé au monde. Le serveur rend des faits : les services, les
groupes, les arêtes, les constats ; le navigateur place et trace.

1. À chaque inventaire, l'agent lit sur chaque conteneur son mode réseau
   (`bridge`, `host`, `none`, `container:<id>`, ou le nom du premier
   réseau joint), s'il est privilégié, les réseaux qu'il joint avec son
   adresse et ses alias (l'id court du conteneur est écarté des alias),
   et ses dépendances déclarées : le label Compose
   `com.docker.compose.depends_on`, puis les liens hérités de `--link`.
   Il liste aussi les réseaux de la machine en un appel : nom, pilote,
   interne ou non, projet Compose. Les deux listes complètes voyagent
   avec l'inventaire.
2. Entre deux inventaires, le flux d'événements porte aussi les réseaux :
   un `connect` ou un `disconnect` réinspecte le conteneur concerné et
   repart avec ses réseaux du moment, sans transition ; un `create` ou un
   `destroy` de réseau fait relire la liste, qui repart seule.
3. Kagu refuse en bloc un rapport hors de mesure (plus de 256
   réseaux par machine ou 32 par conteneur, un id qui n'est pas un id
   Docker, une adresse qui n'en est pas une, plus de 16 alias, plus de 64
   dépendances, une dépendance d'une source inconnue) ; sinon il écrit
   tout dans la même transaction que les fiches : la liste des réseaux
   remplace la précédente, les appartenances d'une fiche remplacent les
   siennes.
4. Les constats d'exposition sont calculés à la lecture, jamais stockés,
   jamais alertés : la fonctionnalité alertes ne les a pas repris, c'est à
   décider. Le mode `host` court-circuite l'analyse des ports. C'est le
   port du conteneur qui compte, pas celui de l'hôte.
5. La topologie se calcule à la lecture, sur `GET /api/machines/{id}/network`.
   Un groupe est un réseau créé par l'opérateur ou par Compose ; `bridge`,
   `host` et `none` n'en font jamais. Un réseau qu'un service dit joindre
   compte même si la machine ne l'a pas encore listé. Un service dans
   plusieurs réseaux va dans celui où il a le plus de voisins, le premier
   par le nom à égalité ; ses autres réseaux se lisent dans l'inspecteur.
   Une arête publique va d'Internet à chaque port publié sur toutes les
   interfaces (`0.0.0.0`, `::` ou une adresse vide ; les deux sur le même
   port n'en font qu'une). Une arête de dépendance **est un lien stocké** (voir « Comment les
   liens se stockent ») entre deux conteneurs vivants de la machine ; elle
   dit sa preuve et, si on ne la revoit plus, qu'elle est ancienne. Ce qui
   ne se résout pas n'a pas d'arête, la fiche le dit. Ce qu'un réseau partagé laisse deviner
   n'est pas une dépendance : c'est une joignabilité, l'inspecteur
   l'écrit « joint par le réseau X ».
6. Le navigateur place en trois colonnes : Internet ; ce qu'Internet
   atteint, services publiés hors groupe puis groupes qui en abritent un ;
   puis le reste. Une route publique ne traverse donc jamais un nœud. Le
   point d'un nœud dit le danger d'abord, puis l'attention d'un constat
   ou d'un redémarrage, puis l'état. Le filtre Tous, Actifs, Arrêtés cache
   des nœuds, les arêtes et les groupes vides avec eux. Le sujet
   `containers` du direct relit la topologie ; la sélection tient par
   identifiant.

| Constat | Règle | Niveau |
| --- | --- | --- |
| `host_network` | mode réseau `host` | attention |
| `privileged` | conteneur privilégié | attention |
| `database_port_public` | port de conteneur 3306, 5432, 6379 ou 27017 publié sur toutes les interfaces | attention |
| `port_public` | tout autre port publié sur toutes les interfaces | information |

| Ce que l'agent lit en plus | Où | Ce qu'il en garde |
| --- | --- | --- |
| `GET /containers/{id}/json` | `HostConfig` | mode réseau, privilégié, liens |
| `GET /containers/{id}/json` | `NetworkSettings.Networks` | par réseau : id, adresse, alias |
| `GET /containers/{id}/json` | label `com.docker.compose.depends_on` | les noms de services, dans l'ordre du label |
| `GET /networks` | liste | id, nom, pilote, interne, projet Compose |
| `GET /events?filters=container,network` | flux | `connect`, `disconnect`, `create`, `destroy` |

Le nœud proxy attend le proxy ; l'inspecteur dit maintenant le certificat
du service, quand une sonde en surveille un. Une sonde se lit sur la fiche
du service qu'elle surveille, pas encore sur le graphe ; les alertes
d'exposition, à décider ; le bouton Redémarrer, les actions : le client
Docker ne connaît aucun verbe qui écrit.

## Comment une image est comparée à son registre

Kagu dit quand l'image d'un service a quelque chose de plus récent à
offrir. La comparaison ne tire rien et ne relance rien. Pour un service
que Kagu n'a pas déployé, il fabrique la commande, et c'est l'opérateur
qui la joue ; pour un service qu'il a déployé, un bouton « Passer à `<tag>` »
change la version dans l'annuaire puis redéploie, en un geste (point 5 et
« Comment un service se déploie »). Ce que le module d'origine
faisait de plus, les CVE, le changelog, le score de risque, n'a pas été repris.

L'hôte d'une image se juge comme Docker le lit : un nom, une adresse IP
(IPv6 entre crochets) ou `localhost`, avec un port facultatif. Tout autre
caractère (`$`, accolade, guillemet, espace, `_`…) est refusé dès la
déclaration (`directory.image_invalid`), parce qu'un tel hôte serait interpolé
par Compose s'il arrivait jusqu'au `compose.yml`. Une image déjà enregistrée
avec un hôte refusé reste en base : l'écart dit « Image illisible » pour son
unité (sans erreur ni ligne de journal), et la fiche ne se modifie plus, par
le formulaire ou un `apply` qui la change, tant qu'on n'a pas corrigé l'image ;
le déploiement, lui, refusait déjà ce que Compose interpolerait. La
surveillance des images lit ce que Docker écrit, que cette règle ne refuse
pas.

1. **L'agent de chaque machine interroge lui-même** les registres de ses
   images : il a le trousseau Docker de la machine, et un registre privé
   joignable seulement depuis elle. La machine Kagu le fait par son
   agent, comme les autres. Le premier passage
   attend 2 min après le démarrage ; ensuite, toutes les 5 min, l'agent
   liste ses conteneurs (arrêtés compris, jetables exclus) et vérifie les
   images jamais vues ; chaque image se revérifie **toutes les 24 h**.
   Une pause de 2 s sépare deux images.
2. **Pour une image**, l'agent lit dans Docker l'empreinte tirée
   (`RepoDigests`), demande au registre la liste des tags du dépôt
   (`/v2/<dépôt>/tags/list`, 1 000 par page, 10 pages au plus) puis
   l'empreinte que le tag courant pointe aujourd'hui (`HEAD
   /v2/<dépôt>/manifests/<tag>`). Le jeton vient du `realm` que le registre
   annonce, anonyme ou signé des `auths` en clair du `config.json` de
   Docker ; les assistants (`credHelpers`) ne sont pas lus. Un `realm`
   écrit vers le lien-local (`egress.Forbidden`) n'est jamais suivi, vers le
   réseau local (`egress.PrivateHost`) seulement pour un registre qui y est
   lui-même écrit (`realmReachable`, N-6) : `unauthorized`, sans requête.
   Un `realm` nommé se juge à la connexion, après résolution : pour un
   registre public, il sort par le client sans réseau local
   (`egress.Options{}`, `realmClient`) ; un nom qui résout en privé est
   refusé par la garde (`egress.ErrPrivateAddress`), rendu `unauthorized`,
   sans connexion ni trousseau. Le client au réseau local ouvert ne sert
   qu'au registre, au `realm` posé sur son hôte, et au `realm` d'un registre
   écrit dans le réseau local. Sur Docker
   Hub, un `HEAD` ne compte pas dans le quota de pulls (100 par heure et
   par adresse, anonyme) ; la liste des tags non plus. La cadence et la
   pause tiennent ce quota loin.
3. **La comparaison de versions tourne chez l'agent**, en fonction pure :
   un tag se lit comme des composants numériques, un « v » facultatif et
   une variante d'une liste fermée (`-alpine`, `-bookworm`, `-slim`…). Le
   tag plus récent retenu est **écrit de la même façon** : même variante,
   même « v », même nombre de composants. `3.20` va vers `3.24`, jamais
   vers `3.22.1` ; `postgres:16` va vers `17` et se suit au digest en
   attendant ; `latest`, `lts`, `1.2-rc1` ne sont pas des versions. Le
   signal ne porte que des faits par image : issue, empreinte tirée,
   empreinte publiée, tag plus récent et son empreinte ; jamais la liste
   des tags, qui dépasse 10 000 entrées pour `node`.
4. **Le serveur écrit le dernier constat** par (machine, image) et en
   déduit le type : majeure, mineure ou correctif d'après le premier
   composant qui bouge ; **digest** quand le même tag pointe une autre
   empreinte que celle tirée. Comparer à l'empreinte tirée, et non à une
   référence mémorisée, fait que le premier passage dit déjà la vérité.
   Un rapport hors de mesure (plus de 256 résultats, une empreinte qui
   n'en est pas une, une date dans le futur) est refusé en bloc.
5. **La commande est fabriquée, jamais exécutée.** Sous Compose : `cd
   <dossier> && docker compose pull <service> && docker compose up -d
   <service>` ; pour un tag plus récent, l'interface montre la ligne
   `image:` du service avant et après, avec le fichier Compose concerné :
   l'opérateur la change dans son dépôt, la commande tire ce que le
   fichier écrit. La ligne d'avant est celle que Docker rend, variables
   résolues : elle peut s'écrire autrement dans le fichier.
   Pour un conteneur lancé à la main : `docker pull <image:tag>` seul, et
   la fiche dit de le recréer avec ses options, que Kagu ne connaît
   pas. Une rétrogradation est impossible par construction : seul un tag
   strictement plus récent est nommé.
   **Sur un service que Kagu a déployé**, la ligne à copier laisse la
   place au bouton **« Passer à `<tag>` »** (le compose est réécrit par le
   serveur, pas édité à la main). Il paraît quand les quatre conditions
   tiennent : le conteneur est rattaché à une unité déclarée, un ordre a déjà
   écrit le dossier du service (le plan de déploiement dit `deployed`), le
   constat propose un **tag** plus récent, et la politique de l'unité est
   `watch`. Une empreinte changée sous le même tag (`digest`) n'a pas de
   bouton : `--pull missing` ne la tirerait pas ; elle garde la ligne à
   copier. Un clic ouvre une confirmation **dans la carte** (pas de boîte) :
   l'unité, la version, le service, la machine, « le compose est réécrit,
   l'`.env` reste, pas de retour arrière automatique » ; puis l'ordre se suit
   sur le service (« Comment un service se déploie »). Le bouton est grisé
   tant que l'agent n'a pas le droit `docker.update` ou qu'un ordre du
   service est en route.
6. **La politique se règle sur l'unité de l'annuaire**, pas sur la fiche :
   `watch` (par défaut), `hold` (vérifié, ni montré ni compté), `ignore` (le
   registre n'est jamais interrogé). Tous les conteneurs rattachés à l'unité
   la suivent, les recréés comme les répliques ; une fiche qu'aucune unité
   ne rattache suit (`watch`), et la carte de la fiche propose de déclarer le
   service pour régler la politique. Le serveur pousse à l'agent la liste des
   images exclues par la commande `image_checks` du flux, à l'ouverture
   et à chaque changement ; « Vérifier maintenant » pousse la même
   commande avec `now`, et l'agent repasse sur toutes ses images. Une
   machine hors ligne refuse, et l'interface le dit.
7. **Les issues se lisent** : `ok` ; `local` (pas d'empreinte tirée, image
   construite sur place) ; `unauthorized` (le registre refuse : image
   privée, ou construite sur place et inconnue du Hub, qui répond 401 et
   non 404) ; `not_found` ; `unreachable` ; `unsupported` (référence
   illisible ou désignée par son empreinte). Un refus d'authentification
   n'est pas une erreur : on passe.
8. **Aucune alerte** : une version disponible n'est pas une panne. La
   ligne du tableau porte une pastille accent dans la colonne Image (le
   tag trouvé, ou « reconstruite »), la fiche une carte Mise à jour
   (constat, empreintes, commande à copier, actions), la vue d'ensemble
   compte les services à jour à faire, `/api/counts` porte le chiffre.
   Un constat écrit publie le sujet `containers` du direct.
9. Un constat qu'aucun passage n'a rafraîchi depuis 30 jours est purgé,
   au départ puis une fois par jour.

| Ce que l'agent demande | Où | Client (`internal/kit/registry`) | Ce qu'il en garde |
| --- | --- | --- | --- |
| `GET /v2/<dépôt>/tags/list?n=1000` | le registre | réseau local ouvert (`http`) | les tags, page après page par l'en-tête `Link` |
| `HEAD /v2/<dépôt>/manifests/<tag>` | le registre | réseau local ouvert (`http`) | `Docker-Content-Digest` : l'empreinte que le tag pointe, celle que Docker note en tirant ; en `GET` avec l'empreinte calculée si l'en-tête manque |
| `GET <realm>?service&scope` | le serveur de jetons annoncé | réseau local ouvert si le `realm` est sur l'hôte du registre ou si le registre est écrit dans le réseau local ; sinon sans réseau local (`public`) | un jeton Bearer, gardé le temps d'un dépôt |
| `GET /images/<nom>/json` | Docker, sur la socket | — | `RepoDigests` |

## Comment la fin de support se lit

Le constat sur l'image dit s'il existe plus récent. Il ne dit pas si la
version qui tourne est encore maintenue : c'est une autre question, et une
autre source. Kagu la lit sur endoflife.date, **activée par défaut**
(décidé par Lucas le 12 octobre 2026) ; l'opérateur la coupe sous
Paramètres, et plus rien ne sort. C'est, avec la comparaison des images à
leur registre, ce que Kagu appelle à l'extérieur sans qu'on le lui ait
demandé : la carte des Paramètres le dit.
Elle vaut pour l'image d'un service et pour le système d'une machine. Pour
le système c'est une information seule : aucune commande n'est proposée.
Tant que la source n'a pas été lue (« En attente »), l'en-tête de la machine
se tait sur tous les onglets ; la carte « Support du système » du résumé dit
seule « Lecture en cours ».

| Ce que ça rapporte | Ce que ça coûte |
| --- | --- |
| La fiche d'un service et celle d'une machine disent la branche qui tourne, jusqu'à quand elle est maintenue, et les branches maintenues au-dessus | Une fois par jour, deux au plus, la machine Kagu appelle un tiers, dès l'installation : il voit son adresse et le nom des produits demandés (« postgresql », « traefik », « debian ») |
| Un correctif proposé dans une branche morte se voit comme tel | Ce que la source ne suit pas reste « support inconnu » ; ses dates sont celles d'une base tenue par des bénévoles |

1. **Seule la machine Kagu appelle**, par `internal/fact/lifecycle`. Les
   agents n'appellent rien : la source apprend une adresse, pas la liste des
   machines.
2. Une lecture fait `1 + N` requêtes : la table des identifiants, puis un
   produit par requête, pour les `N` produits des images présentes et des
   systèmes des machines
   (64 au plus : au-delà, les suivants par ordre alphabétique restent
   « en attente »), avec une demi-seconde entre deux. La sortie passe par
   `internal/kit/egress`, comme les canaux d'alerte.
3. **La cadence** : une lecture par jour, **deux au plus**. Jamais deux
   lectures à moins de douze heures. La seconde ne sert qu'à rejouer un
   essai raté, ou à lire le produit d'un service ou d'une machine arrivés
   depuis. La boucle regarde chaque heure s'il est l'heure de lire ; ce
   regard ne sort pas de la machine. Rallumer le réglage lance une
   lecture aussitôt. Le prix : un nouveau service attend jusqu'à douze
   heures son support, un essai raté aussi.
4. **Du dépôt au produit** : la source publie des identifiants
   `pkg:docker/library/postgres` ; Kagu compare le dépôt de l'image,
   sans l'hôte du registre. Un dépôt absent de cette table : « support
   inconnu ». Aucune correspondance n'est devinée.
   **Du système au produit** : l'agent nomme son système comme
   os-release (« Debian GNU/Linux 12 ») ; une table courte de
   `internal/fact/lifecycle/system.go` relie ce nom à un produit (Debian,
   Ubuntu, Alpine, Rocky, AlmaLinux, Fedora, CentOS, RHEL, Oracle, Amazon,
   openSUSE Leap, SLES, Linux Mint). C'est la seule correspondance tenue
   ici : la source n'en publie pas. Un système absent de la table :
   « support inconnu ». Proxmox VE se présente comme Debian : c'est le
   support de sa base qui est dit.
5. **Du tag à la branche** : les nombres en tête du tag, du plus précis au
   plus large : `16.4` est de la branche `16`, `v3.1.4-alpine` de la `3.1`.
   `latest`, ou un tag sans version : « branche inconnue ».
6. **Fin de support** : la source le dit, ou la date de fin est passée. La
   date compte aussi parce qu'une lecture gardée vieillit, et la date non.
7. **Vers quoi monter** : les branches maintenues au-dessus de celle qui
   tourne, les quatre plus proches, avec leur dernière version et leur date
   de fin.
8. **Une panne de la source ne casse rien** : la lecture précédente reste
   affichée, l'essai se rejoue douze heures après. Un produit qui ne répond pas
   garde ses branches et leur date de lecture ; au-delà de 30 jours, sa
   fiche dit que ces dates ont pu changer. Un produit que la source annonce
   sans l'avoir (404) n'est pas une panne : « support inconnu ».
9. **Aucune alerte, aucun compteur** : une pastille sur la fiche du service,
   dans la carte « Mise à jour de l'image », sous un trait, et sur le
   résumé d'une machine, sous son système. Les listes ne la portent pas
   encore. `GET /api/machines` et `GET /api/machines/{id}` portent
   `lifecycle` quand le réglage est activé. `GET /api/containers/{id}` porte `lifecycle` quand le
   réglage est activé, et rien sinon.
10. **Le réglage** : `GET`/`PUT /api/settings/lifecycle`, la clé
    `lifecycle_disabled` de la table `settings` (à 0 : activée). La carte
    « Fin de support » des Paramètres dit ce qui sort, la date de la
    dernière lecture, ou qu'elle a échoué, et porte le bouton « Couper ».

| Ce que la machine Kagu demande | Ce qu'elle en garde |
| --- | --- |
| `GET https://endoflife.date/api/v1/identifiers/purl/` | les identifiants `pkg:docker/…` : dépôt → produit ; réponse bornée à 4 Mio |
| `GET https://endoflife.date/api/v1/products/<produit>/` | par branche : nom, maintenue, fin de support, date de fin, dernière version ; réponse bornée à 1 Mio, 200 branches au plus |

**Le système d'une machine reste à jour** : l'enrôlement le note, puis
l'agent le redit à chaque ouverture du flux, par l'en-tête
`Kagu-Agent-OS`. Une montée de version se voit au redémarrage de
l'agent, sans ré-enrôler. Un agent plus ancien ne le redit pas : la
machine garde le système de son enrôlement.

Ce que Kagu n'envoie jamais : un nom de service, un tag, une
empreinte, un nom de machine, une version de système. Ce que la fin de support n'est pas : une
recherche de failles. Une branche maintenue peut porter une CVE non
corrigée ; une branche morte en porte sûrement qu'on ne corrigera plus.

## Comment une cible est sondée

La page qui les montre s'appelle **Disponibilité** (`/disponibilite`, `en` :
« Uptime »), comme sa tuile de la vue d'ensemble et l'onglet de la machine
(`/machines/{id}/disponibilite`) : un moniteur de disponibilité et de
certificats, sans gestion de noms de domaine. Elle s'appelait « Domaines » ;
`/domaines/…` et l'onglet `domaines` renvoient à la nouvelle adresse, chemin et
query gardés.

Une sonde vérifie qu'une URL ou qu'un port répond, à intervalle régulier.
Elle ne naît que de l'interface : aucun label, aucune découverte. C'est
**l'agent de la machine qui la porte** qui l'exécute ; la machine Kagu
voit la cible depuis l'extérieur (c'est aussi celle d'une sonde sans
`runner` dans le fichier de l'annuaire), l'agent de la machine du service
la voit depuis l'intérieur, ce qui marche derrière un NAT. Le formulaire
propose la première machine de la liste.

1. L'opérateur crée la sonde : un nom, un type (HTTP ou TCP), une cible,
   une machine, un service de l'annuaire facultatif, un intervalle, un délai et deux
   seuils. Venue d'une fiche de service, elle arrive pré-remplie sur le
   premier port publié. La sonde est « Nouveau » : rien n'est su tant
   qu'aucun essai n'est revenu.
2. Le serveur pousse à cette machine **le jeu complet de ses sondes**, sur
   le flux déjà ouvert, à chaque changement et à chaque connexion. Le jeu
   remplace le précédent ; une sonde en pause n'y est pas. Une machine
   hors ligne le reçoit en revenant. Une file de commandes pleine (16 en
   attente) le dit au journal et le jeu repart dans les 30 s. La machine
   Kagu reçoit le sien sans passer par le réseau : c'est son rôle
   d'agent.
3. L'agent tient une goroutine par sonde. Une sonde part tout de suite,
   puis suit son intervalle ; une sonde dont rien n'a changé garde sa
   goroutine et son horloge quand le jeu est repoussé.
4. La sonde résout le nom elle-même, écarte les adresses de **lien-local**
   (dont `169.254.169.254`, celle des métadonnées d'hébergeur, qui livre
   les identifiants de l'instance) et les trois adresses de métadonnées qui
   n'en sont pas, `fd00:ec2::254` (AWS en IPv6), `fd20:ce::254` (Google Cloud,
   VM IPv6 seules) et `100.100.100.200` (Alibaba Cloud), **toujours**, puis compose vers l'adresse retenue :
   ce que le nom répondrait au deuxième appel ne change pas la
   destination. **Le réseau local dépend du droit `probe.lan`** de l'agent
   (`egress.DialWith`) : boucle locale, adresses privées (RFC 1918 et
   `fc00::/7`), `fec0::/10`, partagée `100.64.0.0/10` (Tailscale), adresse non
   spécifiée (`0.0.0.0`, `::`, que Linux compose vers la boucle) et leurs
   formes IPv4 écrites en IPv6 (`::ffff:10.0.0.1`). Une IPv4 cachée dans
   `64:ff9b::/96`, `64:ff9b:1::/48` (NAT64) ou `2002::/16` (6to4) est extraite
   et jugée comme elle : lien-local ou métadonnées, toujours refusée ; privée,
   soumise au droit. Le droit est demandé à la
   politique une fois par sonde (« La politique de l'agent »), et le vérificateur l'applique
   à **toute** composition : la requête, chaque redirection suivie, le TCP et
   la poignée de main TLS (y compris la poignée de main nue d'une chaîne
   refusée). Sans lui, chaque adresse résolue du réseau local est sautée ; s'il
   ne reste rien, l'essai est « Hors ligne » avec le motif `lan` : un nom DNS
   qui résout vers une adresse privée est refusé comme cette adresse. Un tel
   essai **suspend** la sonde (point 9) et l'agent note `probe.lan` dans ses
   droits en attente (« Les droits en attente »). Le
   serveur, lui, garde le réseau local ouvert pour ce qu'il compose
   (alertes, e-mail, registres : un ntfy du réseau local est l'usage voulu).
5. Une sonde HTTP envoie un GET, HEAD ou POST — jamais une méthode qui
   écrit —, lit au plus 64 Kio du corps, et juge le code reçu puis le
   texte attendu. Une sonde TCP ouvre la connexion et la referme.
6. **Un certificat refusé n'est pas une panne.** Quand la requête HTTPS
   échoue sur la chaîne, la sonde ouvre une poignée de main nue pour
   savoir si l'hôte répond et lire ce qu'il présente : **la requête n'est
   jamais rejouée**, rien de ce qu'elle portait ne part vers un pair non
   vérifié. L'essai est alors **dégradé** : un succès partout où cela
   compte, l'uptime n'en est pas entamé, seul l'état change.
7. Les essais attendent dans un tampon en mémoire et partent dans le corps
   du signal, section `probes`. Après une reconnexion, ce qui attendait est
   marqué **rejoué** : le serveur l'écrit dans l'histoire, mais ni l'état,
   ni les compteurs, ni le direct n'y voient du neuf.
8. Kagu refuse en bloc un rapport hors de mesure (plus de 512 essais,
   une date à plus de cinq minutes dans le futur ou plus vieille que le
   brut gardé, une durée négative, un code hors de 100 à 599, un motif
   inconnu) ; le signal de vie compte quand même. Une sonde que la machine
   ne porte plus est ignorée, ses essais avec. Un essai déjà en base,
   rejoué, tombe sur la même clé et ne compte pas deux fois.
9. L'état ne bascule **qu'au seuil atteint** : trois échecs de suite par
   défaut pour passer Hors ligne, deux succès pour revenir. Quatre
   exceptions : le premier essai fixe l'état tout de suite, parce qu'une
   sonde qui répond n'a pas à rester « Nouveau » ; Dégradé et En ligne
   sont deux nuances d'un même succès et passent de l'une à l'autre sans
   seuil ; une sonde en pause ne bouge pas, même si un essai parti avant
   la pause arrive après ; un essai que l'agent n'a pas eu le droit de faire
   (motif `lan`, `probe.Reason.MissingRight`) la **suspend** tout de suite
   (`suspended`, « Suspendue — droit retiré », migration `058`), quel que
   soit son état. Un retrait voulu par root n'est pas une panne : aucune
   alerte (ni panne ni certificat : `probe.Status.SaysNothingOfTarget`),
   rien à traiter, la page de statut ne la compte pas, et son certificat sort
   des comptes. Le serveur continue de la confier à l'agent : le premier essai
   sans ce motif (le droit est revenu) fixe l'état tout de suite, comme un
   premier essai. La sonde n'est jamais effacée (TU-15). Sa fiche dit le droit
   qui manque, sa machine et la ligne constante `grant --pending` (`fix` de
   `GET /api/probes/{id}`, `rightFixJSON`). Les essais suspendus restent dans
   l'histoire : l'uptime les compte comme des échecs.
10. Toutes les 5 min, le rollup réécrit chaque jour UTC **entièrement**
    couvert par le brut, en une instruction par jour. Le jour que la
    rétention entame n'est pas rejoué : il a déjà été agrégé quand il
    était entier. Pas de curseur : un redémarrage ou un rattrapage se
    corrige seul. La purge, au départ puis une fois par jour, efface les
    essais de plus de sept jours et l'agrégat de plus d'un an.

| Fenêtre | Table lue | Pourquoi |
| --- | --- | --- |
| 24 h | `probe_results` | Le brut est gardé sept jours, strictement plus longtemps |
| 7 j, 30 j, 90 j | `probe_days`, puis `probe_results` | L'agrégat garde des comptes, pas un pourcentage : les jours s'additionnent. L'agrégat dit les jours que le brut ne couvre plus en entier ; le brut dit tous les suivants, du premier jour que sa rétention couvre entièrement (celui où le rollup commence) jusqu'à maintenant. La frontière ne dépend pas du retard du rollup : un essai pas encore repris compte déjà, un jour n'est lu que d'un côté, et « 24 h » n'a jamais plus d'essais que « 7 j » |

Le serveur rend des faits : des essais et des succès, jamais un
pourcentage ; le navigateur divise, et affiche un tiret quand la fenêtre
est vide, jamais un zéro qui ferait croire à une panne. Les motifs d'échec
voyagent en un mot d'une liste fermée (`timeout`, `refused`, `dns`,
`unreachable`, `address`, `status`, `body`, `redirect`, `tls_untrusted`,
`tls_expired`, `tls_hostname`, `lan`, `agent_refused`), que le front traduit : le navigateur ne lit
jamais le texte d'une erreur Go.

Une machine porte 64 sondes au plus ; au-delà, la création est refusée avec
la clé du catalogue. Le compte et l'insertion se font sous un même verrou :
deux créations simultanées ne passent pas toutes deux sur la dernière
place, et il en va de même des composants, des canaux et des jetons d'API.
L'intervalle va de 30 s à 24 h, le délai de 1 s à 30 s sans dépasser
l'intervalle. Le service surveillé, quand il est donné, est un **service de
l'annuaire**, sur n'importe quelle machine : il doit exister, sinon la
création est refusée (`probe.service_invalid`, 422), jamais en erreur
interne. Le lien est en `restrict` : le service ne se supprime pas tant qu'une
sonde le vise. La sonde qui sonde de l'extérieur un service d'une autre
machine est le cas courant.

**Ce que l'agent rejuge.** La commande `probes` n'est pas signée : l'agent ne
fait pas confiance au jeu reçu plus qu'à un formulaire. Avant de l'appliquer,
il rejoue sur chaque tâche les bornes que le serveur applique à la création
(`probe.Task.Validate`, qui partage avec `Definition.Validate` la méthode, le
code et le texte attendus) : un genre `http` ou `tcp` ; une cible lisible, de
512 caractères au plus, sans espace ni saut de ligne, **sans identifiants** et
sans IP littérale interdite (lien-local, métadonnées) ; un intervalle de 30 s
à 24 h ; un délai de 1 s à 30 s ; une méthode `GET`, `HEAD` ou `POST` en
majuscules ; un code attendu lisible ; un texte attendu de 200 caractères au
plus. Un zéro vaut le défaut, comme avant (le serveur envoie toujours ces
champs remplis). Il écarte aussi un identifiant vide, de plus de 64
caractères ou déjà vu, et tout ce qui dépasse 64 sondes, dans l'ordre reçu.
Aucune résolution de nom dans ce contrôle : un nom qui résout vers une
adresse interdite reste refusé à la composition (point 4). Ce que l'agent
écarte, il le dit : un `WARN probe refused by the agent` par tâche (identifiant,
genre, **hôte** de la cible, jamais la cible entière, une URL pouvant porter
un jeton, et la raison, la clé de l'erreur du serveur), huit au plus puis un
compte ; `INFO probes assigned` porte `count` (reçues) et `refused`
(écartées). **Un refus se lit sur la sonde** : pour chaque tâche écartée dont
l'identifiant a la forme d'un identifiant (ni vide, ni de plus de 64
caractères, ni celui d'une tâche gardée, ni déjà vu), l'agent livre **un
essai ordinaire** « Hors ligne », motif `agent_refused`, daté de
l'assignation, **une fois par assignation** (pas à chaque intervalle), au plus
64 : un serveur qui pousse dix mille tâches fausses n'en fait pas dix mille.
Le serveur l'écrit comme n'importe quel essai (aucun champ de protocole de
plus) : la sonde passe « Hors ligne · refusée par l'agent », l'alerte de sonde
suit les règles de seuils, et le journal de l'agent dit pourquoi. **Le réseau
local** n'est plus ouvert d'office : il suit le droit `probe.lan` (point 4).
Reste qu'**avec** le droit, un serveur compromis peut faire sonder le réseau
local de la machine ; c'est le prix du droit, que l'opérateur décoche pour
les machines où il ne le veut pas.

**La cible n'accepte pas d'identifiants.** `https://user:mot@hôte`, ou
`https://user@hôte`, est refusé à la création, à l'édition et par le fichier
de l'annuaire (`probe.target_credentials`, 422) : ce n'est pas pris en charge
pour l'instant, faute de pouvoir les garder chiffrés ; ils finiraient en clair
dans la base et dans l'export, qui va dans Git. Une sonde créée avant ce refus
qui en porte passe **en pause au démarrage** de `serve`, avec une ligne `WARN`
(identifiant, nom, machine, cible masquée `user:…@hôte`), redite à chaque
démarrage tant que la cible n'a pas changé. La reprendre est refusé avec la
même clé ; l'éditer demande une cible sans identifiants. Le masque
`user:…@hôte` reste sur toutes les sorties, pour ces sondes et pour
l'historique (alertes passées).

**Une sonde s'édite sur place.** `PUT /api/probes/{id}` remplace la
définition entière, comme la création la donne : un champ omis prend sa
valeur par défaut, et tous les refus de la création reviennent, avec leur
clé. L'identifiant, la date de création et l'histoire (`probe_results`,
`probe_days`) restent. Ce qui change décide de ce que la sonde garde :

| Ce qui change | État et compteurs | Certificat |
| --- | --- | --- |
| Le nom, le service, l'intervalle, les seuils | gardés | gardé |
| La méthode, le code attendu, le texte attendu, les redirections, le délai | remis à zéro | gardé : la cible est la même |
| Le type, la cible, la machine, la poignée de main TLS | remis à zéro | effacé, relu au premier essai |

*Remis à zéro* : l'état repasse à « Nouveau » (une sonde en pause reste en
pause), les compteurs à 0, et `revised_at` prend l'instant de l'édition
(colonne **en millisecondes**, vide tant que la sonde n'a jamais été
révisée).
L'écriture est une seule instruction qui ne relit pas l'état : un essai qui
arrive pendant l'édition ne se perd pas. Deux onglets qui éditent la même
sonde ou la même tâche : le dernier enregistrement gagne, comme pour les
canaux.

**Les essais de l'ancien réglage.** Un essai déjà parti quand l'opérateur
édite arrive après l'édition, mesuré sur l'ancienne cible. Deux gardes
l'empêchent de fausser l'état tout juste remis à zéro : le rapport est
jugé sur `revised_at` — un essai pris avant lui va dans l'histoire sans
toucher l'état ni les compteurs, comme un essai rejoué —, et l'écriture de
l'état ajoute `revised_at IS ?` (celui lu avec la sonde) : un signal lu
avant l'édition n'écrase pas ce qu'elle a remis à zéro, et la sonde lue
dans cet état n'est pas montrée au moteur des alertes (l'écriture rend celles
qu'elle a vraiment écrites). La garde compare à la milliseconde l'instant de
l'essai, daté par l'agent, et celui de la révision, daté par le serveur : elle
vaut ce que valent leurs horloges. **Un agent en retard voit son premier essai
après l'édition compter pour l'histoire seulement** ; **un agent en avance date
« après » un essai de l'ancien réglage, qui fixe alors l'état** depuis
« Nouveau » (le suivant le corrige). Le fil vers l'agent ne change pas :
l'essai ne porte pas le numéro de la révision.

**Changer de machine.** Les deux machines reçoivent leur jeu à jour, l'ancienne
sans la sonde, la nouvelle avec ; le plafond de 64 sondes compte sur la
nouvelle, sous le même verrou que la création (`probe.too_many`). Le service
rattaché doit tourner sur la nouvelle machine, sinon `probe.service_invalid` :
il se détache d'abord. **Les alertes** : une remise à zéro montre la sonde
« Nouveau » au moteur, qui lève tout ce qu'elle avait ouvert ; sans remise à
zéro, il voit l'état d'avant et ne fait que renommer l'alerte ouverte, sans
rien notifier.

## Comment un certificat est jugé

Un certificat n'est pas un objet de Kagu : c'est **un fait de la
sonde**. Aucune liste à tenir, aucune cadence de plus, aucun écran de
création. Surveiller l'échéance d'un domaine, c'est créer une sonde
dessus ; une sonde HTTPS en voit un sans qu'on demande rien, et une sonde
TCP en voit un quand on lui demande la poignée de main — ce qui couvre un
port chiffré qui ne parle pas HTTP, SMTP ou IMAP.

1. **Qui vérifie** : la machine qui porte la sonde, la même qui sonde, avec
   les autorités qu'elle connaît. Le serveur ne juge jamais une chaîne à sa
   place : il ne l'a pas vue.
2. **Quand** : à chaque essai, à la cadence de la sonde. Même quand la
   requête vient d'aboutir, la chaîne et le nom sont revérifiés : tenir
   pour vrai ce qu'on n'a pas vérifié, c'est ne jamais voir une chaîne
   cassée.
3. **Ce qui est vérifié, séparément** : que la chaîne remonte à une
   autorité connue de cette machine, dates comprises ; que le certificat
   couvre le nom demandé. Les deux ne se déduisent pas l'un de l'autre —
   une chaîne impeccable peut servir le mauvais domaine.
4. **Ce qui est lu sans rien demander** : l'agrafe OCSP que la cible remet
   pendant la poignée de main. **Aucun répondeur n'est contacté.** Ce qui
   n'est pas agrafé n'est pas su, et se dit en ne disant rien. Une agrafe
   périmée ne prouve plus rien : elle vaut « sans réponse exploitable ».
5. **Ce qui est stocké** : le dernier certificat vu, et lui seul. Pas
   d'historique des vérifications, pas de chaîne complète. Un
   renouvellement se reconnaît au changement d'empreinte, l'âge se lit sur
   la date de début. Un essai qui ne voit rien n'efface pas ce qu'on
   savait : une coupure ne fait pas disparaître ce que la cible sert.
6. **Une autorité interne** se déclare par `-ca-file` sur l'agent de la
   machine qui sonde (la clé `ca_file` de `config.toml` n'existe plus :
   `serve` ne sonde rien) : le paquet PEM s'**ajoute** au magasin du
   système, il ne le remplace pas, donc les autorités publiques continuent
   de marcher. Un chemin faux, un fichier illisible ou un PEM sans
   certificat **arrêtent le démarrage** — sans quoi `crypto/x509` rendrait
   un magasin vide sans une ligne de journal, et toutes les chaînes
   deviendraient « autorité inconnue ». À poser sur **chaque machine qui
   sonde**, la machine Kagu comprise.

**L'échéance et la confiance sont deux faits, jamais fusionnés.** Un
certificat d'autorité interne, ou qui couvre le mauvais nom, garde une date
parfaitement lisible — et c'est justement le cas où l'opérateur se fait
avoir. L'interface les montre côte à côte : une pastille pour l'échéance,
une pour la confiance quand il y a un doute, et jamais l'une à la place de
l'autre.

| État | Ce qu'il dit | Seuil |
| --- | --- | --- |
| Valide | L'échéance est loin | plus de 30 jours |
| À renouveler | L'échéance approche | 30 jours, puis danger à 7 |
| Expiré | L'échéance est passée | — |
| Non vérifié | La chaîne ne remonte à aucune autorité connue de la machine qui sonde, ou le certificat ne couvre pas le nom demandé | — |
| Révoqué | L'agrafe dit que l'émetteur l'a révoqué avant son échéance | — |

Les seuils sont ceux du produit, tenus à un seul endroit et servis au
navigateur par `/api/session` : le compteur de la vue d'ensemble et la
couleur d'une ligne basculent sur le même chiffre. Le serveur rend des
faits — des dates, deux booléens, un mot pour l'agrafe — et compte ce qui
approche ; l'état, la couleur et les jours restants se font dans le
navigateur. Les jours restants s'arrondissent **vers le haut** : douze
heures font encore un jour, et ce qui est passé s'arrondit vers le bas,
pour que « 1 jour » et « −1 jour » ne se confondent jamais.

**Une sonde dégradée et un certificat expiré ne se contredisent pas** : la
sonde parle de disponibilité, le certificat parle de confiance. Le service
répond parfaitement ; on ne peut simplement plus prouver à qui on parle.
C'est pourquoi un certificat refusé laisse l'uptime intact. Et une chaîne
refusée **parce que** le certificat est expiré ne se compte pas deux fois :
« Expiré » le dit déjà.

Une sonde en pause ou suspendue ne compte pas : elle ne regarde plus, ou
n'en a plus le droit, et ce qu'elle a vu ne dit plus rien de la cible.

## Comment l'adresse d'un service se vérifie

Une adresse est un **hôte et un chemin**, uniques sur toute l'installation
(R-D5-2 : `UNIQUE(host, path)` en base en est le seul juge). À l'écran l'objet
s'appelle **Adresse** (R-D5-10), onglet « Adresses » de la fiche du service.
`kind` : `routed` (Kagu écrit la route : « La route d'un service ») ou `checked`
(la route est tenue ailleurs, Kagu la vérifie seulement). Le verdict est une
lecture : il n'écrit rien sur une machine.

**La migration `065`** donne une adresse `checked` à chaque `public_url` non vide
(hôte en minuscules sans son port, chemin repris, `/` s'il manque). Un hôte et un
chemin n'ont qu'un service : la plus ancienne déclaration prend l'adresse,
l'autre garde sa `public_url` et paraît « à traiter » (`address_unmigrated`).
**`public_url` n'est plus écrite** : elle n'est plus un champ de la définition d'un
service (`ServiceDefinition`), donc ni le plan du manifeste, ni son diff, ni ses
signaux ne la portent. À la création le service naît sans ; à l'édition, la valeur
d'avant la 065 reste. Elle reste **lue** : fiche, export (qui l'écrit encore),
déduction des routes, genre `address_unmigrated`. **Reçue, elle est refusée**
(`directory.public_url_not_written`, T07-13) : par un fichier, par l'API de la
personne, par un jeton (avant toute demande déposée, donc rien à confirmer). Une
seule règle, `directory.CheckPublicURLNotWritten` : vide, ou égale à celle que la
base garde, elle passe (un export renvoyé tel quel, un aller-retour de la fiche) ;
toute autre valeur est refusée, sur un service neuf aussi. Le corps de l'API garde
le champ `public_url` (le formulaire envoie `""`).

**Un hôte, un service ; l'hôte de l'interface réservé** (R-D5-16, R-ADR-8, T07-05).

| Quoi | Où | Dit |
| --- | --- | --- |
| **Forme d'un hôte** | `shape.CanonicalHost` (`internal/kit/shape/host.go`), la seule | port et crochets retirés, minuscules, un point final retiré, labels RFC 1123, 253 octets, **ASCII seul** ; `""` pour ce qui n'est pas un hôte. `host.go` du serveur (`knownHost`), `machine.IsHostname`, `directory.AddressOfURL` et la configuration s'y fondent ; `TestOneDefinition_HostForm` refuse une autre écriture |
| **Juge d'une adresse** | `directory.JudgeAddress`, le seul | forme (`address.host_invalid`, `address.path_invalid`), puis **hôte de `public_url`, quel que soit le chemin** (`address.host_reserved`, 409). Une personne, un jeton et, plus tard, `apply` passent par lui |
| **Hôte tenu par un autre service** | `address_hosts.host`, clé primaire | `address.host_taken`, 409. La base juge, jamais un `SELECT` avant l'écriture : deux ajouts du même nom n'ont qu'un gagnant. `CheckAddress` le lit d'avance, pour qu'un jeton ne dépose pas une demande qui échouera |
| **Verbes** | `service.address.add` (`POST …/services/{id}/addresses`, corps `host`, `path`), `service.address.remove` (`DELETE …/addresses/{address}`) | écriture en base seule : l'adresse est `checked` ; aucun geste ne crée encore une adresse `routed` (son unité et son port), seule à partir avec l'ordre (« La route d'un service »). `add` est **borné** (R-D5-16) : par jeton, de **niveau 1** pour un hôte strictement sous le domaine de base de la machine du service (labels entiers : `evilapps.example.org` n'est pas sous `apps.example.org`, le domaine lui-même non plus), de **niveau 2** sinon ou sans domaine de base ; le niveau se juge avant la demande (`shape.IsBelow`) ; le refus de nom vient **avant** la demande |
| **Nom accentué** | — | refusé : il s'écrit en `xn--` (le proxy reçoit le `Host` du navigateur en punycode). Une `public_url` non ASCII ou avec `user@` est refusée au chargement de la configuration |

Le coût : un nom accentué se saisit en `xn--`. Brancher `idna` plus tard
n'ajoute qu'une conversion dans `shape.CanonicalHost`, sans toucher un appelant.
Le texte du refus `address.host_taken` ne nomme pas le service qui tient le
nom : un jeton à portée limitée ne lit pas le nom d'un service hors de sa portée.

**La migration `070`** remplit `address_hosts` depuis `service_addresses` : le
service le plus ancien prend l'hôte (forme canonique). Le service qui perd le
nom perd la ligne que sa `public_url` lui avait donnée, garde sa `public_url`
et paraît « à traiter » (`address_unmigrated`). Un hôte **sans forme canonique**
(non ASCII, écrit tel quel par la `065`) a le même sort : il n'entre pas dans
`address_hosts`, sa ligne s'en va (ARB-58). Une adresse **sur l'hôte de
l'interface** (née de la `065`) n'est jamais retirée : `serve` lit l'hôte de
`public_url` au démarrage et la liste « à traiter » la montre (`address_on_interface`)
jusqu'au geste d'une personne.

**Sortir de « Adresses de services à reprendre »** (ARB-84, FIX-ARB84-PUBURL).
Un service dont la `public_url` n'est reprise par aucune adresse a un geste sur
sa fiche (bloc sous les alertes de l'onglet Vue) : `service.public_url.settle`
(`POST …/services/{id}/actions/settle-public-url`), **niveau 3**, fermé aux jetons
(403), il efface une valeur que rien ne garde. Une seule fonction,
`directory.SettlePublicURL` ; la liste « à traiter » dit s'il y a quelque chose à
régler (`ListUnmigratedAddresses`, une seule définition), le juge d'adresse
(`CheckAddress`) dit lequel des deux :

| Résultat | Quand | Effet |
| --- | --- | --- |
| `take` | l'hôte de la `public_url` se lit (`AddressOfURL`), n'est pas celui de l'interface et personne d'autre ne le tient | une adresse `checked` (hôte et chemin) est ajoutée, puis la `public_url` s'efface |
| `clear` | illisible (non ASCII), tenu par un autre service ou réservé à l'interface | la `public_url` s'efface seule |

Rien à régler : `409 directory.public_url_settled`. La fiche rend
`public_url_settlement` (`take`, `clear`, vide) : l'écran nomme le geste sans le
recalculer. Le journal (`service.public_url_settle`) garde le résultat, l'hôte et
le chemin quand ils se lisent, **jamais la valeur brute** (elle peut porter des
identifiants). Le coût : la valeur d'avant les adresses est perdue pour de bon, et
la déduction des routes (`DeduceRoutes`) ne la voit plus ; un nom accentué n'est
pas converti en `xn--` par Kagu (il s'efface : on ajoute ensuite l'adresse en `xn--`).

**`apply` et le champ `addresses`** (T07-13). Le fichier porte, par service,
`addresses` : une liste de `host` et `path` (le chemin vide est `/`). La clé dit
**toutes** les adresses du service (`addresses: []` les retire toutes) ; sans la
clé, elles restent telles quelles. L'export l'écrit, l'hôte puis le chemin.

| Quoi | Où | Dit |
| --- | --- | --- |
| Juge | `directory.JudgeClaim`, qui prend `JudgeAddress` | la forme, l'hôte de l'interface (`address.host_reserved`), puis un hôte tenu par un autre service (`address.host_taken`) ; le plan ne juge aucun nom lui-même (`TestOneDefinition_*`) |
| Hôtes tenus | `Current.Addresses` | les hôtes de **la base** ; chaque adresse du fichier s'y ajoute, dans l'ordre du fichier : de deux services neufs sur un même hôte, le premier le prend, le second est refusé |
| Écriture | `AddAddress`, `RemoveAddress` du domaine | les retraits d'abord (ils libèrent leur hôte), puis les ajouts ; un service neuf est créé avant ses adresses ; un service dont seules les adresses changent n'est pas réécrit |
| Garde | `guardAddresses` | les adresses relues avant l'écriture : si elles ont bougé depuis le plan, rien ne s'écrit (`manifest.plan_changed`) |
| Signal | `manifest.warn_address` | une adresse **ajoutée** hors du domaine de base de la machine du service (`HostUnderBaseDomainOf`, le juge de R-D5-16) ; sans domaine de base, toute adresse l'est |

Un refus d'adresse refuse tout le fichier : rien ne s'écrit. **Coût** : un hôte que
le fichier retire à un service ne passe pas à un autre dans le même fichier (le plan
juge contre la base) ; il faut deux passages. La route fixe de l'interface
(`priority`, T07-11) et le refus `route_host_reserved` de l'agent (« La route
d'un service ») ne sont pas ici.

**Le verdict**, trois lignes (R-ADR-4), chacune avec son ton (`ok`, `warn`,
`danger`, `idle` : pas essayée) et, quand elle n'est pas bonne, la phrase de ce
qu'il reste à faire (une clé de catalogue et ses arguments : le serveur dit, le
front écrit) :

| Ligne | Qui la juge | Bon | Pas bon |
| --- | --- | --- | --- |
| Nom | `directory.AddressChecker` (le DNS de la machine Kagu) | résout vers une adresse **publique** de la machine (`machines.address`, filtrée par `machine.IsPublicAddress`) | ne résout pas : `danger`, phrase de l'enregistrement à poser (« Le domaine de base d'une machine »), **aucune connexion** ; résout ailleurs, ou machine sans adresse publique connue : `warn`, jamais rouge ; résout vers `egress.Forbidden` ou `egress.Private` (boucle locale, pont Docker, réseau local, lien-local) : `danger`, aucune connexion |
| Certificat | `tlsinspect.Inspect`, **sans** le droit au réseau privé | reconnu, à plus de 30 j (`probe.CertificateWarning`) | à moins de 30 j : `warn` ; expiré, non reconnu, injoignable (cause de `tlsinspect`) : `danger` |
| Réponse | `probe.Checker.Check`, GET, redirections suivies, sans le droit `probe.lan` | `2xx` | une raison fermée de `probe` : `danger` ; une chaîne refusée alors que l'hôte répond : `warn` |

- **La garde de sortie** (R-D5-11, seconde moitié) : le verdict ne joint jamais
  la boucle locale ni un pont Docker, quoi que la machine porte. La vraie garde
  est `egress.DialWith(…, false)`, appliquée par chacun des deux moteurs ; la
  ligne Nom la dit avant, pour que la raison soit lisible. Le nom est résolu trois
  fois (Nom, Certificat, Réponse) : un nom à TTL court peut répondre « publique »
  à la première et « boucle locale » à la suivante, la ligne Nom dit alors « bon »
  pendant que le certificat dit « interdit », sans que rien soit joint.
- **Le serveur sonde depuis sa machine** : une adresse joignable seulement du
  réseau de la machine du service est « injoignable » vue de `serve`.
- **Le texte d'un tiers** : un seul champ du verdict (`answer.received`, le
  sujet du certificat présenté) porte du texte reçu ; il passe par
  `untrusted.Strip` puis `Bound`, jamais dans une raison ni une phrase. Il
  sort par la fiche et par « Vérifier », deux routes fermées aux jetons ; la
  forme marquée `{"untrusted": true, "source": "probe_response", …}` naît avec
  T11-02 (ARB-28).
- **Quand** : après chaque déploiement ou montée réussis (`action.Record` dit
  `ServiceDeployed` à l'annuaire, qui juge comme un travail de `serve` : il porte
  son contexte, `serve` l'attend avant de fermer la base, et un arrêt n'écrit
  aucun verdict), toutes les 30 minutes
  (`directory.WatchAddresses`, au démarrage aussi), et sur « Vérifier ». Le
  dernier relevé écrase le précédent (`address_verdicts`, une ligne par adresse).
- **Lecture** : `GET /api/directory/services/{id}` porte `addresses[]` (`id`,
  `host`, `path`, `kind`, `verdict`, nul tant que rien n'est relevé) ; la liste
  des services, que les jetons lisent, ne les porte pas.
  `POST /api/directory/services/{id}/addresses/actions/check` refait le verdict et
  le rend. **Session seule**, hors du registre des verbes : une lecture par POST
  (`service.address.check`), fermée aux jetons dans `readsClosedToTokens` (49
  lectures, ARB-28, ARB-49) jusqu'à T11-01, qui l'inscrit au niveau 0.
- **L'état d'une adresse** a une seule définition : `Verdict.Tone`, le ton de sa
  pire ligne (`idle` si rien n'a été essayé) ; `Verdict.IsBad` (rouge) en tire
  « en défaut ». L'API rend `tone` sur chaque adresse, la liste « à traiter »
  (`address_bad`, voir « Comment la liste « à traiter » se lit ») filtre par
  `IsBad`, l'écran affiche sans recalculer. Une ligne « pas essayée » (`idle`)
  n'arrive que sous un nom rouge : ne résout pas, ou résout vers une adresse que
  {product} ne joint jamais.

## Le domaine de base d'une machine

Une machine peut porter un **domaine de base** (`apps.example.org`) et un **nom
public** (`vps-1.example.org`) : `machines.base_domain` et `machines.public_name`
(migration `071`), vides par défaut. Kagu n'écrit jamais dans une zone DNS : il
dit l'enregistrement à poser et vérifie.

| Quoi | Comment |
| --- | --- |
| Poser | `PUT /api/machines/{id}/base-domain` (`machine.base_domain.set`) et `PUT /api/machines/{id}/public-name` (`machine.public_name.set`), cible la machine, ouverts aux jetons. `machine.base_domain.set` est de **niveau 2** par jeton : une demande, une personne confirme ; sans inverse ; l'audit garde l'ancienne valeur (`machine.base_domain`, détail `previous`, ARB-51). `machine.public_name.set` est de niveau 1, l'inverse de lui-même avec l'ancienne valeur (`machine.public_name`, détail `previous`). Vide : retire. Redire la même valeur n'écrit rien |
| Forme | `machine.ParseBaseDomain`, `machine.ParsePublicName` : un nom de domaine ASCII, mis en forme par `shape.CanonicalHost` (majuscules et point final : le même domaine), au moins deux labels, ni adresse IP, ni joker, ni schéma, port ou chemin : sinon `machine.base_domain_invalid` / `machine.public_name_invalid` (422). Un nom accentué s'écrit en `xn--`. Deux écritures du même nom sont le même domaine : `machine.base_domain_taken` (ARB-49, point 6) |
| DNS générique public | Un nom sous `sslip.io` ou `nip.io` (liste fermée de D9, jugée par label entier : `mysslip.io` passe) est l'adresse d'office, niveau 3 : refusé `base_domain.generic_needs_interface` (422), pour le domaine de base **et** le nom public (ARB-49, point 4) |
| Un domaine, une machine | L'index `machines_base_domain` (unique sur la valeur non vide) est le seul juge : le store traduit sa violation en `machine.base_domain_taken` (409), rien n'est écrit (R-D5-23). Le nom public n'est pas unique |
| Adresse proposée | `directory.ProposeAddress` : `<service>.<base>` dans l'environnement principal (`main = 1`) ou pour un service non rangé, `<service>-<env>.<base>` ailleurs, `<projet>-<service>` quand le projet porte un autre nom (R-D5-6) ; rien sans domaine de base. Elle ne compare rien : un hôte pris se refuse à l'écriture (`address.host_taken`, T07-05). Rendue par la fiche d'un service (`proposed_address`) et, pour un service en déclaration, par `GET /api/directory/address-proposal?machine_id=&project_id=&environment_id=&name=` (session seule, `readsClosedToTokens`) |
| Vérifier | `POST /api/machines/{id}/actions/check-base-domain` (session seule, `readsClosedToTokens`) : **une** résolution d'un nom tiré au hasard, `kagu-<ident.New>.<base>`, auquel seul l'enregistrement générique répond ; aucune connexion, rien d'écrit. Valide quand il ne pointe que vers une adresse publique de la machine ; vers ailleurs : `warn` (derrière une box, c'est normal) ; vers `egress.Forbidden`/`egress.Private` : `danger` ; sans réponse : la phrase du générique à poser, CNAME `*.<base>` vers le nom public, sinon A vers l'adresse de la machine. Le domaine se pose d'abord, « Vérifier » lit : l'écran enchaîne les deux en un geste |
| Phrase d'une adresse qui ne résout pas | Avec un nom public : un **CNAME** vers lui, sauf pour un domaine nu, qui n'en admet pas ; sinon un **A** vers l'adresse publique de la machine, ou la phrase de la box sans adresse publique (jamais une adresse privée). « Domaine nu » = le nom porte des NS (`LookupNS` de la bibliothèque standard : `client.example.org`, `client.shop.example.org`, un sous-domaine délégué) ; le DNS muet donne un A, qui vaut partout. Une requête NS de plus, sur le seul nom déjà résolu |
| Écran | La fiche de la machine (bloc « Domaine de base », fenêtre `/machines/{id}/domaine`) ; « Premiers pas » (`base_domain`, faite dès qu'une machine en a un, mène à la fiche de la machine Kagu) ; « Nouveau service » (l'adresse qui sera donnée, ou « Donner un domaine de base ») |

## Comment une page de statut est publiée

Un visiteur ne connaît pas Kagu. **La page est la publication d'un
projet** : un projet est publié quand il a une adresse `/statut/<slug>`
(minuscules, chiffres et tirets ; « api » est réservé), une annonce, une
langue. Son titre est celui du projet (à défaut son nom). Le projet se publie,
se modifie et se dépublie par son assistant (Services › Projets), qui écrit par
`PUT /api/directory/projects/{id}` (`publication`, nul : pas de page) ; le
composant `status` ne fait que lire. Chaque page est servie par le même binaire,
sur le même port, derrière Traefik, sans compte : un bundle à part, sans une
ligne de l'administration, qui lit son slug dans l'adresse. Elle porte les
jetons, la typographie et les pastilles de la direction artistique, sans la
barre latérale, dans la langue que l'opérateur a réglée pour elle (vide :
celle de l'interface) — un visiteur ne choisit pas —, en clair ou en sombre
selon son système. **Une page ne révèle pas les autres** : `/statut` seul mène
à la page s'il n'y en a qu'une (`302`), sinon répond `404`, jamais une liste ;
une adresse inconnue, ou celle d'un projet dépublié, répond `404` comme tout
chemin inconnu.

1. **Un composant** appartient à un projet, choisi à sa création et qui ne
   change plus, a un nom public et regroupe des objets que Kagu
   surveille déjà : une machine, un service, une tâche, une sonde. Le
   certificat n'est pas un objet, c'est un fait de la sonde : rattacher
   une sonde rattache son certificat. Le nom est le seul mot de Kagu
   qui sort en public. **Un projet publié sans composant saisi en montre un par
   service du projet**, nommé comme lui : rien n'est écrit, la liste se lit à
   chaque instantané (ajouter un service au projet ajoute son composant), et
   saisir un premier composant les remplace tous. L'identifiant public d'un
   composant implicite est un condensé du projet et du service, jamais le
   service lui-même.
2. **Son état se dérive** de ses objets, à la lecture, jamais stocké : le
   pire l'emporte. Un objet qui ne dit rien de la cible ne compte pas ;
   un composant dont aucun objet ne compte est **caché du public** et
   signalé à l'opérateur.
   Un service dont la machine n'est pas observée (voir « Comment les
   conteneurs sont suivis ») vaut **Panne** et **compte** : sinon un composant
   fait de ces seuls services disparaîtrait de la page pendant la panne.
   **Parade** à une fausse panne publique (lien Kagu ↔ machine coupé,
   machine saine) : un incident, ou une sonde membre du composant.
3. **L'état global** d'une page est le pire de ses composants visibles. Sans composant,
   la page dit « rien à afficher », jamais « tout fonctionne » à vide.
4. **Un incident** est ce que l'opérateur dit au public : un titre, un
   impact, un fil d'entrées datées qui portent chacune le statut qu'elles
   donnent, et **les objets qu'il vise** (`incident_targets`) : une machine,
   un service déclaré, une tâche ou une sonde, jamais un composant, qui
   n'existe que sur une page. **Un composant est touché si l'un de ses
   membres l'est**, calculé à la lecture, jamais stocké :

   | Cible \ membre | machine | service | tâche | sonde |
   | --- | --- | --- | --- | --- |
   | machine | la même | un service posé sur elle | une tâche rattachée à elle | une sonde de l'un de ses services |
   | service | non | le même | non | une sonde de ce service |
   | tâche | non | non | la même | non |
   | sonde | non | non | non | la même |

   Jamais : la machine qui **lance** une sonde ne la touche pas (une sonde qui
   regarde de dehors reste juste), un service ne touche pas sa machine, un
   objet disparu ne touche rien. **Tant qu'il est ouvert, son impact
   remplace l'état dérivé des composants qu'il touche** : l'opérateur en sait
   plus que la sonde, et dire « maintenance » quand la sonde dit « hors
   ligne » est tout l'intérêt. Résolu, l'état dérivé reprend. Un incident
   peut toucher des composants de plusieurs pages : **chaque page le montre
   réduit à ses propres composants**, jamais le nom de ceux d'une autre. Un
   incident dont les cibles ne touchent plus aucun composant (l'objet
   supprimé, le composant retiré) ne paraît plus sur aucune page, et reste
   dans l'administration. **Un composant sans objet n'est touché par rien** :
   il reste caché du public, même pendant un incident. La migration `005` a
   déplié chaque composant que visait un incident en ses objets (machine,
   service, tâche ou sonde, quel que soit leur genre, chacun une fois) ; un
   incident dont les composants n'avaient aucun objet est resté **sans
   cible** : texte et fil gardés, il ne paraît plus sur aucune page, et ne se
   corrige qu'en lui donnant au moins un objet. Le formulaire choisit des objets, au plus 64, chacun
   une fois (`incident.target_invalid`) ; la fiche dit les objets visés et les
   pages touchées.
5. **Une maintenance** est un incident d'impact « maintenance » avec une
   fenêtre. Planifiée, elle s'affiche sans rien changer ; la boucle la
   passe « en cours » à l'heure du début et la résout à l'heure de la fin,
   en écrivant chaque passage dans le fil. Une fenêtre déjà ouverte à la
   création commence tout de suite ; une fenêtre déjà finie est refusée.
   Une entrée du fil sans message, qui ne change pas le statut, est
   refusée aussi : elle ne dirait rien au public. **Une maintenance ne tait
   pas les alertes** : elle dit au public ; l'opérateur pose un silence sur la
   même fenêtre (« Comment une alerte naît »). Le composant statut ne lit
   ni n'écrit aucune alerte, et le moteur des alertes ne lit pas la page.
   **Un silence peut s'annoncer** : avec `announce` et un titre public de 1
   à 120 caractères, il paraît sur les pages comme une maintenance
   synthétique (`mute-<id>`, jamais écrite dans `incidents`, fil vide) :
   planifiée avant son début, en cours dans sa fenêtre, terminée ensuite
   (montrée 14 jours). Elle touche les composants par la même règle que
   les incidents, et son impact « maintenance » passe devant « dégradé »,
   jamais devant « panne ». Le public lit le même JSON que pour une
   maintenance ordinaire ; le délai est celui de la relecture de 30 s.
6. **Le public voit**, page par page : le titre, l'annonce, l'état global, les composants
   visibles avec leur état et, pour ceux qui ont une sonde, la somme des
   jours de leurs sondes sur 90 jours ; les incidents ouverts, les
   maintenances planifiées, et ce qui a été résolu dans les 14 derniers
   jours. **Il ne voit jamais** un identifiant d'objet, un nom de machine,
   de conteneur, d'image ou de sonde, une cible, une adresse, un port.
7. **Le direct public** est un second bus, à part des onglets de
   l'administration, qui ne porte que « status ». Le composant statut
   écoute le bus interne : à chaque sujet qui touche un membre d'un
   composant (`machines`, `directory`, `containers`, `jobs`, `probes` ;
   jamais `resources`, `alerts` ni le sien), et toutes les 30 s, il relit l'instantané de
   chaque page (les objets une seule fois pour toutes) et ne publie **que si quelque chose de
   visible a changé sur l'une d'elles** — vingt sondes
   à la minute ne font pas relire vingt fois chaque visiteur. Le même
   sujet part sur le bus interne pour l'administration. Relecture à la
   reconnexion, pas de rejeu. Cet abonnement interne occupe une des 64
   places du bus. Le bus public est **un seul pour toutes les pages** : un
   « status » dit qu'une page a changé sans dire laquelle, et chaque
   visiteur relit la sienne ; il apprend au plus qu'il s'est passé quelque
   chose ailleurs, jamais quoi.
8. **Une page se met dans un cadre** : seules les pages HTML publiques (`/statut`, `/statut/<slug>`) servent
   `frame-ancestors *` sans `X-Frame-Options`, par une fonction testée ;
   elle ne porte aucun bouton, il n'y a rien à y détourner. Son API et
   tout le reste gardent la politique stricte.
9. **HSTS et COOP seulement en HTTPS** : quand `public_url` est en `https://`,
   chaque réponse de `serve` porte `Strict-Transport-Security: max-age=31536000`
   et `Cross-Origin-Opener-Policy: same-origin` (`securityHeaders`). En
   `http://` ou sans `public_url`, ni l'un ni l'autre : HSTS ferait retenir au
   navigateur de ne plus joindre `localhost` qu'en HTTPS, pendant un an. Coût :
   une fois vu, HSTS ne se retire pas avant un an côté navigateur.

| Objet | Son état | Ce que le composant en fait |
| --- | --- | --- |
| Sonde | hors ligne | panne |
| Sonde | dégradée, ou en ligne avec un certificat à renouveler ou expiré | dégradé |
| Sonde | nouvelle, en pause, suspendue | ne compte pas |
| Tâche | en retard, en échec | dégradé |
| Tâche | nouvelle, en pause | ne compte pas |
| Service déclaré | en marche (« Comment l'état d'un service se calcule ») | opérationnel |
| Service déclaré | revenu à la version d'avant, attend une décision | dégradé |
| Service déclaré | en échec, arrêté, retiré, jamais déployé ; ou sa machine ne signale plus | panne |
| Service déclaré | rien ne dit son état : ses conteneurs n'ont jamais tourné, ou il n'a que des binaires | ne compte pas |
| Machine | hors ligne | panne |

**L'état d'un service déclaré** est celui de `directory.ServiceState`
(« Comment l'état d'un service se calcule »), traduit dans les mots du
visiteur par `publicStateOf` (`internal/view/status/derive.go`) : la page ne
le recalcule pas. Une machine qui ne signale plus (`machine.Observed`) met
ses services en panne, et ils comptent : sinon un composant fait de ces
seuls services disparaîtrait de la page pendant la panne.

**Ce que T06-05 a changé sur la page publique** (avant : un calcul propre à
la page ; choix tenus par Raph le 01/12/2026, `life` n'ayant pas d'état
intermédiaire) :

| Cas | Avant | État unique | Page publique |
| --- | --- | --- | --- |
| Santé `starting` | dégradé | en marche | opérationnel |
| Conteneur qui redémarre (`restarting`) | dégradé | en échec | panne |
| Santé `unhealthy` | panne | en échec | panne |
| Un conteneur en marche, un arrêté | panne | arrêté | panne |

Un service **géré ou libre** suit sa vie (`life`) et non plus ses
conteneurs : un conteneur tombé après un déploiement réussi le laisse
« opérationnel ». Une machine muette et un service sans conteneur restent
« panne ».

**Ce que T06-05 a changé sur la carte** (choix tenu par Raph le 01/12/2026) :
la carte juge une machine muette comme les services et la page de statut, par
`machine.Observed` (dernier signal de moins de 2 min, `LostAfter`), et non
plus par `Online` (flux ouvert). Pendant au plus 2 minutes après la fermeture
du flux, la pastille « Hors ligne » d'une machine peut donc côtoyer des puces
« en marche » ou « en échec » ; avant, ses puces disaient « inconnu ». Cas de
`internal/edge/server/testdata/network.golden.json` : la machine
`vps-paris-1`, hors ligne (flux fermé) mais qui vient de signaler, voit ses
puces passer de `unknown` à `running` (`nextcloud`), `failed`
(`nextcloud-db`) et `missing` (`redis`).

Quatre états et pas cinq : un composant est une chose pour le visiteur,
s'il est en panne il est en panne. Une maintenance passe devant un dégradé,
jamais devant une panne.

| Route publique | Sert à | Limite |
| --- | --- | --- |
| `GET /statut` | La seule page (`302` vers `/statut/<slug>`), ou `404` s'il y en a zéro ou plusieurs | 10 par seconde, rafale 20, par adresse résolue |
| `GET /statut/<slug>` | La page ; `404` pour une adresse inconnue | la même |
| `GET /statut/<slug>/api/status` | L'instantané public de cette page, en faits | la même |
| `GET /statut/<slug>/api/i18n` | Les seules clés `status.*` du catalogue, dans la langue de la page | la même |
| `GET /statut/<slug>/api/events` | Le direct public (une adresse inconnue répond `404` sans prendre de place) | 1 ouverture par seconde, rafale 5, par adresse ; 4 flux à la fois au plus par source ; 256 visiteurs en direct au plus, comptés à part |

**Les limites valent toutes pages confondues** : les seaux, les 4 flux d'une
source et le pool de 256 sont ceux du serveur, pas d'une page. Ouvrir dix
pages ne donne pas dix parts ; en échange, une page très lue peut prendre les
places d'une autre.

Au-delà : `429` avec `Retry-After`. Les seaux sont balayés au passage,
comme ceux de `/ping`, et l'adresse est celle que `trusted_proxies`
résout : un en-tête forgé n'ouvre pas un seau neuf. Une adresse IPv6 compte
pour son **/64** (voir plus bas, « Limiteurs par adresse »).

Le débit d'ouverture ne borne pas ce qu'une source garde : sans plafond de
flux simultanés, une adresse qui en ouvre un par seconde prendrait les 256
places en quatre minutes, et tous les autres visiteurs recevraient `503`.
Le plafond par source se vérifie **avant** de toucher au pool global (refus :
`429` avec `Retry-After`, un `WARN` au journal, aucune place prise). Un flux
public a aussi une durée de vie de 10 minutes : il se termine proprement et
`EventSource` se reconnecte seul au bout de cinq secondes, ce qui recycle les
places que personne ne lit. Si le direct est refusé ou coupé, la page se
relit seule toutes les minutes (`/statut/<slug>/api/status`) et retente le direct
toutes les cinq ; elle ne reste plus figée sur un état périmé.

L'administration vit dans la coquille, sous l'entrée **Disponibilité**, à
l'adresse `/disponibilite`, en trois onglets : les sondes, les pages publiques
(un projet publié par ligne, avec son adresse et son état d'ensemble) et les
incidents. Un clic sur une page ouvre ses composants
(`/disponibilite/pages/<projet>`, avec le lien vers sa page publique et ses
composants implicites marqués) ; les composants et les incidents se saisissent
dans une fenêtre de la page qui reste en fond (« Les fenêtres d'une saisie »).
Une page figée à la montée le dit et se remet en automatique (R-C1-14) : quand
**tous** ses composants portent `frozen_at` (API : `frozen`), l'écran de ses
composants le dit (« Gardé à la mise à jour ») et offre « Revenir aux
composants automatiques ». Confirmé d'un clic (`ConfirmGesture`, mode
`click`), `POST /api/status/components/reset?project=<id>` retire ces
composants dans une transaction (`ReturnToAutomatic`, puis
`DeleteFrozenComponents` : un seul qui n'est plus figé annule tout,
`component.not_frozen`, 409) ; une ligne d'audit `status_component.delete` par
composant, `origin = frozen`. Geste de niveau 3 au registre (`status.components.reset`) : fermé aux
jetons, 403. Modifier un composant figé efface sa marque : il devient saisi.
L'API : `GET /api/status/components?project=<id>` (sans le paramètre : tous),
`GET /api/status/incidents?project=<id>` (ceux qui touchent un composant du
projet), `POST`/`PUT`/`DELETE /api/status/components…` et
`…/incidents…` ; la lecture des projets et de leur publication est
`GET /api/directory/projects` (ouverte aux jetons en lecture). Supprimer un
projet publié emporte sa page, ses composants et leurs membres ; les incidents
ne visent pas de composant, ils restent. Le compteur
rouge de la barre latérale est le nombre d'incidents ouverts. Elle est
protégée par l'authentification de l'interface quand elle est activée,
comme le reste ; la page publique, elle, est publique par conception. Un titre fait 120 caractères
au plus, une annonce 500, un message 2 000, en texte brut échappé par le
navigateur ; 64 projets publiés au plus, 64 composants par projet, 64 objets par composant.

## Comment une alerte naît, se tait et part

Une alerte est un fait qu'un composant constate, gardé par objet : une
seule ouverte par clé (type, objet). Elle dit le fait, la cause, puis ce
qu'on peut faire, dans la langue de l'interface, à l'écran comme dans le
canal. Rien n'est recalculé par un moteur qui relirait la base : c'est le
composant qui sait, lui qui parle.

**L'objet d'une alerte** est une machine, un conteneur (`container`), une
sonde, une tâche, un volume (une machine et son point de montage) ou une sauvegarde (`backup` : une protection, une source ou une cible de sauvegardes, qui ne porte que sa machine) : un genre
et un identifiant, le nom recopié, et la clé étrangère de l'objet, mise à NULL
quand il disparaît (`set null`). Une alerte dit aussi **à quel service déclaré
elle appartient** (`service_id`, `set null`) : celui de l'unité du conteneur,
ou celui que la sonde surveille ; vide pour un conteneur présent non déclaré.
Le service n'est pas l'objet : un service à plusieurs unités a un conteneur
par unité, chacun avec son état de plantage, et garde une alerte par
conteneur. La fiche d'un service déclaré montre ses alertes ouvertes (par
`service_id`) et propose de le faire taire. Pas de `CHECK` sur le genre : la
liste vit dans `internal/domain/alert`.

1. **Chaque composant donne ses faits** au moteur, par une interface
   déclarée chez lui (`machine.Alerter`, `container.Alerter`,
   `probe.Alerter`, `heartbeat.Alerter`, `resource.Alerter`) : après
   chaque rapport écrit, chaque ping, chaque échéance, chaque passe des
   machines perdues. Ce qui est **rejoué** après une reconnexion est de
   l'histoire, jamais un fait neuf.
2. **Le moteur déduplique** : un fait sur une clé déjà ouverte met à jour
   ses détails sans prévenir personne ; une gravité qui monte **aggrave**
   l'alerte, la renvoie aux canaux et annule la lecture ; une gravité
   qui redescend ne change rien. Un fait sans objet est refusé et
   journalisé : c'est une source qui oublie l'identifiant, et deux objets
   se partageraient une alerte.
3. **La reprise vient du même composant** : le service qui tourne, le ping
   à l'heure, la sonde revenue au seuil, le volume sous le seuil de retour,
   la machine qui rouvre son flux. Un objet supprimé, archivé ou mis en
   pause **emporte ses alertes** ; une machine retirée, tout ce qui vivait
   sur elle. Les clés étrangères passent à NULL et le balayage, toutes les
   30 s et au démarrage, résout ce qui n'a plus d'objet.
4. **Un silence** (`mutes` en base, « silence » à l'écran) est le seul objet
   qui fait taire : une fenêtre début-fin de sept jours au plus, **tout de
   suite ou planifiée** (un an à l'avance au plus), sur une machine (et ce
   qui vit dessus), un service déclaré (ses conteneurs et ses sondes), un
   conteneur non déclaré, une sonde, une tâche, ou **tout** ; un type
   d'alerte en plus, ou tous. La cible est une clé étrangère en `cascade` :
   le silence part avec son objet, et le plan de suppression le compte ; une
   cible qui n'existe pas est refusée (`silence.target_unknown`). Le silence
   est **jugé à chaque envoi** : une alerte ouverte avant la fenêtre se tait
   aussi, et la fenêtre finie, l'envoi suivant repart. Une livraison tue est
   notée « Tu (silence) » sur la fiche de l'alerte, ne prend rien à la limite
   du canal, et ne compte pas comme annoncée pour la résolution. Une alerte
   que couvre un silence en ce moment est **silencieuse** dans la page (le
   champ `muted` de l'API, calculé à la lecture, jamais stocké). Une
   **maintenance de la page de statut ne tait rien** : c'est ce que
   l'opérateur dit au public ; le moteur des alertes ne lit plus la page. Un
   silence venu d'un volume tait le disque de sa machine. Chaque silence
   garde son auteur, celui du journal d'audit (`mute.create`,
   `mute.delete`). **Annoncer** n'est permis que sur une machine, un
   service déclaré, une tâche ou une sonde (pas « tout », pas un conteneur
   non déclaré : rien ne le relie à un composant) et exige un titre public ;
   un titre sans la case, ou la case sans titre, est refusé
   (`silence.announce_invalid`). Un silence ne se modifie pas : on le
   supprime et on le recrée.
5. Une alerte tient sur une ligne de 56 px : point de gravité, fait (en gras
   tant qu'elle est non lue, sans pastille d'état), cause sur une ligne, moment,
   menu « … » (« Marquer comme lue », « Faire taire »). L'objet, l'état, le geste
   et le journal sont sur la fiche. **Marquer comme lue** (l'acquittement de l'API : le verbe et l'identifiant
   `alert.acknowledge` gardent leur nom, seul le mot que voit l'opérateur
   change) ne ferme rien : l'alerte sort du compteur rouge (« 3 non lues ») et
   reste ouverte jusqu'à sa reprise. Une aggravation la ré-arme, elle redevient
   non lue. La boîte de réception (`/alertes`) liste les **non lues** en tête,
   groupées par machine (en-tête avec leur nombre), avec une case par alerte,
   une par machine et « Tout sélectionner » ; « Tout marquer comme lu » (toujours
   là) ou « Marquer la sélection comme lue » (seulement quand une case est
   cochée) partent en une requête,
   `POST /api/alerts/actions/acknowledge` avec `{"ids":[…]}` : 200
   identifiants au plus, une seule instruction SQL donc une transaction, refus
   `alert.selection_empty` ou `alert.selection_too_large`. Une alerte déjà
   lue, résolue ou disparue entre l'affichage et le clic est passée sans
   refus ; la réponse dit combien ont changé, et la page l'écrit (« 4 alertes
   marquées comme lues »). Le geste unitaire reste.
6. **Un canal est un webhook** : une URL, un format de corps, un secret de
   signature facultatif, une gravité minimale, et s'il veut aussi la
   résolution. Chaque envoi est un POST qui porte `Kagu-Event` et,
   quand il y a un secret, `Kagu-Signature: sha256=<HMAC du corps>`.
   La livraison est **réservée en base avant d'être envoyée** : une
   coupure entre les deux laisse une ligne en attente que le démarrage
   rejoue, et l'index unique (alerte, canal, événement) empêche d'envoyer
   deux fois. Une alerte fait donc au plus **une ouverture, une
   aggravation, une résolution** par canal. Trois essais tout de suite,
   après 5 s puis 30 s, 10 s par requête ; en échec, la livraison note
   l'heure de l'essai suivant (`next_attempt_at`) : 2 min, 10 min, 30 min,
   puis toutes les heures, **jusqu'à 24 h** après sa réservation
   (`RetrySpan`), où elle est abandonnée. Le balayage de 30 s rejoue ce qui
   est échu, un essai à la fois, avec l'alerte et le canal tels qu'ils sont ;
   la ligne repasse « en attente » avant de partir, le balayage suivant ne la
   reprend pas. Un canal en panne une heure reçoit donc encore l'alerte. Une
   ouverture ou une aggravation encore en échec quand l'alerte est résolue
   n'est plus rejouée : elle arriverait après la résolution. La fiche de
   l'alerte montre le motif et l'heure de l'essai suivant. Un canal qui a reçu l'ouverture reçoit aussi la
   résolution s'il la veut, même quand la gravité est redescendue sous son
   seuil entre-temps. L'URL et le secret du canal sont chiffrés en base, le
   notifieur les rouvre à chaque envoi. Le même notifieur, sa file, ses
   ouvriers et ses essais espacés livrent aussi le journal d'audit aux canaux
   qui le reçoivent, dans leur propre table (« Le journal d'audit › Envoi aux
   canaux »).
   **Limite de débit** : un canal reçoit au plus **10 envois sur 5 min**
   glissantes (`ChannelRateLimit`, `ChannelRateWindow`), et **chaque machine
   y a sa part de 5** (`MachineRateLimit`) : une machine bruyante, ou dont
   l'agent ment, n'épuise que la sienne. Un objet sans machine (une tâche)
   compte pour une part à part. Une machine qui n'a rien envoyé sur la
   fenêtre peut dépasser le plafond du canal de 5 (`ChannelReserve`) : sa
   première alerte part même quand d'autres ont rempli le canal. Le
   plafond d'un canal vaut donc 10 pour qui a déjà envoyé, 15 pour qui
   arrive. Le coût : un hôte qui a 15 alertes distinctes dans la même
   fenêtre n'en reçoit que 5 d'un coup, les 10 autres sont résumées, là où
   le plafond unique en aurait laissé passer 10. Au-delà de sa part, la
   livraison est notée « Retenu (limite du canal) » sur la fiche de son
   alerte et n'est jamais envoyée ; quand le canal et chaque machine
   retenue ont de la place sur la fenêtre, à la livraison suivante ou au
   balayage de 30 s, un seul message part : « N alertes de plus, voir
   Kagu » (événement `summary`, lien vers la page des alertes, aucune
   ligne en base). Le résumé **porte la gravité la plus haute des alertes
   retenues** et **nomme les machines concernées** (trois au plus, puis
   « et N autres ») ; s'il retient du danger, il le dit, il est rendu en
   rouge (Discord, Slack) et part en priorité haute chez ntfy, sinon en
   priorité normale. Le corps JSON porte `severity`, `machines` et
   `other_machines`. La limite vit en mémoire : un redémarrage de Kagu
   la remet à zéro et perd un résumé en attente.
7. **La sortie passe par `egress.Client`**, le seul client HTTP gardé (alertes,
   registres, cycle de vie, sondes) ; la même garde que les sondes : le nom est résolu par Kagu, le lien-local écarté, la
   connexion faite sur l'adresse retenue, à chaque saut. Une redirection
   n'est **jamais suivie** : un 3xx est un échec. La boucle locale et les
   adresses privées restent ouvertes, un ntfy sur le LAN est l'usage voulu ;
   une URL en `http://` est acceptée et l'interface l'écrit.
8. **Un canal e-mail** n'a ni URL ni secret : il vise de 1 à 10
   adresses nues (`nom@domaine`, sans nom affiché ; virgules,
   points-virgules ou espaces ; un doublon compte une fois, refus
   `channel.recipients_invalid`), et part par le relais SMTP réglé sous
   Paramètres, section E-mails (`GET`/`PUT /api/settings/mail`,
   essai par `POST /api/settings/mail/actions/test` vers une adresse
   saisie). Le relais est relu à chaque envoi : un changement vaut dès
   l'alerte suivante. Même file, mêmes trois essais, même historique ; le
   délai est de 20 s pour tout le dialogue (connexion, STARTTLS, AUTH,
   enveloppe, corps). Un refus devient un motif : `mail_not_configured`,
   `smtp_auth_failed`, `smtp_refused`, `smtp_tls`, `smtp_plain`, avec le
   code SMTP reçu. Sortie par `internal/kit/egress`, comme un webhook.
9. **Un canal Matrix** n'est pas un webhook : un bot (un compte Matrix
   ordinaire, invité dans le salon) écrit par l'API client-serveur,
   `PUT <serveur d'accueil>/_matrix/client/v3/rooms/<salon>/send/m.room.message/<transaction>`,
   jeton du bot dans `Authorization: Bearer`. Le canal tient le serveur
   d'accueil (URL, **`https://` exigé**, sans paramètre, refus
   `channel.matrix_homeserver_invalid`), l'identifiant du salon
   (`!opaque:serveur` ; un alias `#salon:serveur` est refusé, il peut
   changer de salon : `channel.matrix_room_invalid`) et le jeton, dans le
   champ du secret, jamais réaffiché ; un canal Matrix sans jeton est
   refusé (`channel.matrix_token_missing`), le formulaire ne propose donc
   que de le remplacer. L'**identifiant de transaction** est
   `kagu-<livraison>-<réservation>` : les reprises et le rejeu au
   démarrage gardent le même, et le serveur d'accueil n'écrit qu'un
   message ; un test en tire un neuf (`kagu-test-<aléa>`). Même file,
   mêmes essais, même historique ; un jeton refusé se lit « code HTTP
   401 ». Pas de signature `Kagu-Signature` : le jeton authentifie.
10. **Le test d'un canal** part tout de suite, sans essai de plus ni ligne
   en base, et rend le code reçu ou le motif d'échec. Il se lance depuis la
   fiche du canal ou depuis sa ligne dans la liste, qui affiche le résultat
   sur place ; un canal tout juste créé ouvre sa fiche, qui invite à
   l'essayer.
11. **Les catégories d'un canal** choisissent *quelles* alertes il reçoit,
   la gravité minimale *à partir de quand*. Un canal sans catégorie reçoit
   tout, y compris les types à venir (les canaux d'avant la migration `040`
   n'en ont aucune). Un canal reçoit une alerte si : actif, gravité
   atteinte, **et** (aucune catégorie **ou** celle de l'alerte cochée).
   La table type → catégorie est unique (`internal/domain/alert/category.go`) et
   un test exige qu'un type d'alerte en ait une : ajouter un type, c'est
   ajouter sa ligne. Rien d'autre ne change : l'unicité (alerte, canal,
   événement), les silences, le journal d'audit ; le plafond de débit se
   compte **par canal**, un canal dédié a donc son propre budget ; une
   résolution prévient toujours les canaux déjà avertis, même si leurs
   catégories ont changé depuis.

   | Catégorie | Types d'alerte |
   | --- | --- |
   | `machines` | `machine_lost`, `disk_full`, `cpu_high`, `memory_high`, `clock_unsynced` |
   | `services` | `service_down`, `service_unhealthy`, `service_restart` |
   | `jobs` | `job_late`, `job_failed` |
   | `probes` | `probe_down`, `probe_password_removed`, `cert_expiring`, `cert_expired`, `cert_untrusted` |
   | `backups` | `backup_stale`, `restore_test_stale`, `source_unprotected`, `target_full`, `target_unreachable` |
   | `updates` | `agent_rolled_back`, `service_rolled_back`, `release_key_retired`, `catalog_import_set_aside` |
   | `access` | `totp_locked` |

| Alerte | Source | S'ouvre quand | Se résout quand | Gravité |
| --- | --- | --- | --- | --- |
| Machine perdue | `machine`, toutes les 15 s | dernier signal de plus de **2 min** (`machine.Observed`), **flux ouvert ou non** : une machine coupée à chaud garde son flux ; la machine Kagu comprise ; jamais une machine sans agent actif (révoqué, ou en attente de son agent) | l'agent rouvre son flux, ou ses signaux reprennent sur le flux resté ouvert (le passage de 15 s la résout) | danger |
| Service arrêté sans qu'on l'ait demandé | `container`, après chaque rapport | état final `exited` avec un code hors 0, 137 et 143, ou tué faute de mémoire (motif `oom` : « arrêté par manque de mémoire »), ou tué en SIGKILL sans arrêt demandé (motif `killed` : « arrêté brutalement (signal KILL), sans arrêt demandé » ; chercher un `docker kill`, un `kill -9` sur l'hôte, un outil d'administration), ou `dead`. Un `docker stop` dont le délai expire (137), le 143 (SIGTERM) et tout arrêt demandé (`stop_requested`, même en code 1) restent des arrêts demandés | il tourne de nouveau depuis **2 min**, ou devient « redémarrage non demandé » s'il a été relancé (la même alerte) ; fiche archivée | danger |
| Service défaillant | `container` | `running` avec santé `unhealthy` | santé revenue depuis **2 min**, ou arrêt ; un échec qui revient avant reprend la même alerte | attention |
| Redémarrage non demandé | `container` | un arrêt non demandé suivi d'un `start`, dans le rapport ou depuis le précédent, ou un passage par `restarting` | **10 min** sans nouveau redémarrage ; un nouvel arrêt la repasse en « arrêté » sans en ouvrir une autre | attention |
| Boucle de redémarrage | `container` | **3** redémarrages non demandés en 10 min : la même alerte, aggravée une seule fois, le compteur dans ses détails ; à l'arrêt comme relancé, elle se dit « Boucle de redémarrage » | idem | danger |
| Tâche en retard | `heartbeat` | échéance dépassée, la première comprise pour une tâche qui n'a jamais pingé (motif `never_pinged`, avec sa date de création) | prochaine fin, réussie ou en échec ; un `start` seul ne lève rien ; pause ; suppression ; une édition de l'intervalle ou de la grâce qui lui rend du temps | attention |
| Tâche en échec | `heartbeat` | code de sortie hors 0 | prochaine fin réussie, après un `start` ou non ; pause ; suppression | danger |
| Sonde hors ligne | `probe` | état passé à `down`, donc au seuil | état `up` ou `degraded` ; pause ; suppression | danger |
| Certificat qui expire | `probe`, à chaque essai et toutes les 5 min | échéance à moins de **30 j** ; aggravée à **7 j** | renouvelé ; pause ; suppression | attention → danger |
| Certificat expiré | `probe` | échéance passée | renouvelé | danger |
| Certificat non vérifié | `probe` | agrafe « révoqué », nom qui ne correspond pas, ou chaîne refusée d'un certificat pas encore expiré | chaîne et nom valides | attention |
| Disque presque plein | `resource`, par volume, à chaque lecture | **85 %** par défaut ; aggravée à **95 %**. Réglable, globalement et par machine | sous le seuil d'attention **moins 5 points** (80 % par défaut), ou volume disparu | attention → danger |
| Processeur très chargé | `resource`, à chaque lecture | la **moyenne** des lectures de la fenêtre (**15 min** par défaut) atteint **95 %** ; aggravée à **99 %**. Réglable, globalement et par machine | la moyenne repasse sous le seuil d'attention **moins 5 points** (90 %) | attention → danger |
| Horloge du serveur non synchronisée | `serve` (`alert.ClockWatch`), au démarrage puis chaque minute | l'horloge de la machine Kagu n'est pas synchronisée depuis **15 min** (`ClockUnsyncedDelay`) ; objet « serveur » (`server`), sans machine ni lien ; l'alerte dit depuis quand et quoi faire (`timedatectl status`, `timedatectl set-ntp true`, ou chrony) | une lecture synchronisée | attention |
| Clé de signature des versions retirée | `serve` (`alert.ReleaseKeyWatch`), au démarrage puis chaque minute | la note `release-keys-retired` de `state_dir` porte une clé de plus (une version de secours l'a retirée, R-B2-10) ; une alerte **par clé**, objet « serveur » (`server`) nommé par l'identifiant court de la clé (16 chiffres hexadécimaux, comme `minisign` l'affiche) ; la cause dit la clé et le jour de l'ouverture | **jamais** : la note ne se vide pas ; la lire (acquittement) la sort du compteur rouge, elle reste ouverte et dans « À traiter » (décision de Lucas, 30/11/2026) | attention |
| Modèle importé écarté par un officiel | `catalog.Service.Sync` (`alert.Engine.CatalogImportSetAside`), au démarrage de `serve` et après chaque import de version | un modèle officiel porte le nom d'un modèle importé (R-D6-4, ARB-103) : une alerte **par nom**, objet « serveur » (`server`) nommé par le modèle ; la cause dit le nom | **jamais** : l'officiel ne repart pas ; la lire (acquittement) la sort du compteur, elle reste ouverte et dans « À traiter » | attention |
| Code à six chiffres suspendu | `auth`, au code faux qui atteint le seuil (5 d'affilée par défaut) | la suspension commence ; un nouvel échec pendant elle ne rouvre rien ; l'alerte nomme la source du dernier code faux et l'heure de la fin | `admin unlock`, un code juste ou le retrait du code (pas l'échéance seule) | danger |
| Mémoire presque pleine | `resource`, à chaque lecture | la moyenne de la fenêtre (**15 min**) atteint **90 %** ; aggravée à **95 %**. Réglable, globalement et par machine | idem, sous 85 % par défaut | attention → danger |
| Agent revenu à la version précédente | `action`, au rapport de l'agent | la mise à jour n'a pas été confirmée à temps (`timeout`) ou a planté (`crash`) : l'agent est revenu seul à la précédente ; la remise en état qui échoue à son tour (`failed`) | une mise à jour ou un retour arrière confirmé sur cette machine | attention, danger si la remise en état a échoué |
| Sauvegarde sans réussite, test de restauration périmé, source sans plan, cible pleine ou injoignable | `restic` (module Sauvegardes), à chaque tour de 15 min et à chaque fin de vérification | voir « La supervision des sauvegardes » : cinq types, un objet « sauvegarde » (`backup`) qui ne porte que sa machine, comme un volume | | |
| Un plan par archives ou un ordre `backup.receive` en échec | aucune | **aucune alerte** : l'échec se lit sur la page Sauvegardes (`last_error` du plan, ou l'état du dernier ordre `backup.receive`) ; l'absence de réussite depuis 36 h, elle, alerte (`backup_stale`) | | |

**L'anti-rebond des services.** Un conteneur en boucle de redémarrage
(mémoire épuisée, tué, code d'erreur) n'ouvre et ne résout plus une alerte
à chaque tour : un service n'a **qu'une alerte vivante de plantage**, dont
le type suit l'état du moment, « arrêté » tant qu'il est à l'arrêt,
« redémarrage non demandé » une fois relancé. Elle compte les
redémarrages de la fenêtre de 10 min dans ses détails (`count`) et
s'aggrave en « Boucle de redémarrage » au troisième, une seule fois ; le
dernier code et le motif (`oom`, `killed`) restent dans ses détails.
L'état redevenu bon ne résout pas tout de suite : la date est notée
(`clear_since`) et le balayage résout après **2 min** de calme
(`ServiceClearDelay`) pour un arrêt ou une santé qui échouait, après
**10 min** pour un redémarrage. Si le problème revient avant, c'est la même
alerte qui continue. Mesuré sur un vrai conteneur limité à 8 Mio en
`--restart always` pendant 3 min : **25 webhooks avant** (12 ouvertures,
12 résolutions, 1 aggravation), **2 après** (ouverture, aggravation), puis
la résolution une fois la boucle finie. Les alertes ouvertes avant cette
version gardent leur comportement : un redémarrage ouvert prend son
`updated_at` comme début de calme (migration 016), et si une base porte à
la fois un arrêt et un redémarrage ouverts pour un service, le plus récent
reste et l'autre est résolu au rapport suivant.

Deux gravités et pas trois : un ton de plus ne dirait rien de plus à qui
doit agir. Les seuils des alertes de ressources sont réglables ; tous les
autres sont ceux du produit, tenus dans `internal/domain/alert`.

**Les seuils des ressources : une seule notion.** Le disque, le processeur et
la mémoire sont jugés par la même règle (`alert.Rule`) : une **ressource**,
un seuil d'**attention**, un seuil de **danger**, une **fenêtre**, et un seuil
de **retour** qui n'est pas un champ (cinq points sous l'attention, ce qui
garde l'hystérésis sans troisième règle à valider). Une machine est jugée par la
règle que **`alert.resolve`** lui trouve : sa surcharge, sinon le réglage
global, sinon la valeur du produit (« machine, global, défaut ») ; l'écran dit
laquelle s'applique (`origin`). Le disque a une fenêtre de 0 (la dernière
lecture de chaque volume) ; le processeur et la mémoire sont jugés sur la
**moyenne de leur fenêtre** (1 à 120 min, 15 par défaut), calculée sur les
lectures brutes de la base (`machine_samples`), la mémoire en pourcentage de
chaque lecture. Le coût : une alerte de processeur ou de mémoire arrive après
la fenêtre, jamais sur un pic, et une machine qui vient de s'enrôler ou dont
l'agent a été coupé n'en a pas tant que ses lectures ne couvrent pas la
fenêtre (début atteint à une minute près, la moitié des lectures attendues) :
dans ce cas l'alerte ne s'ouvre ni ne se résout, elle reste telle quelle.

| Ressource | Attention | Danger | Fenêtre | Bornes |
| --- | --- | --- | --- | --- |
| Processeur | 95 % | 99 % | 15 min | 50 ≤ attention < danger ≤ 100 ; 1 à 120 min |
| Mémoire | 90 % | 95 % | 15 min | 50 ≤ attention < danger ≤ 100 ; 1 à 120 min |
| Disque | 85 % | 95 % | dernière lecture | 50 ≤ attention < danger ≤ 99 |

Le **réglage global** se pose sous Paramètres › Notifications
(`GET /api/settings/thresholds`, `PUT /api/settings/thresholds/{resource}` avec
`attention`, `danger` et `window_minutes`) ; la **surcharge d'une machine**
sur sa fiche, carte « Seuils des alertes » (`GET /api/machines/{id}/thresholds`,
`PUT` et `DELETE /api/machines/{id}/thresholds/{resource}`), avec la phrase
« Plus de tolérance pour cette machine » et « Suivre le réglage global » pour la
retirer. Une surcharge ne touche que sa machine et sa ressource ; elle part
avec la machine. Hors bornes : refus `settings.threshold_invalid` (422). Ces
gestes sont d'interface : ils ne sont pas des verbes d'API. Chacun est écrit au
journal d'audit (`settings.update`, clé `thresholds`, la ressource, les valeurs,
la machine). Les règles vivent dans `alert_thresholds` ; le moteur les relit à
chaque lecture de ressources, un changement vaut donc dès la mesure suivante,
sans redémarrer. Une règle hors bornes écrite à la main dans la base est
ignorée au profit de la suivante. Chaque alerte note dans ses détails le seuil
d'attention (`threshold`) et la fenêtre (`window_minutes`) en vigueur à la
lecture qui l'a jugée, et la phrase cite ceux-là, au navigateur comme au
canal ; une alerte d'avant le réglage, sans ce détail, cite ceux du produit.
`/api/session` sert les seuils **globaux** (`resource_thresholds`) : les jauges
changent de couleur sur les mêmes chiffres que l'alerte.

**Le rappel d'une alerte de danger.** Une alerte de **danger** ouverte, **non
lue** et que **aucun silence ne couvre** depuis le délai réglé (12 h par défaut,
1 à 168 h sous Paramètres › Notifications, `GET`/`PUT /api/settings/reminder` ;
**0 coupe le rappel**) est renvoyée **une seule fois** aux canaux, comme
« Toujours en cours » (événement `reminded`). Le balayage de 30 s (`Sweep`) la
trouve ; le délai part de la dernière annonce (`notified_at` : l'ouverture ou
la dernière aggravation, qui relance donc le délai), et le rappel parti est noté
(`reminded_at`). Une alerte silencieuse n'est pas rappelée et garde son rappel
pour la fin du silence. Le délai est relu à chaque balayage. Coût : un rappel
est un message de plus sur le canal, passé par la même limite de débit que les
autres ; à la mise à jour, les alertes déjà ouvertes partent de ce moment pour
leur délai, pour qu'aucun rappel ne sorte d'un coup.

| Ce qui part vers un canal | Ce qui n'en part jamais |
| --- | --- |
| L'ouverture, l'aggravation, le rappel d'une alerte de danger non lue, et la résolution si le canal la veut ; le test | Un envoi qu'un silence couvre au moment de partir ; une maintenance de la page de statut ne tait rien |
| Le fait, la cause et le geste rendus dans la langue de l'interface au moment de l'envoi | Un détail qui change sans aggravation : le disque qui passe de 86 à 88 % |
| Les faits de l'alerte : type, gravité, objet et son identifiant, machine, chiffres, dates | Le secret du canal, ni dans l'API ni dans le journal : `has_secret` dit seulement qu'il y en a un |
| L'en-tête `Title` et `Priority` pour le format texte, ce que ntfy lit | Une alerte sous la gravité minimale du canal, hors de ses catégories, ou vers un canal désactivé |
| Pour un e-mail : le titre en sujet (encodé RFC 2047), le fait, la cause et le geste en texte brut et en HTML simple, `Date`, `Message-ID` sur le domaine de l'expéditeur, `Auto-Submitted: auto-generated` | Pour un e-mail : le mot de passe du relais, l'identifiant de l'alerte hors du lien, les détails en JSON |
| Quand `public_url` est renseigné, le lien vers la fiche de l'alerte, `<public_url>/alertes/alerte/<id>` : `alert.url` en JSON, titre cliquable et lien « Ouvrir dans Kagu » pour Discord, Slack et Mattermost, en-tête `Click` pour ntfy, dernière ligne et lien du HTML pour un e-mail et pour Matrix ; la signature couvre le corps qui le porte | Un lien deviné : sans `public_url`, aucun lien ; un test n'en porte jamais |

| Format | Corps | Pour |
| --- | --- | --- |
| `json` | `{event, sent_at, language, title, text{fact, cause, action}, alert{…, url}}` | Un récepteur à soi, Gotify par un relais, n'importe quoi qui lit du JSON |
| `text` | Trois lignes : titre, cause, geste ; le lien dans l'en-tête `Click` | ntfy, et tout ce qui affiche un texte |
| `discord` | Un embed : titre (cliquable), description, couleur de la gravité. Le texte que choisit l'agent (nom de conteneur ou de machine, point de montage, cible) est mis sur une ligne, et chaque caractère de Markdown, de lien ou de mention (barre oblique inverse, étoile, tiret bas, tilde, accent grave, barre verticale, chevrons, dièse, crochets, parenthèses, arobase) reçoit une barre oblique inverse : le seul lien actif est celui de Kagu | Discord |
| `slack` | `text` et un attachement coloré, `title_link` vers la fiche. Le même texte, sur une ligne, encode `&`, `<` et `>` en `&amp;`, `&lt;` et `&gt;`, la règle de Slack : plus de mention `!channel` ni de lien à chevrons. Mattermost lisant le même message en Markdown, la barre oblique inverse et les crochets sont échappés aussi | Slack, Mattermost, Rocket.Chat |
| `email` | Un e-mail `multipart/alternative` : texte brut (titre, cause, geste, lien) et HTML sans style ni image, UTF-8 en quoted-printable ; le HTML est échappé | Toute boîte e-mail, par le relais de l'opérateur |
| `matrix` | Un `m.room.message` : `msgtype: m.text`, `body` en texte brut (titre, cause, geste, lien), `format: org.matrix.custom.html` et `formatted_body` (titre en gras, lien « Ouvrir dans Kagu ») | Un salon Matrix, Element ou tout client, par un bot |

La page Alertes (`/alertes`) est une **boîte de réception** : une seule
liste, les **non lues** en tête, les **lues** dessous, les **résolues** repliées
au bas (l'historique, 90 jours). Des filtres remplacent les onglets : gravité,
type, machine, service ; ils vivent dans l'adresse
(`?gravite=danger&genre=disk_full&machine=…&service=…`) et s'appliquent côté
client aux deux listes, bornées à 200 par le serveur (aucune route ne change).
Chaque section porte la pastille de son compteur ; le compteur de la barre
latérale compte les ouvertes, en rouge tant qu'une n'est pas lue. Les **canaux**
(`GET`, `POST /api/alerts/channels`…) et les **silences** (`GET`, `POST
/api/alerts/mutes`, `DELETE /api/alerts/mutes/{id}` ; l'état, en cours,
planifié ou expiré, et l'auteur) se règlent sous **Paramètres › Notifications**,
avec les seuils des ressources et le rappel : l'ajout et la modification d'un canal, et la pose
d'un silence, sont des fenêtres à leur adresse (`/parametres/canaux/nouveau`,
`/parametres/canaux/:id`, `/parametres/silences/nouveau`) ; supprimer un canal
passe par une fenêtre de confirmation. Les anciennes adresses
(`/alertes/canaux…`, `/alertes/silences…`, `/alertes/acquittees`,
`/alertes/resolues`) et l'ancre `#alertes` sont redirigées. « Faire taire »
depuis une alerte ou un service ouvre la fenêtre pré-remplie : son type, et ce
qui porte son objet (le service déclaré d'un conteneur, la machine d'un
volume). La tuile Alertes de la vue d'ensemble donne le nombre d'ouvertes et,
sur une ligne, ce qui reste à lire et la plus urgente (non lue d'abord, puis la
plus grave, puis la plus récente). Le sujet `alerts` du direct relit tout.
200 alertes par liste, 32 canaux au plus.

## Comment l'état d'un service se calcule

Un seul calcul (B-7, R-MODE-7) : `directory.ServiceState(service, conteneurs,
machine observée, verrou pris)` (`internal/domain/directory/state.go`). La carte, la page
de statut, l'API de l'annuaire et la liste « à traiter » l'appellent et le
traduisent dans leurs mots ; le navigateur ne recalcule rien. Les états sont
les sept mots de `life` (06 §2) et « en cours » (`in_progress`, `directory.StateInProgress`) ;
`directory.State` est un alias de `Life`. Seul le verrou dit « en cours » : une
`life` qui le porterait (base modifiée à la main) est lue comme « aucun ».

| Cas | État rendu |
| --- | --- |
| La machine ne signale plus (`machine.Observed` faux) | aucun : le booléen rendu est faux, verrou pris ou non |
| Le verrou du service est pris (un run ouvert, hors veto) | `in_progress`, quel que soit son mode, sa `life` ou ses conteneurs (R-D1-6) |
| Service géré ou libre | sa `life`, telle que le dernier run l'a posée |
| Service lancé à la main, ou mode inconnu | ses conteneurs, unité par unité ; le pire des unités (`directory.Worst`) |
| Un conteneur qui va mal (`container.NeedsAttention` : sorti en erreur, tué, mort, qui redémarre, santé `unhealthy`) | `failed` |
| Un conteneur qui tourne (santé bonne, en cours ou absente) | `running` |
| Un conteneur arrêté à la demande, en pause, un état que Docker ne dit pas | `stopped` |
| Une unité conteneur sans conteneur vivant | `stopped` |
| Des conteneurs créés sans avoir tourné, ou que des binaires | aucun |
| Un conteneur que l'annuaire ne connaît pas (puce de la carte) | ses conteneurs, à plat |

**Le pire** (`directory.Worst`) : `failed`, puis `awaiting_decision`,
`rolled_back`, `stopped`, `removed`, `declared`, `in_progress`, `running`.

**Les traductions** :

| Lecteur | Fonction | `running` | `rolled_back`, `awaiting_decision` | `failed` | `stopped`, `removed`, `declared` | `in_progress` | aucun |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Carte (`netmap`) | `chipWordOf` | `running` | `degraded` | `failed` | `stopped` | `in_progress` (« en cours ») | `unknown` |
| Page de statut (`status`) | `publicStateOf` | `operational` | `degraded` | `down` | `down` | `degraded` | machine muette : `down` ; sinon ne compte pas |
| API de l'annuaire et plan de déploiement | `shownStates` | le mot tel quel dans `state` | idem | idem | idem | idem | `""` |

**Ce qui reste à la carte** : une unité systemd n'a pas de conteneur, sa puce
lit son état actif (`systemdState`) ; un service déclaré que la machine ne
montre pas est `missing` (un écart, pas un état). Une puce est une unité :
son état vient de ses seuls conteneurs (`chipServiceOf`), avec le mode et la
vie de son service. La carte rend aussi, par machine, le pire de ses puces et
de celles de ses invités qui demande un geste (`worst` : `failed`,
`degraded` ou vide), et range ses puces, celles-là d'abord. La page Disponibilité
lit l'état de chaque page dans `pages` de `GET /api/status/components`
(`status.Worst`, le pire d'un composant, reste pour les sondes, tâches et
maintenances).

**Le verrou pris** : `store.ServicesWithOpenRun` (`internal/edge/store/actions.go`)
le lit, une fois par appel, avec le prédicat de l'index `action_runs_service_busy`
(`service_id` non nul, `queued`, `sent` ou `accepted`, hors `docker.rollback`) ;
aucune autre liste d'états ni de genres. Un run ouvert de n'importe quel genre
qui porte un `service_id` tient le service ; le veto ne le tient pas. La carte
(`netmap.Instance.Busy`), la page de statut (`facts.busy`), l'API de l'annuaire,
le plan de déploiement (`state`) et la liste « à traiter » le lisent par le
`reader.Reader`. Le service au verrou n'a pas de ligne « à traiter » le temps
du geste : le geste est la réponse à sa ligne, elle revient s'il échoue. La
fiche grise « Redéployer » d'après le `state` du plan et dit
`deploy.service_busy` ; elle ne relit plus `last_run`. Sur la page publique,
un service au verrou est « dégradé » (son mot le plus proche). Coût : une
lecture de plus par appel de la carte, de la page de statut, de l'annuaire et
de la liste ; un run `accepted` resté sans nouvelles garde le service « en
cours » jusqu'à `MaxRunDuration` (une heure), comme il garde le verrou.

## Comment la liste « à traiter » se lit

Ce qui a cassé ou attend une personne, en une liste (G1 R-G1-11). **Aucune
table** : `attention.List` (`internal/view/attention`) lit, à chaque appel, les
demandes, les machines, les alertes, l'état des services, leurs variables et
les adresses, chacun chez son composant. Rien n'est recopié : l'accueil et, à l'étape 11, les
jetons lisent la même fonction.

| Genre (`kind`) | Lu dans | Objet (`type`) | Depuis (`since`) | Écran (`screen`) |
| --- | --- | --- | --- | --- |
| `request_pending` | `verbrequest.Service.ListPending` : les demandes de verbe en attente | `verb_request`, nom de l'objet visé | le dépôt | `/` : la carte « Gestes à confirmer », seul lieu de la confirmation jusqu'à T11-17 |
| `machine_offline` | `machine.Service.List`, `Status.IsOffline` : agent actif, flux fermé (la pastille « Hors ligne ») | `machine` | le dernier signe de vie, sinon l'enrôlement | `/machines/{id}` |
| `address_bad` | `store.ListAddressFaults` : une adresse dont le dernier relevé a une ligne rouge (une ligne orange ou pas essayée n'en est pas une) | `address`, `hôte` + `chemin` | le relevé | `/services/annuaire/{service}/adresses` (l'onglet Adresses) |
| `address_unmigrated` | `store.ListUnmigratedAddresses` : un service dont la `public_url` n'est reprise par aucune de ses adresses : l'hôte est à un autre service (`065`, `070`) ou n'a pas de forme canonique (`070`, ARB-58). Un fait dérivé, aucune table ; la ligne s'éteint quand l'adresse existe ou par le geste `service.public_url.settle` | `service` | l'application de la migration `065` (`schema_migrations.applied_at`) | `/services/annuaire/{service}` (la fiche : le service n'a pas d'onglet Adresses) |
| `address_on_interface` | `store.ListAddressesOnHost` : une adresse de service dont l'hôte, en forme canonique, est celui de `public_url` (lu par `serve` au démarrage ; vide sans `public_url`). Un fait dérivé : la ligne s'éteint quand l'adresse est retirée ; rien n'est retiré par `serve` | `address`, `hôte` + `chemin` | la création de l'adresse | `/services/annuaire/{service}/adresses` |
| `alert_open` | `alert.Engine.List(open)` : **toute** alerte ouverte, `probe_password_removed` comprise (C-8) ; un genre d'alerte nouveau n'a rien à déclarer ici | le type de l'objet de l'alerte (`probe`, `container`…) | l'ouverture | `/alertes/alerte/{id}` (`alert.ScreenPath`) |
| `deploy_failed` | `directory.ShownStates` : un service géré ou libre en échec (`life = failed`) | `service` | la dernière écriture du service (`updated_at`) : aucune date de changement d'état n'est gardée | `/services/annuaire/{id}` |
| `rolled_back` | idem : revenu à la version d'avant | `service` | idem | idem |
| `awaiting_decision` | idem : une version attend votre décision | `service` | idem | idem |
| `stopped_by_error` | idem : un service lancé à la main en échec (un conteneur sorti en erreur, mort, qui redémarre ou dont la santé est mauvaise) | `service` | idem | idem |
| `variable_missing` | `Service.Variables` des services déjà lus, `ServiceVariable.IsMissingRequired` : un service qui a son dossier sur la machine (géré ou libre) dont une variable obligatoire, saisie, n'est pas posée selon le dernier rapport de son agent (ou n'a encore jamais été vue). Une ligne par service. Un service observé n'en a pas : aucun rapport ne dirait jamais sa variable posée | `service` | le dernier rapport qui l'a vue manquante, sinon la dernière écriture du service | `/services/annuaire/{id}/variables` (l'onglet Variables) |

- **Une ligne par sujet** (QA-32) : `alert_open` exclut les alertes dont le
  sujet a déjà sa ligne sous un autre genre, liste tenue dans `attention`
  (`alertsWithTheirOwnLine`) : `machine_lost`, que `machine_offline` dit déjà,
  et `service_rolled_back`, que `rolled_back` dit déjà. Chaque genre ajouté la
  complète. Un service dont la machine ne signale plus n'a pas de ligne : sa
  machine a la sienne.
- **Les genres** se déclarent une fois par `attention.Define`, sur le patron de
  `step.Define` ; libellé `attention.kind_<genre>` dans `fr.toml` et `en.toml`,
  le titre de son groupe (« Alertes ouvertes »).
  `TestR_G1_11_AKindWithoutLabelIsRefused` refuse un genre sans libellé.
  T06-05 a ajouté les quatre genres d'un service ; les étapes 6, 7 et 9
  ajoutent les leurs.
- **Les groupes** (décision de Lucas, 29/11/2026) : `List` rend un groupe par
  genre qui a des lignes, jamais un groupe vide ; le serveur regroupe, l'écran
  ne recalcule rien.
- **L'ordre** : les groupes dans l'ordre de déclaration des genres ; dans un
  groupe, celui du composant (demandes les plus anciennes, machines par nom, alertes
  les plus graves puis les plus récentes, services par nom).
- **Route** : `GET /api/attention` → `{"groups": [{kind, lines: [{kind,
  object: {type, id, name}, since, screen, alert_kind}]}]}` ; `alert_kind`, le
  genre de l'alerte, n'existe que sur une ligne `alert_open`. Session seulement : hors de `apiTokenRoutes`, un
  jeton reçoit 403 (`api_token.route_forbidden`) jusqu'à l'étape 11, qui
  l'ouvrira filtrée par sa portée, avec la marque des noms venus d'ailleurs.
  `diagnosis` n'existe pas avant l'étape 10. Sujets du direct : `verb_requests`,
  `machines`, `alerts`, `directory`, `containers`, `actions` ; une machine dont le flux se ferme publie `machines`
  (`machine.Service.Disconnect`), la ligne paraît sans recharger la page
  (`web/e2e/accueil-a-traiter.spec.ts`).
- **L'accueil**, seul écran qui la lit : la carte « À traiter » rend les
  groupes reçus tels quels, sans tri, regroupement, filtre ni ajout. Un pli
  fermé par groupe, son titre et son compte ; un clic le déplie sur ses
  lignes. Une alerte se lit par son titre (`alert.kind_<alert_kind>`) puis son
  objet ; une demande ou une machine, par son nom. Vide : « Rien ne vous attend. ». Elle remplace la
  carte « À configurer ». La tuile Alertes ne choisit plus de « plus
  urgente » (T05-20) : elle compte.

## Comment l'accueil se lit

De haut en bas (06 §4.3, DS 03b, T05-20). Rien n'y est calculé dans le
navigateur : chaque bloc rend une lecture du serveur.

| Bloc | Lu dans | Quand il paraît |
| --- | --- | --- |
| Bande de chiffres | `GET /api/counts` (machines, conteneurs, sondes et certificats, tâches, alertes) ; `GET /api/backups/overview` pour Sauvegardes | Dès qu'une machine existe |
| Premiers pas | `GET /api/first-steps` | Tant qu'une ligne n'est pas faite |
| À traiter | `GET /api/attention` (« Comment la liste « à traiter » se lit ») | Toujours ; vide : « Rien ne vous attend. » |
| Gestes à confirmer | `GET /api/verb-requests` | Tant qu'une demande attend ; seul lieu de la confirmation jusqu'à T11-17 |
| Ce qui tourne | `GET /api/machines`, `GET /api/projects`, `GET /api/directory/services`, ressources | Dès qu'une machine existe |

- **La bande** n'est jamais coupée : une tuile compacte `wrap` passe le texte
  à la ligne au lieu de le tronquer, et monte le chiffre au-dessus quand elle
  est étroite. Six tuiles sur une rangée à partir de 1260 px de contenu
  (barre latérale ôtée), sinon trois ; deux sous 560 px, où trois coupaient
  « Disponibilité » (`web/e2e/accueil.spec.ts` mesure 390, 1440 et 1920 px).
- **Ce qui tourne** : les tuiles des machines (`MachineTile`, celle de la liste
  Machines), puis celles des projets (`ProjectTile`, celle de la liste
  Projets), six de chaque au plus ; « Tout voir » mène à la liste entière.
  Sans projet, la grille finit par « Nouveau service » : une seule machine
  montre alors sa tuile et ce geste, sans projet ni environnement (R-OBJ-10).
  Les cartes de machine à trois jauges de l'ancienne vue d'ensemble n'y sont
  plus ; « Agent revenu en arrière » se lit dans « À traiter » (son alerte).

### Premiers pas

Les premiers gestes d'une installation, et s'ils sont faits. **Aucune table** :
`firststeps.List` (`internal/view/firststeps`) lit, à chaque appel, ce que
chaque composant sait déjà. C'est le seul lieu qui en juge ; l'écran
(`FirstSteps`, sur `Checklist` en lecture seule) affiche les lignes telles
quelles, la faite cochée et grisée, les autres avec un lien vers leur geste.

| Ligne (`step`) | Faite quand | Lu dans | Écran (`screen`) |
| --- | --- | --- | --- |
| `followed` « Cette machine est suivie » | La machine Kagu (`machine.LocalID`) a un agent actif (pas révoqué) | `machine.Service.Get` | `/machines` |
| `backup` « Envoyer les sauvegardes ailleurs » | Une cible restic ou une destination de Kagu existe ; un stockage Proxmox, sur l'hôte même, ne compte pas | `restic.Service.Overview` (ses `Targets`) | `/sauvegardes/destinations/nouvelle` |
| `deploy` « Déployer un premier service » | Un service déclaré est déployé | `reader.DeployedServiceIDs` (QA-24 : un ordre `docker.deploy` ou `docker.update` a écrit son dossier, ou un conteneur porte son label) | `/catalogue` (le catalogue, D6 §5) |
| `totp` « Protéger le compte par un code » | Le code à six chiffres est actif ; **absente en SSO** (`forward`) | `auth.Service.TOTPActive` | `/parametres#acces` |

- **Route** : `GET /api/first-steps` → `{"steps": [{step, done, screen}]}`,
  dans l'ordre de `firststeps.Steps`. **Vide quand tout est fait** : la carte
  disparaît. Session seulement : hors de `apiTokenRoutes`, un jeton reçoit 403.
  Sujets du direct : `machines`, `backups`, `actions`, `directory` ; le code
  n'a pas de sujet, la page le relit à son ouverture.
- **« Donner un domaine de base »** n'existe pas encore : le domaine de base
  naît avec D5 (étape 10), qui ajoute sa ligne (écart N-10,
  `docs/projet/v2/ecarts-dossier.md`). Aucune ligne pour la passkey (A6).
- **Coût** : un déploiement se lit dans les ordres, purgés après 90 jours
  (`action.Retention`), ou dans les conteneurs qui portent le label du service.
  Le seul service déployé, retiré de sa machine depuis plus de 90 jours, fait revenir la
  ligne ; la même lecture juge « redéployer » (QA-24), jusqu'au mode de D1.

## Comment l'opérateur entre dans l'interface

L'accès est un **mode**, stocké dans `auth_settings` et relu à chaque
requête : `none` (par défaut), `native` et `forward`. HTTP Basic n'existe
plus (R-A2-1) : un en-tête `Authorization: Basic` n'est lu par aucun mode.

- **`none`** : aucun compte, l'installation attend sa **première
  configuration** (décision du 17 octobre : « compte local créé au premier
  démarrage, avant tout »). Le serveur ne sert à qui atteint le port que de
  quoi créer le compte : le front compilé (page et fichiers), `GET
  /api/session` et `GET /api/i18n/{code}` pour s'afficher dans la langue
  réglée, `GET /api/auth` pour savoir où il en est, et `POST
  /api/auth/setup` (liste `beforeSignInRoutes` dans `route_access.go`,
  qui sert aussi la connexion en `native` ; `login` et `logout` y sont,
  et refusent hors de leur mode). Toute autre route de l'opérateur répond `401
  auth.setup_required`, **sans** `WWW-Authenticate` (le navigateur n'a aucun
  identifiant à demander), sur ses en-têtes, sans lire le corps ; hors
  `/api/`, une ligne dit d'ouvrir l'interface et de créer le compte. Le front
  voit `mode: none` et affiche l'écran de première configuration à la place
  de l'interface : identifiant et mot de passe deux fois (12 caractères au
  moins), ou le SSO. En `native`, la réponse de `setup` ouvre la première
  session et pose son cookie (mêmes règles que la connexion, R-A2-4 compris :
  en HTTP clair hors de la boucle locale, `403 auth.https_required` avant de
  juger le code, qui n'est pas usé) ; le front relit `/api/auth` et
  l'interface s'ouvre. **La
  création du compte exige le code de première configuration** (R-A2-5) :
  8 chiffres, 30 minutes, un seul usage, 5 essais faux au total puis il est
  brûlé (le bon compris). `sudo kagu admin setup-code` le tire, par le
  canal local de root (`POST /control/admin/setup-code`, « Le canal local de
  root ») ; refusé une fois le compte créé ; la base ne garde que son empreinte SHA-256,
  à laquelle l'empreinte du code saisi se compare par `ident.ConstantTimeEqual`
  (`setup_code_hash`, `setup_code_expires`, `setup_code_failures` dans
  `auth_settings`, migration `042`) et tout changement d'état de l'accès
  l'efface. Le champ `setup_code` de `POST /api/auth/setup` le porte,
  en `native` comme en `forward` ; refus `422 auth.setup_code_required` (absent),
  `422 auth.setup_code_wrong` (faux, compté), `409 auth.setup_code_unusable`
  (aucun tiré, échu ou brûlé). Il tient après un redémarrage, jusqu'à son
  échéance. Le tirage est au journal d'audit (`auth.setup_code_issue`, acteur `cli`, échéance, jamais la valeur). `serve` écrit en `WARN` « première configuration en attente »
  au démarrage en `none`. La contrepartie : il faut root sur la machine Kagu
  pour créer le compte, et cinq essais faux de n'importe qui brûlent le code
  (il se remplace). `setup` passe par le limiteur par adresse de la connexion
  (`allowPasswordAttempt`, `429` au-delà de la rafale) ; il ne protège pas le
  code : qui atteint le port le brûle en cinq requêtes d'une seule source.
  L'empreinte d'un code de huit chiffres se retrouve par force brute pour qui lit la base, qui peut de toute façon y écrire. Rien ne
  se fait sans compte, pas même lire.
- **`native`** : un compte, créé à la première configuration : identifiant
  (64 caractères, sans `:`), mot de passe de 12 caractères au moins et 72
  octets au plus (au-delà, bcrypt ne lit plus). Sans session, les routes de
  l'opérateur répondent `401 unauthorized`, sans `WWW-Authenticate` ; le
  front, `GET /api/session`, `GET /api/i18n/{code}`, `GET /api/auth` (sans
  le compte : `signed_in: false`), `login` et `logout` restent servis. Le
  front montre alors la page de connexion (nom, mot de passe, « Se
  connecter », le secours en petit), et y revient de lui-même quand une
  requête répond `401 unauthorized` (session morte). La barre latérale dit
  « Accès protégé · identifiant ».

  **La session** (R-A2-2, R-A2-3, `internal/fact/auth/session.go`).
  `POST /api/auth/login` juge nom et mot de passe par `Verify` (même file
  bcrypt bornée, même limiteur par adresse que le changement de mot de passe),
  puis tire **toujours** une session neuve : jeton de 256 bits
  (`ident.NewSecret`), identifiant de 16 hexadécimaux, empreinte par
  `ident.HashToken` en base (`operator_sessions`). La session que la requête
  présentait est fermée et son cookie écrasé : un cookie posé avant la
  connexion (par un autre serveur de `localhost`, W-F1) n'ouvre rien après.
  Refus `401 auth.login_failed` (jamais lequel des deux est faux), `429`.
  Le cookie : sur HTTPS (`r.TLS`, ou `X-Forwarded-Proto: https` d'un pair de
  `trusted_proxies`, `pageAddress`), `__Host-kagu_session`, `Secure`,
  `HttpOnly`, `SameSite=Strict`, `Path=/`, 12 h ; sur la boucle locale en
  HTTP (le tunnel SSH, `http://localhost:8080`), `kagu_session_local`, sans
  `Secure`, accepté **seulement** d'un pair et d'une adresse cliente
  (`clientAddress`) de boucle locale, sans `X-Forwarded-Proto` : derrière un
  mandataire de confiance sur `127.0.0.1`, tout client a un pair de boucle
  locale. Ailleurs, en HTTP clair, aucune session ne s'ouvre :
  `403 auth.https_required` (R-A2-4). Le nom des cookies vient de
  `internal/kit/brand`. Une requête ne lit que le cookie qu'elle porterait
  (`sessionCookieKind`) : `__Host-kagu_session` sur HTTPS seulement, le
  cookie local d'un client de boucle locale seulement. La session garde le
  cookie sous lequel elle est née (`cookie_kind`, `host` ou `local`) et ne se
  reprend que présentée sous celui-là : un jeton recopié sous l'autre nom
  efface sa session (E02-07). Chaque requête relit la session par l'empreinte du
  jeton : morte après 2 h sans requête ou à 12 h, ouverte pour un autre
  compte, ou présentée sous un autre cookie, elle est effacée et la requête
  reçoit `401`. `seen_at` ne s'écrit
  qu'une fois par minute ; une écriture ratée (disque plein) ne ferme rien.
  `POST /api/auth/logout` ferme la session et efface les deux cookies.
  **Un flux ouvert par une session se ferme avec elle** (R-A2-12) :
  `/api/events` et le suivi des journaux attendent la fin de leur session sur
  un canal (`WatchSession`, le patron de `machine.Session.Done`), que ferment
  la déconnexion, la fermeture depuis la liste, le changement de mot de
  passe, le canal local de root, l'écart d'identité en `forward` et un minuteur
  posé à l'échéance (2 h sans requête, 12 h). Le flux se termine dans la
  seconde ; le navigateur revient et reçoit `401`. Au ping (15 s),
  `authorizationLapsed` relit aussi la session : c'est le filet pour une
  session effacée par un autre processus.
  Réglages › Accès liste les sessions vivantes (`GET /api/auth/sessions` :
  navigateur, adresse au /64, vue il y a, `current` pour la sienne), en ferme
  une (`DELETE /api/auth/sessions/{id}`, 404 si inconnue ; la sienne efface
  aussi le cookie) ou toutes les autres
  (`POST /api/auth/sessions/actions/close-others`, `{closed}`). Changer le
  mot de passe (`PUT /api/auth/password`, `current` exigé) ferme toutes les
  autres sessions, pas la sienne (R-A2-9). Le journal d'audit nomme
  l'opérateur par sa session : acteur `operator`, nom = identifiant de la
  session, libellé = le compte (`operator:<id>` dans `requested_by` des
  ordres et `created_by` des silences, signé avec l'ordre). Ce que l'écran
  montre comme acteur est le compte : le libellé est recopié au geste
  (`requested_by_label`, `created_by_label`, migration `049`), jamais relu
  dans `operator_sessions`, qu'une session fermée efface. La contrepartie : le front, la langue et la version de Kagu
  (`GET /api/session`) se lisent sans session, comme en `none`, pour que la
  page de connexion s'affiche dans la langue réglée.

  **Le code à six chiffres** (TOTP, R-A2-6, R-CNX-2,
  `internal/fact/auth/totp.go`). Proposé, jamais imposé : sans lui, la
  connexion ne demande que le mot de passe. L'algorithme est écrit dans le
  dépôt sur `crypto/hmac` et SHA-1 (décision QA-09), tenu par les vecteurs
  des RFC 4226 et 6238 : pas de 30 s, un pas de marge de part et d'autre,
  comparaison en temps constant des trois codes valables
  (`ident.ConstantTimeEqual`). Un code ne sert
  qu'une fois : `totp_last_step` garde le dernier pas servi, et la base ne
  l'avance que s'il vient après (`ConsumeTOTPStep`, une seule requête) ; le
  même code rejoué dans sa fenêtre, ou le code du pas d'avant, est refusé.
  Pas de codes de secours : root est le secours (`admin reset-totp`).
  - **Poser** : `GET /api/auth/totp/proposal` tire un secret de 160 bits
    (base 32) et rend l'URI `otpauth://` et son QR code (image PNG en data
    URI, `rsc.io/qr`, la seule dépendance ajoutée) ; rien n'est gardé.
    `POST /api/auth/totp` `{password, secret, code}` garde le secret,
    scellé, si le mot de passe est juste puis le code juste ; son pas est
    servi : il n'ouvre pas la connexion qui suit. Le mot de passe se juge
    avant le code, par `Verify`, le limiteur de la connexion et les échecs du
    compte (R-A2-16) : une session volée ne pose pas un code dont elle seule
    aurait le secret (FIX-REVUE-TOTP). Coût : une question de plus à la pose.
    Refus `403 auth.current_password_wrong`, `422 auth.totp_secret_invalid`
    (pas 160 bits), `422 auth.totp_wrong`, `409 auth.totp_active`. La première configuration
    le propose en marche 3 (« Activer », « Plus tard »), Réglages › Accès
    aussi.
  - **Retirer** : `DELETE /api/auth/totp` `{password}`, jugé par `Verify`
    et le limiteur de la connexion ; faux, `403 auth.current_password_wrong`.
  - **Se connecter** : après un mot de passe juste, sans code,
    `401 auth.totp_required` sans session ; la page ouvre un second écran et
    renvoie nom, mot de passe et code. Faux, échu ou déjà servi,
    `401 auth.totp_wrong` (jamais lequel). Le mot de passe se juge avant le
    code : un code juste avec un mot de passe faux ne dit rien.
  - **L'heure du serveur** (E02-21) : `GET /api/auth` rend `server_time`,
    l'heure de l'horloge qui juge le code, lue sans session. L'écran du code
    (connexion, activation) la montre en heure et minute, dans le fuseau du
    navigateur, et la fait avancer : l'opérateur la compare à son téléphone.
    Le jugement ne change pas, et un code faux reçoit la même réponse quel que
    soit l'écart : dire « ce code aurait été juste à 5 min près » serait un
    oracle qui multiplie les chances de deviner. Une horloge qui dérive se
    voit à l'alerte « Horloge du serveur non synchronisée » (paragraphe
    suivant : l'horloge de la machine Kagu).
  - **L'horloge de la machine Kagu** (`internal/kit/clocksync`,
    `internal/domain/alert/source_clock.go`). `serve` lit l'état que le noyau
    tient (`adjtimex`, en lecture seule, sans droit) au démarrage puis chaque
    minute : synchronisée tant que l'erreur maximale reste sous 16 s, le seuil
    que `timedatectl` lit aussi. Aucun appel à un serveur de temps : Kagu ne
    mesure pas l'écart, il voit que plus rien ne corrige l'horloge. Non
    synchronisée depuis 15 min, l'alerte `clock_unsynced` s'ouvre ; elle se
    ferme à la première lecture synchronisée. Le délai couvre la
    synchronisation d'un démarrage (une à deux minutes) ; une horloge libre ne
    dérive pas de 30 s en 15 min. Le début de la perte vit en mémoire : un
    redémarrage de `serve` relance le délai, une alerte ouverte reste ouverte.
    **Ce que ça coûte** : le noyau ne passe en « non synchronisé » que quand
    l'erreur maximale atteint 16 s, soit environ neuf heures après l'arrêt du
    démon de synchronisation ; une horloge déjà fausse mais tenue pour
    synchronisée (un démon qui suit une mauvaise source) n'alerte pas.
  - Les échecs comptés par compte : voir le paragraphe suivant.

  **Les échecs comptés par compte** (R-A2-16, W-M4,
  `internal/fact/auth/failures.go`). Le limiteur par adresse reste devant
  (rafale de 10, puis un essai toutes les 6 s) ; il ne voit pas une force
  brute répartie : 65 536 sources /64 d'un /48 IPv6 font dix essais chacune,
  et les trois codes valables à chaque instant tombent en quelques heures.
  Le compte a donc ses propres compteurs, dans `auth_settings` (une seule
  ligne : il n'y a qu'un compte), **écrits dans la transaction de la
  tentative** (`ChangeAccountFailures` lit, change et écrit sous le verrou
  d'écriture : deux tentatives en même temps comptent deux fois, et une
  seule suspension s'ouvre).

  | Seuil | Valeur par défaut | Clé de `config.toml` | Effet |
  | --- | --- | --- | --- |
  | Codes faux d'affilée | 5 (1 à 5 : la colonne ne tient pas plus) | `totp_max_failures` | Le code est suspendu |
  | Durée de la suspension | 15 min | `totp_lock_minutes` | Tout code, **le juste aussi**, est refusé jusque-là : `401 auth.totp_locked` à la connexion, `403` à la redemande, avec `until` (la page dit « Code suspendu jusqu'à 14:32 ») |
  | Mots de passe faux dans l'heure | 20 | `password_failures_per_hour` | Le compte ralentit |
  | Intervalle d'un compte ralenti | 30 s | `password_pace_seconds` | Un essai à la fois, toutes sources confondues : `429 auth.account_slowed`, sans même comparer le mot de passe |

  - **Le code** : un code faux (ou déjà servi) à la connexion ou à la
    redemande incrémente `totp_failures` ; au seuil, `totp_locked_until` =
    maintenant + durée et le compte repart de zéro. Un code juste remet le
    compte à zéro (la requête qui sert le pas vérifie aussi que la suspension
    est finie : un code juste lancé en même temps que le dernier faux ne
    passe pas). Seul un code jugé compte : un mot de passe faux n'y touche pas.
  - **Le mot de passe** : faux à la connexion, à la redemande, au changement
    de mot de passe ou au retrait du code, il incrémente
    `password_failures_hour` dans l'heure qui commence au premier échec ; juste,
    il remet le compteur à zéro. Au seuil, un essai de moins de 30 s
    après le précédent répond `429 auth.account_slowed`.
  - **L'alerte** : la suspension ouvre l'alerte `totp_locked` (danger, objet
    « compte », catégorie `access`) avec l'adresse de la dernière source et
    l'heure de la fin. `auth` rend le fait (`AccountAlerter`), `serve` le
    branche sur les alertes. Elle se résout par `admin unlock`, par un code juste
    ou par le retrait du code ; **pas à l'échéance seule** : tant qu'aucun code
    juste ne revient, elle reste. « À traiter » (T05-19) n'existe pas encore :
    l'alerte suffit.
  - **Le secours** : `sudo kagu admin unlock` remet les deux compteurs
    à zéro (voir « Le canal local de root »).
  - **Ce que ça coûte** : qui connaît le mot de passe suspend le code de
    l'opérateur en cinq essais, de n'importe où, et qui l'ignore ralentit
    la connexion en 21 ; l'opérateur n'a alors que le délai ou root. Chaque
    essai de mot de passe admis écrit son instant en base, dans la
    transaction qui le juge (`password_last_attempt`) : une écriture de plus
    par essai, mais un redémarrage de `serve` ne rend aucun essai.

  **La redemande du niveau 4** (R-A2-7, R-CNX-6, `internal/fact/auth/reauth.go`).
  Le mux lit le niveau de chaque route au registre des gestes
  (`verb.Default.ByRoute`, `Verb.AsksReauth`) : un geste de niveau 4 passe
  par `requireFreshReauth`, sous l'accès de l'opérateur. En `native`, la
  session de la requête doit avoir un `reauth_at` de moins de cinq minutes
  (`auth.RequireFreshReauth`), sinon `403 auth.reauth_required` et rien ne
  s'exécute. `reauth_at` d'une autre session ne vaut pas. En `forward`, rien
  n'est redemandé : le SSO règle la fraîcheur de sa session (R-A2-8).
  `POST /api/auth/reauth` `{password, code}` (code exigé s'il est actif ;
  limiteur et file bcrypt de la connexion) pose `reauth_at` sur la session
  et lui tire un **jeton neuf**, dans un cookie neuf : le jeton présenté
  avant ne vaut plus (R-A2-3), l'identifiant reste, les flux et l'audit
  suivent la session. Refus `403 auth.current_password_wrong`,
  `auth.totp_required`, `auth.totp_wrong` ; `409 auth.no_password` en
  `forward`. Côté écran, `ConfirmGesture` (mode `reauth`, brique B-4) est la
  seule fenêtre : le client (`api/client.ts`) reçoit le `403`, la porte
  d'accès ouvre la fenêtre (mot de passe, code s'il est actif ; en SSO, la
  phrase `auth.reauth_sso` et rien à saisir), puis le geste se rejoue une
  fois. Aucune route réelle n'est encore de niveau 4 (E4, D7, E5 viendront) :
  les tests le prouvent sur un geste témoin inscrit au registre du test.
  La contrepartie : une redemande coûte un bcrypt, et en `forward` un geste
  de niveau 4 part sans rien retaper.

  **Les gestes de l'accès au registre.** Changer le mot de passe, poser ou
  retirer le code, fermer une session, fermer les autres sont de niveau 3
  (`internal/gesture/verb/auth.go`) : aucun jeton, sans cible, avec leur
  raison. `GET /api/session` ne donne au front que les verbes ouverts aux
  jetons (la puce « MCP »). Fermer une session (la sienne, une de la liste,
  les autres) s'écrit au journal (`auth.close_session`) ; le code posé,
  retiré, ou retiré par root aussi (`auth.totp_enable`, `auth.totp_disable`,
  `auth.totp_reset`), sans son secret.
- **`forward`** (« SSO » dans l'interface et la documentation ; *mandataire* ne
  désigne que le reverse proxy de `trusted_proxies`) : Kagu derrière un
  SSO en amont qui authentifie (Authelia en `forwardAuth` de Traefik) et lui transmet l'identité dans
  un en-tête, `Remote-User` par défaut (lettres, chiffres et `-`, 64
  caractères au plus). Passe seulement une requête venue d'un pair de
  `trusted_proxies`, **qui prouve être passée par le mandataire** (le reverse proxy ; voir
  ci-dessous) **et** qui porte cet en-tête non vide ; tout le reste
  répond `401`, sans `WWW-Authenticate` : pas de double connexion. Hors `/api/`, le corps dit en une ligne de passer par
  le SSO, et que, SSO en panne, `sudo kagu admin auth-mode native
  -username <nom>` rend un compte sur la machine.
  L'identité voyage dans le contexte de la requête jusqu'à `/api/auth`, et
  la barre latérale dit « Protégé · SSO · identité ». Sous Paramètres, la
  section Accès le dit en phrase (l'en-tête cru, l'identité reçue) et montre
  **qui peut entrer** : `allowed_users` de `GET /api/auth`, la liste
  `forward_users`, ou, sans liste, l'avertissement que toute identité du SSO
  passe. Tout
  repose sur trois réglages du déploiement : `trusted_proxies` limité à
  l'adresse du mandataire seul, un mandataire qui écrase l'en-tête
  envoyé par le client (Traefik `authResponseHeaders`), et le secret
  partagé. Kagu en rattrape une part : un préfixe de `trusted_proxies`
  plus large qu'une adresse fait un `WARN` au démarrage, et un en-tête
  d'identité présent plusieurs fois (le mandataire a ajouté au lieu
  d'écraser) répond `401`. Un mandataire qui laisse passer l'en-tête du
  client seul ouvre tout. Un mode inconnu trouvé dans la base ferme encore
  l'interface en `503`.

  **Le secret du mandataire.** Une adresse de `trusted_proxies` ne prouve pas
  que la requête vient du mandataire : en mode host, `127.0.0.1/32` est
  l'adresse de tous les processus de la machine, et l'un d'eux qui joint le
  port en direct écrirait `Remote-User` et serait l'opérateur. La clé
  `forward_secret_file` désigne un fichier d'une ligne (32 caractères au
  moins, ASCII visible), lu au démarrage par `internal/kit/proxysecret` : un
  fichier illisible, trop court, de plus d'une ligne ou lisible par les
  autres comptes (`mode & 0007`, le groupe peut lire : `0640 root:kagu`)
  arrête `serve`, et le secret n'est jamais journalisé. Le mandataire le pose
  dans l'en-tête `X-Kagu-Proxy-Secret` (`brand.ProxySecretHeader` ;
  Traefik : `headers.customRequestHeaders`, qui remplace la valeur du
  client). `checkForward` et `trustedIdentity` exigent **exactement une
  valeur** égale au secret, comparée par `ident.ConstantTimeEqual` (temps
  constant sur des empreintes SHA-256, pour ne rien dire de sa longueur ;
  seule comparaison de ce genre hors du préfixe du mandataire restic et de
  la signature d'une alerte, gardée par `TestOneDefinition_SecretCompare`,
  ARB-19), **en plus** du pair
  de confiance ;
  sinon `401`, et un `WARN` qui ne cite pas la valeur reçue. L'en-tête est
  retiré de la requête avant les gestionnaires. Sans secret configuré :
  - si un préfixe de `trusted_proxies` couvre la boucle locale (`127.0.0.0/8`
    ou `::1`, `TrustsLoopback`), l'activation du mode `forward` est refusée
    (`422 auth.forward_secret_required`) ;
  - si le mode `forward` est **déjà** actif dans la base (installation
    d'avant), l'accès est gardé, mais `serve` écrit un `WARN` à chaque
    démarrage (la configuration seule ne connaît pas le mode, il est dans la
    base : l'avertissement est dans `runServe`, pas dans `wideProxyWarnings`)
    et `GET /api/auth` ajoute `forward_insecure: true`, que la carte
    la section Accès de Paramètres montre en avertissement ;
  - un pair qui n'est pas la boucle locale (Traefik en conteneur, en `/32`)
    garde le comportement d'avant : cru sur son adresse. Le secret reste
    recommandé.
  Le secret protège de ce qui joint le port sans passer par le mandataire ;
  il ne protège pas d'un compte qui lit `forward_secret_file` ou la
  configuration de Traefik.

  **La seconde serrure : `forward_users`.** Le SSO dit *qui* est
  l'utilisateur ; il n'a pas à dire si Kagu l'admet. La clé
  `forward_users = ["lucas"]` de `config.toml` (relue au démarrage seulement,
  comme `trusted_proxies` : ce qui garde la porte ne se change pas par cette
  porte) est une liste blanche. `checkForward` la juge **après** le pair, le
  secret et l'en-tête unique : une requête qui échoue à l'un d'eux reste un
  `401` et n'apprend rien sur la liste. Une identité non vide qui n'y figure
  pas répond `403 auth.forward_forbidden` (JSON pour l'API, une ligne de texte
  qui nomme l'identité pour une page, jamais en cache) et un `WARN` « identity
  not in forward_users » (identité tronquée à 64 caractères, sans caractère de
  contrôle, pair, chemin). Un seul point : tout ce que garde `requireOperator`
  (le front, `/api/…`, `/api/events`, les flux de journaux) passe par lui.
  - **Liste absente ou vide : toute identité que le SSO transmet.**
    C'est le comportement d'avant, aucune installation ne casse.
  - **Comparaison exacte, casse comprise**, sur l'identité déjà rognée des
    espaces en bord (`lucas ` vaut `lucas`, `Lucas` ne le vaut pas) :
    Authelia transmet l'identifiant tel qu'il le déclare. Une faute de casse
    dans `config.toml` ferme la porte ; le `WARN` dit l'identité reçue.
  - **Une liste fausse arrête `serve`** (et `kagu auth status`) :
    entrée vide, espace en bord, caractère de contrôle, plus de 64 caractères,
    plus de 64 entrées, doublon.
  - **Activer le mode `forward`** depuis une identité que la liste refuserait
    est refusé (`422 auth.forward_user_not_listed`) : même garde-fou que
    l'en-tête absent, on ne s'enferme pas en activant.
  - **Une liste posée après l'activation** peut, elle, enfermer l'opérateur :
    la sortie est de corriger `config.toml` et de redémarrer `serve`, ou de
    revenir à un compte par `sudo kagu admin auth-mode native`.
  - **Un jeton d'API n'est pas une identité du SSO** : il est jugé
    avant le mode (« Comment un agent IA lit Kagu ») et la liste ne le
    juge pas. Retirer quelqu'un de la liste ne révoque donc pas les jetons
    qu'il a tirés (Paramètres → Agent IA → Jetons d'API).
  - **Le journal d'audit** nomme l'acteur par sa session quand elle existe
    (`operator:<id>`, libellé = l'identité transmise, `operatorName`, 64
    caractères au plus), par l'identité seule sinon ; la liste ne le change
    pas.
  - Hors périmètre : les groupes (`Remote-Groups`).

  **La session en `forward`** (R-A2-17, W-M5, `admitForward`). La session
  **s'ajoute** à la garde du mandataire, elle ne la remplace jamais :
  1. `checkForward` passe **d'abord**, à chaque requête, cookie ou non (pair,
     secret, en-tête unique, `forward_users`). S'il refuse, la session que
     porte le cookie présenté est supprimée (`ClosePresentedSession`), et la
     réponse reste la sienne (`401`, ou `403` hors liste). Un cookie volé,
     présenté par un conteneur qui joint `serve` par `docker0`, sans le
     mandataire ni son secret, n'ouvre rien et meurt.
  2. Ensuite seulement, le cookie est relu (`ResumeForwardSession`) et son
     `identity` comparée à l'en-tête : une autre identité (le SSO a changé
     d'utilisateur) supprime la session, efface le cookie et répond `401`.
  3. Sans session vivante, la requête admise en ouvre une
     (`OpenForwardSession`) et pose le cookie, aux mêmes règles qu'en
     `native` (R-A2-4 : en HTTP clair hors de la boucle locale, aucune ne
     s'ouvre, la garde suffit à la requête).
  La session sert à lier les flux (R-A2-12) et l'audit, et se liste sous
  Paramètres comme en `native`. La contrepartie : un client sans cookie (un
  `curl` derrière le SSO) ouvre une session par requête ; les mortes
  s'effacent à chaque ouverture, les vivantes restent jusqu'à 2 h.

Gardé : le front, tout `/api/…`, `/api/events` et les flux de journaux (en mode
`none`, tout cela sauf les routes de la première configuration). Un Bearer de
jeton d'API n'y fait pas exception : il lit les 25 routes de la liste fermée, et
aucune autre (« Comment un agent IA lit Kagu »). Ouverts, chacun avec sa
propre preuve ou par conception : `/agent/…` (la clé de l'agent), `/ping/…`
(le jeton) et `/statut…` (public). Le
jugement porte sur le motif de route enregistré, et le test
`TestAuthNative_GuardsEveryOperatorRouteAndLeavesTheOthersOpen` fige la
liste des ouvertes ; son jumeau `TestAuthForward_…` vérifie la même liste
en mode `forward`, et `TestFirstSetup_ServesOnlyTheSetupRoutesAndLeavesTheOthersOpen`
en mode `none`, avec les routes de la première configuration.

**Un changement d'état ne laisse rien derrière lui.** `serve` n'a pas de
délai de lecture : un client peut retenir le corps d'une écriture aussi
longtemps qu'il veut. Une fois la requête admise sur ses en-têtes, le corps
d'une écriture est donc lu en entier (jusqu'à 1 Mio, la borne commune ; un
corps trop gros est rendu tel quel au handler, qui répond comme avant), puis
l'état relu : s'il a changé entre-temps, `409 auth.state_changed`. Un anonyme
face à une interface gardée est refusé avant toute lecture du corps. L'état
qui a admis la requête voyage dans son contexte. Changer le mot de passe
et activer le comparent à l'état stocké **dans la même transaction
que l'écriture** : de deux activations simultanées, une seule gagne. Les
écritures qui accordent une autorité durable (jeton d'API, jeton
d'enrôlement, réenrôlement) le comparent aussi juste avant d'agir, sous un
verrou que l'activation prend du changement d'état jusqu'à la révocation des
jetons d'API. Ainsi rien de ce qu'elles accordent ne s'écrit entre les deux.
Un flux ouvert (le
direct, le suivi d'un journal) relit l'état à chaque ping de 15 s et se ferme
s'il n'est plus le même : le navigateur revient et se fait juger.

Vérifier coûte un bcrypt (~100 ms), payé seulement à la connexion et au
changement de mot de passe : ensuite la session porte l'opérateur. Une seule
vérification lente à la fois. Les essais sont limités par adresse (celle que
`trusted_proxies` résout) : rafale de 10, puis un essai toutes les 6 s,
`429` au-delà ; une requête qui porte une session ne compte pas. Ce frein ne
voit que la source : les échecs du **compte** se comptent à part, toutes
sources confondues (voir « Les échecs comptés par compte »).

La file de la vérification lente est bornée : une tentative admise par le
limiteur attend la place unique (un canal d'une place, pas un mutex) derrière
**neuf** autres au plus, soit la rafale entière qu'une adresse a le droit de
présenter : plusieurs onglets qui se connectent ensemble attendent leur tour.
Au-delà, refus
immédiat, `429` avec `Retry-After` (comme le limiteur) et un `WARN`
« interface authentication queue full » : sans cette borne, quelques adresses
admises faisaient grossir la file plus vite que bcrypt ne la vide, et la
vérification de l'opérateur (après un redémarrage ou un changement de mot de
passe) attendait derrière sans fin. L'attente suit la requête : un client
parti rend sa place sans coûter de bcrypt, et sa réponse (`503`) n'est pas
notée comme un échec. Une session ne fait jamais la queue.

La contrepartie : pendant une attaque qui garde la file pleine (il faut pour
cela plus d'essais admis que bcrypt n'en traite, soit plusieurs adresses ou
/64 distincts), l'opérateur qui se connecte reçoit lui aussi `429` et réessaie après `Retry-After` ; admis, il passe en
dix bcrypt au plus. Avant, il entrait toujours dans la file, mais derrière
toutes les tentatives admises, et elle grossissait tant que l'attaque durait.
Une place réservée à l'identifiant connu a été
écartée : la différence entre `429` et `401` dirait à un anonyme si
l'identifiant essayé est le bon, et il s'en servirait pour occuper la place.

### Limiteurs par adresse

Tous les limiteurs que l'anonyme atteint (pings, enrôlement et ouverture du flux
des agents, page de statut et son direct, jetons d'API inconnus,
échecs d'authentification de l'interface) comptent par **clé de source** :
l'adresse en IPv4 (une IPv4 mappée en IPv6 aussi), le **/64** en IPv6. Un
abonné IPv6 reçoit au moins un /64 et choisit à l'intérieur autant d'adresses
qu'il veut : une clé par adresse complète lui donnerait autant de seaux
pleins. Seule la clé de limitation est agrégée ; l'adresse notée dans les
pings et le journal reste complète. Un réseau domestique ou un site derrière
un même /64 partage donc un seul budget. La clé se calcule dans
`ratelimit.BySource` et `ratelimit.SourceSlots` : l'appelant passe l'adresse
lue, il ne peut pas oublier le /64. Les seaux oubliés depuis 10 min (30 min
pour l'authentification) sont balayés au passage d'une requête, au plus
toutes les 5 min, sans goroutine.

**Table pleine (`MaxSources` = 4 096 adresses).** Le limiteur balaie d'abord,
puis **oublie l'adresse vue il y a le plus longtemps** et compte la nouvelle :
une source neuve n'est jamais refusée pour cette seule raison (coût O(1) par
requête, mémoire bornée). Une rafale de 4 096 adresses inventées sur `/ping`
ne fait donc plus refuser le vrai jeton d'une tâche (essai E02-19).
**Le coût** : une rafale assez large fait oublier ses propres adresses et en
retrouve un seau plein ; c'est la limite globale qui borne ce crédit.

**Limite globale** (toutes adresses confondues, par minute, rafale d'autant),
pour les deux compteurs que l'anonyme remplit. Chaque compteur a son
limiteur, sa table et sa limite, sans rien de commun :

| Compteur | Appels de `NewBySourceWithGlobal` | Défaut | Réglage | Pourquoi cette valeur |
| --- | --- | --- | --- | --- |
| Connexion : échecs de l'interface, changement de mot de passe, jetons d'API inconnus | `authLimit` (`server.go`) | 120 | `auth_global_per_minute` | ~100 ms de bcrypt par tentative : 120 par minute prennent un cinquième d'un cœur |
| Pings | `ping.New` (`ping/handler.go`) | 6 000 | `ping_global_per_minute` | une lecture indexée par ping : 100 par seconde se tiennent ; une rafale de 6 000 couvre des milliers de tâches lancées à la même minute |

Les autres limiteurs par adresse (relais, page de statut et son direct,
journal des refus, enrôlement des agents) ont l'oubli, sans limite globale :
leur table est la leur, ils ne prennent rien aux deux compteurs ci-dessus.
Un refus de la source ne coûte rien à la limite globale ; la **boucle locale
n'est jamais comptée dans celle de la connexion** : root garde l'accès de
secours pendant une attaque (derrière un mandataire hors `trusted_proxies`,
toutes les requêtes semblent venir de la boucle locale et y échappent).
**Ce que voit un opérateur légitime** quand une rafale sature la limite
globale de la connexion : `429` avec `Retry-After` sur la page de connexion,
jusqu'au retour du crédit (120 par minute au plus) ; il se connecte par la
boucle locale en attendant. Pour les pings, une tâche reçoit `429` et réessaie.

L'API : `GET /api/auth` (mode, identifiant — en `forward`, l'identité de
la requête —, en-tête en `forward`, `forward_insecure` quand le mode
`forward` n'a pas de secret sur une boucle locale de confiance,
`allowed_users` — la liste de `forward_users`, triée, en `forward` seulement ;
`null` quand elle est vide et dans les autres modes —, date d'activation,
longueur minimale ; jamais l'empreinte), `POST /api/auth/actions/enable`
`{username,password}` ou `{mode:"forward",header}`,
`PUT /api/auth/password` `{current,password}`
(`409 auth.no_password` en `forward`) ; refus en clés `auth.*`. **Changer le
mot de passe exige le mot de passe actuel** : absent ou faux, `403
auth.current_password_wrong`, rien n'est écrit, et le nouveau n'est même pas
haché. Il est jugé par la même vérification bcrypt que la connexion (file
bornée) et sous le même limiteur par adresse : un faux compte comme un
échec de connexion, `429` après la rafale. Une session ouverte seule ne
suffit donc plus à changer le mot de passe. La réponse ajoute `api_tokens`,
le nombre de jetons d'API vivants : l'écran le dit après le changement et
renvoie à la liste des jetons pour les révoquer. **Coût** : un mot de passe perdu
ne se change pas par cette route ; le secours passe par la machine Kagu, en
root (« Le canal local de root »). Seuls
`GET /api/auth` et l'activation répondent en mode `none` ; une fois un
compte en place, l'activation exige ce compte et répond `409
auth.already_enabled`. **Garde-fou
du mode `forward`** : l'activation est refusée (`422
auth.forward_header_missing`) si la requête qui active ne porte pas déjà
l'en-tête, non vide et présent une seule fois (la même lecture que
chaque requête, R-A2-17), depuis un pair de confiance, et le secret s'il est
configuré ; on ne peut donc pas s'enfermer dehors depuis l'interface. Elle
l'est aussi (`422 auth.forward_secret_required`) tant que le secret manque
et que la boucle locale est de confiance, et (`422
auth.forward_user_not_listed`) si l'identité qui active n'est pas dans une
liste `forward_users` non vide. Mot de passe perdu ou SSO en
panne : le canal local de root, ci-dessous. `kagu auth status` (sous
le compte du service, lecture seule de la base) dit le mode et
l'identifiant, ou l'en-tête et les identités admises en `forward` (la liste
de `config.toml` telle que la commande la lit, que `serve` ait été
redémarré ou non).

### Le canal local de root

Ce qui refait un accès perdu n'est pas un geste de l'interface (R-A2-10) :
c'est root, sur la machine Kagu, par la socket `state_dir/control.sock`.
`kagu auth disable`, `POST /api/auth/actions/disable` et le bouton
« Désactiver » sont retirés : plus rien ne ramène l'installation à la
première configuration.

**Qui entre.** Les routes `POST /control/admin/…` ne sont servies que par
la socket, jamais par le port, et au seul pair d'uid 0 (R-A2-11). L'uid est
lu par `SO_PEERCRED`, une fois par connexion, par `internal/kit/peercred`
(`Listen`, `Peer`, `ConnContext`, `OnlyUID`), seul code du dépôt qui lit
l'uid d'un pair ; il juge l'uid, jamais le groupe. Tout autre uid, ou un
pair dont l'uid ne se lit pas, reçoit `403`, `setup-code` compris (avant
T02-08, tout pair de la socket pouvait tirer le code). `/api/manifest/…`
reste servi au compte du service comme à root.

**La commande** : `sudo kagu admin <geste> [-config chemin]`, serveur
en marche (sinon « le serveur ne tourne pas »). Un compte qui n'est pas
root est refusé par la commande, pour tout geste, avant la configuration,
toute saisie et la socket : « Réservé à root », code de sortie 2 (E02-12).
Le serveur le refuse de toute façon, par l'uid ; son `403` se dit par le
même refus.

| Geste | Route | Effet |
| --- | --- | --- |
| `setup-code` | `setup-code` | Tire le code de première configuration (ci-dessus) ; refusé une fois le compte créé |
| `reset-password` | `reset-password` | Nouveau mot de passe, demandé deux fois sur le terminal (`/dev/tty`), sans écho, jamais sur l'entrée standard. Ferme **toutes** les sessions ; ne révoque pas les jetons d'API. Refusé en `forward` (pas de mot de passe) et sans compte (le compte se crée par la première configuration, avec un code) |
| `reset-totp` | `reset-totp` | Retire le code à six chiffres (téléphone perdu) : le mot de passe seul ouvre de nouveau la session. Rien n'est demandé, les sessions restent. Refusé sans code actif (« rien à retirer »), en `forward` et sans compte. Audit `auth.totp_reset` |
| `unlock` | `unlock` | Remet à zéro les échecs du compte (R-A2-16) : lève la suspension du code et le ralentissement du compte, résout l'alerte `totp_locked`. Refusé en `forward` et sans compte. Audit `auth.unlock` |
| `auth-mode native -username <nom>` | `auth-mode` | Passe à un compte, mot de passe demandé deux fois. Ferme toutes les sessions |
| `auth-mode forward [-header Remote-User]` | `auth-mode` | Passe derrière le SSO, ou change l'en-tête en `forward`. Ferme toutes les sessions |
| `sessions close-all` | `sessions/close-all` | Ferme toutes les sessions (un `WARN` au journal de `serve`, pas de ligne d'audit) |
| `tokens revoke-all` | `tokens/revoke-all` | Révoque tous les jetons d'API |
| — (`upgrade`) | `GET health`, `POST backup/pre-upgrade`, `POST releases/import` | Préparent une montée de `serve` (ci-dessous, et « La montée du serveur : upgrade ») ; `setup` appelle `health`, et `releases/import` sur la version qu'`install.sh` a laissée |
| — (`setup`) | `POST local-enrollment` | `201 {"token","expires_at"}` : le jeton de l'agent de la machine Kagu (`OfferLocalEnrollment`, celui qui attend encore, sinon un neuf). `409 machine.local_enrolled` quand elle a, ou a eu, un agent. Le clair ne part que vers root et n'entre jamais au journal |
| — (`setup`) | `GET local-agent` | `200 {"enrolled","online","reported","deploy":{"state","reason"}}` : où en est l'agent de la machine Kagu ; `deploy` est le verdict de `agentpolicy.Fit` pour `docker.deploy` (`ok`, `missing`, `unavailable` avec la raison de l'agent, `unknown` tant qu'il n'a rien rapporté) |

**Préparer une montée de serve** (B2, T04-07). Root appelle, `serve` agit
sous son propre compte : root n'écrit jamais dans `state_dir`.

| Route | Corps | Réponse | Ce que fait `serve` |
| --- | --- | --- | --- |
| `GET /control/admin/health` | — | `200 {"version","commit"}` | Rend la version qui tourne : `upgrade` attend celle qu'il vient d'installer |
| `POST /control/admin/backup/pre-upgrade` | vide ou `{}` | `201 {"path"}` | Copie la base dans `state_dir/upgrade/avant-<version>.db`, `<version>` celle qui tourne (le binaire qui sait relire la copie). Le fichier naît vide en 0600 sous un nom `.part`, `VACUUM INTO` le remplit, puis il prend son nom : jamais une copie partielle sous le nom final, jamais un fichier en 0644. Une copie de la même version est remplacée ; au-delà de trois, la plus ancienne est effacée (R-B2-2, `store.CopyBeforeUpgrade`) |
| `POST /control/admin/releases/import` | `{"folder":"/chemin/absolu"}` | `200 {"version","binaries","retired_key"}` | Lit le dossier **lui-même** et le **revérifie avec les clés de son binaire** (`release.Library.Import`), puis le copie dans `releases/<version>/` ; rien n'est écrit d'une version refusée (R-B2-1). Disque plein pendant la copie : `409 release.no_space`, et le dossier `releases/<version>/` que cet import a créé est effacé (celui d'un import coupé d'avant reste, à compléter). `retired_key` : cet import vient de retirer la clé courante (le booléen de `release.NoteRetirement`, R-B2-10) |
| `POST /control/admin/catalog/import` | `{"archive": <base64>}` | `200 {"hash","imported","models","refusals"}` | Range les modèles de l'archive, `source = 'import'` (`catalog.Importer.Import`) ; `models` dit « added » ou « unchanged », `refusals` les modèles refusés, avec leur ligne et leur clé. Archive illisible : `422 catalog.archive_refused`, plus de 16 Mio : `422 catalog.import_too_large`. Voir « Les modèles importés à la main » |

Les refus de l'import portent leur clé (`release.*`) : `wrong_key`,
`bad_signature`, `digest_mismatch`, `malformed`, `legacy_algorithm`,
`version_conflict` et `no_trusted_key` (409, un
binaire sans clé de version), `folder_not_absolute` et `folder_unreadable`.
**Le coût** : le dossier doit être lisible du compte du service, et hors de
`/tmp` : l'unité de `serve` a `PrivateTmp=true`, son `/tmp` n'est pas celui
de root ; un dossier sous `/tmp` se dit `folder_unreadable`. Ni la copie ni
l'import ne laissent d'événement d'audit : comme `release import`, ce sont
des gestes de root sur la machine, que le journal de `serve` ne trace pas.

`auth-mode` ne ramène jamais à `none` ; il est refusé sans compte, et
quand il ne change rien (`native` vers `native` : c'est `reset-password`).
`serve` suit à la requête suivante, sans redémarrer : `State` relit la base
à chaque requête.

**Pourquoi `serve` refuse de démarrer** si `state_dir` est ouvert au groupe
ou aux autres : la base et ce canal y seraient à leur portée, et sans canal
local sûr root n'a plus de secours. Le message dit la raison et
`chmod 700 <state_dir>`. Avant, la socket n'était simplement pas ouverte,
avec un `WARN`. Les autres échecs d'ouverture (chemin de plus de 107 octets,
autre `serve` déjà là) restent un `WARN` : `serve` tourne sans socket, donc
sans `export`, `apply` ni `admin`.

**La contrepartie.** Qui perd root sur la machine Kagu n'a plus de
secours ; qui l'a refait n'importe quel accès sans connaître l'ancien. Passer
en `forward` par la commande ne vérifie pas que le SSO pose l'en-tête (le
garde-fou `auth.forward_header_missing` est celui de l'écran) : s'il ne le
pose pas, l'interface refuse tout le monde, et `auth-mode native` rend un
compte. `reset-password` laisse vivre les jetons d'API : `tokens
revoke-all` les coupe à part.

**L'écran** le dit sans rien faire : Réglages › Accès a une ligne qui
renvoie à `sudo kagu admin reset-password` et `auth-mode`, et, code
actif, à `reset-totp` ; la page de connexion, à `reset-password`, son second
écran à `reset-totp` ; la page `401` du mode `forward`, à
`auth-mode native -username <nom>`. La première configuration n'a plus de
ligne « mot de passe perdu ».

### Ce qu'un client peut tenir ouvert

Le serveur HTTP borne ce qu'un client garde ouvert (R-A2-18).

| Borne | Valeur par défaut | Clé de `config.toml` | Effet au-delà |
| --- | --- | --- | --- |
| Connexions par source | 64 | `max_connections_per_source` | Pair direct : la connexion est fermée à l'acceptation, avant un octet lu. Derrière un mandataire de confiance : `429` sur la requête |
| Connexions en tout | 1 024 | `max_connections` | La connexion est fermée à l'acceptation |
| Durée d'écriture d'une réponse hors flux | 30 s | `write_timeout_seconds` | La connexion est coupée si la réponse n'a pas fini de partir |
| Durée de lecture d'une requête hors flux | 30 s (la même clé) | `write_timeout_seconds` | La connexion est coupée si le corps n'a pas fini d'arriver |

- **La source** se lit selon le pair TCP, avec la liste `trusted_proxies` que
  le mode `forward` et les limiteurs d'adresse utilisent déjà.
  - *Pair qui n'est pas un mandataire* : la source est ce pair (une IPv4, un
    /64 en IPv6, comme les limiteurs ci-dessus), comptée par connexion.
  - *Pair de `trusted_proxies`* : la connexion ne compte que dans le total.
    La borne de 64 se compte alors sur l'adresse du client que le mandataire
    donne, lue par `clientAddress` (`X-Forwarded-For` de la droite, la même
    règle que partout), en **requêtes ouvertes en même temps** : un flux
    garde sa place tant qu'il dure. Au-delà, `429` avec `Retry-After`.
  - *Sans `trusted_proxies`* derrière Traefik : tous les clients ont pour
    source l'adresse de Traefik et se partagent les 64 connexions. *Coût :*
    à déclarer dès qu'on met un mandataire devant.
- **Ni `ReadTimeout` ni `WriteTimeout`** sur le serveur : ils couperaient
  aussi les flux. Les durées se posent en tête de toute route
  (`boundRequestRead`, `boundResponseWrite`) ; trois familles y échappent
  (`routes.go`). La lecture est bornée aussi parce que net/http draine le
  corps que le handler n'a pas lu, après avoir rendu la place du client : un
  corps au compte-gouttes tiendrait la connexion, hors de toute borne.
  *Coût :* un corps légitime plus lent que 30 s est coupé ; seuls les
  transferts en reçoivent de gros, et ils sont à part :
  - *les flux* (`/api/events`, le flux des journaux, le direct de `/statut`,
    `/agent/stream`) : pas de durée, un ping régulier montre un client parti ;
  - *les transferts* (colis, relais restic) : pas de durée, mais coupés quand
    plus aucun octet ne passe, dans un sens ou l'autre, pendant 3 minutes
    (`transferIdleTimeout`, plus que les 2 minutes où le relais attend la tête
    de la réponse de la cible). Un transfert lent mais vivant, dont chaque
    morceau relance le compte, n'est pas coupé ;
  - *browse* (`POST …/actions/browse`) : sa propre borne, en lecture comme en
    écriture, l'attente de la cible (45 s) plus 15 s de marge pour que sa
    réponse, un `504` au besoin, parte.

  *Coût :* une route ajoutée est bornée sans qu'on y pense ; un flux oublié
  dans la liste est coupé à 30 s.
- **Le journal** de `serve` dit une connexion refusée une fois par minute et
  par source (`WARN connection refused`, avec la borne atteinte), et un
  `X-Forwarded-For` venu d'un pair absent de `trusted_proxies` une fois par
  minute et par pair (`WARN X-Forwarded-For ignored`) : l'en-tête est ignoré
  et tous les clients de ce mandataire se partagent une source.
- **Pas encore posé** : le plafond de 4 attentes longues `?wait=` par jeton
  vient avec D8 (`GET /api/actions/{id}`).

## Comment un agent IA lit Kagu

Kagu ne parle pas MCP. **mcp-maison**, un serveur MCP à part
(`installation.md`, « Brancher un agent IA »), sert les outils à l'agent IA
et lit l'API de Kagu avec un **jeton d'API** (dont l'inventaire des
sauvegardes et leur historique, « L'inventaire et l'historique »). Ce que Kagu fournit :
le jeton, l'admission de ce jeton sur une liste fermée de lectures et, pour un
jeton en écriture, sur les seuls verbes qu'il porte, le masquage des secrets,
l'acteur du journal, et un moyen de voir si mcp-maison répond.

### Le jeton

1. L'opérateur en crée un sous Paramètres → Agent IA → **Jetons d'API** : un nom (80
   caractères au plus), une **échéance** de 30, 90 (défaut) ou 365 jours, ou
   sans échéance si l'opérateur le choisit explicitement, une **portée**
   (lecture par défaut, ou écriture) et, pour l'écriture, les **verbes** cochés
   (`POST /api/settings/api-tokens` `{name, expires_in_days, scope, verbs}`,
   0 pour sans échéance ; une autre valeur : `api_token.lifetime_invalid`).
   La création est sous
   `grantsAuthority`, comme tout geste qui accorde un accès durable.
2. Le jeton s'écrit `kgk_` suivi de 52 caractères tirés au hasard (256 bits).
   Il est montré **une seule fois**, avec les trois lignes du `.env` de
   mcp-maison (`MCP_HOST`, `KAGU_URL`, `KAGU_TOKEN`) tirées de
   l'adresse d'écoute. La base ne garde que son empreinte SHA-256 (sans sel :
   l'entrée est un aléa de 256 bits) et un préfixe pour le reconnaître dans la
   liste.
3. 16 jetons au plus (`api_token.too_many`), et **un nom par jeton vivant**
   (`api_token.name_taken`, `409`, sans égard à la casse : à l'audit, deux
   jetons au même nom ne se distinguent plus ; un nom libéré par une
   révocation redevient disponible). La portée est `read` ou `write`
   (une autre : `api_token.scope_invalid`). Un jeton `write` lit comme un
   `read` et ne déclenche que ses verbes ; **sans verbe, il n'agit sur rien**.
   Un verbe inconnu est refusé (`api_token.verb_unknown`), des verbes sur un
   jeton `read` aussi (`api_token.verbs_need_write`). Les verbes ne se
   changent pas après coup : on révoque et on recrée.
4. **Révoquer efface la ligne** : présenté ensuite, le jeton est inconnu, comme
   un faux. Un jeton échu est refusé, sort de la liste, et la purge (toutes les
   15 minutes) l'efface.
5. **Activer l'authentification de l'interface** (`none` → `native` ou
   `forward`) les révoque tous : à la première configuration, il n'y en a
   normalement aucun, sauf une base reprise d'ailleurs. La réponse de
   `POST /api/auth/actions/enable` dit combien (`api_tokens_revoked`) ;
   l'écran de première configuration ne l'affiche pas. Changer le mot de
   passe, `admin reset-password` ou `admin auth-mode` ne révoque rien : le
   changement de l'écran **propose** de les révoquer (la réponse dit combien
   vivent), il ne le fait pas d'office. `sudo kagu admin tokens
   revoke-all` les révoque tous (« Le canal local de root »).

### L'admission

Un `Authorization: Bearer …` est jugé **avant le mode** d'authentification :
en `native` comme en `forward`, il passe par le jeton, ni par la session ni par
l'en-tête d'identité du SSO. En mode `none` il est ignoré : la première
configuration seule est servie.

| Cas | Réponse |
| --- | --- |
| La route n'est ni dans la liste ci-dessous ni un verbe du registre | `403 api_token.route_forbidden`, sans même regarder le jeton |
| Jeton inconnu, révoqué ou échu | `401 api_token.invalid`, `WWW-Authenticate: Bearer`. Les échecs comptent dans le limiteur des échecs de connexion (rafale de 10, puis un essai toutes les 6 s par adresse ; `429` au-delà) ; le journal du processus dit la source et le chemin, jamais le jeton |
| Jeton valide, route de la liste | La requête passe, avec le jeton dans son contexte ; l'acteur d'audit est `api:<identifiant du jeton>` |
| Jeton `read`, route d'un verbe (un `POST`) | `403 api_token.route_forbidden` |
| Jeton `write` qui ne porte pas le verbe de la route | `403 api_token.verb_forbidden`, journalisé (`api_token.deny`) |
| Jeton `write` qui porte le verbe, trop vite | `429` avec `Retry-After` (« Le débit d'un jeton ») |
| Jeton `write` qui porte le verbe | La route de l'opérateur s'exécute, telle quelle ; la réponse prend la forme du contrat des verbes |
| Jeton `write` qui porte un verbe **à confirmation** (niveau 2) | Rien ne s'exécute : une demande est déposée, `202` (« Les verbes à confirmation ») |
| Tout jeton, route d'un geste de niveau 3 ou 4 | `403 api_token.route_forbidden`, même s'il porte l'identifiant du geste (R-A4-2) |

Le dernier usage du jeton est noté **au plus une fois par minute** : mcp-maison
peut enchaîner les lectures. Le `Host` de la requête est jugé comme celui de
toute requête `/api/…` : mcp-maison joint Kagu par l'IP de `listen`
(`KAGU_URL`), un hôte reconnu ; un nom que `public_url` ignore est refusé
en `403 bad_host`.

**La liste fermée des lectures** (`apiTokenRoutes`, `internal/edge/server/route_access.go`) :
32 lectures, toutes en `GET`, figées par un test qui vérifie que chaque entrée
est une vraie route et que **toute autre route de l'API, y compris
`POST /api/settings/api-tokens`, répond 403 à un jeton `read`**. C'est une
liste blanche : une route ajoutée plus tard est fermée aux jetons par défaut.

| Domaine | Routes |
| --- | --- |
| Session, compteurs | `/api/session`, `/api/counts` |
| Machines | `/api/machines`, `/api/machines/{id}`, `…/network`, `…/resources`, `…/proxmox` |
| Conteneurs | `/api/containers`, `/api/containers/{id}`, `…/logs` |
| Annuaire | `/api/directory/services`, `/api/directory/gaps`, `/api/manifest/export` |
| Tâches, sondes | `/api/jobs`, `/api/jobs/{id}`, `/api/probes`, `/api/probes/{id}` |
| Disponibilité publique | `/api/directory/projects`, `/api/directory/projects/{id}` (la publication y est lue), `/api/status/components`, `/api/status/incidents` |
| Alertes | `/api/alerts`, `/api/alerts/{id}`, `/api/alerts/channels` |
| Journal, ordres | `/api/audit`, `/api/actions` |
| Le jeton lui-même | `/api/token/verbs` (« Les verbes d'un jeton en écriture ») |

Exclus volontairement : les flux (`/api/events`, `…/logs/stream`), tout
`/api/settings/*` et `/api/auth`, la clé du serveur, les plans de suppression,
toute écriture qui n'est pas un verbe (section suivante).

### Les verbes d'un jeton en écriture

Un **verbe** est un geste que l'opérateur coche sur un jeton `write`
(décision 19, `23-direction.md`). Le registre (`internal/gesture/verb`) est une liste
fermée : chaque geste a un identifiant stable, la **route d'opérateur** qu'il
ouvre, un libellé et une phrase de catalogue (`fr` et `en`), **son niveau**
(`Verb.Level`, 1 à 4), le genre d'ordre qu'il envoie (`Order`) et le droit
d'agent que ce genre exige (`Right`), vides s'il n'envoie rien, son action
d'audit (`Audit`) et s'il est ouvert aux jetons (`Token`).

| Niveau | Ce qu'en fait un jeton | Ce que `verb.Register` exige |
| --- | --- | --- |
| 1 | Il agit, s'il porte le verbe et si la cible est dans sa portée | Un inverse (`ErrNoReverse`) ; `Check` vérifie qu'il existe, il peut être de niveau 2 (R-A4-4) ; `POST`, `PUT` ou `DELETE` |
| 2 | Il dépose une demande (« Les verbes à confirmation ») | Aucun inverse (`ErrConfirmReverse`) ; `POST`, `PUT` ou `DELETE` ; une machine, un service ou un projet pour cible, nommé par `{id}` |
| 3, 4 | `403 api_token.route_forbidden`, sans exception (R-A4-2) | `Token` faux (`ErrTokenLevel`), une raison, clé de catalogue (`Reason`, `ErrReasonMissing`), aucun inverse. Aucun geste n'y est encore inscrit : la redemande (T02-09) lira le niveau d'une route par `ByRoute` |

Un niveau 0, absent ou hors de 1 à 4 est refusé (`ErrLevelInvalid`) : une
lecture n'est pas un geste du registre (T11-01). Un geste fermé aux jetons
n'ouvre pas sa route (`tokenAccessOf`), ne s'offre pas à la création
(`OpenToTokens`) et s'y refuse (`api_token.verb_unknown`). « À confirmation »
n'est plus un champ : c'est le niveau 2 (`Verb.AsksConfirmation`), et le JSON
des verbes (`/api/settings/api-tokens`, `/api/token/verbs`) porte `level` et
`confirm` qui s'en déduit. Les genres, les droits et les actions d'audit des
verbes se croisent avec `agentwire` et `audit` dans
`TestRegistry_ThreeListsAgree` ; un droit qui n'est pas celui de son genre y
échoue.

| Verbe | Route d'opérateur | Niveau | Inverse | Ordre | Audit |
| --- | --- | --- | --- | --- | --- |
| `agent.ping` | `POST /api/machines/{id}/actions/ping` | 1 | lui-même (idempotent) | `agent.ping` | `action.order` |
| `probe.pause` | `POST /api/probes/{id}/actions/pause` | 1 | `probe.resume` | — | `probe.pause` |
| `probe.resume` | `POST /api/probes/{id}/actions/resume` | 1 | `probe.pause` | — | `probe.resume` |
| `job.pause` | `POST /api/jobs/{id}/actions/pause` | 1 | `job.resume` | — | `heartbeat.pause` |
| `job.resume` | `POST /api/jobs/{id}/actions/resume` | 1 | `job.pause` | — | `heartbeat.resume` |
| `service.address.add` | `POST /api/directory/services/{id}/addresses` (corps `host`, `path`) | 1 par jeton sous le domaine de base de la machine, 2 sinon (borné), 201 `{id}` pour une personne | `service.address.remove` | — | `service.address_add` |
| `service.address.remove` | `DELETE /api/directory/services/{id}/addresses/{address}` | 1 | `service.address.add` | — | `service.address_remove` |
| `service.public_url.settle` | `POST /api/directory/services/{id}/actions/settle-public-url` | 3 (raison `api_token.verb_service_public_url_settle_reason`) | — | — | `service.public_url_settle` |
| `agent.update` | `POST /api/machines/{id}/actions/update-agent` | 1 | `agent.rollback` | `agent.update` | `action.order` |
| `agent.rollback` | `POST /api/machines/{id}/actions/rollback-agent` | 1 | `agent.update` | `agent.rollback` | `action.order` |
| `link.declare` | `POST /api/directory/links` (corps `from_service_id`, `from_unit_id`, `to_service_id`, `to_unit_id`, `port`) | 1 | `link.remove` (avec `object_id`) | — | `link.create` |
| `link.remove` | `DELETE /api/directory/links/{id}` (`{id}` : le lien) | 1 | `link.declare` | — | `link.delete` |
| `right.request` | `POST /api/machines/{id}/actions/request-right` | 3 (raison `api_token.verb_right_request_reason`) | — | `right.request` (droit calculé, pas de `Right`) | `action.order` |
| `proxmox.vm.start` | `POST /api/machines/{id}/proxmox/guests/{vmid}/actions/start` | 1 | `proxmox.vm.shutdown` | `proxmox.vm.start` | `machine.proxmox_guest` |
| `proxmox.vm.shutdown` | `POST /api/machines/{id}/proxmox/guests/{vmid}/actions/shutdown` | 1 | `proxmox.vm.start` | `proxmox.vm.shutdown` | `machine.proxmox_guest` |
| `proxmox.vm.snapshot` | `POST /api/machines/{id}/proxmox/guests/{vmid}/actions/snapshot` | 1 | `proxmox.vm.snapshot_delete` | `proxmox.vm.snapshot` | `machine.proxmox_guest` |
| `proxmox.vm.snapshot_delete` | `POST /api/machines/{id}/proxmox/guests/{vmid}/actions/snapshot-delete` (corps `{"snapshot":"kg-…"}`) | 2 | aucun : **à confirmation** | `proxmox.vm.snapshot_delete` | `machine.proxmox_guest` |
| `machine.delete` | `DELETE /api/machines/{id}` | 2 | aucun : **à confirmation** | — | `machine.delete` |
| `machine.base_domain.set` | `PUT /api/machines/{id}/base-domain` (corps `{"base_domain"}`, vide : retire) | 2 | — (l'audit garde l'ancienne valeur) | — | `machine.base_domain` |
| `machine.public_name.set` | `PUT /api/machines/{id}/public-name` (corps `{"public_name"}`, vide : retire) | 1 | lui-même, avec l'ancienne valeur | — | `machine.public_name` |
| `service.declare` | `POST /api/directory/services` (créer, cible l'environnement du champ `environment_id`) et `PUT /api/directory/services/{id}` (modifier, cible le service) | 1 **borné** : calculé à chaque requête (« Une déclaration par jeton ») | lui-même, avec la déclaration d'avant (celui d'une création, `service.discard`, vient avec D6) | — | `service.create` (POST), `service.update` (PUT) |
| `service.revert` | `POST /api/directory/services/{id}/actions/revert` (corps `{"number"}`, le rang de la version) | 1 **borné** : calculé à chaque requête (« Un retour par jeton ») | lui-même, avec la version quittée | `docker.update` | `action.order` |
| `service.move` | `POST /api/directory/services/{id}/actions/move` (corps `{"environment_id"}`, vide : nulle part, ou `{"project_name"}` : un projet créé avec son principal) | 1 ; cible le service, range dans un environnement (`Verb.Into`) : refusé à tout jeton limité (QA-26) | lui-même | — | `service.move` (et `project.create` pour un projet créé) |
| `project.create` | `POST /api/directory/projects` | 1 ; sans objet (`none`) : refusé à tout jeton limité | `project.delete` | — | `project.create` |
| `project.update` | `PUT /api/directory/projects/{id}` | 1 ; cible le projet : refusé à tout jeton limité | lui-même | — | `project.update` |
| `project.delete` | `DELETE /api/directory/projects/{id}` | 2 | aucun : **à confirmation** (ses services observés deviennent non rangés) | — | `project.delete` |
| `restic.backup.run` | `POST /api/machines/{id}/restic-backups/{backup}/actions/run` | 1 | lui-même (sans purge) | `restic.backup` | `restic_backup.run` |
| `restic.backup.verify` | `POST /api/machines/{id}/restic-backups/{backup}/actions/verify` | 1 | lui-même | `restic.verify` | `restic_backup.verify` |
| `restic.backup.browse` | `POST /api/machines/{id}/restic-backups/{backup}/actions/browse` | 1 | lui-même | `restic.browse` | `restic_backup.browse` |
| `restic.backup.restore` | `POST /api/machines/{id}/restic-backups/{backup}/actions/restore` | 2 | aucun : **à confirmation** | `restic.restore` | `restic_backup.restore` |

Un verbe qui envoie un ordre s'audite aussi sous `action.order`, écrit par
`internal/gesture/action` ; `Audit` nomme la ligne propre du geste quand elle
existe, `action.order` sinon. Le droit de chaque ordre est celui du registre
des genres (« Les droits d'un agent »).

**Les verbes restic d'un jeton : quatre, et aucun n'écrit un plan** (cadrage
#366, ticket #374). Un jeton lance une sauvegarde (sans purge), vérifie un
dépôt (`restic check`, puis relecture de fichiers : c'est le « test de
restauration », un seul ordre `restic.verify`, donc un seul verbe), parcourt
un dépôt, et restaure **à côté de l'original** ; la restauration est à
confirmation. Aucun verbe ne crée, ne modifie ni ne supprime une cible, une
sauvegarde ou une rétention : ces routes (`POST` et `DELETE` des
sauvegardes, `PUT` de leur nom et de leur rétention, pose et retrait d'une
cible) restent à l'opérateur, dans l'interface, et un jeton y reçoit 403 même
avec tous les verbes. Les anciens verbes `restic.target.setup`, `.remove`,
`restic.backup.create` et `.delete` sont retirés du registre : un jeton ne
peut plus les recevoir. Les identifiants gardent la convention
`restic.backup.*` du registre (le moteur d'abord : `backup.*` nommait les
archives chiffrées). Trois couches tiennent la non-suppression, chacune avec
ses tests hostiles : (1) les routes d'écriture des plans sont fermées aux
jetons (`api_token_hostile_test.go`, `verb_test.go`) ; (2) le relais refuse
`DELETE` hors de `locks/` (`policy_test.go`, `relay_test.go`) ; (3)
`rest-server` est en `--append-only`. La purge n'a aucun chemin d'API : un
test lit le code et échoue si une route, un verbe ou un autre composant
atteint `restic.retain` (`restic/nodelete_test.go`).

Les deux verbes d'agent (« Comment un agent se met à jour ») agissent aussi sur des machines : `agent.update` envoie à l'agent la version que le serveur a déjà importée et que la clé de l'opérateur a signée, **une machine à la fois** (`409 action.update_in_progress` pour une seconde), et seulement à un agent qui revient seul en arrière (`409 action.rollback_unavailable`). Ni l'un ni l'autre ne signe ni n'importe de version : l'import reste un geste de l'opérateur (`release import`, ou root par `POST /control/admin/releases/import`). Coût : un agent IA qui met à jour une machine la redémarre, et une version défectueuse la ramène trois minutes plus tard à l'ancienne, avec une alerte.

Les quatre verbes Proxmox agissent **sur des machines** : l'ordre part à
l'agent de l'hôte, qui appelle l'API locale de Proxmox avec son jeton étroit
(décision 18). L'arrêt est toujours propre, jamais forcé ; le serveur refuse
d'arrêter la machine qui l'héberge (`proxmox.self_target`) ; la suppression ne
touche qu'un instantané `kg-…` créé par ce produit. Un instantané effacé ne
revient pas : `snapshot` en crée un autre, pas le même. `snapshot_delete` est
donc de niveau 2 (R-A4-4) : un jeton qui le porte dépose une demande (`202`),
aucun ordre ne part avant que l'opérateur la confirme. Coût : un agent qui
éteint une VM la coupe pour ses utilisateurs jusqu'au `start` qui la rallume ;
un agent qui veut faire le ménage de ses instantanés attend l'opérateur, et la
carte « Gestes à confirmer » montre encore cette demande comme une
suppression de machine jusqu'à T11-06 (A-3). Le débit du jeton borne la
vitesse, pas ces effets.

`alert.acknowledge` (« Marquer comme lue » à l'écran) n'est **pas** offert : rien ne remet une alerte en non lue, il
reste réservé à l'opérateur. Contrepartie du choix : une reprise peut échouer
là où la pause a réussi (`probe.resume` sur une sonde dont la cible porte un
mot de passe : 409, comme pour l'opérateur), l'inverse est une intention, pas
une garantie.

**Une route, un seul code.** L'admission ne copie rien : elle ne fait que
laisser passer la requête vers la route de l'opérateur (même handler, même
composant, même `action_runs` et même audit pour `agent.ping`), puis lit sa
réponse pour la mettre en forme. Un échec de cette route (404, 409, 422)
passe tel quel. Ajouter un verbe, c'est appeler `verb.Default.MustRegister`
pour une route existante : l'admission ne change pas. Toute route d'écriture
qui n'est pas dans le registre reste fermée à un jeton, même `write` avec tous
les verbes : un test de table parcourt chaque route non-`GET` de l'API et le
vérifie (déploiement, révocation d'un agent, ré-enrôlement,
suppressions autres que celle d'une machine, réglages, authentification, gestion des jetons, pare-feu,
déclaration Proxmox, lecture d'une alerte, seuils des alertes, drapeau « à mettre à jour en dernier »,
migration d'un agent). La mise à jour et le retour arrière d'un agent sont
désormais des verbes ; la signature et l'import d'une version n'ont aucune
route.

Comme toute écriture sous `/api`, un verbe exige `Content-Type:
application/json`, corps vide compris (`requireSameOrigin`).

**Le contrat de la réponse** (`200`, JSON ; mcp-maison s'en sert) :

```json
{"verb": "probe.pause", "run_id": null, "state": "done", "object_id": null, "reverse_with": "probe.resume"}
```

| Champ | Sens |
| --- | --- |
| `verb` | Le verbe exécuté |
| `run_id` | L'identifiant de l'ordre écrit (`action_runs`) quand le verbe en envoie un à un agent (`agent.ping`) ; `null` quand le geste se fait sur place (pause, reprise) : aucune exécution à suivre |
| `state` | L'état du run (`agent.ping` : `sent`, puis l'agent le fait avancer, à relire par `GET /api/actions`) ; `done` quand il n'y a pas de run |
| `object_id` | L'identifiant de l'objet que le geste a créé sur place, celui que son inverse vise (`link.declare` : le lien, à passer à `link.remove`) ; `null` sinon. Un geste qui envoie un ordre (`verb.Order`) rend un `run_id`, jamais un `object_id` |
| `reverse_with` | L'identifiant du verbe qui défait celui-ci |

Rien d'autre : ni les paramètres ni la sortie du run, qui se lisent par
`/api/actions`. Un échec garde la forme habituelle `{"error": "<clé>"}`. Les
verbes Proxmox répondent ce contrat aussi : le run de l'ordre est lu dans la
réponse `201` de la route (`run_id`, `state` : `sent`), la réponse du jeton est
`200`.

**Lire ses verbes.** `GET /api/token/verbs` (ouverte à tout jeton valide, en
lecture) rend les verbes du jeton qui l'appelle, et eux seuls, dans l'ordre du
registre, textes dans la langue du serveur. mcp-maison n'a ainsi aucune table
de verbes écrite en dur :

```json
{"scope": "write", "verbs": [
  {"id": "proxmox.vm.start", "method": "POST",
   "path": "/api/machines/{id}/proxmox/guests/{vmid}/actions/start",
   "params": ["id", "vmid"], "body": [], "reverse": "proxmox.vm.shutdown",
   "confirm": false, "label": "…", "summary": "…"}]}
```

| Champ | Sens |
| --- | --- |
| `scope` | `read` ou `write` |
| `verbs` | `[]` pour un jeton `read`, ou `write` sans verbe |
| `reach` | `{"machines": …, "guests": …}` : `null` pour toutes, une liste sinon (« La portée d'un jeton ») |
| `path`, `params` | Le motif de la route et ses segments `{…}`, dans l'ordre |
| `body` | Les champs JSON attendus (`["snapshot"]` pour `proxmox.vm.snapshot_delete`, `[]` sinon) |
| `reverse` | Le verbe qui défait celui-ci ; vide pour un verbe à confirmation |
| `confirm` | `true` : le verbe ne s'exécute pas, il dépose une demande (`202`) que l'opérateur confirme |
| `bounded` | `true` : le niveau 1 ne vaut que pour ce qui se défait, le reste dépose une demande (`202`) selon la requête (« Une déclaration par jeton », « Un retour par jeton ») |
| `also` | Les autres routes du verbe, `[{method, path, params}]` (`service.declare` modifie par `PUT` sur `{id}`) ; `[]` sinon |
| `label`, `summary` | Les textes du catalogue ; la phrase dit ce que le verbe fait et ce qu'il ne fait jamais |

`params` et `body` sont des champs du verbe dans le registre, pas du texte
parsé ; l'enregistrement refuse des `params` qui ne sont pas ceux du chemin
(`verb.ErrParamsMismatch`). Pour l'opérateur (hors jeton) la route répond
`403 api_token.token_only` : elle est enregistrée pour tous, plutôt que
cachée, parce qu'un refus clair vaut mieux qu'un `404` qui laisse croire à une
panne.

**Le débit d'un jeton.** Un seau à jetons **par jeton**, distinct du limiteur
des échecs d'authentification (par adresse) : `apiVerbBurst` = 10 gestes d'un
coup, puis un toutes les deux secondes (`apiVerbRate` = 0,5/s) ; au-delà,
`429` et `Retry-After`. Un geste admis compte, qu'il réussisse ou non. Les
lectures ne le consomment pas. Coût : un agent légitime qui traite beaucoup de
sondes à la suite attendra ; les valeurs sont deux constantes de
`internal/edge/server/api_tokens.go`.

**Le refus est un signal.** Un jeton `write` qui tente un verbe qu'il ne porte
pas reçoit `403 api_token.verb_forbidden`, et l'événement `api_token.deny` est
écrit (acteur `api:<id>`, `on_behalf_of`, `details.verb`). Cette trace a sa
propre limite par jeton (`apiVerbDenyBurst` = 5, puis une par minute) pour
qu'une boucle ne remplisse pas le journal ; le refus lui-même n'est jamais
limité.

**Le corps, lu une fois** (S-1, S-9). Tout verbe de jeton, quel que soit son
niveau, lit son corps à l'admission (`readVerbBody`, après le droit au verbe,
avant la porte et la portée ; le rejeu d'une confirmation repasse par là) :
vide, ou un objet JSON dont chaque clé est **exactement** un champ que le
verbe déclare (`Verb.Body`). Une clé inconnue ou d'une autre casse, un corps
qui n'est pas un objet : `400 bad_json`, rien n'est jugé plus loin. Le corps
est remis en forme canonique (clés triées, une clé répétée garde sa dernière
valeur) : la porte, la portée, la demande et le handler lisent ces
octets-là, jamais ceux du client. L'objet visé est le segment `{id}`, ou le
champ `TargetField` de ce corps (`objectOf`, la seule lecture). **Coût** : un
client qui envoyait un champ de trop, ignoré jusque-là par un verbe sans
corps, reçoit `400`.

### La portée d'un jeton : quelles machines, quels invités

Un jeton `write` porte ses verbes sur **toutes** les machines, sauf si
l'opérateur le limite (issue #382). Deux listes, indépendantes, choisies à la
création et modifiables ensuite :

| Liste | Sens | Valeurs |
| --- | --- | --- |
| Machines | Les machines dont l'agent peut recevoir un geste du jeton | Absente : toutes (le cas de tout jeton créé avant la migration `022`). Une liste : celles-là. **Une liste vide : aucune** |
| Invités | Les numéros (VMID) des VM et conteneurs Proxmox visés, pour les quatre verbes `proxmox.vm.*` | Même règle. Sans verbe Proxmox, la liste ne sert à rien et l'interface ne la propose pas |

**Ce que chaque verbe vise.**

| Verbe | Machine jugée |
| --- | --- |
| `agent.ping`, `agent.update`, `agent.rollback` | La machine du chemin (`{id}`) : celle dont l'agent reçoit l'ordre |
| `probe.pause`, `probe.resume` | La machine **de la sonde** : celle qui sonde (`probes.machine_id`), pas la cible sondée |
| `job.pause`, `job.resume` | La machine de la tâche. Une tâche **sans machine** n'est dans aucune liste : un jeton limité aux machines est refusé |
| `proxmox.vm.*` | L'hôte du chemin (`{id}`) jugé par la liste des **machines**, **et** l'invité (`{vmid}`) jugé par la liste des **invités**. Les deux doivent passer |
| `restic.backup.verify`, `restic.backup.browse` | La **source** du chemin (`{id}`) **et** la **cible** du dépôt (`TargetMachineID` de la sauvegarde) : l'ordre part à la cible, les deux doivent passer. Une sauvegarde inconnue, ou d'une autre source, ne désigne aucune cible : la source seule est jugée et la route répond `404`, rien ne part |
| `restic.backup.run`, `restic.backup.restore` | La machine du chemin (`{id}`), la source : l'ordre lui est destiné |
| Un verbe qui vise un **service** | La machine **du service** (`services.machine_id`), jusqu'à la portée par environnement (T11-03). Un service inconnu n'est dans aucune liste : un jeton limité est refusé |
| `link.declare`, `link.remove` | Le service **qui dépend** : `from_service_id` du corps pour la déclaration ; pour le retrait, le service déclaré qui porte l'extrémité `from` du lien (`directory.DependentOf`), jamais l'identifiant du lien lu comme une machine. L'autre bout n'est pas jugé : un jeton déclare un lien **vers** un service hors de sa portée (le proxy du socle), jamais **depuis** lui. Un lien inconnu est refusé à un jeton limité ; un lien dont aucun service déclaré ne porte la source est refusé à tout jeton, à la porte |
| Un verbe qui vise un **environnement**, un **projet** ou une **suite** | Aucune machine ne le porte : **refusé à tout jeton limité**, même aux seuls invités (QA-26) ; un jeton sans limite passe |
| Un verbe qui **range** son objet dans un environnement (`Verb.Into`, `service.move`) | Le départ et l'arrivée se jugent tous deux ; l'arrivée n'est portée par aucune machine : **refusé à tout jeton limité** (QA-26, `beyondMachineReach`). Un service non rangé n'est dans aucune portée : un jeton ne l'attire pas dans la sienne |
| Un verbe qui vise un **plan** | Un plan a une machine source ; aucun verbe ne le vise encore : refusé à tout jeton limité jusqu'à `backup.plan.run` (#926) |
| Un verbe **sans objet** (`none`, la création d'un projet) | Refusé à tout jeton limité : l'objet n'existe pas encore, aucune portée limitée ne le contient ; un jeton sans limite passe |

Le registre porte cette règle : chaque verbe déclare ce qu'il vise
(`verb.Target`, les dix cibles d'A4 §5 : `machine`, `probe`, `job`,
`restic_link`, `service`, `environment`, `project`, `suite`, `plan`, `none`)
et où il trouve l'objet : le segment `{id}`, ou, pour une route sans `{id}`,
un champ déclaré du corps (`Verb.TargetField`) ; `none` ne nomme rien.
L'enregistrement refuse un verbe qui ne le dit pas, ou qui le dit des deux
façons. Un objet lu dans le corps l'est comme le handler le lira (la dernière
valeur d'une clé répétée, comme `encoding/json` la lit), puis le corps lui est rendu octet pour octet ; une clé qui ne
diffère du champ que par la casse (le décodeur du handler la prendrait aussi)
rend l'objet inconnu, donc refusé à un jeton limité. `link.declare` lit son
service dans le corps (`from_service_id`) ; `link.remove` le retrouve par le
lien de son chemin (`Verb.ThroughLink`, seule la cible `service` le porte, et
jamais un verbe à confirmer). Le contrôle est **côté serveur**, dans
l'admission des jetons (`admitReach`, `internal/edge/server/api_tokens.go`), juste
après le contrôle du verbe et avant le débit : un refus ne consomme rien. Une
route d'action ajoutée plus tard est jugée sans autre code, ou n'est pas
enregistrable.

**Le refus.** `403 api_token.out_of_scope`. L'événement `api_token.deny` est
écrit, avec l'acteur `api:<id>`, `on_behalf_of`, et `details` : `verb`,
`reason` = `out_of_scope`, `machine` (l'identifiant refusé : celui du chemin, la cible d'un dépôt restic, ou
la machine que la base donne à la sonde, à la tâche ou au service, bornés à 64
caractères ; vide pour un objet inconnu, sans machine jugée ou sans objet) et `guest` (le numéro, pour un geste Proxmox). La trace a la même
limite par jeton que les refus de verbe (5 puis une par minute) ; le refus
lui-même n'est jamais limité. Le contrôle passe **avant** que le serveur
cherche l'objet visé pour le verbe : une sonde ou une tâche inconnue d'un jeton
limité répond aussi `403`, jamais `404`, pour qu'un jeton limité n'apprenne pas
qu'un objet existe sur une machine hors de sa portée. Un jeton sans limite garde
le `404` d'avant, et ne coûte aucune lecture de plus.

**La modifier.** `PUT /api/settings/api-tokens/{id}/reach`, corps
`{"machines": […], "guests": […]}` : il **remplace** la portée, une clé absente
ou `null` redevient « toutes ». Route d'opérateur : un jeton, même `write` avec
tous les verbes, la reçoit en `403 api_token.route_forbidden`, pour le sien
comme pour un autre ; il ne peut donc ni élargir sa portée ni créer un jeton
plus large. Elle vaut à la requête suivante du jeton, est journalisée
(`api_token.update`, `details.reach`) et exige que le jeton soit `write`
(`422 api_token.reach_needs_write`), que les machines existent
(`422 machine.unknown`) et que les numéros soient des entiers de 1 à
999999999 (`422 api_token.guest_invalid`). La création accepte les mêmes clés
`machines` et `guests`.

**Stockage.** Migration `023_api_token_reach.sql` : les colonnes
`api_tokens.machines_limited` et `guests_limited` (0 par défaut : les jetons
existants gardent « toutes »), et les tables `api_token_machines`
(clé étrangère vers `machines`) et `api_token_guests`, vidées avec le jeton
(`ON DELETE CASCADE`). Le drapeau dit « limité » ; sans lui, la liste ne compte
pas, ce qui distingue « aucune » (drapeau, liste vide) de « toutes ».

**`GET /api/token/verbs`** rend aussi la portée du jeton qui l'appelle, pour
que l'outil MCP n'offre pas à l'agent ce qui sera refusé :
`"reach": {"machines": null, "guests": null}` (`null` : toutes ; une liste,
vide comprise : celles-là).

**Ce que la portée ne couvre pas, et ce qu'elle coûte.**

- Les **lectures** n'ont pas de portée dans ce chantier : un jeton limité à une
  machine lit encore toutes les autres. La limite ne vaut que pour les gestes.
- Un numéro d'invité vaut sur **chaque hôte** admis par la liste des machines :
  deux hôtes Proxmox qui portent le même VMID ne se distinguent pas. Pour les
  séparer, un jeton par hôte.
- Retirer une machine la retire des listes qui la nomment, **sans élargir** :
  un jeton limité à une seule machine retirée n'agit plus sur rien.
- Une portée qui ne dit rien est « toutes ». L'interface ne coche rien d'avance
  une fois « Certaines machines » choisi, et dit qu'une liste vide n'agit sur
  rien ; mais « Toutes les machines » reste le choix par défaut, par
  compatibilité avec les jetons d'avant.

### Une déclaration par jeton

`service.declare` est le premier verbe **borné** (`Verb.Bounded`, R-A4-13,
R-C1-12, R-GESTE-5) et le premier à deux routes (`Verb.Also` : une `Form`
par route de plus, avec ses segments, sa cible et son action d'audit ;
`ByRoute` rend le verbe vu par sa route, `ByParams` retrouve celle d'une
demande par ses segments, deux routes d'un verbe n'ont jamais les mêmes,
`ErrFormsAmbiguous`). Le registre l'inscrit au niveau 1 ; le serveur
(`boundedVerb`, `internal/edge/server/api_token_declare.go`) juge chaque
requête d'un jeton :

| Requête du jeton | Réponse | L'annuaire |
| --- | --- | --- |
| Une création (`POST`) | `202` et une demande | Inchangé |
| Une modification dont une différence au moins change ce que le service exécute | `202` et une demande | Inchangé |
| Une modification qui ne change que la version ou l'empreinte d'une image du même dépôt (ou l'écriture du même dépôt, `nginx` / `docker.io/library/nginx`) | `200`, réponse d'un verbe, `reverse_with: service.declare` | Écrit |
| Un corps illisible (champ inconnu, pas du JSON) | `400 bad_json` | Inchangé |
| Un service inconnu | `404` | Inchangé |
| Une image nouvelle d'un registre local (R-D1-16, plus bas) | `422 directory.registry_local`, aucune demande, jugé avant le niveau | Inchangé |
| Une déclaration que l'écriture refuserait (`directory.CheckDeclaration`) | Le refus de l'annuaire (`422 directory.*`), aucune demande | Inchangé |

**Le classement** est `directory.Classify(before, after)`
(`internal/domain/directory/classify.go`), en **liste blanche** : `safe` =
version, empreinte et écriture d'une image dont le registre et le dépôt ne
changent pas, jugés par `registry.Parse` ; `redefines` = tout le reste
(dépôt, unité ajoutée, retirée ou déplacée, ports, dossier de données,
`env`, `expose`, `depends_on`, contrôle de santé,
conteneur, unité systemd, politique de mise à jour, origine, projet Compose,
nature, catégorie, titre, adresse publique, fournitures, machine,
environnement). Une unité binaire n'a pas d'image : sa version est de la
seconde sorte. Les unités s'apparient par identifiant. Les noms de
variables et les liens, sûrs eux aussi, n'ont pas encore de champ dans la
déclaration (D1, T05-17). `TestClassify_EveryFieldIsJudged` change un à un
chaque champ de `ServiceDefinition` et d'`UnitDefinition` : un champ ajouté
sans être classé le fait rougir. **Aucun réglage de jeton ne lève la borne** :
le jeton n'a aucun champ qui la touche.

**Le registre local** (R-D1-16). Au moment de déclarer, le serveur juge
l'hôte du registre de chaque image **nouvelle** (unité ajoutée, ou unité
gardée dont le registre change ; `registry.Parse`) :
`directory.CheckRegistries` (`internal/domain/directory/service.go`). Une
adresse écrite et `localhost` se jugent sans résolution
(`egress.PrivateHost`, hôte avec ou sans port) ; un nom est résolu par le
seul `resolve` du paquet (`address_verdict.go`), et une seule adresse
`egress.Forbidden` ou `egress.Private` suffit (boucle locale, pont Docker,
réseau privé, `100.64.0.0/10`, lien-local). Trois états : public, local,
non résolu. Le handler dit qui déclare (`directory.Declarant` : jeton,
personne, personne qui a confirmé) ; le composant juge. Une image qui reste
ne se rejuge pas : sa version se change par jeton au niveau 1.
`TestOneDefinition_RegistryHostIsJudgedOnce` tient un seul `LookupIPAddr`
dans `internal/domain/directory`, et aucune découpe hôte:port ni
`"localhost"` dans `kit/registry` et `domain/directory` hors des exceptions
déclarées.

| Qui déclare | Réponse |
| --- | --- |
| Une personne, sans accord | `422 directory.registry_local` : l'écran pose la question `directory.registry_local_question` (« Ce registre est sur votre machine ou votre réseau ? ») ; « Confirmer » renvoie le même corps avec `local_registry: true` (`withLocalRegistry`, seul lieu qui pose la clé), « Annuler » n'écrit rien. Une file unique, `useLocalRegistryQuestions`, sert l'assistant (`ServiceWizard`), « Accepter » une proposition (liste `Proposals`, fiche d'un conteneur `DirectoryCard`) et « Tout accepter » |
| « Tout accepter » | Chaque proposition part l'une après l'autre ; celles qui passent restent acceptées, les autres refus sont nommés dans la note. Chaque proposition refusée faute d'accord reçoit ensuite la question, une à la fois, avec son nom ; « Confirmer » renvoie le corps déjà envoyé, sans relire la proposition |
| Une personne, avec `local_registry: true` dans le corps | Écrit |
| Une personne, nom non résolu | Écrit, sans question : le serveur ne résout pas comme la machine qui tire |
| Un jeton | `422 directory.registry_local`, **avant** toute demande (`boundedVerb`) ; `local_registry` n'est pas dans le corps du verbe : `400 bad_json` |
| Un jeton, nom non résolu | `422 directory.registry_local` (même clé : pas d'oracle sur le DNS du serveur) |
| Le rejeu d'une demande confirmée | Rejugé sous le jeton (R-GESTE-8) : `422 directory.registry_local`, rien d'écrit. La confirmation de la demande ne vaut pas accord du registre |

Le handler (`createDeclaredService`, `updateDeclaredService`) juge avant
l'écriture ; c'est ce que le rejeu appelle, le jeton dans le contexte. Le
serveur résout comme lui, pas comme l'agent qui tire : un nom public pour
le serveur peut être privé pour la machine. Une déclaration par `apply`
n'est pas refusée ici : le plan la signale (`manifest.warn_registry_local`) et la personne confirme (`apply` est de niveau 3). Coût :
une résolution DNS par registre nouveau à chaque déclaration ; un DNS du
serveur en panne ne bloque plus une personne, il refuse un jeton.

**Le socle hors de portée** (R-A4-14, R-GESTE-6, S-9). Avant le niveau, après
la lecture du corps, `admitDoor` refuse `403 api_token.protected_service`,
**sans demande déposée**, tout verbe de jeton, limité ou non, qui touche la
porte. Qui est du socle, seul `internal/domain/directory/door.go` le dit :
`ServiceDefinition.HoldsTheDoor` (rangé dans un environnement du socle, ou
qui fournit `proxy` ou `sso`, où qu'il soit rangé), `Project.IsTheBase`,
`NamesTheBase` (le nom tel que l'annuaire l'écrit, espaces ôtés),
`EnvironmentOfTheBase`. `TestOneDefinition_TheDoorIsJudgedOnce` refuse toute
autre comparaison à `BaseProjectName`, hors des exceptions déclarées.

| La requête du jeton | Ce que la porte juge (`touchesTheDoor`) |
| --- | --- |
| Un verbe qui vise un service | Le service tel qu'il est en base (pour un lien, celui qui en dépend) |
| `service.declare` | En plus, le service tel que le corps le déclarerait (création dans le socle, déplacement vers lui, fourniture ajoutée) |
| `service.move` (`Verb.Into`) | En plus, l'arrivée : un environnement du socle (`environment_id`) ou un projet nommé « socle » (`project_name`) |
| `project.update`, `project.delete` | Le projet visé : le socle lui-même ne se renomme ni ne se retire par jeton |
| `project.create`, `project.update` | Le nom du corps : aucun jeton ne crée « socle », ni ne donne ce nom à un autre projet |
| Le doute | Un service que la requête ne nomme pas (champ absent, pas une chaîne), un lien qu'aucun service déclaré ne porte (`directory.ErrLinkUnattached`) : refusés, jamais « inconnu, donc libre ». Un identifiant propre et inconnu en base passe la porte : la route répond `404` |

Jugé à chaque requête et au rejeu d'une confirmation (une demande sur un
service rangé depuis dans le socle devient caduque), quelle que soit la
portée en base. L'opérateur (session) n'y passe pas : il renomme, retire et
range comme il veut. Audit `api_token.deny`, `reason: protected_service`,
`object` (l'objet visé, vide pour une création). **Coût** : l'opérateur qui
renomme « socle » ôte la porte aux services du socle qui ne fournissent ni
`proxy` ni `sso` (ARB-23 §5). Le refus d'un environnement de socle **à la
création d'un jeton** (`api_token.socle_out_of_reach`) attend la portée par
environnement (T11-03, QA-26).

**La demande** garde le corps tel que le jeton l'a envoyé, et son objet :
le service (modification) ou le nom déclaré, sans identifiant (création).
`GET /api/verb-requests` porte pour elle `declaration: {redefines, safe, files}`,
chaque champ `{field, before, after}` (valeurs nettoyées par
`untrusted.Strip` et bornées à 2 048 octets) : le classement est refait à la
lecture contre la déclaration en base, c'est-à-dire contre ce que la
confirmation remplacera ; `null` pour un autre verbe. La carte ouvre
`ConfirmGesture` en mode `request` : en tête et en rouge, ce qui change ce
que le service exécute ; puis le reste ; puis chaque fichier déclaré qui change.
`files[]` : `{unit, name, path, change, before, after, refs}`, `change` valant
`added`, `changed` ou `removed`, `before` et `after` les contenus entiers (au plus
64 Kio, `agentwire.MaxConfFileBytes`), nettoyés par `untrusted.StripLines`
(les sauts de ligne restent, une marque bidi ou un échappement devient
U+FFFD), `refs` les secrets cités (`{{<produit>:NOM}}`). La différence ligne à
ligne se calcule à l'écran. Un corps de `service.declare` se lit avec la borne
d'`apply` (1 Mio, `maxManifestRequest`) à la porte, au handler et au rejeu ; les
autres verbes gardent 64 Kio. À la confirmation, rejouée sous le
jeton, l'audit `service.update` (ou `service.create`) porte `fields`, la
liste des champs changés, ceux de la seconde sorte d'abord ; l'opérateur qui
déclare lui-même a la même ligne.

**Coût** : le titre, la catégorie ou l'adresse publique passent eux aussi
par une demande, parce que la liste est blanche ; un agent IA qui ne fait
que retoucher un titre attend l'opérateur. Le classement relu à la lecture
peut différer de celui de l'aller si la déclaration a bougé entre-temps :
c'est le diff de ce qui sera fait qui est montré.

### Un retour par jeton

`service.revert` est borné comme `service.declare` (`Verb.Bounded`,
R-D2-13, R-GESTE-5). Le serveur (`boundedRevert`,
`internal/edge/server/api_token_revert.go`) juge chaque requête d'un jeton
par `deploy.Service.RevertAsksPerson` (le domaine dit s'il faut demander : une décision en attente, ou la différence de `RevertChangesOf`) : la version visée d'abord, comme le
geste la jugera (`deploy.CheckRevertible`), puis `deploy.RevertDefinitions`
(`internal/domain/deploy/release.go`) lit l'instantané de la version
**active** (avant) et celui de la visée (après) ; leurs fichiers reprennent
leur texte par empreinte (`FillReleaseFiles`), sans quoi deux contenus
différents se classeraient pareils ; `directory.Classify` les classe, la
même liste blanche que la déclaration. Jamais la
dernière version ni la déclaration d'aujourd'hui : après un retour
automatique, la dernière est en échec, l'active tourne.

| Requête du jeton | Réponse | Ce qui part |
| --- | --- | --- |
| Une version visée qui ne diffère de l'active que par des versions ou des empreintes d'images du même dépôt | `200`, réponse d'un verbe, `run_id` | Le `docker.update` du retour |
| Une version visée qui diffère autrement : autre dépôt ou registre, commande, point d'entrée, fichier, dossier, port, unité ajoutée, retirée ou déplacée, titre, environnement… | `202` et une demande | Rien, la déclaration ne bouge pas |
| Une décision attend (« Une version attend ta décision ») | `202` et une demande, quel que soit le diff (R-A4-12) | Rien |
| Aucune version active (rien ne tourne) | `202` et une demande : la visée se classe contre une déclaration vide, comme une création | Rien |
| Un corps illisible (champ inconnu, `number` pas un entier, pas du JSON) | `400 bad_json` | Rien |
| Un rang inconnu, un service inconnu | `404` | Rien |
| Une version qu'on ne peut reprendre | `409 deploy.release_failed`, `deploy.release_not_superseded`, `deploy.release_unpinned`, **aucune demande** | Rien |

**La demande** porte dans `GET /api/verb-requests` le même
`declaration: {redefines, safe, files}` qu'une déclaration, reclassé à la
lecture contre l'active de l'instant ; `files` vient de
`deploy.Service.RevertFileChangesOf`, le même `directory.FileChanges` sur les
mêmes deux déclarations, avec les deux contenus (R-D4-8 : un retour qui
ramène un ancien fichier en change un) ; `null` si le retour serait refusé à cet
instant (la confirmation dira le refus). La carte l'ouvre dans
`ConfirmGesture` en mode `request`, avec la phrase
`verb_request.service_revert` et les mots d'un redéploiement
(`verb_request.revert_*`). La confirmation rejoue la route sous le jeton
(`verbReplayOf`) : le niveau ne se rejuge pas, la cible si (`Revert`).
`pre_deploy`, `first_start` et `migrates_on_start` y sont : `directory.Classify`
les range d'office dans la seconde sorte
(`TestR_D1_15_CommandsAreNeverSafeByToken`, `TestClassify_EveryFieldIsJudged`).

**Coût** : l'instantané visé est comparé entier, y compris ce que le retour
ne réécrit pas (machine, nom, environnement, projet Compose,
`deploy.RevertedService`) : un service rangé ailleurs entre les deux
versions fait de son retour une demande, alors que le retour ne le déplace
pas. Le titre et l'adresse publique changés entre les deux versions aussi,
comme pour la déclaration. En échange, une seule différence pour les deux
verbes, et le doute ferme. Une lecture des versions et des contenus de
fichiers de plus à chaque retour par jeton, deux à chaque lecture d'une
demande de retour.

### Les verbes à confirmation

Un geste qui ne se défait pas (supprimer une machine, un instantané) est
**aussi un verbe**, de niveau 2, mais un jeton ne l'exécute jamais : il
demande, l'opérateur décide dans l'interface (décision Q1 de la refonte).
`ErrNoReverse` ne vaut que pour le niveau 1 ; la confirmation remplace
l'inverse comme garde-fou.

| Règle | Comment |
| --- | --- |
| Le registre | `verb.Verb.Level` 2 (`AsksConfirmation`) : pas d'inverse (`ErrConfirmReverse` sinon), une route `POST`, `PUT` ou `DELETE` sous `/api/`, et une machine ou un service pour cible, nommé par `{id}` (`ErrConfirmTarget` : le serveur ne sait nommer que ces deux objets dans la demande) |
| Le premier verbe | `machine.delete`, `DELETE /api/machines/{id}`, corps `{keep_history}` (« Supprimer une machine ») : sans, la machine et son historique partent ; avec, elle est archivée |
| La demande | Un jeton qui porte le verbe, admis comme pour tout verbe (portée, débit), ne fait rien : `internal/edge/server/api_verb_requests.go` (`askConfirmation`) écrit une ligne `verb_requests` et répond `202 {verb, request_id, state: "awaiting_confirmation", expires_at}`. L'opérateur qui appelle la même route par son bouton passe, lui, par le handler tel quel |
| Le corps | Vide, ou un objet JSON dont les champs sont ceux que le verbe déclare ; sinon `400 bad_json`. Gardé tel quel, clés triées |
| Un objet inconnu | Machine ou service : `404`, aucune demande. Le nom gardé est celui de la machine ou du service (`services.name`) |
| La même demande deux fois | Le même jeton qui redemande la même chose pendant qu'elle attend retrouve la même demande : pas de doublon, pas de second événement d'audit |
| Le plafond | 10 demandes en attente par jeton (`409 verb_request.too_many`) : un agent qui boucle ne noie pas l'écran |
| L'échéance | 15 minutes (`verbrequest.TTL`). Le passage de fond (`Watch`, toutes les minutes) échoit les demandes ; toute lecture ou décision échoit d'abord celles dont le délai est passé, la boucle n'est pas la seule garde. Une demande échue ne se confirme plus (`409 verb_request.expired`) ; terminée, la ligne est purgée après 30 jours |
| La lecture | `GET /api/verb-requests` rend les demandes en attente, les plus anciennes d'abord : `{id, verb, object: {id, name}, token_name, on_behalf_of, body, declaration, created_at, expires_at}` (`declaration` : le diff d'un `service.declare`, `null` sinon). Le nom de l'objet est celui de l'instant de la demande ; `body` est le corps gardé, tel que la confirmation le rejouera (`{}` s'il est vide), pour que l'opérateur voie ce qu'il confirme |
| La confirmation | `POST /api/verb-requests/{id}/actions/confirm`, **par l'opérateur seulement** : un jeton, même celui qui a déposé la demande, reçoit `403 api_token.route_forbidden`, comme pour la lecture et le refus. La demande passe à `confirmed` d'un seul geste (deux confirmations simultanées : une gagne, l'autre reçoit `409 verb_request.already_decided`), puis la route d'opérateur du verbe est **rejouée sous le jeton qui a déposé la demande** (voir « Un jeton qui ne tient plus ») avec les paramètres et le corps gardés : même handler, même code, même réponse que le bouton. Si le geste échoue (409 avec son plan, 404), l'opérateur reçoit cet échec ; la demande reste `confirmed` et ne se rejoue pas, un nouvel appel du jeton en dépose une neuve |
| Un jeton qui ne tient plus | Avant de confirmer, le jeton est relu par `verb_requests.token_id` et la garde de l'aller est repassée (`admitVerbRights` : portée d'écriture, verbe porté, portée machine et invité par `admitReach` ; le débit n'est pas rejugé, c'est la personne qui confirme). Jeton échu, portée rétrécie ou verbe retiré du jeton : la demande est close `lapsed` (« caduque »), `409 verb_request.lapsed`, audit `verb.lapse` (acteur de l'opérateur), rien n'est rejoué. Un jeton révoqué emporte sa demande (cascade) : `404`. Le rejeu porte le jeton dans son contexte, l'acteur reste l'opérateur : les champs que seule la personne peut envoyer se jugent dans les handlers par `apiTokenFrom`. **Coût** : un refus de portée au rejeu s'écrit aussi comme un refus de verbe (`api_token.deny`) et compte dans la limite de trace du jeton |
| Un verbe retiré depuis le dépôt | Le verbe n'est plus au registre (par exemple `restic.backup.create`, retiré par le ticket #374) : la confirmation **refuse** la demande (`409 verb_request.verb_removed`, « Ce geste n'existe plus »), la rejette (audit `verb.reject`) et ne rejoue rien. La demande n'attend pas l'échéance |
| Le refus | `POST /api/verb-requests/{id}/actions/reject` : rien n'est exécuté, la demande passe à `rejected` |
| L'écran | La carte « Gestes à confirmer » de la vue d'ensemble (`VerbRequestsCard`), lue sur le sujet du direct `verb_requests`. « Confirmer… » ouvre, pour une suppression de machine, la même fenêtre que le geste d'écran (`DeleteMachineDialog`), avec le choix de l'historique **fixé** par le corps de la demande : l'opérateur le lit, ne le change pas, et sans historique tape le nom de la machine ; pour un `service.declare` ou un `service.revert`, `ConfirmGesture` en mode `request`, avec le diff (« Une déclaration par jeton », « Un retour par jeton » ; `showsDeclaration`, les mots par `declarationWording`). Tout autre verbe se confirme par `ConfirmGesture`, jamais par la fenêtre d'une machine, et sa phrase (`requestPhrase`) dit chaque champ du corps envoyé avec son libellé `verb_field.<nom>` (R-A4-7) : le nom de l'instantané ou de la sauvegarde se lit avant de confirmer. « Refuser » écrit le refus |
| Les états | `awaiting_confirmation`, `confirmed`, `rejected`, `expired` (`verbrequest.States()`, contrainte `CHECK` de la migration) |
| Révoquer le jeton | Emporte ses demandes (`ON DELETE CASCADE`) : un jeton volé puis révoqué ne laisse rien à confirmer |

**L'audit** garde les deux acteurs. `verb.request` (acteur `api`, le jeton, `on_behalf_of`) quand la demande est déposée ; `verb.reject` (acteur de l'opérateur) au refus ; `verb.expire` (acteur `rule:verb_requests`) à l'échéance ; `verb.lapse` (acteur de l'opérateur) quand le jeton ne tient plus à la confirmation. Le geste confirmé s'écrit sous l'**opérateur** par son composant (`machine.delete`), avec `details.request_id` (posé par le `Recorder` depuis le contexte, jamais par le geste) et `details.on_behalf_of` de la demande. La confirmation n'a pas de ligne à elle : `request_id` relie le geste à sa demande, et la demande au jeton. Les détails des lignes `verb.*` : `verb` et `object_id`, jamais le corps.

Coût : un agent qui demande ne sait pas, par la réponse `202`, si l'opérateur a confirmé ; il ne peut pas non plus relire sa demande (`GET /api/verb-requests` est une route d'opérateur, absente de `apiTokenRoutes`). L'opérateur qui ne regarde pas la vue d'ensemble laisse la demande échoir. Les demandes survivent à un redémarrage (elles sont en base) mais pas à la révocation du jeton.

### Ce qu'un jeton ne voit pas

Les lectures de la liste rendent à un jeton ce qu'elles rendent à l'opérateur,
**sauf** six secrets masqués (le masque ne touche que les requêtes par jeton ;
les réponses de l'opérateur ne changent pas) :

| Lecture | Pour un jeton |
| --- | --- |
| `GET /api/machines` | Aucun jeton d'enrôlement en attente (`pending` vide) |
| `GET /api/jobs/{id}` | Ni l'URL de ping, qui est le secret de la tâche, ni les extraits de code qui la contiennent |
| `GET /api/probes`, `GET /api/probes/{id}` | La cible sans son mot de passe (`https://user:…@hôte`), comme dans le plan d'apply et le journal |
| `GET /api/alerts/channels` | L'adresse réduite à son schéma et son hôte (un webhook Discord porte son jeton dans son chemin), sans destinataire ni salon |
| `GET /api/firewalls`, `GET /api/firewalls/{id}` | Ni la clé d'API ni l'empreinte du certificat (`api_key` et `pin` vides) ; le secret n'est jamais rendu à personne. `/rules`, `/interfaces`, `/leases` et `/flows` ne portent ni l'un ni l'autre |
| `GET /api/manifest/export` | Le fichier de l'annuaire, le mot de passe d'une cible masqué ; il se lit, il ne se réapplique pas |

Ce qu'un jeton lit n'est pas pour autant sans risque : les **journaux bruts
des conteneurs** (`…/logs`) partent par mcp-maison chez le fournisseur du
modèle, et peuvent contenir un secret que personne n'a saisi comme tel. La
section Paramètres → Agent IA le dit.

**Le texte de tiers n'est pas une consigne.** Ce qu'un tiers a écrit (lignes
de journal, extraits d'un arrêt anormal, charges de ping, sujet d'un
certificat, noms de conteneurs, de services et de sondes) peut viser le modèle
qui le lit. C'est à mcp-maison et au client de le traiter comme de la donnée.
Côté Kagu, la défense est qu'**un jeton `read` n'écrit rien**, et qu'un
jeton `write` ne fait que ce que l'opérateur a coché : des verbes réversibles,
à débit borné, sans déploiement ni réglage, et où la suppression d'une machine
n'est qu'une demande que l'opérateur doit confirmer. Un
modèle poussé par un texte de tiers peut au pire mettre en pause une sonde ou,
si l'opérateur a coché les verbes Proxmox, éteindre proprement une VM, ou, s'il
a coché `agent.update`, redémarrer l'agent d'une machine sur la version du
serveur : cela se défait (et se lit à l'audit), mais l'arrêt coupe le service
entre-temps, et une mise à jour qui ne tient pas ramène l'agent à l'ancienne
version trois minutes plus tard, avec une alerte. Aucun verbe ne signe ni
n'importe de version.

### L'acteur d'audit et `on_behalf_of`

Une requête admise par jeton agit sous l'acteur `api` dont le nom est
l'identifiant du jeton. mcp-maison dit pour qui il appelle dans l'en-tête
`X-MCP-Maison-User` (le `sub` OIDC de la personne) ; Kagu le lit s'il y en
a **exactement un**, retire les caractères de contrôle, le borne à 200
caractères, et le range dans `details.on_behalf_of` de la ligne du journal.
Il est **indicatif** : il n'ouvre aucun droit, et il n'est lu que sur une
requête admise par jeton (ignoré sous une session ou en `forward`). Le `Recorder` le
pose après le nettoyage des détails, et jamais ailleurs : un geste ne peut pas
l'usurper. La page du journal l'affiche à côté de l'acteur (« Jeton d'API · id ·
pour alice »).

Les écritures par jeton sont les verbes : chacune s'écrit sous cet acteur, avec
son `on_behalf_of`, par le même composant et le même événement d'audit que
l'opérateur (`probe.pause`, `heartbeat.pause`, `action.order`…). Le champ n'est
jamais lu du corps de la requête : un test y met un `on_behalf_of` forgé.

### Vérifier mcp-maison

`mcp_url` (`config.toml`) est l'adresse de mcp-maison, vide par défaut :
Kagu ne le cherche pas et marche sans lui. Renseignée, Paramètres →
**Agent IA** lit son `/health` (`GET /api/settings/mcp`) à l'ouverture de la
carte et au bouton « Vérifier », jamais en fond, sans alerte.

| État | Ce que `/health` a répondu |
| --- | --- |
| `not_configured` | `mcp_url` est vide ; la carte suggère l'adresse à y écrire (l'hôte de `listen`, port 3000) |
| `reachable` | `200`, `{"status":"ok"}`, au moins un outil `kagu_*` ; la carte montre la version (« inconnue » avant v0.1.0) et le nombre d'outils |
| `group_missing` | Il répond, sans aucun outil `kagu_*` : `KAGU_URL` ou `KAGU_TOKEN` du `.env` manque ou est refusé |
| `unreachable` | Rien en 3 secondes, ou connexion refusée |
| `invalid_answer` | Un statut autre que 200, une page qui n'est pas du JSON, `status` autre que `ok`, une redirection (non suivie) |

La requête passe par `egress.Client` (la boucle locale et le réseau privé sont
l'usage voulu, le lien-local reste fermé), borne la réponse à 64 Kio, et
n'écrit rien.

### Retiré le 21 octobre 2026

Le MCP interne a quitté Kagu (#224) : `internal/mcp`, OAuth et sa page de
consentement, `/mcp`, `kagu mcp` (stdio), les 21 outils, `go-sdk`, les
tables `mcp_clients` et `mcp_codes`. Les jetons d'API vivants ont été repris
tels quels par la migration `008_api_tokens.sql`, en lecture : celui que
mcp-maison porte déjà continue de servir.

## Comment l'écran et l'API restent d'accord

Toute écriture de l'écran est une route de l'API, et tout verbe offert aux
jetons a son geste d'écran. Trois pièces le tiennent :

| Pièce | Rôle |
| --- | --- |
| `web/src/api/routes.ts` | La liste des écritures du front, chacune écrite comme dans `testdata/routes.txt` (`"POST /api/probes/{id}/actions/pause"`). `route(motif, paramètres)` rend le verbe HTTP et le chemin ; `api.send` n'accepte que cela. Aucune écriture ne part d'un chemin écrit à la main. Les lectures gardent leur chemin |
| `internal/edge/server/testdata/verbs.golden.json` | Le registre `internal/gesture/verb` (`id`, `route`, `reverse`, `level`, `token`, `body`), écrit par `TestVerbs_RegistryMatchesGoldenFile` |
| Les tests | Front (`api/parity.test.ts`) : chaque écriture déclarée est une route du serveur et a un appelant dans `api/`, chaque verbe du golden ouvert aux jetons (`token: true`) est une écriture déclarée ; un geste de niveau 3 ou 4 sans écran a sa raison dans `writesWithoutScreen`. Go (`internal/edge/server/parity_test.go`) : chaque route d'écriture est déclarée par `routes.ts` ou listée « sans écran » avec sa raison (`apply` par la socket, agent, pings) |

Coût : une écriture neuve se déclare à un endroit de plus (`routes.ts`) ; en
échange, une route sans appelant, un geste vers une route disparue ou un verbe
sans geste cassent un test au lieu de s'installer.

Les numéros de migration sont uniques (`TestMigrations_NumbersAreWellFormedAndUnique`),
et le nom du produit n'est écrit ni dans une chaîne ni dans le texte d'un
composant `.tsx` (`TestProductNameIsNotALiteral`) : le mot-symbole se lit dans la page
(`Wordmark`, la balise `application-name` que le serveur remplit).

**Le nom technique.** Tout ce qui nomme le produit sur une machine ou sur le
fil se tire de `internal/kit/brand` : `ID` (`kagu`), `ProductName` (`Kagu`)
et `TokenPrefix` (`kg`), seules valeurs écrites
(`TestBrand_EveryNameDerivesFromID`).

| Ce qui en dérive | Valeur |
| --- | --- |
| Chemins | `/etc/kagu`, `/var/lib/kagu`, `/var/lib/kagu-agent`, `/etc/kagu-agent`, `/usr/local/lib/kagu-agent/kagu-guard`, `/run/kagu-vzdump.sock`, `/run/kagu/agent.sock`, `kagu.db` |
| Unités, compte, binaire | `kagu.service`, `kagu-agent.service`, `kagu-vzdump.socket`, `kagu-vzdump@.service`, le compte `kagu-agent`, la commande `kagu`, les versions `kagu-linux-<arch>` |
| Proxmox | le rôle `KaguAgent`, le compte `kagu-agent@pve`, les instantanés `kg-…` |
| Jetons | enrôlement `kg_…`, API `kgk_…` |
| Fil | les en-têtes `Kagu-…` (agent, webhooks), `X-Kagu-Proxy-Secret`, les étiquettes `kagu-order/v2`, `kagu-agent-proof/v2`, `kagu-key-id`, `kagu-host:` |
| Docker, environnement | les étiquettes `kagu.`, le témoin `.kagu`, `KAGU_AGENT_GUARD` ; mcp-maison : `KAGU_URL`, `KAGU_TOKEN` (champ `kagu_url`), ses outils `kagu_*` (champ `kagu_tools`) |

**Aucune double lecture.** L'ancien nom (`opencloud`, `OpenCloud-`, `oc_`,
`ock_`) n'est lu nulle part : un agent ou un jeton d'avant le renommage n'est
plus reconnu, une installation d'avant se réinstalle (décision du 12
novembre). Le test qui le tient cherche l'ancien nom dans tout le dépôt, hors
migrations, journaux de versions, `.github/` et documents de `docs/projet/` ;
le code rangé sous `docs/projet/` (scripts de banc) y est soumis.
**Coût** : pas de mise à jour en place depuis une installation d'avant ;
l'historique et les secrets d'intégration se ressaisissent.

## Comment l'interface demande confirmation

Aucune écriture ne part sans que l'opérateur l'ait voulue, et aucune saisie ne
se perd d'un clic à côté.

| Cas | Ce qui s'ouvre | Où |
| --- | --- | --- |
| Un geste qui se défait, question courte (lever un silence) | La question prend la place du bouton : « Confirmer », « Annuler » | `ConfirmInline` |
| Un geste qui ne se défait pas, ou dont la question est longue (régénérer un jeton, remplacer la clé de sauvegarde, révoquer un agent, mettre un agent à jour, supprimer un canal, un incident, un plan) | Une fenêtre qui nomme la conséquence | `ConfirmModal`, `ConfirmDialog` |
| Une suppression qui peut en emporter d'autres | La fenêtre lit le plan avant de laisser confirmer ; un refus tardif le remplace | `DeletePlanDialog` |
| Une saisie à plusieurs champs (« Ajouter une machine », « Déclarer un service », l'ordre de déploiement) | Une fenêtre à son adresse ; fermer avec une saisie modifiée demande « Abandonner la saisie ? » | `Modal`, `lib/modal.ts` |

La règle de `Modal` : un clic sur le voile ne ferme rien ; Échap, la croix et
« Annuler » posent la même demande ; une saisie propre ferme, une saisie
modifiée demande d'abord. `window.confirm` n'existe plus : `useAction` ne
confirme pas, c'est la fenêtre qui précède l'écriture.

**Une fenêtre garde son adresse.** C'est une route fille de la page qui reste
en fond, et la fermer y ramène (la navigation est remplacée : le retour
arrière ne rouvre pas la fenêtre). Les fenêtres des machines, puis celles des
services, des sondes et des tâches (« Les fenêtres d'une saisie ») :

| Adresse | Fond | Fenêtre |
| --- | --- | --- |
| `/machines/nouvelle` | la liste | Ajouter une machine : trois étapes (nommer et choisir le rôle, droits sous « Avancé » ; les étapes à coller, une case et un bloc chacune ; l'attente de l'agent) |
| `/machines/{id}/reenroller` | la fiche | Ré-enrôler, pour changer la clé de l'agent : trois étapes (les droits, cochés comme le jeton de l'agent courant les demandait ; les étapes à coller, la première arrête l'agent en place ; l'attente du nouvel agent). Les droits se changent par `agent grant` (« La politique de l'agent ») |
| `/machines/{id}/proxmox` | la fiche | Déclarer (ou modifier) l'hôte Proxmox : un `Wizard` dans la fenêtre, deux étapes (l'accès ; le certificat) puis le récapitulatif |

Le jeton vit dans la fenêtre seule, jamais dans l'adresse ni dans l'historique :
rechargée, la fenêtre repart de sa première étape. **L'attente de l'agent est en
direct** : la dernière étape lit `GET /api/machines`, que le sujet `machines`
du direct relit à chaque enrôlement (`lib/enrollWait.ts`). Une machine neuve est
« connectée » quand une machine de ce nom, absente avant le jeton, a un agent
actif ; un ré-enrôlement, quand la machine a un agent actif autre que celui
d'avant. Un jeton expiré sans agent le dit, au lieu d'attendre.

Coût : une fenêtre à plusieurs champs se perd d'un rechargement (aucun
brouillon n'est gardé) ; le flou du voile demande un navigateur récent
(`backdrop-filter`), sans lui le voile reste uni.

**Les fenêtres d'une saisie.** Déclarer un
service est un `Wizard` dans une `Modal` (`pages/services/ServiceWizard.tsx`) ;
ajouter une sonde et surveiller une tâche tiennent en **un écran**
(`pages/probes/ProbeWizard.tsx`, `pages/jobs/JobWizard.tsx`, v0.5.2 U3 : un
`Wizard` d'une seule étape se rend sans barre ni récapitulatif, voir « Les
assistants d'un seul écran » plus bas). En création, l'assistant à étapes part de la
première étape ; en édition, du récapitulatif, d'où « Modifier » mène à
l'étape. Les réglages techniques sont sous « Avancé » (`Fold`). Ce qu'ils écrivent n'a pas
changé : le même corps, la même route (`POST` ou `PUT`), les mêmes refus.

| Adresse | Fond | Fenêtre |
| --- | --- | --- |
| `/services/annuaire/nouveau` | la liste des services | Déclarer un service : d'abord le choix d'un conteneur détecté (ou « saisir à la main »), puis trois étapes (l'identité, dont le type ; les unités, leurs réglages techniques sous « Avancé » ; les projets, facultatifs, avec « Créer un projet ici »). Avec `?container=`, partie de la proposition du serveur pour ce conteneur |
| `/services/annuaire/{id}/modifier` | la fiche du service | Le même assistant, ouvert sur le récapitulatif |
| `/disponibilite/nouvelle` | la liste des sondes | Ajouter une sonde : un écran (nom, adresse, Créer) ; type, machine qui sonde, service, rythme, seuils sous « Réglages » (par défaut : HTTP, la première machine qui peut sonder, chaque minute, 3 échecs avant l'alerte), ce qui est propre à HTTP ou à TCP sous « Avancé ». Avec `?service=` et `?container=`, pré-remplie |
| `/disponibilite/{id}/modifier` | la fiche de la sonde | Le même écran, sur la sonde ; une note dit ce qui remet la sonde à « Nouveau » |
| `/taches/nouvelle` | la liste des tâches | Surveiller une tâche : un écran (nom, intervalle, Créer) ; machine et grâce sous « Réglages » |
| `/taches/{id}/modifier` | la fiche de la tâche | Le même écran, sur la tâche |

**Les assistants d'un seul écran** (v0.5.2 U3, #450). Un `Wizard` qui n'a
qu'une étape se rend en un formulaire (`OneScreen`, `components/Wizard.tsx`) :
les champs, l'action finale, « Annuler ». Pas de barre, pas de récapitulatif ;
la validation de l'étape passe avant l'écriture. Les réglages dont les valeurs
par défaut suffisent sont repliés sous « Réglages » (`SettingsFold`) : le pli
dit ces valeurs en clair, fermé, et un champ faux dedans l'ouvre. Aucune
route, aucun corps, aucun refus ne change : seul l'écran perd ses étapes.

| Fenêtre | À l'écran | Sous « Réglages » (valeur par défaut dite) |
| --- | --- | --- |
| Ajouter une sonde (`ProbeWizard`) | nom, adresse | type, machine, service, rythme, seuils, requête HTTP (« HTTP depuis vps-lyon, chaque minute, 3 échecs avant l'alerte ») |
| Surveiller une tâche (`JobWizard`) | nom, intervalle | machine, grâce (« 10 min de grâce, aucune machine ») |
| Canal de notification (`ChannelWizard`) | nom, format, adresse ou destinataires, secret | alertes reçues (catégories), gravité minimale, résolutions, journal, activation (« toutes les alertes, dès Attention, avec les résolutions ») |
| Faire taire (`MuteWizard`) | objet, durée, annonce publique si l'objet le permet | type d'alerte, début, motif (« tous les types, dès maintenant ») |
| Projet (`ProjectWizard`) | nom, titre, page publique et ses champs | — |
| Plan de sauvegarde (`PlanWizard`) | source, destination | nom, nombre gardé (« 14 sauvegardes gardées, chaque nuit ») |

Gardent leurs étapes : le service (identité, unités, projets), le pare-feu (des
gestes à faire dans OPNsense entre l'identité et la clé, une empreinte à
confirmer), l'hôte Proxmox (l'empreinte du certificat se voit avant d'être
approuvée), l'ajout d'une machine (une commande à coller, puis l'attente de
l'agent). Une période s'écrit partout pareil (`describeEvery` : « chaque
minute », « toutes les 5 min »), que le champ soit en secondes (sonde) ou en
minutes (tâche).

**L'adresse de Kagu jugée locale** (v0.5.2 U3). L'URL de ping d'une tâche et
la commande d'une machine s'écrivent depuis `public_url`, ou à défaut depuis
l'adresse de la requête. Si elle paraît locale, `url_local` est vrai ; la
réponse porte aussi `url_suggestion`, l'adresse de la page **quand celle-ci est
publique**, vide sinon. L'écran (`PublicUrlNote`) en tire deux notes : un essai
local (page locale) est une **note neutre** : l'adresse publique réelle
n'est pas connue, donc la forme attendue n'est qu'un **exemple non copiable**
(`public_url = "https://kagu.exemple.fr"`), puis la relance du service
(`sudo systemctl restart kagu.service`, qui se copie) ; une page publique
avec un `public_url` local est **rouge**, et la ligne, à copier, porte
l'adresse de la page.

**Les derniers formulaires** (refonte UX, C11) : plus aucune page de
formulaire. Le pare-feu est un `Wizard` dans une `Modal`
(`pages/firewalls/FirewallWizard.tsx`), le plan de sauvegarde un écran
(`pages/backups/PlanWizard.tsx`) ;
la clé, la destination, le composant et l'incident sont des `ModalForm`, une
fenêtre à une seule étape dont l'action est dans le pied
(`pages/backups/KeyringModal.tsx`, `DestinationModal.tsx`,
`pages/availability/ComponentModal.tsx`, `IncidentModal.tsx`,
`IncidentEditModal.tsx`). Ce qu'ils écrivent n'a pas changé : mêmes routes,
mêmes corps, mêmes refus.

| Adresse | Fond | Fenêtre |
| --- | --- | --- |
| `/pare-feu/nouveau` | la liste des pare-feu | Déclarer un pare-feu : quatre étapes (l'identité et l'adresse, avec « Tester l'accès » ; les gestes à faire dans OPNsense, à cocher, avec leurs liens ; la clé et le secret ; le certificat : empreinte relevée à confirmer) puis le récapitulatif, où la clé n'est jamais en entier. La forme de la clé et du secret n'est jugée que par le serveur (`firewall.Definition.Normalize`) : son refus (`firewall.key_invalid`, `firewall.secret_invalid`) ramène à l'étape de la clé |
| `/pare-feu/{id}/modifier` | la fiche du pare-feu (onglet Résumé) | Le même assistant, ouvert sur le récapitulatif ; le secret se ressaisit |
| `/sauvegardes/cle` | la page Sauvegardes | Créer ou remplacer la clé : la phrase de passe, deux fois ; remplacer demande confirmation |
| `/sauvegardes/destinations/nouvelle` | la page Sauvegardes | Ajouter une destination : nom, machine, dossier |
| `/sauvegardes/plans/nouveau` | la page Sauvegardes | Ajouter un plan : un écran (la source, la destination, Ajouter) ; le nom et le nombre de sauvegardes gardées sous « Réglages » |
| `/sauvegardes/plans/{sujet}/modifier` | la page Sauvegardes | Le même écran ; le sujet et la sorte de source ne changent pas |
| `/sauvegardes/parcourir/{machine}/{sauvegarde}` | la page Sauvegardes | L'explorateur d'une sauvegarde restic : instantanés à gauche, fil d'Ariane, liste, sélection, bouton Restaurer avec sa confirmation |
| `/disponibilite/pages/{projet}/composants/nouveau` | la page publique du projet | Ajouter un composant : le projet est celui de l'adresse |
| `/disponibilite/pages/{projet}/composants/{id}` | la page publique du projet | Modifier ou supprimer un composant (le plan de suppression s'ouvre dans une seconde fenêtre) |
| `/disponibilite/composants/{id}` | — | Redirige vers la ligne précédente : un lien qui ne connaît que l'identifiant du composant (la fiche d'un service) retrouve son projet |
| `/disponibilite/incidents/nouveau` | l'onglet Incidents | Ouvrir un incident ou planifier une maintenance |
| `/disponibilite/incidents/{id}/modifier` | la fiche de l'incident | Corriger le titre, les cibles, la fenêtre d'une maintenance. L'entrée au fil de l'incident reste en ligne dans la fiche |

La phrase de passe de la clé ne vit que dans sa fenêtre : démontée, elle n'est
nulle part. Coût : la saisie d'un plan ou d'un pare-feu se perd d'un
rechargement (aucun brouillon n'est gardé) ; les anciennes adresses
`/disponibilite/composants/nouveau?project=` ne mènent plus à rien.

## Comment l'interface se met à jour sans recharger

1. La coquille React ouvre `/api/events` en `EventSource` ; le serveur
   répond `connected`, puis un commentaire toutes les 15 s pour tenir la
   connexion derrière Traefik.
2. Les composants publient sur le bus interne (`internal/kit/live`), par leur
   `Watcher`, **seulement ce que l'écran montre** ; onze sujets, rien
   d'autre :

   | Sujet | Publié par | Quand |
   | --- | --- | --- |
   | `machines` | `machine` | jeton émis ou annulé, enrôlement, connexion (passage en ligne ; système et version d'agent sont notés à ce moment), déconnexion (hors ligne), retrait. **Pas le signal des 30 s** : il ne bouge que le dernier signal |
   | `jobs` | `heartbeat` | création, ping, échéance dépassée, pause, reprise, suppression |
   | `resources` | `resource` | lot de mesures écrit (toutes les 30 s par agent), **au plus une fois par 30 s pour tout le bus** (`live.ResourcesEvery`) : le lot suivant attend la fin de la fenêtre, il n'est jamais perdu |
   | `containers` | `container`, `update`, `lifecycle` | rapport de conteneurs ou de réseaux écrit ; constat d'image, politique changée ; lecture de la fin de support |
   | `probes` | `probe` | essais écrits ; sonde créée, modifiée, mise en pause ou reprise, supprimée |
   | `status` | `status` | instantané public changé (empreinte de ce que le visiteur voit) |
   | `alerts` | `alert` | alerte ouverte, aggravée, rappelée, lue, résolue ; canal ou silence changé |
   | `directory` | `directory`, `manifest` | service ou projet déclaré créé, modifié, supprimé ; fichier de l'annuaire appliqué |
   | `actions` | `action` | ordre écrit, envoyé, répondu, expiré |
   | `backups` | `backup` | clé, destination ou plan écrit ; tentative notée |
   | `verb_requests` | `verbrequest` | demande de verbe à confirmation déposée, confirmée, refusée ou échue |

3. Chaque onglet reçoit le sujet, et le front relit les ressources dont le
   chemin porte ce sujet (`topicsOf`, `web/src/api/refresh.tsx`). Rien
   d'autre ne voyage dans le flux : ni identifiant, ni version.

   | Ce que l'onglet lit | Relu sur |
   | --- | --- |
   | `/api/counts` (barre latérale, vue d'ensemble) | `machines`, `jobs`, `containers`, `probes`, `status` (incidents ouverts), `alerts`, `directory` (politique de mise à jour des unités), `firewalls` et `backups` (les modules configurés) ; **jamais** `resources` |
   | `/api/verb-requests` (carte « Gestes à confirmer ») | `verb_requests` |
   | `/api/resources`, `…/resources…` | `resources` |
   | `/api/machines…` | `machines` |
   | une liste ou une fiche d'un autre domaine | son sujet (l'écart et la fiche d'un conteneur suivent aussi `directory`) |
   | `/api/actions…` | `actions` |
   | `/api/backups…` | `backups` et `actions` : l'état d'une sauvegarde est celui de son dernier ordre |
   | `/api/settings/lifecycle` | `containers`, où la lecture de la fin de support publie |
   | `/api/auth`, les autres réglages (dont `/api/settings/mcp`), `/api/api-tokens`, tout chemin inconnu | **aucun sujet** : relus à la demande de la page, ou quand tout se relit (reconnexion, action qui touche tout) |

   Une machine en ligne se lit « vue à l'instant » : son flux est ouvert, et
   la liste n'est plus republiée à chaque signal. Dix machines au repos
   (aucun essai de sonde, aucun conteneur qui change) ne publient que
   `resources`, deux fois par minute ; un onglet sur la vue d'ensemble relit
   alors `/api/resources` deux fois par minute, rien d'autre.
4. Un onglet lent voit ses sujets fusionnés : cent lots non lus font un
   seul sujet. Rien ne se perd, rien ne s'accumule.
5. Connexion coupée : le navigateur revient seul après 5 s avec
   `Last-Event-ID` ; le serveur répond `reconnected` et le front relit tout.
   **Rien n'est rejoué** : ce qui s'est passé pendant la coupure se voit au
   retour, pas événement par événement.

L'agent garde son propre flux `/agent/stream`, authentifié, qui porte
aussi les commandes du serveur ; le journal d'un service ouvre un
troisième flux, `/api/containers/{id}/logs/stream`, un par fiche ouverte.
Tous traversent la même chaîne de middlewares (panique, identifiant de
requête, journal, limite de corps à 1 Mio), qui relaie `Flush`.

### Les identifiants entrent encodés dans l'API

Une page qui lit son identifiant dans l'adresse (`/parametres/canaux/:id`,
`/taches/:id/modifier`…) le met dans un chemin `/api/…`. React Router rend
`%2F` en `/` et le navigateur résout `../` avant d'envoyer : un lien forgé,
`/parametres/canaux/..%2F..%2Fstatus%2Fcomponents%2F<id>`, ferait partir le
chargement, l'enregistrement ou la suppression de la page vers une autre
ressource, avec la garde même-origine satisfaite. Le serveur ne peut pas le
voir : il ne reçoit que le chemin déjà normalisé.

`segment()` (`web/src/api/client.ts`) passe donc chaque identifiant, qu'il
vienne d'une route ou d'une réponse du serveur, avant qu'il n'entre dans un
chemin ou une requête (`?project=`, `?container=`) :

- il refuse tout ce qui n'a pas la forme d'un identifiant du serveur
  (lettres, chiffres, `_`, `-`, `:`, 128 signes au plus : hexadécimaux, UUID,
  `local`, `svc_…`, `prj_…`, `apl_…`, entiers, et `machine:identifiant Docker`
  pour un conteneur) en levant l'erreur d'un `404` ;
- puis il l'encode (`encodeURIComponent`).

Les chemins ne se construisent que dans les modules `web/src/api/<ressource>.ts`
(`probes`, `jobs`, `machines`, `directory`…), toujours avec `segment()` : une
page n'écrit jamais d'URL `/api/…`. Une lecture passe à `useResource` un chemin
construit à la lecture, `() => …segment(id)…` : l'erreur levée devient
l'erreur de la ressource, la page montre « introuvable » sans qu'aucune requête
ne parte, et le rendu ne tombe pas. Une écriture est une fonction `async` qui
construit son chemin dedans : l'erreur devient une promesse rejetée, affichée,
jamais un bouton bloqué.

### Ce qui n'est pas encore livré ne s'affiche pas

La barre latérale et les onglets d'une machine ne montrent que des écrans
qui marchent : ni page « Bientôt », ni onglet vide. Les modules décident du
reste (« Comment les modules et le rôle d'une machine décident de l'écran »). Les adresses déjà
connues restent valides et renvoient au parent : `/machines/{id}/sauvegardes`
et `/reglages` au résumé de la machine. (`/sauvegardes` est livrée : la page
Sauvegardes.) L'onglet Journaux est un raccourci : les services de la machine
(`/api/machines/{id}/containers`), chacun avec son état et un bouton vers
`/services/conteneurs/{id}#journaux`, la carte des journaux de sa fiche ; sans
conteneur, il dit pourquoi (Docker absent, sans droit, arrêté). Aucune API
de plus.

### Sur un téléphone

Sous 860 px de large, la barre latérale devient un tiroir : un en-tête
compact porte la marque et le bouton menu, le tiroir s'ouvre par-dessus la
page derrière un voile et se ferme au clic sur le voile, sur `Échap`, à
chaque navigation et au retour en écran large ; fermé par l'utilisateur, il
rend le focus au bouton. Aucune page ne déborde en largeur : les listes
principales (machines, services, sondes, tâches) ne gardent que le nom,
l'état et le dernier moment, les autres tableaux défilent dans leur carte,
une commande à coller défile dans son bloc, les tuiles passent sur une
colonne. Les boutons y font 44 px de haut (40 px dans une ligne), pour
marquer une alerte comme lue ou la faire taire au pouce. La page de statut publique a
sa propre mise en page et n'est pas concernée.

### Limitation de débit sur `/ping`

| Clé | Débit continu | Rafale | Sert à |
| --- | --- | --- | --- |
| Adresse source résolue | 10 par seconde | 20 | Freiner l'énumération de jetons : les 404 comptent |
| Jeton | 1 toutes les 2 s | 30 | Qu'un jeton fuité ne remplisse pas la base |

Au-delà : `429` avec `Retry-After`. Derrière Traefik sans `trusted_proxies`,
tous les pings semblent venir de la boucle locale et partagent un seul seau.

Le journal des requêtes, en `log_level = "debug"`, écrit `/ping/[redacted]`
au lieu du jeton : un secret n'entre pas dans les journaux.

### Limitation de débit sur `/agent/signal`

| Clé | Débit continu | Rafale | Sert à |
| --- | --- | --- | --- |
| Machine de la session | 1 toutes les 2 s | 30 | Qu'un agent compromis ne remplisse pas le disque que toutes les machines se partagent |

La clé est la machine que la session désigne, jamais l'adresse : des
agents derrière un même proxy ne partagent pas de seau. Le seau se juge
après la session (un jeton inconnu reste un `401`, sans seau) et avant la
lecture du corps, qui peut aller jusqu'à 1 Mio.

Le dimensionnement vient de la cadence de l'agent : un signal toutes les
30 s, et après une coupure un rattrapage de quatre signaux serrés au plus
(360 lectures gardées par lots de 120). La rafale de 30 couvre sept
rattrapages d'affilée, la demi-requête par seconde quinze fois le régime
normal : un agent sain n'est jamais refusé. L'agent n'envoie rien sur
événement, tout part au signal.

Au-delà : `429 too_many_requests` avec `Retry-After`. L'agent le traite
comme passager : il remet son lot dans son tampon, garde son flux (le
fermer ferait signer une preuve neuve) et réessaie au signal suivant. Les seaux
des machines silencieuses sont balayés au passage. Ce débit ne suffit pas
seul : un signal accepté écrit jusqu'à un mégaoctet, d'où les plafonds par
machine des conteneurs.

### Limitation de débit sur l'enrôlement et l'ouverture du flux

| Clé | Débit continu | Rafale | Sert à |
| --- | --- | --- | --- |
| Adresse source résolue | 1 par seconde | 10 | Qu'on n'essaie pas jetons, identifiants de machine ou preuves à la chaîne |

Un seul seau par source pour les deux routes ouvertes, `POST /agent/enroll`
et `GET /agent/stream`. Au-delà : `429 too_many_requests` avec
`Retry-After`. Chaque essai coûte une lecture de la base et une
vérification de signature, le seau le borne. L'ensemble des aléas déjà vus
ne reçoit que des authentifications réussies, donc il suit l'activité
légitime ; ses entrées de plus de dix minutes sont balayées au passage.
Derrière Traefik sans `trusted_proxies`, tous les agents partagent un seul
seau.

## Comment les clés SSH se relèvent

C'est la première étape de #152 : **lire**, jamais écrire. L'agent inventorie
les fichiers `authorized_keys` et `authorized_keys2` de chaque compte de sa
machine ; Kagu les affiche, par machine (onglet « Accès SSH » de la fiche,
le même nom que l'onglet de Machines)
et toutes ensemble (onglet « Accès SSH » de Machines : qui peut se connecter à
quoi, par clé ou par machine). **Aucune écriture** sur une machine : ni
fichier, ni dossier, ni ordre. Le droit est `observe`, toujours acquis ; aucun
droit nouveau.

**Quels comptes.** `/etc/passwd`, lisible de tous : root et les comptes
d'utilisateur (uid d'au moins 1000, hors `nobody`), avec un nom sûr
(`^[A-Za-z0-9._@][A-Za-z0-9._@-]{0,63}$`) et un dossier personnel absolu et
propre. 64 comptes au plus ; au-delà, le relevé dit qu'il est tronqué. Un
compte sans dossier personnel, ou dont le dossier n'existe pas, est « aucun
fichier ».

**Quels fichiers.** Les deux que sshd lit par défaut (`AuthorizedKeysFile`) :
`~/.ssh/authorized_keys` et `~/.ssh/authorized_keys2`. Un `AuthorizedKeysFile`
personnalisé et `/etc/ssh/authorized_keys.d/` ne sont pas lus.

**Comment un dossier d'inconnu se lit.** Le dossier personnel est le terrain de
son utilisateur : il y pose des liens, des fichiers énormes, des tubes. L'agent
le lit comme sshd le ferait avec `StrictModes`, et un peu plus prudemment :

1. le dossier personnel est ouvert par `os.OpenRoot` : rien de ce qui est lu
   dessous ne sort du dossier, un lien symbolique qui mène ailleurs échoue ;
2. `~/.ssh` doit être un vrai dossier (pas un lien), au compte ou à root, que ni
   le groupe ni les autres ne modifient (`mode & 0o022 == 0`), sinon l'état est
   `unsafe` ;
3. chaque fichier est jugé par `Lstat` **avant** d'être ouvert (un tube ouvert en
   lecture bloquerait l'agent) : régulier, d'un seul nom (un lien dur passe
   `O_NOFOLLOW` : là où `protected_hardlinks` est coupé, un compte poserait
   dans son `~/.ssh` un second nom de `/etc/shadow`, à root et fermé aux
   autres ; sshd le lirait, l'agent non), mêmes règles de propriétaire et de
   droits, au plus 256 Kio (`too_large` au-delà) ;
4. il est ouvert avec `O_NOFOLLOW|O_NONBLOCK`, puis **rejugé sur le
   descripteur** (`fstat`) : un fichier échangé entre le jugement et l'ouverture
   ne passe pas ;
5. la lecture est bornée à 256 Kio.

**Ce qui sort.** Seulement, pour chaque clé : le fichier, l'**empreinte SHA256**,
le type, la taille en bits, un **commentaire** nettoyé (UTF-8 valide, sans
caractère de contrôle ni de mise en forme, 64 octets au plus, coupé sur une
limite de caractère) et les **noms d'options reconnus** (`command`, `from`,
`restrict`… : une liste fermée de 22 noms sshd, et `other` pour tout autre). La
valeur d'une option (`command="…"`, `from="…"`) **ne sort jamais** : un
`command=` peut porter un secret. Une ligne qui n'est pas une clé d'un des huit
types connus, ou de plus de 16 Kio, est comptée dans « lignes ignorées » et
rien d'autre. Une même clé deux fois dans un fichier n'est qu'une, avec la
réunion de ses options. 64 clés par compte, 512 par machine (un signal pèse au
plus 1 Mio) : au-delà, « tronqué ».

**L'état d'un compte** résume ses deux fichiers par le plus grave : `denied`
(illisible pour le compte de l'agent), `unsafe` (lien, fichier spécial, droits ou
propriétaire que sshd refuserait, fichier à plusieurs liens durs), `too_large`, puis `read`, ou `none` s'il n'y a
aucun fichier. Un compte `denied` n'est pas un compte sans clé : la page dit
« Illisible pour le compte de l'agent (kagu-agent) », et, une fois par
machine, que sous un compte dédié l'agent ne lit pas les clés des autres
comptes alors qu'en root il les lit toutes.

**Comment ça voyage.** L'agent relève au démarrage puis toutes les dix minutes.
Le relevé part dans le signal, section `ssh_keys`, **seulement s'il a changé**,
et une fois à chaque ouverture du flux (le serveur garde un reflet : un flux
neuf le lui redonne) ; un signal qui échoue le remet à livrer. Un agent plus
ancien n'envoie rien : la fiche dit « pas encore relevé ». Le serveur ne fait
pas confiance au relevé : il en vérifie chaque borne (comptes, clés, noms,
états, fichiers, types, empreintes, options, commentaires) et **refuse le tout**
s'il sort de ce qu'un agent peut avoir lu (`bad_ssh_keys` dans l'en-tête des
sections refusées ; le reste du signal passe). Un relevé retenu remplace
l'ancien dans une transaction et prévient le direct (sujet `machines`).

**L'API** : `GET /api/machines/{id}/ssh-keys` (404 si la machine n'existe pas ;
un relevé vide et sans date tant que l'agent n'a rien dit) et
`GET /api/ssh-keys` (toutes les machines, par nom). Lecture seule, pour
l'opérateur seul : **aucun jeton d'API** ne les lit (des noms de comptes et des
empreintes ; la liste fermée de « Comment un agent IA lit Kagu » ne change
pas).

**Une clé est dite faible** quand elle est DSA, ou RSA sous 3072 bits : un mot
sur la ligne, rien de plus. Sur l'onglet « Accès SSH », une ligne par empreinte
dit les machines et les comptes qui l'acceptent ; `root` (uid 0) est en rouge.
Le verdict passe à « À regarder » s'il reste une clé faible ou un fichier que
l'agent refuse de lire (non sûr, trop gros : l'opérateur peut le corriger).
Une machine **lue en partie** (compte que l'agent ne lit pas, relevé tronqué,
pas encore relevée) est l'état normal d'un compte dédié : le verdict reste
« Rien à signaler », avec une ligne grise « Pour tout lire, gardez l'agent en
root » ; sur cette machine, l'absence d'une clé ne prouve rien. La fiche de la
machine suit la même règle (compte illisible : pastille neutre, phrase grise). Filtres : faibles, accès root, sur une seule machine. La lecture
« Par machine » liste les comptes qui ont une clé ou qu'on n'a pas pu lire.

## Comment les liens se stockent

Un **lien** dit qu'une instance en utilise une autre. Il se **stocke** (table
`links`, migration `030`) et chaque lecture (la fiche d'un service, l'onglet
Réseau d'une machine, la carte Réseau de la vue d'ensemble) lit le même
stockage : plus aucun écran ne recalcule les dépendances de son côté.

**Une extrémité est une instance** : une machine et une clé stable.

| Clé | Pour | Pourquoi pas l'identifiant Docker |
| --- | --- | --- |
| `compose:projet/service` | un service Compose, répliques comprises | l'identifiant change à chaque recréation |
| `container:nom` | un conteneur seul | le nom est ce que l'opérateur déclare |
| `systemd:unité.service` | un binaire sous systemd | le nom est celui du relevé (L2) |

**Chaque lien porte sa preuve et sa fraîcheur.**

| Champ | Valeurs | Sens |
| --- | --- | --- |
| Preuve | `declared`, `deduced`, `observed` | écrit par l'opérateur ou par la configuration d'un outil ; déduit ; vu. **`declared` est écrite ; `deduced` est une route calculée à chaque lecture** (« Les liens déduits »), **ou** un lien lu dans l'environnement d'un conteneur, écrit à chaque inventaire (« Les liens de l'environnement ») ; **`observed` est une connexion vue sur l'hôte, gardée en mémoire seulement** (« Les connexions de l'hôte ») |
| Signal | `depends_on`, `container_link`, `operator`, `public_url`, `environment` | d'où vient la preuve : le `depends_on` de Compose, le `--link` de Docker, la main de l'opérateur, l'adresse publique d'un service avec un proxy (jamais écrit : la table ne le connaît pas), l'environnement d'un conteneur (migration `031` ; « Les liens de l'environnement »), `host_connection` (jamais écrit : la table ne le connaît pas ; « Les connexions de l'hôte ») |
| Nature | `order`, `config`, `route` | « démarre après » (les deux premiers signaux) ; « est configuré pour joindre » (l'opérateur) ; « route publique » (le proxy envoie vers le service). `traffic` : une connexion vue (« Les connexions de l'hôte ») |
| Fraîcheur | première et dernière vue | un lien d'outil non revu depuis 7 jours est **ancien** ; un lien de l'opérateur ne vieillit pas (personne ne le « revoit ») |

**Ce qui écrit.**

| Qui | Quoi | Par où |
| --- | --- | --- |
| Le suivi des conteneurs | À chaque rapport d'inventaire, les liens d'ordre des conteneurs vivants de la machine : une dépendance Compose se résout dans le même projet, un `--link` par le nom du conteneur ; ce qui ne se résout pas ne donne pas de lien. Au démarrage du serveur, de même, pour les conteneurs déjà connus | `container.OrderLinks` puis `link.Service.RecordSeen` |
| Le suivi des conteneurs, avec `observe.env` | À chaque inventaire **complet**, les liens que l'environnement des conteneurs désigne (nature `config`, preuve `deduced`, signal `environment`) | `container.EnvironmentLinks` puis `link.Service.RecordSeen` |
| L'opérateur | Un lien entre deux services, depuis la fiche de l'un (`POST /api/directory/links`, `201` et `{"id": …}`, l'identifiant du lien) | `directory.DeclareLink` : il traduit l'unité en clé, le composant `link` valide et écrit |
| Un jeton, par `link.declare` / `link.remove` (niveau 1) | Le même geste sur la même route (« La portée d'un jeton ») | Les mêmes composants : le jeton ne change que l'auteur de l'audit |

Un lien connu voit sa dernière vue avancer ; un lien qu'un rapport ne cite plus
**reste** et vieillit : un instantané manque les liens rares. Rien n'est
effacé tout seul. L'opérateur ne retire que ce qu'il a écrit : retirer un lien
tiré de Compose n'aurait aucun sens, il reviendrait au rapport suivant (la
route répond 409, `link.not_removable`, et l'écran dit de le retirer du fichier
Compose). Un lien ne range rien : aucun des deux services ne change
d'environnement (R-OBJ-8, R-C1-6 ; un service partagé vit dans son projet, les
autres le montrent par le lien). Les refus : doublon, lien vers soi-même, port hors de 1 à 65535,
service ou machine disparus, service à plusieurs unités sans l'unité nommée.

**Ce que l'agent envoie : rien de plus.** `depends_on` et `--link` remontent
depuis l'inventaire de Docker depuis la v0.5 (point 1 de « Comment le réseau
des services se lit »). L3 ne lit **aucun champ nouveau**, n'ajoute **aucun
droit** à l'agent et ne demande aucun ré-enrôlement. Ni variable
d'environnement (L5, droit `observe.env`), ni label Traefik (L7), ni connexion (L6, « Les connexions de l'hôte »).

**Ce que l'écran en fait.**

| Écran | Ce qu'il lit |
| --- | --- |
| Fiche d'un service, carte **Liens** | `GET /api/directory/services/{id}/links` : les liens des instances du service, sortants et entrants, chacun avec le service déclaré en face (ou « Non déclaré »), sa preuve, son signal, sa fraîcheur ; puis les routes **déduites** (Confirmer, Écarter) et, sous le pli « Écartés », celles qu'on a écartées (Rétablir). « Dépend de… » ouvre une fenêtre à `/services/annuaire/{id}/liens/nouveau`, qui garde les deux sens (« utilise », « est utilisé par », QA-31) |
| Onglet Réseau d'une machine | Les arêtes de dépendance (`edges`) sont les liens stockés entre conteneurs de la machine ; l'inspecteur dit la preuve et « Ancien » |
| Carte Réseau de la vue d'ensemble | Les liens entre **puces** (`links` de `GET /api/network`), en courbes entre les services, preuve au survol (« La carte Réseau de la vue d'ensemble ») |

**Audit.** L'écriture et le retrait d'un lien par l'opérateur s'écrivent
(`link.create`, `link.delete`, objet « Lien », sans port ni valeur) ; le
rafraîchissement par un rapport ne s'écrit pas, comme une mesure.

**Jetons d'API.** Aucune des routes des liens (les trois de L3, les trois gestes de L4) n'est dans la liste fermée de
« Comment un agent IA lit Kagu » : un jeton ne lit pas les liens
(décision à prendre, voir `services-modele.md` §4.1).

**Impact mcp-maison** (source absente de cet espace de travail : déduit des
formes de l'API, rien n'a été relu côté mcp-maison).

| Ce qui change | Où | Ce que mcp-maison doit suivre |
| --- | --- | --- |
| `edges[].source` (`compose`, `link`) **disparaît** | `GET /api/machines/{id}/network` (jeton ouvert), `GET /api/network` | Lire `edges[].signal` (`depends_on`, `container_link`, `operator`) ; un client qui lisait `source` ne trouve plus rien |
| `edges[]` d'une dépendance gagne `link_id`, `nature`, `proof`, `stale` | idem | Afficher la preuve et « ancien » ; champs absents d'une arête publique |
| `GET /api/network` gagne `links[]` | route d'opérateur seul | *Remplacé par R1 : voir « La carte Réseau de la vue d'ensemble »* |
| `GET /api/directory/services/{id}/links` | opérateur seul, **hors liste des jetons** | Un outil de lecture des liens d'un service si Lucas le veut : il faut une entrée dans `apiTokenRoutes` |
| `POST /api/directory/links`, `DELETE /api/directory/links/{id}` | verbes `link.declare`, `link.remove` (niveau 1, l'un inverse de l'autre, T05-17) | La réponse du verbe porte `object_id`, l'identifiant du lien, à passer au retrait ; la route de l'opérateur répond `201` `{"id": …}` au lieu de `204` |
| `links` du détail d'un service (sondes, composants de statut) | inchangé | Rien : même nom, autre sens que la carte Liens ; l'écran l'appelle « Ce qui le lie » |
| Audit : objet `link`, actions `link.create`, `link.delete` | `GET /api/audit` | Les connaître dans les filtres et les libellés |

**Ce que L3 ne fait pas.** Pas de variable d'environnement (L5), pas de
connexion vue (L6, sans écriture), pas de route Traefik (L7). Les liens de joignabilité (réseau
partagé) ne sont pas des liens.

## Les liens déduits

Un service qui a une **adresse publique** (`public_url`) est joint par chaque
service qui fournit la capacité **proxy**. La route est **déduite** : calculée à
chaque lecture, **jamais écrite**. C'est un repli faible (décision 4 de
`services-modele.md` : les routes publiques viendront du module Traefik, L7).

| Règle | Détail |
| --- | --- |
| Source | Le service qui fournit `proxy` (n'importe quelle machine). La clé est celle de **sa première unité** qui en a une |
| Cible | Le service qui a une `public_url`, par **sa première unité**. Un service à plusieurs unités est donc visé par la première : l'opérateur qui veut une autre unité écrit le lien lui-même (« Dépend de… ») |
| Nature, preuve, signal | `route`, `deduced`, `public_url` |
| Jamais vers soi | Un proxy qui a lui-même une adresse publique n'est pas joint par lui-même |
| Plusieurs proxys | Une route par proxy : Kagu ne sait pas lequel route quoi, l'opérateur écarte les autres |
| Ce que la déduction ne lit pas | L'adresse elle-même ne sort pas de l'annuaire : le lien ne porte ni l'adresse ni le port. Rien ne vient de l'agent |
| Identifiant | `ded_` + empreinte de la paire : le même à chaque lecture, sans ligne en base |
| Fraîcheur | Aucune : « Calculé à l'instant », jamais « Ancien » |

**Ce que l'opérateur en fait**, depuis la carte **Liens** de la fiche du service
(l'un ou l'autre bout) :

| Geste | Effet | Route |
| --- | --- | --- |
| **Confirmer** | La route devient un lien **déclaré** (`route`, signal `operator`) : elle est à lui, se retire par **Retirer**, apparaît sur la carte Réseau | `POST /api/directory/links/{id}/actions/confirm` |
| **Écarter** | La paire est **notée** et la déduction ne la propose plus. La route passe sous le pli **Écartés (n)** de la carte | `POST /api/directory/links/{id}/actions/dismiss` |
| **Rétablir** (sous « Écartés ») | La trace est effacée : la route se propose de nouveau | `POST /api/directory/links/{id}/actions/restore` |

**Un lien écarté ne revient pas par surprise.** La trace tient à la **paire
d'instances**, pas à l'adresse : un rapport de plus, un service modifié, une
adresse publique changée ne la ramènent pas. Test :
`TestAPI_DeducedLinks_ADismissedRouteNeverComesBackBySurprise`. Ce que ça coûte :
si la clé d'une unité change (service renommé, unité remplacée), la paire est une
autre, et la route se propose de nouveau. Retirer une route **confirmée** la rend
aussi à la déduction (on la défait, on ne la refuse pas) : pour la refuser, il
faut **Écarter** avant de confirmer.

**Où la trace vit, sans migration.** La table `links` (migration `030`) connaît
déjà la preuve `deduced`. Une route écartée y est une ligne `route` +
`deduced` + signal `operator` (c'est l'opérateur qui l'a écartée). `link.Link.Dismissed()`
la reconnaît ; `link.Service.List` ne la rend **pas** (ce n'est pas un lien : ni la
carte Réseau, ni l'onglet Réseau, ni le suivi des conteneurs ne la voient),
`ListDismissed` la rend. Contrepartie : une même colonne dit deux choses
(une ligne `deduced` est une trace de refus, jamais une route stockée) ; depuis
L5, la table porte aussi des liens `deduced` **vrais** (signal `environment`) : la
trace d'un refus se reconnaît donc à `deduced` **et** signal `operator`
(`Link.Dismissed`), et une route proposée à son identifiant `ded_`
(`Link.Proposed`). Elle compte dans les 2 000 liens de la machine.

**Ce que l'agent envoie : rien.** Aucun champ, aucun droit, aucun ré-enrôlement.
La déduction lit deux faits de l'annuaire (`public_url`, capacité `proxy`).
Banc de non-fuite : `TestAPI_DeducedLinks_SeededSecretInThePublicURL_NeverInAnyOutput`
sème un secret dans l'adresse (identifiant et paramètre) ; il n'est dans aucune
réponse ni dans la base.

**Audit.** `link.confirm`, `link.dismiss`, `link.restore` (objet « Lien », sans
adresse ni port).

**L'inspecteur du réseau.** Une route confirmée entre deux conteneurs d'une même
machine s'y lit sous **Envoie vers**, pas sous « Dépend de » : l'application ne
dépend pas de son proxy.

**Impact mcp-maison** (source absente de cet espace de travail : déduit des
formes de l'API).

| Ce qui change | Où | Ce que mcp-maison doit suivre |
| --- | --- | --- |
| `links[]` d'un service gagne `dismissed` (booléen) | `GET /api/directory/services/{id}/links` (opérateur seul, hors liste des jetons) | Une ligne `dismissed: true` est une route écartée : ni un lien, ni à compter |
| Valeurs nouvelles : `nature: "route"`, `proof: "deduced"`, `signal: "public_url"` | idem, `edges[]` et `links[]` de `GET /api/network` (`route` et `declared` après confirmation seulement) | Les connaître ; un lien `deduced` n'a pas d'heure de vue (`first_seen_at` et `last_seen_at` valent `0001-01-01T00:00:00Z`) et `stale` est `false` |
| `id` d'un lien déduit : `ded_…` | idem | Ce n'est **pas** une ligne en base : il ne sert qu'aux deux verbes `confirm` et `dismiss` ; il change si l'une des deux unités change de clé |
| Trois routes d'écriture : `POST /api/directory/links/{id}/actions/confirm`, `…/dismiss`, `…/restore` | opérateur seul, **aucun verbe** | Aucun geste MCP aujourd'hui ; en faire des verbes (`link.confirm`, `link.dismiss`, `link.restore`) est une décision de Lucas, le registre des verbes ne change pas. Répondent 204 ; 404 `link.not_found` si le lien n'est plus déduit (adresse retirée, déjà décidé) |
| `edges[]` : une arête `nature: "route"` | `GET /api/machines/{id}/network`, `GET /api/network` | Ne pas la lire comme « dépend de » : la source envoie vers la cible |
| Audit : actions `link.confirm`, `link.dismiss`, `link.restore` | `GET /api/audit` | Les connaître dans les filtres et les libellés |
| `link.signal_public_url`, `link.confirm`, `link.dismiss`, `link.restore`, `link.dismissed_title`, `link.dismissed_text`, `link.dismissed_on`, `link.deduced_help`, `link.deduced_fresh`, `network.field_sends_to`, `audit.verb_confirm`, `audit.verb_dismiss`, `audit.verb_restore` | `GET /api/catalog/{lang}` | Clés de catalogue nouvelles, fr et en |

## Les liens de l'environnement

Une image « douzaine-de-facteurs » dit où est sa base dans son **environnement**
(`DB_HOST=db`, `REDIS_URL=redis://cache:6379`). Avec le droit **`observe.env`**
(refusé par défaut, coché machine par machine), l'agent en tire des **liens**
entre les conteneurs de sa machine. Étude : `services-modele.md` §2.4,
décision 3.

**Le coût, dit franchement.** `Config.Env` est rendu **en clair par Docker, mots
de passe compris**. Les valeurs **passent donc par la mémoire de l'agent**, qui a
déjà la socket Docker (donc, de fait, root sur la machine). Ce que la règle
apporte : **rien n'est envoyé, rien n'est stocké, rien n'est journalisé**. Elle
ne promet pas que l'agent ne lit pas.

**La liste blanche, par résolution et non par nom de variable.**

| Règle | Où |
| --- | --- |
| **Sans le droit, `Env` n'est pas lu** : le second appel d'inspect n'est pas fait, et `dockerapi.Container` ne déclare pas `Env` | `dockerwatch.readEnvironment` ; `TestInventory_WithoutTheRightTheEnvironmentIsNeverAskedFor` |
| **Un type qui ne garde que des hôtes** : `dockerapi.EnvHosts` décode la liste entrée par entrée et jette le nom de la variable et la valeur ; il ne se sérialise pas (`MarshalJSON` refuse), ne s'imprime pas, ne se journalise pas | `internal/kit/dockerapi/environment.go` |
| **Extraction stricte** : `schéma://[infos@]hôte[:port]/…` (infos, chemin, requête écartés **avant** toute comparaison) ou `hôte[:port]` nu ; une valeur de plus de 1 024 octets, ou d'une autre forme, ne donne rien ; au plus 256 candidats par conteneur | `hostOf` |
| **Résolution contre l'inventaire de la machine** : un hôte n'est gardé que s'il est le nom d'un conteneur ou d'un service Compose de l'inventaire, l'un de ses alias ou l'une de ses adresses, **et** que la cible partage un réseau avec la source. Tout le reste est jeté, y compris tout mot de passe qui ne s'appelle pas comme un conteneur. Un conteneur n'est jamais sa propre cible | `dockerwatch.environmentTargets` |
| **Ce qui part** : `env_targets` = nom du conteneur visé, son projet Compose, le port (32 au plus). Ni variable, ni valeur. `DB_PASSWORD=db` ne ressort que comme « source → db » : la fuite se limite à un nom déjà public dans l'inventaire | `container.EnvTarget` |
| **Le serveur borne encore** : un rapport d'un agent sans `observe.env` (droits rapportés à l'ouverture du flux) perd ses `env_targets`, et le serveur les résout une seconde fois contre l'inventaire du **même rapport** (cible inconnue, soi-même : rien) | `agentapi.withinRights`, `container.EnvironmentLinks`, `keepEnvTargets` |
| **Un lien lu de l'environnement ne remplace jamais celui de l'opérateur** sur la même paire | `store.TouchSeenLinks` |

**Ce qui s'écrit.** Un lien `config` + `deduced` + signal `environment`, entre deux
clés d'instance de la **même machine**, avec le port nommé (s'il y en a un). Il
est **revu à chaque inventaire complet** ; un lien qu'on ne revoit plus devient
**ancien** (7 jours) et **reste** : changer une variable ne supprime pas le lien,
comme pour `depends_on`. Un lien d'environnement ne se retire pas depuis l'écran
(409 `link.not_removable`) ; il n'est pas non plus une route à confirmer ou à
écarter.

**Migration `031`.** La liste fermée des signaux est un `CHECK` : la table `links`
est refaite avec `environment` en plus, lignes recopiées telles quelles, index
remis (test sur base existante : `TestMigration031_…`).

**Ce que l'écran en fait.** Carte **Liens** de la fiche d'un service (preuve
« Déduit », signal « Variables du conteneur », « Vu il y a… », port). Si le
service tourne dans des conteneurs et que l'agent de sa machine n'a pas le droit,
une note le dit (« Les variables des conteneurs ne sont pas lues, donc aucun lien n'en est tiré… »)
avec la ligne `grant` du droit à lancer en root sur la machine (`GET …/links` rend
`environment: {machine_id, right}` : `granted`, `missing` ou `unknown` tant que
l'agent n'a rien rapporté de ses droits ; `null` pour un service sur binaire).

**Banc de non-fuite** (valeurs semées : mot de passe, jeton, `utilisateur:mot de
passe@`, jeton dans la requête d'une URL ; noms de variables) :

| Banc | Ce qu'il prouve |
| --- | --- |
| `dockerapi` · `TestEnvHosts_NeverLeavesThroughAnyOutput` | `EnvHosts` ne ressort par aucun `json`, `%v`, `%+v`, `%#v`, `%s`, ni `slog` (texte, JSON) ; une erreur de décodage ne reprend pas la valeur |
| `dockerwatch` · `TestInventory_NoSeededSecretNorVariableNameLeavesTheAgent` | le rapport complet de l'agent (JSON), son journal (niveau debug) et ses impressions ne portent ni valeur semée ni nom de variable |
| `agentapi` · `TestSignal_EnvironmentLinksNeedTheRightAndNothingSecretIsStored` | sans le droit, aucun lien ; avec, un seul ; la base entière (copie `VACUUM INTO`, octet par octet) ne porte aucune valeur ni nom, même glissés dans le signal par un agent hostile |
| `server` · `TestAPI_Environment_SeededSecretsAreInNoOutput` | idem de bout en bout (flux, signal, API), puis la base et **les réponses de l'API** (seize routes d'écran et d'audit, plus les lectures ouvertes aux jetons du MCP) |

**Audit.** Aucun : le rafraîchissement par un rapport ne s'écrit pas (comme une
mesure) ; le droit se lit dans les droits de l'agent, qui sont déjà montrés.

**Ce que L5 ne fait pas.** Pas de valeur lue ailleurs que dans la mémoire de
l'agent (ni fichier de configuration, ni `Cmd`), pas de lien entre deux machines
(un hôte distant n'est pas dans l'inventaire), pas de « confirmer / écarter » pour
ces liens (un lien faux se corrige dans les variables du conteneur ; il vieillit alors), pas de label Traefik (L7).

**Impact mcp-maison** (source absente de cet espace de travail : déduit des
formes de l'API).

| Ce qui change | Où | Ce que mcp-maison doit suivre |
| --- | --- | --- |
| Droit d'agent `observe.env` (liste fermée) | `capabilities[]` de `GET /api/machines/{id}` (jeton ouvert), `GET /api/machines`, `GET /api/session` | Le connaître dans les libellés ; refusé par défaut, absent de tout préréglage |
| Valeur nouvelle `signal: "environment"` (avec `nature: "config"`, `proof: "deduced"`) | `edges[]` de `GET /api/machines/{id}/network` (jeton ouvert), `GET /api/network` | Une arête qui n'est pas une route à décider : elle a un `last_seen`, peut être `stale`, **ne se retire pas** |
| `proof: "deduced"` ne veut plus dire « calculé à la lecture » | idem | Le lien lu dans l'environnement est écrit, revu à chaque inventaire ; seul `id` en `ded_…` est une route proposée |
| `links[].proposed` (booléen) et `environment` (`null` ou `{machine_id, right}`) | `GET /api/directory/services/{id}/links` (opérateur seul, **hors liste des jetons**) | Rien aujourd'hui ; si la route est ouverte un jour, lire `proposed` plutôt que de déduire de `proof` |
| Clés de catalogue `machine.capability_observe_env`, `machine.capability_observe_env_note`, `link.signal_environment`, `link.from_environment_help`, `link.environment_off`, `link.not_removable` (texte changé) | `GET /api/catalog/{lang}` | Clés nouvelles, fr et en |
| Aucune route, aucun verbe, aucun champ de requête | | Rien : **la parité UI / MCP ne bouge** |

## Les connexions de l'hôte

Un binaire de l'hôte (Forgejo, un reverse proxy installé sur la machine) ou un
conteneur qui **publie un port** est joint par quelqu'un. Le noyau le dit, à tout
compte, dans la table des connexions de l'**espace de noms réseau de l'agent**.
L'agent la lit et le serveur en fait des liens **observés** sur la fiche du
service. Étude : `services-modele.md` §2.3 (signal 9), décision 5.

**Sans droit élevé, et sans eBPF.** `/proc/net/tcp` et `/proc/net/tcp6` se lisent
sans droit (mesuré sur la machine de l'étude, compte non root). Aucun droit
d'agent nouveau, aucun ré-enrôlement. Ni `CAP_SYS_PTRACE`, ni `CAP_NET_ADMIN`, ni
conntrack, ni capture de paquets.

**Ce que la table donne, et ce qu'elle ne donne pas.**

| Se voit | Ne se voit pas |
| --- | --- |
| Un client **de la machine** (un compte, un binaire) qui joint un port d'écoute de la machine, y compris un port publié par Docker | Le **processus** : la table ne l'attribue qu'aux sockets du compte de l'agent. La source est donc un **compte**, jamais un service |
| Une machine du **réseau local** qui joint un port d'écoute de la machine | Les connexions **entre conteneurs** : un conteneur a son propre espace de noms réseau, y entrer demande `CAP_SYS_PTRACE` (décision 5). Ces liens restent déclarés ou déduits |
| Une adresse **publique** qui joint un port d'écoute, réduite à « Internet » | Un client externe dont le paquet est **redirigé (DNAT)** vers un conteneur sans passer par un socket de l'hôte : **non mesuré avec Docker** (aucun démon ici) ; si l'hôte n'a pas de socket, la table n'a pas de ligne |
| | Les connexions qui durent moins que la période de relevé (15 s) : un instantané manque les liens rares |

**Ce que l'agent envoie** (section `host_connections` du signal, liste blanche
par type : `hostconn.Connection`). Une ligne par **port** de l'hôte et par
**source** :

| Champ | Valeurs | Règle |
| --- | --- | --- |
| `port` | 1 à 65 535 | le port **de l'hôte** joint |
| `origin` | `account`, `address`, `internet` | liste fermée |
| `name` | compte ; adresse ; vide | `account` : un nom d'utilisateur Unix (`^[a-z_][a-z0-9_-]{0,31}$?`), le seul champ de la fiche du compte qui sorte de `os/user` (jamais le nom complet ni le dossier) ; `uid-N` si le compte est inconnu. `address` : une adresse **privée, de lien local ou de l'espace partagé 100.64.0.0/10**, forme canonique. `internet` : **jamais d'adresse** — celle d'un visiteur ne quitte pas la machine |

Une connexion de la machine **à elle-même** a deux lignes dans la table : seule
celle du client (le port distant écoute) est gardée, sous le compte du client.
Sinon elle serait comptée deux fois, sous le compte du serveur. Une connexion
**sortante** vers une autre machine ne joint aucun port de celle-ci : elle n'est
pas gardée. Au plus **512** lignes, `truncated` si la machine en a davantage.

**Les bornes, côté serveur.** Un agent n'est pas une preuve : `hostconn.Report.Validate`
refuse **en bloc** (section `host_connections`, clé `bad_host_connections`, les
autres sections sont écrites) une origine inconnue, un nom de compte qui n'en est
pas un, une adresse publique présentée comme locale, une adresse avec zone ou en
forme mappée, une adresse donnée à `internet`, un doublon, un port hors bornes,
plus de 512 lignes.

**Les ports en écoute : la clé `listening` (T07-01, R-D5-13).** Le même relevé,
dans la même section, dit aussi quels ports TCP **écoutent** (état `0A`). Seul
`hostconn` lit `/proc/net` (garde `TestOneDefinition_PortsAreReadByHostconnOnly`) ;
`setup` lit `hostconn`, jamais `ss -ltnp`.

| Champ | Valeurs | Règle |
| --- | --- | --- |
| `listening[].port` | 1 à 65 535 | un port TCP en écoute sur l'hôte |
| `listening[].reach` | `loopback`, `any`, `address` | la portée, jamais l'adresse ni le processus ; IPv4 et IPv6 d'un même port font une ligne |

Clé **absente** : l'agent ne sait pas (agent d'avant, table illisible). Clé
**vide** : rien n'écoute. Le serveur n'installe un proxy que sur le second cas :
« libre » s'établit, il ne se suppose pas. Au plus 512 lignes ; au-delà, l'agent
n'écrit pas la clé. Gardée **en mémoire** par `hostconn.Service.Listening`, comme
les vues : après un redémarrage du serveur, les ports sont « inconnus » jusqu'au
signal suivant (au plus une minute).

**Installer le proxy (T07-01).** `catalog.install` (niveau 1, fermé à tout jeton,
inverse `service.discard`) déclare le modèle du proxy
(`internal/domain/proxymodel/proxy.yml`, lu par le lecteur d'`apply`) dans un
environnement de « socle », sans rien déployer. `proxymodel.Judge` est le seul
juge, lu par la route `POST /api/catalog/install` et par `proxy_install` de la
fiche de la machine : un proxy déjà déclaré (`present`), des ports inconnus
(`ports_unknown`), le port 80 ou 443 pris, quelle que soit la portée
(`ports_taken`, « proxy déjà en place », rien n'est écrit). L'audit écrit
`service.create` puis `service.install` (le modèle dans `details`). La route
rejuge le verdict sous le verrou des installations de l'annuaire
(`Directory.InstallService`) : deux gestes simultanés vers deux environnements
de « socle » d'une machine écrivent un proxy, l'autre est refusé
`catalog.proxy_present` (R-D5-1, ARB-91). Coût : le verrou est en mémoire,
pour toutes les machines à la fois ; aucun index ne le tient en base, et
`service.declare` ou une édition qui pose `proxy` n'y passe pas. Le modèle ne
dit ni réseau `kagu-proxy`, ni `extra_hosts` : l'apply n'a pas de clé pour cela
(ARB-63) ; la forme vient du rendu.

**La place du proxy (R-D5-15, R-D5-18).** `deploy.Render` pose, sur l'unité
`proxy` du service du projet « socle » qui fournit `proxy` (`Service.SeatsTheProxy`)
et sur aucune autre : `networks: kagu-proxy: ipv4_address: 172.31.255.2` (sans
`default` : `kagu-proxy` est sa seule route), `extra_hosts:
["host.docker.internal:host-gateway"]`, et `kagu-proxy` déclaré `external` au
niveau du fichier. Les constantes sont dans `agentwire` (`ProxySeat*`) ; `setup`
ne choisit pas encore une autre plage. L'agent la juge deux fois, jamais sur le
seul fichier : la forme de l'ordre (`claimsProxySeat` : une seule unité `proxy`,
sous le dossier du socle, sinon `bad_order`), puis ce qu'il tient lui-même
(`proxy-seat.json` dans son dossier d'état : le service pour lequel il a créé
`kagu-proxy`, le réseau, l'adresse), jugé deux fois : à l'acceptation de
l'ordre et au moment d'écrire la note (un second ordre accepté place libre est
refusé `bad_order` quand il arrive à l'écriture). Au premier déploiement du proxy il crée
`kagu-proxy` (`docker network create`, plage `172.31.255.0/24`, passerelle `.1`,
`ip_range` `172.31.255.128/25` : aucun autre conteneur ne reçoit `.2`, même
proxy arrêté), après avoir noté la place ; un réseau déjà là qu'il n'a pas créé
fait échouer la création et la note est retirée. Un autre service du socle qui
réclame la place est refusé `bad_order`. Coût : la plage est fixe tant que
`setup` ne la choisit pas (une machine où `172.31.255.0/24` est pris échoue à la
création) ; la note de l'agent n'est pas relue contre Docker (un réseau retiré à
la main fait échouer `up`).

**Rendre la place (R-D5-15, FIX-ARB91-PURGE).** `docker.purge` du service que
nomme `proxy-seat.json` retire `kagu-proxy` (seulement s'il porte le label
`kagu.proxy-seat=true`), puis la note, dans cet ordre (`releaseProxySeat`,
avant l'effacement du dossier). Un réseau qui ne part pas laisse la note et le
dossier : la purge échoue et se rejoue. La purge d'un autre service ne touche ni
la note ni le réseau ; une note illisible reste, la place reste fermée. Un
nouveau `catalog.install` et son déploiement obtiennent alors la place. Coût :
les réseaux `kagu-proxy-<id>` des services exposés perdent leur proxy jusqu'au
redéploiement ; le dialogue « Purger » du proxy le dit (ligne `proxy_seat` du
plan, `Directory.DeleteServicePlan`).

**La route d'un service (T07-07, R-D5-4, R-D5-5, R-D5-12, R-D5-16).** Une adresse
`routed` voyage typée dans l'ordre de déploiement de son service, jamais en texte
libre ; l'agent écrit la route dans le dossier du proxy de sa machine, après la
santé bonne. Aucun droit nouveau : `docker.deploy` et `docker.update` le couvrent.

| Quoi | Où | Dit |
| --- | --- | --- |
| Le fichier | `conf/proxy/routes/svc-<id du service>.yml` (`agentwire.RouteFileName`), sous le dossier du proxy | un routeur et un service Traefik par adresse, nommés `<id>-<rang>` ; règle `Host(…)`, `&& PathPrefix(…)` hors de `/` ; entrée `websecure`, résolveur `letsencrypt` ; cible `http://<unité>:<port>` (le réseau `kagu-proxy-<id>`, T07-08) ; **jamais `priority`**, **jamais `{{`** (Traefik lit ses fichiers comme des gabarits Go). `0644`, écrit à côté puis renommé |
| Le rendu | `agentwire.RenderRoute`, qui compose par `proxyroute.RoutesFileOf` (le seul lieu du texte d'une route, R-ADR-6) | chaque valeur jugée avant d'être écrite (`proxyroute`) : hôte sous sa forme canonique, chemin fait de segments ni vides ni `.`/`..`, 200 octets, unité au nom d'unité, port 1-65535 ; 32 adresses et 16 Kio au plus ; un couple (hôte, chemin) une fois |
| L'ordre | `DockerParams.addresses` (`host`, `path`, `unit`, `port`) et `route` (le fichier du serveur) | le serveur lit les adresses `routed` au moment d'envoyer (`deploy.RouteAddressesOf`, triées par hôte puis chemin), refuse une unité qui n'est pas du service ou une valeur que l'agent refuserait (`deploy.address_unroutable`, 400, rien ne part) ; sans adresse, ni l'une ni l'autre clé : l'ordre d'avant, aux mêmes octets |
| La comparaison | `agentwire.CheckOrderRoute`, dans `isDeployable` | l'agent rend à nouveau de `addresses` et compare **octet par octet** à `route` ; chaque `unit` est une unité du `compose.yml` reçu. Route sans adresse ou adresse sans route : `bad_order` |
| La santé avant la route | `routeThenFinish`, seul point d'écriture | un ordre qui porte une route porte le filet, premier déploiement compris (`deploy.safetyNet`, l'agent le refuse sinon) ; la route s'écrit à la ligne « sain » de `settleUpdate`, après `first_start` réussi s'il y en a un (QA-36). Santé mauvaise (retour, `unhealthy_kept`, `first_deploy_unhealthy`) ou `first_start` en échec : rien n'est écrit, l'ancienne route reste octet pour octet. Le marqueur de la montée garde l'identifiant, les adresses et la route (rejugés à la lecture) : l'agent redémarré dans la fenêtre rejuge la santé et écrit la même route |
| Retirer | ordre sans adresse, `docker.remove`, `docker.purge` | après la santé (ou après `up` quand l'ordre n'a pas de filet), ou après le geste réussi : `svc-<id>.yml` part, rien d'autre du dossier ; un retrait en échec garde la route |
| Le dossier | `ensureRoutesDir`, `openRoutes` | au déploiement du proxy (l'ordre qui réclame sa place), l'agent crée `conf/proxy/routes/` (`0750`) et le marqueur `.kagu-routes`, et note le dossier dans `proxy-seat.json` (`folder`). Il n'écrit que là : dossier ouvert étage par étage sans suivre de lien, marqueur fichier ordinaire. Un `routes/` déjà là sans marqueur n'est pas à lui : il ne le marque pas. Le redéploiement du proxy ne touche à aucune route de service |
| L'hôte réservé | `reservedHosts`, `refuseReservedHost` | l'agent lit les `Host(…)` de `routes/kagu.yml` (la route fixe, T07-11) ; une adresse sur l'un d'eux : `route_host_reserved`, refusé avant toute écriture, Compose ne tourne pas, quoi que dise l'ordre. Rejugé à l'écriture. Fichier absent : rien de réservé (l'interface n'est pas derrière ce proxy) ; là mais illisible, sans hôte ou en lien : aucune route ne s'écrit |
| La version | `deploy.SnapshotOf` (clé `addresses`), `deploy.VersionAddresses` | l'instantané d'une version garde les adresses qu'elle routait. « Revenir à » envoie celles de la version **que le service tient encore** (hôte et chemin) : une version sans adresse retire la route ; une adresse retirée depuis, ou un hôte passé à un autre service, ne revient pas |

Une route qui ne s'écrit pas (pas de proxy géré, dossier non marqué, route fixe
illisible, disque) ne fait pas échouer l'ordre : le service tourne, la sortie dit
`route not written` et le verdict de l'adresse la montre. **Coûts** : aucun geste
ne crée encore une adresse `routed` (son unité et son port) ; un retour ne réécrit
pas les adresses en base, le redéploiement suivant renvoie celles d'aujourd'hui ;
une machine dont le proxy a été déployé avant T07-07 n'a pas de dossier marqué
jusqu'à son redéploiement ; le proxy n'est relié au réseau du service qu'avec
T07-08 ; tout agent d'avant @6 ne déploie plus rien jusqu'à « Mettre à jour
l'agent ».

**Le bouton.** La fiche de la machine porte `proxy_install` (`offered`, `reason`,
`environment_id`). `environment_id` est le premier environnement de « socle »
(`directory.BaseEnvironmentID`), vide sans socle. Le bouton « Installer le proxy
sur cette machine » n'est affiché que si `offered` ; il appelle
`POST /api/catalog/install` avec cet environnement. Sans socle, le serveur refuse
(`catalog.environment_not_base`) et l'écran affiche le refus comme tout refus ;
aucun geste ne crée le projet.

**Un proxy déjà en place (T07-10, R-ADR-6, R-D5-13).** Quand le port 80 ou 443
est pris (`ports_taken`), rien n'est installé et la fiche de la machine dit
« Proxy déjà en place » à la place du bouton. **Rien de plus n'est stocké** : la
note est la raison du jugement de `proxymodel.Judge`, relue à chaque lecture
(donc perdue au redémarrage de `serve` tant que l'agent n'a pas redit ses ports).
Toute adresse ajoutée à un service est `checked` (`directory.AddAddress`) : Kagu
la vérifie, il n'écrit aucune route. La fiche du service rend, pour chaque
adresse `checked`, la route à coller (`addresses[].route`, fiche seulement :
fermée aux jetons avec elle, absente de la liste) :

| Proxy de la machine | Forme(s) rendue(s) | Cible |
| --- | --- | --- |
| Traefik | `file` (fichier du fournisseur `file`) et `labels` (étiquettes Compose) | `<conteneur>:<port>` : un réseau commun avec Traefik |
| nginx | `server` | `127.0.0.1:<port>` publié par le service |
| Caddy | `site` | `127.0.0.1:<port>` publié par le service |
| Inconnu | aucune : la cible et le nom seuls | `127.0.0.1:<port>` |

Le texte est écrit par `proxyroute.Render`, seul lieu où une route se compose
(garde `TestOneDefinition_ARouteTextIsWrittenInTheRouteFamilyOnly`) ; `Render`
refuse tout nom, chemin, conteneur ou port qui sortirait de sa ligne, de son bloc
ou de son gabarit (`unsafe` : la fiche ne recopie alors rien). Un port inconnu
(adresse reprise d'une `public_url`) donne `port_unknown`. Le **produit** se lit
de ce que l'annuaire sait : le seul service de la machine qui fournit `proxy`,
reconnu à son image (`shape.ImageFacts.Proxy`) ou à son unité systemd ; sans
service déclaré, ou avec deux produits, il est inconnu. Le gabarit « fichier » est
`docs/installation/traefik-kagu.yml` (vérifié sur Traefik v3.5.3) ; l'entrée
`websecure` et le résolveur `letsencrypt` en sont repris et la fiche dit de les
changer si le Traefik en place les nomme autrement. Le coût : nginx et Caddy
visent un port publié sur `127.0.0.1`, que Kagu ne publie pas à la place de la
personne ; nginx n'écoute que le port 80 (le certificat reste le sien) ; les
formes nginx et Caddy n'ont pas été lues par leur produit.

La table produit → formes, cible et notes vit dans `proxyroute.ProductOf` ; le
reste du Go ne nomme aucun proxy. La garde `TestR_D6_10_*` (aucun nom
d'application dans le Go hors tests) a deux exceptions : `shape/image.go` (la
table image → catégorie et proxy) et `proxyroute.go` (la langue des proxys,
R-ADR-6, ARB-99).

**Ce qui est gardé : rien en base.** La liste fermée des signaux de `links` est un
`CHECK` ; y ajouter `host_connection` demanderait une migration, et l'étude ne
l'attribue pas à L6 (« aucune »). `hostconn.Service` garde donc les vues **en
mémoire** (voir « Ce qui est stocké »). Chaque rapport avance la **dernière vue**
de ce qu'il porte ; ce qu'il ne porte plus vieillit (« Ancien » après 7 jours) et
reste : l'absence d'observation n'est pas l'absence de lien. Le coût : un
redémarrage de `serve` efface les vues jusqu'au rapport suivant de chaque agent
(à l'ouverture de son flux), et il n'y a ni « Confirmer » ni « Écarter » pour un
lien observé (il faudrait une table).

**Le rapprochement port → instance se fait à la lecture, pas à l'écriture.**
`directory.observedLinks` cherche, pour chaque service lu, les ports TCP de
l'hôte que ses unités publient : ceux que ses conteneurs publient **aujourd'hui**
(l'inventaire de l'agent) et ceux que l'opérateur a **déclarés** (`8080:80` pour
un conteneur ; `443` seul pour un binaire, qui écoute sur l'hôte ; un port seul
d'un conteneur n'est **pas** publié ; l'UDP n'est pas dans la table lue). Une vue
sur un port que personne ne publie ne donne aucun lien. Un conteneur recréé ou un
port déclaré après coup rattache les mêmes vues.

**Le lien.** Nature `traffic`, preuve `observed`, signal `host_connection`, du côté
**entrant** du service. La source est une clé `account:nom`, `address:adresse` ou
`internet:public` (`link.KindOf`) ; ce ne sont **pas des instances**, l'opérateur
ne les écrit pas (`validKey` les refuse). L'identifiant est `obs_…`, refait de la
paire et du port.

**Ce que l'écran en fait.** Carte **Liens** de la fiche d'un service : « Utilisé
par », « Connexion vue », preuve « Observé » (au survol, ce que la table montre et
ne montre pas), signal « Connexion vue sur l'hôte », source « Compte backup »,
« Machine 192.168.1.20 » ou « Internet » (ni lien vers une fiche, ni pastille
« Non déclaré »), port, « Vu il y a… ». Aucun geste : le tiret dit que la
connexion est vue, pas écrite.

**Banc de non-fuite** (valeurs semées : mot de passe, jeton, adresse de visiteur,
nom de processus, ligne de commande, dossier de compte) :

| Banc | Ce qu'il prouve |
| --- | --- |
| `hostconn` · `TestRead_NoSeededValueLeavesTheAgent` | la table du noyau (colonnes en trop, adresse publique) et la fiche d'un compte (nom complet, dossier) ne laissent rien dans le rapport |
| `hostconn` · `TestReport_Validate` | tout rapport forgé est refusé en bloc |
| `server` · `TestAPI_HostConnections_SeededValuesAreInNoOutput` | de bout en bout (flux, signal, API) : un agent hostile glisse processus, ligne de commande, environnement, adresse d'un visiteur ; ni la base (copie `VACUUM INTO`), ni **les réponses de l'API** (routes d'écran et d'audit, lectures ouvertes aux jetons du MCP) n'en portent une |
| `server` · `TestAPI_HostConnections_ForgedReportIsRefused` | cinq rapports forgés : 400 `bad_host_connections`, aucun lien |

**Mesure.** `hostconn.TestRead_RealLoopbackConnection` ouvre une vraie connexion de
bouclage et la retrouve dans la vraie table de la machine de test (elle saute hors
Linux). L'ordre des octets des adresses suppose une machine **little-endian** (x86,
arm), comme le noyau les écrit.

**Audit.** Aucun : une lecture de l'agent, comme ses mesures.

**Ce que L6 ne fait pas.** Pas de connexion entre conteneurs (décision 5), pas de
processus attribué ni de rapprochement d'un compte à une unité systemd (étude
§2.3 : seulement si l'opérateur le confirme), pas de connexion sortante, pas
d'UDP, pas d'écriture en base, pas de « Confirmer » ni « Écarter », pas de vue sur
la carte Réseau de la machine (les liens observés n'y sont pas dessinés).

**Impact mcp-maison** (source absente de cet espace de travail : déduit des
formes de l'API).

| Ce qui change | Où | Ce que mcp-maison doit suivre |
| --- | --- | --- |
| Valeurs nouvelles `nature: "traffic"`, `proof: "observed"`, `signal: "host_connection"` | `links[]` de `GET /api/directory/services/{id}/links` (opérateur seul, **hors liste des jetons**) | Rien aujourd'hui ; si la route est ouverte un jour : ces liens ont des `id` en `obs_…`, ne sont ni `removable` ni `proposed`, et peuvent être `stale` |
| Champ `kind` sur chaque extrémité (`self`, `peer`, `from`, `to`) : `compose`, `container`, `systemd`, `account`, `address`, `internet` | la même route, `GET /api/machines/{id}/network` (jeton ouvert), `GET /api/network` | Champ ajouté : l'ignorer est sans danger. `account`, `address` et `internet` ne sont **pas des instances** : `service_id` vide, `key` en `account:…`, `address:…`, `internet:public` |
| Section `host_connections` du signal d'agent (`ProtocolVersion` inchangée) ; clé de refus `bad_host_connections` | `/agent/signal` | Aucun : réservé aux agents |
| Clés de catalogue `link.signal_host_connection`, `link.source_account`, `link.source_address`, `link.source_internet`, `link.observed_help`, `link.from_host_help` | `GET /api/catalog/{lang}` | Clés nouvelles, fr et en |
| Aucune route, aucun verbe, aucun champ de requête, aucun droit d'agent | | Rien : **la parité UI / MCP ne bouge** |

## Comment les unités systemd se relèvent

L'agent relève les **unités de service systemd** de sa machine, en lecture
seule, et **sans droit de plus** : `observe`, toujours acquis. Ce n'est pas une
hypothèse : `systemctl list-units` répond à tout compte (mesuré pour l'étude
`services-modele.md`, §2.2 ; la doc D-Bus de systemd le dit : « Read access is
generally granted to all clients »). **Rien n'est écrit** sur une machine : ni
unité, ni fichier, ni ordre.

**Ce qui est lu.** Une commande, toutes les minutes :
`systemctl list-units --type=service --all --plain --no-legend --no-pager --full`.
Aucune autre : ni `show` (les propriétés `Environment=` d'une unité peuvent
porter un secret), ni `cat`, ni fichier d'unité. La commande part avec un
**environnement vide** (`LC_ALL`, `SYSTEMD_COLORS`, `PATH` seulement) : rien de
ce que l'agent porte en variables ne lui arrive.

**Ce qui remonte (liste blanche).** Par unité, quatre champs et pas un de plus :

| Champ | Valeurs |
| --- | --- |
| `name` | `^[A-Za-z0-9:_.@-]{1,250}\.service$` : le même motif que l'annuaire accepte de déclarer ; un nom qui porte un échappement (`\x2d`) n'est pas relevé |
| `load` | `loaded`, `masked`, `error`, `other` ; `not-found` n'est pas relevé (systemd en liste pour toute dépendance citée) |
| `active` | `active`, `inactive`, `failed`, `activating`, `deactivating`, `reloading`, `other` |
| `sub` | `running`, `exited`, `dead`, `failed`, `auto-restart`, `start`, `stop`, `reload`, `other` |

Tout mot que systemd écrit hors de ces listes devient `other` : il ne voyage
pas. **La description** (le cinquième champ, du texte libre) est jetée sans être
regardée. Du relevé de l'étude, ne sont **pas** repris `MainPID`,
`ControlGroup` ni `FragmentPath` : le port d'un binaire ne s'en déduit pas sans
`ptrace`, il se **déclare**. Au plus 512 unités, par nom ; au-delà, le relevé dit
qu'il est tronqué. Si systemd ne se lit pas (commande absente, machine sans
systemd comme amorçage, échec), le relevé le dit par une **raison** de liste
fermée (`no_systemctl`, `not_booted`, `unreadable`) et ne porte aucune unité.

**Un secret n'y entre pas.** Un test (`TestRead_SeededSecret_NeverInTheReport`)
sème une valeur secrète dans tout ce que `systemctl` peut écrire en texte libre
(description, champs en trop, nom hors modèle, état inconnu) et vérifie
qu'elle n'est dans aucune sortie ; un second (`TestSystemd_SeededSecret_…`) la
suit de bout en bout : le signal que l'agent construit, les réponses de l'API
(machine, services, écart, machines, proposition) et la base. Le journal de
l'agent ne dit que des comptes. Limite assumée : **le nom** d'une unité est un
champ rapporté ; un nom de fichier n'est pas un secret, mais un opérateur qui
mettrait un secret dans le nom d'une unité le verrait remonter.

**Le chemin.** Le relevé part dans le signal, section `systemd_units`,
**seulement s'il a changé**, et une fois à chaque ouverture du flux (comme les
clés SSH). Un agent plus ancien n'envoie rien : l'onglet dit « pas encore
relevé », et un binaire déclaré reste « non observé » (jamais « absent » : ne
rien savoir n'est pas savoir l'absence). Le serveur ne fait pas confiance au
relevé : il refuse le tout (`bad_systemd_units`) s'il sort de ce qu'un agent
peut avoir lu ; le reste du signal passe, l'ancien relevé reste. Un relevé
retenu remplace l'ancien dans une transaction et prévient le direct (sujets
`machines` et `directory`). **Aucun audit** : c'est une lecture de l'agent,
comme ses mesures.

**Le rapprochement** vit dans `internal/domain/directory` (`units.go`), règle pure :
l'unité binaire déclarée (`systemd_unit`) est cherchée par son **nom** dans le
relevé de **sa** machine (jamais d'une autre).

| Le relevé de la machine… | Présence | L'écart |
| --- | --- | --- |
| a l'unité | `found`, avec ses trois états | conforme |
| est lu et n'a pas l'unité | `missing` (« Absente de la machine », avec « vérifiez son nom ») | déclaré, absent |
| manque ou est illisible | `unknown` (« Non relevée ») | non observé |

L'**état de l'unité** (en marche, en échec…) n'est pas un écart : il se lit à
côté, dans une colonne « État de l'unité ». Une unité en échec reste « conforme »
au sens de l'écart (elle existe) et rouge dans sa colonne.

**Le port se déclare.** Le relevé ne dit pas où un binaire écoute. Un binaire
déclaré sans port montre « Port à déclarer » sur sa fiche : le lien ouvre la
modification **directement sur l'étape des unités** (`?etape=units`), où le port
est demandé **à côté de l'unité**, pas sous « Avancé » (il l'était : c'était le
défaut qui cachait la seule chose à dire).

**Déclarer une unité relevée.** Sur l'onglet « Unités systemd » d'une machine,
une unité que personne ne déclare a un bouton « Déclarer » : il ouvre
l'assistant de déclaration rempli par le serveur
(`GET /api/directory/proposal?machine=…&unit=…` : nom sans `.service`, origine
binaire, l'unité, **aucun port**). Rien n'est écrit tant que l'opérateur n'a pas
validé. Un nom déjà pris sur la machine reçoit un suffixe (`forgejo-2`). Une
unité déjà déclarée est refusée (409, `directory.systemd_unit_declared`) ; une
unité absente du relevé est introuvable (404,
`directory.systemd_unit_not_observed`). « Déclarer un service » renvoie vers ces
unités (un lien par machine qui en a relevé) pour un binaire.

**L'API** : `GET /api/machines/{id}/systemd-units` (404 si la machine n'existe
pas ; un relevé vide, sans date et `available: false` tant que l'agent n'a rien
dit) : chaque unité dit le service déclaré qui la porte. Chaque unité d'un
service (`GET /api/directory/services[/{id}]`) porte `observed` (nul pour un
conteneur). Lecture seule, pour l'opérateur seul : **aucun jeton d'API** ne
lit la route des unités (la liste fermée de « Comment un agent IA lit
Kagu » ne change pas).

**Ce que L2 ne fait pas** (chantiers suivants de `services-modele.md`) : pas de
connexions de l'hôte (L6, voir « Les connexions de l'hôte »), pas de port
déduit d'un processus. Un service systemd d'**un autre utilisateur** (unités
`--user`) n'est pas vu : `systemctl` interroge le gestionnaire du système.

## La carte Réseau de la vue d'ensemble

`GET /api/network` rend **une carte en trois régions** (Internet, ailleurs, chez
vous), pas un graphe de conteneurs : le serveur la déduit (`internal/domain/netmap`,
fonction pure), le front la dessine (v0.5.2 R1, #457 ; remise en page #507).
Aucune zone, aucun nom, aucune adresse n'est écrit en dur.

**Ce que la carte lit, et d'où.** Rien ne vient de l'agent en plus : aucune
lecture neuve, aucun droit neuf, aucun ré-enrôlement.

| Fait | Source | Écrit par |
| --- | --- | --- |
| Machines, type retenu (`physical`, `vm`, `lxc`, `vps`), hôte | liste des machines, `kind` et `host` de chaque fiche | déjà là (v0.5.2 P1) |
| Invités d'un hôte Proxmox : numéro, type, état, machine rapprochée | dernier relevé de l'hôte (`proxmox_guests`) | déjà là |
| **Tag VLAN et pont de chaque carte** d'un invité | configuration de l'invité chez l'hôte (`net0: …,bridge=vmbr0,tag=50`), lue par le relevé qui lit déjà les MAC | **mémoire du serveur** (`proxmox.Service.Networks`), jamais en base : aucune migration. Un redémarrage les relit au premier relevé (au plus quelques secondes) ; d'ici là, la zone vient de l'adresse |
| Interfaces du pare-feu : nom, appareil, rôle, adresse CIDR | dernier relevé du pare-feu déclaré (`GET /api/firewalls/{id}/interfaces`) | déjà là |
| Services : conteneurs vivants regroupés par instance, unités systemd déclarées, état | suivi des conteneurs, annuaire et relevé systemd | déjà là |
| Liens : déclarés, déduits (routes à confirmer), observés | `directory.ServiceLinks` de chaque service déclaré, plus les liens stockés | déjà là (L3, L4, L6) |

**Comment un invité trouve sa zone** (dans cet ordre, la première règle qui
répond) :

| Règle | Zone | Nom |
| --- | --- | --- |
| L'adresse de la machine tombe dans le sous-réseau d'une **interface du pare-feu** (la plus précise gagne ; ni l'interface publique, ni un tunnel) | cette interface | le **rôle** de l'interface chez le pare-feu (« SERVICES »), sinon son nom |
| Pas d'adresse, mais un **tag VLAN** : les autres machines du même tag ont voté (la zone la plus citée gagne), sinon l'appareil de l'interface porte le tag (`…vlan50`, `….50`) | la zone du vote ou de l'interface | idem ; sans pare-feu, « VLAN 50 » |
| Un tag que rien ne rapproche | une zone de tag | « VLAN 50 » |
| Seulement une adresse | le **sous-réseau** supposé (/24 en IPv4, /64 en IPv6) | le CIDR |
| Ni adresse ni tag | aucune zone | la machine va dans le couloir « Sans zone », le dernier |

Un tag appris par le vote est **dit sur la zone** (`vlan`). La **teinte** (de 0 à
7) vient d'un hachage stable de l'identifiant de la zone ; deux zones ne
partagent une teinte que s'il y a plus de huit zones.

**Où va chaque machine** (le serveur décide, le front dessine ; chaque machine
a sa carte, jamais « dans » son hôte).

| Machine | Place |
| --- | --- |
| Sans hôte connu, de type `vps` **ou à adresse publique** (`machine.IsPublicAddress`), quel que soit le type que l'agent a détecté | **Adresse publique**, sans zone |
| Un invité d'une machine à adresse publique | **Adresse publique** : un invité suit son hôte |
| Sans hôte connu, à adresse privée, sans adresse ou nommée plutôt qu'adressée, de type inconnu ou non | **Réseaux privés**, dans le couloir de sa zone |
| Hôte d'invités (Proxmox ou « hôte » posé à la main) | Une carte dans le couloir de **sa** zone, qui dit « héberge N machines » |
| Invité rapproché d'une machine enrôlée | Une carte dans le couloir de **sa** zone, avec son numéro (`VM 310`) et « VM sur pve » ; jamais dans l'hôte |
| Invité que seul l'hôte connaît (sans agent) | Idem, sans service, son état tel que l'hôte le dit |
| Un modèle de VM | Nulle part |
| Une chaîne d'hôtes qui boucle, un hôte inconnu | À plat, sans hôte |

**Les couloirs.** Un couloir par zone qui contient au moins une machine, dans
l'ordre des zones (celui du pare-feu, puis les autres par nom) ; les hôtes
d'abord, puis les machines par nom. Les zones du pare-feu où rien ne tourne
n'ont pas de couloir : la réponse les liste à part (`empty_zones`). **La boucle
locale** (`lo`, `lo0`, adresse de bouclage) n'est ni une zone ni une interface
dessinée.

**Le repli par hôte.** Il ne vient qu'à **40 machines** (`netmap.FoldFrom`,
`folding: true`) : un hôte sans service en défaut (échec ou dégradé, lui ou
ses invités) part alors replié (`folded: true`). Sous 40, aucun hôte ne se
replie. Le choix de l'opérateur l'emporte ensuite, côté interface.

**Tunnels.** Une interface de pare-feu dont l'appareil s'appelle `wg…`, `tun…`,
`ovpn…`, `ipsec…` ou `gif…` est un tunnel ; un service du dehors dont le nom
contient « wireguard » ou commence par `wg` en est l'autre bout. Preuve :
**observé** (le pare-feu le lit) quand les deux bouts se voient, **déclaré**
(service de l'annuaire) ou **déduit** (une unité vue seule) quand un seul bout
se voit. Ces noms d'appareils sont les conventions des systèmes, pas la liste
des tunnels possibles : un tunnel sous un autre nom n'est pas dessiné.

**Entrées d'Internet.** Un service qui publie un port sur toutes les
interfaces de sa machine, ou qu'une connexion venue d'Internet a atteint
(L6, mot « observé »).

**Ce que la carte ne dessine pas.** Un lien dont une extrémité n'est pas une
puce de la carte (un conteneur qui ne tourne plus et n'est pas déclaré, un
compte de l'hôte, une adresse du réseau local) : il reste sur la fiche du
service. Une route déduite que l'opérateur a écartée : jamais.

**Ce que le front en fait** (`web/src/components/netmap/`, maquette
historique `docs/projet/maquettes/reseau-carte.html`, remplacée depuis #507 par
la mise en page ci-dessous : régions, couloirs, cartes).

| Élément | Rendu |
| --- | --- |
| Trois régions, de gauche à droite | **Internet** (une carte par entrée publique : service, machine, ports, « vue d'Internet »), **Adresse publique** (`network.map_public`, les machines joignables d'Internet, en cartes ; sans elles, la région disparaît), **Réseaux privés** (`network.map_private`, un couloir par réseau) ; chacune dit son indice dessous. Le réseau est celui de la machine, pas celui de la personne. Sous 860 px elles s'empilent dans le même ordre |
| Pare-feu | Un **bandeau** en tête de « Réseaux privés » : tunnels, nom (lien vers sa fiche), WAN, nombre de zones. Plus de colonne d'interfaces |
| Couloirs | Un couloir par zone qui contient une machine (nom, VLAN, sous-réseau, teinte) ; en colonnes de 300 px au moins, à la ligne sur un écran étroit. Les zones sans machine : une puce « N zones sans machine » qui se déplie au clic |
| Machine | Une **carte** : état, nom (lien vers la fiche), type (`VM 310`), adresse, « VM sur pve » (bouton), ses services en **puces** (état en mot si ce n'est pas « en marche ») ; sans service : « Aucun service » |
| Hôte | Une carte comme les autres, avec « héberge N machines » : le survol ou ce bouton met l'hôte et ses invités en évidence (les autres s'effacent) ; « VM sur pve » amène à l'hôte et fige la mise en évidence |
| Repli | À 40 machines : un hôte replié cache les cartes de ses invités et dit ses services, son pire état et leurs zones ; un bouton le déplie, « Tout replier / Tout déplier » en tête |
| Traits | Entrées d'Internet (de la carte de l'entrée à la puce du service ; un clic sur la carte met la puce en évidence), liens (plein : déclaré, pointillé court : déduit, pointillé long : observé ; « ? » : à confirmer ; pâle : ancien), **un trait de tunnel** nommé (« WireGuard · chiffré », épais, cadenas) de la carte de la machine à adresse publique à l'interface du tunnel du bandeau. **Aucun trait d'interface vers une machine** : la zone se lit au couloir |
| Preuve | Au **clavier** (focus du trait) pour une entrée ou un lien, au survol **et** au clavier pour le tunnel : la zone de survol d'un autre trait volerait le clic des cartes qu'il traverse. La même chose dans la liste « Liens (n) » sous la carte, ouverte d'office sous 860 px où les traits sont cachés |
| Teinte de zone | `oklch(from var(--accent) l c calc(h + n × 45))` : aucun jeton ajouté |

Un hôte replié reçoit sur sa carte les traits de ses invités (deux liens qui
tombent sur les mêmes ancres n'en font qu'un).

**Jeux de démonstration.** `internal/edge/server/api_network_map_demo_test.go` dit
trois réseaux génériques (la forme d'un vrai réseau : treize interfaces dont la
boucle locale, un VPS de type inconnu, un hôte et dix invités sur cinq zones ;
tout à plat ; quarante machines). Leur sortie est figée dans
`internal/edge/server/testdata/network_{demo,flat,big}.golden.json` ; le parcours
navigateur et les captures les servent à la place de la réponse du serveur.

**Impact mcp-maison** (source absente de cet espace de travail : déduit des
formes de l'API).

| Ce qui change | Où | Ce que mcp-maison doit suivre |
| --- | --- | --- |
| **`GET /api/network` change de forme** (R1, puis #507) : `zones[]`, `outside[]` (machines à plat), `home[]` (**couloirs** `{zone_id, boxes[]}`), `empty_zones[]`, `folding`, `firewalls[]`, `tunnels[]`, `entries[]`, `links[]` (`from`, `to` = identifiants de puces `s:<machine>\|<clé>`) ; une machine porte `services[]`, `host_id`, `guest_count`, `folded` (plus de `groups[].guests[]`) | route d'opérateur seul, **hors liste des jetons** : aucun jeton ne la lisait | Rien tant qu'un outil n'y est pas branché ; `GET /api/machines/{id}/network` (jeton ouvert) **ne change pas** |
| Aucune route, aucun verbe, aucun droit d'agent de plus | | Rien |

**Coût.** La carte relit tout à chaque ouverture (machines, conteneurs,
annuaire, liens de chaque service déclaré) : une quarantaine de machines et
une centaine de services tiennent sans cache ; au-delà, un cache serait à
poser.

## Comment un renvoi de menu devient un lien

Un texte qui renvoie à un écran (« réglez-le dans Paramètres → E-mails ») n'écrit
jamais le chemin : il pose un marqueur, `{link:mail}`, dans le catalogue.

| Étape | Ce qui se passe | Où |
| --- | --- | --- |
| Table | Liste fermée des cibles : identifiant, adresse de l'interface (avec ancre) et clés de catalogue des étapes du chemin. Aujourd'hui : `channels`, `api_tokens`, `mail`, `projects` | `internal/kit/lang/links.go` |
| Chargement | Chaque `{link:id}` devient un lien Markdown `[Paramètres → E-mails](/parametres#e-mails)`, libellés pris dans la langue chargée : un menu renommé change le texte sans le toucher. Un identifiant inconnu **refuse le démarrage** | `lang.Load` |
| Écran | `Rich` (utilisé par `Note`, `Field`, `SectionHead`, `Empty`) fait de chaque lien Markdown **dont l'adresse commence par `/`** un lien du routeur ; toute autre adresse reste du texte | `components/Rich.tsx`, `lib/richText.ts` |
| Client de l'API | Reçoit la phrase telle quelle : le chemin lisible, puis l'adresse | — |
| Tests | Go : un chemin « X › Y » écrit à la main dans un catalogue échoue (`TestLoad_NoMenuPathWrittenByHand`) ; le golden `internal/kit/lang/testdata/links.golden.json` fige cibles et libellés. Front : chaque adresse du golden est une route du routeur et chaque ancre existe dans Paramètres (`menuLinks.test.ts`) | `internal/kit/lang`, `web/src/lib` |

Coût : une cible de plus est une ligne dans la table **et** une ancre côté
écran ; le test échoue tant que l'un des deux manque.

## Comment une suppression se décide

**Entre objets déclarés, `restrict`** (`migrations/001_schema.sql`) : une suppression ne retire jamais en silence un autre objet
déclaré. Ce que l'objet possède (son historique, ce qu'il a observé) part avec
lui (`cascade`) ; ses alertes restent, détachées, avec le nom recopié (`set
null`). Chaque suppression a son **plan** : ce qui la retient, ce qu'elle
emporte, ce qu'elle détache, compté.

| Clé étrangère | Avant `028` | Depuis |
| --- | --- | --- |
| `probes.machine_id` (la machine qui lance la sonde) | cascade | restrict |
| `heartbeats.machine_id` | set null | restrict |
| `status_component_members.machine_id` | cascade | restrict |
| `status_component_members.heartbeat_id` | cascade | restrict |
| `status_component_members.probe_id` | cascade | restrict |
| `declared_services.machine_id`, `probes.service_id`, `status_component_members.service_id` | restrict | inchangé |

**Ce qu'une suppression emporte**, tel que le code le fait (le modèle cible,
avec ce qui n'existe pas encore, est dans `24-modele-cible.md`) :

| Supprimer | Retenue tant que (restrict) — clé du 409 | Emporte (cascade, compté) | Détache (compté) | Ensuite |
| --- | --- | --- | --- | --- |
| Machine | services déclarés `machine.has_declared_services` ; sondes qu'elle lance `machine.has_probes` ; tâches rattachées `machine.has_heartbeats` ; destinations de sauvegarde qu'elle porte `machine.has_backup_destinations` ; plans de sauvegarde dont elle est la source `machine.has_backup_plans` ; composants qui l'affichent `machine.shown_on_status` | agents et leurs droits, jetons de ré-enrôlement, mesures (brut, horaire, journalier ; les volumes avec le brut), réseaux et volumes Docker, conteneurs (leurs mesures et réseaux avec eux), transitions de conteneur, constats d'image, clés SSH relevées, unités systemd relevées, hôte Proxmox déclaré (compté ; ses VM et ses stockages partent avec lui, non comptés), clés ignorées, silences ; le moteur Docker, non compté | alertes, incidents (le lien seul), VM Proxmox rapprochées d'elle (le lien seul : la VM reste dans l'hôte) | flux coupé, alertes ouvertes résolues ; l'agent ne peut plus se connecter |
| Service déclaré | sondes, composants : `directory.service_linked` | unités (et fournitures, non comptées), silences | liens de projet, conteneurs (redeviennent non déclarés), alertes (gardent leur conteneur), incidents (le lien seul) | rapprochement refait ; rien ne touche la machine |
| Projet | — | — | sa page publique, ses composants et leurs membres ; les liens de projet (les services restent) | — |
| Sonde | composants : `probe.shown_on_status` | essais, jours, silences | alertes, incidents (le lien seul) | jeu de sondes renvoyé à sa machine |
| Tâche | composants : `job.shown_on_status` | pings, exécutions, silences | alertes, incidents (le lien seul) | l'URL de ping ne répond plus |
| Composant de statut | — | membres | — | page publique relue |
| Page de statut | — | composants, membres | — | son adresse répond `404` |

- **Le plan se lit avant** : `GET /api/machines/{id}/delete-plan`,
  `/api/directory/services/{id}/delete-plan`,
  `/api/directory/projects/{id}/delete-plan`, `/api/probes/{id}/delete-plan`,
  `/api/jobs/{id}/delete-plan`, `/api/status/components/{id}/delete-plan` :
  `{blocked, blockers: [{kind, objects: [{id, name}]}], removes: [{kind,
  count}], detaches: [{kind, count}]}`, un genre vide n'y figure pas. 404 pour
  un objet inconnu ; la machine Kagu a son plan comme les autres. Le
  composant le rend par `DeletePlan` (`DeleteServicePlan`, `DeleteProjectPlan`,
  `DeleteComponentPlan`), le store le compte (`internal/edge/store/deletion.go`),
  le paquet `internal/kit/deletion` en porte la forme.
- **Le `DELETE` relit le plan dans sa transaction** et refuse tant qu'il est
  bloqué : 409 avec la clé du premier genre qui retient, dans l'ordre du
  tableau, et le plan entier dans le corps (`{"error": "machine.has_probes",
  "plan": {…}}`). Un lien posé entre la lecture du plan et le `DELETE` ne passe
  donc pas ; la clé étrangère en `restrict` reste le filet. Il n'y a pas de
  « tout supprimer en cascade » : l'opérateur supprime ou détache chaque objet
  qui retient (changer la machine d'une sonde, retirer la machine d'une tâche
  ou d'un composant), puis supprime.
- **L'interface** montre le plan dans la boîte de confirmation de chaque
  bouton Supprimer (machine sans historique, service, projet, sonde, tâche,
  composant) : ce qui retient, nommé, et le bouton fermé ; ce qui part ; ce qui
  reste détaché. Un 409 reçu quand même remplace le plan par celui du serveur.
- **Un jeton d'API** ne supprime rien : aucune écriture ne lui est ouverte, et
  aucune route du plan n'est dans sa liste. **`apply -prune`** passe par les mêmes gestes (« Le plan »).
- Les silences n'ont pas de clé étrangère : le moteur des alertes les retire
  avec leur objet ; le plan les compte quand même.

## Le journal d'audit

Deux lectures sont réglées à l'écran, sans toucher aux lignes : l'accès à
l'interface (un seul objet, nommé `interface` en base) se désigne par sa sorte,
et la révocation de tous les jetons posée à la création du compte
(`api_token.revoke`, `all=true`) se lit « Compte créé : les jetons d'API
existants sont révoqués (n) », ou « aucun jeton d'API à révoquer ».

Qui a fait quoi, quand, sur quel objet. Chaque geste qui **écrit un objet
déclaré ou une autorité** ajoute, une fois réussi, une ligne à `audit_events`
par `internal/kit/audit` (« Ce qui est stocké, et où »). C'est le journal que la
direction (thème 7) veut avant la première action : chaque ordre signé
envoyé à un agent y a sa ligne, `action.order`, écrite avant qu'il parte.

**L'acteur voyage dans le contexte.** Celui qui le connaît le pose
(`audit.WithActor`), le composant écrit son événement sans le nommer
(`Recorder.Record`), le Recorder le lit (`audit.ActorFrom`). Les quelque
quarante gestes gardent leur signature. La contrepartie : un geste appelé sans
acteur dans son contexte n'est pas refusé, il s'écrit sous `unknown`, avec un
`WARN audit event without actor` au journal du processus, et l'onglet le montre
en rouge. Un test le prouve ; un autre joue les gestes par l'API, sous
une session, et vérifie que chacun porte l'opérateur et aucun secret.

| `actor_kind` | `actor_name` | Posé par |
| --- | --- | --- |
| `operator` | En mode `native`, la session : `actor_name` est son identifiant (`operator:<id>`), `actor_label` le compte ; en mode `forward`, l'identité transmise par le SSO ; vide à la première configuration, seul geste admis sans compte (un en-tête Basic, qu'aucun mode ne lit, ne nomme personne ; le compte créé se lit dans les détails). Borné, sans caractère de contrôle | `server`, sur toute route de l'opérateur, juste après `requireOperator` (`withOperatorActor`) |
| `api` | L'identifiant du jeton d'API ; la personne au nom de qui l'agent appelle est dans `details.on_behalf_of` (en-tête `X-MCP-Maison-User`, bornée à 200 caractères), indicative, pas une preuve. Le **nom du jeton**, recopié à l'écriture, est dans `actor_label` | `server`, sur une route admise par jeton (`admitAPIToken`), pour ses lectures, ses verbes et ses refus (`api_token.deny`) |
| `cli` | Sur la socket, `uid:<uid>` du pair, lu par `SO_PEERCRED` (le noyau l'atteste) ; pour un apply, ensuite, le compte que la commande déclare : indicatif, pas une preuve | La socket de commande (`markControlSocket`), puis `apply` sous le nom qu'il porte déjà dans `applies` ; `kagu secrets forget`, qui écrit sur la base. Les lignes `auth.disable` d'avant T02-08 portent le nom que la commande déclarait |
| `rule` | Vide | `serve`, sur son contexte racine : ses boucles de fond et ce qu'il fait au démarrage (une sonde qui porte des identifiants mise en pause, la fenêtre d'une maintenance qui s'ouvre ou se ferme) |
| `agent` | L'identifiant de la machine que l'agent présente | `agentapi` : l'enrôlement, et les sections du signal : des observations, que rien ne journalise, et le refus d'un ordre (`action.refused`) |
| `unknown` | Vide | Personne : un oubli de câblage, montré au lieu d'être tu |

L'acteur `mcp` (et les sortes d'objet `mcp`, `mcp_token`, `mcp_session`, les
actions `mcp.*`, `mcp_token.*`, `mcp_session.*`) ne s'écrit plus depuis le
21 octobre 2026, mais les lignes déjà écrites restent : le journal est en ajout
seul, elles se lisent, sous un libellé « ancien ».

**Le nom du jeton, instantané.** `actor_label` est écrit avec la ligne
(`audit.API(id, nom, pour qui)`), jamais retrouvé par jointure : révoquer le
jeton efface sa ligne `api_tokens`, et les gestes d'avant gardent son nom
d'alors. Le `Recorder` le borne (80 caractères, sans caractère de contrôle) ;
c'est le nom que l'opérateur a choisi, jamais un secret. Les lignes d'avant la
`017` et les acteurs sans nom (personne, règle, agent, commande) n'en ont pas :
elles se lisent comme avant, par `actor_name`. Les noms de deux jetons vivants
ne se confondent pas : la création refuse un nom déjà porté
(`api_token.name_taken`, `409`, sans égard à la casse) ; les jetons déjà créés
ne sont pas touchés, et un nom d'un jeton révoqué redevient libre.

**Ce que l'opérateur lit** (page **Journal**) : une pastille par genre, puis
le nom.

| Genre | Pastille | Suite |
| --- | --- | --- |
| `operator` | Personne (verte) | L'identité vue par l'authentification |
| `api` | Jeton d'API (teinte d'accent) | Le nom du jeton, puis **pour : <qui>** en gras ; **pour : inconnu** en discret quand le jeton n'a pas dit pour qui (un jeton d'écriture sans identité d'appelant se voit) |
| `agent`, `rule`, `cli` | Agent, Règle, CLI (neutres) | L'identifiant de la machine, de la règle, ou le compte système |
| `unknown` | Acteur inconnu (rouge) | Rien : un oubli de câblage |

Un filtre par genre et une recherche (nom du jeton, identifiant, « pour qui »,
sans casse ASCII) s'appliquent côté serveur : `actor_kind=` et `actor=` sur
`GET /api/audit`. Coût : la recherche lit `details` en JSON sans index, ce qui
reste bon pour un journal d'un an et de cette taille, à revoir s'il grossit.
Un jeton lit la même route (`GET /api/audit`) : il y voit `actor_label` en
plus ; l'audit ne porte aucun secret, rien n'y est masqué. Un champ ajouté
n'en retire ni n'en renomme aucun. Il n'y a pas de commande `kagu audit` :
la seule autre sortie texte de l'audit est la notification d'un canal, qui
nomme le jeton par son nom (« Par Jeton d'API « nom », … ») et ajoute
`actor_label` à son corps JSON.

### Ce qui est journalisé

`action` est `<object_kind>.<verbe>` ; l'objet porte son identifiant et son
nom **recopié** au moment du geste. Un apply n'a pas d'événement à lui : chaque
objet qu'il écrit passe par le geste de son domaine, donc s'y inscrit, sous
l'acteur de l'apply et avec son `apply_id`.

| Geste | `action` | Objet | Détails |
| --- | --- | --- | --- |
| Émettre un jeton d'enrôlement, l'annuler | `enrollment_token.create`, `.cancel` | Le jeton, au nom de la future machine | `expires_at`, `capabilities` (les droits demandés) |
| Ré-enrôler une machine | `machine.reenroll` | La machine | `token_id`, `expires_at`, `capabilities` |
| Enrôlement par l'agent | `agent.enroll` (avant la table `agents` : `machine.enroll`, que les lignes déjà écrites gardent) | L'agent, nommé par sa machine | `machine_id`, `hostname`, `address`, `capabilities` |
| Archiver une machine (garder l'historique) | `agent.revoke` | L'agent, nommé par sa machine | `machine_id`, `hostname`, `address`, `capabilities` |
| Retirer une machine (sans historique) | `machine.delete` | La machine | `hostname`, `address` |
| Déclarer, retirer l'hôte Proxmox d'une machine | `machine.proxmox_set`, `machine.proxmox_unset` | La machine qui porte l'hôte | `token_id` (ses quatre premiers caractères), `host` (l'hôte et le port, sans le schéma ni le chemin), `pinned` (`yes` ou `no`) ; au retrait, rien. **Ni l'adresse complète ni le secret** |
| Projet | `project.create`, `.update`, `.delete` | Le projet | `title` |
| Service déclaré | `service.create`, `.update`, `.delete`, `.review` | Le service | `machine_id`, `nature`, `origin`, `units` ; pour `.create` et `.update` d'une déclaration, `fields` (les champs changés, `directory.Classify`) |
| Remise refusée | `service.restore_refused` | Le service | `key` (le refus de l'annuaire), `service_id`, `run_id` ; acteur `rule`/`deploy` |
| Prise en main | `service.manage` | Le service | `machine_id`, `folder`, `compose_project`, `trigger` (`deploy` ; « Confirmer » de T06-14 à venir) |
| Politique d'une unité | `unit.update_policy` | L'unité, nommée `service/unité` | `service_id`, `policy` |
| Clé ignorée, puis plus | `ignored_key.create`, `.delete` | `machine/sorte/valeur` | `machine_id`, `kind` |
| Sonde | `probe.create`, `.update`, `.delete`, `.pause`, `.resume` | La sonde | `kind`, `target` **masquée**, `machine_id`, `service_id` |
| Tâche | `heartbeat.create`, `.update`, `.delete`, `.pause`, `.resume`, `.regenerate_token` | La tâche | `machine_id`, `interval_seconds`, `grace_seconds` ; jamais le jeton |
| Composant de la page publique | `status_component.create`, `.update`, `.delete` | Le composant | `project_id`, `members` |
| Incident | `incident.open`, `.update`, `.delete` | L'incident, par son titre | `impact`, `status`, `targets` (le nombre d'objets visés) |
| Message au fil d'un incident, fenêtre d'une maintenance | `incident.post` | L'incident | `status`, `message` (déjà public) |
| Page de statut | `status_page.create`, `.update`, `.delete` (avant la `034`, `status_page.update` nommait la page unique par son titre) | La page, par son slug | `title`, `announcement`, `language`, `project_id` |
| Canal | `channel.create`, `.update`, `.delete` | Le canal | `format`, `min_severity`, `notify_resolve`, `receives_audit`, `attach_logs`, `enabled` ; à la modification `url_changed` et `secret_changed`, et, si l'adresse change, `previous_host` et `host` ; **jamais les valeurs** ; le jeton Matrix gardé n'est gardé que si schéma, hôte et port de l'adresse sont inchangés, sinon `channel.secret_required` |
| Silence (`mutes`) | `mute.create`, `.delete` | Le silence, au nom de l'objet tu | `kind`, `target_kind`, `target_id`, `reason`, `starts_at`, `ends_at`, `announce`, `public_title` |
| Marquer une alerte, une sélection, comme lue | `alert.acknowledge` | L'alerte ; une sélection n'a pas d'objet | `kind`, `object_kind`, `object_id` ; pour une sélection `alert_ids` et `acknowledged` |
| Réglage | `settings.update` | `language`, `mail_relay`, `disk` ou `lifecycle` | La valeur ; le relais sans son mot de passe, avec `password_changed` et `previous_host` ; le mot de passe gardé n'est gardé que si hôte, port et mode TLS sont inchangés, sinon `settings.mail_password_required` |
| Accès à l'interface | `auth.enable`, `.change_password` ; `.reset_password`, `.change_mode` (root, par le canal local) ; `.disable` ne s'écrit plus depuis T02-08, les anciennes lignes se lisent | `interface` | `mode`, `username`, `header` ; jamais le mot de passe ni son empreinte |
| Jeton d'API, tous les jetons | `api_token.create`, `.revoke`, `.deny` | Le jeton ; tous (à l'activation de l'authentification, ou par `admin tokens revoke-all`) sans objet | `scope`, `verbs`, `expires_at` ; pour `.deny`, `verb` (l'identifiant du registre que le jeton a tenté sans le porter, jamais ce que le client a écrit) ; pour tous `all`, `api_tokens` ; jamais le jeton ni son préfixe |
| Demande d'un verbe à confirmation | `verb.request` (acteur `api`), `verb.reject` (opérateur), `verb.expire` (acteur `rule:verb_requests`), `verb.lapse` (opérateur) | La demande, nommée par l'objet visé | `verb`, `object_id` ; le geste confirmé porte `request_id` (« Les verbes à confirmation ») |
| Anciennes lignes du MCP, lues seulement | `mcp.*`, `mcp_token.*`, `mcp_session.*` | Le client OAuth, le jeton, la famille coupée | Ce qu'elles portaient ; plus aucune ne s'écrit |
| Clé perdue, secrets oubliés | `secrets.forget` | — | `channels_disabled`, `ping_tokens_renewed` |
| Envoyer un ordre à un agent | `action.order`, avant l'envoi | Le run, nommé par sa machine | `kind`, `machine_id`, `agent_id` ; pour `agent.update`, `from` (version de l'agent) et `to` (version visée), pour `agent.rollback`, `from` |
| Clé de sauvegarde créée, remplacée | `backup_keyring.create`, `.replace` | La clé | `fingerprint` ; jamais la phrase ni la clé privée scellée |
| Destination de sauvegarde | `backup_destination.create`, `.delete` | La destination | `name`, `machine_id`, `path` |
| Plan de sauvegarde | `backup_plan.update`, `.delete`, `.run` | Le plan (son sujet) | `source_kind`, `destination_id`, `keep` ; source machine : `source_machine_id`, `producer`, `selector` en plus ; `.run` : `run_id`, `destination_id` (sous `rule:backup` la nuit) |
| Un agent revenu à la version précédente, seul, rapporté par son signal | `action.rolled_back` (acteur : l'agent de la machine ; une fois : un rapport rejoué ne s'écrit pas) | Le run de la mise à jour, nommé par sa machine | `kind`, `machine_id`, `agent_id`, `reason` (`rolled_back_timeout`, `rolled_back_crash`, `rollback_failed`), `target` (la version refusée), `version` (celle qui tourne) |
| Une montée de version de service revenue en arrière (`docker.update`, `rolled_back_version` ou `rollback_failed`) | `action.rolled_back` (acteur : l'agent ; une fois) | Le run de la montée, nommé par sa machine | `kind` (`docker.update`), `machine_id`, `service_id`, `service`, `reason`, `target` (la version qui n'a pas tenu), `version` (celle d'avant, remise dans l'annuaire) |
| Le drapeau « à mettre à jour en dernier » | `machine.update_last` (une fois par changement) | La machine | `update_last` (`true` ou `false`) |
| Un ordre refusé par l'agent, rapporté par son signal | `action.refused` (une fois : un rapport rejoué ne s'écrit pas) | Le run, nommé par sa machine | `kind`, `machine_id`, `agent_id`, `reason` (`right_missing:agent.update`, `bad_signature`…) |

### Ce qui ne l'est jamais

| Quoi | Pourquoi |
| --- | --- |
| Les lectures | Le journal dit ce qui change, pas qui regarde |
| Les observations : signal d'un agent (mesures, conteneurs, essais de sondes, constats d'images), pings d'une tâche, échéances, alertes ouvertes, aggravées ou résolues par le moteur, livraisons, purges | Elles ne changent rien de déclaré ; leur histoire a déjà sa table |
| Tester un canal ou le relais, « vérifier maintenant » une image | Un envoi ou une lecture, aucune écriture |
| **Un secret** | Ni mot de passe, ni jeton, ni secret, ni URL de webhook, ni empreinte. Chaque composant ne passe que des champs choisis ; le Recorder ajoute un filet : un détail nommé `password`, `token`, `secret` ou `url`, ou qui finit par `_password`, `_token`, `_secret`, `_url`, est retiré et dit en erreur (`audit detail dropped`). Un détail vide est retiré aussi |

### Écriture, lecture, rétention

- **Après le geste, à part.** La ligne s'écrit une fois le geste réussi, par
  sa propre instruction, bornée à 5 s et détachée du client qui raccroche ;
  elle n'est pas dans la transaction du geste. Un échec d'écriture ne défait
  pas le geste : il est journalisé en erreur (`record audit event`). C'est le
  prix de ne pas toucher aux quarante transactions. Un ordre, lui, écrit son
  run puis son événement **avant** de partir (« Comment un ordre part et
  revient ») : une trace existe même si l'envoi échoue.
- **Ajout seul.** Un déclencheur refuse toute modification d'une ligne ; seule
  la mise à nul de `apply_id`, par la clé étrangère, passe. La seule
  suppression est la purge à l'âge.
- **Un an** (`audit.Retention`), purgé par la boucle des alertes, au
  démarrage puis une fois par jour.
- **Lire** : `GET /api/audit?limit=&before=&object_kind=&object_id=&actor_kind=&actor=`,
  lue par l'opérateur et par un jeton d'API, 50 par page, 200 au plus, du plus récent au plus ancien ;
  `next_before` donne la page suivante, `null` à la fin. Un nombre illisible
  ou une sorte d'objet ou un genre d'acteur inconnu, ou une recherche de plus de 200 caractères : `400 bad_query`. Dans l'interface, l'onglet **Journal** (`/journal`, au menu) : date, acteur, action, objet, détail replié ; cliquer un
  objet ne montre que son histoire.

### Envoi aux canaux

Chaque événement part, en plus de la base, vers les canaux **actifs** cochés
« Recevoir le journal » (`alert_channels.receives_audit`, migration `004`) :
une base effacée n'efface pas la trace. Le notifieur des alertes fait le
travail (même file, mêmes ouvriers, mêmes essais espacés) ; seule la table de
ses livraisons est à part, `audit_deliveries`.

Le flux d'un geste :

1. Le `Recorder` écrit l'événement par `InsertAuditEvent`, qui, **dans la même
   transaction**, réserve une livraison `pending` par canal actif qui reçoit
   le journal, et rend l'identifiant de l'événement.
2. Le `Recorder` prévient son `Forwarder` (interface de `internal/kit/audit`,
   que le moteur d'alertes implémente ; branché par
   `journal.SetForwarder(alerts)`). `audit` reste un outil : il ne connaît
   pas `alert`.
3. Le moteur confie au notifieur chaque livraison `pending` de l'événement.
   Le notifieur fait **un seul essai** dans l'ouvrier et note l'issue
   (`delivered`, ou `failed` avec l'heure du suivant).
4. Le balayage de 30 s rejoue ce qui est échu : 5 s, 30 s, 2 min, 10 min,
   30 min, puis toutes les heures, jusqu'à 24 h après la réservation, où la
   livraison est abandonnée. La ligne repasse `pending` avant de partir.

| Décision | Pourquoi, et ce que ça coûte |
| --- | --- |
| **Réservée dans la transaction de l'événement** | Une coupure entre l'écriture et l'envoi laisse des lignes `pending` que le démarrage rejoue : rien ne se perd. Au démarrage, une livraison que `ForwardAuditEvent` a déjà confiée n'est pas reprise par `Requeue`, ni l'inverse. Un double reste possible pour un envoi coupé entre la réponse du canal et l'écriture de son issue. Coût : l'insertion de l'événement devient une transaction (le geste, lui, reste hors de sa transaction) |
| **Un seul essai dans l'ouvrier**, les suivants par la base | Un `apply` de 200 objets vers un canal Discord qui répond 429 ne doit pas tenir les quatre ouvriers 35 s chacun et retarder les alertes. Coût : un canal en panne reçoit le journal en retard (jusqu'à 24 h d'essais), jamais en double |
| **Ni silence, ni limite de débit, ni seuil de gravité** | « Taire » vise les alertes, la limite protège des tempêtes d'alertes : le journal part entier |
| **Pas de rattrapage** | Un canal coché reçoit les événements écrits **après** ; rien du passé n'est renvoyé. Un canal désactivé n'a pas de livraison réservée : le réactiver ne rattrape rien non plus |
| **Passé 24 h, la livraison est abandonnée** | Même `RetrySpan` que les alertes. Le journal reste dans la base ; seul l'envoi est perdu, dit au journal du serveur (`audit delivery abandoned`) ; la page Journal ne compte plus la livraison |
| **Sans notifieur, rien ne part, tout attend** | Les commandes hors ligne (`secrets rotate`…) écrivent l'événement et ses livraisons `pending` ; le prochain démarrage de `serve` les rejoue (`Requeue`) |
| **Message court, jamais un secret** | Le titre dit le verbe, la sorte d'objet et son nom ; le corps, l'acteur et l'instant UTC. Les détails ne figurent que dans le corps JSON, déjà débarrassés des champs qui disent un secret par le `Recorder`. Les noms choisis par un agent sont protégés comme dans les alertes |
| **Identifiant de transaction Matrix : `audit-` en plus** | Deux tables, deux suites d'identifiants : sans ce préfixe, une livraison du journal pourrait égaler celle d'une alerte (même numéro, même seconde) et Matrix jetterait le message en doublon |

**Ce que le canal reçoit.** Le même format que ses alertes. Titre :
« Journal · <verbe> · <sorte d'objet> « <nom> » » ; corps : « Par <acteur>
« <nom> », <instant UTC, RFC 3339>. » (sans le nom, « Par <acteur>, … »). En
JSON, un corps à lui : `event: "audit"`, l'événement tel que la base le garde
(`id`, `at`, `actor_kind`, `actor_name`, `actor_label` s'il existe, `action`, `object_kind`, `object_id`,
`object_name`, `details`), signé comme les alertes
(`Kagu-Signature`), avec `Kagu-Event: audit`. ntfy : priorité
`default`. Le lien mène à `<public_url>/journal` quand `public_url` est réglé.

**L'état se lit au journal.** `GET /api/audit/forwarding` rend `{channels,
failing}` : combien de canaux reçoivent le journal, combien de livraisons sont
en échec **et encore rejouées** (une livraison abandonnée n'y compte plus :
sinon une panne d'une heure laisserait l'avertissement un an). La page **Journal** le dit en tête : un avertissement quand aucun
canal ne le reçoit, un autre quand des envois échouent. Pas de fiche par
livraison : le journal du serveur dit pourquoi (`audit delivery abandoned`).

**Le verrou.** Les gestes du moteur d'alertes journalisent en tenant ses
verrous ; `ForwardAuditEvent` n'en prend aucun (lectures du store et
`Enqueue`, qui ne bloque jamais). Il ne tient que le sien, `auditMu`, partagé
avec `Requeue` le temps de lister : c'est lui qui empêche un envoi double au
démarrage.

**File pleine.** Comme pour les alertes, `Enqueue` ne bloque pas : une file
pleine (1 024 envois) laisse la livraison `pending`, et seul le démarrage
suivant la rejoue. Un `apply` très large vers plusieurs canaux lents peut
l'atteindre.

## Les refus

Un refus dit à l'opérateur que sa demande est impossible en l'état ; ce
n'est pas une panne. **Sa clé de catalogue est déclarée avec l'erreur, dans
le domaine** : `probe.ErrNameInvalid = refusal.Invalid("probe.name_invalid",
"probe name must be 1 to 80 characters")`. Le texte anglais reste celui du
journal, `errors.Is` reconnaît la sentinelle comme avant.

| Qui | Ce qu'il en fait |
| --- | --- |
| Le domaine (`directory`, `probe`, `heartbeat`, `status`, `alert`, `mail`, `auth`, `settings`, `machine`, `api_token`, `manifest`, `action`) | Déclare `refusal.Invalid` (la demande est fausse) ou `refusal.Conflict` (l'état présent s'y oppose) |
| L'API (`server`) | `s.failed(w, r, err, notFound)` : `404 not_found` si l'erreur est la sentinelle `notFound` du composant (`probe.ErrNotFound`…, `nil` quand la route n'a pas de 404), la clé en 422 pour `Invalid`, en 409 pour `Conflict`, sinon `500 internal` et l'erreur au journal |
| Le fichier de l'annuaire (`manifest`) | La même clé dans le plan et le journal, lue par `refusal.KeyOf` ; il ne dépend pas du serveur |

**Les faits d'une machine se refusent une fois, dans `machine`** : `machine.ErrOffline`
(`409 machine.offline`, hors ligne), `machine.ErrUnknown` (`422 machine.unknown`,
machine inexistante), `machine.ErrNoAgent` (`409 machine.no_agent`, pas d'agent
actif). Les domaines les rendent tels quels ; l'écran qui veut une nuance
l'ajoute à côté. Quand plusieurs refus se cumulent, l'ordre est : agent actif,
droit, ancre de confiance, en ligne. Une file de commandes pleine
(`machine.ErrBusy`) n'est pas « hors ligne ». Les anciennes sentinelles
`action.ErrMachineOffline`, `backup.ErrMachineOffline` et
`restic.ErrMachineOffline` restent un lot comme alias de `machine.ErrOffline`.
`TestOneDefinition_MachineFacts` refuse une clé `*.machine_offline`,
`*.machine_unknown`, `*.machine_invalid` ou `*.no_agent` hors de `machine`.

**Un texte venu d'ailleurs se juge une fois, dans `internal/kit/untrusted`** :
`HasControl` refuse l'UTF-8 invalide, tout caractère de contrôle et tout
caractère de sens d'écriture (marques et isolats bidi, dont U+202E) ; `Bound`
coupe à un nombre d'octets sans couper un caractère ; `Strip` rend le texte
avec U+FFFD à la place de ce que `HasControl` refuse. Le refus est entier, le
texte n'est pas réparé. Un rapport de machine dont un modèle de disque porte
de l'UTF-8 invalide est donc refusé en bloc.
`TestOneDefinition_UntrustedText` refuse un `unicode.IsControl` hors
`untrusted`, sauf les quatre fonctions de `controlCheckExceptions` (elles
nettoient ou rognent, elles ne refusent pas).

Aucun handler ne choisit la clé d'un refus de domaine par `errors.Is`. Deux
cas gardent `s.apiRefuse` :

| Cas | Refus |
| --- | --- |
| Le handler juge lui-même (paramètre, en-tête, limite du serveur) | `manifest.request_invalid` (corps illisible, `limit` du journal), `auth.mode_invalid`, `auth.forward_secret_required`, `auth.forward_header_missing`, `auth.state_changed` (le middleware), `service.logs_busy` (les places de suivi), `400 error.unknown_language`, `settings.mail_to_invalid` (l'adresse d'essai) |
| Un refus de domaine dont le statut n'est ni 422 ni 409 | Les 404 avec clé (`directory.unit_not_found`, `directory.container_not_found`, `directory.ignore_not_found`), les 503, 429, 504 et 502 des journaux, `503 container.machine_busy` (file de commandes pleine, journaux comme vérification des images) |

Les refus d'application du fichier (`manifest.plan_changed`,
`manifest.not_applicable`) gardent leur réponse : la clé et le statut viennent
du refus, le handler y joint le plan d'aujourd'hui. La suppression refusée
avec son plan (`409` et `plan`, « Comment une suppression se décide ») aussi. Le ping d'une tâche répond du texte court à un
cron, sans catalogue : `heartbeat.ErrExitCodeInvalid` reste une erreur nue.
Un test relève chaque `refusal.Invalid` et `refusal.Conflict` du code et
exige leur clé, littérale et unique, dans chaque catalogue.

## Comment un agent se met à jour

L'opérateur importe une version signée sur la machine Kagu, puis la fiche
d'une machine propose « Mettre à jour l'agent » quand la version de son agent
n'est pas celle du serveur. L'agent ne croit pas le serveur sur parole : il
revérifie la signature avec **ses** clés embarquées avant de toucher à son
binaire. Une version signée par la clé de secours, une fois installée, lui fait
retirer la courante (`<état>/release-keys-retired`, `0600`) : ce qu'elle signe
ensuite est refusé `signature_invalid`, même par un binaire d'avant revenu par
retour arrière.

**L'alerte de la clé retirée** (HC-945, ARB-13 Q5). `serve` relit la note
`release-keys-retired` au démarrage puis chaque minute (`alert.ReleaseKeyWatch`,
`release.RetiredKeys`) : une clé de plus ouvre l'alerte `release_key_retired`,
quel que soit le chemin de l'import (`serve`, ou `kagu release import` à la
main, que le serveur ne voit pas passer). Elle se lit dans « À traiter » de
l'accueil et dans Paramètres › À propos (`AlertRow`, aucun écran de plus), avec
la clé et le jour. **Ce que ça coûte** : la note ne dit pas quand la clé a été
retirée, le jour affiché est celui où `serve` l'a vue (la minute qui suit
l'import, ou le démarrage de `serve` si la note existait avant lui) ; une note
effacée à la main n'efface pas l'alerte déjà ouverte.

**Le serveur aussi** (R-B2-10, ARB-8). `serve` qui importe une version de
secours (`release import`, `releases/import`, ou `upgrade` qui la lui fait
importer) note la courante dans `state_dir/release-keys-retired` (`0600`, au
compte du service) **avant** de ranger la version ; sans la note, il refuse
l'import. La bibliothèque relit la note à chaque vérification, sans
redémarrage : une version de l'ancienne courante déjà importée cesse d'être
signée, la fiche et le bandeau ne la proposent plus, `release import` la
refuse. `upgrade` lit la même note dans le `state_dir` de l'installation avant
`--from`, la bibliothèque ou le téléchargement : « ✗ Version trouvée », la
signature n'est faite par aucune clé que ce binaire croit encore. `release
verify` lit aussi la note, dans le `state_dir` de son `-config` (ARB-13) ;
sans `config.toml` au chemin par défaut, un poste sans serveur, il croit les
clés du binaire ; un `-config` nommé qui n'existe pas est refusé ; une
configuration ou un `state_dir` qui ne se lit pas (hors root) : refus, rien
n'est cru. Root n'écrit jamais la note (R-B2-2) : c'est `serve` qui la pose
en important. Une seule définition pour l'agent, `serve`, `upgrade` et `release verify` :
`release.Keys.WithoutRetired` et `release.NoteRetirement` ; la garde
`TestOneDefinition_ReleaseKeysAreOnlyTrustedThroughWithoutRetired` refuse une
vérification avec les clés embarquées sans elle. Note illisible : aucune version n'est crue
(`release.retired_keys_unreadable`). Coût : une note perdue ou effacée à la
main fait recroire l'ancienne courante au serveur, jusqu'au prochain import de
la version de secours ; l'agent garde la sienne.

**Le plancher de sécurité** (R-B2-11, W-M7). Une version signée peut porter un
plancher (`floor:vX.Y.Z` dans son commentaire de confiance) : la version sous
laquelle un agent ne redescend plus, parce qu'elle corrige une faille.
L'agent le note à l'installation (`<état>/release-floor`, `0600`, le plus haut
gardé), refuse ensuite `agent.update` et `agent.rollback` vers une version
sous lui (`below_floor`), et efface le binaire `previous` sous lui une fois la
nouvelle version confirmée. Le plancher ne vient que de la version signée,
jamais de l'ordre : le serveur, peut-être pris, ne le règle pas.

**Une remède vaut plancher** (R-B2-10, R-B2-11, ARB-9). La version dont
l'installation retire une clé note sa propre version comme plancher, qu'elle
porte `floor:` ou non : `agent.rollback` vers la version d'avant, signée par la
clé retirée, est refusé `below_floor`, et son binaire est effacé à la
confirmation. Le retour automatique d'une montée non confirmée reste permis.
Une seconde version de secours, la courante déjà notée, ne retire rien et ne
relève pas le plancher. Une seule définition : `release.NoteRetirement` dit
s'il vient de retirer une clé, `release.Release.FloorOnceInstalled` en tire le
plancher. Coût : si la note du plancher échoue juste après celle de la clé,
l'installation est refusée (`path_unwritable`), mais la clé reste retirée ; la
remède rejouée ne relève plus le plancher.

**Jamais de mise à jour sans retour arrière automatique** (décision 21,
`23-direction.md`). Après la bascule, l'agent a trois minutes pour rejoindre le
serveur et être acquitté ; sinon la machine revient **seule** à la version
précédente, même si le nouveau binaire ne s'exécute pas. Le serveur refuse
`agent.update` pour un agent qui ne rapporte pas ce filet.

| Acteur | Ce qu'il fait |
| --- | --- |
| L'opérateur | `kagu release import <dossier>`, ou root par la route `releases/import` du canal local, que `serve` vérifie lui-même (« Préparer une montée de serve ») (le dossier d'une version publiée : `SHA256SUMS`, `SHA256SUMS.minisig`, les binaires), puis le bouton de la fiche. **Il garde la clé de signature des versions** : importer ou signer une version n'est pas un verbe et ne le deviendra pas |
| `release.Library` | Range la version sous `<état>/releases/<version>/` (binaires, signature, sommes) ; **revérifie à chaque envoi** la signature, la version du dossier et la somme du binaire |
| `action.Service` | `OfferUpdate` juge l'offre, `UpdateAgent` prépare le colis et signe l'ordre, `RollbackAgent` signe le retour arrière, `ConfirmAgentUpdate` ferme le run au retour de l'agent, `UpdatePlan` lit le plan, `Record` écrit l'audit et l'alerte d'un retour en arrière |
| L'agent (`internal/edge/agent/update.go`, `outcome.go`) | Télécharge, vérifie, s'éprouve, **écrit le marqueur et le lien `previous`**, bascule son lien, s'arrête avec le code 3 ; au retour, **confirme** quand le serveur l'a acquitté, et rapporte ce que le lanceur a fait en son absence |
| Le lanceur stable (`kagu guard`, `internal/kit/rollback`) | Une copie du binaire que **root** pose hors de `bin/` ; l'unité systemd le lance, **sous le compte de l'agent**, et lui lance `bin/current`. Il tient l'échéance et rebascule sur `previous` si rien n'a confirmé |
| systemd | Relance le lanceur (`Restart=on-failure` : le code 3 en est un, pas le 2) |

| # | Décision | Contrepartie |
| --- | --- | --- |
| 1 | **La version visée est celle du serveur** : il n'envoie que sa propre version, jamais une autre. La fiche ne propose rien quand l'agent est à la même version (`same_version`) ou plus récent (`newer_agent`) ; une version d'agent illisible compte comme plus ancienne | Pas de version choisie par l'interface ; revenir à la précédente se fait par `agent.rollback` (plus bas) |
| 2 | **Une bibliothèque**, `<état>/releases/<version>/` : `release import` vérifie le dossier entier (signature avec la clé embarquée, chaque binaire listé présent et de la somme signée, 256 Mio au plus), puis écrit les binaires, la signature, et **les sommes en dernier** : une coupure laisse une version absente, que l'import suivant complète. La même version importée avec d'autres sommes est refusée (`ErrVersionConflict`) | Une version se publie une fois ; importer deux fois le même dossier ne change rien |
| 3 | **Double vérification.** Le serveur rouvre la version à chaque envoi (`Library.Artifact`) et compare la somme du fichier emprunté à celle qu'il vient de vérifier. L'agent vérifie ensuite lui-même : clés embarquées, moins celles qu'il a retirées (`release_key_missing` s'il n'en reste aucune), signature par l'une d'elles (`signature_invalid`), version signée = version demandée (`version_mismatch`), pas sous le plancher noté (`below_floor`), une version plus récente que la sienne, jamais la même ni une plus ancienne, et jamais par-dessus le binaire que `current` lance (`downgrade`), binaire listé dans les sommes signées et de la taille et de la somme que l'ordre a signées (`digest_mismatch`) | Un serveur compromis ne fait pas installer ce que la clé de version n'a pas signé |
| 4 | **Le colis est celui des sauvegardes** : trois fichiers (binaire de l'architecture de la machine, `SHA256SUMS`, `SHA256SUMS.minisig`), empruntés à la bibliothèque (`ParcelWriter.Borrow`, ni copiés ni effacés), téléchargés sous le jeton de session | Un ordre qui ne part pas rend le colis (`Discard`) |
| 5 | **Disposition de l'agent** : `<état>/bin/kagu-<version>`, le lien `<état>/bin/current` que le lanceur exécute, le lien `<état>/bin/previous`. Le nouveau binaire arrive en `.incoming-<version>`, prend ses droits d'exécution, **s'éprouve** (`<binaire> version` sous un environnement remplacé, 10 s, la sortie doit nommer la version) ; le lien `previous` et le marqueur sont écrits ; seulement ensuite `current.new` est créé puis **renommé** sur `current` (atomique, dossier synchronisé). La version courante et la précédente restent, **intactes** ; les plus anciennes sont retirées | Un binaire qui ne s'éprouve pas est retiré, le lien ne bouge pas (`self_check_failed`). Une version d'avant illisible (`current` ne vise pas `kagu-vX.Y.Z`) refuse la mise à jour (`no_previous`) |
| 6 | **Un agent qui ne vit pas dans `bin/`**, ou qui ne tourne pas sous le lanceur, refuse avant de lire l'ordre (`not_self_updatable`, `guard_missing`) : son exécutable, liens suivis, doit être directement dans `<état>/bin/`. **La machine Kagu n'est pas une exception** : son état, `/var/lib/kagu-agent`, est hors du dossier du serveur, son agent lance `bin/current` et se met à jour depuis sa fiche. Seule différence : pas de lien `/usr/local/bin/kagu` vers `bin/current` sur elle, car `/usr/local/bin/kagu` y est le binaire du serveur, que rien ne met à jour seul | Une étape manuelle par machine, une seule : la migration (installation.md, « Migrer l'agent vers le retour arrière automatique ») |
| 7 | **L'agent s'arrête avec le code 3** une fois le lien basculé, sans rapporter de résultat : le run reste « accepté ». systemd relance le lanceur, qui relance `bin/current` ; l'agent annonce sa version à l'ouverture du flux (`Kagu-Agent-Version`) | Entre l'arrêt et le retour, la fiche montre l'ordre en cours |
| 8 | **Le succès se constate au retour** : `CompleteAgentUpdates` ferme les runs `agent.update` envoyés ou acceptés **de cet agent** dont la version visée est celle qu'il annonce, ligne de sortie `reconnected as <version>`. Une autre version annoncée ne ferme rien ; un agent qui ne revient pas laisse l'ordre expirer (`MaxRunDuration`, une heure) | Pas de « fait » sans l'avoir entendu |
| 9 | **Le marqueur** `<état>/update.json` (`0600`, écrit en une fois : temporaire, `fsync`, `rename`) est écrit **avant** la bascule : l'état (`pending`, `confirmed`, `rolled_back`, `failed`), le genre (`update` ou `rollback`), l'ordre (`run_id`), la version visée, la précédente, l'instant et l'**échéance** (`GracePeriod` = 3 minutes, constante de `internal/kit/rollback`, ni dans l'ordre ni réglable par le serveur). Un marqueur illisible, d'un autre état, ou dont une version n'est pas `vX.Y.Z` est écarté bruyamment : le lanceur et l'agent démarrent sans lui | Trois minutes laissent un redémarrage (10 s), une reconnexion et une machine lente ; une machine éteinte plus de trois minutes juste après la bascule revient en arrière à son démarrage, à tort mais sans danger |
| 10 | **La confirmation réutilise le signal de la décision 8** : l'agent est confirmé quand le flux est ouvert **et** que le serveur a noté sa version (l'événement `session` arrive après `ConfirmAgentUpdate`) et que cette version est la visée. L'agent retire alors le marqueur. Un retour arrière manuel passe par `confirmed` (le serveur n'a pas de version à attendre) puis l'agent rapporte `succeeded` | Un agent coupé du serveur ne se confirme pas, c'est voulu : il revient à la version qui, elle, tenait |
| 11 | **Le retour automatique** (le cœur). À chaque lancement, le lanceur juge le marqueur *avant* de lancer `bin/current` : échéance passée → il rebascule `current` sur `previous` (le binaire de la version d'avant, présent et exécutable, sinon `failed`), écrit `rolled_back` avec la cause (`timeout` : rien n'a confirmé ; `crash` : le binaire s'est arrêté ou n'a pas pu démarrer avant l'échéance), puis lance la version d'avant. Pendant que le binaire tourne, il tient l'échéance : si le marqueur est encore `pending` à l'échéance, il arrête le binaire (SIGTERM, puis SIGKILL après 10 s), rebascule et sort avec le code 3. Un binaire **mort-né** (qui ne s'exécute pas) est un plantage de plus : le lanceur, lui, n'est pas ce binaire | Le lanceur est **un second processus** par agent (quelques Mio) et une copie figée du binaire : un correctif du lanceur demande de la reposer à la main (`GuardVersion`) |
| 12 | **Une seule remise en état par mise à jour** : si la version d'avant s'arrête de façon anormale dans la minute qui suit (`SettleAfter`), le marqueur passe à `failed` (cause `previous_crash`), le lanceur sort avec le code **2** (systemd ne relance pas) et la machine le dit haut et fort : journal local au niveau d'erreur, signal au serveur dès qu'un agent revient (`rollback_failed`, alerte danger). Jamais de boucle. Un retour arrière **manuel** non confirmé passe de même à `failed` (`unconfirmed`) sans rebasculer | Une machine dont les deux versions sont cassées reste sans agent jusqu'à une main humaine ; c'est la seule issue honnête |
| 13 | **Le rapport au retour** : l'ancienne version, revenue, pousse dans sa section `actions` le résultat de l'ordre de la mise à jour : `failed`, raison `rolled_back_timeout`, `rolled_back_crash` ou `rollback_failed`, trois lignes de sortie (`target`, `previous`, `running`). Le marqueur n'est retiré que **quand le signal qui le porte a été écrit** par le serveur. Le run se ferme en **échec** (jamais en succès) ; `Record` écrit l'événement d'audit `action.rolled_back` (acteur : l'agent de la machine) et lève l'alerte `agent_rolled_back` (attention, danger si `rollback_failed`), refermée par la mise à jour confirmée suivante | Un rapport arrivé après l'expiration du run (une heure) n'est plus appliqué |
| 14 | **La capacité** est la version du retour arrière que l'agent rapporte (`Kagu-Agent-Rollback: 1`, colonne `agents.rollback_version`). Il ne la dit **que** s'il tourne sous le lanceur (variable `KAGU_AGENT_GUARD` posée par le lanceur) : un agent d'avant, ou pas migré, ne la dit pas. **Le serveur refuse `agent.update` et `agent.rollback` pour un agent à 0** (`409 action.rollback_unavailable`) ; aucune option ne l'impose, et l'agent refuse de lui-même sans lanceur (`guard_missing`) | Les agents installés doivent migrer une fois à la main ; l'offre le dit (`rollback_unavailable`) et l'interface donne les lignes à coller |
| 15 | **Une seule mise à jour d'agent en vol, tous agents confondus** : `agent.update` et `agent.rollback` sont refusés (`409 action.update_in_progress`) tant qu'un run de l'un ou de l'autre n'est ni confirmé, ni en échec, ni échu (`UpdateInFlightWindow` = 30 minutes : téléchargement, délai de confirmation, marge). Vaut pour l'opérateur comme pour un jeton ; le « rien en vol puis écrire le run » se fait sous un verrou | Un run qui ne finit jamais bloque les autres jusqu'à son échéance |
| 16 | **Le plan** : `GET /api/agent-updates` (ouverte aux jetons en lecture) liste les machines (version de l'agent, version visée, `up_to_date`, `behind`, `missing_kinds`, `rollback_capable`, `online`, `update_last`, raison de blocage, `order`), la mise à jour en vol (`in_progress`), et la plus récente des versions importées au-dessus du serveur avec sa ligne (`imported_ahead`, `upgrade_line` ; vides sinon). L'ordre recommandé met d'abord les machines ordinaires, puis celles marquées `update_last`, chaque groupe par nom ; une machine à jour ou bloquée n'a pas de rang. **Le serveur ne met jamais plusieurs agents à jour d'un coup** : l'enchaînement est fait par l'opérateur ou par un agent IA, une machine à la fois, en s'arrêtant au premier échec | L'ordre est un conseil, pas une file : rien ne part sans un geste |
| 16 bis | **Où en est l'agent** (R-B2-9, `action.StandingOf`, rendu par le plan et par la fiche, `agent.behind`, `agent.missing_kinds`) : `up_to_date` (version du serveur ou plus récente) et `behind` (plus ancienne, ou illisible) se jugent sur la version seule, quelle que soit la raison qui retient l'offre : un agent plus ancien hors ligne reste en retard. Ce qui lui manque : les genres du registre qu'`envelopeFor` refuserait d'après ses genres annoncés (`agents.order_kinds`) et son dernier protocole ; un agent du protocole 2 manque tout sauf `agent.update`. Sans bibliothèque des versions, ni `up_to_date` ni `behind`. La colonne « Agent » de Machines dit la version, « À mettre à jour », « Ne sait pas : … » (deux genres nommés, les autres comptés, tous dans l'infobulle) ; en tête, le nombre d'agents en retard (R-B2-13). L'écran ne compare aucune version | La comparaison des versions vit au serveur seul : le front ne sait plus dire « en retard » sans lui |
| 16 ter | **Le bandeau de version importée** : `Library.Versions` lit `<état>/releases/`, ne garde que les dossiers nommés par une version dont les sommes passent la signature, du plus ancien au plus récent ; `action.ImportedAhead` rend la plus récente si elle dépasse la version du serveur. Machines affiche « v1.1.0 est importée. Sur la machine Kagu, lancez en root : `sudo kagu upgrade` » (`release.UpgradeLine`). Rien quand la version importée est celle qui tourne | Chaque lecture du plan revérifie la signature de chaque version importée (quelques Kio par version). La commande `upgrade` arrive avec T04-13 : d'ici là, la ligne nomme une commande absente |
| 17 | **`update_last`** : un drapeau par machine (colonne `machines.update_last`, migration `018`), réglé par l'opérateur seul (`PUT /api/machines/{id}/update-last`, jamais un verbe) depuis la fiche : « À mettre à jour en dernier : cette machine porte le chemin des ordres (proxy, VPN…) ». Journalisé (`machine.update_last`) | Le serveur ne devine pas quelle machine porte le chemin des ordres |
| 18 | **L'audit nomme l'acteur et les versions** : `action.order` porte `from` (version de l'agent) et `to` (version visée) pour `agent.update`, `from` pour `agent.rollback` ; l'acteur est l'opérateur, ou le jeton avec « pour qui » (`on_behalf_of`). `action.rolled_back` porte `reason`, `target` et `version` (celle qui tourne) | `to` d'un retour arrière manuel n'est pas connu du serveur : il est dans la sortie du run |
| 18 bis | **Le plancher** (R-B2-11) : lu par `release.VerifySums` dans le commentaire de confiance (`Release.Floor`, zéro sans champ ; au-dessus de sa version, refus `ErrMalformed`), jamais dans `SHA256SUMS` (QA-17 : `ParseSums` et `sha256sum --strict` refuseraient la ligne). L'agent le note dans `release-floor` dès l'installation, avant la bascule, et ne l'abaisse jamais ; illisible, tout retour et toute mise à jour sont refusés `below_floor`. `agent.rollback` vers `previous` sous lui : refusé avant toute écriture. À la confirmation d'une mise à jour, `previous` sous lui est effacé de `bin/` ; le lien reste, et le retour est refusé `below_floor`, pas `no_previous`. Une version signée sans plancher se lit comme avant | Jusqu'à la confirmation, le lanceur peut encore revenir à la version d'avant, même sous le plancher : sans quoi une version cassée laisserait la machine sans agent. Un serveur pris qui n'acquitte pas la nouvelle version la fait donc revenir ; il pouvait aussi ne jamais la proposer |

**Pourquoi un lanceur stable, et ce que ça coûte.** Un agent cassé ne peut pas
se réparer lui-même : il faut que ce qui rebascule ne soit pas le binaire mis à
jour. Trois pistes ont été pesées.

| Piste | Pourquoi pas |
| --- | --- |
| Unité de remise en état déclenchée par `OnFailure=` / `StartLimit*` | Ne voit pas un agent qui tourne sans jamais rejoindre le serveur (pour systemd, il va bien) ; la remise en état doit redémarrer l'unité, ce qu'un compte sans privilège ne fait pas ; trois unités à poser et à tenir cohérentes |
| Minuterie systemd qui lance la remise en état | Même limite de privilège (redémarrer l'agent), et un processus à chaque minute pour rien |
| **Un lanceur stable** *(retenu)* | Une seule ligne d'unité change (`ExecStart=`). Il est le *parent* de l'agent : il l'arrête quand il ne confirme pas, sans privilège ; il voit un binaire mort-né ; il est testable avec des faux (pas de vrai systemd) |

Le lanceur tourne sous le **compte de l'agent** : aucun root permanent, pas de
`sudo`, pas de règle en plus. Il ne lance **aucun shell** : un chemin
(`bin/current`) et les arguments de la ligne de l'unité, l'environnement hérité
plus `KAGU_AGENT_GUARD=1`. Il ne lit **rien venu du réseau** : seulement le
marqueur, que le compte de l'agent écrit. Contrepartie : un agent compromis,
qui tourne sous ce compte, peut écrire un marqueur ou rebasculer `current` ;
il peut déjà remplacer `bin/current`, le lanceur n'ajoute pas ce pouvoir. Ce
que le lanceur ajoute, c'est qu'une copie à root, que l'agent ne peut pas
modifier, reste lancée à la place de ce qu'il a pu casser.

**L'ordre `agent.rollback`** (son échec : décision 12) :
signé, sans paramètre (liste fermée `agentwire.OrderKinds`), même droit que
`agent.update` (`Spec.Right`, pas de droit nouveau), mêmes refus d'agent
(`not_self_updatable`, `guard_missing`). L'agent lit `previous` ; il refuse
sans rien toucher s'il n'y en a pas (`no_previous`) ou s'il est la version qui
tourne (`previous_identical`) ; il **éprouve** la version d'avant comme une
neuve (`self_check_failed`), écrit le marqueur (genre `rollback`, cible = la
version d'avant, `previous` = celle qu'on quitte), rebascule et redémarre. Il
est confirmé ou annulé comme une mise à jour, mais **ne déclenche pas de
seconde remise en état** : si la version d'avant ne revient pas, le marqueur
passe à `failed` (`unconfirmed`) et l'agent le dit.

**Les verbes pour jetons.** `agent.update` (`POST
/api/machines/{id}/actions/update-agent`) et `agent.rollback` (`POST
/api/machines/{id}/actions/rollback-agent`) sont inverses l'un de l'autre,
`Params: id`, pas de corps. Leurs phrases disent qu'ils ne signent ni
n'importent jamais une version. Un jeton qui porte `agent.update` met à jour
un agent, **une machine à la fois** ; il ne peut pas importer ni signer une
version (aucune route de l'API ne le fait, un test le garde).

**Les raisons de la fiche** (`GET /api/machines/{id}/agent-update`, jugées dans
cet ordre, la première qui tient est rendue) : `no_releases` (le serveur n'a
pas de clé de version embarquée, ou une version illisible), `no_agent`,
`offline`, `right_missing` (l'agent a rapporté ses droits sans `agent.update`),
`arch_unknown`, `same_version`, `newer_agent`, **`rollback_unavailable`**
(l'agent ne rapporte pas de retour arrière : à migrer), `no_release` (rien
d'importé pour cette version et cette architecture), `release_invalid`
(importée mais qui ne se revérifie plus : l'import est à refaire). Sauf
`same_version`, chaque raison a sa phrase (`machine.agent_update_reason_*`).
Une offre **disponible** peut porter `right_unavailable` : l'agent a dit que
son compte ne peut pas exercer `agent.update`, l'offre reste faite et c'est
l'agent qui refusera. L'envoi, `POST /api/machines/{id}/actions/update-agent`,
refuse avec les mêmes motifs : `404` machine inconnue, `409 machine.no_agent`,
`409 action.machine_offline`, `409 action.right_missing`, `409
action.rollback_unavailable`, `409 action.update_in_progress`, sinon `409
action.update_unavailable`. `POST …/actions/rollback-agent` refuse de même
(sans la version importée).

**La fiche d'une machine** montre où en est la dernière mise à jour, lue dans
ses derniers ordres : *en attente de confirmation*, *confirmée*, *revenue en
arrière toute seule* (avec la version refusée et la cause), *retour arrière en
échec* ; le bouton « Revenir à la version précédente » (confirmation en
ligne) ; le drapeau « à mettre à jour en dernier » ; et, quand l'agent n'est
pas migré, les lignes de migration que produit `GET /api/agent-migration`
(opérateur seul : elles posent des fichiers à root). La vue d'ensemble pose une
pastille « Agent revenu en arrière » sur la carte d'une machine dont l'alerte
`agent_rolled_back` est ouverte.

**Ce qui n'est pas journalisé.** `release import` n'ouvre pas la base : il ne
laisse pas d'événement d'audit ; la route `releases/import` non plus. L'ordre, lui, écrit `action.order` comme tous
les autres, et un refus de l'agent `action.refused`.

## Comment une version est publiée et vérifiée

Une version se publie par un **tag `vX.Y.Z` poussé sur un commit de `main`**
(workflow `release.yml`, procédure dans `12-methode.md`) et ne se réécrit
jamais. Rien ne se publie ici tant que Lucas n'a pas décidé d'une version et
posé la clé de signature.

| Acteur | Ce qu'il fait |
| --- | --- |
| GitHub Actions, job `build` (`release.yml`) | Contrôle le tag, teste, construit deux fois (npm compris). **Aucun secret, aucun droit d'écriture** ; dépose les binaires dans l'artefact `dist-release` et le paquet du front (`web/dist` en archive, empreinte notée) dans `front` (un jour) |
| GitHub Actions, job `rebuild` | Sans Node, sans npm, sans cache : recompile depuis le tag (`make release-binaries`) avec le paquet du front, et exige les mêmes octets que `build` ; transmet l'empreinte de `SHA256SUMS` |
| GitHub Actions, job `sign` | Sous l'environnement protégé `release` (relecteur, tags `v*`), seul à lire `RELEASE_SIGNING_KEY`. Aucun droit, pas de dépôt récupéré, rien d'installé : contrôle les fichiers reçus, puis le binaire amd64 (celui que `rebuild` a refait) signe `SHA256SUMS` |
| GitHub Actions, job `publish` | Sans la clé : vérifie la signature avec les clés embarquées, atteste, publie |
| La clé de secours | Paire `minisign -G` tirée hors ligne ; la clé privée est dans le coffre de Lucas, **jamais dans GitHub**. Elle signe, hors ligne, la version qui retire la courante (`12-methode.md`) |
| `internal/kit/release` | Lit et écrit les signatures minisign, lit les sommes, vérifie un fichier. Ne télécharge rien, ne connaît ni le serveur ni l'agent |
| L'opérateur | `release verify <fichier>`, ou `minisign` et `gh attestation verify` sans faire confiance au binaire |

| # | Décision | Contrepartie |
| --- | --- | --- |
| 1 | Format **minisign**, écrit en Go (`crypto/ed25519` et `blake2b` de `golang.org/x/crypto`, aucune dépendance de plus) ; seul l'algorithme pré-haché `ED` est accepté, l'ancien `Ed` est refusé | Environ 200 lignes de format à maintenir ; n'importe qui vérifie avec l'outil `minisign` officiel |
| 2 | Clé **privée** courante au format de Kagu (identifiant de 8 octets suivi de la graine, en base64, non chiffrée) ; signature et clé **publique** au format minisign exact. La clé de secours, elle, est un fichier de `minisign -G`, chiffré par mot de passe | La courante vit dans un secret de l'environnement `release` et dans le coffre de Lucas ; la secours se signe avec l'outil `minisign`, pas avec `release sign` |
| 3 | **`rebuild` refait les binaires sans npm** et les compare octet par octet à ceux de `build` ; `sign` n'exécute que le binaire amd64 ainsi prouvé, sans récupérer le dépôt ni rien installer. La clé passe par une variable d'environnement posée sur cette seule étape, jamais par `argv` | Un job et quelques minutes de plus. Un script npm piégé dans `build` qui modifie une source Go ou l'outil de compilation donne d'autres octets que `rebuild`, qui compile **sans le cache Go** (celui de `build` sort d'un runner où npm a tourné, et `go` ne revérifie ni `GOCACHE` ni `GOMODCACHE`). Le paquet du front, lui, vient de `build` : `rebuild` n'en prouve que le transfert (empreinte), et il est embarqué tel quel |
| 4 | Le **commentaire de confiance** (signé) porte la version : `timestamp:<unix>\tfile:SHA256SUMS\tversion:vX.Y.Z`, et le plancher de sécurité s'il y en a un (`\tfloor:vX.Y.Z`, `release sign -floor`, R-B2-11 ; `release.TrustedComment` l'écrit). Le serveur et l'agent lisent la version et le plancher là, jamais dans un nom de fichier ni dans `SHA256SUMS` | Une version ne se lit que dans un fichier signé. `release.yml` ne passe pas encore `-floor` (geste de Lucas, #903) : d'ici là, aucune version publiée par la CI ne porte de plancher |
| 5 | **Deux clés publiques embarquées** (`release.TrustedPublicKeys` : `CurrentPublicKey`, posée le 23/10/2026, et `BackupPublicKey`, la secours, posée le 20/11/2026) ; la signature dit laquelle par son identifiant. Une version signée par la secours retire la courante sur chaque agent qui l'installe et sur le serveur qui l'importe (« Comment un agent se met à jour »). `make release` (tag `release`) ne compile pas sans secours ; un binaire sans clé courante (la `v0.0.1`) : `release verify` refuse (code 2) | Rien ne se publie sans les deux clés ; une rotation passe par une version signée hors ligne, et les binaires suivants embarquent une nouvelle secours |
| 6 | **Immuable** : `build` puis `sign` (le second contrôle est celui qui compte pour la course) échouent si la release du tag existe, plus aucun `gh release delete`. Réglages du dépôt à poser par Lucas : ruleset de tags `v*`, « Releases immuables », environnement `release` | Ces réglages ne s'automatisent pas ici |
| 7 | Le tag doit être **sur `main`** (`git merge-base --is-ancestor`) ; plus de `workflow_dispatch` | Une version attend que `dev` ait rejoint `main` |
| 8 | **Reproductible** : le job reconstruit, sans le cache de compilation de Go, et exige les mêmes sommes (`-trimpath`, `CGO_ENABLED=0`, version et commit par `ldflags`, front reconstruit depuis le verrou) | Un build qui dépend de l'horloge ou du chemin fait échouer la publication |
| 9 | **Attestation de provenance** GitHub sur les sommes (`gh attestation verify <binaire> -R ldesfontaine/kagu`) | Une action de plus à suivre (épinglée par SHA, comme les autres) |
| 10 | `release verify <fichier>` cherche `SHA256SUMS` et `SHA256SUMS.minisig` à côté du fichier, vérifie la signature avec la clé embarquée, puis la somme du fichier sous son **nom de base** | Un fichier renommé n'est pas retrouvé : le refus le dit |
| 11 | La `v0.0.1` existante reste telle quelle, non signée | La vérification par signature commence à la première version taguée |
| 12 | `web/.npmrc` pose `ignore-scripts=true` : npm n'exécute aucun script d'installation, au build comme sur le poste | Un futur paquet qui en exige un fait échouer le build ; on l'autorise nommément (`npm rebuild <paquet>`) |

**Ce que le contrôle de `sign` prouve, et ce qu'il ne prouve pas.** Avant de
signer, `sign` exige que `sha256sum --strict -c SHA256SUMS` passe, que le
dossier reçu contienne exactement `SHA256SUMS` et les deux binaires, et que
`SHA256SUMS` ne liste qu'eux. Cela prouve le
**transfert** : ce que `sign` signe est ce que `build` a listé et ce que
`rebuild` a refait sans npm (empreinte de `SHA256SUMS`), rien en plus, rien
d'abîmé. Un script npm qui aurait faussé le Go de `build` est attrapé par
`rebuild` ; un front piégé ne l'est pas : il est embarqué tel quel, et ne
s'exécute que dans le navigateur, jamais dans `sign`. Le reste est couvert en
partie : la reproductibilité attrape un build qui varie ;
l'attestation dit que le binaire sort de ce workflow et de ce tag, pas qu'il
est sain. Ni l'un ni l'autre ne remplace le relecteur de l'environnement
`release`, qui approuve chaque exécution de `sign` avant que la clé serve.

**Ce que vérifie `release verify`**, dans l'ordre, et refuse au premier écart
(code 2, rien n'est affiché sur la sortie standard) :

1. le binaire embarque une clé de version (sinon : il ne peut rien vérifier) ;
2. la signature de `SHA256SUMS` : quatre lignes, algorithme `ED`, identifiant
   de l'une des clés embarquées (courante ou secours), signature du condensé BLAKE2b-512, puis signature du
   commentaire de confiance (modifier la version dans le commentaire casse la
   signature) ;
3. le commentaire de confiance nomme `SHA256SUMS` et une version `vX.Y.Z` ;
   un plancher, s'il y en a un, s'écrit `vX.Y.Z` et ne dépasse pas la version ;
4. `SHA256SUMS` est bien formé (somme en 64 hexadécimaux minuscules, un nom de
   fichier seul, chaque nom une fois) ;
5. le nom du fichier y figure et sa somme SHA-256 est celle qui est signée.

En cas de succès : `ok <version> <nom> sha256:<somme>`. Cette sortie est
stable. `agent.update` réutilise `release.VerifySums` (et
`Version.Compare` pour refuser une version plus ancienne), pas la commande.
Signer et vérifier ne touchent pas la base : aucun événement d'audit, aucune
clé de catalogue (textes de commande, comme `secrets`). La clé privée ne
s'écrit que par `PrivateKey.Encode` (le fichier de `keygen`) ; passée à `fmt`
ou à un journal, elle s'affiche masquée.

## Le nom du produit

Le nom s'écrit à un seul endroit, le paquet `internal/kit/brand`, et ne change
aucun comportement : toutes les valeurs restent celles d'avant. Il porte
trois étages qui ne dérivent pas l'un de l'autre.

| Étage | Exemples | Renommer coûte |
| --- | --- | --- |
| Nom affiché (`ProductName`) | titre des pages, User-Agent (sauf vers endoflife.date, qui porte `ID`), expéditeur des e-mails | Rien d'installé : seuls les textes changent |
| Identifiant technique (`ID`) | `/etc/kagu`, `/var/lib/kagu`, `kagu.db`, nom de la machine locale, préfixe des transactions Matrix | Les chemins bougent : une installation existante doit migrer |
| Empreinte du protocole | en-têtes `Kagu-…`, préfixes de jetons (`kg_`, `kgk_`, `ocs_`…), empreinte `kagu-host:` | Casse les agents installés, les récepteurs de webhooks et les jetons émis : il faudrait d'abord une transition qui accepte les deux formes |

Le préfixe des labels que l'agent lit (`LabelPrefix`, `kagu` suivi d'un point) dérive de
`ID` et sort du bloc des valeurs réservées. Renommer le produit coûte donc un
changement dans chaque Compose qui porte déjà ces labels : les conteneurs
déjà étiquetés deviennent des orphelins jusqu'à la mise à jour de leurs
labels. Le catalogue le dit par le marqueur `{label_prefix}` (comme `{product}`),
jamais en littéral.

Le nom du binaire (`Command`) est un littéral à part : il suit le Makefile
(`-o bin/kagu`, tenu par `TestCommand_FollowsTheMakefile`), pas `ID` ni le
répertoire `cmd/kagu`. Le jeton de ping `hb_` n'est pas
une marque et reste dans `internal/domain/heartbeat`.

Les catalogues `internal/kit/lang/*.toml` n'écrivent jamais le nom : une valeur
pose `{product}`, `{command}` ou `{signature_header}`, remplacés une fois au
chargement (`expand` dans `internal/kit/lang/lang.go`). Une accolade qui reste
est un marqueur inconnu et le serveur refuse de démarrer. Le front reçoit
donc les valeurs déjà substituées par `GET /api/i18n/{code}` et
`GET /statut/api/i18n`. Les pages HTML du front disent `{{product}}` dans la
balise `<title>` et dans `<meta name="application-name">` ; le serveur le
remplace à la livraison (`expandProductName` dans `spa.go`), et l'écran
« le serveur ne répond pas », écrit avant tout catalogue, lit le nom dans
cette balise (`web/src/lib/product.ts`). Sous `vite dev` le serveur ne
remplit rien : l'onglet affiche `{{product}}` jusqu'au premier `PageHead`, et l'écran « ne répond pas » aussi.

Le produit s'appelle Kagu : les catalogues écrivent « de {product} »,
« que {product} », jamais l'élision. `TestProductNameIsNotALiteral` échoue si
le nom, l'ancien (« Kagu ») ou le nouveau, ou un préfixe de jeton
réapparaît en littéral dans le code Go ou un composant `.tsx` hors du paquet ;
`TestFiles_NameOnlyThroughPlaceholders` fait de même pour les catalogues. Le
signe (`Mark`) et le favicon sont ceux de `branding/` du dossier v2 ; le
mot-symbole s'écrit en minuscules, d'un seul poids.

## Ports

| Port | Où | Sert à |
| --- | --- | --- |
| 8080 | `127.0.0.1` de la machine Kagu, réglable par `listen` | Tout : interface et agents, derrière Traefik |
| 443 | Traefik | L'entrée publique, interface et agents sur le même nom |

`serve` refuse de démarrer si `listen` n'est pas une adresse IP de boucle
locale (`127.0.0.1`, `[::1]`), sauf si la configuration déclare un mandataire
HTTPS : `public_url` en `https://` **et** `trusted_proxies` non vide (R-CNX-5,
`config.RequireLocalListenWithoutHTTPS`). `serve` ne fait pas TLS : sans ce
mandataire, l'interface ne serait servie qu'en clair. `listen = "172.17.0.1:8080"`
derrière Traefik en conteneur démarre donc ; `0.0.0.0:8080` seul, non. Un nom
d'hôte dans `listen` n'est pas résolu : il demande le mandataire HTTPS.

À la requête, l'interface de l'opérateur (pages, fichiers du front, toute
route `/api/…` d'opérateur, `/api/auth` et la connexion comprises) n'est
servie qu'à un pair de boucle locale ou de `trusted_proxies`
(`refuseUnproxiedPeer`, la garde la plus extérieure de ces routes) ; tout autre
pair reçoit `403 auth.https_required` sans que le corps soit lu : un voisin qui
contourne le mandataire ne fait pas taper le mot de passe en clair. Un jeton
d'API (mcp-maison compris) est soumis à la même garde. Hors de cette garde :
`/agent/…` et `/ping/…` (signés ou à jeton, sans session), `/statut` (page
publique en lecture) et la socket de commande (pas un port).

La socket de commande `state_dir/control.sock` et celle des agents locaux
`/run/kagu/agent.sock` ne sont pas des ports : elles ne sortent pas de la
machine et ne passent pas par Traefik.

Un seul port derrière Traefik : les agents appellent `/agent/…`, les tâches
`/ping/…`, les visiteurs `/statut`, l'opérateur le reste, et un jeton d'API les
32 lectures de sa liste, sur le même port. mcp-maison, lui, écoute à part, sur
le port 3000 de l'hôte de `listen` : c'est son propre routeur Traefik qui le
sert aux clients des agents IA, et Kagu ne le met pas derrière le sien.

À l'arrêt (`SIGTERM`, `SIGINT`), `kagu serve` annule le contexte de
toutes les requêtes en cours : les flux en direct (`/agent/stream`,
`/api/events`, journaux, `/statut/api/events`) se ferment aussitôt,
l'agent et le navigateur se reconnectent au retour, et le processus sort en
`0`. Une connexion gardée ouverte sans requête se ferme après 2 min. Pas de
délai de lecture du corps : net/http couperait aussi les flux ; un corps
reste borné à 1 Mio et Traefik tient ses propres délais.

## Vérifié le 13 septembre 2026

Traefik v3 en Docker, certificat auto-signé, agent lancé avec `-pin` : enrôlement,
flux et signaux passent en HTTP/2 sur TLS. Le flux a tenu 201 s sans coupure,
6 signaux, au-delà du `readTimeout` de 60 s et de l'`idleTimeout` de 180 s de
Traefik, parce que c'est la réponse qui dure, pas la requête. Une mauvaise
empreinte, un auto-signé sans empreinte, `http://` vers une adresse de LAN :
refusés avant d'envoyer quoi que ce soit.

## Ce qui manque encore

| Manque | Conséquence aujourd'hui | Quand |
| --- | --- | --- |
| Première configuration sous code | Tant que le compte n'est pas créé, il faut le code que `kagu admin setup-code` tire sur la machine (8 chiffres, 30 minutes, un usage, 5 essais faux) : un port atteint par un tiers ne suffit plus, mais cinq essais faux brûlent le code. En `basic` : ni comptes multiples, ni déconnexion (le navigateur garde les identifiants jusqu'à sa fermeture), ni second facteur ; le mode `forward` les délègue au SSO devant Kagu | Comptes (`accounts`) et page de connexion : le modèle cible (`24-modele-cible.md`) |
| Le groupe `docker` équivaut à root | Le compte dédié de l'agent (`kagu-agent`, décision 2 du 22 octobre 2026) est dans le groupe `docker` quand la machine a Docker, et la socket de Docker lance un conteneur privilégié qui monte `/` : sur une machine avec Docker, le compte dédié protège des erreurs et d'une compromission maladroite (pas de réécriture directe de `/etc`, `/usr`, des comptes), pas d'un attaquant décidé. Sans Docker, c'est un compte sans privilège. Root reste possible (drop-in `root.conf`), au prix de la machine entière | Un observateur non privilégié et un exécuteur root étroit : seulement si l'usage le demande (décision 2) |
| Docker muet sur une machine en ligne | La machine signale, mais Docker ne répond plus (ou l'agent dit « Docker absent ») : ses conteneurs gardent leur dernier état, pas encore « Inconnu » | Après #136 point 1 (issue de suite : 12 min, ou tout de suite si l'agent dit « Docker absent ») |
| Des ordres qui n'existent pas encore | La liste des ordres est `agentwire.OrderKinds` (« Les acteurs »). Aucun ne retire un déploiement (supprimer le service de l'annuaire laisse conteneurs, dossier et `data/` sur la machine), et aucun ne sauvegarde le `data/` ni le `.env` d'un service (« Comment une sauvegarde se fait ») | À décider |
| Une clé du serveur se remplace machine par machine | Volée, perdue ou tournée, la neuve se pose en root sur chaque machine (`agent trust set server-key`) : aucun ordre ne la livre (« La rotation de la clé du serveur »). La clé d'un agent, elle, ne tourne que par un ré-enrôlement | À décider, si un jour il faut mieux |
| Le journal d'audit ne part que vers les canaux cochés | Aucun canal n'est coché d'office : tant qu'aucun ne reçoit le journal, qui efface la base efface la trace (la page Journal le dit). Un canal en panne plus de 24 h perd les envois de l'intervalle, sans rattrapage. Une ligne du journal qui échoue à s'écrire ne défait pas le geste, elle se lit en erreur au journal du processus | Par conception ; cocher « Recevoir le journal » sur un canal |
| Les clés SSH ne se relèvent qu'en lecture, dans deux fichiers par compte | Un `AuthorizedKeysFile` personnalisé et `/etc/ssh/authorized_keys.d/` ne sont pas lus. Sous un compte dédié, l'agent ne lit pas les clés des autres comptes (« Illisible pour le compte de l'agent ») ; il ne faut **pas** lui donner `CAP_DAC_READ_SEARCH` pour y remédier : il lirait aussi `/etc/shadow`. L'écriture (`ssh.keys`, #152 étape 2) n'existe pas : ajouter ou retirer une clé reste un geste sur la machine | L'écriture attend une décision (`23-direction.md`, §10 étape 8) |
| Les unités systemd ne se relèvent qu'au niveau du système, en nom et en état | Les unités d'un utilisateur (`systemctl --user`) ne sont pas vues ; la description, le processus, le fichier et l'environnement d'une unité ne sont jamais lus ; le **port** d'un binaire ne se déduit pas (il demanderait `/proc/<pid>/fd`, donc `ptrace`) : il se déclare. Les liens entre instances viennent avec L3 (déclarés), L4 (déduits) et L5 (environnement, sous `observe.env`) | Une décision de Lucas, si un jour le port doit se déduire (droit élevé : refusé par la décision 5 de l'étude) |
| Un jeton d'API n'écrit que par ses verbes | Aucun verbe ne marque une alerte comme lue, ne met un canal en pause ni n'ouvre un incident : mcp-maison ne peut pas le faire. La liste des verbes (« Les verbes d'un jeton en écriture ») fait seule foi | À décider |
| Les journaux de conteneur partent chez le fournisseur du modèle | Ce qu'un agent IA lit par mcp-maison, journaux de conteneur compris, quitte la machine, comme tout ce qu'il lit ; c'est le choix de l'opérateur qui crée un jeton et branche mcp-maison | Par conception |
| TLS servi par Kagu lui-même | Sans Traefik ni domaine, aucune machine ne s'ajoute (`-pin` retiré) | À part |
| Téléchargement du binaire | La commande d'installation suppose le binaire présent : il se télécharge ou se compile, et se copie à la main. Une version signée se vérifie (`release verify`), la clé de version est posée depuis le 23/10/2026 : la `v0.0.1` est non signée et n'embarque pas la clé, donc la première version signée s'installe à la main, serveur et agents (`agent.update` refuse sans clé). Des unités systemd d'exemple sont dans `docs/installation/`, non testées sous systemd | À part, avec `make release` |
| Spool côté agent | Une coupure de plus d'une heure, ou un redémarrage de l'agent, perd des mesures : un trou dans l'historique | Avec les premiers événements à rejouer |
| Pas d'historique par volume | Les graphes et la vue d'ensemble montrent la somme des volumes ; le détail par volume n'existe que pour la valeur courante | À décider |
| L'annuaire ne voit qu'une partie du réel | Le rattachement se fait par label, par le projet Compose ou par le nom du conteneur ; un label ne crée jamais rien, et la découverte qui proposerait des services toute seule n'est pas construite (`ProposeAll` n'en est que le socle). Un binaire dont la machine n'a pas relevé systemd (agent ancien, systemd illisible) reste « non observé ». L'écart n'est ni sur l'accueil ni dans une alerte ; une machine hors ligne garde son dernier inventaire. L'origine `deployed` est réservée et refusée | La découverte, plus tard |
| Alertes et historique pas encore sur l'annuaire | Une alerte reste sur le **conteneur** (une par conteneur et par type ; `service_id` la rattache au service déclaré, pour la fiche et pour le silence) : recréer un conteneur ferme l'alerte de l'ancien et en ouvre une pour le nouveau. Les transitions et les mesures restent sur le conteneur aussi, et l'historique d'un service déclaré est celui de la fiche courante. Les sondes, les membres de composants, un silence posé sur le service et la politique de mise à jour suivent le service déclaré | Annuaire 5/6 et suivantes |
| Les tâches ne se rattachent pas encore à un service | Une tâche surveillée (`heartbeats`) n'a pas de `service_id` : un composant l'affiche seule, et la fiche d'un service déclaré ne la liste pas | Annuaire 5/6 et suivantes |
| Le fichier de l'annuaire ne s'applique que par la commande | `kagu apply` écrit l'annuaire à partir d'un fichier, l'interface n'en applique pas : elle montre le journal et le plan de chaque passage. Hors du fichier : les canaux, les pages de statut, les réglages, les sauvegardes, les composants de statut. L'export n'est pas une sauvegarde : il ne contient ni historique, ni secret, ni jeton | Annuaire 4c (appliquer depuis l'interface) si l'usage le demande ; le reste à décider |
| Un apply n'est pas une transaction | Un refus au milieu laisse les premiers changements écrits (le journal le dit, la relance reprend). Deux services qui s'échangent leurs noms ne s'appliquent qu'en deux fois | Par conception : chaque objet passe par le geste de son domaine, pour que les agents et les alertes suivent |
| Pas d'historique par service | La mesure d'un service ne vit que 48 h, sans graphe ; la fiche montre la valeur courante | À décider |
| Pas de spool des services | Un redémarrage de l'agent perd les événements en attente ; l'inventaire suivant remet les fiches d'aplomb, sans les transitions manquées | Avec le spool des mesures |
| La machine Kagu ne se voit pas sans son agent | Tant que la ligne de la première configuration n'a pas été jouée (elle vaut 1 h), ou que son agent est révoqué ou retiré : ni mesures, ni conteneurs, ni sondes, ni images pour elle ; ses sondes attendent | Installer l'agent : première configuration, ou fiche › Ré-enrôler (ou Ajouter une machine, jouée sur elle) |
| Alerte sur le processeur ou la mémoire | Seul le disque alerte ; une machine saturée se voit en jauge, personne n'est prévenu | À décider |
| Seuils fixes, hors disque | 2 min, 3 redémarrages en 10 min, 30 et 7 jours : constantes du produit, sans réglage ; seuls ceux du disque se règlent sous Paramètres | À décider |
| Pas de Telegram | Un canal est un webhook, un e-mail ou un salon Matrix ; un récepteur sans URL entrante passe par un relais (ntfy, Gotify) | Plus tard |
| L'e-mail dépend d'un relais | Kagu ne signe rien (DKIM, SPF) et ne gère aucune réputation : la délivrabilité est celle du relais choisi, ses quotas aussi | Voulu |
| Une livraison échouée pendant 24 h est abandonnée | Trois essais rapprochés (tout de suite, puis 5 s et 30 s après), puis à 2 min, 10 min, 30 min, puis toutes les heures : un récepteur en panne plus de 24 h ne reçoit pas l'alerte ; la fiche de l'alerte le montre | À décider |
| La clé des secrets est à côté de la base | `secret.key` vit sous `state_dir`, lisible par le compte du service : le chiffrement protège une copie de la base seule, pas qui lit tout le dossier. `kagu secrets rotate` la change, serveur arrêté. Une clé perdue fait perdre les secrets, `kagu secrets forget` repart à neuf | À décider (la sauvegarde chiffrée par `age` emporte `secret.key` sous la phrase, elle ne déplace pas la clé) |
| Pas de « vérifier maintenant » | Un correctif se voit au prochain essai, dans les 30 s à 24 h de l'intervalle. La création, elle, sonde tout de suite | À décider, par une commande sur le flux de l'agent |
| Pas d'incident compté par jour | La barre dit qu'un jour a eu des échecs, pas combien de fois la cible est tombée ; l'historique des alertes résolues le dit sur 90 jours | À décider |
| Pas de spool des sondes | Un redémarrage de l'agent perd les essais en attente : un trou dans l'historique, et l'agrégat de ce jour le dit | Avec le spool des mesures |
| Pas de renouvellement | Kagu observe un certificat, il ne le renouvelle pas et ne sait rien d'un renouvellement qui a échoué | À décider, avec le proxy |
| Pas d'historique des certificats | Un renouvellement se reconnaît au changement d'empreinte, mais on ne sait pas quand il a eu lieu si Kagu était coupé, ni combien de fois | À décider |
| Un domaine sans sonde n'est pas surveillé | Surveiller l'échéance d'un domaine impose de créer une sonde dessus ; pour un domaine qu'on ne veut pas sonder chaque minute, il faut régler l'intervalle à 24 h | À décider |
| L'autorité interne se pose machine par machine | `ca_file` n'est pas distribuée par le serveur : chaque machine qui sonde porte la sienne | À décider |
| Pas d'incident automatique | Une sonde qui tombe change l'état du composant et ouvre une alerte ; personne n'ouvre l'incident public ni ne le résout | À décider, retouche après la 11 : ouvrir un incident public demande une règle, et une erreur se lit en public |
| Constats d'exposition non alertés | Un port de base publié se voit sur le graphe, personne n'est prévenu | À décider |
| Un échec isolé n'alerte pas | Un plan ou une sauvegarde restic qui échoue se lit sur la page Sauvegardes (état du dernier ordre, `last_error`) ; l'alerte `backup_stale` n'arrive qu'après **36 h** sans réussite, et dit « le dernier essai a échoué » | Seuil non réglable ; à décider si Lucas veut un réglage ou une alerte dès l'échec |
| Pas d'onglets machine Sauvegardes, Réglages | Onglets masqués tant qu'ils ne sont pas livrés ; leurs adresses mènent au résumé de la machine. La page Sauvegardes existe, au menu, mais pas rangée par machine. L'onglet Journaux est un raccourci vers la fiche de chaque service, pas une vue unifiée des journaux de la machine | Une par une, sur décision |
| Pas d'abonnement à la page de statut | Un visiteur revient voir ; rien ne le prévient | Avec un canal e-mail, plus tard |
| Appliquer une mise à jour : ce qui reste | Pour un service **déployé par Kagu**, le tag plus récent se prend d'un geste (« Passer à »). Restent : **aucun retour arrière** si le service ne redevient pas sain ; une **empreinte changée sous le même tag** (aucun bouton : `--pull missing` ne la tirerait pas) ; une **autre version** que celle proposée (modifier le service, puis « Redéployer ») ; un service dont une unité épingle une empreinte (à retirer à la main). Pour les services **que Kagu n'a pas déployés**, il montre la ligne `image:` à changer et fabrique la commande ; l'opérateur les applique, et Kagu ne le sait qu'au passage suivant, quand le constat ne nomme plus rien (décidé le 12 octobre 2026, issue #125) | Le retour arrière : à décider (issue à part) |
| Une image en retard se voit jusqu'à 24 h après | La cadence tient le quota du Hub ; « Vérifier maintenant » raccourcit à la demande | À décider, avec un écran de réglages |
| Pas d'assistant d'identifiants | Un registre dont les identifiants passent par `credHelpers` ou `credsStore` répond « refusé » ; seuls les `auths` en clair du `config.json` sont lus | À décider |
| Dix mille tags au plus | Un dépôt qui en publie plus est lu jusqu'à la dixième page ; un tag plus récent au-delà n'est pas vu | À décider |
| Pas de notification de mise à jour | Aucune alerte, aucun canal : la pastille, la carte et le compteur | À décider, si l'usage le demande |
| Fin de support : pas de produit choisi à la main | Une image que la source ne relie à aucun produit (Forgejo, Vaultwarden, une image maison) reste « support inconnu », même si la source suit le produit | À décider (issue #132) |
| Fin de support : systèmes absents de la table | Raspbian, Arch, NixOS, un BSD, Windows : « support inconnu ». Proxmox VE dit le support de sa base Debian, pas le sien | À décider, au cas par cas |
| Fin de support : un agent ancien ne redit pas son système | Après une montée de version, la machine affiche le support de l'ancien système jusqu'à la mise à jour de l'agent | Se règle en mettant l'agent à jour |
| Fin de support : ni liste, ni vue d'ensemble, ni alerte | Une branche morte se voit en ouvrant la fiche du service, nulle part ailleurs | À décider (issue #132) |
| Pas de recherche de failles (CVE) | Kagu dit qu'une branche ne reçoit plus de correctifs, pas quelles failles touchent l'image qui tourne | À décider : demande une autre source et une autre lecture de l'image |
| Pas de sous-domaine dédié | Chaque page vit sous `/statut/<adresse>` du même nom ; Traefik peut réécrire la racine d'un `status.exemple.fr` vers l'une d'elles | À décider, avec le proxy |

## Par fonctionnalité

Les migrations que les lignes citent (`0NN_….sql`) ont été écrasées en une
seule, `001_schema.sql`, le 21 octobre 2026 : leur numéro date la
fonctionnalité, le fichier n'existe plus que dans les données du test
d'équivalence (`internal/edge/store/testdata/legacy_migrations/`).

| Fonctionnalité | Ce qu'elle a ajouté ici |
| --- | --- |
| 2 · multihost | Tout ce document : machines, agent, enrôlement, flux, signal, base et migrations |
| 3 · heartbeats | Les routes publiques `/ping/…`, les tables `heartbeats`, `heartbeat_pings`, `heartbeat_runs`, la rétention, la limitation de débit, la boucle d'échéance |
| Front React | L'API JSON sous `/api/…`, le front embarqué dans le binaire, la garde même-origine à la place du cookie anti-CSRF ; les temps relatifs se calculent dans le navigateur |
| 4 · direct | Le bus `internal/kit/live`, le flux `/api/events`, la chaîne de middlewares et `X-Request-ID`, la clé `log_level` de la configuration |
| 5 · ressources | La mesure par l'agent et par `serve`, le corps du signal, les tables `machine_samples*` et `machine_disks`, le rollup et la purge, les routes `/api/resources` et `/api/machines/{id}/resources[/history]`, le sujet `resources` |
| 6 · services | Le veilleur Docker de l'agent et de `serve`, la section `services` du signal, les commandes sur `/agent/stream` et `POST /agent/logs/{request}`, les tables `containers`, `container_events`, `container_samples` (ex-`services`, `service_transitions`, `service_samples`, renommées par la 025), `machine_engines`, la clé `docker_socket` et le drapeau `-docker-socket`, les routes `/api/containers…` et `/api/machines/{id}/containers`, le sujet `containers` |
| 7 · réseau | Les réseaux et l'exposition lus par l'agent, la liste `networks` et les événements réseau dans la section `services` du signal, les colonnes `network_mode`, `privileged`, `depends_on` et les tables `machine_networks`, `container_networks` (ex-`service_networks`), les constats calculés à la lecture, la route `/api/machines/{id}/network`, l'onglet Réseau |
| 8 · sondes | Le paquet `internal/fact/probe`, le moteur de sondes de l'agent et de `serve`, la commande `probes` sur `/agent/stream`, la section `probes` du signal, les tables `probes`, `probe_results`, `probe_days`, le rollup journalier et la purge, les routes `/api/probes…` et `/api/machines/{id}/probes`, le sujet `probes`, l'entrée et l'onglet de machine Disponibilité (d'abord « Domaines » et « Domaines et certificats ») |
| 9 · certificats | Le paquet `internal/kit/trust` et la clé `ca_file` / `-ca-file`, le jugement de la chaîne et du nom à chaque essai, la lecture de l'agrafe OCSP, la poignée de main TLS d'une sonde TCP, les colonnes `tls`, `cert_chain_valid`, `cert_hostname_match`, `cert_ocsp` de `probes`, les seuils servis par `/api/session`, le compte des certificats dans `/api/counts`, la tuile Disponibilité de la vue d'ensemble, le bloc Certificats de l'onglet machine et la ligne Certificat de l'inspecteur |
| 11 · alertes | Les paquets `internal/domain/alert` et `internal/kit/egress`, les tables `alerts`, `alert_channels`, `alert_deliveries`, `mutes` (qui remplace `alert_silences`, migration `032`), les crochets `Alerter` des composants et le `Alerter` des tâches, la boucle des machines perdues, le balayage et la purge des alertes, le notifieur et ses ouvriers, les routes `/api/alerts…`, les seuils du disque dans `/api/session`, le sujet `alerts`, l'entrée Alertes, la fiche d'une alerte, les pages Canaux et Silences, la tuile de la vue d'ensemble |
| 12 · mises à jour | Les paquets `internal/kit/registry` et `internal/fact/update`, la lecture des labels Compose et de `RepoDigests` par l'agent, la commande `image_checks` sur `/agent/stream`, la section `images` du signal, la table `image_checks` et les colonnes `compose_*` et `update_policy` de `containers` (ex-`services`), la purge, la route `POST /api/machines/{id}/actions/check-updates` (`PUT /api/services/{id}/update-policy` a été remplacée par `PUT /api/directory/units/{id}/update-policy`), le champ `image_check` des conteneurs et `containers.updates` de `/api/counts`, la pastille de la colonne Image, la carte de la fiche, la ligne de la vue d'ensemble |
| 10 · page de statut | Le paquet `internal/view/status`, les tables `status_components`, `status_component_members`, `incidents`, `incident_components`, `incident_updates`, les réglages `status_title`, `status_announcement`, `status_language`, les routes publiques `/statut…` limitées en débit, le second bus du direct et le sujet `status`, la boucle des fenêtres de maintenance et la purge, les routes `/api/status…`, l'entrée Statut et la seconde entrée Vite `statut.html`, le relâchement de `frame-ancestors` sur la seule page publique |
| 14 · MCP (retiré le 21 octobre 2026, voir « Sortie du MCP ») | Le paquet `internal/mcp` et la migration `011_mcp.sql` (`mcp_clients`, `mcp_codes`, `mcp_tokens`), le serveur MCP et ses 25 outils dans `internal/edge/server` (`mcp.go`, `mcp_tools_read.go`, `mcp_tools_write.go`), les routes `/mcp`, `/oauth/authorize`, `/oauth/token`, les deux `/.well-known/oauth-*`, l'API `/api/mcp…`, la purge toutes les 15 minutes, la sous-commande `kagu mcp`, la page Paramètres (activer, secret montré une fois, adresses de retour, jetons d'API, sessions, commande du client local), la dépendance `github.com/modelcontextprotocol/go-sdk`, les goldens `mcp_*.golden.json` |
| Authentification de l'interface | Le paquet `internal/fact/auth` et la migration `012_auth.sql` (`auth_settings`), le middleware (aujourd'hui `internal/edge/server/auth_middleware.go`, les handlers dans `api_auth.go`), l'API `/api/auth…`, la sous-commande `kagu auth status` et `disable`, l'avertissement au démarrage, la carte « Accès à l'interface » de Paramètres, la bannière et la ligne d'accès de la barre latérale, le golden `auth.golden.json`. Puis le mode `forward` : la migration `018_auth_forward.sql` (`forward_header`), `EnableForward` et `ValidateHeader`, `checkForward` et l'identité dans le contexte de la requête, le garde-fou d'activation, le choix du mode dans la carte de Paramètres. Puis la preuve du mandataire : le paquet `internal/kit/proxysecret` et la clé `forward_secret_file`, `brand.ProxySecretHeader`, `TrustsLoopback`, `forward_insecure` dans `GET /api/auth` et l'avertissement de la carte. Puis la première configuration : `none` ne sert plus que la création du compte (`firstSetupRoutes`, `auth.setup_required`), l'écran `web/src/pages/FirstSetup.tsx` à la place de l'interface, la bannière et l'activation de Paramètres retirées, la ligne de démarrage `INFO`/`WARN` « awaiting first setup » |
| Canal e-mail | Le paquet `internal/kit/mail` (relais, message RFC 5322, dialogue SMTP par `net/smtp`, faux relais `internal/kit/mail/smtptest`), le format `email` et la colonne `destination` par la migration `015_alert_channels.sql` (qui sort aussi le format du `CHECK`), les motifs `mail_not_configured` et `smtp_*`, les clés `mail_*` de `settings.toml` (aujourd'hui la table `settings`), l'API `/api/settings/mail` et son essai, la carte « Envoi d'e-mails » des Paramètres |
| Canal Matrix | Le format `matrix` (`internal/domain/alert/matrix.go`), la colonne `destination` par la migration `015_alert_channels.sql` (qui sort aussi le format du `CHECK`), l'envoi par `PUT` avec identifiant de transaction stable, les champs serveur d'accueil, salon et jeton du formulaire de canal |
| Fin de support | Le paquet `internal/fact/lifecycle` (source endoflife.date, correspondance dépôt → produit et tag → branche, cache `lifecycle.json`), la quinzième boucle de fond, la clé `lifecycle_disabled` de `settings.toml` (aujourd'hui la table `settings`), l'API `/api/settings/lifecycle`, le champ `lifecycle` de la fiche d'un service et d'une machine, le bloc « Support de la version » de la carte Mise à jour et « Support du système » du résumé d'une machine, la table système → produit, l'en-tête `Kagu-Agent-OS` qui tient le système à jour, la carte « Fin de support » des Paramètres |
| Réglages en base | La table `settings` (migration `019_settings.sql`) et ses requêtes dans `internal/edge/store/settings.go`, à la place de `settings.toml` |
| Secrets chiffrés | Le paquet `internal/kit/seal` (AES-256-GCM, fichier de clé `secret.key`), la migration `020_sealed_secrets.sql` (`heartbeats.token_hash`), `internal/edge/store/secrets.go` (vérification au démarrage, `ForgetSecrets`) et les requêtes de `settings`, `alert_channels` et `heartbeats` qui chiffrent à l'écriture et ouvrent à la lecture, `HashToken` dans `internal/kit/ident` (l'empreinte unique des jetons), `cmd/kagu/secrets.go` (la clé au démarrage de `serve`, la sous-commande `kagu secrets forget`), les constantes `SecretKeyFile` et `SecretKeyIDDomain` de `internal/kit/brand` |
| Le nom du produit | Le paquet `internal/kit/brand` (nom affiché, identifiant technique, empreinte du protocole), les marqueurs `{product}`, `{command}` et `{signature_header}` des catalogues et `expand` dans `internal/kit/lang/lang.go`, le marqueur `{{product}}` des pages HTML et `expandProductName`, `web/src/lib/product.ts`, le champ `server_name` de `/api/mcp` et le golden `mcp.golden.json` (tous deux retirés avec le MCP), les tests `TestProductNameIsNotALiteral` et `TestFiles_NameOnlyThroughPlaceholders` |
| Édition sur place | `PUT /api/probes/{id}` et `PUT /api/jobs/{id}` (la définition entière, mêmes refus que la création), `POST /api/jobs/{id}/actions/regenerate-token`, `Service.Update` des paquets `internal/fact/probe` et `internal/domain/heartbeat` et `RegenerateToken`, la migration `021_probe_revision.sql` (`probes.revised_at`) et sa garde dans `planChanges` et `updateProbeState`, la pause d'une tâche qui n'est plus reprise par un ping, les formulaires `ProbeForm` et `JobForm` (création et édition), les boutons Modifier et « Régénérer le jeton », les trois routes de `testdata/routes.txt` |
| 13 · editions | Rien à intégrer : le module est le verrou commercial de Projet_M (trois éditions, licence vérifiée en ligne, télémétrie horaire), sans objet dans un Kagu gratuit où rien ne sort sans demande. Retenu de sa lecture : tester l'accord entre deux lectures d'une même table. Vérifié ici : les seuils servis par `/api/session`, les refus en clés, l'inconnu refusé au fil. Ajouté : chaque liste fermée du serveur s'expose (`probe.Reasons()`, `alert.Formats()`…) et un test exige sa clé de catalogue par valeur dans chaque langue, ce qui a fait apparaître `silence.object_kind_volume` ; un test du front rejoue ses règles « demande attention » sur les fixtures figées de l'API et les compare aux compteurs du serveur |
| Annuaire (1/5) | Le paquet `internal/domain/directory` (identité propre, validation, création et édition sur place des services, unités, fournitures et projets), la migration `022_directory.sql` (`projects`, `declared_services`, `service_units`, `service_provides`, `project_services`), `internal/edge/store/directory.go`, le refus 409 `machine.has_declared_services` au retrait d'une machine, les dix routes `/api/directory/…`, le sujet `directory`, les onglets Annuaire et Projets de la page Services, la fiche et le formulaire de service |
| Annuaire (2/5) | Le rapprochement `internal/domain/directory/match.go` (deux niveaux) et son application par le suivi des conteneurs (`Tracker.SetUnits`, `Rematch`, `RematchAll`, verrou par machine), la migration `023_container_units.sql` (`unit_id`, `match_level` de la table des conteneurs, alors `services`, et `ignored_keys`), le calcul de l'écart `gap.go`, la proposition d'adoption `propose.go`, les quatre routes `/api/directory/gaps`, `/proposal` et `/ignored`, `directory` sur la fiche d'un conteneur, l'outil MCP `list_declared_services`, la colonne Écart, la liste des non déclarés, l'adoption dans le formulaire et la carte Annuaire |
| Annuaire (3/6) | Les liens : la migration `024_directory_links.sql` et son étape Go `store.linkContainersToDirectory` (`internal/edge/store/migrate_024.go`, requêtes figées sur le schéma 23, vérification de ce qui devait survivre), le runner de migrations hors clés étrangères avec `PRAGMA foreign_key_check` avant le COMMIT (`internal/edge/store/store.go`, pour toutes les migrations), le plan pur `directory.PlanLinks`, `service_units.update_policy` (`watch`, `hold`, `ignore`) à la place de `services.update_policy`, `probes.service_id` et le membre `service` d'un composant vers `declared_services` en `restrict`, la suppression refusée avec la liste (409 `directory.service_linked`, `links` sur la fiche), les routes `POST /api/directory/services/{id}/actions/review` et `PUT /api/directory/units/{id}/update-policy`, l'outil MCP `set_update_policy` sur une unité, la règle d'état d'un service déclaré dans la page de statut, la ligne `declared services to review` au journal, la marque « à vérifier » et l'action Valider, la sonde sur n'importe quelle machine, la carte Mise à jour qui lit la politique de l'unité |
| Annuaire (3b/6) | Le renommage du conteneur observé, sans changement de comportement : la migration `025_containers.sql` (`services`, `service_transitions`, `service_samples`, `service_networks` deviennent `containers`, `container_events`, `container_samples`, `container_networks`, les colonnes `service_id` des mesures, des événements, des réseaux et des alertes deviennent `container_id`, les index refaits sous leur nom), le paquet `internal/fact/container` (`Container`, `Tracker`, `Transition`, et `Observed` pour le conteneur tel que le rapport le transporte), les routes `/api/containers…` et `/api/machines/{id}/containers`, les outils MCP `list_containers`, `get_container` et `get_container_logs` (leur argument s'appelle `id`, le champ `id` de `list_containers`, pas son `container_id` qui est l'identifiant Docker), le sujet direct `containers`, la clé `containers` de `/api/counts`, du réseau et de la liste, la fiche front sous `/services/conteneurs/:id` (l'ancienne adresse `/services/:id` y redirige), les clés de catalogue `container.*`, les goldens renommés. Gardés exprès : le protocole agent ↔ serveur (section `services` du signal, codes `service.logs_*`), les types d'alerte `service_*` et le genre d'objet `service` |
| Annuaire (4a/7) | Le paquet `internal/view/manifest` (format YAML `version: 1`, lecture stricte par nœuds avec lignes citées, écriture déterministe, export), `GET /api/manifest/export`, la socket `state_dir/control.sock` servie par `serve` (`internal/edge/server/control.go`, `cmd/kagu/control_socket.go`) et la sous-commande `kagu export` (`-config`, `-o`), le bouton « Exporter » de l'onglet Annuaire, l'outil MCP `export_directory` (dix-huit lectures), la section `manifest` des catalogues, `store.MachineNames` et `store.ListIgnoredKeys`, la dépendance `go.yaml.in/yaml/v3`, les goldens `manifest/testdata/export.golden.yaml`, `server/testdata/manifest_export.golden.yaml` et `mcp_export_directory.golden.json`. Pas de migration |
| Annuaire (4b/7) | Le plan pur `manifest.BuildPlan` (reconnaissance par `id` puis par nom, références sur l'état visé, validation par les domaines, ordre des clés d'unicité, `--prune`), l'application par les gestes des domaines (`Manifest.Apply`, verrou, plan rejoué et empreinte, exécution détachée, arrêt au premier refus), le journal (`manifest.Journal`, table `applies`, migration `026_applies.sql`, `store/applies.go`, `FailInterrupted` au démarrage), `POST /api/manifest/plan`, `POST /api/manifest/apply`, `GET /api/manifest/applies` et `…/{id}`, l'acteur `cli` sur la socket et `operator` sur le port web, la traduction des refus des domaines en clés (aujourd'hui `refusal.KeyOf`), la sous-commande `kagu apply` (`-prune`, `-yes`, `-dry-run`), la page « Journal des fichiers » et le détail d'un passage (`PlanView`), les clés `manifest.*` du plan, des refus et du journal, `Definition()` exportée par les composants directory, probe et heartbeat, `CountProbeHistory` et `CountHeartbeatHistory`, les goldens `manifest_plan`, `manifest_apply` et `manifest_applies`. Pas d'apply depuis l'interface |
| Annuaire (7/7) | Le niveau de rattachement `label` : la migration `027_container_labels.sql` (`containers.label_service`, `containers.label_unit`), `brand.LabelPrefix` et le marqueur `{label_prefix}` des catalogues, `Observed.Labels` et la lecture bornée de l'agent (`dockerwatch.ownLabels`), `container.Labels` et `keepLabels`, l'index structuré de `directory.Match` (`labelKey`) et la priorité sans repli, `LabelProblem` (`invalid`, `incomplete`, `service_unknown`, `unit_unknown`, `unit_binary`) et `Undeclared.Adoptable`, `ErrContainerLabelled` (409 `directory.container_labelled`), `directory.ProposeAll`, `kagu export -propose` (`?propose=1`, MCP `export_directory {propose}`), `label_*` sur la liste des non déclarés et la fiche d'un conteneur, la pastille « Label orphelin » et le lien « Exporter avec propositions », les goldens `export_propose`, `manifest_export_propose` et `mcp_export_directory_propose`, `TestLabels_NeverWriteTheDirectory` |
| Refacto du serveur Go | Aucun comportement visible : goldens, arbre des routes, protocole agent, tables et clés inchangés. Les refus déclarés avec leur clé (`internal/kit/refusal`, `s.failed`, `s.toolFailed`), le composant `settings.Service`, le protocole agent dans `internal/wire/agentwire` (ex-`machine/wire.go`), les sous-paquets `server/agentapi` (ex-`agent_api.go`), `server/ping` (ex-`ping.go`), `server/public` (ex-`public_status.go`), `server/sse` et `server/servertest`, les helpers du store (`inTx`, `collect`, `notFoundIfNoRow`), `internal/edge/store/storetest`, la machine d'une sonde ou d'une tâche vérifiée dans le composant, `Watcher` et `Alerter` à la place de `Listener`. Les règles qui en sortent : `17-conventions-code.md`, « Les composants » |
| Refacto du store (lecteur partagé) | Aucun comportement visible : goldens, routes et tables inchangés. L'interface `reader.Reader` (`internal/view/reader`) que `*store.DB` satisfait, reçue par le serveur, la page de statut et le fichier de l'annuaire pour leurs lectures sans règle ; les relais `List`/`Get`/`Count` retirés des composants, leurs interfaces côté serveur réduites d'autant ; `ListComponents` et `ListIncidents` lisent leurs parties en bloc (`attachMembers`, `attachIncidentParts`) ; `/api/counts` compte les conteneurs et les mises à jour en SQL (`CountContainers`, `CountContainerUpdates`, test de parité avec `container.NeedsAttention`) ; `SaveAuthStateIf` et `Transact` passent par `inTx` ; `ident.New` à la place de `status.NewID`. Les règles qui en sortent : `17-conventions-code.md`, « Lire et écrire un autre domaine » et « Le store » |
| Plans de suppression | La migration `028_restrict.sql` (`restrict` sur `probes.machine_id`, `heartbeats.machine_id` et trois clés de `status_component_members`), le paquet `internal/kit/deletion` (forme du plan, refus qui le porte), `internal/edge/store/deletion.go` (un plan par objet déclaré, relu dans la transaction de chaque `DELETE`), les gestes `DeletePlan` des composants, les six routes `GET …/{id}/delete-plan`, le 409 qui porte le plan (`s.failed`), les clés `machine.has_probes`, `machine.has_heartbeats`, `machine.shown_on_status`, `probe.shown_on_status`, `job.shown_on_status`, le plan d'`apply` qui lit celui du domaine, la boîte `DeletePlanDialog` du front. Ce qu'une suppression emporte : « Comment une suppression se décide » |
| Journal d'audit | La table `audit_events` (migration `029_audit.sql`, ajout seul par déclencheur, `apply_id` en `set null`), le paquet `internal/kit/audit` (acteur dans le contexte, `Recorder`, rétention d'un an purgée par la boucle des alertes), `store/audit.go` et `ListAuditEvents` sur le `reader.Reader`, un événement par geste dans `machine`, `directory`, `probe`, `heartbeat`, `status`, `alert`, `settings`, `auth`, `mcp` (`SetAuditor`), l'acteur posé par `server` (`withOperatorActor`), la socket de commande, `guarded`, `agentapi`, `serve` (`rule`), `kagu auth disable` et `kagu secrets forget`, `GET /api/audit`, l'outil MCP `list_audit` (dix-neuf lectures), l'onglet « Journal » (`/journal`), la section `audit` des catalogues, les goldens `audit.golden.json` et `mcp_list_audit.golden.json`. L'envoi aux canaux est la ligne « Journal vers les canaux » |
| Pages de statut multiples | La migration `034_status_pages.sql` (`status_pages` : `slug` unique, titre, annonce, langue, `project_id` unique facultatif en `restrict` ; `status_components.page_id` en `cascade` ; la page unique reprise en page `statut` sans projet si elle montrait quelque chose ; `settings` reconstruite sans `status_*`), `status.Service` (`CreatePage`, `UpdatePage`, `DeletePage` et son plan, `ListPages`, `PageBySlug`, `Snapshot(pageID)`, `Components(pageID)`, `Incidents(pageID)` ; `status.Settings` et `settings.SetStatusPage` retirés), le refus `project.has_status_page` et `deletion.KindStatusPages`, le refus d'`apply --prune` `manifest.prune_status_page`, les routes `/api/status/pages…` et `/statut/<slug>…` (`/statut` redirige vers la seule page), l'outil MCP `list_status_pages` et le paramètre `page` de `get_status_page` et `list_incidents` (vingt lectures), l'audit `status_page.create` et `.delete`, l'onglet « Pages » de l'administration (`StatusPageForm`, sélecteur de page des composants) et le slug lu dans l'adresse par `statut.html` |
| Projet + publication, module Disponibilité (refonte UX, C9) | La migration `027_project_publication.sql` (`projects` gagne `slug` unique et non nul quand publié, annonce, langue, `published_at` ; `status_components.project_id` en `cascade` remplace `page_id` ; `status_pages` disparaît, une page sans projet devient un projet nommé par son adresse), `directory.Publication` et `ProjectDefinition.Publication` (validation, plafond de 64 pages), `status.Publication`/`Publications`/`PublicationOf`, les composants implicites (un par service), le plan de suppression d'un projet (`publications`, `components`, `members`, plus de refus), `manifest.prune_published`, la route `PUT /api/directory/projects/{id}` qui publie, `GET /api/directory/projects` ouverte aux jetons ; routes `/api/status/pages…` et module `status` retirés (fondu dans `probes`), actions d'audit `status_page.*` lues comme anciennes ; l'assistant de projet à deux étapes et la page Disponibilité à trois onglets (`/disponibilite`, `/disponibilite/pages`, `/disponibilite/incidents`) | La page n'a plus de titre à elle ; l'annonce et la langue se règlent à la publication |
| Derniers formulaires (refonte UX, C11) | Aucune migration, aucune route d'API ni verbe changés. `ModalForm` (une fenêtre à une étape, action liée par `form=`), le pare-feu, le plan de sauvegarde, la clé, la destination, le composant et l'incident en fenêtres à leur adresse ; `FormPage` et `FormCard` disparaissent (`FormBody` reste pour la première configuration et le fil d'un incident, dans `FormBody.tsx`) ; `Wizard` n'existe plus qu'en fenêtre ; le projet d'un composant vient de l'adresse (plus de menu Projet) | Une saisie en cours se perd d'un rechargement ; les anciennes adresses de composant avec `?project=` sont perdues, `/disponibilite/composants/{id}` redirige |
| Schéma unique | Les 33 migrations écrasées en `migrations/001_schema.sql`, écrit à la main et groupé par domaine ; le test d'équivalence (`internal/edge/store/schema_test.go`) le compare, colonne par colonne et index par index, aux anciennes migrations rejouées suivies de l'élagage (`testdata/legacy_trim.sql`) ; deux garde-fous : chaque clé étrangère vise une clé, chaque table et chaque colonne sert au store. Élagage : `probe_certificates` (les huit `cert_*` de `probes`), `machine_rollups` (`machine_samples_hourly` et `_daily`), `heartbeats.token_sealed` et `token_lookup` (`token` et `token_hash`), `containers.kind` et trois colonnes mortes d'`agents` retirés. Une base qui note une migration que le binaire n'embarque pas est refusée au démarrage (`store.ErrUnknownSchema`). Retirés : l'étape Go de la 024 (`store/migrate_024.go`, `directory/migrate.go`) et les tests de montée |
| Ordres signés (#146, 1/3) | La migration `002_actions.sql` (`action_runs`, `run_logs`, `agents.server_key_fingerprint` et `last_order_seq`), le paquet `internal/gesture/action` (clé `server.key` et sa signature, `Service.Ping`, `Record`, la boucle d'expiration et de purge), le protocole entier dans `internal/wire/agentwire` (`Kind` et `Command` typés à la place de `machine.Command{Name, Payload any}` et des quatre noms de `container`, `probe`, `update` ; `OrderBody`, `SignedOrder`, `KeyFingerprint`, la section `actions` du signal, l'en-tête `Kagu-Server-Key`, `agent_id` et `server_key` à l'enrôlement), les commandeurs typés par domaine (`RequestLogs`, `AssignProbes`, `AssignImages`) servis par `server/commands.go`, le juge d'ordres de l'agent (`internal/edge/agent/orders.go`) et `identity.json` (`agent_id`, `server_key`, `last_order_seq`), `fsx.ReadPrivate`, les routes `POST /api/machines/{id}/actions/ping`, `GET /api/actions`, `GET /api/agents/server-key`, l'outil MCP `list_actions` (vingt et une lectures), l'audit `action.order`, le sujet du direct `actions`, la carte « Ordres » de la fiche, les goldens `actions.golden.json` et `mcp_list_actions.golden.json` |
| Droits appliqués (#146, 2/3) | `agentwire.Spec.Right` (le droit de chaque genre, au registre ; `observe` pour l'observation et `agent.ping`), `machine.HasCapability`, le refus de l'agent `right_missing:<droit>` (`internal/edge/agent/orders.go`, sans prendre le rang) et `not_implemented`, l'ordre déclaré `agent.update`, `action.Service.Send` et son refus `409 action.right_missing` quand l'agent a rapporté ses droits sans celui-là, l'audit `action.refused` sous l'agent, `CreateReenrollToken` qui reçoit les droits (corps `{capabilities}` de `POST /api/machines/{id}/actions/reenroll`), la page « Changer les droits » (`/machines/{id}/droits`, `RightsFields` partagé avec l'ajout d'une machine) |
| Protocole v2, agent durci, rotation des clés (#146, 3/3) | La preuve de l'agent sans défi (`machine.SignedPayload` : étiquette `kagu-agent-proof/v2`, aléa tiré par l'agent, identifiant préfixé de sa longueur, heure ; `machine.NewNonce`, l'ensemble des aléas vus dix minutes, `ErrReplayed`, `401 replayed`), `/agent/challenge` et `machine.Service.Challenge` retirés, l'en-tête `Kagu-Agent-Protocol: 2` et le refus `426 protocol_unsupported` (une route `/agent/` attrape le reste), le seau par source partagé par l'enrôlement et l'ouverture du flux (`agentapi/source_limits.go`), l'événement découpé en lignes `data:` de 32 Kio et borné à 1 Mio (`agentwire.EventDataLine`, `MaxEventLineBytes`, `MaxEventBytes`), l'agent qui ne suit pas les redirections et lit le flux borné (`readEvent`, `ErrEventTooLarge`), le plancher de l'intervalle des sondes côté agent, `secret.key` à plusieurs lignes (`seal.Keyring`, `WithNewKey`, `Current`, `Retired`), `store.ResealSecrets`, `server.key` à deux lignes (`action.Key.Rotated`, `Finished`, `SaveKey`, la signature par la clé épinglée), l'ordre `agent.server_key` et `action.Service.Rekey`, `previous_fingerprint` de `GET /api/agents/server-key`, les commandes `kagu secrets rotate`, `rotate-server-key` et `finish-server-key`, les audits `secrets.rotate`, `secrets.rotate_server_key` et `secrets.finish_server_key` |
| Annuaire, retrait de « à vérifier » | La migration `003_needs_review.sql` (`declared_services.needs_review` supprimée, `declared_by = 'migration'` réécrit en `operator`), `directory.Review`, `MarkServiceReviewed`, la route `POST /api/directory/services/{id}/actions/review`, l'action d'audit `service.review`, `manifest.Annotations.NeedsReview` (le commentaire « à vérifier » de l'export), `logServicesToReview`, la bannière et la pastille « À vérifier » de la fiche et du tableau ; `declared_by` reste, avec la seule valeur `operator` |
| Journal vers les canaux | La migration `004_audit_deliveries.sql` (`alert_channels.receives_audit`, la table `audit_deliveries` en `cascade` vers l'événement et le canal), `audit.Forwarder` et `Recorder.SetForwarder`, `InsertAuditEvent` qui réserve les livraisons dans la transaction de l'événement, `alert.EventAudit` (hors de `alert.Events()`), `Engine.ForwardAuditEvent`, `Requeue` et `retryDue` qui rejouent aussi le journal, le notifieur (un essai dans l'ouvrier, `UpdateAuditDelivery`), `RenderAudit` et `JournalLink` (`forward_render.go`), l'identifiant de transaction Matrix `audit-`, `reader.CountAuditForwarding` et `GET /api/audit/forwarding`, la case « Recevoir le journal » du formulaire de canal et sa pastille, l'avertissement de la page Journal, les clés `audit.notify_*`, `audit.forwarding_*`, `channel.receives_audit_*` et `alert.notify_audit`, les goldens `audit_forwarding.golden.json` et (`receives_audit`) `alert_channels`, `mcp_list_alert_channels` |
| Versions signées | Le paquet `internal/kit/release` (minisign en Go, sommes, version, `VerifyFile`, clés publiques embarquées `TrustedPublicKeys`, courante et secours, TU-02), la sous-commande `kagu release` (`verify`, `sign`, `keygen`), le workflow `release.yml` (tag `vX.Y.Z` sur `main`, build reproductible, signature, attestation, version jamais réécrite), les constantes `Release*` de `internal/kit/brand`. Pas de migration |
| Incidents par objets, silences annoncés | La migration `005_incident_targets.sql` (`incident_targets` à la place de `incident_components`, chaque composant visé déplié en ses membres ; `mutes.announce` et `mutes.public_title`), la règle `touches` et les maintenances synthétiques de `internal/view/status` (`targets.go`, `maintenance.go`), `status.Target` et `ErrTargetInvalid` (`incident.target_invalid`), `alert.ErrMuteAnnounceInvalid` (`silence.announce_invalid`), le détache « incidents » des plans de suppression d'une machine, d'un service, d'une sonde et d'une tâche (`deletion.KindIncidentLinks`), `targets` à la place de `component_ids` dans l'API et l'outil MCP `open_incident`, le sélecteur d'objets partagé (`ObjectPicker`) du composant et de l'incident, la case « annoncer » d'un silence |
| Sauvegarde de la base (#153, 05) | La migration `006_backups.sql` (`backup_keyring`, `backup_destinations`, `backup_plans`), le paquet `internal/domain/backup` (paire de clés age scellée par la phrase, archive tar chiffrée, `run`, boucle de 15 minutes, `ExtractArchive`), les ordres `backup.receive` et `backup.prune` (`agentwire`), les ordres longs de l'agent (`internal/edge/agent/worker.go`, `backup.go`) et la fin d'un run `accepted` trop long (`timeout`), les colis (`action.Outbox`, `/agent/parcels/{colis}/{nom}`), le champ write-only `OrderBody.Secret` (`SendWithSecret`), `machine.CoversPath`, la commande `kagu backup restore`, les routes `/api/backups…`, le sujet `backups`, la page Sauvegardes, la dépendance `filippo.io/age` |
| Sauvegardes de VM Proxmox (#266, G01 à G05) | **G01 (#268)** : la migration `012_backup_sources.sql` (`backup_plans` refaite : `subject`, `name`, `source_kind`, `source_machine_id` en `restrict`, `producer`, `selector`), `internal/domain/backup/plan.go` (`PlanDefinition`, `Validate`), `agentwire.BackupFilePrefix`, `IsBackupFileOf` et `BackupPruneParams.Prefix`, les routes `/api/backups/plans/{subject}`, `deletion.KindBackupPlans` et `machine.has_backup_plans`, les refus `backup.plan_*` et `backup.source_*`, le golden `backups_plans.golden.json`, la liste de plans de la page Sauvegardes. **G02 (#267)** : le droit `backup.produce` (`internal/fact/machine/produce.go` : producteurs, textes de la préparation ; `capability.go`), ses raisons `sudo_missing`, `producer_missing`, `sudo_denied` (`machine/availability.go`, `agent/availability.go`), la préparation de la page du jeton (`api_machines.go`, `producePreparation`), la case de `MachineToken.tsx`. **G05 (#269)** : la migration `013_proxmox.sql` (`machine_proxmox`, `proxmox_guests`, `proxmox_storages`), le paquet `internal/domain/proxmox` (client de l'API en lecture, empreinte épinglée, relevé toutes les 5 minutes, rapprochement par nom d'hôte), `api_proxmox.go`, le secret du jeton chiffré (`store/secrets.go`), les actions d'audit `machine.proxmox_set` et `machine.proxmox_unset`, `deletion.KindProxmoxHosts` et `KindProxmoxLinks`, l'onglet Hyperviseur. **G03 (#270)** : l'ordre `backup.produce` (`agentwire/produce.go`, `agent/produce.go` : le producteur `proxmox-vzdump`, l'emballage `backup.WriteEntryArchive`, le téléversement), les colis à téléverser (`action.Outbox.CreateForUpload`, `action/upload.go`) et la route `PUT /agent/parcels/{colis}/{nom}` (`agentapi`), l'en-tête `Kagu-SHA256`, `produce/` dans l'état de l'agent. **G04 (#271)** : le passage d'un plan à source machine (`internal/domain/backup/agent_run.go` : une cible à la fois, `Upload.Handover`, `action.Service.Wait`), `agentwire.PrefixSinceVersion` (`v0.2.0`), les clés `backup.target_failed`, `backup.prune_failed`, `backup.destination_agent_outdated`, `backup.selector_needs_list` et les comptes `last_targets_ok` et `last_targets_failed` (en mémoire), le sélecteur à cocher de `PlanForm.tsx`. **G06** : la section « Sauvegarder des VM Proxmox » de `installation.md`, le délai de lecture de Traefik. Pas de migration au-delà de `013` |
| Mise à jour des agents (#153, 07) | Le paquet `internal/kit/release` étendu (`Library` : `Import`, `Artifact`, `releasetest`), la sous-commande `kagu release import`, l'ordre `agent.update` (`agentwire.AgentUpdateParams` et six refus : `not_self_updatable`, `release_key_missing`, `signature_invalid`, `version_mismatch`, `downgrade`, `self_check_failed`), `action.Service` (`SetReleases`, `OfferUpdate`, `UpdateAgent`, `ConfirmAgentUpdate`), `store.CompleteAgentUpdates`, la confirmation à l'ouverture du flux (`agentapi`), l'exécuteur de l'agent (`internal/edge/agent/update.go`, `ErrUpdated`, sortie de code 3), `Options.ReleaseKeys` (TU-02 : deux clés, et `brand.RetiredKeysFile`, partagé avec le serveur depuis FIX-E0442), les routes `GET /api/machines/{id}/agent-update` et `POST …/actions/update-agent`, le bouton « Mettre à jour l'agent » de la fiche, les clés `machine.agent_update*` et `action.reason_*`, le golden `agent_update_offer.golden.json`. Pas de migration |
| Sortie du MCP (#224, #225) | La migration `008_api_tokens.sql` (`api_tokens` reconstruite à partir de `mcp_tokens`, `mcp_clients` et `mcp_codes` supprimées), les paquets `internal/gesture/apitoken` et `internal/kit/mcpcheck`, `store/api_tokens.go`, la clé `mcp_url` de `config.toml`, `GET /api/settings/mcp`, `/api/settings/api-tokens`, l'admission d'un Bearer sur 25 routes en lecture (`admitAPIToken`), le masquage des secrets pour un jeton, l'acteur d'audit `api` et `details.on_behalf_of`, la carte « Agent IA » et la section « Jetons d'API » de Paramètres, `docs/installation/compose.mcp-maison.yml`. Retirés : `internal/mcp`, `/mcp`, `/oauth/…`, `kagu mcp`, les 21 outils (les outils MCP cités dans les lignes plus haut sont de l'histoire), `go-sdk` |
| Déploiement Docker Compose (06) | La migration `007_deploy.sql` (`service_units.data_path`, `action_runs.service_id` en `set null`), le paquet `internal/domain/deploy` (le `compose.yml` généré, le plan, `Deploy`/`Redeploy`), les ordres `docker.deploy` et `docker.update` et leurs sept raisons (`agentwire`, `internal/edge/agent/docker.go`), `action.SendForService`, `-root-dir` et l'en-tête `Kagu-Agent-Root` (`agents.root_dir`), `data_path` dans l'annuaire, le fichier d'`apply` et l'export, les trois routes `deploy-plan`, `actions/deploy` et `actions/redeploy`, `service_id` dans les ordres, la carte Déploiement et le champ « Dossier de données » du formulaire |
| Retour arrière des mises à jour d'agent | La migration `018_agent_rollback.sql` (`agents.rollback_version`, `machines.update_last`), le paquet `internal/kit/rollback` (le marqueur `update.json`, `Arm`, `SwitchLink`, `Guard` et son lanceur de processus), la sous-commande `kagu guard`, l'ordre `agent.rollback` (`agentwire.KindAgentRollback`, droit `agent.update`), l'en-tête `Kagu-Agent-Rollback`, `internal/edge/agent/outcome.go` (confirmer, rapporter), `action.RollbackAgent`/`UpdatePlan`/`refuseWhileUpdating`, les refus `action.rollback_unavailable` et `action.update_in_progress`, l'audit `action.rolled_back` et `machine.update_last`, l'alerte `agent_rolled_back`, les verbes `agent.update` et `agent.rollback`, `GET /api/agent-updates`, `GET /api/agent-migration`, `PUT /api/machines/{id}/update-last`, la fiche (état de la mise à jour, retour arrière, drapeau, migration) et la pastille de la vue d'ensemble, `docs/installation/kagu-agent.service` (lanceur), « Migrer l'agent vers le retour arrière automatique » |
| Gestes sur Proxmox (#266) | Les droits `proxmox.power` et `proxmox.snapshot`, quatre ordres `proxmox.vm.*`, le jeton local de l'agent, la route `POST …/proxmox/guests/{vmid}/actions/{geste}`, l'événement d'audit `machine.proxmox_guest` (« Comment un hôte Proxmox agit ») |
| Inventaire et historique des sauvegardes (#368) | Les migrations `019_backup_runs.sql` (`backup_runs`), `020_proxmox_backup_observed.sql` (archives vues par invité) et `021_machine_volumes.sql` (`machine_volumes`), `internal/domain/backup/history.go` et `inventory.go` (`Inventory`, `Runs`, les clés de source), `store/backup_runs.go` et `backup_inventory.go`, la purge à 400 lignes par plan, `dockerapi.ListVolumes` et `Mounts`, `container.VolumeReport` (`volumes_complete`, `volumes`), `deletion.KindMachineVolumes`, `GET /api/backups/inventory` et `/runs` (ouvertes aux jetons en lecture), les goldens `backups_inventory` et `backups_runs`, la section Inventaire de la page Sauvegardes. `last_targets_ok` et `last_targets_failed` ne sont plus en mémoire |
| Registre de modules et rôle de machine (#407) | Le paquet `internal/kit/module`, `machine.Roles()` et `RolePreset`, la migration `024_machine_role.sql`, `store/modules.go`, `PUT /api/machines/{id}/role`, `role` et `modules` dans les machines, `modules` dans les compteurs, `roles` dans la session, `web/src/lib/modules.ts` (menu, onglets ; la carte « à configurer » est retirée par T05-19), Paramètres › Modules, la carte « Rôle de la machine » (« Comment les modules et le rôle d'une machine décident de l'écran ») |
| Type de machine, puce MCP, assistant OPNsense (v0.5.2 U4, #456) | `machine.IsPublicAddress` et `Placement.Address` (une VM sans hôte n'est un VPS que sur une adresse publique), la puce MCP retirée (`useAgentHint` : une infobulle, `action.agent_hint`), `internal/kit/tlsinspect` et `POST /api/certificate/inspect`, `credential.Mask` (`api_key_hint`, `token_id_hint`), les libellés OPNsense dans les catalogues (`firewall.menu_*`, `firewall.label_*`), les privilèges DHCP réduits à Dnsmasq ou Kea. Aucune migration |
| Fiche pare-feu visuelle (v0.5.2 U5, #458) | `internal/fact/policy` (zones, objets, règles « de → vers : quoi, pourquoi », `Model.Grid`), `opnsense.Policy`, `firewall.Translator` et `Service.Policy`, `firewall.MatchMachine`, `GET /api/firewalls/{id}/flows` (ouverte aux jetons en lecture), `machine` dans chaque bail, `source_not` et `destination_not` lus par le connecteur (marque `!` dans `Rule.Source` et `Destination`, sans colonne de plus), l'onglet « Qui parle à qui », la maquette `docs/projet/maquettes/pare-feu-fiche.html`, les composants `Choice` (segment partagé) et `useScrollToHash`. Aucune migration, aucune dépendance, aucun champ d'agent |
| Instances systemd (v0.5.2 L2, #451) | Le paquet `internal/fact/systemdunits` (relevé par liste blanche, `Exec` à environnement vide, bornes), la section `systemd_units` du signal, la migration `029_systemd_units.sql` (`systemd_reports`, `systemd_units`), `directory.ObserveUnits` / `ApplyUnitObservations` / `ProposeUnit`, la route `GET /api/machines/{id}/systemd-units`, `?machine=&unit=` sur la proposition, le module `systemd_units` (onglet de la machine), la colonne « État de l'unité » et « Port à déclarer » de la fiche du service, le port d'un binaire hors du pli « Avancé » |
| Connexions de l'hôte (v0.5.2 L6, #455) | Le paquet `internal/fact/hostconn` (lecture de `/proc/net/tcp{,6}`, bornes, `Service` en mémoire), la section `host_connections` du signal, `link.Sighting`, `SignalHostConnection`, `KindOf` et les clés `account:` / `address:` / `internet:`, `directory.observedLinks` (rapprochement port → instance), `kind` sur les extrémités des liens, la boucle `connectionsLoop` de l'agent et le patron `latestReport[T]` (`internal/edge/agent/keeper.go`), les sources d'une connexion sur la carte Liens. **Aucune migration, aucune route, aucun droit** |
| Fiche Proxmox visuelle et dernière sauvegarde réelle (v0.5.2 P1, #459) | `internal/domain/proxmox/backup_access.go` (droits du jeton lus par `GET /access/permissions`, `GrantFor`), `Reading.BlindStorages`, `Guest.BackupUnknown`, `proxmox_storages.backups_unreadable` (migration 035), `POST /api/machines/{id}/actions/refresh-proxmox`, champs `backup_blind_storages`, `backup_grant`, `backup_unknown`, `last_backup_storage`, `backup_blind`, `observed_unknown`, la maquette `docs/projet/maquettes/hyperviseur.html`, `EntityCard` partagé par les VM et les stockages. Migration `035`, aucune dépendance, aucun champ d'agent |
| Vérifications et supervision des sauvegardes (v0.5.2 B4, #372) | L'ordre `restic.verify` (`agentwire/restic_verify.go` : paramètres, secret masqué, `ResticVerifyReport` à trois comptes, `ActionResult.Verify`), le droit `restic.verify` (`machine.CapabilityResticVerify`, jugé par `agent/availability.go`), `agent/restic_verify.go` (check, instantanés, relecture bornée, sortie qui jette), `restic/verify_command.go`, `restic/verify.go` (nuit, `VerifyNow`, rapport), `restic/supervise.go` (`FindingsOf`, `Service.Supervise`), `alert.Engine.BackupsJudged` et l'objet `backup`, cinq alertes (`backup_stale`, `restore_test_stale`, `source_unprotected`, `target_full`, `target_unreachable`), la migration `034_restic_verify.sql`, la route `POST …/restic-backups/{backup}/actions/verify` et le verbe `restic.backup.verify`, `verify` dans l'aperçu, la carte Surveillance et le test de restauration de la page Sauvegardes, `holderOfRefusal` |
| Page Sauvegardes simple et visuelle, matrice et explorateur (v0.5.2 B5, #373) | L'ordre `restic.browse` (`agentwire/restic_browse.go` : paramètres jugés, secret masqué, `ResticBrowseReport` en liste blanche, `ActionResult.Browse`), le droit `restic.browse` (`machine.CapabilityResticBrowse`, jugé par `agent/availability.go`), `agent/restic_browse.go`, `restic/browse_command.go`, `restic/browse.go` (`Service.Browse`, créneau en mémoire), la route `POST …/restic-backups/{backup}/actions/browse` et le verbe `restic.backup.browse`, l'action d'audit `restic_backup.browse`, les composants `FileExplorer`, `Matrix` et `Inspector`, la matrice et l'explorateur de la page Sauvegardes, la tuile de la vue d'ensemble ; supprimés : le bloc « Archives chiffrées » (`Archives.tsx`, `PlanCard.tsx`) : la clé et les destinations sont sur la carte de la base, le plan se gère par le menu de sa carte. L'ordre `restic.restore` (`agentwire/restic_restore.go`, `agent/restic_restore.go`, `restic/restore.go`, `restic/restore_command.go`), le droit `restic.restore` (sans chemin : borné par `files.write`), la route `POST …/restic-backups/{backup}/actions/restore` et le verbe à confirmation `restic.backup.restore`, l'action d'audit `restic_backup.restore`, le bouton Restaurer de l'explorateur (`pages/backups/Restore.tsx`) ; supprimée : la commande `restic restore` à copier. Aucune migration |
| Verbes MCP et non-suppression (v0.5.2 B6, #374) | Le registre `internal/gesture/verb/restic.go` ramené aux quatre verbes `restic.backup.run`, `.verify`, `.restore`, `.browse` (retirés : `restic.target.setup`, `.remove`, `restic.backup.create`, `.delete`, leurs libellés `api_token.verb_restic_*`), `Retention.LowersFrom`, `confirm_name` du `PUT …/restic-backups/{backup}`, le refus `restic.retention_confirm_name`, l'action d'audit `restic_backup.retention_lower`, le champ de saisie du nom dans `ResticEditModal` (`lowersRetention`, `canSaveRetention`) ; les tests `server/api_token_hostile_test.go`, `restic/nodelete_test.go`, `agent/orders_test.go` (ordres forgés), `agentwire` (jamais en place). `verbrequest.Service.Confirm` qui refuse (`verb_request.verb_removed`) et rejette la demande d'un verbe retiré du registre, sans rien rejouer ; le tri des ordres par `requested_at DESC, rowid DESC` (`store/actions.go` : l'identifiant, tiré au hasard, départageait deux ordres de la même seconde et le dernier pouvait tomber hors d'une liste bornée) ; l'attente de fin de suivi des fixtures e2e ; `machine.Service.Connect` qui relit l'agent une fois la session ouverte et refuse (`revoked`) un agent révoqué entre son authentification et l'ouverture du flux, au lieu de laisser vivre un flux d'agent révoqué. Tests de l'agent : `writeProgram` (`syscall.ForkLock`) écrit les faux programmes sans qu'un fork hérite du descripteur (« text file busy »). Aucune migration |
| Parcours navigateur stable sous charge (#490) | `web/e2e/support/actions.ts` : un bouton et un choix de menu « … » se retrouvent par leur nom et leur rang (plus par leur position) et s'attendent (`waitForControl`) ; la page est posée quand ses lectures sont revenues et que trois rendus de suite la trouvent sans lecture en vol (`waitForSettledPage`), à la place des pauses de 150 et 400 ms ; `support/dialogs.ts` attend la fermeture de la fenêtre ou la question d'abandon. Aucun code de l'application, aucune migration, aucune route |

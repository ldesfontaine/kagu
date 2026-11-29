# Direction artistique

> Statut : validée par Lucas le 12 septembre 2026, signe de la marque compris.
> Maquettes sur le canevas « Direction artistique openCloud »
> (six planches : vue d'ensemble, machine, réseau, thème sombre, système
> visuel, marque).

## Intention

Un tableau de bord d'hébergeur, récent, propre, technologique. Il montre l'état
de plusieurs machines sans jamais paraître chargé : peu d'éléments par écran, le
détail au clic ou en info-bulle.

| Référence | Ce qu'on en garde |
| --- | --- |
| openship | La coquille : barre latérale sobre, cartes blanches bordées, bouton principal noir, étiquettes de section en capitales |
| Railway | Le graphe : services en nœuds reliés, groupes en pointillé, inspecteur latéral |

## Jetons

Une valeur de style ne s'écrit que dans `web/src/styles/_tokens.scss`.
`web/src/styles/tokens.test.ts` compte les valeurs en dur de chaque feuille et
refuse qu'il y en ait plus qu'au plafond de `tokens-baseline.json` ; le plafond
ne peut que baisser. Le même test compte les sélecteurs de balise nue des
feuilles de pages (`h3 {`, `.a li {`) contre `bare-tags-baseline.json` : une
page compose des composants, elle ne restyle pas une balise. Elle règle ce
qu'elle rend par une classe qu'elle pose, et un composant par la classe qu'il
porte (`.input`, `.checkbox`, `.fold-head`, `.kv`) ou par une propriété.

| Famille | Jetons | Règle |
| --- | --- | --- |
| Texte | `--fs-label` 11 · `--fs-secondary` 12 · `--fs-body` 13 · `--fs-card-title` 14 · `--fs-dialog-title` 16 · `--fs-stat-compact` 20 · `--fs-page-title` 22 · `--fs-stat` 26 | Huit tailles. Rien sous 12 px hors étiquette en capitales. |
| Espace | `--space-0-5` 2 · `-1` 4 · `-2` 8 · `-3` 12 · `-4` 16 · `-5` 20 · `-6` 24 · `-8` 32 · `-12` 48 | Grille de 4. Pas de 6, 10, 14. |
| Rayon | `--radius-xs` 4 · `-sm` 6 · `-md` 8 · `-lg` 10 · `-xl` 14 · `-full` | Carte et fenêtre : `xl`. Contrôle : `md`. |
| Taille | `--control-h` 36 · `-sm` 30 · `-touch` 44 · `--row-h` 44 · `--row-h-rich` 56 · `--nav-item-h` 34 · `--pill-h` 24 · `-sm` 18 | |
| Empilement | `--z-raised` · `--z-sticky` · `--z-menu` · `--z-drawer` · `--z-modal` | Aucun `z-index` en nombre. |
| Mouvement | `--dur-fast` 120 ms · `--dur-slow` 200 ms | Survol et bascule ; entrée et sortie. |
| Seuils | `$phone` 520 · `$tablet` 860 · `$laptop` 1100 · `$desktop` 1280 | En Sass (`_breakpoints.scss`), en `max-width`. |

## Couleurs

Une seule couleur d'accent. Le noir (ou le blanc en sombre) porte l'action
principale. Les cartes se distinguent par un trait, jamais par une ombre.

| Rôle | Variable | Clair | Sombre |
| --- | --- | --- | --- |
| Fond de page | `--bg` | `#f6f6f8` | `#0d0e12` |
| Surface (cartes, barre) | `--surface` | `#ffffff` | `#15171c` |
| Surface 2 (fonds discrets) | `--surface-2` | `#f1f2f5` | `#1c1f26` |
| Trait | `--line` | `#e5e7ec` | `#262a33` |
| Trait appuyé | `--line-strong` | `#d3d6de` | `#353a47` |
| Bord d'un contrôle de saisie | `--line-control` | `#8a90a0` | `#5f6678` |
| Encre | `--ink` | `#101216` | `#eef0f4` |
| Encre 2 (texte secondaire) | `--ink-2` | `#4b5160` | `#b3b8c4` |
| Discret (métadonnées) | `--muted` | `#626a7c` | `#8b92a3` |
| Accent | `--accent` | `#5b5be6` | `#7c7cf0` |
| Texte sur l'accent | `--accent-ink` | `#ffffff` | `#101216` |
| Accent, texte sur lavis | `--accent-strong` | `#4545c9` | `#a5a5f7` |
| Accent, lavis | `--accent-wash` | `#eeeefc` | `#1f2040` |
| OK | `--ok` / `--ok-ink` / `--ok-wash` | `#1f9d57` / `#157a42` / `#e4f6ec` | `#3ac776` / `#3ac776` / `#12301f` |
| Attention | `--warn` / `--warn-ink` / `--warn-wash` | `#c98200` / `#8f5b00` / `#fdf2dc` | `#f0a92a` / `#f0a92a` / `#33260d` |
| Danger | `--danger` / `--danger-ink` / `--danger-wash` | `#de4350` / `#c02a38` / `#fde9eb` | `#f06470` / `#f06470` / `#3a1a1e` |
| Action principale | `--primary` / `--primary-ink` | `#101216` / `#ffffff` | `#eef0f4` / `#101216` |

Règles :

- L'accent sert aux jauges, aux liens, à la sélection et au focus. Pas aux
  boutons courants.
- Un état se lit par une pastille (fond lavis + texte + point), jamais par du
  texte coloré seul.
- **Inconnu** : pastille neutre (gris), jamais verte. Pour un état que le
  serveur ne confirme plus (la machine ne signale plus depuis 2 min) ; elle
  garde le dernier état connu dessous (« Dernier état : Actif, il y a 5 h »).
  Un état inconnu ne compte pas comme un problème et ne se dessine ni en
  vert ni en rouge.
- Le sombre reprend les mêmes rôles avec des valeurs propres ; on ne dérive pas
  le sombre du clair par inversion.
- Le texte d'un état prend `--ok-ink`, `--warn-ink`, `--danger-ink`. `--ok`,
  `--warn`, `--danger` sont des couleurs de forme : point, jauge, segment.
- Le bord d'un contrôle de saisie est `--line-control`. `--line` reste
  décoratif.
- Sur `--accent-wash`, le texte est `--accent-strong`.
- Un lavis ne couvre un bloc entier que dans un bandeau. Jamais une carte,
  jamais un bord gauche coloré.

## Typographie

| Usage | Police | Taille / graisse |
| --- | --- | --- |
| Interface | Geist | 13 px / 400, interligne 1,45 |
| Titre de page | Geist | 22 px / 600, approche −0,02 em |
| Titre de carte | Geist | 14 px / 600 |
| Secondaire, dates | Geist | 12 px / 400, couleur discrète |
| Étiquette de section | Geist | 11 px / 500, capitales, approche 0,08 em |
| Chiffre clé | Geist | 26 px / 600, approche −0,03 em, unité en 14 px discrète |
| Identifiants, IP, images, ports, valeurs | Geist Mono | 12 px / 400 |

Les deux polices sont sous licence OFL et s'embarquent en `woff2` dans le
binaire, comme aujourd'hui. Rien ne se charge depuis Internet.

## Espaces, rayons, contrôles

| Élément | Valeur |
| --- | --- |
| Grille d'espacement | voir « Jetons » |
| Marge de page | 28 px haut et bas, 32 px côtés |
| Carte | rayon 14, trait 1 px, padding 20 |
| Contrôle (bouton, champ, sélecteur) | hauteur 36, rayon 8 ; petit : 30, rayon 6 |
| Pastille d'état | hauteur 24, rayon 999, point 6 px ; petite (`small`) : 18, texte 11 px, point 5 px, pour un pied de tuile ou le titre d'une ligne de liste, sans les faire grandir |
| Barre latérale | 232 px, item 34 px de haut, rayon 8 |
| Sous 860 px | barre latérale en tiroir (280 px au plus, derrière un voile `--scrim`), en-tête de 56 px ; contrôle 44, petit 40 ; marge de page 20 / 16 |
| Icônes | trait 1,6 ; 16 px en ligne, 18 px dans le graphe |
| Ombres | aucune sur les cartes ; `0 1px 2px` sur boutons secondaires et items actifs ; portée sur menus et info-bulles |

## Gabarits d'écran

| Gabarit | Pour | Structure |
| --- | --- | --- |
| Liste | Machines, Services, Disponibilité, Tâches, Alertes, Journal | En-tête (titre, état en une phrase, une action principale) · onglets · filtres · une carte de lignes |
| Fiche | Une machine, un service, une sonde, une tâche | En-tête · verdict · bande de chiffres sur une rangée · onglets · cartes |
| Réglages | Paramètres, Sauvegardes | Colonne de 880 · une section = une étiquette, une phrase, une carte |
| Création | Tout ajout | Fenêtre à son adresse · essentiels visibles, le reste sous « Réglages » |

## Composants

- **Barre latérale** : marque en haut, 24 px plus haut que le premier item
  (« Vue d'ensemble » ne la touche pas), sections « Vue » et « Administration »,
  compteurs en mono à droite (rouge quand il y a une alerte), en bas le
  commutateur clair/sombre puis le compte.
- **Type de machine** (`MachineKind`) : partout où une machine est listée, une
  pastille `small` sans point (Matériel, VM, LXC, VPS) ; dans un menu
  déroulant, le mot en discret après le nom (`SelectOption.hint`). Un type
  **inconnu** reste neutre mais ne se tait pas : « Type inconnu » avec, à côté,
  le lien du geste qui le résout, et la cause en info-bulle.
- **En-tête de page** : titre, sous-titre d'une phrase, actions à droite. Une
  seule action principale par écran. La vue d'ensemble n'a pas de sous-titre
  tant qu'elle montre des machines : la tuile Machines dit déjà le compte.
- **Onglets** : un lien par onglet, le courant souligné. Quand la barre déborde
  (un téléphone), un fondu au bord cache ce qui reste hors de vue : à droite
  tant que la fin n'est pas atteinte, à gauche une fois défilée, par
  `mask-image` ; l'onglet courant est amené dans la vue au chargement. Rien ne
  change quand tout tient.
- **Menu déroulant** (`Select`, `EnumSelect`, `MachineSelect`) : jamais de
  `<select>` natif, dont la liste est dessinée par le navigateur et ne suit
  ni le thème ni cette page. Le déclencheur a la forme d'un contrôle (36 px,
  rayon 8, icône optionnelle, chevron à droite) ; dans un champ, il prend la
  largeur de la colonne et toute la boîte l'ouvre. Il montre toujours le
  libellé de la valeur reçue, l'invite discrète (« Choisir… ») quand aucune
  option ne la porte. La liste ouverte : surface, trait, rayon 10, ombre
  portée, option active en `--surface-2`, option choisie en 500 avec une
  coche d'accent ; sous le déclencheur, dessus s'il manque de place, jamais
  hors de la fenêtre ni coupée par une carte. Clavier : ↑ ↓ Début Fin,
  Entrée ou Espace choisit, Échap ferme et rend le focus, Tab ferme, une
  lettre saute à l'option qui commence par elle. **Au-delà de 8 options**,
  un champ de recherche en tête de liste, sans casse ni accent ; Début et Fin
  y restent au texte. Sous 860 px, 44 px pour le déclencheur et chaque
  option.
- **En-tête de machine** : sélecteur de machine, pastille d'état, métadonnées
  séparées par des points (IP, système, version d'agent, dernier signal), puis
  les onglets livrés : Résumé, Services, Disponibilité, Réseau,
  Journaux (un raccourci : un service par ligne, vers ses journaux) ; Sauvegardes
  et Réglages viendront avec leur écran. La fin de support du système, quand
  elle est activée, tient sur une ligne sous les métadonnées (pastille et
  phrase ; la phrase passe à la ligne sur un écran étroit, sans se couper) ;
  son détail est une carte sous l'historique.
- **Chiffre clé** : étiquette avec icône, valeur, jauge optionnelle, une ligne
  de contexte. Variante **compacte** (`Stat compact`, environ 60 px au lieu de
  125) : la valeur à 20 px, l'étiquette et le contexte l'un sous l'autre à sa
  droite, sans jauge. Pour une bande de chiffres en tête de page (la vue
  d'ensemble, les quatre chiffres d'une machine) ; une tuile qui porte une
  jauge garde la forme pleine. Avec `wideFoot`, le contexte passe sur toute la
  largeur sous le chiffre et l'étiquette (environ 66 px) : pour un contexte long.
  Une tuile compacte qui remplace une jauge garde sa couleur : le contexte passe
  en attention ou en danger aux mêmes seuils.
  Sur la vue d'ensemble, la tuile Alertes est la plus large et son contexte
  porte la plus urgente, tronquée, le texte entier en info-bulle. Le contexte
  d'une tuile qui dit un fait à traiter (« 2 à traiter », « 1 expire dans 5
  jours », « 1 non lue ») le dit en petite pastille au ton du fait ; ce
  qui va bien reste du texte neutre. Même règle pour l'échéance d'un
  certificat (pastille dès le seuil d'attention, texte discret avant) et le
  code de sortie d'une exécution (danger si non nul, neutre à 0).
- **Tableau** : pour ce qui est nombreux (conteneurs, tâches, exécutions,
  clés). En-têtes en étiquette de section, lignes de 44 px minimum, valeurs
  en mono. La ligne entière mène à la fiche (`RowLink` sur le nom : un vrai
  lien, Ctrl-clic compris ; survol en `--surface-2`) : plus de bouton
  « Ouvrir » en fin de ligne. Les actions secondaires vont dans un menu
  « … » juste après le nom, toujours visible, discret. Avec `fit`, chaque
  colonne prend la largeur de son contenu et le nom prend le reste : le vide
  ne s'étale plus entre les colonnes. Avec `top`, les cellules se calent en
  haut (une cellule porte une liste). Une ligne `row-section` coiffe un groupe
  (une grappe, une machine) sur fond `--surface-2`.
- **Tuile d'objet** (`Tile` dans une `TileGrid`) : pour ce qui est peu
  nombreux et riche en état (machines, services déclarés, pages de statut).
  Une tête facultative (`head`) : fond pointillé, le dessin de l'objet
  (`Glyph`) au centre, le type en haut à gauche, l'état en haut à droite.
  Sans tête : icône, nom (14 px / 600), menu « … » à droite, dessous la ligne
  et la pastille d'état. Puis deux à quatre faits (étiquette discrète, valeur
  en mono), deux jauges au plus, un pied d'une ligne (`foot`). Toute la tuile
  mène à la fiche (le lien du nom s'étire sur elle) ; survol par le trait
  appuyé, jamais d'ombre ; padding 16. Un objet qui demande l'opérateur
  (`attention`) prend deux colonnes, une sur un téléphone. La grille met
  autant de tuiles de 250 px au moins que la largeur en tient, sans étirer
  deux tuiles sur tout l'écran ; une seule colonne sur un téléphone. Elle se
  termine au besoin par la tuile « Ajouter » (`add`) : bord pointillé, le
  geste, une phrase. Là où tuiles et tableau ont tous deux du sens, une
  bascule (`ViewToggle`, icônes grille et liste) les échange ; Machines y
  ajoute la carte du réseau (`offered`). Le choix est mémorisé par le
  navigateur, liste par liste ; une vue que la liste n'offre pas retombe sur
  son défaut. Une liste vide dit une phrase et son action principale sur une
  ligne (`EmptyLine`), pas une grande carte presque vide.
- **Dessin d'un objet** (`Glyph`) : un écran à trois lignes ; une VM en trait
  pointillé, un hôte doublé ; un point vert, orange, rouge ou gris. Le mot de
  l'état est sur la pastille voisine, jamais la couleur seule : le dessin se
  tait pour le lecteur d'écran.
- **En-tête d'objet** (`ObjectHead`) : le dessin, le nom (titre de page), la
  pastille d'état, dessous une ligne de faits (« VPS · Debian 12 · porte
  Kagu »), les actions à droite. Sans dessin ni pastille, c'est l'en-tête de
  page (`PageHead`, titre et sous-titre). La fiche d'une machine le pose par
  `MachineHead`, le sélecteur de machine en tête des actions : changer de
  machine garde l'onglet.
- **Fil** (`Breadcrumb`) : au-dessus de l'en-tête, en petit, des segments
  séparés d'un chevron ; un lien par niveau qui a une page, du texte sinon, le
  dernier est la page courante. Un niveau qui n'a qu'un élément n'y est pas
  (R-OBJ-10) : une machine dit « Machines › vps-1 », un invité « Machines ›
  pve › dns ».
- **Bande de faits** (`FactStrip`) : quatre chiffres clés compacts sur une
  rangée, deux par ligne sous 1100 px, un sur un téléphone. Sur la fiche
  d'une machine : Processeur, Mémoire, Disque, Droits ; la case Droits mène à
  son onglet. Une ligne dessous (`line`) porte un cinquième fait : le débit
  du réseau, reçu et émis.
- **Liste d'événements** : point d'état, fait en gras léger, contexte en
  dessous, moment à droite.
- **Verdict** : en tête de la page d'un objet, la pastille d'état et le fait
  en une phrase (« 4 échecs de suite depuis 09:50 »), ce qui le précise
  (« Dernière réussite : 09:48, il y a 5 min »), puis les métadonnées. Un état
  qui demande l'opérateur teinte la carte de son lavis ; les autres la
  laissent blanche. Posé sur la page d'une tâche ; les autres pages suivront.
- **Frise** : un segment de 8 px par exécution, de la plus ancienne à la plus
  récente, aux couleurs d'état ; elle dit la tendance avant la liste.
- **Carte repliable** : ce qui se règle une fois (l'installation d'une tâche,
  les empreintes et le suivi d'une image) se replie sous son en-tête, chevron
  à droite, et passe sous l'état. Ouverte et en premier tant que la chose
  reste à installer ; repliée ensuite.
- **Page de réglages** (Paramètres) : des sections ancrées, toutes dans la
  page, une colonne de 880 px au plus avec sa navigation à côté (collante
  au-dessus de 1100 px, une rangée d'onglets-ancres sous 1100 px, qui défile).
  L'ensemble se centre : le vide d'un grand écran se partage. Ancres sans
  accent (`#acces`, `#fin-de-support`).
  - **`SectionHead`** : l'étiquette de section en capitales, une phrase qui dit
    ce qu'on y règle, à droite l'état de la section (pastille) quand elle en
    a un. Une section = un `SectionHead` puis une seule `Card`.
  - **`SettingRow`** : l'étiquette et sa description (une ligne, discrète) à
    gauche, le contrôle à droite ; empilée sous 860 px, contrôles de 44 px. Le
    contrôle a la taille de sa valeur (`width` : `short` 104 px pour un
    pourcentage ou un port, `medium` 280 px, `wide` 360 px). `block` : le
    contrôle passe sous le texte, pour une note ou un bloc à copier. Les
    lignes, blocs (`SettingBlock`) et formulaires d'une carte s'empilent,
    séparés par un trait.
  - **Pied de carte** (`SettingFoot`) : à gauche ce qui se dit en passant
    (« Enregistré », la portée du réglage), à droite l'**unique bouton
    principal** de la section ; « Enregistrer » y reste désactivé tant que la
    saisie n'a pas bougé par rapport à ce que le serveur a gardé. Ce qui
    détruit ou ferme (désactiver l'accès) va à part, sous un trait, dans une
    **zone de danger** (`DangerZone`), en bouton `danger` secondaire.
  - **`ConfirmInline`** : la confirmation d'une action d'une ligne. Le bouton se
    replie en « question [Confirmer] [Annuler] » à sa place, le focus sur
    « Annuler », Échap annule et rend le focus au bouton. Employée sous
    Paramètres (désactiver l'accès, révoquer un jeton), sur la fiche
    d'un pare-feu, dans le bloc Proxmox d'une machine (gestes sur une VM) et
    pour lever un silence. Réservée aux gestes qui se défont, avec une question
    d'une phrase courte : plus longue, elle déborde de la ligne.
  - **`Modal`** : la fenêtre modale, un `<dialog>` natif. Le voile est
    `--scrim` avec un flou léger (`--scrim-blur`) ; un clic sur le voile ne
    ferme rien, Échap, la croix et « Annuler » ferment, et si la saisie a
    changé la question « Abandonner la saisie ? » passe d'abord. Chaque
    fenêtre garde son adresse : c'est une route fille de la page qui reste en
    fond (`/machines/nouvelle` sur la liste des machines).
  - **`ConfirmModal`** (et `ConfirmDialog`, sa fenêtre seule) : la confirmation
    d'un geste qui ne se défait pas, ou dont la question demande plus qu'une
    phrase (supprimer, régénérer un jeton, remplacer une clé, révoquer un
    agent). La boîte `DeletePlanDialog` en est la forme pour un plan de
    suppression, qu'il faut lire avant de confirmer. Plus aucune confirmation
    ne passe par `window.confirm`.
  - **`ActionButton`** : le bouton principal d'une page, un par en-tête. Il
    nomme la route d'API qu'il appelle ; si c'est un verbe du registre, la
    puce `MCP` le dit.
- **Menu « … »** (`MoreMenu`) : les actions secondaires d'un objet, hors de la
  ligne. Une action impossible **reste au menu, grisée, avec sa raison**
  (`hint`, en dessous) : elle ne se cache jamais, et choisir une entrée grisée
  ne fait rien.
- **Formulaire** (`ModalForm`) : une fenêtre à une seule étape (`Modal`), les
  champs puis l'erreur de l'écriture ; « Annuler » et l'action sont dans le
  pied, liés au formulaire (Entrée envoie). Tout ajout ou toute correction
  d'un objet s'ouvre ainsi, à son adresse, sur la page qui reste en fond.
  Un formulaire qui règle une valeur en place (Paramètres, le fil d'un
  incident) garde sa carte (`FormBody`, `SettingRow`).
  - **Aide de champ** : une ligne, ce qu'il faut savoir pour remplir, pas
    plus. Le détail, s'il sert vraiment, va dans le « ? » à côté de
    l'étiquette (`tip` de `Field`) : une info-bulle qui passe à la ligne, au
    clavier comme à la souris ; Échap la referme.
    L'aide reste sous le champ si elle évite une erreur de saisie (forme,
    borne, secret jamais réaffiché, effet qui efface) ; une explication
    (« facultatif », un exemple, ce que fait le choix) va dans le « ? ».
    Une clé `…_help` du catalogue ne dépasse pas 160 caractères (un test le
    tient) ; le reste va dans la clé `…_tip`.
  - **Gestes à faire ailleurs** (`Checklist`) : un texte d'aide qui énumère des
    gestes devient une liste à cocher, un geste par ligne : son titre (la
    case), une phrase, puis ce qui aide à le faire : un lien direct
    (`ExternalLink`, dans un autre onglet) et des valeurs à coller une à une
    (`CopyList`). Les cases sont un repère, rien ne les exige. Les libellés d'un
    autre produit s'écrivent tels qu'il les affiche. Un avertissement se dit en
    une phrase (`Note`).
- **Assistant** (`Wizard`) : la création d'un objet à plusieurs notions qui
  ne tiennent pas en un écran (service, pare-feu, machine). Toujours dans une
  `Modal` large ; pas pour une page de réglages (Paramètres) ni pour ce qui
  tient en un écran : il ajoute des clics là où tout tient à l'écran.
  - **Un écran d'abord** (U3, #450). Ce qui peut tenir en un écran n'est pas un
    assistant : une seule étape se rend en un formulaire, sans barre ni
    récapitulatif, avec l'action finale (« Créer »). Les champs sans lesquels
    rien n'existe sont à l'écran (un nom, une adresse) ; les réglages dont la
    valeur par défaut suffit sont repliés sous **« Réglages »**
    (`SettingsFold`), et le pli dit ces valeurs en clair, fermé : « HTTP depuis
    vps-lyon, chaque minute, 3 échecs avant l'alerte ». Un champ faux dans un
    pli fermé l'ouvre. Ce qui est contextuel (l'annonce publique d'un silence)
    reste à l'écran : une erreur ne se cache pas dans un pli. Gardent leurs
    étapes ceux qui ont un geste à faire ailleurs entre deux champs (pare-feu :
    les gestes dans OPNsense, puis la clé), une empreinte à confirmer avant
    d'écrire (pare-feu, hôte Proxmox), ou une commande à coller (machine).
  - **Barre d'étapes** : une pastille numérotée par étape ; la courante en
    encre pleine, avec son nom **en entier**, une étape faite cochée, à venir
    en discret. Les autres n'ont que leur pastille, leur titre complet en
    infobulle (`title`) et lu par les lecteurs d'écran : un libellé ne se
    coupe jamais, et le parcours e2e le vérifie sur chaque assistant. Sous 860 px,
    une ligne, « Étape 2 sur 4 » : le nom suit, en tête de la fenêtre.
  - **Une étape à l'écran**, son titre en tête de fenêtre (le focus y passe,
    il s'annonce). Précédent en secondaire, Suivant en principal, Annuler
    discret : une seule action principale. Entrée dans un champ vaut
    Suivant. Une étape en erreur retient : la note sous les champs dit
    pourquoi, et s'annonce. Le brouillon reste chez la page : rien ne se perd d'une étape
    à l'autre.
  - **Récapitulatif** en dernière étape : ce qui a été saisi, étape par
    étape, chacune avec « Modifier » ; puis l'action finale (« Déclarer »,
    « Créer »), la seule qui écrit. L'erreur du serveur s'y dit, sauf le
    refus d'un champ qu'une étape déclare (`refusals`) : il ramène à cette
    étape et s'y dit sous les champs. Revenu d'un
    « Modifier », Suivant devient « Revenir au récapitulatif ».
  - **En modification**, l'assistant s'ouvre sur le récapitulatif et chaque
    étape de la barre y mène ; un saut en avant valide les étapes franchies.
    Un écran unique s'ouvre sur ses champs.
  - **Une période se dit toujours pareil** (`describeEvery`) : « chaque
    minute », « toutes les 5 min », que le champ soit en secondes (sonde) ou en
    minutes (tâche).
- **Graphe réseau** : fond pointé, nœuds de 184 px (icône, nom, sous-titre
  mono, point d'état), arêtes orthogonales arrondies, groupes en pointillé,
  nœud « Internet » en noir, sélection par anneau d'accent, inspecteur de
  300 px à droite. Sur la vue d'ensemble, une version compacte sans zoom :
  nœuds de 148 px, un cadre en pointillé par machine, cadres empilés ou côte
  à côte selon la largeur (le rangement qui garde le plus grand texte dans
  240 px de haut), réduite pour tenir sur un écran de portable mais jamais
  sous 10 px de texte rendu.
- **Historique d'une machine** : quatre graphes d'aire de 120 px de haut (axes
  compris, texte de 11 px), sur une rangée au-dessus de 1280 px, deux en
  dessous, un sous 860 px ; l'axe du temps garde moins de repères quand le
  graphe est étroit. L'en-tête, les tuiles et l'historique tiennent sur un écran
  de portable (#141) ; l'agent et les ordres suivent dessous.
- **Info-bulle** : fond encre, texte 12 px, pour le détail qu'on ne veut pas à
  l'écran.
- **Puce d'état** (`StatusPill`) : le mot de l'état et son ton, reçus tels
  quels ; un ton inconnu reste neutre, jamais vert. Le mot seul, ni machine ni
  environnement à côté (R-OBJ-10).
- **Commande à copier** (`CommandLine`) : une ligne et son bouton ; ou la
  commande seule à l'écran et, d'un même « Copier », la commande puis le jeton
  (Ajouter une machine).
- **Choix et réglages** : le segment (`Choice`) pour un choix parmi quelques-uns ;
  l'interrupteur (`Toggle`, `role="switch"`) pour un réglage qui vaut dès qu'on
  le bascule, nommé par sa ligne ; la case (`Checkbox`), qui peut couvrir un
  ensemble (état indéterminé) ou n'avoir qu'un nom lu, seule sur sa ligne.

## Marque

Le produit s'appelle Kagu (décision de Lucas du 12 novembre 2026). Le nom, le
signe et leurs règles d'usage sont dans `branding/LISEZ-MOI.md` du dossier v2 ;
on ne les redessine pas.

| Élément | Dans le dépôt |
| --- | --- |
| Signe (le K huppé, `kagu-signe.svg`) | `Mark` (`web/src/components/Icon.tsx`), en `currentColor` |
| Favicon (la tuile noire, `kagu-favicon.svg`) | `web/public/favicon.svg`, et nulle part ailleurs |
| Mot-symbole | `Wordmark` : le nom en minuscules, Geist 600, encre, approche −0,02 em ; signe à gauche, 0,875 fois la taille du mot, écart 0,22 fois |

## Ton

- Français, phrases courtes, verbe d'abord : « Déclarer un service »,
  « Sauvegarder », « Redémarrer ».
- Une alerte dit le fait, puis la cause, puis ce qu'on peut faire.
- Les nombres se lisent en mono, les unités en discret. Pas d'emoji.

## Pile front

| Choix | Ce qu'il rapporte | Ce qu'il coûte |
| --- | --- | --- |
| Gabarits Go + HTMX + CSS à jetons (12 → 13 septembre) | Un seul binaire, pas de chaîne de build JS, CSP stricte | Le graphe réseau et le temps réel demandent du JS à la main ; pas de composants, pas d'état côté navigateur |
| **Go + React embarqué (retenu le 13 septembre)** | Composants, état côté navigateur, graphe et direct plus simples ; le serveur Go et ses composants restent tels quels | Une chaîne de build (Vite, Node en CI), un second langage, une API JSON à dessiner par écran |
| SvelteKit embarqué | Comme React, écarté | Un cadre de moins connu |
| AdonisJS + Inertia | Un seul langage partout, écarté | Le serveur Go à réécrire, les modules Go de Projet_M plus réutilisables |

Tranché le 12 septembre 2026 : Go + HTMX. **Revu le 13 septembre 2026 :
Go + React embarqué**, SCSS avec les jetons de ce document, un fichier de
style par composant, briques minimales (react, react-dom, react-router,
TypeScript strict, Vite). Le graphe reste à dessiner en SVG, côté navigateur
désormais. Les jetons, la typographie et les composants de ce document ne
changent pas : ils sont portés tels quels.

## Tranché le 12 septembre 2026

1. Pile front : Go + HTMX + CSS à jetons ; **remplacée le 13 septembre par
   Go + React embarqué, SCSS à jetons** (voir « Pile front »).
2. Accent : indigo `#5b5be6` (sombre `#7c7cf0`).
3. Nom affiché : « openCloud » ; **remplacé le 12 novembre par Kagu** (voir « Marque »).
4. Signe de la marque : piste A, le nuage ouvert ; **remplacé le 12 novembre
   par le K huppé** (voir « Marque »).

## Tranché le 11 novembre 2026

1. Les jetons couvrent l'espace, le rayon, la taille de texte, les hauteurs,
   l'empilement et le mouvement, plus seulement la couleur.
2. `--muted` passe à `#626a7c` (clair) et `#8b92a3` (sombre) : l'ancienne
   valeur faisait 3,5 à 3,9:1 en clair sur du texte de 11-12 px.
3. `--warn` passe à `#c98200` en clair (jauge à 3:1 sur une carte).
4. `--accent-ink` passe à `#101216` en sombre (le blanc faisait 3,5:1 sur
   l'accent sombre).
5. Cinq couleurs ajoutées : `--line-control`, `--accent-strong`, `--ok-ink`,
   `--warn-ink`, `--danger-ink`.

# PREP T06-30 — coller un .env ou un .env.example

Ticket : Forgejo `ldesfontaine/kagu#676`, `feat(web): coller un .env ou un
.env.example`. Fiche D3, rubrique 9 ligne 8 ; `ecarts-dossier.md` C-13 (le Go
suit la bibliothèque dotenv de Compose, les cas dorés tiennent le front contre
elle). Critère : dernier point de D3 §8 (R-D3-12). Règles : R-D3-12, R-SEC-8.
Tranché : QA-37 (la fenêtre est livrée ici, réutilisable ; « Un Compose » la
branche dans T13-07).

Branche de départ : `origin/dev` (`46b896ea`).

| Dépendance | État au départ | Ce qu'on en prend |
| --- | --- | --- |
| T06-29 (déclarée) | **préparée seulement** (`origin/orca/kagu-prept0629`, `750156ca`) | `VariableTable({ units, variables })`, les clés `variables.*`, l'onglet Variables et son bouton « Ajouter… » |
| T06-24 (par T06-29) | préparée seulement (`origin/orca/kagu-prept0624`, `bff3eae9`) | `service_variables` (`birth`, `help`), `variables` dans le corps de `service.declare`, `ServiceVariable`/`useServiceVariables`, la route `…/variables`, `MaxVariableHelp = 200` |
| T06-08 (par T06-24) | préparée seulement (`origin/orca/kagu-prept0608`, `38cbcab8`) | `UnitDefinition.Env`, colonne `service_units.env`, `ServiceUnit.env` côté front |
| T06-17 (par T06-24) | préparée seulement (`origin/orca/kagu-prept0617`, `069a441b`) | la lecture dotenv sortie d'`envSecrets` (`envEntries`, nom proposé), `shape.EnvName`, la garde `TestOneDefinition_TheEnvFileIsReadOnce` |
| T06-25 (**non déclarée**, E5) | préparée seulement (`origin/orca/kagu-prept0625`, `254f620a`) | `variables: {"NOM": "valeur"}` dans le corps du déploiement, l'écriture `NOM='valeur'` dans le `.env` |
| T06-28 (**non déclarée**, E5) | **pas même préparée** | le banc de la valeur témoin : relevé de toutes les tables, agent de test qui écrit le `.env` |
| T06-13 (**non déclarée**, E4) | préparée seulement (`origin/orca/kagu-prept0613`, `cb301c57`) | « Nouveau service › Une image » et « Plus de réglages » (`NewServiceImage.tsx` proposé) |

Ce document, les cas dorés et les tests ne contiennent **aucun code de
production**.

## 1. Règles et fonction canonique

Les noms sont des propositions ; les tests et les ponts les citent.

| Règle | Fonction canonique (proposée) | Test qui la porte |
| --- | --- | --- |
| R-SEC-8 — le navigateur lit un `.env` comme Compose | `readDotenv(text): { ok: true, entries } \| { ok: false }` dans `web/src/lib/dotenv.ts` ; chaque entrée : `name`, `value`, `help`, `group` (`setting`/`secret`), `nameAllowed` (P1) | `TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases` (`web/src/lib/dotenv.test.ts`, **ferme le ticket**) |
| R-SEC-8 / C-13 — une seule lecture Go, la référence | la lecture sortie d'`envSecrets` par T06-17 (`envEntries`, `internal/edge/agent/docker.go`) ; aucune seconde | `TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases` (`internal/edge/agent/docker_test.go`, **ferme le ticket**) ; `TestOneDefinition_TheEnvFileIsReadOnce` (T06-17) |
| D3 §5 — le nom tient le motif de D1, sinon la ligne est refusée dans l'aperçu | côté serveur `shape.EnvName` ; côté écran le même motif, tenu par les cas dorés (`browser: "refused"`) (P1) | `TestR_SEC_8_TheBrowserRefusesExactlyTheNamesTheServerRefuses` (agent) |
| R-D3-12 — groupe proposé, aide des commentaires | `readDotenv` : valeur vide ou nom qui contient `PASSWORD`, `PASSWD`, `SECRET`, `KEY`, `TOKEN` (casse ignorée) → `secret` ; lignes `#` contiguës au-dessus, jointes par une espace, 200 caractères (P4) | « le groupe proposé… », « l'aide vient des commentaires… », `TestR_D3_12 : le .env.example de D3 §3` (`dotenv.test.ts`) |
| R-D3-12 — ce qui part, et où | `pasteChanges(lines): { settings, settingHelp, secrets, secretValues }` dans `dotenv.ts` (P3) : `settings`/`settingHelp` → `env`/`env_help` de l'unité choisie ; `secrets` → `variables` de `service.declare` ; `secretValues` (saisis, non vides) → `variables` du déploiement (T06-25) | `TestR_D3_12 : aucune valeur de secret hors de secretValues` et ses quatre voisins (`dotenv.test.ts`) |
| R-D3-12 — l'aperçu | `VariableTable`, propriété `preview: { lines, onMove, onBirth }` (P2) | `TestR_D3_12_ThePreviewOfTheExampleShowsSettingsAndSecretNames` et six voisins (`web/src/components/VariableTable.preview.test.tsx`) |
| R-D3-12 — aucune requête avant « Appliquer », rien de gardé | `PasteEnvModal({ onApply, onClose, … })` (`web/src/components/`, nom proposé, P3) : `Modal` + `Textarea` + `VariableTable preview` ; **aucune API** ; « Appliquer » appelle `onApply`, la page envoie | `TestR_D3_12 : la fenêtre n'envoie rien, la page applique` et trois voisins (`PasteEnvModal.test.tsx`) |
| R-D3-12 — l'aide d'un réglage en base | `UnitDefinition.EnvHelp map[string]string` ; `validate.go` : 200 caractères, une ligne, sans contrôle, clé présente dans `env` de la même unité ; refus `directory.env_help_invalid` (P6) ; colonne `service_units.env_help` | `TestR_D3_12_TheHelpOfASettingIsKeptBesideItsValue`, `TestR_D3_12_AHelpHoldsItsBounds` (`internal/domain/directory`) ; `TestMigrationEnvHelp_AUnitHasAnEmptyHelpObject` (`internal/edge/store`) |
| R-D3-12 / R-SEC-1 — aucune valeur de secret en base | rien de nouveau : la déclaration n'a pas de champ pour elle (T06-24), le déploiement la scelle (T06-25) | `TestR_D3_12_APastedEnvIsReadInTheBrowserAndNoSecretValueReachesTheBase` (`internal/edge/server`, **ferme le ticket**), `TestR_D3_12_ADeclarationNeverCarriesASecretValue` |

## 2. Découpage en étapes

| # | Étape | Fichiers | Tests qui passent au vert |
| --- | --- | --- | --- |
| 0 | Attendre T06-29 (donc T06-24, T06-08, T06-17), T06-25 et T06-28 (E5). Rebaser ; relire `envEntries`, `shape.EnvName`, `UnitDefinition.Env`, `ServiceDefinition.Variables`, le corps `variables` du déploiement, le banc de T06-28 ; recaler les `fichier:ligne` de ce document | — | — |
| 1 | Agent : réécrire les deux ponts de `internal/edge/agent/dotenv_golden_prep_test.go` (`readEnvLikeCompose` → `envEntries` mis en carte ; `envNameAllowed` → `shape.EnvName`), retirer les `t.Skip`, puis supprimer le fichier. `TestEnvSecrets_ReadsLikeCompose` lit `testdata/dotenv/essai-compose.env` au lieu de sa chaîne (P18). Aucun code de production attendu | `internal/edge/agent/dotenv_golden_prep_test.go`, `docker_test.go` | `TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases`, `TestR_SEC_8_TheBrowserRefusesExactlyTheNamesTheServerRefuses` (agent) |
| 2 | Migration `migrations/0NN_env_help.sql` : `ALTER TABLE service_units ADD COLUMN env_help TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(env_help) AND json_type(env_help) = 'object')` (patron `053_agent_rights_until.sql:6`). Numéro à la PR. Version dans `schema_test.go` | `migrations/`, `internal/edge/store/schema_test.go` | `TestMigrationEnvHelp_AUnitHasAnEmptyHelpObject` |
| 3 | Annuaire : `UnitDefinition.EnvHelp`, `Unit.EnvHelp` ; bornes dans `validate.go` (P6) ; `ErrEnvHelpInvalid = refusal.Invalid("directory.env_help_invalid", …)` ; `Classify` juge le champ (P13). Store : `rewriteUnits` (`internal/edge/store/directory_units.go:21`) et la lecture écrivent/lisent `env_help`. Réécrire puis supprimer `internal/domain/directory/env_help_prep_test.go` | `internal/domain/directory/directory.go`, `validate.go`, `classify.go` ; `internal/edge/store/directory_units.go`, `directory.go` | `TestR_D3_12_TheHelpOfASettingIsKeptBesideItsValue`, `TestR_D3_12_AHelpHoldsItsBounds`, `TestClassify_EveryFieldIsJudged`, `TestSchema_EveryTableAndColumnIsUsedByTheStore` |
| 4 | Route : `unitRequest.EnvHelp` (`json:"env_help"`) et `unitJSON.EnvHelp` (`internal/edge/server/api_directory.go:171`) ; dorés `declared_service(s).golden.json` (`-update` après lecture) ; `web/src/api/directory.ts` (`ServiceUnit.env_help`), `contract.test.ts`. Réécrire puis supprimer `internal/edge/server/paste_env_prep_test.go` sur le banc de T06-28 | `api_directory.go`, `testdata/*.golden.json`, `web/src/api/directory.ts` | `TestR_D3_12_APastedEnvIsReadInTheBrowserAndNoSecretValueReachesTheBase`, `TestR_D3_12_ADeclarationNeverCarriesASecretValue` |
| 5 | `web/src/lib/dotenv.ts` : `readDotenv`, `pasteChanges`. Suivre la bibliothèque, pas la fiche (§4 cas dorés, E3) ; **ne jamais appeler `String.prototype.trim()` sur un nom ou une valeur** : il ôte `\uFEFF` (BOM) et les espaces Unicode que Compose refuse ou garde (cas `refuse-bom`) ; n'ôter que `[ \t]` (et `\r` en fin de ligne) | `web/src/lib/dotenv.ts` (nouveau) | les 13 tests de `dotenv.test.ts` |
| 6 | Catalogues : clés de §4 « Libellés » (P5), `fr.toml` et `en.toml`, section `[variables]` de T06-29 | `internal/kit/lang/fr.toml`, `en.toml` | « fr.toml / en.toml porte chaque clé… », « fr : Coller un .env… » |
| 7 | `VariableTable` : propriété `preview` (une variante est une propriété) : deux groupes, une ligne par entrée ; réglage = nom, valeur, aide, geste « vers Secrets » ; secret = nom, aide, choix `birth_typed`/`birth_generated`, `paste_value_kept` si une valeur saisie est collée (jamais la valeur), geste « vers Réglages » ; nom refusé = nom + `paste_name_refused`, sans valeur ni geste ; `paste_clash` si le nom est dans l'autre groupe du service (P2). Montrer l'aperçu dans `VisualSystem.tsx` | `web/src/components/VariableTable.tsx`, `pages/VisualSystem.tsx` | les 7 tests de `VariableTable.preview.test.tsx` |
| 8 | `PasteEnvModal` : `Modal` (`dirty` dès qu'un texte est là), `Textarea` mono (`autoComplete="off"`, `spellCheck={false}`, comme `DeployCard.tsx:155-164`), lecture à chaque saisie, refus `paste_refused` si `ok: false`, aperçu, `paste_apply` et `paste_apply_deploy` (seulement si `secretValues` n'est pas vide) → `onApply(changes, deploy)`. Le texte vit dans l'état de la fenêtre, rien d'autre ; démontée, il disparaît. Dans `VisualSystem.tsx` aussi | `web/src/components/PasteEnvModal.tsx` (nouveau, hors liste du ticket, E6) | les 4 tests du source de `PasteEnvModal.test.tsx` |
| 9 | Onglet Variables : « Ajouter… » › `variables.paste` ouvre la fenêtre ; `onApply` : la déclaration (`service.declare`, session : `env` et `env_help` fusionnés dans l'unité choisie, `variables` complétées, P11, P12) puis, si demandé, le déploiement avec `variables: secretValues` (P14) | `web/src/pages/DeclaredService.tsx` | « la même fenêtre dans l'onglet Variables et dans Nouveau service » (moitié) |
| 10 | « Nouveau service › Une image » : même fenêtre sous « Plus de réglages » › Variables ; `onApply` remplit le formulaire (réglages dans `env` de l'unité, noms de secrets), garde `secretValues` dans l'état de la page jusqu'à « Déployer » (P15) | `web/src/pages/services/ServiceWizard.tsx` **ou** `NewServiceImage.tsx` (E4) | la seconde moitié du même test |
| 11 | `docs/projet/22-fonctionnement.md` : « Comment la fiche d'un service se lit » (`:4057`) — « Coller un .env », lu dans le navigateur, ce qui part et où ; « Ce qui est stocké » (`:121`) — `service_units.env_help`, jamais une valeur | doc | — |

Un seul commit à la fin (`feat(web): coller un .env ou un .env.example`).

## 3. Réutilise / Étend / Nouveau

| Genre | Quoi | Où |
| --- | --- | --- |
| Réutilise | la lecture dotenv de l'agent, seule lecture Go ; le test des cas dorés l'appelle | aujourd'hui dans `envSecrets` (`internal/edge/agent/docker.go:654`, appel `:676`) ; sortie par T06-17 |
| Réutilise | les 15 lignes de `TestEnvSecrets_ReadsLikeCompose` (`docker_test.go:861`) | devenues `testdata/dotenv/essai-compose.env` |
| Réutilise | `Modal`, `ModalCancel`, `dirty` | `web/src/components/Modal.tsx:35`, `:22` |
| Réutilise | `Textarea` mono | `web/src/components/Field.tsx:51` ; réglages de la zone : `DeployCard.tsx:155-164` |
| Réutilise | le motif du nom | `shape.EnvName` (T06-17 / T06-08) |
| Réutilise | la borne d'une aide, 200 | `directory.MaxVariableHelp` (T06-24, étape 2) : la même constante pour `env_help` |
| Réutilise | le patron d'une colonne JSON objet | `migrations/053_agent_rights_until.sql:6` |
| Réutilise | le patron de test de migration par sujet | `origin/orca/kagu-prept0608`, `internal/edge/store/migration_unit_fields_test.go` |
| Réutilise | le chargement d'un module absent (`import()` calculé) et `import.meta.glob(…, { query: "?raw" })` | `VariableTable.test.tsx` (T06-29) ; `web/src/api/parity.test.ts:10` |
| Étend | `VariableTable` (T06-29) | propriété `preview` |
| Étend | `UnitDefinition`, `rewriteUnits`, `unitRequest` | `internal/domain/directory/directory.go`, `internal/edge/store/directory_units.go:21`, `internal/edge/server/api_directory.go:171` |
| Nouveau | `web/src/lib/dotenv.ts` | `rg -n 'dotenv' web/src` → rien (hors ce PREP) ; `rg -n 'parseDotenv\|readDotenv\|\.env\.example' internal cmd web/src` → rien |
| Nouveau | `service_units.env_help` | `rg -n 'env_help\|EnvHelp' internal cmd web/src` → la clé `deploy.env_help` (`fr.toml:3935`, `DeployCard.tsx:154`), une phrase, pas une colonne |
| Nouveau | `PasteEnvModal` | `rg -n 'PasteEnv\|paste' web/src/components` → rien ; dossier `06-interface.md:177` (« la fenêtre est un `Modal` ») |
| Nouveau | `testdata/dotenv/` (racine) | `ls testdata` → absent |

## 4. Tests écrits

### Cas dorés `testdata/dotenv/`

Douze paires `<cas>.env` / `<cas>.json`. Le `.json` dit `refused` (Compose
refuse le fichier) et, dans l'ordre de première apparition, chaque variable
`{name, value}` lue par la bibliothèque, plus `browser: "refused"` quand le nom
sort du motif de D1. **Les valeurs ont été produites par
`dotenv.UnmarshalBytesWithLookup` (compose-go v2.17.0, environnement vide,
comme `docker.go:674-676`)**, par un programme jetable non commité, jamais
écrites à la main. `TestDotenvGoldens_EnvSecretsMasksEveryGoldenValue` le
vérifie déjà par `envSecrets`.

| Cas | Ce qu'il tient |
| --- | --- |
| `essai-compose` | les 15 lignes de l'essai (C-5) : ` #` coupe, tabulation + `#` garde, guillemets, multiligne, `${A}`, `export` |
| `exemple-d3` | le `.env.example` de D3 §3 |
| `guillemets` | `\n`, `\t`, `\$`, `\\` entre doubles ; rien entre simples ; `$$` ; espaces autour du `=` ; `"y"#c` |
| `interpolation` | `${A}`, `$A`, `:-`, `-`, `:+`, `+`, `:?` posé, non posé → vide, défini plus bas → vide, multiligne interpolée |
| `commentaires` | aide sur lignes `#`, lignes vides, `KEY= # rien` → `# rien`, `KEY=#debut`, `KEY: valeur`, CRLF, `NAME_ONLY` (absent), nom répété (le dernier gagne) |
| `noms` | minuscules (Ghost), `_` en tête, 64 caractères ; refusés par le navigateur : `A.B`, `a-b`, `1A`, 65 caractères |
| `refuse-*` (6) | guillemet non fermé, ligne sans `=` avec espace, `${X:?…}` non posé, gabarit `${ A }`, `export` seul, BOM en tête |

### Tests

| Fichier | Test | État aujourd'hui | Pourquoi |
| --- | --- | --- | --- |
| `internal/edge/agent/docker_test.go` | `TestR_SEC_8_TheBrowserReaderAgreesWithComposeOnTheGoldenCases` | **sauté** | pont `readEnvLikeCompose` (T06-17) |
| idem | `TestR_SEC_8_TheBrowserRefusesExactlyTheNamesTheServerRefuses` | **sauté** | pont `envNameAllowed` (`shape.EnvName`) |
| idem | `TestDotenvGoldens_EveryCaseHoldsItsShape`, `TestDotenvGoldens_EnvSecretsMasksEveryGoldenValue` | **verts** | tiennent les fichiers ; une valeur faussée les fait rougir (éprouvé) |
| `internal/edge/agent/dotenv_golden_prep_test.go` | ponts `readEnvLikeCompose`, `envNameAllowed` | — | **à supprimer** à l'étape 1 |
| `internal/edge/store/migration_env_help_test.go` | `TestMigrationEnvHelp_AUnitHasAnEmptyHelpObject` | **rouge** | aucune migration `*_env_help.sql` |
| `internal/domain/directory/env_help_test.go` | `TestR_D3_12_TheHelpOfASettingIsKeptBesideItsValue`, `TestR_D3_12_AHelpHoldsItsBounds` (2 acceptés, 8 refusés) | **sautés** | ponts `withPastedSettings`, `pastedHelpOf` |
| `internal/domain/directory/env_help_prep_test.go` | ponts | — | **à supprimer** à l'étape 3 ; noms distincts de T06-08/24/29 |
| `internal/edge/server/paste_env_test.go` | `TestR_D3_12_APastedEnvIsReadInTheBrowserAndNoSecretValueReachesTheBase` | **rouge** | `PUT` → 400 `bad_json` (`env`, `env_help`, `variables` inconnus, `api.go:60`) ; ensuite ponts `everyTableText`, `machineEnvAfter` (T06-28) |
| idem | `TestR_D3_12_ADeclarationNeverCarriesASecretValue` | **rouge** | moitié « aide d'un secret » : 400 au lieu de 422 `directory.env_help_invalid` ; la moitié « valeur à côté du nom » passe déjà, pour une raison trop large (tout champ est inconnu) |
| `internal/edge/server/paste_env_prep_test.go` | ponts | — | **à supprimer** à l'étape 4 |
| `web/src/lib/dotenv.test.ts` | `TestR_SEC_8_…` et 11 autres | **sautés** (12) | `dotenv.ts` absent (`import()` calculé) |
| idem | « chaque .env a son .json… » | **vert** | lit les cas dorés par `import.meta.glob` |
| `web/src/components/VariableTable.preview.test.tsx` | `TestR_D3_12_ThePreviewOfTheExampleShowsSettingsAndSecretNames` et 6 autres | **sautés** (7) | `VariableTable.tsx` absent (T06-29) |
| `web/src/components/PasteEnvModal.test.tsx` | 4 tests du source | **sautés** | `PasteEnvModal.tsx` absent |
| idem | 3 tests des catalogues | **rouges** | clés `variables.paste*` absentes |

Éprouvé : un `dotenv.ts` jetable (~150 lignes, suivant la bibliothèque) fait
passer les 13 tests de `dotenv.test.ts` ; deux mutations (couper aussi après
une tabulation ; retirer `KEY` des noms secrets) les font rougir. Un
`VariableTable.tsx` jetable fait passer les 7 tests de l'aperçu ; montrer la
valeur d'un secret en fait rougir deux. Les deux fichiers ont été supprimés.
Le piège `trim()`/BOM (étape 5) vient de cet essai.

Tests de sécurité (négatifs) : la valeur témoin de `STRIPE_SECRET_KEY` hors
de la déclaration, des réponses, de la liste des ordres, de la route des
variables, de l'audit et de toute table ; une déclaration qui porte `value`
à côté d'un nom : 400 ; une valeur glissée en aide d'un nom absent d'`env` :
422 ; une aide à retour à la ligne (`Adresse\nDB_PASSWORD=fuite`), à
caractère de contrôle, à `\r`, de 201 caractères : refusée ; la lecture ne
fait aucune requête ni ne touche au stockage (globaux espionnés) ; la fenêtre
n'importe aucune API ; un secret « tiré » n'envoie pas la valeur collée ; une
ligne au nom refusé n'est appliquée nulle part ; le commentaire de fin de
ligne et le texte collé ne partent pas ; une valeur ou une aide hostile
(`<img onerror>`, `<script>`) reste du texte.

### Libellés proposés (P5)

`variables.paste` (« Coller un .env »), `paste_title`, `paste_label`,
`paste_notice` (lu dans ce navigateur, rien ne part avant « Appliquer »),
`paste_refused`, `paste_apply`, `paste_apply_deploy`, `paste_to_settings`,
`paste_to_secrets`, `paste_name_refused`, `paste_clash`, `paste_value_kept`,
`birth_typed`, `birth_generated` (ces deux-là sont aussi au P3 de T06-29).

### Tests existants à adapter

| Test | Pourquoi |
| --- | --- |
| « en tête, variables.intro et un seul bouton Ajouter » (`VariableTable.test.tsx`, T06-29) | exige l'absence de `variables.paste` : « Ajouter… » ouvre maintenant trois choix (06 §4.6) ; la clé paraît dans le menu, pas comme bouton |
| `TestEnvSecrets_ReadsLikeCompose` (`docker_test.go:861`) | lit `essai-compose.env` (P18) |
| `TestClassify_EveryFieldIsJudged` (`internal/domain/directory/classify_test.go`) | `EnvHelp` à juger (P13) |
| `TestSchema_EveryTableAndColumnIsUsedByTheStore`, liste des versions (`schema_test.go`) | colonne et migration nouvelles |
| `TestDirectoryAPI_ReadsMatchGoldenFiles`, `declared_service(s).golden.json`, `contract.test.ts` | `env_help` dans la lecture d'une unité |
| `componentsAbsentFromShowcase` (`web/src/components/composition.test.ts:209`) | `PasteEnvModal` exporté : le montrer dans `VisualSystem.tsx` |
| `bareTagCeilings` (`composition.test.ts`) | la fenêtre et l'aperçu composent `Table`, `Button`, `Field` ; aucune balise de base |
| `TestCatalog_EveryKeyHasAReader` (server) | chaque clé `variables.paste*` a un lecteur |
| captures (`make captures`) | l'onglet Variables gagne un choix ; une capture de la fenêtre avec l'exemple de §3 |

## 5. Points ouverts (à Lucas)

| N° | Point | Options | Coût / ce que ça rapporte |
| --- | --- | --- | --- |
| P1 | Le motif du nom côté écran (« une règle, un côté ») | (a) une copie TS du motif, tenue par les cas dorés (`browser: "refused"` jugé contre `shape.EnvName` par le test Go) ; (b) le serveur rend le motif (une route, ou dans la page) | (a) : une copie, mais tenue par un test qui rougit si elles divergent ; rien ne part au serveur ; (b) : une seule écriture, une route de plus pour une regex |
| P2 | Propriétés de `preview` | `{ lines, onMove, onBirth }`, le conflit (`paste_clash`) calculé par le composant à partir de `units`/`variables` qu'il reçoit déjà ; ou une liste `clashes` passée par la page | dans le composant : aucun calcul dans la page ; mais c'est R-D3-6 vu par l'écran (le serveur rejuge à « Appliquer », 422) |
| P3 | Où vivent la fenêtre et `pasteChanges` | `PasteEnvModal.tsx` (composant, sans API) et `pasteChanges` dans `dotenv.ts` ; ou `web/src/lib/pasteEnv.ts` à part | le ticket ne nomme ni l'un ni l'autre (E6) ; dans `dotenv.ts` : une maison pour « ce que vaut un .env collé » ; à part : `dotenv.ts` ne fait que lire |
| P4 | « Le nom sent le secret », à la lettre | `contient` (le ticket) : `MONKEY`, `KEYCLOAK_URL`, `PUBLIC_KEY`, `TOKEN_URL` deviennent secrets ; ou un mot entier entre `_` | à la lettre (les tests) : trop de secrets, jamais trop peu, on change d'un clic ; mot entier : moins de faux secrets, mais `APIKEY` et `DBPASSWORD` passeraient en réglages visibles |
| P5 | Clés des libellés | la liste de §4 | renommer = une ligne de test |
| P6 | Bornes d'`env_help` | 200 caractères, une ligne, sans contrôle, clé d'`env` de la même unité, vide refusé ; refus `directory.env_help_invalid` ; ou nettoyer par `internal/kit/untrusted` au lieu de refuser | refuser : le navigateur ne doit envoyer que du propre ; nettoyer : un `.env` collé n'échoue jamais pour une aide. T06-24 P10 pose la même question pour `service_variables.help` : une seule réponse pour les deux |
| P7 | Les lectures surprenantes de Compose, que l'écran suit | `KEY= # à remplir` donne la valeur `# à remplir` (un réglage !) ; `KEY: valeur` est admis ; une ligne `NAME_ONLY` est ignorée ; `${X:-d}` et voisins interpolés ; ou certaines marquées `browser: "refused"` dans le cas doré | suivre Compose (les cas dorés aujourd'hui) : l'aperçu montre ce que la machine lirait ; marquer refusé : moins de surprise à l'écran, mais l'écran et la machine divergent pour ces lignes |
| P8 | Un texte que Compose refuse | refusé entier (`paste_refused`, avec le numéro de ligne) ; ou les lignes lisibles gardées | entier (les tests) : comme Compose, rien d'ambigu ; partiel : plus doux, mais une lecture que la bibliothèque n'a jamais faite |
| P9 | Un nom répété | une ligne, la dernière valeur (Compose), à la place de la première ; ou les deux, la première signalée | une ligne (les tests) ; rien ne dit à l'écran qu'une valeur a été écrasée |
| P10 | Taille du texte collé | aucune borne ; ou `agentwire.MaxSecretBytes` (64 Kio, `order.go:67`) ; et `MaxVariables` (64, T06-24) au-delà de quoi « Appliquer » échoue | sans borne : un collage énorme fige l'onglet ; avec : un refus de plus à libeller |
| P11 | L'unité qui reçoit les réglages | la première unité ; ou l'unité « principale » (aucune notion dans le code) ; un choix dans l'aperçu s'il y en a plusieurs (D3 §5) | D3 dit « l'unité principale » sans la définir |
| P12 | Fusion à « Appliquer » | les réglages collés remplacent les mêmes noms et gardent les autres ; les secrets s'ajoutent (nom déjà déclaré : aide mise à jour, jamais doublé) ; un conflit bloque « Appliquer » jusqu'au clic qui le lève | bloquer : pas de 422 après coup ; laisser partir : le serveur répond `directory.variable_name_clash` |
| P13 | Niveau d'un changement d'aide par jeton (`Classify`) | 1 (métadonnée, comme déclarer un nom) ; ou 2 (comme la valeur d'un réglage, R-D3-11) | un jeton n'atteint pas « Coller » (R-D3-4), mais il peut écrire `env_help` par `service.declare` |
| P14 | « Appliquer et déployer » = deux requêtes | déclaration puis déploiement ; ou une route qui fait les deux | deux : rien de nouveau côté serveur, mais si le déploiement échoue, la déclaration reste et les valeurs sont perdues (« ressaisir », D3 §6) |
| P15 | « Nouveau service » : l'aperçu remplit le formulaire | réglages dans `env` de l'unité ; noms de secrets dans les variables ; valeurs gardées dans l'état de la page jusqu'à « Déployer » | dépend de ce que T06-13 met sous « Plus de réglages » (son P10) et de son « Déployer » (son E7) |
| P16 | « Aucune requête avant Appliquer » en test | structurel (la fenêtre n'a pas d'API, `onApply`) + fonctions pures + globaux espionnés (les tests) ; ou un parcours Playwright qui compte les requêtes (`page.on("request")`) | vitest n'a pas de DOM (ni jsdom ni testing-library dans `web/package.json`) ; un parcours e2e rouge arrêterait `make e2e` pour tout le monde, il n'est donc pas écrit ici |
| P17 | La valeur collée d'un secret dans la page | dans l'état React de la fenêtre puis de la page, jusqu'à l'envoi ; « Appliquer » seul l'oublie | D3 §3 le dit ; l'écran ne la montre jamais, même masquée |
| P18 | `TestEnvSecrets_ReadsLikeCompose` | lit `essai-compose.env` (une source) ; ou garde sa chaîne | le ticket dit que ses cas « deviennent les premiers fichiers » ; deux copies divergeraient |

## 6. Écarts ticket / dossier / code (non tranchés)

| N° | Écart |
| --- | --- |
| E1 | Le ticket cite la lecture dotenv à `internal/edge/agent/docker.go:602-608` ; sur `46b896ea`, `envSecrets` est à `:654`, l'appel à la bibliothèque à `:676` (PREP-T06-17 le notait déjà). `docker_test.go:812-855` tombe dans `TestR_D3_9` (`:797`) ; les 15 lignes sont `TestEnvSecrets_ReadsLikeCompose` (`:861`). |
| E2 | `DeployCard.tsx:115-166` (sur `2f9afd5`) : sur `46b896ea`, `DeployDialog` est à `:117-167` (fonction `:121`) ; `deploy.env_help` est à `fr.toml:3935` (le ticket : `:3556`). T06-27 retire ce champ ; ce ticket n'y touche pas. |
| E3 | D3 §5 décrit la lecture par trois règles (` #` coupe, guillemets ôtés, `export`) ; la bibliothèque fait plus et autrement : tabulation + `#` gardé, multiligne, interpolation à défauts, `:` comme `=`, `KEY= # x` → `# x`, `$$`. C-13 fait foi ; les cas dorés le montrent (P7). |
| E4 | « Nouveau service » : le ticket nomme `ServiceWizard.tsx` ; PREP-T06-13 propose `NewServiceImage.tsx` et réduit `ServiceWizard` à l'édition. T06-13 n'est pas une dépendance déclarée. Le test accepte l'un ou l'autre, une seule fois. |
| E5 | Dépendances non déclarées : T06-25 (le corps `variables` du déploiement, sans quoi « Appliquer et déployer » n'a rien où mettre les valeurs) et T06-28 (le banc que le test qui ferme cite), qui n'a **aucune** préparation. T06-24, T06-08, T06-17 viennent par T06-29. |
| E6 | Fichiers absents de la liste du ticket mais nécessaires : `web/src/components/PasteEnvModal.tsx` (+ test), `VariableTable.preview.test.tsx`, `pages/VisualSystem.tsx`, `web/src/api/directory.ts`, `internal/edge/server/api_directory.go` (le champ de la route), `internal/edge/store/directory_units.go`, `internal/domain/directory/validate.go`/`classify.go`, `schema_test.go`, les dorés du serveur. |
| E7 | `12-tickets.md:303` dit encore « Coller un .env aussi dans … « Un Compose » » ; QA-37 (cité au ticket) l'a renvoyé à T13-07. `06-interface.md:177` et `:347` le nomment encore dans « Un Compose ». |
| E8 | « Test qui ferme » : « le test de composant … (aucune requête avant Appliquer) » ; sans DOM dans vitest, il est tenu par la forme (P16), pas par un clic. |
| E9 | D3 §5 dit que les cas dorés sont « lus par le test d'`envSecrets` » ; après T06-17, la lecture est la fonction sortie, qu'`envSecrets` appelle : le test l'appelle elle (le ticket le dit). |
| E10 | 14-essais E06-36 : « aucune requête ne porte `abc` » dans « Nouveau service » après « Appliquer » ; vrai tant qu'on ne déploie pas, puisque la valeur part avec « Déployer » (D1). |

## 7. Commandes

```sh
export TMPDIR=/home/orca/tmp-kagu-prept0630
go vet ./internal/edge/agent/ ./internal/edge/server/ ./internal/edge/store/ ./internal/domain/directory/
go test -count=1 -run 'TestR_SEC_8|TestDotenvGoldens' -v ./internal/edge/agent/
go test -count=1 -run 'TestR_D3_12' -v ./internal/domain/directory/ ./internal/edge/server/
go test -count=1 -run 'TestMigrationEnvHelp' ./internal/edge/store/
(cd web && npx vitest run src/lib/dotenv.test.ts src/components/VariableTable.preview.test.tsx src/components/PasteEnvModal.test.tsx && npx tsc --noEmit)
```

Le `web/` du worktree n'a pas de `node_modules` : lien vers un autre
worktree au `package-lock.json` identique, **retiré avant tout test Go**
(sinon `TestProductNameIsNotALiteral` le parcourt) et avant le commit.

Pas de `make ci` dans cette préparation.

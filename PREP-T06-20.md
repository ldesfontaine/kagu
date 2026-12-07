# PREP T06-20 — commandes d'avant déploiement et migrates_on_start

Ticket : Forgejo `ldesfontaine/kagu#666`, `feat(deploy): commandes d'avant
déploiement et migrates_on_start`. Fiche D2, rubrique 9 ligne 5, et sous le
tableau : `first_start` vient avec cette PR. Critères de la rubrique 8
retenus : « Avec une commande d'avant et une santé mauvaise : aucun retour
automatique, `awaiting_decision`… `migrates_on_start` » ; « Un jeton qui
appelle `service.keep`, ou `service.revert` sur un service qui attend une
décision, reçoit `202`… » ; R-D2-15 ; la sortie d'une commande ratée est
écrite ici (sa forme `untrusted` est rejouée par T11-02). Ajout ARB-19 :
`manifest.warn_command` pour `pre_deploy` et `first_start`.

Branche de départ : `origin/dev` (`936e7521`). **Rien de la chaîne n'est
fusionné** : T06-19 (`PREP-T06-19.md`, `origin/orca/kagu-prept0619`)
n'est que préparé, comme T06-16, T06-17, T06-18 dont il dépend, et T06-10,
T06-15 (E4). `service_releases`, `deploy.Release`, `Revert`, le filet sur
tout redéploiement, `ReleaseTimeline`, `manifest.KeyWarnCommand`
n'existent pas. Les noms repris ici sont ceux de ces PREP ; relire chaque
`fichier:ligne` après leur fusion.

Ce document et les tests ne contiennent **aucun code de production**.

## 1. Règles et fonction canonique

Forme retenue par les tests (E1, P1) : `pre_deploy` **par unité** (une
liste de commandes, chacune une liste d'arguments), `first_start` **sur le
service** (une unité, une commande), `migrates_on_start` **par unité**.
Dans l'ordre (proposé) :

```json
"pre_deploy":        [{"unit": "app", "command": ["php", "occ", "upgrade"]}],
"migrates_on_start": ["app"],
"first_start":       {"unit": "app", "command": ["php", "occ", "maintenance:install"]}
```

Dans l'annuaire (noms Go proposés) : `UnitDefinition.PreDeploy [][]string`,
`UnitDefinition.MigratesOnStart bool`, `ServiceDefinition.FirstStart`
(`{Unit, Command}`), `Service.FirstStartDone bool`.

| Règle | Fonction canonique (proposée) | Test qui la porte |
| --- | --- | --- |
| R-D2-6 — les commandes d'avant tournent dans le conteneur de la nouvelle image, avant `up` ; une qui échoue arrête tout | Agent : `composeRunner.Run(ctx, dir, project, unit string, command []string)`, implémentée par `execCompose.Run` (`docker compose … -p <projet> run --rm <unité> <arguments>`, `c.env()`, 10 min) ; `dockerTools.runPreDeploy` appelée par `safeUpdate` (et `writeAndUp`) **après** `writeFiles`, **avant** `Up` ; échec : `restoreFiles`, marqueur retiré, `pre_deploy_failed`, sortie par `redactLines`/`envSecrets` | `TestR_D2_6_AFailedPreDeployStopsBeforeUp` (**ferme le ticket**), `…_TheCommandsRunInOrderAndTheFirstFailureStops`, `…_ACommandIsAListOfArgumentsNeverAShell`, `TestExecCompose_RunPassesTheCommandAsArguments` (agent) |
| R-D2-5 / R-VIE-4 — avec `pre_deploy` ou `migrates_on_start`, santé mauvaise : pas de retour, `unhealthy_kept`, version `awaiting_decision` | Agent : le marqueur gagne `KeepOnFailure` (nom à prendre), posé par `armRollback` quand l'ordre porte l'un ou l'autre ; `settleUpdate` (`service_update.go:421`) rend `unhealthy_kept` avec le journal, sans `restoreAndUp`. Serveur : `deploy.LifeAfter` → `awaiting_decision` ; `ReleaseStateOf` (T06-16) → `awaiting_decision` ; la déclaration n'est pas réécrite | `TestR_D2_5_PreDeployOrMigratesOnStartNeverGoesBackAlone` (**ferme le ticket**), `…_AnAgentRestartInTheWindowDoesNotGoBackAloneEither`, `…_TheOneOffContainerOfACommandIsNeverJudged` (agent) ; `TestR_D2_5_UnhealthyKeptAwaitsADecisionAndKeepsTheDeclaration`, `TestR_VIE_4_NoOrderFollowsAnUnhealthyKeptReport`, `TestLifeAfter_ADecisionAwaitsAPerson` (deploy) ; `TestR_VIE_4_AwaitingDecisionAsksAPerson` (server) |
| D2 §5 — un nouveau déploiement clôt une `awaiting_decision` : `failed`, `abandoned` | dans la transaction d'`InsertRun` qui écrit la version `pending` (T06-16 étape 3) | `TestR_D2_5_ANewDeploymentAbandonsTheDecision` (deploy) |
| R-D1-12 — `migrates_on_start` se déclare par unité | `directory.UnitDefinition.MigratesOnStart`, gardé en base, recopié dans l'instantané (`SnapshotOf`, T06-16) ; `send` (`service.go:285`) le met dans l'ordre | `TestR_D1_12_MigratesOnStartIsDeclaredPerUnit` (deploy) |
| R-A4-12 — `service.keep` niveau 2 ; `service.revert` niveau 2 quand la dernière version attend | `service.keep` au registre (`internal/gesture/verb/directory.go`), niveau 2, sans corps, sans ordre ; `service.revert` borné (`Bounded`), le serveur juge chaque requête d'un jeton dans `boundedVerb` (P5) ; la demande est `verbrequest` (`askDeclaration`/`submitRequest`), rien d'autre | `TestR_A4_12_KeepAndRevertFromAwaitingDecisionAreLevelTwo` (server, **ferme le ticket**), `…_ARevertWithoutADecisionIsNoRequest` (server), `TestR_A4_12_RevertIsJudgedPerRequest`, `TestServiceKeep_IsInTheRegistryAtLevelTwo` (verb) |
| `service.keep` — garder la version qui attend : elle devient `active`, l'ancienne `superseded`, vie `running` | `deploy.Service.Keep(ctx, serviceID)` ; écriture en une transaction du store (T06-16) ; `refusal` si rien n'attend | `TestKeep_APersonKeepsWhatAwaitsAndNothingIsSent` (server) |
| R-D2-15 — `first_start` une fois, après le premier démarrage sain ; jamais au redéploiement ni au retour ; « Réessayer » la rejoue | Serveur : `send` met `first_start` dans l'ordre **tant que** `FirstStartDone` est faux et que ce n'est pas un retour ; la réussite du run qui la portait pose `first_start_done` (P7) par `Directory.SetFirstStartDone` (nom à prendre). Agent : la lance après le verdict sain (P4), `first_start_failed` sinon | `TestR_D2_15_FirstStartRunsOnceAfterTheFirstHealthyStart` (deploy, **ferme le ticket**), `…_AFailedFirstStartIsReplayedByRetry`, `…_NoFirstStartIsSentWhenNoneIsDeclared` (deploy) ; `TestR_D2_15_TheAgentRunsFirstStartAfterHealthOnly` (agent) |
| R-D2-3 (E8 de T06-19) — un retour ne lance pas les commandes d'avant | `Revert` (T06-19) passe à `send` un ordre sans `pre_deploy` ni `first_start` | `TestR_D2_3_ARevertNeverRunsPreDeploy` (deploy) |
| Bornes (D2 §5) — 4 commandes par unité, 16 arguments de 256 octets ; unité du service ; ni vide, ni octet nul | une définition des bornes dans `agentwire` (famille `wire`, que `directory` importe) : `agentwire.CheckUnitCommands` (nom à prendre), appelée par `directory/validate.go` et par `readDockerOrder` (`docker.go:166`) | `TestCommands_AtTheBoundsAreKeptAsDeclared`, `TestCommands_OutOfBoundsAreRefused` (directory) ; `TestPreDeploy_AnOrderOutOfBoundsIsRefused` (agent) |
| R-D1-15 (T06-15) — par jeton, ces champs sont de niveau 2 | rien à écrire : `directory.Classify` ne garde sûrs que `Version` et `Digest` ; il faut seulement qu'il compare les nouveaux champs | `TestR_D1_15_CommandsAreNeverSafeByToken` (directory) ; `TestClassify_EveryFieldIsJudged` (existant) |
| R-C1-11 (ARB-19) — `manifest.warn_command` pour `pre_deploy`, `first_start` ajoutés ou changés | `(*builder).commandWarnings` (`plan_warnings.go`, à côté de `newRegistryWarnings`), né avec T06-10 pour `command`/`entrypoint`/`health.test` ; ce ticket y ajoute les deux champs | `TestR_C1_11_PreDeployAndFirstStartRaiseTheCommandSignal`, `TestManifest_CommandsSurviveARoundTrip` (manifest) |
| R-VIE-4 (écran) — bandeaux `service.no_auto_rollback`, `service.decision_data`, boutons `release.keep`, `service.revert_to` | `ReleaseTimeline` (T06-16, T06-19) | `R-VIE-4 : une version qui attend une décision demande à une personne` et deux autres dans `web/src/components/ReleaseTimeline.decision.test.tsx` ; `TestR_VIE_4_TheDecisionIsWritten` (lang) |

## 2. Découpage en étapes

| # | Étape | Fichiers | Tests qui passent au vert |
| --- | --- | --- | --- |
| 1 | Migration `0NN_pre_deploy.sql` (numéro pris à la PR) : `service_units.pre_deploy TEXT NOT NULL DEFAULT '[]'`, `service_units.migrates_on_start INTEGER NOT NULL DEFAULT 0 CHECK (… IN (0,1))`, `declared_services.first_start TEXT NOT NULL DEFAULT ''` (P17), `declared_services.first_start_done INTEGER … DEFAULT 0` (1 pour un service géré déjà en marche, `04-modele-donnees.md:260`), `service_releases.pre_deploy_ran` (table de T06-16). `schema_test.go` | migration, `internal/edge/store/` | — |
| 2 | Le protocole : `agentwire.UnitCommand{Unit, Command}`, `DockerParams.PreDeploy`, `MigratesOnStart`, `FirstStart` (JSON de §1) ; bornes en constantes (`MaxPreDeployCommands = 4`, `MaxCommandArguments = 16`, `MaxCommandArgumentBytes = 256`) et leur juge, une fois ; raisons `ReasonPreDeployFailed`, `ReasonUnhealthyKept`, `ReasonFirstStartFailed` (`order.go`) ; numéro de `docker.deploy` (P3) | `internal/wire/agentwire/deploy.go`, `order.go`, `registry.go` | — |
| 3 | L'annuaire : les champs, `Definition()`, l'écriture et la lecture du store, le juge des bornes (étape 2) dans `validate.go`, ses refus (`refusal`) ; `SetFirstStartDone`. `changeField` de `classify_test.go:198` apprend les nouvelles sortes | `internal/domain/directory/`, `internal/edge/store/` | `TestCommands_*`, `TestR_D1_15_CommandsAreNeverSafeByToken`, `TestClassify_EveryFieldIsJudged` |
| 4 | L'agent, les commandes : `composeRunner.Run` ; `execCompose.Run` à côté d'`Up` (`docker.go:809`) : même programme, même `--project-directory`/`-f`/`-p`, `c.env()` (`:787`), `run --rm <unité>` puis la liste, délai de 10 min (constante comme `composeUpTimeout`, `:41`) ; `fakeCompose.Run` (`docker_test.go:50`). `readDockerOrder` (`:166`) juge les champs (étape 2) | `internal/edge/agent/docker.go` | `TestExecCompose_RunPassesTheCommandAsArguments`, `TestPreDeploy_AnOrderOutOfBoundsIsRefused` |
| 5 | L'agent, le déroulé : dans `safeUpdate` (`service_update.go:562`) après `writeFiles`, chaque commande dans l'ordre ; échec → `restoreFiles`, marqueur retiré, `pre_deploy_failed` (état `failed`, pas `refused`), sortie masquée. Le marqueur garde « ne pas revenir » (validé par `validate`) ; `settleUpdate` (`:421`) rend alors `unhealthy_kept` avec `journalOf`, sans `restoreAndUp`, à l'ordre comme à la reprise. `first_start` : après le verdict sain (P4), sortie masquée, `first_start_failed` sans retirer le dossier. Retirer `pre_deploy_prep_test.go` (garder `withCommands` sans le pont JSON) | `internal/edge/agent/service_update.go`, `docker.go` | tous les `TestR_D2_5_*`, `TestR_D2_6_*`, `TestR_D2_15_TheAgentRunsFirstStartAfterHealthOnly` |
| 6 | Le serveur, l'ordre : `send` met `pre_deploy`, `migrates_on_start` et (`FirstStartDone` faux) `first_start` ; `Revert` (T06-19) ni `pre_deploy` ni `first_start` ; brouillon de version `PreDeployRan`. `LifeAfter` (`service.go:372`) : `unhealthy_kept` → `awaiting_decision`, `first_start_failed` → `failed`. Clôture (T06-16 étape 4) : `unhealthy_kept` → version `awaiting_decision`, déclaration gardée (T06-18 ne réécrit que sur `rolled_back_version`/`rollback_failed`) ; run réussi qui portait `first_start` → `SetFirstStartDone` ; nouvelle version → l'`awaiting_decision` passe `failed`/`abandoned`. `Keep`. Réécrire les ponts de `decision_prep_test.go`, puis le supprimer | `internal/domain/deploy/service.go`, `release.go` (T06-16), `internal/edge/store/service_releases.go` (T06-16) | tous les tests de `decision_test.go` |
| 7 | Les verbes : `service.keep` (niveau 2, `Token: true`, `Audit: audit.ServiceKeep` nouveau) ; `service.revert` `Bounded` (P5). Clés `api_token.verb_service_keep`, `…_text` | `internal/gesture/verb/directory.go`, `internal/kit/audit/event.go` | `TestServiceKeep_*`, `TestR_A4_12_RevertIsJudgedPerRequest`, `TestRegistry_ThreeListsAgree` |
| 8 | L'API : route `POST /api/directory/services/{id}/actions/keep` (`routes.go`, `testdata/routes.txt`) ; `Deployer` (`api_deploy.go:97`) gagne `Keep` ; `boundedVerb` (`api_token_declare.go:28`) **panique** pour tout autre verbe que `service.declare` : en faire une table par verbe (déclaration → `runsSomethingNew` ; retour → la dernière version attend-elle ?) | `internal/edge/server/` | `TestR_A4_12_*`, `TestR_VIE_4_AwaitingDecisionAsksAPerson`, `TestKeep_*` |
| 9 | Le fichier d'apply : lecture (`unit.pre_deploy`, `unit.migrates_on_start`, `service.first_start`), export, apply ; `manifest.warn_command` (si T06-10 ne l'a pas posé) et ses deux champs ; adapter `plan_warnings_test.go:112` et `:296` | `internal/view/manifest/` | `TestR_C1_11_PreDeployAndFirstStartRaiseTheCommandSignal`, `TestManifest_CommandsSurviveARoundTrip` ; E05-04 rejoué |
| 10 | Catalogues et étapes : `service.no_auto_rollback`, `service.decision_data`, `release.keep` (P11), `service.revert_to` (aussi demandée par T06-19), `step.first_start` (par `step.Define`, après `step.health` de T06-17 ; golden des libellés), `manifest.warn_command`, `action.reason_pre_deploy_failed`, `…_unhealthy_kept`, `…_first_start_failed`, les clés du verbe | `internal/kit/lang/*.toml`, `internal/kit/step/keys.go`, `testdata/labels.golden.json` | `TestR_VIE_4_TheDecisionIsWritten`, `TestFrontend_UsesOnlyKnownKeys` |
| 11 | Front : `keepService(id)` dans `web/src/api/directory.ts` ; dans `ReleaseTimeline`, quand la dernière version attend : les deux bandeaux, `release.keep` et `service.revert_to` (vers l'active) ; une version en échec montre sa raison par `reasonText`. Remplacer l'`import()` calculé du test par un import ordinaire, retirer le test `PREP T06-20 : …` | `web/src/api/directory.ts`, `web/src/components/ReleaseTimeline.tsx` | `ReleaseTimeline.decision.test.tsx` (4) |
| 12 | `docs/projet/22-fonctionnement.md` : « Le retour de version d'un service » (commandes d'avant, `awaiting_decision`, « Garder »), « Comment un service se déploie » (`run --rm`, 10 min, sortie masquée, premier démarrage) ; « Ce qui est stocké » (les colonnes de l'étape 1) | doc | — |

Un seul commit à la fin (`feat(deploy): commandes d'avant déploiement et migrates_on_start`).

## 3. Réutilise / Étend / Nouveau

Relu à `936e7521`.

| Genre | Quoi | Où |
| --- | --- | --- |
| Étend | `composeRunner`, `execCompose` : `Run` à côté d'`Up` | `internal/edge/agent/docker.go:95-100`, `Up` `:809` (le ticket dit `:731`), `env()` `:787` (le ticket dit `:709`) |
| Réutilise | `projectContainers` et `IsOneOff` : le conteneur jetable hors du jugement | `service_update.go:294` (le ticket dit `:288`), `internal/kit/dockerapi/containers.go:54` (le ticket dit `:53`) |
| Étend | `settleUpdate` : juger sans revenir | `service_update.go:421` (le ticket dit `:415`) |
| Étend | `armRollback`, `updateMarker.validate` : le marqueur garde « ne pas revenir » | `service_update.go:214`, `:114` |
| Réutilise | `restoreFiles` : remettre la version d'avant quand une commande échoue (rien n'a tourné) | `service_update.go:263` |
| Réutilise | `redactLines`, `envSecrets`, `envOf`, `journalOf` | `docker.go:733` (le ticket dit `:655`), `:653` (le ticket dit `:583`), `:629` ; `service_update.go:516` |
| Réutilise | `readDockerOrder` + `StrictDecode` : un agent qui ne connaît pas les champs refuse l'ordre (`bad_order`) | `docker.go:166`, `internal/wire/agentwire/registry.go:243` |
| Réutilise | `deploy.LifeAfter`, seul juge de la vie | `internal/domain/deploy/service.go:372` |
| Réutilise | `send`, seul chemin vers l'ordre | `service.go:285` |
| Réutilise | la demande à confirmer : `verbrequest`, `askConfirmation`, `submitRequest` | `internal/gesture/verbrequest/service.go:84`, `internal/edge/server/api_verb_requests.go:51` |
| Étend | `boundedVerb` : une table par verbe borné | `internal/edge/server/api_token_declare.go:28-31` |
| Réutilise | `directory.Classify` : tout champ hors `Version`/`Digest` est de niveau 2 par jeton | `internal/domain/directory/classify.go:29` |
| Réutilise | la version, sa clôture, `ReleaseStateOf`, `Releases` | `PREP-T06-16.md` §1, §2 |
| Réutilise | le filet sur tout redéploiement (sans lui, l'agent ne juge pas et `unhealthy_kept` ne peut pas arriver) | `PREP-T06-18.md` §2 étape 2 |
| Réutilise | `Revert` | `PREP-T06-19.md` §1 |
| Réutilise | `commandWarnings` / `KeyWarnCommand` | `PREP-T06-10.md` §1 (ligne R-C1-11) |
| Nouveau | les champs `pre_deploy`, `migrates_on_start`, `first_start`, `first_start_done` | `rg -n 'pre_deploy\|PreDeploy\|migrates_on_start\|MigratesOnStart\|first_start\|FirstStart' internal cmd web/src` (hors tests) → rien |
| Nouveau | les raisons `unhealthy_kept`, `pre_deploy_failed`, `first_start_failed` | `rg -n 'unhealthy_kept\|pre_deploy_failed' internal cmd web/src` (hors tests) → rien |
| Nouveau | les bornes d'une commande | `rg -n 'MaxArg\|MaxCommand' internal` → rien ; `restic/command.go:59` et `kit/rollback/guard.go:58` ont des `Args` sans borne de cette forme |
| Nouveau | `service.keep`, `audit.ServiceKeep` | `rg -n 'service\.keep\|ServiceKeep' internal web/src` (hors tests) → rien |

## 4. Tests écrits

| Fichier | Test | État aujourd'hui | Pourquoi |
| --- | --- | --- | --- |
| `internal/edge/agent/pre_deploy_test.go` | `TestR_D2_6_*` (3), `TestR_D2_5_PreDeployOrMigratesOnStart…` (2 cas), `…_AnAgentRestartInTheWindow…`, `TestPreDeploy_AnOrderOutOfBoundsIsRefused` (13 cas + bornes), `TestR_D2_15_TheAgentRunsFirstStartAfterHealthOnly` (3 cas) | **sautés** | pont `withOrderFields` : `DockerParams` n'a pas les champs |
| idem | `TestExecCompose_RunPassesTheCommandAsArguments` | **rouge** | `execCompose.Run` manque (lu par assertion d'interface) |
| idem | `…NeverGoesBackAlone/neither`, `TestR_D2_5_TheOneOffContainerOfACommandIsNeverJudged`, `…FirstStart…/a redeployment without first_start runs none` | **verts** | gardes : doivent le rester |
| `internal/edge/agent/pre_deploy_prep_test.go` | `unitCommandRunner`, `commandCompose` (faux Compose qui note les commandes), `withOrderFields`, `unitCommand`, `mustMarshal` | — | **à reprendre** aux étapes 4-5 : `unitCommandRunner` disparaît (c'est `composeRunner`), `withOrderFields` devient une affectation |
| `internal/edge/server/api_decision_test.go` | `TestR_A4_12_KeepAndRevertFromAwaitingDecisionAreLevelTwo`, `…_ARevertWithoutADecisionIsNoRequest` | **rouges** | `service.keep` absent du registre |
| idem | `TestR_VIE_4_AwaitingDecisionAsksAPerson` | **rouge** | `unhealthy_kept` laisse la vie `running` |
| idem | `TestKeep_APersonKeepsWhatAwaitsAndNothingIsSent` | **rouge** | route absente (404) |
| `internal/domain/deploy/decision_test.go` | `TestR_D2_15_*` (2), `TestR_D2_5_*` (2), `TestR_VIE_4_NoOrderFollows…`, `TestR_D2_3_ARevertNeverRunsPreDeploy`, `TestR_D1_12_…` | **sautés** | ponts `withDeclared`, `firstStartDone`, `decisionReleasesOf` (T06-16), `revert` (T06-19) |
| idem | `TestLifeAfter_ADecisionAwaitsAPerson` | **rouge** | `LifeAfter` ignore les trois raisons |
| idem | `TestR_D2_15_NoFirstStartIsSentWhenNoneIsDeclared` | **vert** | garde |
| `internal/domain/deploy/decision_bench_test.go` | banc réel (base, annuaire, machine capable du filet, action, déploiement) | — | noms `decision…` : ne croisent ni `release…`/`operator()` (T06-16), ni `net…`/`asLucas` (T06-18), ni `revert…`/`asRevertOperator`/`reverter` (T06-19) |
| `internal/domain/deploy/decision_prep_test.go` | ponts `withDeclared`, `firstStart`, `firstStartDone`, `decisionReleasesOf`, `decisionReverter`/`revert` | — | **à supprimer** à l'étape 6 |
| `internal/domain/directory/commands_test.go` | `TestCommands_AtTheBoundsAreKeptAsDeclared`, `…_OutOfBoundsAreRefused` (9 cas, création et modification), `TestR_D1_15_CommandsAreNeverSafeByToken` (3) | **sautés** | pont `commandsOf` (en tête du fichier, à réécrire en affectations) |
| `internal/gesture/verb/decision_test.go` | `TestServiceKeep_IsInTheRegistryAtLevelTwo` | **rouge** | verbe absent |
| idem | `TestR_A4_12_RevertIsJudgedPerRequest` | **sauté** | `service.revert` vient de T06-19 |
| `internal/view/manifest/plan_commands_test.go` | `TestR_C1_11_PreDeployAndFirstStartRaiseTheCommandSignal` (2), `TestManifest_CommandsSurviveARoundTrip` | **sautés** | la lecture refuse les champs (`manifest.unknown_key`) |
| `internal/kit/lang/decision_test.go` | `TestR_VIE_4_TheDecisionIsWritten` | **rouge** | onze clés absentes |
| `web/src/components/ReleaseTimeline.decision.test.tsx` | `R-VIE-4 : …`, `sans décision en attente, rien n'est demandé`, `R-D2-6 : …` | **sautés** | composant absent |
| idem | `PREP T06-20 : ReleaseTimeline existe` | **rouge** | dit ce qui manque ; à retirer à l'étape 11 |

Vérifications faites puis défaites (rien ne reste) : les champs posés un
instant dans `agentwire.DockerParams` puis dans `directory` (sans code) : les
ponts s'activent et chaque test rougit avec son message (aucun ne saute, ni
ne panique) ; le cas « aux bornes » de l'agent passe. Le test du front passé
contre un `ReleaseTimeline.tsx` jetable : 4 verts, puis le fichier retiré.

Tests de sécurité (négatifs) : une commande ratée ne lance jamais `up` et
laisse l'ancienne description ; la sortie est masquée (`[.env]`) ; une
liste d'arguments passe telle quelle, un élément par argument, sans shell ni
interpolation (`$(id)`, `;`, `${…}`, `--entrypoint=sh` en tête) ; le vrai
`execCompose` fixe `-p` avant `run --rm`, rien ne s'intercale entre l'unité
et la commande, l'environnement est remplacé ; l'agent ne revient pas seul,
même après un redémarrage dans la fenêtre ; le conteneur jetable n'est
jamais jugé ; l'ordre hors bornes (5 commandes, 17 arguments, 257 octets,
vide, octet nul, unité inconnue, `../app`, `--volume=…`, doublon) est
refusé `bad_order` ; la déclaration hors bornes n'écrit rien (création et
modification) ; un jeton ne tranche jamais (202, une demande, aucun ordre,
vie inchangée) ; un `keep` sans décision en attente est refusé sans ordre ;
`first_start` ne tourne pas sur un service malsain, ni au redéploiement, ni
au retour ; un retour ne porte pas `pre_deploy` ; aucun lien hors de
l'écran de décision.

### Tests existants à adapter

| Test | Pourquoi |
| --- | --- |
| `internal/edge/server` `TestFrontend_UsesOnlyKnownKeys` | **rouge dès ce PREP** : il lit `ReleaseTimeline.decision.test.tsx` et y trouve `service.no_auto_rollback` (et les autres) absentes. Vert à l'étape 10 |
| `internal/edge/agent/docker_test.go:50` (`fakeCompose`) | gagne `Run` quand `composeRunner` le porte |
| `internal/edge/agent/service_update_test.go:466` (`TestMarker_JudgesWhatItReads`) | un cas si le marqueur gagne un champ |
| `internal/domain/directory/classify_test.go:195` (`changeField`) | apprend `[][]string`, `bool`, la commande du service ; sinon `TestClassify_EveryFieldIsJudged` s'arrête (vu) |
| `internal/view/manifest/plan_warnings_test.go:112` (`…FieldsNotReadYetAreRefusedNotSilent`) | son cas `pre_deploy` passe : le retirer |
| `internal/view/manifest/plan_warnings_test.go:296` (`…SignalsFollowTheFieldsTheFileReads`) | `unit.pre_deploy` reste, `unit.first_start` devient `service.first_start` (E1) ; le signal passe dans `born` |
| T06-19 `internal/gesture/verb/revert_test.go` (`TestServiceRevert_IsInTheRegistryAtLevelOne`) | exige `!revert.Bounded` : contraire à P5 (a) |
| `internal/edge/server` `TestRegistry_ThreeListsAgree`, `TestCatalog_EveryKeyHasAReader`, `routes_test.go:473` (`testdata/routes.txt`) | le verbe, l'action d'audit, la route, les clés |
| `internal/kit/step` golden des libellés | `step.first_start` |
| `internal/edge/store/schema_test.go:117` | la version de la migration |
| T06-16 `TestR_D2_7_*` (purge) | une `awaiting_decision` vraie à poser au lieu de l'écrire à la main (son E8) |

## 5. Points ouverts (à Lucas)

| N° | Point | Options | Coût / ce que ça rapporte |
| --- | --- | --- | --- |
| P1 | Où vit `pre_deploy` (E1) | (a) par unité, une liste de commandes (D2 §5, 04, test existant) ; (b) sur le service, chaque commande nommant son unité (le ticket) | (a) l'unité est implicite, le fichier d'apply l'a déjà prévu (`unit.pre_deploy`) ; l'ordre entre unités suit celui des unités. (b) un ordre libre entre unités, un champ de plus par commande. **Les tests suivent (a)** dans l'annuaire et le fichier, et une liste à plat `{unit, command}` dans l'ordre |
| P2 | `docker compose run` et les dépendances (`depends_on`) | `run --rm` tel quel ; ou `--no-deps` | tel quel : au premier déploiement, Compose démarre la base pour la migration ; mais sur un redéploiement qui change aussi l'image de la base, il peut la recréer **avant** `up`, sous l'ancienne application. `--no-deps` : rien n'est recréé, mais une commande d'avant au premier déploiement ne trouve pas sa base. Le test du vrai Compose n'exige que `run`, `--rm`, `-p` et la liste après l'unité |
| P3 | Un agent qui ne connaît pas les champs | `docker.deploy` passe au numéro 3 (`AtRevision`, R-B2-8) : refus avant envoi `deploy.agent_too_old`, aucune version ; ou rien | sans numéro, `StrictDecode` fait refuser l'ordre `bad_order` par l'ancien agent (sûr, mais une version `refused` de plus et une raison obscure) ; avec, le refus est clair et rien ne s'écrit. Seulement pour un service qui porte un des champs ? |
| P4 | `first_start` « après le premier démarrage sain » : `docker.deploy` ne juge pas la santé (`writeAndUp`, `docker.go:534` ; `readDockerOrder` refuse le filet sur un premier déploiement, `service_update_test.go:499`) | (a) une fenêtre de santé dans l'ordre du premier déploiement quand il porte `first_start` (le filet sans retour) ; (b) toujours juger le premier déploiement (R-D2-11 en a besoin aussi) ; (c) `first_start` par un ordre à part, après un rapport sain | (a) le minimum, mais deux sortes de premier déploiement ; (b) un premier déploiement plus long (jusqu'à 5 min) ; (c) un genre d'ordre et un droit de plus. Le test d'agent n'exige que « après sain, jamais sinon » |
| P5 | Comment `service.revert` passe au niveau 2 (R-A4-12) | (a) `Bounded`, et `boundedVerb` devient une table par verbe ; (b) un champ du registre qui dit « niveau 2 selon l'état » | (a) un seul mécanisme, que R-D2-13 (T06-22) réutilise pour la différence d'images ; mais `Bounded` disait « ce qui se défait » ; (b) un mot de plus dans `Verb`. **Les tests suivent (a)** |
| P6 | `service.keep` : ordre et audit | aucun ordre (la version tourne déjà), action d'audit `service.keep` ; ou un `docker.update` sans changement | sans ordre : rien sur la machine, mais `Order` vide pour un verbe de déploiement ; avec : un ordre inutile, une version de plus |
| P7 | D'où le serveur sait que `first_start` a réussi | (a) la réussite du run dont l'ordre la portait ; (b) l'étape `step.first_start` cochée (T06-17) ; (c) un champ du rapport `deploy` (T06-17) | (a) rien de neuf dans le protocole, mais un run réussi = premier démarrage fait ; (b)/(c) dit explicitement. **Les tests suivent (a)** |
| P8 | La vie et l'état après chaque raison | `unhealthy_kept` → `awaiting_decision` ; `first_start_failed` → `failed` ; `pre_deploy_failed` sur un redéploiement → vie inchangée ; sur un premier déploiement → le dossier est retiré (`deployService`, défer) : vie `declared` ou `failed` ? | Les tests fixent les trois premiers ; le dernier n'est pas testé. Un premier déploiement raté par `first_start` laisse aujourd'hui la vie `declared` (vu) : « Réessayer » serait refusé `deploy.not_deployed` |
| P9 | Le veto des sondes (`docker.rollback`, T06-18) pendant une fenêtre « sans retour » | l'agent refuse (`no_pending_update` ou une raison à lui) ; ou obéit | R-VIE-4 dit « pas de retour automatique » ; un veto est automatique. Non testé |
| P10 | `pre_deploy` sans filet (agent sans `Kagu-Agent-Service-Rollback`, T06-18 P4) | refuser l'envoi ; ou l'agent remet seul le `compose.yml` | sans copie d'avant, une commande ratée laisse le nouveau `compose.yml` sur la machine (l'ancienne version tourne, mais le prochain `up` partira du nouveau). Non testé |
| P11 | Clé `release.keep` : `[release]` porte les versions du binaire (`fr.toml:4375`, T06-16 P8) | dans `[release]` ; ou un espace des versions de service | même collision que T06-16 P8 : à trancher une fois |
| P12 | Ce que l'écran et un jeton lisent : `pre_deploy_ran` dans la ligne de version ; la sortie d'une commande ratée | la sortie reste celle du run (`action_runs`, déjà masquée), rien de neuf en base ; ou une colonne de la version | le run est purgé à 90 jours, la version garde 50 entrées : la sortie d'une vieille version ratée disparaît. T11-02 rejoue la forme `untrusted` |
| P13 | Une demande `keep`/`revert` confirmée après qu'un nouveau déploiement a abandonné la décision | refus à la confirmation par le `holds` de `Confirm` (`api_verb_requests.go:28`) ; ou laisser le geste juger | sans garde au moment de confirmer, une vieille demande garderait une version `failed`. Non testé |
| P14 | Un secret dans une commande (`{{kagu:…}}`, une valeur) | refuser la référence à la déclaration ; ou la passer telle quelle (Kagu ne la remplace pas) | refuser dit l'erreur tôt ; la passer telle quelle n'expose rien mais trompe l'auteur. Non testé |
| P15 | L'ordre des étapes santé → premier démarrage → adresse (QA-36) | `step.first_start` déclarée après `step.health` (T06-17 P4) ; la route se teste à T07-07 | dépend des clés de T06-17 : seul le libellé est testé ici |
| P16 | Le délai de 10 min par commande | une constante comme `composeUpTimeout` | non testé (aucun symbole à lire sans le code) |
| P17 | Où vit `first_start` en base | une colonne JSON de `declared_services` ; ou une table | le dossier ne nomme que `first_start_done` (04 `:82`) : la colonne de la commande n'est écrite nulle part |
| P18 | Bornes de l'ordre entier : 4 commandes × 32 unités × 16 × 256 octets = 512 Kio | une borne du total dans l'ordre ; ou s'en tenir aux bornes par unité | la taille d'un ordre signé n'est pas vérifiée ici (bloc « Non vérifié ») |

## 6. Écarts ticket / dossier / code (non tranchés)

| N° | Écart |
| --- | --- |
| E1 | Le ticket : « `pre_deploy` (4 commandes…) et `first_start` (une unité, une commande en liste) **sur le service** ». D2 §5 : « `service_units` + `pre_deploy` » ; 04 (`:83`, `:276`) : `pre_deploy` champ d'unité ; `plan_warnings_test.go:115` l'écrit sous une unité, `:296` écrit aussi `unit.first_start`. D2 R-D2-15 : `first_start` nomme son unité, donc sur le service. Voir P1. |
| E2 | Le ticket : « résultat `unhealthy_kept` » ; D2 §5 : « résultat `failed`, raison `unhealthy_kept` ». Les tests suivent D2 (état `failed`, raison `unhealthy_kept`). |
| E3 | Les `fichier:ligne` du ticket ont glissé : `execCompose` `docker.go:731-753` → `Up` `:809-830` ; `c.env()` `:709` → `:787` ; `settleUpdate` `service_update.go:415-452` → `:421-468` ; `redactLines` `:655` → `:733` ; `envSecrets` `:583` → `:653` ; `projectContainers` `:288` → `:294` ; `IsOneOff` `containers.go:53` → `:54`. |
| E4 | « Dépend de : T06-19 » seul. Il faut aussi T06-16 (versions, `awaiting_decision`, `pre_deploy_ran` sur sa table), T06-17 (étapes, clé `step.health`), T06-18 (le filet sur tout redéploiement : sans lui l'agent ne juge pas un redéploiement), T06-15 (la liste des champs de niveau 2) et T06-10 (`manifest.warn_command`, son E5). Aucun n'est sur `dev`. |
| E5 | Fichiers absents de la liste du ticket mais nécessaires : `internal/edge/server/api_token_declare.go` (`boundedVerb` panique pour tout verbe autre que `service.declare`), `routes.go`, `testdata/routes.txt`, `internal/kit/audit/event.go` (`service.keep`), `internal/kit/step/keys.go` et son golden, `internal/edge/store/` (colonnes, transaction de `keep` et de l'abandon), `internal/wire/agentwire/order.go` (raisons), `internal/domain/directory/validate.go`, `web/src/api/directory.ts`. |
| E6 | « pre_deploy et first_start entrent dans la liste des champs de niveau 2 par jeton (R-D1-15, T06-15) » : il n'y a pas de liste des champs de niveau 2 ; `Classify` ne garde sûrs que `Version` et `Digest` (liste blanche, T05-12). Ils sont de niveau 2 dès qu'il les compare ; seul `changeField` du test doit apprendre leurs sortes. |
| E7 | A4 (`:162`, `:164`) : `service.revert` a pour inverse `service.deploy`, absent du registre (T06-19 E3, P7) ; `service.keep` « — », cohérent avec le niveau 2. |
| E8 | 06 §4 (`:149`) : boutons « Garder cette version ; Revenir à la version d'avant » ; 06 §5/§7 et D2 §3 : `service.revert_to` « Revenir à la {name} ». Le nom d'une version vient avec T06-21 (P9 de T06-19). |
| E9 | R-D2-15 : « en échec avec sa raison et ses trois sorties » : les sorties arrivent aux étapes 6, 10, 11, 13 (D2 §9, `FailureExits` de T06-18). Seule la vie `failed` et la raison sont testées. |
| E10 | Le test qui ferme R-D2-15 demande « retour ne la relance pas » : `Revert` est de T06-19 ; le test saute à ce point tant qu'il manque. |
| E11 | ARB-19 : `manifest.warn_command` pour `command`, `entrypoint`, `health.test` est préparé par T06-10 ; ici seulement `pre_deploy` et `first_start`. Si T06-10 passe après, la clé naît ici. E05-04 à rejouer. |
| E12 | Le paragraphe « Lue par jeton… » (D2 §5, critère §8) : la forme `untrusted` est rejouée par T11-02 ; ici la sortie est écrite (masquée), rien de plus. |
| E13 | D2 §5 « `ServiceRollbackVersion` passe à 2 » (T06-18) : un agent qui revient seul sans savoir « ne pas revenir » serait dangereux ; c'est P3 (le numéro de l'ordre) plus que ce numéro-là. |

## 7. Commandes

```sh
export TMPDIR=/home/orca/tmp-kagu-prept0620
go vet ./internal/edge/agent/ ./internal/edge/server/ ./internal/domain/deploy/ ./internal/domain/directory/ \
  ./internal/gesture/verb/ ./internal/view/manifest/ ./internal/kit/lang/
go test -count=1 -run 'TestR_D2_5|TestR_D2_6|TestR_D2_15|TestR_D2_3_ARevertNever|TestR_D1_12|TestR_D1_15_Commands|TestR_VIE_4|TestR_A4_12|TestR_C1_11_PreDeploy|TestPreDeploy_|TestExecCompose_Run|TestCommands_|TestKeep_|TestServiceKeep|TestLifeAfter_ADecision|TestManifest_Commands' \
  ./internal/edge/agent/ ./internal/edge/server/ ./internal/domain/deploy/ ./internal/domain/directory/ \
  ./internal/gesture/verb/ ./internal/view/manifest/ ./internal/kit/lang/
(cd web && npx tsc --noEmit && npx vitest run src/components/ReleaseTimeline.decision.test.tsx)
```

Pas de `make ci` dans cette préparation. Le front a besoin de
`web/node_modules` : un lien emprunté à un autre dossier fait rougir
`TestProductNameIsNotALiteral`, le retirer avant les tests Go.

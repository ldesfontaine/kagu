# Durée de `make ci` (HC-CI, #1028)

Rapport du 30/11/2026, VM de développement (8 Go, 8 cœurs, partagée avec
d'autres chantiers). Objectif du ticket : `make ci` sous 10 minutes, sans
retirer de test. Contrainte ajoutée le 30/11 : jamais deux étapes lourdes en
mémoire à la fois, pic cumulé des cibles simultanées sous 3 Go.

## Conclusion

**Sous 10 minutes : non tenu, et non tenable avec la règle « jamais deux
lourdes ensemble » sans toucher au parcours e2e.** Un seul test,
`parcours.spec.ts › écran /`, dure 369 à 533 s ; Playwright entier 486 à
672 s. La règle impose ensuite la file lourde (vet, vulncheck, staticcheck,
gosec, go test : 163 à 267 s hors Playwright). Plancher mesuré : environ
650 s. Les pistes qui passeraient sous 10 minutes changent un test ou la
règle : **décision de Lucas** (« Ce que Lucas décide »).

Ce que fait le Makefile : `ci: e2e-fixture .WAIT e2e light .WAIT heavy`,
`.NOTPARALLEL: light heavy`. Gain mesuré : environ 44 s hors Playwright,
perdu dans la variation de Playwright d'une série à l'autre (8,1 à 11,2 min).

## Séries chaudes : 3 avant, 3 après, toutes vertes

Conditions : caches de compilation chauds, `GOFLAGS=-count=1` (pas de cache
de résultats de tests, pour comparer à charge égale), TMPDIR court hors de
`/tmp`. L'e2e passe sous `flock /home/orca/e2e.lock` ; l'attente du verrou est
notée par une enveloppe de `flock` et retirée du temps net. Les séries
alternent avant/après, une seule à la fois sur la VM.

- **Avant** : worktree détaché au commit de base `9971ceba` (Makefile de dev),
  lancé par `/home/orca/ci-complet.sh` (cibles hors e2e à la suite, puis e2e
  sous verrou).
- **Après** : cette branche, `make ci E2E_LOCK=/home/orca/e2e.lock`.

| Série | Code | Mur (s) | Attente du verrou (s) | Net (s) | Playwright | Hors Playwright (s) | Pic cumulé (Mo) |
|---|---|---|---|---|---|---|---|
| avant 1 | 0 | 768 | 0 | **768** | 8,1 min | 282 | 1 945 |
| après 1 | 0 | 939 | 0 | **939** | 11,2 min | 267 | 1 745 |
| avant 2 | 0 | 1 063 | 187 | **876** | 10,7 min | 234 | 1 849 |
| après 2 | 0 | 823 | 0 | **823** | 10,5 min | 193 | 1 861 |
| avant 3 | 0 | 767 | 0 | **767** | 8,8 min | 239 | 1 939 |
| après 3 | 0 | 793 | 0 | **793** | 10,5 min | 163 | 1 736 |
| **moyenne avant** | | | | **804** | 9,2 min | 252 | |
| **moyenne après** | | | | **852** | 10,7 min | 208 | |

- Pic cumulé : somme des RSS de l'arbre de processus, relevée toutes les
  0,2 s. Toujours sous 3 Go (1,95 Go au plus).
- La charge de la VM pendant les séries allait de 7 à 11 en moyenne ; d'autres
  Playwright tournaient pendant 63 à 100 % des relevés. L'écart de Playwright
  entre séries (3 minutes) vient de là ; il n'est pas attribuable au Makefile
  (la file légère, seule parallèle, dure environ 50 s).
- Les séries rouges des essais précédents ne comptent pas. Ce n'étaient pas
  des tests instables : une série tuée (`Terminated`), une coupée après dupl,
  sans ligne d'échec.
- **Cas instable relevé** (essai « avant chaud » précédent, pas reproduit en
  6 séries) : `parcours.spec.ts:27 › écran /`, `Error: page.goto: Page
  crashed` après 8,0 min. `parcours.spec.ts:43 › chaque route du routeur a
  été visitée` tombe ensuite par voie de conséquence. Chromium mort, cause non
  établie (mémoire disponible de la VM non relevée à ce moment).
- « 233 skipped » est normal : les captures sont ignorées hors
  `scripts/captures.sh`, dans les 6 séries vertes comme ailleurs.

## Pics de mémoire, cible seule

| Cible | Durée (s) | Pic cumulé (Mo) | maxrss, = `time -v` (Mo) | File |
|---|---|---|---|---|
| front | 3 | 586 | 521 | d'abord |
| e2e-fixture (`go test -c`) | 18 | 709 | 666 | d'abord |
| Playwright | 620 | 1 895 | 497 | e2e |
| fmt | 7 | 230 | 121 | légère |
| front-check | 18 | 771 | 388 | légère |
| dupl | 4 | 696 | 652 | légère |
| scripts-test | 2 | 2 | 11 | légère |
| build | 22 | 815 | 771 | légère |
| vet | 23 | 1 680 | 708 | lourde |
| vulncheck | 7 | 1 774 | 1 818 | lourde |
| staticcheck | 15 | 1 180 | 676 | lourde |
| gosec | 41 | 1 923 | 1 513 | lourde |
| go test ./... | 139 à 252 | 1 738 | 346 | lourde |

Le pire moment à deux : Playwright + build, environ 2,7 Go.

## Les 10 paquets Go les plus lents

`go test -json -count=1 ./...` (139 s, pic 1,73 Go). Durée = somme des
tests : aucun `t.Parallel()` dans le dépôt.

| Paquet | Durée (s) | Tests | Plus long test (s) |
|---|---|---|---|
| `internal/edge/store` | 125,8 | 237 | 4,6 `TestRestrict_EveryLinkBetweenDeclaredObjectsRefusesARawDelete` |
| `internal/edge/server` | 114,5 | 636 | 5,3 `TestR_NETMAPDEMO_NoRealInstallationInPublicFixtures` |
| `cmd/kagu` | 94,7 | 212 | 5,7 `TestR_B1_2_AFailedStepStopsSetupWithItsReason` |
| `internal/domain/heartbeat` | 34,9 | 51 | 1,2 `TestCreate_StartsNewWithATokenAndAFirstDeadline` |
| `internal/edge/agent` | 33,8 | 432 | 4,0 `TestE03_09_RevokeSuspendsTheProbeWithoutAlertAndGrantResumesIt` |
| `internal/view/manifest` | 13,2 | 104 | 2,7 `TestR_C1_9_AFileFromBeforeTheMigrationKeepsWhatItSettled` |
| `internal/domain/backup` | 10,9 | 56 | 1,6 `TestRunNow_AnAgentPlanProducesReceivesAndPrunesOneTargetAfterTheOther` |
| `internal/domain/alert` | 10,1 | 116 | 1,5 `TestChannelGestures_AreJournaledWithoutTheURLNorTheSecret` |
| `internal/gesture/action` | 7,4 | 82 | 1,8 `TestR_A1_14_TheServerPrejudgesWithTheRegistry` |
| `internal/fact/container` | 7,2 | 67 | 3,7 `TestRecord_FreshInventoriesAgainAndAgain_CapTheArchivedContainers` |

Moyenne des 6 séries (lignes `ok` de go test) : `edge/store` 151 s,
`edge/server` 140 s, `cmd/kagu` 118 s ; 83 paquets, 616 s de tests en tout.

## Les 10 specs e2e les plus lents

Reporter `list` de Playwright, moyenne des 6 séries.

| Fichier spec | s |
|---|---|
| `parcours.spec.ts` | 455,4 |
| `u3-assistants-courts.spec.ts` | 9,6 |
| `b1-sauvegardes.spec.ts` | 9,2 |
| `liens-entre-services.spec.ts` | 8,8 |
| `b5-sauvegardes.spec.ts` | 7,1 |
| `navigation.spec.ts` | 7,0 |
| `p1-hyperviseur.spec.ts` | 7,0 |
| `reseau-carte.spec.ts` | 5,6 |
| `pare-feu-certificat.spec.ts` | 5,3 |
| `declarer-un-service.spec.ts` | 5,3 |

`parcours.spec.ts › écran /` seul : 452 s sur 591 s de tests. Ce test fait
tout le parcours : il part de `/`, suit chaque lien et réclame chaque forme
d'écran (`claimShape`, état du processus). Les autres `écran …` ne trouvent
plus rien et durent 40 ms. Le parcours est séquentiel par construction.

## Propositions chiffrées

| Piste | Mesure | Gain sur `make ci` | Risque, coût |
|---|---|---|---|
| `go test -p` | `-p 8` (défaut) 139 s / 1,73 Go ; `-p 4` 167 s / 1,04 Go ; `-p 2` 231 s / 0,59 Go | aucun seul (plus lent) ; seulement utile avec la piste C | aucun sur les tests ; temps perdu |
| `t.Parallel()` dans store, server, cmd/kagu | 0 usage ; 1 085 tests ; 616 s de tests pour 8 cœurs = plancher de 77 s | go test 139 s → 80 s environ (≤ 60 s), estimé, non mesuré | relire 1 085 tests : `t.Setenv`, registres remplacés en test, `os.Chdir`, ports fixes ; pic mémoire inconnu (plus de bases ouvertes à la fois) |
| Workers Playwright = 2, tel quel | **913 s, rouge** : `b1-sauvegardes.spec.ts:197` (la fenêtre ne se ferme pas, `toHaveCount(0)`, 5 s), 4 tests non joués ; `parcours.spec.ts` 783 s ; pic 1,97 Go | **négatif** (+250 s) | un seul serveur, un seul état : les specs se gênent ; rejeté |
| Caches (résultats de tests, staticcheck, gosec) | file lourde : 189 s sans cache de tests, 167 s au 1er passage, **11 s** sans changement | déjà actif dans le vrai `make ci` (mes séries le coupent pour comparer) ; jusqu'à 178 s quand rien n'a changé | un test qui lit un état hors du module (heure, réseau, fichier extérieur) peut rester vert en cache ; rien à changer |
| Front construit une fois | 3 s par construction ; `make ci` le construit déjà une fois | 0 s en local ; environ 12 s dans `ci.yml` (vet, staticcheck, test, build le refont) | une cible fichier avec dépendances incomplètes servirait un `dist/` périmé ; `.github/` hors périmètre ici |
| `playwright install` | 1 s si Chromium est là | 0 | — |

## Ce que Lucas décide

Passer sous 10 minutes demande l'une de ces deux pistes. Aucune n'est prise.

**A. Découper le parcours e2e** : partager `parcours.spec.ts › écran /` en
N parts (une part des formes d'écran par worker), un serveur de données
fictives par worker, workers = N.
- Gain estimé, non mesuré : Playwright 486 à 672 s → environ 250 à 350 s avec
  N = 2 ; `make ci` → environ 450 à 600 s.
- Coût : réécrire le parcours (partage des formes, visites fusionnées pour
  « chaque route du routeur a été visitée »), un port et un serveur par worker
  (`playwright.config.ts` : « Un seul serveur, un seul état »), environ 0,5 Go
  de plus par Chromium. Risque de tests instables tant que l'état n'est pas
  séparé. L'essai à 2 workers sans découpage est rouge (ci-dessus).

**B. Assouplir la règle pour go test** : le passer à côté de Playwright avec
`-p 2` (pic 1,9 + 0,59 = 2,5 Go, sous 3 Go).
- Gain mesuré par pièces : go test quitte la file lourde (139 s → la file
  lourde tombe à environ 50 s) ; `make ci` → environ 560 à 750 s. Sous
  10 minutes seulement quand Playwright reste sous 525 s (2 séries sur 6).
- Coût : contredit « jamais deux étapes lourdes ensemble » ; marge de 0,5 Go
  sur une VM partagée ; Playwright ralenti par la concurrence CPU (non
  mesuré).

## La garde de la règle

`scripts/ci-lourdes-test.sh`, dans `make scripts-test` (donc dans `make ci`,
1,8 s) : joue le vrai `make ci` avec un faux `SHELL` qui note début et fin de
chaque étape lourde (e2e, vet, vulncheck, staticcheck, gosec, test) sans rien
lancer. Rouge si deux se chevauchent ou si l'une manque.

| Mutation du Makefile | `ci-lourdes-test.sh` |
|---|---|
| aucune | code 0, vert (5 fois sur 5) |
| sans `.NOTPARALLEL: light heavy` | code 1 (5 fois sur 5) : vulncheck démarre pendant vet |
| sans les deux `.WAIT` | code 1 : e2e démarre pendant vet |
| sans `.NOTPARALLEL` ni `.WAIT` | code 1 : vulncheck démarre pendant vet |
| staticcheck mis dans `light` | code 1 : staticcheck démarre pendant e2e |
| gosec retiré de `ci` | code 1 : l'étape lourde gosec n'est plus dans make ci |
| `-j` sans limite | code 0 : les files restent sérielles, la règle tient |

Par la cible : `make scripts-test` code 0 sur le Makefile d'origine, code 2
sans `.NOTPARALLEL` ; sans la garde, la même mutation laisse
`make scripts-test` à 0 (la mutation survivante de la relecture).

## Listes de tests, avant et après

Dans `duree-make-ci/` : `go-avant.txt`, `go-apres.txt` (`go test -list`,
paquet et nom, 3 454 tests), `e2e-avant.txt`, `e2e-apres.txt`
(`playwright test --list`, 437 tests dans 62 fichiers).

| Comparaison | `diff` |
|---|---|
| `go-avant.txt` / `go-apres.txt` | code 0, identiques |
| `e2e-avant.txt` / `e2e-apres.txt` | code 0, identiques |
| listes de la relecture (`/home/orca/tmp-kagu-hcci/listes/`) / listes après | code 0 et code 0 |
| vitest (front-check), 6 séries | 137 fichiers, 1 096 tests à chaque fois |

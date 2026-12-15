# Déployer depuis la CI

Votre CI construit l'image et la pousse dans un registre. Un appel signé d'un
jeton dit ensuite à Kagu de la déployer, puis le job attend la fin. Kagu ne
construit rien et ne reçoit aucun fichier. Ce que font les pièces :
[`docs/projet/22-fonctionnement.md`](projet/22-fonctionnement.md).

## Préparer la CI (une fois)

Fiche du service › onglet Vue › « Automatiser » › « Déployer depuis la CI » ›
« Créer un jeton ». Le jeton ne se montre qu'une fois : rangez-le dans un
secret de la CI (`KAGU_TOKEN`). Il ne déploie que ce service, 90 jours au plus.

Le bloc n'existe que pour un service géré dont l'image n'est pas celle d'un
modèle du catalogue : un modèle se met à jour par « Mettre à jour ».

## L'appel

```sh
curl -fsS -X POST "https://kagu.exemple.fr/api/directory/services/svc_7f3k2q/actions/deploy" \
  -H "Authorization: Bearer $KAGU_TOKEN" -H "Content-Type: application/json" \
  -d '{"units":{"app":{"version":"5.2.3","digest":"sha256:4f1c…"}},"label":"5.2.3"}'
```

| Champ | Rôle |
| --- | --- |
| `units` | par nom d'unité déjà déclarée : `version` et `digest` (obligatoire) |
| `label` | le nom de la version, facultatif : 64 caractères au plus, sans caractère de contrôle |

- Sans `label`, le nom est l'étiquette de l'image.
- Un `label` refusé est `422 deploy.release_label_invalid`, avant tout ordre.
- Le nom n'est qu'un affichage : rejouer le même appel avec un autre `label`
  rend le même run (`200`), sans second déploiement.
- Prenez le tag Git : `$CI_COMMIT_TAG` (GitLab CI), `${{ github.ref_name }}`
  (GitHub Actions, Forgejo Actions).
- Le corps se fabrique par `jq`, jamais par une chaîne collée : un tag Git
  peut contenir `"`.

Réponse : `202 {"run_id": "run_9c2e", "release": 9, "label": "5.2.3", "state": "pending", "reverse_with": "service.revert"}`.
`release` est le rang interne de la version : il sert à la viser par l'API,
jamais à l'afficher. Le nom, lui, est ce que lisent l'onglet Versions et la CI.

## Attendre la fin

```sh
curl -fsS "https://kagu.exemple.fr/api/actions/$RUN_ID?wait=60" -H "Authorization: Bearer $KAGU_TOKEN"
```

`release.state` dit tout :

| État | Sens |
| --- | --- |
| `pending` | pas fini : on relit |
| `active` | fini, réussi |
| `failed`, `refused`, `awaiting_decision` | fini sans succès ; la raison est dans `release.reason` |

Un jeton lit le nom d'une version sous la forme marquée non fiable
(`source: "release_label"`) : un tag Git est un texte venu d'ailleurs.

## Le script

`deploy-kagu.sh`, à ranger dans le dépôt. Le bloc « Automatiser » le donne
déjà rempli. Il ne relance jamais l'appel de déploiement.

```sh
#!/bin/sh
# Déploie une image dans Kagu et attend la fin. Sort en erreur si le déploiement échoue.
set -eu
KAGU="https://kagu.exemple.fr"; SVC="svc_7f3k2q"; UNIT='app'
body=$(jq -n --arg u "$UNIT" --arg v "$TAG" --arg d "$DIGEST" --arg l "$LABEL" '{units: {($u): {version: $v, digest: $d}}, label: $l}')
run=$(curl -fsS -X POST "$KAGU/api/directory/services/$SVC/actions/deploy" \
  -H "Authorization: Bearer $KAGU_TOKEN" -H "Content-Type: application/json" \
  -d "$body" | jq -r .run_id)
while :; do
  state=$(curl -fsS "$KAGU/api/actions/$run?wait=60" \
    -H "Authorization: Bearer $KAGU_TOKEN" | jq -r .release.state)
  case "$state" in
    pending) ;;                                   # pas encore fini : on relit
    active)  echo "Kagu : version $LABEL en marche"; exit 0 ;;
    *)       echo "Kagu : déploiement $state" >&2; exit 1 ;;
  esac
done
```

`curl -f` fait déjà échouer le job sur un refus (`403`, `409`, `422`). Un
appel différent pendant le premier reçoit `409`.

## Les trois jobs

Le job finit en rouge quand la version finit `failed` (l'agent est revenu
seul), `refused` ou `awaiting_decision`.

*GitHub Actions* (`.github/workflows/deploy.yml`) :

```yaml
  deploy:
    needs: build
    runs-on: ubuntu-latest            # jq et curl y sont déjà
    steps:
      - uses: actions/checkout@<sha épinglé>
      - run: sh deploy-kagu.sh
        env:
          KAGU_TOKEN: ${{ secrets.KAGU_TOKEN }}
          TAG: ${{ github.ref_name }}
          LABEL: ${{ github.ref_name }}
          DIGEST: ${{ needs.build.outputs.digest }}
```

*Forgejo Actions* (`.forgejo/workflows/deploy.yml`) :

```yaml
  deploy:
    needs: build
    runs-on: docker
    container: { image: "docker.io/library/alpine:3.20" }
    steps:
      - uses: actions/checkout@<sha épinglé>
      - run: apk add --no-cache curl jq && sh deploy-kagu.sh
        env:
          KAGU_TOKEN: ${{ secrets.KAGU_TOKEN }}
          TAG: ${{ github.ref_name }}
          LABEL: ${{ github.ref_name }}
          DIGEST: ${{ needs.build.outputs.digest }}
```

*GitLab CI* (`.gitlab-ci.yml`). `KAGU_TOKEN` en variable masquée et protégée ;
`DIGEST` vient du fichier `build.env` que le job de construction publie en
`artifacts: reports: dotenv`.

```yaml
deploy:
  stage: deploy
  image: docker.io/library/alpine:3.20
  rules: [{ if: $CI_COMMIT_TAG }]
  needs: [build]
  variables: { TAG: $CI_COMMIT_TAG, LABEL: $CI_COMMIT_TAG }
  script:
    - apk add --no-cache curl jq
    - sh deploy-kagu.sh
```

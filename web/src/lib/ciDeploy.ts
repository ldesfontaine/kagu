import type { APIToken, APITokenRequest } from "../api/apiTokens";
import type { ServiceUnit } from "../api/directory";
import type { Translate } from "../i18n/context";

// Le jeton de CI et ce qu'on en colle dans la CI (D8, §3). Le serveur juge la
// forme du jeton (R-D8-4) ; l'écran ne fait que la demander.

export const deployServiceVerb = "service.deploy";

// Le script que la CI lance, et le secret qui porte le jeton : les noms que
// donne le dossier (D8, §3).
export const deployScriptName = "deploy-kagu.sh";

// L'adresse par laquelle l'opérateur ouvre l'interface : celle que la CI doit
// joindre. Vide hors d'un navigateur (rendu des tests).
export function interfaceAddress(): string {
  return typeof location === "undefined" ? "" : location.origin;
}

// Un jeton de CI vit 90 jours : la plus longue échéance que le serveur offre.
export function ciTokenRequest(serviceID: string, serviceName: string, lifetimeDays: readonly number[]): APITokenRequest {
  return {
    name: `ci-${serviceName}`,
    // La CI est le client de ce jeton.
    client: `ci-${serviceName}`,
    scope: "write",
    usage: "ci",
    verbs: [deployServiceVerb],
    services: [serviceID],
    expires_in_days: Math.max(...lifetimeDays),
  };
}

// Le jeton de CI de ce service, s'il y en a un.
export function ciTokenOf(tokens: readonly APIToken[], serviceID: string): APIToken | undefined {
  return tokens.find((token) => token.usage === "ci" && token.services?.includes(serviceID) === true);
}

// L'unité que la CI met à jour : la première, par son nom (le corps de
// service.deploy les prend par nom).
export function ciUnitName(units: readonly ServiceUnit[]): string {
  return units[0]?.name ?? "";
}

// Une valeur collée dans un script : entre apostrophes, jamais interprétée.
function shellQuoted(value: string): string {
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

// Le corps se fabrique par jq : un tag Git peut contenir un guillemet. LABEL
// est le nom de la version (R-D8-10) : le tag Git, par exemple.
const jqBody = `jq -n --arg u "$UNIT" --arg v "$TAG" --arg d "$DIGEST" --arg l "$LABEL" '{units: {($u): {version: $v, digest: $d}}, label: $l}'`;

interface Target {
  address: string;
  serviceID: string;
  unit: string;
}

function deployPath({ address, serviceID }: Target): string {
  return `${address}/api/directory/services/${serviceID}/actions/deploy`;
}

// La ligne à coller dans le job de la CI : TAG, LABEL et DIGEST viennent de la CI,
// KAGU_TOKEN de son secret.
export function deployLine(target: Target): string {
  return [
    `UNIT=${shellQuoted(target.unit)}`,
    `curl -fsS -X POST "${deployPath(target)}" \\`,
    `  -H "Authorization: Bearer $KAGU_TOKEN" -H "Content-Type: application/json" \\`,
    `  -d "$(${jqBody})"`,
  ].join("\n");
}

// Puis l'attente de la fin du déploiement.
export function waitLine(address: string): string {
  return `curl -fsS "${address}/api/actions/$RUN_ID?wait=60" -H "Authorization: Bearer $KAGU_TOKEN"`;
}

// deploy-kagu.sh : déploie, attend la fin, sort en erreur si elle échoue.
export function deployScript(target: Target, t: Translate): string {
  return [
    "#!/bin/sh",
    `# ${t("ci.script_intro")}`,
    "set -eu",
    `KAGU="${target.address}"; SVC="${target.serviceID}"; UNIT=${shellQuoted(target.unit)}`,
    `body=$(${jqBody})`,
    `run=$(curl -fsS -X POST "$KAGU/api/directory/services/$SVC/actions/deploy" \\`,
    `  -H "Authorization: Bearer $KAGU_TOKEN" -H "Content-Type: application/json" \\`,
    `  -d "$body" | jq -r .run_id)`,
    "while :; do",
    `  state=$(curl -fsS "$KAGU/api/actions/$run?wait=60" \\`,
    `    -H "Authorization: Bearer $KAGU_TOKEN" | jq -r .release.state)`,
    `  case "$state" in`,
    `    pending) ;;                                   # ${t("ci.script_pending")}`,
    `    active)  echo "${t("ci.script_done")}"; exit 0 ;;`,
    `    *)       echo "${t("ci.script_failed")}" >&2; exit 1 ;;`,
    "  esac",
    "done",
  ].join("\n");
}

export type CIExample = "github" | "forgejo" | "gitlab";

export const ciExamples: readonly CIExample[] = ["github", "forgejo", "gitlab"];

const refName = "${{ github.ref_name }}";

const actionsEnv = [
  "        env:",
  "          KAGU_TOKEN: ${{ secrets.KAGU_TOKEN }}",
  `          TAG: ${refName}`,
  `          LABEL: ${refName}`,
  "          DIGEST: ${{ needs.build.outputs.digest }}",
];

// Le job de déploiement de chaque CI, qui lance deploy-kagu.sh.
export function ciExample(example: CIExample): string {
  switch (example) {
    case "github":
      return ["  deploy:", "    needs: build", "    runs-on: ubuntu-latest", "    steps:", "      - uses: actions/checkout@<sha épinglé>", `      - run: sh ${deployScriptName}`, ...actionsEnv].join("\n");
    case "forgejo":
      return [
        "  deploy:",
        "    needs: build",
        "    runs-on: docker",
        '    container: { image: "docker.io/library/alpine:3.20" }',
        "    steps:",
        "      - uses: actions/checkout@<sha épinglé>",
        `      - run: apk add --no-cache curl jq && sh ${deployScriptName}`,
        ...actionsEnv,
      ].join("\n");
    case "gitlab":
      return [
        "deploy:",
        "  stage: deploy",
        "  image: docker.io/library/alpine:3.20",
        "  rules: [{ if: $CI_COMMIT_TAG }]",
        "  needs: [build]",
        "  variables: { TAG: $CI_COMMIT_TAG, LABEL: $CI_COMMIT_TAG }",
        "  script:",
        "    - apk add --no-cache curl jq",
        `    - sh ${deployScriptName}`,
      ].join("\n");
  }
}

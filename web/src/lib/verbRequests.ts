import type { DeclarationField, VerbRequest } from "../api/verbRequests";
import type { Translate } from "../i18n/context";
import { formatRemaining } from "./time";

// Le verbe qui déclare un service : sa demande ouvre la confirmation avec le
// diff, pas celle d'une machine.
export const declareService = "service.declare";

// Le verbe qui revient à une version d'un service : sa demande montre le
// même diff, de la version active à la visée.
export const revertService = "service.revert";

// Le verbe qui retire un projet : sa demande ouvre la confirmation avec le
// plan du retrait.
export const deleteProject = "project.delete";

// Le verbe qui retire un environnement : sa demande ouvre la confirmation
// avec son plan, comme celle d'un projet.
export const deleteEnvironment = "environment.delete";

// Le verbe qui ajoute une adresse à un service : la demande dit l'hôte et le
// chemin, la confirmation est simple.
export const addServiceAddress = "service.address.add";

// Le verbe qui pose le domaine de base d'une machine : la demande montre la
// valeur que la personne confirme.
export const setBaseDomain = "machine.base_domain.set";

// Le verbe qui installe un modèle du catalogue : sa demande montre « Ce que ça
// ajoute » à la confirmation.
export const installCatalog = "catalog.install";

// La phrase d'une demande, pour les verbes que l'écran sait présenter : la
// clé de catalogue prend le nom de l'objet. Un verbe que l'écran ne connaît
// pas encore se montre par son identifiant, suivi de chaque champ que le
// jeton a envoyé avec son libellé (R-A4-7) : la personne lit ce qu'elle
// confirme, la demande reste refusable.
export function requestPhrase(t: Translate, request: VerbRequest): string {
  if (request.verb === "machine.delete") {
    return t(requestKeepsHistory(request) ? "verb_request.machine_archive" : "verb_request.machine_delete", request.object.name);
  }
  if (request.verb === setBaseDomain) {
    const domain = request.body["base_domain"];
    if (typeof domain !== "string" || domain === "") {
      return t("verb_request.machine_base_domain_clear", request.object.name);
    }
    return t("verb_request.machine_base_domain", domain, request.object.name);
  }
  if (request.verb === deleteProject) {
    return t("verb_request.project_delete", request.object.name);
  }
  if (request.verb === deleteEnvironment) {
    return t("verb_request.environment_delete", request.object.name);
  }
  if (request.verb === declareService) {
    return t(request.object.id === "" ? "verb_request.service_create" : "verb_request.service_declare", request.object.name);
  }
  if (request.verb === revertService) {
    return t("verb_request.service_revert", request.object.name);
  }
  if (request.verb === installCatalog) {
    return t("verb_request.catalog_install", request.object.name);
  }
  if (request.verb === addServiceAddress) {
    return t("verb_request.service_address_add", String(request.body["host"] ?? ""), String(request.body["path"] ?? "/"), request.object.name);
  }
  return `${request.verb} : ${request.object.name}${requestFieldsText(t, request)}`;
}

// La demande ouvre la confirmation avec le diff que le serveur a calculé :
// une déclaration ou un retour (declaration).
export function showsDeclaration(request: VerbRequest): boolean {
  return request.verb === declareService || request.verb === revertService;
}

// Les mots de cette confirmation : un retour redéploie, une déclaration non.
export function declarationWording(request: VerbRequest): { title: string; question: string; confirm: string } {
  if (request.verb === revertService) {
    return { title: "verb_request.revert_title", question: "verb_request.revert_question", confirm: "verb_request.revert_confirm" };
  }
  return { title: "verb_request.declaration_title", question: "verb_request.declaration_question", confirm: "verb_request.declaration_confirm" };
}

// Les champs du corps, chacun avec son libellé (« verb_field.<nom> ») et sa
// valeur, qui vient du jeton : texte brut. Rien si le corps est vide.
function requestFieldsText(t: Translate, request: VerbRequest): string {
  const lines = Object.entries(request.body).map(([name, value]) => `${t(`verb_field.${name}`)} : ${typeof value === "string" ? value : JSON.stringify(value)}`);
  return lines.length === 0 ? "" : ` (${lines.join(", ")})`;
}

// Le jeton demande de garder l'historique : la machine serait archivée, non
// effacée. Seul un vrai booléen vaut oui ; la route d'opérateur refuse le reste
// à la confirmation.
export function requestKeepsHistory(request: VerbRequest): boolean {
  return request.body["keep_history"] === true;
}

// Qui demande : le jeton, et pour qui il dit appeler quand mcp-maison l'a dit.
export function requestedBy(t: Translate, request: VerbRequest): string {
  if (request.on_behalf_of === "") {
    return t("verb_request.by", request.token_name);
  }
  return t("verb_request.by_for", request.token_name, request.on_behalf_of);
}

// Ce qu'il reste avant l'échéance ; passée, la demande ne se confirme plus.
export function requestExpiry(t: Translate, request: VerbRequest, now: number): string {
  const remaining = Date.parse(request.expires_at) - now;
  if (remaining <= 0) {
    return t("verb_request.expired_now");
  }
  return t("verb_request.expires_in", formatRemaining(t, remaining));
}

// Une ligne du diff d'une déclaration : le champ, sa valeur d'avant et celle
// d'après ; un côté vide se dit.
export function declarationLine(t: Translate, change: DeclarationField): string {
  const shown = (value: string, cut = 0) => {
    const text = value === "" ? t("verb_request.declaration_empty") : value;
    return cut > 0 ? `${text} ${t("verb_request.value_cut", cut)}` : text;
  };
  return t("verb_request.declaration_change", change.field, shown(change.before, change.before_cut), shown(change.after, change.after_cut));
}

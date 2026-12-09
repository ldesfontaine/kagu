import type { SecretVariable, ServiceUnit, ServiceVariable } from "../api/directory";
import type { ServiceFormValues } from "./directory";
import type { PasteChanges, PasteLine } from "./dotenv";

// Les réglages d'une unité tels que l'onglet Variables les montre : les paires
// de son env. Le brouillon en a la même forme.
export interface UnitSettings {
  name: string;
  env: Record<string, string>;
}

export function settingsOfUnits(units: readonly Pick<ServiceUnit, "name" | "env">[]): UnitSettings[] {
  return units.map((unit) => ({ name: unit.name, env: { ...unit.env } }));
}

// Ce que la personne a tapé et qui n'est pas encore enregistré : par unité,
// des valeurs par nom. Une valeur redevenue celle de la déclaration n'est pas
// un changement.
export type SettingEdits = Record<string, Record<string, string>>;

export function withEdit(edits: SettingEdits, unitName: string, name: string, value: string): SettingEdits {
  return { ...edits, [unitName]: { ...edits[unitName], [name]: value } };
}

// Les réglages tels qu'ils seraient une fois les changements enregistrés ;
// un réglage ajouté s'y trouve avec sa valeur.
export function draftOf(saved: readonly UnitSettings[], edits: SettingEdits): UnitSettings[] {
  return saved.map((unit) => ({ name: unit.name, env: { ...unit.env, ...edits[unit.name] } }));
}

export function changeCount(saved: readonly UnitSettings[], edits: SettingEdits): number {
  return saved.reduce((count, unit) => count + Object.entries(edits[unit.name] ?? {}).filter(([name, value]) => unit.env[name] !== value).length, 0);
}

// Le formulaire du service avec les réglages du brouillon : le reste repart
// tel que le serveur l'a rendu.
export function withDraft(form: ServiceFormValues, draft: readonly UnitSettings[]): ServiceFormValues {
  return {
    ...form,
    units: form.units.map((unit) => {
      const settings = draft.find((candidate) => candidate.name === unit.name);
      return settings === undefined ? unit : { ...unit, compose: { ...unit.compose, env: { ...settings.env } } };
    }),
  };
}

// Un secret déclaré à la main : saisi, facultatif. Le serveur juge le nom.
export function declaredSecret(name: string, required: boolean): SecretVariable {
  return { name, required, birth: "typed", source: "operator" };
}

export function withSecret(form: ServiceFormValues, secret: SecretVariable): ServiceFormValues {
  return { ...form, variables: [...form.variables.filter((variable) => variable.name !== secret.name), secret] };
}

export function withoutSecret(form: ServiceFormValues, name: string): ServiceFormValues {
  return { ...form, variables: form.variables.filter((variable) => variable.name !== name) };
}

// Enregistrer puis déployer : le geste suit ce que le plan du serveur dit
// (déployé : redéployer), jamais une valeur en dur ; un enregistrement refusé
// n'envoie rien.
export async function saveThenDeploy<Service extends { id: string }>(
  deployed: boolean,
  save: () => Promise<Service>,
  deploy: (serviceID: string, redeploy: boolean) => Promise<unknown>,
) {
  const saved = await save();
  return deploy(saved.id, deployed);
}

// La ligne qui efface à la main une variable retirée de la déclaration : le
// .env de la machine la garde. Le nom est jugé par le serveur (lettres,
// chiffres, « _ »), donc sans caractère que sed lirait autrement.
export function eraseLineOf(name: string): string {
  return `sed -i '/^${name}=/d' .env`;
}

// Les noms d'un .env collé qui sont déjà dans l'autre groupe du service : un
// réglage qui porte le nom d'un secret, un secret qui porte celui d'un réglage
// (R-D3-6). Le serveur les refuse aussi (directory.variable_name_clash) ;
// l'aperçu les dit avant « Appliquer ».
export function pasteClashes(lines: readonly PasteLine[], units: readonly UnitSettings[], variables: readonly Pick<ServiceVariable, "name">[]): Set<string> {
  const inSettings = new Set(units.flatMap((unit) => Object.keys(unit.env)));
  const inSecrets = new Set(variables.map((variable) => variable.name));
  return new Set(lines.filter((line) => line.nameAllowed && (line.group === "setting" ? inSecrets : inSettings).has(line.name)).map((line) => line.name));
}

// La longueur d'un secret que la machine tire quand le .env collé n'en dit
// pas : dans les bornes du serveur (directory.MinGeneratedLength à Max).
const pastedGeneratedLength = 32;

// Un secret collé tel que la déclaration le porte : son nom, son aide, sa
// naissance ; jamais une valeur. Un secret déjà déclaré garde son caractère
// obligatoire.
export function pastedSecret(secret: PasteChanges["secrets"][number], declared: readonly SecretVariable[]): SecretVariable {
  const kept = declared.find((variable) => variable.name === secret.name);
  const variable: SecretVariable = { name: secret.name, required: kept?.required ?? false, birth: secret.birth, source: "operator" };
  if (secret.help !== "") {
    variable.help = secret.help;
  }
  return secret.birth === "generated" ? { ...variable, generator: "password", length: pastedGeneratedLength } : variable;
}

// Le formulaire une fois le .env collé appliqué : les réglages remplacent les
// mêmes noms de l'unité choisie (leur aide avec eux) et gardent les autres ;
// les secrets s'ajoutent, un nom déjà déclaré est mis à jour, jamais doublé.
export function withPaste(form: ServiceFormValues, unitName: string, changes: PasteChanges): ServiceFormValues {
  const pasted = changes.secrets.map((secret) => pastedSecret(secret, form.variables));
  const names = new Set(pasted.map((secret) => secret.name));
  return {
    ...form,
    units: form.units.map((unit) => {
      if (unit.name !== unitName) {
        return unit;
      }
      const help = { ...unit.compose.env_help };
      for (const name of Object.keys(changes.settings)) {
        delete help[name];
      }
      return { ...unit, compose: { ...unit.compose, env: { ...unit.compose.env, ...changes.settings }, env_help: { ...help, ...changes.settingHelp } } };
    }),
    variables: [...form.variables.filter((variable) => !names.has(variable.name)), ...pasted],
  };
}

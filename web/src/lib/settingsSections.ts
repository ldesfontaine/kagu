// Les sections de Paramètres, dans l'ordre de la page : l'ancre de chacune
// (sans accent, elle se tape dans une adresse) et la clé de son intitulé.
export const settingsSections = [
  { id: "acces", titleKey: "settings.section_access" },
  { id: "modules", titleKey: "settings.section_modules" },
  { id: "notifications", titleKey: "settings.section_notifications" },
  { id: "e-mails", titleKey: "settings.section_mail" },
  { id: "catalogue", titleKey: "settings.section_catalog" },
  { id: "fin-de-support", titleKey: "settings.section_lifecycle" },
  { id: "agent-ia", titleKey: "settings.section_ai" },
  { id: "a-propos", titleKey: "settings.section_about" },
] as const;

// Les blocs d'une section qu'un renvoi vise directement : un bloc n'est pas
// une section, mais le lien « Paramètres → Notifications → Canaux » arrive sur
// lui. internal/kit/lang/links.go écrit ces mêmes ancres ; le test des renvois
// (menuLinks.test.ts) échoue si l'une manque ici.
export const settingsBlockAnchors = { channels: "canaux", apiTokens: "jetons-api" } as const;

export type SettingsSectionId = (typeof settingsSections)[number]["id"];

// Les ancres d'avant : #alertes portait les seuils du disque, qui sont
// maintenant sous Notifications, avec les canaux et les silences.
const renamedSections: Record<string, SettingsSectionId> = { alertes: "notifications" };

// La section qu'une ancre vise (sans le #), en suivant les renommages.
export function sectionOfHash(hash: string): string {
  return renamedSections[hash] ?? hash;
}

// La section que la navigation met en évidence. crossing : celles qui
// traversent la bande de lecture, juste sous le haut de l'écran. On prend la
// dernière dans l'ordre de la page (la plus avancée qu'on lit déjà) ; en bas
// de page, la dernière section est toujours la bonne, même courte ; sans
// section dans la bande (un espace entre deux), on garde la précédente.
export function currentSection(order: readonly string[], crossing: ReadonlySet<string>, previous: string | null, atBottom: boolean): string | null {
  const last = order[order.length - 1];
  if (last === undefined) {
    return null;
  }
  if (atBottom) {
    return last;
  }
  const inBand = order.filter((id) => crossing.has(id));
  const lastInBand = inBand[inBand.length - 1];
  if (lastInBand !== undefined) {
    return lastInBand;
  }
  return previous !== null && order.includes(previous) ? previous : (order[0] ?? null);
}

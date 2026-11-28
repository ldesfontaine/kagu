// Le contrôle que l'assistant fait avant d'envoyer : le serveur reste juge
// (firewall.Definition.Normalize), celui-ci évite un aller-retour pour une
// faute évidente, sans borne chiffrée à tenir en double.

// Une adresse d'API commence par https:// et nomme un hôte.
export function isHTTPSAddress(raw: string): boolean {
  const address = raw.trim();
  return address.startsWith("https://") && address.length > "https://".length;
}

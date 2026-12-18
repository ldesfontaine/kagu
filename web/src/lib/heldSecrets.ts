// Les secrets saisis dans l'assistant d'installation, gardés le temps d'aller
// jusqu'au premier « Déployer » (R-D3-10 : scellés pour l'agent, jamais en
// base). Mémoire du navigateur seule : ni stockage local, ni URL ; un
// rechargement les perd, et la personne les ressaisit au déploiement.
const held = new Map<string, Record<string, string>>();

// Garde les valeurs de ce service ; sans valeur, rien n'est gardé.
export function holdSecrets(serviceID: string, secrets: Record<string, string>): void {
  if (Object.keys(secrets).length === 0) {
    held.delete(serviceID);
    return;
  }
  held.set(serviceID, { ...secrets });
}

// Les valeurs gardées pour ce service, ou null : le .env de la machine reste.
export function heldSecrets(serviceID: string): Record<string, string> | null {
  return held.get(serviceID) ?? null;
}

// Oublie les valeurs : l'ordre est parti.
export function forgetSecrets(serviceID: string): void {
  held.delete(serviceID);
}

// Les noms que « Déployer » demande : ceux que la machine n'a pas et que
// l'installation n'a pas laissés en mémoire (page rechargée, autre
// navigateur). Le serveur dit ce qui manque ; l'écran ne le recalcule pas.
export function askedSecrets(missing: string[], held: Record<string, string> | null): string[] {
  return missing.filter((name) => held === null || !(name in held));
}

// Les valeurs qui partent avec l'ordre : celles de l'installation, puis celles
// qu'on vient de saisir (un champ vide n'est pas une valeur). null : aucune,
// le .env de la machine reste.
export function valuesToSend(held: Record<string, string> | null, typed: Record<string, string>): Record<string, string> | null {
  const values: Record<string, string> = { ...held };
  for (const [name, value] of Object.entries(typed)) {
    if (value.trim() !== "") {
      values[name] = value;
    }
  }
  return Object.keys(values).length === 0 ? null : values;
}

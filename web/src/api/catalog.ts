import { bytesToBase64 } from "../lib/base64";
import { api } from "./client";
import { route } from "./routes";

// Le dépôt d'une archive de modèles (D6, R-D6-4) : un geste de niveau 3. Sans
// empreinte, la réponse dit ce que l'import ferait et n'écrit rien ; avec
// l'empreinte de l'archive vue, les modèles entrent, marqués « importé ».

type ImportOutcome = "added" | "unchanged";

export interface ImportedModel {
  name: string;
  version: number;
  // Un texte de tiers : il s'affiche en texte brut, jamais comme du HTML.
  title: string;
  outcome: ImportOutcome;
}

// Un modèle refusé : son dossier, la ligne de son model.yml que le refus cite
// (0 si aucune), et la clé du refus (catalog.* ou manifest.*).
export interface ImportRefusal {
  model: string;
  line: number;
  key: string;
}

export interface CatalogImport {
  // L'empreinte de l'archive, que la confirmation renvoie.
  hash: string;
  imported: boolean;
  models: ImportedModel[];
  refusals: ImportRefusal[];
}

async function send(archive: File, confirmHash: string): Promise<CatalogImport> {
  const bytes = new Uint8Array(await archive.arrayBuffer());
  return api.send<CatalogImport>(route("POST /api/catalog/import"), { archive: bytesToBase64(bytes), confirm_hash: confirmHash });
}

export function previewCatalogImport(archive: File): Promise<CatalogImport> {
  return send(archive, "");
}

export function importCatalog(archive: File, confirmHash: string): Promise<CatalogImport> {
  return send(archive, confirmHash);
}

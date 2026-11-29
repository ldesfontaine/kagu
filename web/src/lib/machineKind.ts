import type { Machine } from "../api/machines";
import { isArchived } from "./machines";
import { detectedProxmox } from "./proxmox";

// Ce qui lève un type « inconnu », dans l'ordre où l'opérateur doit s'y prendre.
type KindFixAction = "reenroll" | "update_agent" | "declare_host" | "correct";

export interface KindFix {
  action: KindFixAction;
  // Là où le geste se fait.
  to: string;
}

// Le geste qui résout un type inconnu, null quand le type est connu (ou corrigé
// à la main) ou que la machine est archivée. Le serveur ne sait pas le type
// quand l'agent ne le rapporte pas (agent trop ancien, ou sans systemd) et
// qu'aucun hôte déclaré ne rapproche la machine d'un invité.
// L'hôte à déclarer est une autre machine : la première dont l'agent a reconnu
// Proxmox sans qu'il soit déclaré.
export function kindFix(machine: Machine, all: readonly Machine[]): KindFix | null {
  if (machine.kind !== "unknown" || machine.kind_override !== "" || isArchived(machine)) {
    return null;
  }
  const base = `/machines/${machine.id}`;
  if (machine.agent === null) {
    return { action: "reenroll", to: `${base}/reenroller` };
  }
  if (machine.agent.behind) {
    return { action: "update_agent", to: `${base}/agent` };
  }
  const undeclared = all.find((other) => other.id !== machine.id && !other.proxmox.declared && detectedProxmox(other) !== null);
  if (undeclared !== undefined) {
    return { action: "declare_host", to: `/machines/${undeclared.id}/proxmox` };
  }
  return { action: "correct", to: `${base}/emplacement` };
}

// Le dessin d'une machine (Glyph) : un hôte qui porte des invités, une VM ou un
// conteneur système, sinon une machine. Un VPS est dessiné en machine : on ne
// voit pas son hôte.
export type GlyphShape = "machine" | "vm" | "host";

export function glyphShape(machine: Pick<Machine, "kind" | "proxmox">): GlyphShape {
  if (machine.proxmox.declared) {
    return "host";
  }
  return machine.kind === "vm" || machine.kind === "lxc" ? "vm" : "machine";
}

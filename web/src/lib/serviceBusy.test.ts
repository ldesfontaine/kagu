/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

// FIX-T0605-VERROU, ARB-45 : « Redéployer » se grise d'après l'état que l'API
// rend (`state`, « en cours »), pas d'après `last_run.state` : last_run ne voit
// que les genres de déploiement, et un arrêt ou une relance (T06-12) ne
// griserait rien. Gardes de source : le front ne recalcule pas le verrou.

const sourceRoot = join(import.meta.dirname, "..");
const read = (path: string) => readFileSync(join(sourceRoot, path), "utf8");

describe("le verrou d'un service se lit dans l'état rendu par l'API", () => {
  it("DeployCard ne décide plus d'après last_run.state ni inFlightStates", () => {
    const card = read("components/DeployCard.tsx");
    expect(card).not.toContain("inFlightStates");
    expect(card).not.toMatch(/last_run\??\.state/);
  });

  it("le plan de déploiement porte l'état du service", () => {
    const api = read("api/directory.ts");
    const plan = api.slice(api.indexOf("export interface DeployPlan"));
    expect(plan.slice(0, plan.indexOf("\n}"))).toMatch(/\n\s+state: /);
  });

  it("le plan porte le verrou, que les deux cartes lisent sans état d'écran", () => {
    const api = read("api/directory.ts");
    const plan = api.slice(api.indexOf("export interface DeployPlan"));
    expect(plan.slice(0, plan.indexOf("\n}"))).toMatch(/\n\s+service_busy: boolean/);
    expect(read("components/DeployCard.tsx")).toContain("service_busy");
    expect(read("components/UpdateCard.tsx")).toContain("plan.data.service_busy");
    expect(read("components/UpdateCard.tsx")).not.toContain('"in_progress"');
  });

  it("le mot « en cours » est un état d'un service déclaré", () => {
    expect(read("api/directory.ts")).toMatch(/type DeclaredServiceState = [^;]*"in_progress"/);
  });

  it("la raison du bouton gris est le texte du refus du serveur, sans seconde clé", () => {
    expect(read("components/DeployCard.tsx")).toContain("deploy.service_busy");
  });
});

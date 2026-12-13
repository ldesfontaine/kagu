import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, it, vi } from "vitest";

import type { Maintenance } from "../api/maintenance";
import { MachineMaintenance } from "./MachineMaintenance";

// Le catalogue français, tel que le serveur le sert : le test lit les vraies
// phrases, pas des clés, pour juger ce que l'écran dit.
const catalog = new Map<string, string>();
let section = "";
for (const line of readFileSync(new URL("../../../internal/kit/lang/fr.toml", import.meta.url), "utf8").split("\n")) {
  const heading = /^\[(.+)\]$/.exec(line);
  const entry = /^([a-z0-9_]+) = "(.*)"$/.exec(line);
  if (heading?.[1] !== undefined) {
    section = heading[1];
  } else if (entry?.[1] !== undefined && entry[2] !== undefined) {
    catalog.set(`${section}.${entry[1]}`, entry[2].replaceAll("{product}", "Produit"));
  }
}

vi.mock("../i18n/context", () => {
  const t = (key: string, ...args: (string | number)[]) => {
    let index = 0;
    return (catalog.get(key) ?? key).replace(/%[sd]/g, () => String(args[index++]));
  };
  return { useT: () => t, useI18n: () => ({ t, language: "fr" }) };
});

let report: Maintenance;
vi.mock("../api/maintenance", () => ({ useMachineMaintenance: () => ({ data: report, error: null, reload: () => {} }) }));

const upgradeCommand = "sudo apt-get update && sudo apt-get dist-upgrade";
const trap = "x; rm -rf /";

function maintenance(over: Partial<Maintenance>): Maintenance {
  return {
    machine_id: "m",
    state: "observed",
    reason: "",
    package_manager: "apt",
    pending: 2,
    security: 1,
    reboot_required: false,
    kernel_running: "6.1.0-25-amd64",
    kernel_installed: "6.1.0-25-amd64",
    lists_refreshed_at: "2026-12-12T00:00:00Z",
    collected_at: "2026-12-12T00:00:00Z",
    packages: [{ name: "openssl", from: "3.0.14-1", to: "3.0.15-1", security: true }],
    ...over,
  };
}

function render(next: Maintenance): string {
  report = next;
  return renderToStaticMarkup(
    <MemoryRouter>
      <MachineMaintenance machineID="m" />
    </MemoryRouter>,
  );
}

// Ce que le bouton « Copier » emporte : le texte du bloc de commande.
function commandBlocks(html: string): string[] {
  return [...html.matchAll(/<div class="token-box"[^>]*>(?:<pre class="mono">|<code class="mono">)(.*?)(?:<\/pre>|<\/code>)/gs)].map((block) => (block[1] ?? "").replaceAll("&amp;", "&"));
}

describe("R-E1-7 : la commande à copier est un texte fixe", () => {
  it("TestR_E1_7_CommandIsFixedWhateverTheReport : un nom de paquet ou de noyau piégé ne s'y glisse pas", () => {
    const calm = commandBlocks(render(maintenance({})));
    const hostile = commandBlocks(
      render(maintenance({ packages: [{ name: trap, from: trap, to: trap, security: true }], kernel_running: trap, kernel_installed: `${trap}-2`, reboot_required: false })),
    );
    expect(calm).toEqual([upgradeCommand]);
    expect(hostile).toEqual(calm);
  });

  it("TestR_E1_7_RebootLineIsFixedToo : le redémarrage attendu ajoute `sudo systemctl reboot`, rien d'autre", () => {
    const blocks = commandBlocks(render(maintenance({ reboot_required: true, kernel_running: trap, kernel_installed: `${trap}-2` })));
    expect(blocks).toEqual([`${upgradeCommand}\nsudo systemctl reboot`]);
    expect(blocks.join("")).not.toContain(trap);
  });

  it("TestR_E1_7_HostileNameStaysInTheList : le nom piégé s'affiche en texte, échappé, dans la liste seule", () => {
    const html = render(maintenance({ packages: [{ name: "<img src=x onerror=alert(1)>", from: "1", to: "2", security: false }] }));
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;img");
  });

  it("TestR_E1_7_ListsStaleGivesTheRefreshCommandOnly : listes trop vieilles, `sudo apt-get update` seul", () => {
    expect(commandBlocks(render(maintenance({ state: "lists_stale", pending: null, security: null, packages: [] })))).toEqual(["sudo apt-get update"]);
  });

  it("TestR_E1_7_NotObservedGivesNoCommand : non observé, aucune commande", () => {
    expect(commandBlocks(render(maintenance({ state: "not_observed", pending: null, security: null, reboot_required: null, packages: [] })))).toEqual([]);
  });
});

describe("R-E1-5, R-E1-6 : jamais « à jour » sans relevé fiable", () => {
  it.each([
    ["not_observed", maintenance({ state: "not_observed", reason: "apt_failed", pending: null, security: null, reboot_required: null, packages: [] })],
    ["lists_stale", maintenance({ state: "lists_stale", pending: null, security: null, packages: [] })],
  ])("TestR_E1_5_%sNeverSaysUpToDate", (_state, next) => {
    const html = render(next);
    // « mises à jour » est le mot de la fiche ; seul « à jour » seul dirait que tout va bien.
    expect(html).not.toMatch(/(?<!mises? )à jour/i);
    expect(html).not.toContain("Aucune mise à jour");
  });

  it("un compte observé à zéro reste un compte", () => {
    expect(render(maintenance({ pending: 0, security: 0, packages: [] }))).toContain("Aucune mise à jour en attente");
  });
});

describe("la bande", () => {
  it("dit les comptes, le redémarrage et la fin de maintenance à activer", () => {
    const html = render(maintenance({ pending: 14, security: 3, reboot_required: true, kernel_installed: "6.1.0-26", kernel_running: "6.1.0-25" }));
    expect(html).toContain("14 mises à jour, dont 3 de sécurité");
    expect(html).toContain("redémarrage attendu (noyau 6.1.0-26 installé, 6.1.0-25 tourne)");
    expect(html).toContain("Activer dans Réglages");
  });
});

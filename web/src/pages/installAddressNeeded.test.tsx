/// <reference types="node" />
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router";
import { describe, expect, test, vi } from "vitest";

import { label } from "../../e2e/support/catalog";
import type { Assistant } from "../api/catalog";
import { untouchedInstall, type InstallValues } from "../lib/install";
import { InstallFields } from "./InstallModel";

// R-D6-6, E08-01 : un modèle qui cite l'adresse du service, installé là où
// il n'y en a pas, le dit avant « Installer » ; une adresse proposée ou tapée
// retire la phrase ; un modèle qui ne la cite pas ne la porte jamais.
vi.mock("../api/machines", () => ({ useMachines: () => ({ data: null, error: null, reload: () => {} }) }));

const t = (key: string, ...args: (string | number)[]) => [label(key), ...args].join(" ");

function assistantOf(address: Assistant["address"]): Assistant {
  return {
    model_digest: "sha256:x",
    project: { value: "vaultwarden", exists: false, choices: [], fixed: false },
    environment: { value: "production", exists: false, choices: [], fixed: false },
    address,
    secrets: { drawn: [], typed: [{ name: "ADMIN_TOKEN", required: true, open: true }] },
    more: { service_name: "vaultwarden", choose_machine: false, machine: "m1", machines: [] },
    folder: "vaultwarden/vaultwarden-production",
  };
}

const render = (form: Assistant, values: InstallValues = untouchedInstall) =>
  renderToStaticMarkup(
    <MemoryRouter>
      <InstallFields t={t} form={form} values={values} change={() => {}} />
    </MemoryRouter>,
  ).replaceAll("&#x27;", "'");

const needed = label("catalog.address_needed");

describe("R-D6-6", () => {
  test("TestR_D6_6_InstallSaysTheModelNeedsAnAddressWhenThereIsNone : adresse citée et vide : la phrase", () => {
    expect(render(assistantOf({ value: "", no_index: false, required: true }))).toContain(needed.slice(0, 40));
  });

  test("TestR_D6_6_InstallSaysNothingWhenTheAddressIsProposed : adresse proposée : pas de phrase", () => {
    expect(render(assistantOf({ value: "vaultwarden.example.org", no_index: false, required: true }))).not.toContain(needed.slice(0, 40));
  });

  test("TestR_D6_6_InstallSaysNothingOnceTheAddressIsTyped : adresse tapée : pas de phrase", () => {
    const typed = { ...untouchedInstall, address: "vault.example.org" };
    expect(render(assistantOf({ value: "", no_index: false, required: true }), typed)).not.toContain(needed.slice(0, 40));
  });

  test("TestR_D6_6_InstallSaysNothingForAModelThatDoesNotCiteTheAddress : modèle sans adresse citée : pas de phrase", () => {
    expect(render(assistantOf({ value: "", no_index: false, required: false }))).not.toContain(needed.slice(0, 40));
  });
});

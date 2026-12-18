import { afterEach, describe, expect, test } from "vitest";

import { askedSecrets, forgetSecrets, holdSecrets, heldSecrets, valuesToSend } from "../lib/heldSecrets";

// R-D6-14, R-D3-10 : « Déployer » demande la valeur d'un secret saisi que ni
// la machine ni l'installation n'ont gardée ; celle que l'installation a
// laissée en mémoire ne se redemande pas ; une valeur vide ne part jamais.
afterEach(() => forgetSecrets("svc_1"));

describe("R-D6-14", () => {
  test("TestR_D6_14_DeployAsksTheTypedSecretNobodyKept : manquant et non gardé : demandé", () => {
    expect(askedSecrets(["ADMIN_TOKEN"], null)).toEqual(["ADMIN_TOKEN"]);
  });

  test("TestR_D6_14_DeployDoesNotAskWhatTheInstallKept : gardé à l'installation : pas redemandé", () => {
    holdSecrets("svc_1", { ADMIN_TOKEN: "valeur-de-test-0123" });
    expect(askedSecrets(["ADMIN_TOKEN"], heldSecrets("svc_1"))).toEqual([]);
  });

  test("TestR_D6_14_DeployAsksOnlyTheNamesTheInstallLeftOut : une gardée, une manquante : seule la seconde", () => {
    holdSecrets("svc_1", { ADMIN_TOKEN: "valeur-de-test-0123" });
    expect(askedSecrets(["ADMIN_TOKEN", "SMTP_PASSWORD"], heldSecrets("svc_1"))).toEqual(["SMTP_PASSWORD"]);
  });

  test("TestR_D6_14_DeployAsksNothingWhenNothingIsMissing : rien de manquant : rien de demandé", () => {
    expect(askedSecrets([], null)).toEqual([]);
  });

  test("TestR_D6_14_TheTypedValueGoesWithTheOrder : saisie au déploiement, elle part ; avec la gardée", () => {
    expect(valuesToSend(null, { ADMIN_TOKEN: "saisie" })).toEqual({ ADMIN_TOKEN: "saisie" });
    expect(valuesToSend({ A: "gardée" }, { B: "saisie" })).toEqual({ A: "gardée", B: "saisie" });
  });

  test("TestR_D6_14_ABlankValueNeverLeaves : une valeur vide ou blanche ne part pas ; rien : null, le .env reste", () => {
    expect(valuesToSend(null, { ADMIN_TOKEN: "" })).toBeNull();
    expect(valuesToSend(null, { ADMIN_TOKEN: "   " })).toBeNull();
    expect(valuesToSend(null, {})).toBeNull();
  });
});

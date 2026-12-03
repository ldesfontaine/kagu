import { expect, test } from "vitest";

import { typedNameMatches } from "./confirmGesture";

// Le geste qui ne se défait pas (« Purger ») attend le nom à l'identique :
// ni casse, ni espace, ni préfixe pardonnés.
test("TestR_D1_8 : seul le nom exact ouvre le bouton", () => {
  expect(typedNameMatches("nextcloud", "nextcloud")).toBe(true);
  for (const typed of ["", "nextclou", "Nextcloud", " nextcloud", "nextcloud ", "nextcloud-production"]) {
    expect(typedNameMatches("nextcloud", typed)).toBe(false);
  }
});

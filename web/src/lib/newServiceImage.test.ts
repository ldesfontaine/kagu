import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, test } from "vitest";

// PREP T06-13 : `web/src/lib/newServiceImage.ts` n'existe pas encore (PREP-T06-13.md,
// étape 4). Il porte, côté écran, ce que le serveur ne rend pas : couper
// « ghcr.io/moi/app:1.4 » en image et version, et annoncer au champ le refus
// que le serveur garde (directory.version_latest, directory.version_invalid).
// Tant que le fichier manque, ces tests sont sautés ; une fois posé, ils
// tournent sans autre retouche.
const modulePath = "./newServiceImage";
const exists = existsSync(fileURLToPath(new URL(`${modulePath}.ts`, import.meta.url)));

interface NewServiceImageLib {
  splitImage: (text: string) => { image: string; version: string };
  imageFieldError: (text: string) => string | null;
}

async function load(): Promise<NewServiceImageLib> {
  return (await import(/* @vite-ignore */ modulePath)) as NewServiceImageLib;
}

describe.skipIf(!exists)("newServiceImage", () => {
  test("l'image se coupe au dernier deux-points du dernier segment", async () => {
    const { splitImage } = await load();
    expect(splitImage("ghcr.io/moi/app:1.4")).toEqual({ image: "ghcr.io/moi/app", version: "1.4" });
    expect(splitImage("nextcloud:29.0.4")).toEqual({ image: "nextcloud", version: "29.0.4" });
    // Le port d'un registre n'est pas une version.
    expect(splitImage("localhost:5000/app:1.4")).toEqual({ image: "localhost:5000/app", version: "1.4" });
    expect(splitImage("localhost:5000/app")).toEqual({ image: "localhost:5000/app", version: "" });
    expect(splitImage("  ghcr.io/moi/app:1.4  ")).toEqual({ image: "ghcr.io/moi/app", version: "1.4" });
  });

  test("latest est refusé au champ, quelle que soit la casse", async () => {
    const { imageFieldError } = await load();
    expect(imageFieldError("ghcr.io/moi/app:latest")).toBe("directory.version_latest");
    expect(imageFieldError("ghcr.io/moi/app:LATEST")).toBe("directory.version_latest");
  });

  test("une version absente est refusée au champ (le déploiement l'exige)", async () => {
    const { imageFieldError } = await load();
    expect(imageFieldError("ghcr.io/moi/app")).toBe("directory.version_invalid");
    expect(imageFieldError("ghcr.io/moi/app:")).toBe("directory.version_invalid");
  });

  test("une image datée n'est pas refusée ; un champ vide ne crie pas avant la saisie", async () => {
    const { imageFieldError } = await load();
    expect(imageFieldError("ghcr.io/moi/app:1.4")).toBeNull();
    expect(imageFieldError("")).toBeNull();
  });
});

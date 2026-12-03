import { describe, expect, test } from "vitest";

import type { Project } from "../api/directory";
import { canDeployImage, imageFieldError, placementOf, splitImage } from "./newServiceImage";

describe("newServiceImage", () => {
  test("l'image se coupe au dernier deux-points du dernier segment", () => {
    expect(splitImage("ghcr.io/moi/app:1.4")).toEqual({ image: "ghcr.io/moi/app", version: "1.4" });
    expect(splitImage("nextcloud:29.0.4")).toEqual({ image: "nextcloud", version: "29.0.4" });
    // Le port d'un registre n'est pas une version.
    expect(splitImage("localhost:5000/app:1.4")).toEqual({ image: "localhost:5000/app", version: "1.4" });
    expect(splitImage("localhost:5000/app")).toEqual({ image: "localhost:5000/app", version: "" });
    expect(splitImage("  ghcr.io/moi/app:1.4  ")).toEqual({ image: "ghcr.io/moi/app", version: "1.4" });
  });

  test("latest est refusé au champ, quelle que soit la casse", () => {
    expect(imageFieldError("ghcr.io/moi/app:latest")).toBe("directory.version_latest");
    expect(imageFieldError("ghcr.io/moi/app:LATEST")).toBe("directory.version_latest");
  });

  test("une version absente est refusée au champ (le déploiement l'exige)", () => {
    expect(imageFieldError("ghcr.io/moi/app")).toBe("directory.version_invalid");
    expect(imageFieldError("ghcr.io/moi/app:")).toBe("directory.version_invalid");
  });

  test("une image datée n'est pas refusée ; un champ vide ne crie pas avant la saisie", () => {
    expect(imageFieldError("ghcr.io/moi/app:1.4")).toBeNull();
    expect(imageFieldError("")).toBeNull();
  });

  test("« Déployer » attend la réponse du port ; une erreur de lecture le bloque", () => {
    const fields = { image: "ghcr.io/moi/app:1.4", containerPort: "80", proposalRead: true, proposalFailed: false };
    expect(canDeployImage(fields)).toBe(true);
    expect(canDeployImage({ ...fields, proposalRead: false })).toBe(false);
    expect(canDeployImage({ ...fields, proposalRead: false, proposalFailed: true })).toBe(false);
    expect(canDeployImage({ ...fields, proposalFailed: true })).toBe(false);
  });

  test("un environnement absent du projet qui existe est demandé au serveur, pas refusé", () => {
    const project = { id: "prj_1", name: "blog", environments: [{ id: "env_1", name: "production", main: true }] } as Project;
    expect(placementOf(project, "blog", "production")).toEqual({ environment_id: "env_1" });
    expect(placementOf(project, "blog", "staging")).toEqual({ environment_id: "", new_environment: { project_id: "prj_1", name: "staging" } });
  });

  test("un projet absent est demandé au serveur avec son environnement, pas créé par l'écran", () => {
    expect(placementOf(undefined, "blog", "production")).toEqual({ environment_id: "", new_project: { name: "blog", environment: "production" } });
  });
});

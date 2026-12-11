import { describe, expect, test } from "vitest";

import { ApiError } from "../api/client";
import type { Project } from "../api/directory";
import { afterDeploy, argumentsOf, canDeployImage, composeFieldsOfSettings, declareThenDeploy, deployFailureOf, filesOfSettings, imageFieldError, memoryFieldError, noMoreSettings, placementOf, secretsOfSettings, splitImage, variablesOf } from "./newServiceImage";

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

  test("une déclaration réussie dont le déploiement échoue mène à la fiche, avec l'erreur", async () => {
    const outcome = await declareThenDeploy(
      () => Promise.resolve({ id: "svc_1" }),
      () => Promise.reject(new ApiError(409, "deploy.service_busy")),
    );
    expect(outcome.saved.id).toBe("svc_1");
    expect(outcome.deployError?.code).toBe("deploy.service_busy");
    expect(afterDeploy(outcome)).toEqual({ serviceID: "svc_1", state: { deployFailure: "deploy.service_busy" } });
    expect(deployFailureOf({ deployFailure: "deploy.service_busy" })).toBe("deploy.service_busy");
  });

  test("déploiement réussi : la fiche, sans erreur ; déclaration refusée : l'erreur reste celle de l'écran", async () => {
    const outcome = await declareThenDeploy(
      () => Promise.resolve({ id: "svc_1" }),
      () => Promise.resolve(),
    );
    expect(afterDeploy(outcome)).toEqual({ serviceID: "svc_1", state: undefined });
    expect(deployFailureOf(undefined)).toBeNull();
    expect(deployFailureOf({ autre: 1 })).toBeNull();
    await expect(
      declareThenDeploy(
        () => Promise.reject(new ApiError(409, "directory.name_taken")),
        () => Promise.resolve(),
      ),
    ).rejects.toThrow();
  });

  test("« Plus de réglages » : variables, commande, santé et mémoire se coupent en texte, le serveur juge", () => {
    expect(variablesOf("TZ=Europe/Paris\n\n# note\nURL=http://a=b\nSMTP_PASS")).toEqual({ settings: { TZ: "Europe/Paris", URL: "http://a=b" }, secrets: ["SMTP_PASS"] });
    expect(secretsOfSettings({ variables: "A=1\nSMTP_PASS", pasted: null, health: "", memory: "", command: "", file: noMoreSettings.file })).toEqual([{ name: "SMTP_PASS", required: false, birth: "typed", source: "operator" }]);
    expect(argumentsOf("  serve  --port 80 ")).toEqual(["serve", "--port", "80"]);
    expect(memoryFieldError("512")).toBeNull();
    expect(memoryFieldError("")).toBeNull();
    expect(memoryFieldError("beaucoup")).toBe("directory.memory_limit_invalid");
    expect(composeFieldsOfSettings({ variables: "A=1", pasted: null, health: "curl -f http://localhost/", memory: "512", command: "serve", file: noMoreSettings.file })).toEqual({
      command: ["serve"],
      memory_limit_mb: 512,
      env: { A: "1" },
      env_help: {},
      health: { test: ["curl", "-f", "http://localhost/"], interval: 30, timeout: 10, retries: 3, start_period: 0 },
    });
    expect(composeFieldsOfSettings({ variables: "", pasted: null, health: "", memory: "", command: "", file: noMoreSettings.file })).toEqual({ command: [], memory_limit_mb: 0, env: {}, env_help: {}, health: null });
  });

  test("« Plus de réglages › Fichiers » : le nom se tire du chemin, seules les variables encore citées se déclarent", () => {
    const reference = "{{kagu:%s}}";
    const typed = { ...noMoreSettings, file: { path: " /etc/nginx/nginx.conf ", content: "password = {{kagu:PASSWORD}}\n", secrets: ["PASSWORD", "OLD"] } };
    expect(filesOfSettings(typed, reference)).toEqual({
      files: [{ name: "nginx.conf", path: "/etc/nginx/nginx.conf", content: "password = {{kagu:PASSWORD}}\n" }],
      secrets: [{ name: "PASSWORD", required: false, birth: "typed", source: "operator" }],
    });
    expect(filesOfSettings(noMoreSettings, reference)).toEqual({ files: [], secrets: [] });
  });
});

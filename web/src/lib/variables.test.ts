import { describe, expect, test, vi } from "vitest";

import { saveThenDeploy } from "./variables";

// Le geste suit le plan du serveur : un service déployé se redéploie (le
// serveur refuse deploy.already_deployed à un premier déploiement).
describe("saveThenDeploy", () => {
  const saved = { id: "svc-1" };

  test("un service déployé se redéploie", async () => {
    const deploy = vi.fn(async () => "ok");
    await saveThenDeploy(true, async () => saved, deploy);
    expect(deploy).toHaveBeenCalledWith("svc-1", true);
  });

  test("un service jamais déployé se déploie", async () => {
    const deploy = vi.fn(async () => "ok");
    await saveThenDeploy(false, async () => saved, deploy);
    expect(deploy).toHaveBeenCalledWith("svc-1", false);
  });

  test("un enregistrement refusé n'envoie rien", async () => {
    const deploy = vi.fn(async () => "ok");
    const refused = new Error("refused");
    await expect(
      saveThenDeploy(
        true,
        async () => {
          throw refused;
        },
        deploy,
      ),
    ).rejects.toBe(refused);
    expect(deploy).not.toHaveBeenCalled();
  });
});

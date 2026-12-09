import { describe, expect, it } from "vitest";

import { ApiError } from "../api/client";
import type { ServiceRequest } from "../api/directory";
import { answerQuestion, sendAsking, type LocalRegistryQuestion } from "./useLocalRegistryQuestions";

function body(name: string): ServiceRequest {
  return {
    machine_id: "m1",
    name,
    title: "",
    nature: "application",
    category: "",
    origin: "compose",
    compose_project: "essai",
    public_url: "",
    provides: [],
    units: [{ id: "", name, image: "127.0.0.1:5000/essai/app", version: "1.0", digest: "", container_name: "", systemd_unit: "", data_mounts: [], ports: [], update_policy: "watch", command: [], entrypoint: [], memory_limit_mb: 0, env: {}, env_help: {}, expose: [], depends_on: [], health: null }],
    environment_id: "",
  };
}

function question(name: string): LocalRegistryQuestion {
  return { key: 1, name, body: body(name) };
}

describe("sendAsking", () => {
  // R-D1-16 : le refus faute d'accord remet le corps envoyé à la question.
  it("remet le corps refusé faute d'accord, et l'erreur suit son cours", async () => {
    const asked: ServiceRequest[] = [];
    const sent = body("app");
    const sending = sendAsking(sent, () => Promise.reject(new ApiError(422, "directory.registry_local")), (refused) => asked.push(refused));
    await expect(sending).rejects.toMatchObject({ code: "directory.registry_local" });
    expect(asked).toEqual([sent]);
  });

  it("un autre refus ne pose pas la question", async () => {
    const asked: ServiceRequest[] = [];
    await expect(sendAsking(body("app"), () => Promise.reject(new ApiError(409, "directory.name_taken")), (refused) => asked.push(refused))).rejects.toBeInstanceOf(ApiError);
    expect(asked).toEqual([]);
  });
});

describe("answerQuestion", () => {
  it("Confirmer renvoie le même corps avec l'accord, et retire la question une fois le renvoi fini", () => {
    const asked = question("app");
    const resent: ServiceRequest[] = [];
    const removed: string[] = [];
    let settle = () => {};
    answerQuestion(
      asked,
      true,
      (sent, settled) => {
        resent.push(sent);
        settle = settled;
      },
      (done) => removed.push(done.name),
    );
    expect(resent).toEqual([{ ...asked.body, local_registry: true }]);
    // Pendant le renvoi, la question reste : la suivante n'arrive pas sur une écriture en cours.
    expect(removed).toEqual([]);
    settle();
    expect(removed).toEqual(["app"]);
  });

  it("Annuler retire la question sans rien écrire", () => {
    const resent: ServiceRequest[] = [];
    const removed: string[] = [];
    answerQuestion(question("app"), false, (sent) => resent.push(sent), (done) => removed.push(done.name));
    expect(resent).toEqual([]);
    expect(removed).toEqual(["app"]);
  });
});

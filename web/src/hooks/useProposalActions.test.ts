import { expect, test, vi } from "vitest";

import { ApiError } from "../api/client";
import type { ProposalResponse, ServiceRequest } from "../api/directory";
import { answerQuestion, sendAsking, type LocalRegistryQuestion } from "./useLocalRegistryQuestions";
import { acceptEach, acceptProposal } from "./useProposalActions";

// La base : chaque proposition se relit sous le nom de son conteneur ; les
// images de c1 et c3 viennent d'un registre local, refusées sans l'accord.
const writes = vi.hoisted(() => [] as ServiceRequest[]);
vi.mock("../api/directory", async () => {
  const { ApiError: Refusal } = await import("../api/client");
  return {
    fetchProposal: (containerID: string): Promise<ProposalResponse> =>
      Promise.resolve({
        definition: {
          machine_id: "m1",
          name: containerID,
          title: "",
          nature: "application",
          category: "",
          origin: "container",
          compose_project: "",
          public_url: "",
          provides: [],
          units: [{ id: "", name: containerID, image: "127.0.0.1:5000/essai/app", version: "1.0", digest: "", container_name: containerID, systemd_unit: "", data_mounts: [], ports: [] }],
          environment_id: "",
        },
      }),
    saveDeclaredService: (_id: string | undefined, body: ServiceRequest) => {
      writes.push(body);
      if (body.local_registry !== true && body.name !== "c2") {
        return Promise.reject(new Refusal(422, "directory.registry_local"));
      }
      return Promise.resolve({ id: `svc_${body.name}` });
    },
  };
});

const targets = [
  { containerID: "c1", name: "traefik" },
  { containerID: "c2", name: "authelia" },
  { containerID: "c3", name: "crowdsec" },
];

test("une acceptation refusée n'arrête pas les autres, et l'écran sait lesquelles", async () => {
  const seen: string[] = [];
  const result = await acceptEach(targets, async (target) => {
    seen.push(target.containerID);
    if (target.containerID === "c2") {
      throw new ApiError(409, "internal", "");
    }
  });
  expect(seen).toEqual(["c1", "c2", "c3"]);
  expect(result).toMatchObject({ total: 3, accepted: 2 });
  expect(result.refused.map((refusal) => refusal.name)).toEqual(["authelia"]);
});

test("tout passe : aucune refusée", async () => {
  const result = await acceptEach(targets, async () => undefined);
  expect(result).toEqual({ total: 3, accepted: 3, refused: [] });
});

// « Tout accepter » avec deux images d'un registre local (R-D1-16) : celle
// qui passe reste acceptée, les deux autres reçoivent la question une par
// une, dans l'ordre ; Confirmer renvoie le corps déjà envoyé avec l'accord,
// sans relire la proposition ; Annuler n'écrit rien.
test("Tout accepter : la question du registre local une par une, l'acceptée reste acceptée", async () => {
  writes.length = 0;
  let queue: LocalRegistryQuestion[] = [];
  const send: Parameters<typeof acceptProposal>[1] = (name, body, save) =>
    sendAsking(body, save, (refused) => {
      queue = [...queue, { key: queue.length + 1, name, body: refused }];
    });
  const result = await acceptEach(targets, (target) => acceptProposal(target, send));
  expect(result).toEqual({ total: 3, accepted: 1, refused: [] });
  expect(writes.map((body) => body.name)).toEqual(["c1", "c2", "c3"]);
  expect(queue.map((question) => question.name)).toEqual(["traefik", "crowdsec"]);
  const firstSent = writes[0]!;

  const remove = (done: LocalRegistryQuestion) => {
    queue = queue.filter((question) => question.key !== done.key);
  };
  const { saveDeclaredService } = await import("../api/directory");
  let resending: Promise<unknown> = Promise.resolve();
  const resend = (body: ServiceRequest, settled: () => void) => {
    resending = saveDeclaredService(undefined, body).then(settled);
  };

  writes.length = 0;
  answerQuestion(queue[0]!, true, resend, remove);
  await resending;
  expect(writes).toEqual([{ ...firstSent, local_registry: true }]);
  expect(queue.map((question) => question.name)).toEqual(["crowdsec"]);

  answerQuestion(queue[0]!, false, resend, remove);
  expect(writes).toHaveLength(1);
  expect(queue).toEqual([]);
});

import { expect, test } from "vitest";

import { ApiError } from "../api/client";
import { acceptEach } from "./useProposalActions";

const targets = [
  { containerID: "c1", name: "traefik" },
  { containerID: "c2", name: "authelia" },
  { containerID: "c3", name: "crowdsec" },
];

test("une acceptation refusée n'arrête pas les autres, et l'écran sait lesquelles", async () => {
  const seen: string[] = [];
  const result = await acceptEach(targets, async (containerID) => {
    seen.push(containerID);
    if (containerID === "c2") {
      throw new ApiError(409, "internal", "");
    }
  });
  expect(seen).toEqual(["c1", "c2", "c3"]);
  expect(result.total).toBe(3);
  expect(result.refused.map((refusal) => refusal.name)).toEqual(["authelia"]);
});

test("tout passe : aucune refusée", async () => {
  const result = await acceptEach(targets, async () => undefined);
  expect(result).toEqual({ total: 3, refused: [] });
});

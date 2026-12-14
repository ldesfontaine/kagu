import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, test, vi } from "vitest";

import type { TokenResponse } from "../../api/machines";
import { CloudInitPanel } from "./CloudInitPanel";

vi.mock("../../i18n/context", () => ({ useT: () => (key: string) => key }));

const boxes: { value: string; token?: string }[] = [];

vi.mock("../../components/Copy", () => ({
  TokenBox: ({ value }: { value: string }) => {
    boxes.push({ value });
    return <code>{value}</code>;
  },
  CommandLine: ({ command, token }: { command: string; token?: string }) => {
    boxes.push({ value: command, ...(token === undefined ? {} : { token }) });
    return <code>{command}</code>;
  },
}));

beforeEach(() => {
  boxes.length = 0;
});

const token: TokenResponse = {
  id: "0123456789abcdef",
  name: "web-1",
  token: "kg_secret",
  set: "manage",
  command: "curl -fsSL https://example.org/install.sh | sudo sh -s -- join --server https://kagu.example.org --server-key SHA256:abc --rights manage",
  cloud_init: "#cloud-config\nwrite_files: []\n",
  reenroll_lines: [],
  expires_at: new Date(Date.now() + 3_480_000).toISOString(),
};

// R-E6-2 : l'onglet dit qu'un LXC n'a pas de cloud-init et montre la ligne join.
test("TestR_E6_2 : le bloc, la phrase du LXC et la ligne join", () => {
  const markup = renderToStaticMarkup(<CloudInitPanel token={token} />);
  expect(markup).toContain("machine.join_cloud_init_lxc");
  expect(markup).toContain("machine.join_cloud_init_block_check");
  // La phrase de la ligne join ne vaut que sous la ligne, pas sous le bloc.
  expect(markup).not.toContain("machine.join_line_check");
  expect(boxes).toEqual([{ value: token.cloud_init }, { value: token.command, token: "kg_secret" }]);
});

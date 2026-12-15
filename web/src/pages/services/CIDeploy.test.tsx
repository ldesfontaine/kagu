import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, expect, it, vi } from "vitest";

import type { APIToken } from "../../api/apiTokens";
import type { DeclaredServiceDetail } from "../../api/directory";
import { CIDeploy } from "./CIDeploy";

const shown = vi.hoisted(() => ({ tokens: [] as APIToken[] }));

vi.mock("../../i18n/context", () => ({ useT: () => (key: string) => key }));
vi.mock("../../hooks/useAction", () => ({ useAction: () => ({ busy: false, error: null, run: () => undefined }) }));
vi.mock("../../api/apiTokens", () => ({
  useAPITokens: () => ({ data: { tokens: shown.tokens, lifetimes: { days: [7, 30, 90], default_days: 90 } }, error: null, reload: () => undefined }),
  createAPIToken: () => Promise.resolve(),
}));

const wiki = { id: "svc_7f3k2q", name: "wiki", units: [{ name: "app" }] } as DeclaredServiceDetail;
const address = "https://kagu.exemple.fr";

beforeEach(() => {
  shown.tokens = [];
});

it("TestR_D8_8_TheBlockIsFoldedAndClosedUnderAutomate : replié, fermé, sous « Automatiser »", () => {
  const markup = renderToStaticMarkup(<CIDeploy service={wiki} address={address} />);
  expect(markup).toContain("<details");
  expect(markup).not.toMatch(/<details[^>]* open/);
  expect(markup).toContain("ci.fold");
  expect(markup).toContain("ci.explain");
});

it("sans jeton, « Créer un jeton » est offert et aucune ligne n'est montrée", () => {
  const markup = renderToStaticMarkup(<CIDeploy service={wiki} address={address} />);
  expect(markup).toContain("ci.create");
  expect(markup).not.toContain("/actions/deploy");
});

it("TestR_D8_8_TheCurlLineCarriesTheServiceIDAndTheAddress : avec un jeton, la ligne est remplie, le jeton n'est que son préfixe", () => {
  shown.tokens = [{ id: "t1", name: "ci-wiki", masked: "kgk_ab…", usage: "ci", services: ["svc_7f3k2q"], expires_at: "2027-03-01T10:00:00Z" } as APIToken];
  const markup = renderToStaticMarkup(<CIDeploy service={wiki} address={address} />);
  expect(markup).toContain("https://kagu.exemple.fr/api/directory/services/svc_7f3k2q/actions/deploy");
  expect(markup).toContain("kgk_ab…");
  expect(markup).toContain("deploy-kagu.sh");
  expect(markup).not.toContain("ci.create");
  expect(markup).not.toContain("ci.once");
});

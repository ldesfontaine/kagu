import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import type { APIToken, APITokensState, ReachEnvironment, ReachService, ReadOffer, VerbOffer } from "../../api/apiTokens";
import { APITokensBlock } from "./APITokensBlock";
import { tokensOfUsage } from "../../lib/agentsPage";
import { connectedTokenForm, emptyReachForm, emptyTokenForm, tokenRequestOf } from "../../lib/apiTokens";
import { ReachChoices } from "../settings/ReachChoices";
import { ReadChoices } from "../settings/ReadChoices";
import { VerbChoices } from "../settings/VerbChoices";

// Sans serveur, la traduction rend la clé et ses arguments : le test lit ce que la page demande.
vi.mock("../../i18n/context", () => ({
  useT:
    () =>
    (key: string, ...args: (string | number)[]) =>
      args.length === 0 ? key : `${key}(${args.join("|")})`,
  useI18n: () => ({ language: "fr" }),
}));

const offers: VerbOffer[] = [
  { id: "probe.pause", label: "api_token.verb_probe_pause", summary: "api_token.verb_probe_pause_text", reverse: "probe.resume", level: 1, confirm: false },
  { id: "probe.resume", label: "api_token.verb_probe_resume", summary: "api_token.verb_probe_resume_text", reverse: "probe.pause", level: 1, confirm: false },
];

const reads: ReadOffer[] = [{ id: "third.read", label: "api_token.read_logs_read", summary: "api_token.read_logs_read_text" }];

function token(over: Partial<APIToken>): APIToken {
  return {
    id: "t1",
    name: "agent",
    client: "Claude Code",
    masked: "kgk_ab…",
    scope: "read",
    usage: "agent",
    verbs: [],
    machines: null,
    guests: null,
    environments: null,
    services: null,
    created_at: "2026-10-28T10:00:00Z",
    expires_at: "2027-01-26T10:00:00Z",
    last_used_at: null,
    narrowed_at: null,
    requests_suspended_at: null,
    ...over,
  };
}

const environments: ReachEnvironment[] = [
  { id: "e1", project: "blog", name: "production" },
  { id: "e2", project: "blog", name: "essai" },
];

const services: ReachService[] = [
  { id: "s1", name: "wordpress", environment_id: "e1" },
  { id: "s2", name: "wordpress-essai", environment_id: "e2" },
];

function state(tokens: APIToken[]): APITokensState {
  return {
    tokens,
    machines: [
      { id: "m1", name: "vps-1" },
      { id: "m2", name: "vps-2" },
    ],
    environments,
    services,
    limit: 16,
    lifetimes: { days: [7, 30, 90], default_days: 90 },
    verbs: offers,
    reads,
    env: { mcp_host: "127.0.0.1", kagu_url: "http://127.0.0.1:8080" },
    connect: { usage: "agent", scope: "write", verbs: ["probe.pause", "third.read"], days: 90 },
  };
}

test("chaque verbe se coche avec son libellé, sa phrase et son inverse, et rien n'est coché d'avance", () => {
  const markup = renderToStaticMarkup(<VerbChoices offers={offers} chosen={[]} onToggle={() => {}} />);
  expect(markup).toContain("api_token.verb_probe_pause_text");
  expect(markup).toContain("api_token.verb_reverse(api_token.verb_probe_resume)");
  expect(markup).toContain("api_token.verbs_none");
  expect(markup).not.toContain("checked");
});

test("un verbe à confirmation le dit au lieu de donner un inverse", () => {
  const confirming: VerbOffer = {
    id: "machine.delete",
    label: "api_token.verb_machine_delete",
    summary: "api_token.verb_machine_delete_text",
    reverse: "",
    level: 2,
    confirm: true,
  };
  const markup = renderToStaticMarkup(<VerbChoices offers={[confirming, ...offers]} chosen={[]} onToggle={() => {}} />);
  expect(markup.match(/api_token\.verb_confirm/g)).toHaveLength(1);
  expect(markup.match(/api_token\.verb_reverse/g)).toHaveLength(2);
});

test("un verbe coché est montré coché, et l'avertissement de l'absence de verbe disparaît", () => {
  const markup = renderToStaticMarkup(<VerbChoices offers={offers} chosen={["probe.pause"]} onToggle={() => {}} />);
  expect(markup.match(/checked/g)).toHaveLength(1);
  expect(markup).not.toContain("api_token.verbs_none");
});

test("la liste montre la portée de chaque jeton et les libellés de ses verbes", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock
      state={state([
        token({ id: "r", name: "lecteur" }),
        token({ id: "w", name: "agent", scope: "write", verbs: ["probe.pause"] }),
        token({ id: "m", name: "muet", scope: "write" }),
      ])}
      reload={() => {}}
    />,
  );
  expect(markup).toContain("api_token.scope_read");
  expect(markup).toContain("api_token.scope_write : api_token.verb_probe_pause");
  expect(markup).toContain("api_token.scope_write : api_token.verbs_none_list");
});

test("le formulaire de « Nouveau jeton » part en lecture : ni verbes ni avertissement d'écriture avant le choix", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([token({})])} reload={() => {}} />);
  expect(markup).toContain("api_token.new_title");
  expect(markup).not.toContain("api_token.more_settings");
  expect(markup).toContain("api_token.scope_label");
  expect(markup).not.toContain("api_token.write_warn");
  expect(markup).not.toContain("api_token.verb_probe_pause");
});

test("la liste montre la portée machines d'un jeton limité, et propose de la modifier à l'écriture seule", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock
      state={state([token({ id: "r", name: "lecteur" }), token({ id: "w", name: "agent", scope: "write", verbs: ["probe.pause"], machines: ["m2"] })])}
      reload={() => {}}
    />,
  );
  expect(markup).toContain("api_token.reach_machines_value(vps-2)");
  expect(markup.match(/api_token\.reach_edit/g)).toHaveLength(1);
});

test("le formulaire en écriture offre toutes/certaines machines, sans choix d'invités avant un verbe Proxmox", () => {
  const markup = renderToStaticMarkup(
    <ReachChoices machines={state([]).machines} environments={environments} services={services} values={emptyReachForm()} withGuests={false} idPrefix="x" onChange={() => {}} />,
  );
  expect(markup).toContain("api_token.reach_machines_all");
  expect(markup).not.toContain("api_token.reach_guests_all");
  expect(markup).not.toContain("vps-1");
});

test("« certaines machines » liste les machines à cocher, et dit qu'aucune cochée n'agit sur rien", () => {
  const values = { ...emptyReachForm(), machinesMode: "some" as const, machines: ["m1"] };
  const markup = renderToStaticMarkup(
    <ReachChoices machines={state([]).machines} environments={environments} services={services} values={values} withGuests={true} idPrefix="x" onChange={() => {}} />,
  );
  expect(markup).toContain("vps-1");
  expect(markup).toContain("vps-2");
  expect(markup.match(/checked/g)).toHaveLength(1);
  expect(markup).toContain("api_token.reach_guests_all");
  const none = renderToStaticMarkup(
    <ReachChoices
      machines={state([]).machines}
      environments={environments}
      services={services}
      values={{ ...values, machines: [] }}
      withGuests={false}
      idPrefix="x"
      onChange={() => {}}
    />,
  );
  expect(none).toContain("api_token.reach_machines_none");
});

test("des invités limités montrent le champ des numéros, et un numéro invalide est dit", () => {
  const values = { ...emptyReachForm(), guestsMode: "some" as const, guests: "200 abc" };
  const markup = renderToStaticMarkup(
    <ReachChoices machines={[]} environments={environments} services={services} values={values} withGuests={true} idPrefix="x" onChange={() => {}} />,
  );
  expect(markup).toContain("api_token.reach_guests_label");
  expect(markup).toContain("api_token.reach_guests_invalid");
});

test("le formulaire dit où vit le jeton, pour un client local et pour mcp-maison (R-G2-8)", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([])} reload={() => {}} />);
  expect(markup).toContain("api_token.home");
});

test("la case « lire les journaux » se coche exprès, sur toute portée, et rien n'est coché d'avance", () => {
  const unchecked = renderToStaticMarkup(<ReadChoices offers={reads} chosen={[]} onToggle={() => {}} />);
  expect(unchecked).toContain("api_token.read_logs_read_text");
  expect(unchecked).not.toContain("checked");
  expect(renderToStaticMarkup(<ReadChoices offers={reads} chosen={["third.read"]} onToggle={() => {}} />).match(/checked/g)).toHaveLength(1);
  // Le formulaire la propose avant tout choix de portée : elle ne dépend pas de l'écriture.
  expect(renderToStaticMarkup(<APITokensBlock state={state([])} reload={() => {}} />)).toContain("api_token.read_logs_read");
});

test("la case part dans verbs, en lecture comme en écriture ; sans case, une lecture n'envoie aucun verbe", () => {
  const form = { ...emptyTokenForm(90), name: "agent" };
  expect(tokenRequestOf(form)).toEqual({ name: "agent", client: "", expires_in_days: 90, scope: "read" });
  expect(tokenRequestOf({ ...form, reads: ["third.read"], verbs: ["probe.pause"] })).toEqual({
    name: "agent",
    client: "",
    expires_in_days: 90,
    scope: "read",
    verbs: ["third.read"],
  });
  expect(tokenRequestOf({ ...form, scope: "write", reads: ["third.read"], verbs: ["probe.pause"] })).toMatchObject({ scope: "write", verbs: ["probe.pause", "third.read"] });
});

test("la liste dit la case d'un jeton en lecture", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([token({ id: "r", name: "lecteur", verbs: ["third.read"] })])} reload={() => {}} />);
  expect(markup).toContain("api_token.scope_read : api_token.read_logs_read");
});

test("R-A4-19 : le formulaire demande le client du jeton et la liste le dit", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([token({ id: "r", name: "lecteur", client: "Claude Code sur mon portable" })])} reload={() => {}} />);
  expect(markup).toContain("api_token.client_label");
  expect(markup).toContain('id="api-token-client"');
  expect(markup).toContain("Claude Code sur mon portable");
  expect(tokenRequestOf({ ...emptyTokenForm(90), name: "agent", client: "mcp-maison" })).toMatchObject({ client: "mcp-maison" });
});

test("le formulaire en écriture offre tous/certains environnements et tous/certains services, sans liste avant le choix", () => {
  const markup = renderToStaticMarkup(
    <ReachChoices machines={[]} environments={environments} services={services} values={emptyReachForm()} withGuests={false} idPrefix="x" onChange={() => {}} />,
  );
  expect(markup).toContain("api_token.reach_environments_all");
  expect(markup).toContain("api_token.reach_services_all");
  expect(markup).not.toContain("blog / production");
  expect(markup).not.toContain("wordpress");
});

test("certains environnements se cochent par « projet / environnement », et seuls leurs services sont offerts", () => {
  const values = { ...emptyReachForm(), environmentsMode: "some" as const, environments: ["e2"], servicesMode: "some" as const };
  const markup = renderToStaticMarkup(
    <ReachChoices machines={[]} environments={environments} services={services} values={values} withGuests={false} idPrefix="x" onChange={() => {}} />,
  );
  expect(markup).toContain("blog / production");
  expect(markup).toContain("blog / essai");
  expect(markup).toContain("wordpress-essai");
  expect(markup).not.toContain(">wordpress<");
  expect(markup).toContain("api_token.reach_services_none");
  const none = renderToStaticMarkup(
    <ReachChoices machines={[]} environments={environments} services={services} values={{ ...values, environments: [] }} withGuests={false} idPrefix="x" onChange={() => {}} />,
  );
  expect(none).toContain("api_token.reach_environments_none");
  expect(none).toContain("api_token.reach_services_empty");
});

test("la liste dit les environnements et les services d'un jeton limité", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock state={state([token({ id: "w", name: "agent", scope: "write", verbs: ["probe.pause"], environments: ["e1"], services: ["s1"] })])} reload={() => {}} />,
  );
  expect(markup).toContain("api_token.reach_environments_value(blog / production)");
  expect(markup).toContain("api_token.reach_services_value(wordpress)");
});

test("l'échéance d'un jeton est toujours une date, et aucune durée n'est sans échéance", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([token({})])} reload={() => {}} />);
  // La date d'échéance, à l'heure locale du test.
  expect(markup).toMatch(/2027-01-2\d \d\d:00:00/);
  expect(markup).toContain("api_token.lifetime_days(90)");
  expect(markup).not.toContain("lifetime_never");
  expect(markup).not.toContain("expires_never");
});

test("un jeton resserré par la mise à jour le dit, un autre non", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock state={state([token({ id: "a", name: "ancien", narrowed_at: "2026-12-01T10:00:00Z" }), token({ id: "n", name: "neuf" })])} reload={() => {}} />,
  );
  expect(markup.match(/api_token\.narrowed/g)).toHaveLength(1);
});

test("« Tout révoquer » ne se montre qu'avec au moins un jeton", () => {
  expect(renderToStaticMarkup(<APITokensBlock state={state([])} reload={() => {}} />)).not.toContain("api_token.revoke_all");
  expect(renderToStaticMarkup(<APITokensBlock state={state([token({})])} reload={() => {}} />)).toContain("api_token.revoke_all");
});

test("un jeton aux demandes suspendues le dit et offre « Relancer » ; un autre non", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock state={state([token({ id: "s", name: "bavard", requests_suspended_at: "2026-10-28T10:30:00Z" }), token({ id: "o", name: "calme" })])} reload={() => {}} />,
  );
  expect(markup.match(/api_token\.requests_suspended/g)).toHaveLength(1);
  expect(markup.match(/api_token\.requests_resume/g)).toHaveLength(1);
});

// R-G2-10 : sans jeton d'agent IA, le bloc s'ouvre sur « Brancher un agent IA » :
// l'écriture, les verbes et la case que le serveur coche d'avance, aucune portée
// limitée, le reste sous « Plus de réglages ». Un jeton d'intégration continue
// ne compte pas : il n'est pas un agent.
test("R-G2-10 : sans jeton d'agent IA, le bloc s'ouvre sur « Brancher un agent IA », valeurs préremplies par le serveur", () => {
  for (const tokens of [[], [token({ id: "c", name: "ci-web", usage: "ci", scope: "write", verbs: ["service.deploy"] })]]) {
    const markup = renderToStaticMarkup(<APITokensBlock state={state(tokens)} reload={() => {}} />);
    expect(markup).toContain("api_token.connect_title");
    expect(markup).toContain("api_token.more_settings");
    expect(markup).toContain("api_token.scope_write");
    expect(markup.match(/type="checkbox" class="checkbox" checked=""/g)).toHaveLength(2);
    expect(markup).toContain("api_token.reach_environments_all");
  }
});

test("R-G2-10 : avec un jeton d'agent IA, le bloc s'ouvre sur « Nouveau jeton », vide", () => {
  const markup = renderToStaticMarkup(<APITokensBlock state={state([token({})])} reload={() => {}} />);
  expect(markup).toContain("api_token.new_title");
  expect(markup).not.toContain("api_token.connect_title");
  expect(markup).not.toContain("checked");
});

test("R-G2-10 : la requête de « Brancher » porte l'écriture, les verbes et la case du serveur, et aucune portée", () => {
  const form = { ...connectedTokenForm(state([])), name: "mon agent", client: "Claude Code" };
  expect(form.scope).toBe("write");
  expect(form.days).toBe(90);
  expect(tokenRequestOf(form)).toEqual({ name: "mon agent", client: "Claude Code", expires_in_days: 90, scope: "write", verbs: ["probe.pause", "third.read"] });
});

// R-G2-6 : l'usage de chaque jeton est affiché, et le filtre les sépare.
test("R-G2-6 : chaque jeton dit son usage", () => {
  const markup = renderToStaticMarkup(
    <APITokensBlock state={state([token({ id: "a", name: "agent" }), token({ id: "c", name: "ci-web", usage: "ci", scope: "write", verbs: ["probe.pause"] })])} reload={() => {}} />,
  );
  expect(markup).toContain("api_token.usage_agent");
  expect(markup).toContain("api_token.usage_ci");
  expect(markup).toContain("api_token.filter_all");
});

test("R-G2-6 : le filtre garde les jetons de l'usage choisi", () => {
  const tokens = [token({ id: "a", name: "agent" }), token({ id: "c", name: "ci-web", usage: "ci" }), token({ id: "b", name: "autre" })];
  expect(tokensOfUsage(tokens, "all").map((one) => one.id)).toEqual(["a", "c", "b"]);
  expect(tokensOfUsage(tokens, "agent").map((one) => one.id)).toEqual(["a", "b"]);
  expect(tokensOfUsage(tokens, "ci").map((one) => one.id)).toEqual(["c"]);
});

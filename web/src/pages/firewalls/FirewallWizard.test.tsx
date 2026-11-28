import { renderToStaticMarkup } from "react-dom/server";
import { expect, test, vi } from "vitest";

import { ApiError } from "../../api/client";
import { FirewallWizard } from "./FirewallWizard";

// Sans serveur, la traduction rend la clé ; l'écriture finale a été refusée.
const refused = vi.hoisted(() => ({ error: null as unknown }));
vi.mock("../../i18n/context", () => ({ useT: () => (key: string) => key }));
vi.mock("react-router", () => ({ useNavigate: () => () => undefined, useParams: () => ({}) }));
vi.mock("../../api/firewalls", () => ({
  firewallKinds: ["opnsense"],
  useFirewall: () => ({ data: null, error: null }),
  declareFirewall: () => Promise.resolve(),
  redeclareFirewall: () => Promise.resolve(),
}));
vi.mock("../../hooks/useAction", () => ({ useAction: () => ({ run: () => undefined, busy: false, error: refused.error }) }));

function renderRefusedBy(code: string): string {
  refused.error = new ApiError(422, code);
  return renderToStaticMarkup(<FirewallWizard />);
}

test("le secret refusé par le serveur ramène à l'étape de la clé et se dit sous le champ", () => {
  const markup = renderRefusedBy("firewall.secret_invalid");
  const field = markup.indexOf('id="firewall-secret"');
  const alert = markup.indexOf('role="alert"');
  expect(field).toBeGreaterThan(-1);
  expect(alert).toBeGreaterThan(field);
  expect(markup.slice(alert)).toContain("firewall.secret_invalid");
});

test("la clé refusée ramène à la même étape", () => {
  const markup = renderRefusedBy("firewall.key_invalid");
  expect(markup).toContain('id="firewall-key"');
  expect(markup).toContain("firewall.key_invalid");
});

test("un refus qu'aucune étape ne déclare reste sur le récapitulatif, sans ramener", () => {
  const markup = renderRefusedBy("firewall.unreachable");
  expect(markup).not.toContain('id="firewall-secret"');
  expect(markup).toContain('id="firewall-name"');
});

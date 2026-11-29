import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { StatusPill } from "./StatusPill";

function render(word: string, tone: string): string {
  return renderToStaticMarkup(<StatusPill word={word} tone={tone} />);
}

describe("StatusPill", () => {
  it("rend le mot et le ton reçus tels quels", () => {
    expect(render("En ligne", "ok")).toBe('<span class="pill pill-ok"><span class="pill-label">En ligne</span></span>');
    expect(render("À renouveler", "warn")).toContain("pill-warn");
    expect(render("En échec", "danger")).toContain("pill-danger");
    expect(render("Arrêté", "neutral")).toContain("pill-neutral");
    expect(render("Proxy", "accent")).toContain("pill-accent");
  });

  it("garde neutre un ton que le front ne connaît pas, jamais vert", () => {
    for (const tone of ["degraded", "OK", "", "pill-ok", "ok "]) {
      const markup = render("Dégradé", tone);
      expect(markup).toContain("pill-neutral");
      expect(markup).not.toContain("pill-ok");
    }
  });

  it("R-OBJ-10 : StatusPill ne porte que le mot de l'état, jamais une machine ni un environnement", () => {
    expect(render("En ligne", "ok").replace(/<[^>]*>/g, "")).toBe("En ligne");
    // @ts-expect-error : la puce n'a pas de place pour une machine.
    renderToStaticMarkup(<StatusPill word="En ligne" tone="ok" machine="vps-paris-1" />);
    // @ts-expect-error : ni pour un environnement.
    renderToStaticMarkup(<StatusPill word="En ligne" tone="ok" environment="production" />);
    // @ts-expect-error : ni pour un contenu de plus.
    renderToStaticMarkup(<StatusPill word="En ligne" tone="ok">vps-paris-1</StatusPill>);
  });
});

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test, vi } from "vitest";

import { ServiceFileEditor } from "./ServiceFileEditor";

vi.mock("../i18n/context", () => ({
  useT: () => (key: string, ...args: unknown[]) => (args.length === 0 ? key : `${key}(${args.join("|")})`),
  useFileReference: () => "{{kagu:%s}}",
}));

function render(value: string): string {
  return renderToStaticMarkup(<ServiceFileEditor label="nginx.conf" value={value} onChange={() => {}} onReplace={() => {}} />);
}

describe("ServiceFileEditor", () => {
  test("files.intro en tête, un numéro par ligne, le texte tel quel, la phrase du montage dessous", () => {
    const markup = render("a\nb\nc");
    expect(markup.indexOf("files.intro")).toBeGreaterThan(-1);
    expect(markup.indexOf("files.intro")).toBeLessThan(markup.indexOf("<textarea"));
    expect(markup.indexOf("files.mount")).toBeGreaterThan(markup.indexOf("</textarea>"));
    expect(markup.match(/<span class="line">/g)).toHaveLength(3);
    expect(markup).toContain("files.mount");
    expect(markup).toContain('aria-label="nginx.conf"');
    expect(markup).not.toContain("files.replace_with_variable");
  });

  test("une ligne qui ressemble à un secret a son numéro marqué et propose « Remplacer par une variable »", () => {
    const markup = render("listen 80;\npassword = abc123\n");
    expect(markup).toContain('class="line line-flagged"');
    expect(markup).toContain("files.looks_secret_line(2)");
    expect(markup).toContain("files.replace_with_variable");
  });

  test("une valeur citée par référence n'est pas marquée", () => {
    expect(render("password = {{kagu:SMTP_PASSWORD}}")).not.toContain("line-flagged");
  });

  test("l'éditeur montre le fichier déclaré : la référence, jamais une valeur remplie", () => {
    expect(render("password = {{kagu:SMTP_PASSWORD}}")).toContain("{{kagu:SMTP_PASSWORD}}");
  });
});

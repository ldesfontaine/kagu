import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { CommandLine, TokenBox } from "./Copy";

vi.mock("../i18n/context", () => ({ useT: () => (key: string) => key }));

const command = "curl -fsSL https://versions.example.org/install.sh | sudo sh -s -- join --server https://cloud.example.org --rights observe";

describe("CommandLine", () => {
  it("copie une ligne seule telle qu'elle se montre", () => {
    const line = CommandLine({ command: "sudo kagu upgrade" });
    expect(line.type).toBe(TokenBox);
    expect(line.props).toEqual({ value: "sudo kagu upgrade", copy: "sudo kagu upgrade" });
  });

  it("copie la commande puis le jeton, d'un seul bouton (R-B1-10)", () => {
    const markup = renderToStaticMarkup(<CommandLine command={command} token="kg_secret" />);
    expect(markup.match(/<button/g)).toHaveLength(1);
    expect(CommandLine({ command, token: "kg_secret" }).props.copy).toBe(`${command}\nkg_secret\n`);
  });

  it("ne montre pas le jeton dans le bloc : il ne se lit qu'à part", () => {
    const markup = renderToStaticMarkup(<CommandLine command={command} token="kg_secret" />);
    expect(markup).toContain(command.replace(/&/g, "&amp;"));
    expect(markup).not.toContain("kg_secret");
  });
});

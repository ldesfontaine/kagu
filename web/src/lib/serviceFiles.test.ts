import { describe, expect, test } from "vitest";

import type { ServiceFile, ServiceRequest } from "../api/directory";
import { fileKeyOf, fileNameOf, rememberRead, replaceWithReference, secretLinesOf, variableNameFor, withFiles } from "./serviceFiles";

const reference = "{{kagu:%s}}";

describe("fileNameOf", () => {
  test("le nom est le dernier segment du chemin", () => {
    expect(fileNameOf("/etc/nginx/nginx.conf")).toBe("nginx.conf");
    expect(fileNameOf(" /srv/config.yml ")).toBe("config.yml");
    expect(fileNameOf("")).toBe("");
  });
});

describe("secretLinesOf", () => {
  test("une ligne qui dit password, secret, token ou key, puis = ou : et une valeur", () => {
    const text = ["# réglages", "listen = 80", "smtp_password = abc123", 'api_key: "xyz"', "  TOKEN=abc", "client-secret:s3cr3t", "password ="].join("\n");
    expect(secretLinesOf(text, reference)).toEqual([
      { line: 3, key: "smtp_password" },
      { line: 4, key: "api_key" },
      { line: 5, key: "TOKEN" },
      { line: 6, key: "client-secret" },
    ]);
  });

  test("une valeur déjà citée par référence n'est pas un secret", () => {
    expect(secretLinesOf("password = {{kagu:SMTP_PASSWORD}}\nkey: {{kagu:K}}", reference)).toEqual([]);
  });

  test("un texte sans secret ne marque rien", () => {
    expect(secretLinesOf("server {\n  listen 80;\n  proxy_set_header Host $host;\n}\n", reference)).toEqual([]);
  });
});

describe("variableNameFor", () => {
  test("la clé en capitales, un nom pris prend un suffixe", () => {
    expect(variableNameFor("smtp_password", [])).toBe("SMTP_PASSWORD");
    expect(variableNameFor("api-key", ["API_KEY"])).toBe("API_KEY_2");
    expect(variableNameFor("api-key", ["API_KEY", "API_KEY_2"])).toBe("API_KEY_3");
    expect(variableNameFor("2fa.token", [])).toBe("_2FA_TOKEN");
    expect(variableNameFor("---", [])).toBe("SECRET");
  });
});

describe("replaceWithReference", () => {
  test("la valeur de la ligne devient la référence, le reste ne bouge pas", () => {
    const text = "a = 1\nsmtp_password = abc123\nb = 2\n";
    expect(replaceWithReference(text, 2, reference, "SMTP_PASSWORD")).toBe("a = 1\nsmtp_password = {{kagu:SMTP_PASSWORD}}\nb = 2\n");
    expect(replaceWithReference('key: "x y"', 1, reference, "KEY")).toBe("key: {{kagu:KEY}}");
  });

  test("une ligne qui n'est pas un secret ne change pas", () => {
    expect(replaceWithReference("a = 1", 1, reference, "A")).toBe("a = 1");
    expect(replaceWithReference("a = 1", 7, reference, "A")).toBe("a = 1");
  });

  test("la valeur remplacée ne reste nulle part dans le texte", () => {
    expect(replaceWithReference("password = TEMOIN-7f3a9c2e51", 1, reference, "PASSWORD")).not.toContain("TEMOIN");
  });
});

const file = (unit: string, name: string, content: string): ServiceFile => ({
  unit,
  name,
  path: `/etc/${name}`,
  mount: `/etc/${name}`,
  size: content.length,
  sha256: `sha-${name}`,
  refs: [],
  content,
  pending: false,
});

const request = { units: [{ name: "app" }, { name: "db" }] } as unknown as ServiceRequest;
const files = [file("app", "a.conf", "A"), file("app", "b.conf", "B"), file("db", "c.conf", "C")];

describe("withFiles", () => {
  test("modifier : l'unité porte tous ses fichiers, chacun avec l'empreinte lue, le modifié avec son nouveau texte", () => {
    const sent = withFiles(request, "app", files, { kind: "change", name: "a.conf", content: "A2", readSha256: "sha-a.conf" });
    expect(sent.units[0]).toMatchObject({
      files: [
        { name: "a.conf", path: "/etc/a.conf", content: "A2", read_sha256: "sha-a.conf" },
        { name: "b.conf", path: "/etc/b.conf", content: "B", read_sha256: "sha-b.conf" },
      ],
    });
    expect(sent.units[1]).not.toHaveProperty("files");
  });

  test("R-D4-7 : le fichier modifié part avec l'empreinte du texte sur lequel l'édition est partie, pas celle de la liste relue", () => {
    const sent = withFiles(request, "app", files, { kind: "change", name: "a.conf", content: "A2", readSha256: "sha-opened" });
    expect(sent.units[0]).toMatchObject({
      files: [
        { name: "a.conf", content: "A2", read_sha256: "sha-opened" },
        { name: "b.conf", read_sha256: "sha-b.conf" },
      ],
    });
  });

  test("ajouter : le fichier neuf part d'une empreinte vide", () => {
    const sent = withFiles(request, "db", files, { kind: "add", name: "d.conf", path: "/etc/d.conf", content: "D" });
    expect(sent.units[1]).toMatchObject({
      files: [
        { name: "c.conf", content: "C", read_sha256: "sha-c.conf" },
        { name: "d.conf", path: "/etc/d.conf", content: "D", read_sha256: "" },
      ],
    });
  });

  test("retirer : le fichier n'est plus dans la liste, les autres gardent leur empreinte", () => {
    const sent = withFiles(request, "app", files, { kind: "remove", name: "a.conf" });
    expect(sent.units[0]).toMatchObject({ files: [{ name: "b.conf", read_sha256: "sha-b.conf" }] });
  });

  test("retirer le dernier fichier envoie la liste vide, pas une clé absente", () => {
    const sent = withFiles(request, "db", files, { kind: "remove", name: "c.conf" });
    expect(sent.units[1]).toMatchObject({ files: [] });
  });
});

test("fileKeyOf : l'unité puis le nom", () => {
  expect(fileKeyOf({ unit: "app", name: "a.conf" })).toBe("app/a.conf");
});

test("R-D4-7 : l'empreinte retenue est celle du premier caractère tapé, une liste relue ensuite ne la change pas", () => {
  const first = rememberRead({}, "app/a.conf", "sha-opened");
  const afterReload = rememberRead(first, "app/a.conf", "sha-by-b");
  expect(afterReload["app/a.conf"]).toBe("sha-opened");
  expect(rememberRead(first, "app/b.conf", "sha-b")).toEqual({ "app/a.conf": "sha-opened", "app/b.conf": "sha-b" });
});

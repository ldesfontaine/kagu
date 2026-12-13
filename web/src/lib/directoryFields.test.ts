import { describe, expect, it } from "vitest";

import type { DeclaredService } from "../api/directory";
import { firstDataPath, hasBlankFirstFolder, serviceFormOf, serviceRequestOf, withFirstDataPath } from "./directory";

// T06-36 (ARB-48) : env, expose, depends_on et health sont lus et écrits par
// l'API. Le formulaire ne les édite pas encore (T06-29 pour les variables),
// mais il ne doit pas les effacer : une fiche enregistrée sans y toucher
// renvoie ce que le serveur a rendu. Les clés sont lues par une carte, pour
// que ce test compile avant que les types d'API les portent.

type Keys = Record<string, unknown>;

const fields: Keys = {
  env: { APP_URL: "https://${address}/", PORT: "8080" },
  expose: ["9000"],
  depends_on: ["db"],
  health: null,
};

const dbHealth: Keys = { health: { test: ["pg_isready"], interval: 30, timeout: 5, retries: 3, start_period: 10 } };

function blog(): DeclaredService {
  const unit = (name: string, extra: Keys): DeclaredService["units"][number] =>
    ({
      id: `unit_${name}`, name, kind: "container", image: name, version: "1", digest: "", container_name: "", systemd_unit: "",
      data_mounts: [], ports: [], update_policy: "watch", observed: null, ...extra,
    }) as unknown as DeclaredService["units"][number];
  return {
    id: "svc_1", machine_id: "m1", machine_name: "vps", name: "blog", title: "Blog", nature: "application", category: "",
    category_deduced: "application", category_shown: "application", origin: "compose", compose_project: "blog", public_url: "",
    declared_by: "operator", provides: [], units: [unit("app", fields), unit("db", { env: {}, expose: [], depends_on: [], ...dbHealth })],
    environment_id: "env_1", project_id: "prj_1", variables: [], state: "running", mark: "", adopting: false, model: null, first_account: null, created_at: "2026-10-18T09:00:00Z", updated_at: "2026-10-18T09:00:00Z",
  } as DeclaredService;
}

describe("the four compose keys through the form", () => {
  it("sends back what the server rendered", () => {
    const request = serviceRequestOf(serviceFormOf(blog()));
    const [app, db] = request.units as unknown as [Keys, Keys];
    expect(app.env).toEqual({ APP_URL: "https://${address}/", PORT: "8080" });
    expect(app.expose).toEqual(["9000"]);
    expect(app.depends_on).toEqual(["db"]);
    expect(db.health).toEqual({ test: ["pg_isready"], interval: 30, timeout: 5, retries: 3, start_period: 10 });
  });

  it("sends no key a binary or a container unit has no use for", () => {
    const service = blog();
    service.origin = "binary";
    const request = serviceRequestOf(serviceFormOf(service));
    for (const unit of request.units as unknown as Keys[]) {
      expect(unit.env ?? {}).toEqual({});
      expect(unit.expose ?? []).toEqual([]);
      expect(unit.depends_on ?? []).toEqual([]);
      expect(unit.health ?? null).toBeNull();
    }
  });
});

describe("the folders and the command through the form", () => {
  const twoFolders = () => {
    const service = blog();
    const app = service.units[0] as unknown as Keys;
    app.data_mounts = [
      { name: "data", path: "/var/www/html", dir: "app-data" },
      { name: "uploads", path: "/srv/uploads", dir: "app-uploads" },
    ];
    Object.assign(app, { command: ["node", "server.js"], entrypoint: ["/sbin/tini", "--"], memory_limit_mb: 512 });
    return service;
  };

  it("sends back every folder without its dir, and the command", () => {
    const request = serviceRequestOf(serviceFormOf(twoFolders()));
    const app = request.units[0] as unknown as Keys;
    expect(app.data_mounts).toEqual([
      { name: "data", path: "/var/www/html" },
      { name: "uploads", path: "/srv/uploads" },
    ]);
    expect(app.command).toEqual(["node", "server.js"]);
    expect(app.entrypoint).toEqual(["/sbin/tini", "--"]);
    expect(app.memory_limit_mb).toBe(512);
  });

  it("changes the first folder only, and keeps the others", () => {
    const mounts = serviceFormOf(twoFolders()).units[0]!.dataMounts;
    expect(withFirstDataPath(mounts, "/data")).toEqual([
      { name: "data", path: "/data" },
      { name: "uploads", path: "/srv/uploads" },
    ]);
    // Avec d'autres dossiers, un chemin vide laisse le premier en place.
    expect(withFirstDataPath(mounts, "")).toEqual([
      { name: "data", path: "" },
      { name: "uploads", path: "/srv/uploads" },
    ]);
    expect(withFirstDataPath([{ name: "data", path: "/data" }], "")).toEqual([]);
    expect(withFirstDataPath([], "/data")).toEqual([{ name: "", path: "/data" }]);
    expect(firstDataPath(mounts)).toBe("/var/www/html");
    expect(firstDataPath([])).toBe("");
  });

  it("keeps data and its dir when the field is cleared then typed again", () => {
    const service = twoFolders();
    let form = serviceFormOf(service);
    const unit = () => form.units[0]!;
    const edit = (path: string) => {
      form = { ...form, units: [{ ...unit(), dataMounts: withFirstDataPath(unit().dataMounts, path) }, ...form.units.slice(1)] };
    };
    // Effacé caractère par caractère, puis retapé.
    edit("");
    expect(firstDataPath(unit().dataMounts)).toBe("");
    expect(hasBlankFirstFolder(unit().dataMounts)).toBe(true);
    edit("/var/www/new");

    expect(hasBlankFirstFolder(unit().dataMounts)).toBe(false);
    const app = serviceRequestOf(form).units[0] as unknown as Keys;
    expect(app.data_mounts).toEqual([
      { name: "data", path: "/var/www/new" },
      { name: "uploads", path: "/srv/uploads" },
    ]);
    // Le dir, que le serveur a figé, n'est jamais renvoyé : il reste celui de data.
    expect((service.units[0] as unknown as { data_mounts: { dir: string }[] }).data_mounts.map((mount) => mount.dir)).toEqual(["app-data", "app-uploads"]);
  });
});

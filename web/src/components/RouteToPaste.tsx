import type { AddressRoute } from "../api/directory";
import { useT, type Translate } from "../i18n/context";
import { Note } from "./Card";
import { TokenBox } from "./Copy";

// La route d'une adresse vérifiée seulement : le texte exact que le serveur a
// composé, à coller dans le proxy en place, une forme après l'autre. L'écran
// n'écrit aucune route ; il montre le texte, les notes (des clés du catalogue)
// et, pour un proxy inconnu, la cible seule.
export function RouteToPaste({ route }: { route: AddressRoute }) {
  const t = useT();
  return (
    <div className="stack">
      <strong>{t("address.route_title")}</strong>
      {route.reason === "port_unknown" && <Note tone="neutral">{t("address.route_port_unknown")}</Note>}
      {route.reason === "unsafe" && <Note tone="warn">{t("address.route_unsafe")}</Note>}
      {route.reason === "" && route.proxy === "unknown" && (
        <>
          <Note tone="neutral">{t("address.route_unknown")}</Note>
          <span className="mono">{t("address.route_target", route.target)}</span>
        </>
      )}
      {route.forms.map((form) => (
        <div key={form.form} className="stack">
          <span>{formTitle(t, form.form)}</span>
          <TokenBox value={form.text} lines />
        </div>
      ))}
      {route.notes.map((note) => (
        <Note key={note.key} tone="neutral">
          {t(note.key, ...Object.values(note.args))}
        </Note>
      ))}
    </div>
  );
}

function formTitle(t: Translate, form: AddressRoute["forms"][number]["form"]): string {
  switch (form) {
    case "file":
      return t("address.route_file");
    case "labels":
      return t("address.route_labels");
    case "server":
      return t("address.route_server");
    case "site":
      return t("address.route_site");
  }
}

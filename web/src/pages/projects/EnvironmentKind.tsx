import { Choice } from "../../components/Choice";
import { useT } from "../../i18n/context";

export type EnvironmentKind = "empty" | "copy";

// Le départ d'un environnement ajouté : vide, ou la copie du principal. Le
// choix tient en tête des deux fenêtres, qui se relaient quand il change.
export function EnvironmentKindChoice({ kind, sourceName, onChange }: { kind: EnvironmentKind; sourceName: string; onChange: (kind: EnvironmentKind) => void }) {
  const t = useT();
  return (
    <Choice
      label={t("project.environment_kind_label")}
      name="new-environment-kind"
      choices={["empty", "copy"] as const}
      value={kind}
      text={(choice) => (choice === "copy" ? t("project.environment_kind_copy", sourceName) : t("project.environment_kind_empty"))}
      onChange={onChange}
    />
  );
}

import { useT } from "../i18n/context";
import { Pill } from "./Pill";

// Une clé reconnue ou non (R-E2-4) : le serveur le dit, la pastille le montre.
// Non reconnue, l'aide dit qu'une alerte est ouverte sur chaque machine.
export function RecognitionPill({ recognized }: { recognized: boolean }) {
  const t = useT();
  if (recognized) {
    return <Pill tone="ok">{t("ssh.recognized")}</Pill>;
  }
  return (
    <Pill tone="warn" title={t("ssh.unrecognized_hint")}>
      {t("ssh.unrecognized")}
    </Pill>
  );
}

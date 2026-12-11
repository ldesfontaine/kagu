import type { Finding } from "../api/containers";
import { useT } from "../i18n/context";
import { findingText } from "../lib/containers";
import { Note } from "./Card";
import { Pill } from "./Pill";

interface Props {
  findings: Finding[];
  // Dit « aucun constat » quand la liste est vide (l'inspecteur le dit, la
  // fiche se tait).
  showNone?: boolean;
}

// Les constats d'exposition d'un conteneur : un « warn » en note, les autres
// en texte secondaire.
export function ExposureFindings({ findings, showNone = false }: Props) {
  const t = useT();
  return (
    <>
      {showNone && findings.length === 0 && (
        <Pill tone="ok" dot={false}>
          {t("network.exposure_none")}
        </Pill>
      )}
      {findings.map((finding) =>
        finding.level === "warn" ? (
          <Note tone="warn" key={finding.kind + String(finding.port)}>
            {findingText(t, finding)}
          </Note>
        ) : (
          <span className="secondary" key={finding.kind + String(finding.port)}>
            {findingText(t, finding)}
          </span>
        ),
      )}
    </>
  );
}

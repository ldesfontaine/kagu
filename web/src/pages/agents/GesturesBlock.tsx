import { useState } from "react";

import type { Gesture } from "../../api/gestures";
import { Pill } from "../../components/Pill";
import { Select } from "../../components/Select";
import { SettingBlock } from "../../components/SettingRow";
import { Table } from "../../components/Table";
import { useT } from "../../i18n/context";
import { agentsBlockAnchors, gesturesFiltered, levelsOf, objectsOf, type GestureFilter } from "../../lib/agentsPage";
import { SettingsSection } from "../settings/SettingsSection";

const allChoice = "all";

// Le bloc Gestes (R-G2-5) : la table que le serveur génère du registre, à
// chaque affichage, filtrable par niveau et par objet. Aucune liste n'est
// tenue ici : les niveaux et les objets du filtre sont ceux de la réponse.
export function GesturesBlock({ gestures }: { gestures: readonly Gesture[] }) {
  const t = useT();
  const [filter, setFilter] = useState<GestureFilter>({
    level: null,
    object: null,
  });
  const shown = gesturesFiltered(gestures, filter);
  return (
    <SettingsSection id={agentsBlockAnchors.gestures} titleKey="agents.gestures_title" text={t("agents.gestures_text")}>
      <SettingBlock>
        <div className="cluster">
          <Select
            id="gestures-level"
            aria-label={t("agents.gestures_level")}
            value={filter.level === null ? allChoice : String(filter.level)}
            options={[
              { value: allChoice, label: t("agents.gestures_all_levels") },
              ...levelsOf(gestures).map((level) => ({
                value: String(level),
                label: t(`agents.level_${level}`),
              })),
            ]}
            onChange={(chosen) =>
              setFilter({
                ...filter,
                level: chosen === allChoice ? null : Number(chosen),
              })
            }
          />
          <Select
            id="gestures-object"
            aria-label={t("agents.gestures_object")}
            value={filter.object ?? allChoice}
            options={[
              { value: allChoice, label: t("agents.gestures_all_objects") },
              ...objectsOf(gestures).map((object) => ({
                value: object,
                label: object,
              })),
            ]}
            onChange={(chosen) =>
              setFilter({
                ...filter,
                object: chosen === allChoice ? null : chosen,
              })
            }
          />
        </div>
      </SettingBlock>
      <Table>
        <thead>
          <tr>
            <th>{t("agents.col_gesture")}</th>
            <th>{t("agents.col_object")}</th>
            <th>{t("agents.col_level")}</th>
            <th>{t("agents.col_how")}</th>
          </tr>
        </thead>
        <tbody>
          {shown.map((gesture) => (
            <tr key={`${gesture.id}-${gesture.level}-${gesture.object}`}>
              <td>{gesture.label}</td>
              <td className="secondary">{gesture.object}</td>
              <td className="nowrap">
                <Pill tone={gesture.level >= 3 ? "warn" : "neutral"} small>
                  {t(`agents.level_${gesture.level}`)}
                </Pill>
              </td>
              <td className="secondary">{howOf(gesture)}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </SettingsSection>
  );
}

// Comment un jeton fait le geste : par son verbe (niveaux 1 et 2), par sa
// route (niveau 0), ou pourquoi il ne le fait pas (niveaux 3 et 4).
function howOf(gesture: Gesture): string {
  if (gesture.verb !== "") {
    return gesture.verb;
  }
  if (gesture.route !== null) {
    return `${gesture.route.method} ${gesture.route.path}`;
  }
  return gesture.reason_text;
}

import { useId } from "react";

import { useT } from "../i18n/context";
import { listViews, type ViewMode } from "../lib/viewMode";
import { Icon, type IconName } from "./Icon";
import "./Field.scss";
import "./ViewToggle.scss";

const modes: Record<ViewMode, { icon: IconName; label: string }> = {
  cards: { icon: "grid", label: "entity.view_cards" },
  table: { icon: "list", label: "entity.view_table" },
  map: { icon: "network", label: "entity.view_map" },
};

// La bascule tuiles / tableau d'une liste, et la carte pour Machines : le
// segment des filtres, en icônes ; le nom de chaque vue en info-bulle et pour
// le lecteur d'écran. Le choix se garde par useViewMode, avec les mêmes `offered`.
export function ViewToggle({ mode, onChange, offered = listViews }: { mode: ViewMode; onChange: (mode: ViewMode) => void; offered?: readonly ViewMode[] }) {
  const t = useT();
  const group = useId();
  return (
    <span className="seg view-toggle" role="radiogroup" aria-label={t("entity.view")}>
      {offered.map((choice) => (
        <label key={choice} data-tip={t(modes[choice].label)}>
          <input type="radio" name={group} checked={mode === choice} aria-label={t(modes[choice].label)} onChange={() => onChange(choice)} />
          <span>
            <Icon name={modes[choice].icon} />
          </span>
        </label>
      ))}
    </span>
  );
}

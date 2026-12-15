import { SettingBlock } from "../../components/SettingRow";
import { useT } from "../../i18n/context";
import { agentsBlockAnchors } from "../../lib/agentsPage";
import { SettingsSection } from "../settings/SettingsSection";

// Le bloc Activité : sa place est tenue dans l'ordre de la page ; T11-18 le
// remplit de ce que les jetons ont fait, lu dans l'audit.
export function ActivityBlock() {
  const t = useT();
  return (
    <SettingsSection id={agentsBlockAnchors.activity} titleKey="agents.activity_title" text={t("agents.activity_text")}>
      <SettingBlock>
        <p className="secondary">{t("agents.activity_empty")}</p>
      </SettingBlock>
    </SettingsSection>
  );
}

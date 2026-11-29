import type { ModuleState } from "../../api/counts";
import { manifestExportPath } from "../../api/manifest";
import { Button } from "../../components/Button";
import { Pill } from "../../components/Pill";
import { SettingRow } from "../../components/SettingRow";
import { useT } from "../../i18n/context";
import { moduleHref, moduleSetupHref } from "../../lib/modules";
import { SettingsSection } from "./SettingsSection";

// Paramètres › Modules : les modules de l'installation et s'ils sont
// configurés, puis les pages qui n'ont pas d'entrée dans la barre (06 §1.1 ;
// rien n'est retiré, 01 §11) : les alertes, le journal, l'annuaire en YAML.
// Le bouton d'un module mène à son premier geste, ou à sa page quand il est
// configuré. Les modules d'une machine viennent de son rôle, pas d'ici.
export function ModulesSection({ modules }: { modules: ModuleState[] }) {
  const t = useT();
  return (
    <SettingsSection id="modules" titleKey="settings.section_modules" text={t("settings.modules_intro")}>
      {modules.map((state) => {
        const href = state.configured ? moduleHref(state.id) : moduleSetupHref(state.id);
        return (
          <SettingRow key={state.id} label={t(`module.${state.id}`)} description={t(`module.${state.id}_text`)}>
            <Pill tone={state.configured ? "ok" : "neutral"}>{t(state.configured ? "settings.modules_configured" : "settings.modules_todo")}</Pill>
            {href !== null && (
              <Button small to={href}>
                {t(state.configured ? "settings.modules_open" : "settings.modules_configure")}
              </Button>
            )}
          </SettingRow>
        );
      })}
      <SettingRow label={t("nav.alerts")} description={t("settings.alerts_text")}>
        <Button small to="/alertes">
          {t("settings.modules_open")}
        </Button>
      </SettingRow>
      <SettingRow label={t("nav.audit")} description={t("settings.audit_text")}>
        <Button small to="/journal">
          {t("settings.modules_open")}
        </Button>
      </SettingRow>
      <SettingRow label={t("settings.directory_label")} description={t("settings.directory_text")}>
        <Button small icon="file" href={manifestExportPath} download="">
          {t("manifest.export")}
        </Button>
        <Button small icon="clock" to="/services/annuaire/journal">
          {t("manifest.journal")}
        </Button>
      </SettingRow>
    </SettingsSection>
  );
}

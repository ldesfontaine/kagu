import { useAlerts } from "../../api/alerts";
import { KeyValue } from "../../components/Card";
import { List } from "../../components/Table";
import { useI18n } from "../../i18n/context";
import { AlertRow } from "../alerts/AlertRow";
import { SettingsSection } from "./SettingsSection";

// À propos : la version du serveur et son commit. L'interface est embarquée
// dans le binaire, elle n'a pas de version à elle. Rien à régler, et la
// session suffit : la section est toujours là. Une clé de signature des
// versions retirée par une version de secours s'y lit, avec sa date : la
// liste vient du serveur (alerte release_key_retired), tant qu'elle est ouverte.
export function AboutSection() {
  const { t, version, commit } = useI18n();
  const alerts = useAlerts();
  const retired = (alerts.data?.alerts ?? []).filter((alert) => alert.kind === "release_key_retired");
  return (
    <SettingsSection id="a-propos" titleKey="settings.section_about" text={t("settings.about_intro")}>
      <KeyValue label={t("settings.about_version")} value={version} mono />
      <KeyValue label={t("settings.about_commit")} value={commit === "" ? t("settings.about_commit_unknown") : commit} mono={commit !== ""} />
      {retired.length > 0 && (
        <List>
          {retired.map((alert) => (
            <AlertRow key={alert.id} alert={alert} />
          ))}
        </List>
      )}
    </SettingsSection>
  );
}

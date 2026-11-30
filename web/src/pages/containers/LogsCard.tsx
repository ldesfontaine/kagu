import { useOfflineMachines } from "../../components/AgentGate";
import { Card, CardBody, CardHeader } from "../../components/Card";
import { LogViewer } from "../../components/LogViewer";
import { useScrollToHash } from "../../hooks/useScrollToHash";
import { useI18n } from "../../i18n/context";

// La carte des journaux d'un conteneur, ancre `#journaux` : un lien qui
// l'annonce amène la carte à l'écran dès que la page est affichée. Les
// journaux arrivent par l'agent : machine hors ligne, la carte le dit.
export function LogsCard({ containerID, machineID }: { containerID: string; machineID: string }) {
  const { t } = useI18n();
  const offline = useOfflineMachines([machineID]);
  useScrollToHash();
  return (
    <div id="journaux">
      <Card>
        <CardHeader title={t("container.logs_title")} />
        {offline !== null && offline.length > 0 && (
          <CardBody>
            <p className="secondary" role="note">
              {t("agent.offline_reason")}
            </p>
          </CardBody>
        )}
        {offline !== null && offline.length === 0 && <LogViewer containerID={containerID} />}
      </Card>
    </div>
  );
}

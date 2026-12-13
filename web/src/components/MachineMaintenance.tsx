import { Link } from "react-router";

import { useMachineMaintenance, type Maintenance } from "../api/maintenance";
import { useT } from "../i18n/context";
import { countsText, isRebootExpected, maintenanceCommands, rebootText } from "../lib/maintenance";
import { showsInMachineHead } from "../lib/lifecycle";
import { Card, CardBody, CardHeader } from "./Card";
import { TokenBox } from "./Copy";
import { Failure } from "./Failure";
import { Pill } from "./Pill";
import { SupportLine } from "./SupportBlock";
import { Table } from "./Table";

// L'onglet « Entretien » d'une machine : la bande, les commandes à copier, la
// liste des paquets. Lecture seule : Kagu n'applique rien (R-E1-1).
export function MachineMaintenance({ machineID }: { machineID: string }) {
  const t = useT();
  const maintenance = useMachineMaintenance(machineID);
  const report = maintenance.data;
  if (maintenance.error && !report) {
    return <Failure error={maintenance.error} />;
  }
  if (!report) {
    return null;
  }
  const commands = maintenanceCommands(t, report.state, isRebootExpected(report));
  return (
    <>
      {maintenance.error && <Failure error={maintenance.error} />}
      <Card>
        <CardHeader title={t("maintenance.title")} />
        <CardBody gap={12}>
          <MaintenanceBand maintenance={report} />
          {commands.length > 0 && (
            <>
              <span className="secondary">{t("maintenance.command_intro")}</span>
              <TokenBox value={commands.join("\n")} lines />
            </>
          )}
        </CardBody>
      </Card>
      {report.state === "observed" && report.packages.length > 0 && <PackageList packages={report.packages} />}
    </>
  );
}

// La bande : les comptes, le redémarrage attendu, la fin de maintenance du
// système. Elle paraît aussi sur l'accueil quand il n'y a qu'une machine
// (R-OBJ-10).
function MaintenanceBand({ maintenance }: { maintenance: Maintenance }) {
  const t = useT();
  const reboot = rebootText(t, maintenance);
  return (
    <div className="maintenance-band">
      <span>{countsText(t, maintenance)}</span>
      {reboot !== "" && <span>{reboot}</span>}
      <SystemLifetime lifecycle={maintenance.lifecycle} />
    </div>
  );
}

// La fin de maintenance du système, lue par `lifecycle` ; coupée, la ligne
// propose de l'activer.
function SystemLifetime({ lifecycle }: { lifecycle: Maintenance["lifecycle"] }) {
  const t = useT();
  if (lifecycle === undefined) {
    return (
      <span className="secondary">
        {t("maintenance.lifecycle_off")} <Link to="/parametres">{t("maintenance.lifecycle_enable")}</Link>
      </span>
    );
  }
  return showsInMachineHead(lifecycle) ? <SupportLine lifecycle={lifecycle} subject="system" /> : <span className="secondary">{t("lifecycle.reading")}</span>;
}

// La bande lue seule, pour l'accueil : rien tant que le relevé n'est pas là.
export function MachineMaintenanceBand({ machineID }: { machineID: string }) {
  const t = useT();
  const maintenance = useMachineMaintenance(machineID);
  if (!maintenance.data) {
    return null;
  }
  return (
    <Card>
      <CardHeader title={t("maintenance.title")} aside={<Link to={`/machines/${machineID}/entretien`}>{t("maintenance.open")}</Link>} />
      <CardBody>
        <MaintenanceBand maintenance={maintenance.data} />
      </CardBody>
    </Card>
  );
}

function PackageList({ packages }: { packages: Maintenance["packages"] }) {
  const t = useT();
  return (
    <Card className="scroll-x">
      <CardHeader title={t("maintenance.packages_title")} />
      <Table>
        <thead>
          <tr>
            <th>{t("maintenance.col_package")}</th>
            <th>{t("maintenance.col_version")}</th>
            <th>{t("maintenance.col_kind")}</th>
          </tr>
        </thead>
        <tbody>
          {packages.map((update) => (
            <tr key={update.name}>
              <td className="mono">{update.name}</td>
              <td className="mono">{update.from === "" ? update.to : `${update.from} → ${update.to}`}</td>
              <td>{update.security && <Pill tone="warn">{t("maintenance.security_pill")}</Pill>}</td>
            </tr>
          ))}
        </tbody>
      </Table>
    </Card>
  );
}

import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router";

import {
  adoptService,
  deployService,
  proposeAdoption,
  unadoptService,
  useDeclaredService,
  useProjects,
  type Adoption,
  type DeclaredServiceDetail,
  type MoveDestination,
  type Project,
} from "../../api/directory";
import { AgentGate } from "../../components/AgentGate";
import { Breadcrumb } from "../../components/Breadcrumb";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, KeyValue, Note } from "../../components/Card";
import { Checklist, type ChecklistItem } from "../../components/Checklist";
import { CommandLine } from "../../components/Copy";
import { Failure } from "../../components/Failure";
import { ImageName } from "../../components/ImageName";
import { Loaded } from "../../components/Loaded";
import { PageHead } from "../../components/PageHead";
import { Pill } from "../../components/Pill";
import { Table } from "../../components/Table";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { serviceCrumbs, servicePath } from "../../lib/hierarchy";
import { PlaceFields, usePlaceChoice } from "./PlaceFields";

// « Prendre en main » (D1 §3, 06 §4) : une page, pas une fenêtre. En tête ce
// que le serveur a lu et prérempli ; puis ses refus, ou « Confirmer » ; puis
// les trois temps, leurs commandes écrites par le serveur. L'écran ne juge
// rien : refus et commandes viennent de l'API.
export function AdoptServicePage() {
  const { id = "" } = useParams();
  const service = useDeclaredService(id);
  const projects = useProjects();
  return (
    <Loaded resource={service}>
      {(data) => <Loaded resource={projects}>{(list) => <AdoptView service={data} projects={list.projects} />}</Loaded>}
    </Loaded>
  );
}

function AdoptView({ service, projects }: { service: DeclaredServiceDetail; projects: Project[] }) {
  const t = useT();
  const reading = useAction();
  const [adoption, setAdoption] = useState<Adoption | null>(null);
  // Une écriture (l'agent lit les noms du .env), faite une fois à
  // l'ouverture ; useAction refuse le second appel du mode strict.
  useEffect(() => {
    reading.run(() => proposeAdoption(service.id), { onDone: setAdoption });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- une seule lecture par service ouvert
  }, [service.id]);
  const project = projects.find((candidate) => candidate.id === service.project_id);
  const crumbs = serviceCrumbs(t, service, project).map((crumb, index, all) => (index === all.length - 1 ? { ...crumb, to: servicePath(service.id) } : crumb));
  return (
    <>
      <Breadcrumb crumbs={[...crumbs, { label: t("service.adopt") }]} />
      <PageHead title={t("adopt.title", service.name)} subtitle={t("adopt.intro")} />
      <Failure error={reading.error} gesture={{ machineID: service.machine_id }} />
      {adoption === null ? (
        reading.busy && <Note tone="neutral">{t("adopt.reading")}</Note>
      ) : (
        <>
          <WhatWasRead adoption={adoption} />
          <AdoptSteps service={service} projects={projects} adoption={adoption} onChange={setAdoption} />
        </>
      )}
      <p className="secondary">{t("adopt.optional")}</p>
    </>
  );
}

// Ce qui a été lu : les conteneurs, les dossiers de données et leur place
// sous data/, les noms des variables du .env (jamais leurs valeurs).
function WhatWasRead({ adoption }: { adoption: Adoption }) {
  const t = useT();
  return (
    <>
      <Card className="scroll-x">
        <CardHeader title={t("adopt.units")} />
        <Table>
          <thead>
            <tr>
              <th>{t("directory.col_compose_service")}</th>
              <th>{t("directory.col_image")}</th>
              <th>{t("directory.col_version")}</th>
              <th className="th-end">{t("directory.col_ports")}</th>
            </tr>
          </thead>
          <tbody>
            {adoption.units.map((unit) => (
              <tr key={unit.name}>
                <td className="mono">{unit.name}</td>
                <td className="mono">{unit.image !== "" ? <ImageName image={unit.image} /> : "—"}</td>
                <td className="mono">{unit.version !== "" ? unit.version : "—"}</td>
                <td className="mono td-end">{unit.ports.length > 0 ? unit.ports.join(", ") : "—"}</td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
      <Card>
        <CardHeader title={t("adopt.mounts")} />
        <CardBody gap={10}>
          <KeyValue label={t("adopt.folder")} value={adoption.compose_dir} mono />
          {adoption.mounts.length === 0 ? (
            <span className="muted">—</span>
          ) : (
            adoption.mounts.map((mount) => (
              <KeyValue
                key={`${mount.unit}:${mount.path}`}
                label={`${mount.unit} · ${mount.path}`}
                value={
                  <span className="stack">
                    <span className="mono">{t("deploy.plan_unit_data", `data/${mount.dir}`)}</span>
                    <span className="secondary">
                      {t(mount.volume ? "adopt.mount_volume" : "adopt.mount_folder")} · <span className="mono">{mount.source}</span>
                    </span>
                  </span>
                }
              />
            ))
          )}
        </CardBody>
      </Card>
      <Card>
        <CardHeader title={t("adopt.env_title")} />
        <CardBody gap={10}>
          <EnvNames adoption={adoption} />
          <p className="secondary">{t("adopt.env_compose")}</p>
        </CardBody>
      </Card>
    </>
  );
}

function EnvNames({ adoption }: { adoption: Adoption }) {
  const t = useT();
  if (!adoption.env_names_read) {
    return <Note tone="warn">{t("adopt.env_unread")}</Note>;
  }
  if (adoption.env_names.length === 0) {
    return <span className="secondary">{t("adopt.env_none")}</span>;
  }
  return (
    <>
      <p className="secondary">{t("adopt.env_names")}</p>
      <span className="cluster">
        {adoption.env_names.map((name) => (
          <Pill key={name} tone="neutral" dot={false}>
            <span className="mono">{name}</span>
          </Pill>
        ))}
      </span>
    </>
  );
}

// Les refus, clé par clé, le chemin relevé à côté en texte brut ; sinon
// « Confirmer », puis les trois temps une fois pris en main.
function AdoptSteps({ service, projects, adoption, onChange }: { service: DeclaredServiceDetail; projects: Project[]; adoption: Adoption; onChange: (next: Adoption) => void }) {
  const t = useT();
  if (adoption.refusals.length > 0) {
    return (
      <Card>
        <CardHeader title={t("service.unmanaged")} />
        <CardBody gap={10}>
          <Note tone="warn">{t("adopt.refused")}</Note>
          {adoption.refusals.map((refused) => (
            <span key={`${refused.key}:${refused.subject}`} className="stack">
              <span>{t(refused.key)}</span>
              {refused.subject !== "" && <span className="mono secondary">{refused.subject}</span>}
            </span>
          ))}
        </CardBody>
      </Card>
    );
  }
  return (
    <Card>
      <CardHeader title={t("service.adopt")} />
      <CardBody gap={12}>
        <Note tone="warn">{t("adopt.cut")}</Note>
        <p className="secondary">{t("adopt.volumes_root")}</p>
        {adoption.adopted ? <Steps service={service} adoption={adoption} /> : <Confirm service={service} projects={projects} onAdopted={onChange} />}
      </CardBody>
    </Card>
  );
}

// « Confirmer » : ranger (pour un service qui ne l'est pas), prendre en main,
// préparer le dossier ; puis relire la proposition, qui porte alors ses
// commandes.
function Confirm({ service, projects, onAdopted }: { service: DeclaredServiceDetail; projects: Project[]; onAdopted: (next: Adoption) => void }) {
  const t = useT();
  const action = useAction();
  const place = usePlaceChoice(service, projects);
  const unplaced = service.environment_id === "";
  const destination: MoveDestination | null = unplaced ? place.destination : { environment_id: service.environment_id };
  const confirm = () => {
    if (destination !== null) {
      action.run(() => adoptService(service.id, destination).then(() => proposeAdoption(service.id)), { topic: "directory", onDone: onAdopted });
    }
  };
  return (
    <>
      {unplaced && (
        <>
          <p className="secondary">{t("adopt.place")}</p>
          <PlaceFields choice={place} projects={projects} idPrefix="adopt" />
        </>
      )}
      <Failure error={action.error} gesture={{ machineID: service.machine_id }} />
      <AgentGate machineIDs={[service.machine_id]}>
        {(offline) => (
          <span className="cluster">
            <Button variant="primary" icon="check" onClick={confirm} disabled={destination === null || action.busy || offline}>
              {t("adopt.confirm")}
            </Button>
          </span>
        )}
      </AgentGate>
      <p className="secondary">{t("adopt.confirm_help")}</p>
    </>
  );
}

// Les trois temps (D1 §3) : les commandes à coller en root, telles que le
// serveur les écrit ; les cases aident à suivre, rien ne les exige. « Rendre
// la main » tant que « Démarrer » n'a pas été fait.
function Steps({ service, adoption }: { service: DeclaredServiceDetail; adoption: Adoption }) {
  const t = useT();
  const navigate = useNavigate();
  const action = useAction();
  const [done, setDone] = useState<string[]>([]);
  const toggle = (id: string, checked: boolean) => setDone((current) => (checked ? [...current, id] : current.filter((step) => step !== id)));
  const backToSheet = () => void navigate(servicePath(service.id));
  const commands = adoption.commands;
  const copies = commands.env !== "" ? [...commands.copies, commands.env] : commands.copies;
  const items: ChecklistItem[] = [
    { id: "stop", title: t("adopt.step_stop"), content: <CommandLine command={commands.stop} /> },
    {
      id: "copy",
      title: t("adopt.step_copy"),
      content: (
        <span className="stack">
          {copies.map((command) => (
            <CommandLine key={command} command={command} />
          ))}
        </span>
      ),
    },
    {
      id: "start",
      title: t("adopt.step_start"),
      content: (
        <span className="stack">
          <AgentGate machineIDs={[service.machine_id]}>
            {(offline) => (
              <span className="cluster">
                <Button variant="primary" icon="box" onClick={() => action.run(() => deployService(service.id, false, null, ""), { topic: "actions", onDone: backToSheet })} disabled={action.busy || offline}>
                  {t("adopt.start")}
                </Button>
              </span>
            )}
          </AgentGate>
          <span className="secondary">{t("adopt.start_help")}</span>
        </span>
      ),
    },
  ];
  return (
    <>
      <Failure error={action.error} gesture={{ machineID: service.machine_id }} />
      <Checklist items={items} done={done} onToggle={toggle} />
      <span className="cluster">
        <Button onClick={() => action.run(() => unadoptService(service.id), { topic: "directory", onDone: backToSheet })} disabled={action.busy}>
          {t("service.unadopt")}
        </Button>
      </span>
      <p className="secondary">{t("adopt.unadopt_help")}</p>
    </>
  );
}

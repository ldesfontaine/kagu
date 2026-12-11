import { Link } from "react-router";

import type { Container } from "../api/containers";
import type { Edge, NetworkResponse } from "../api/network";
import type { Probe } from "../api/probes";
import { useNow } from "../hooks/useNow";
import { useCertificateThresholds, useT } from "../i18n/context";
import { read, soonest } from "../lib/certificates";
import { proofTone } from "../lib/links";
import { internetID, linksFrom, modeText, peersOf, probesOf, publicPorts } from "../lib/network";
import { formatBindings, needsCaution, containerIcon } from "../lib/containers";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, KeyValue } from "./Card";
import { Remaining } from "./Certificate";
import { ExposureFindings } from "./ExposureFindings";
import { Icon } from "./Icon";
import { Pill, ContainerPill } from "./Pill";
import "./NetworkInspector.scss";

interface Props {
  response: NetworkResponse;
  // Les sondes de la machine : celles rattachées au conteneur choisi disent
  // le certificat qu'il sert.
  probes: Probe[];
  selected: string | null;
  onSelect: (id: string) => void;
}

// L'inspecteur de la planche : 300 px à droite, les faits du nœud choisi ;
// sans choix, ce que la machine compte. Le domaine attend le proxy ;
// Redémarrer attend les actions.
export function NetworkInspector({ response, probes, selected, onSelect }: Props) {
  const container = response.containers.find((candidate) => candidate.id === selected);
  if (selected === internetID) {
    return <InternetInspector response={response} onSelect={onSelect} />;
  }
  if (container === undefined) {
    return <MachineInspector response={response} />;
  }
  return <ContainerInspector container={container} response={response} probes={probes} onSelect={onSelect} />;
}

// Le certificat que les sondes de ce conteneur ont vu ; le plus pressé quand
// il y en a plusieurs. Rien quand aucune sonde ne le surveille.
function CertificateRow({ container, probes }: { container: Container; probes: Probe[] }) {
  const t = useT();
  const now = useNow();
  const thresholds = useCertificateThresholds();
  const watched = probesOf(probes, container).map((probe) => probe.certificate);
  const certificate = soonest(watched);
  if (certificate === null) {
    return null;
  }
  return (
    <div className="kv">
      <span className="k">{t("cert.field_certificate")}</span>
      <Remaining reading={read(certificate, thresholds, now)} />
    </div>
  );
}

function MachineInspector({ response }: { response: NetworkResponse }) {
  const t = useT();
  const findings = response.containers.reduce((sum, container) => sum + container.exposure.filter((finding) => finding.level === "warn").length, 0);
  return (
    <Card className="inspector">
      <CardHeader title={t("network.summary_title")} />
      <CardBody gap={12}>
        <KeyValue label={t("network.summary_containers")} value={response.containers.length} mono />
        <KeyValue label={t("network.summary_groups")} value={response.groups.length} mono />
        <KeyValue label={t("network.summary_public")} value={publicPorts(response.edges).length} mono />
        <KeyValue label={t("network.summary_findings")} value={findings} mono />
        <p className="secondary">{t("network.inspector_hint")}</p>
      </CardBody>
    </Card>
  );
}

function InternetInspector({ response, onSelect }: { response: NetworkResponse; onSelect: (id: string) => void }) {
  const t = useT();
  const routes = response.edges.filter((edge) => edge.kind === "public");
  return (
    <Card className="inspector">
      <div className="card-h">
        <span className="svc">
          <span className="ico">
            <Icon name="globe" />
          </span>
          {t("network.internet")}
        </span>
      </div>
      <CardBody gap={12}>
        <span className="k">{t("network.field_routes")}</span>
        {routes.length === 0 && <span className="muted">{t("network.none")}</span>}
        {routes.map((edge) => {
          const target = response.containers.find((container) => container.id === edge.to);
          return (
            <div className="kv" key={`${edge.to}:${edge.port ?? ""}`}>
              <span className="mono">{`:${edge.port ?? ""}/${edge.protocol ?? ""}`}</span>
              <button type="button" className="link-btn" onClick={() => onSelect(edge.to)}>
                {target?.name ?? edge.to}
              </button>
            </div>
          );
        })}
      </CardBody>
    </Card>
  );
}

function ContainerInspector({
  container,
  response,
  probes,
  onSelect,
}: {
  container: Container;
  response: NetworkResponse;
  probes: Probe[];
  onSelect: (id: string) => void;
}) {
  const t = useT();
  const peers = peersOf(container, response.containers);
  const { dependencies, routes } = linksFrom(response.edges, container.id);
  const unresolved = container.depends_on.filter((dependency) => !dependencies.some((edge) => response.containers.find((candidate) => candidate.id === edge.to)?.name === dependency.name));
  const caution = needsCaution(container);
  return (
    <Card className="inspector">
      <div className="card-h">
        <span className="svc">
          <span className="ico">
            <Icon name={containerIcon(container)} />
          </span>
          {container.name}
        </span>
        <ContainerPill container={container} />
      </div>
      <CardBody gap={12}>
        <KeyValue label={t("container.field_image")} value={container.image} mono />
        {container.group !== "" && <KeyValue label={t("container.field_group")} value={container.group} mono />}
        <KeyValue label={t("network.field_mode")} value={modeText(t, container)} mono />
        <CertificateRow container={container} probes={probes} />

        <span className="k">{t("container.field_ports")}</span>
        {container.ports.length === 0 && <span className="muted">{t("container.internal")}</span>}
        {formatBindings(container.ports).map((line) => (
          <span className="mono" key={line}>
            {line}
          </span>
        ))}

        <span className="k">{t("network.field_networks")}</span>
        {container.networks.length === 0 && <span className="muted">{t("network.none")}</span>}
        {container.networks.map((attachment) => (
          <div className="kv" key={attachment.network_id}>
            <span className="mono">{attachment.name}</span>
            <span className="mono muted">{attachment.ip !== "" ? attachment.ip : "–"}</span>
          </div>
        ))}

        <span className="k">{t("network.field_depends")}</span>
        {dependencies.length === 0 && unresolved.length === 0 && <span className="muted">{t("network.none")}</span>}
        <EdgeTargets edges={dependencies} response={response} onSelect={onSelect} />
        {unresolved.map((dependency) => (
          <span className="mono muted" key={dependency.name}>
            {t("network.depends_unknown", dependency.name)}
          </span>
        ))}
        {routes.length > 0 && (
          <>
            <span className="k">{t("network.field_sends_to")}</span>
            <EdgeTargets edges={routes} response={response} onSelect={onSelect} />
          </>
        )}

        {peers.map((group) => (
          <div className="stack gap-8" key={group.network}>
            <span className="k">{t("network.field_peers", group.network)}</span>
            <span className="peers">
              {group.containers.map((peer) => (
                <button type="button" className="link-btn mono" key={peer.id} onClick={() => onSelect(peer.id)}>
                  {peer.name}
                </button>
              ))}
            </span>
          </div>
        ))}

        <span className="k">{t("network.field_exposure")}</span>
        <ExposureFindings findings={container.exposure} showNone />
        {caution && <span className="secondary">{t("network.exposure_hint")}</span>}
      </CardBody>
      <div className="card-h inspector-actions">
        <Button small icon="file" to={`/services/conteneurs/${container.id}`}>
          {t("network.open_container")}
        </Button>
        <Link className="secondary" to={`/services/conteneurs/${container.id}#journaux`}>
          {t("container.logs_title")}
        </Link>
      </div>
    </Card>
  );
}

// Les conteneurs que des liens visent depuis celui-ci, chacun avec sa preuve
// et « Ancien » quand l'outil ne le revoit plus.
function EdgeTargets({ edges, response, onSelect }: { edges: Edge[]; response: NetworkResponse; onSelect: (id: string) => void }) {
  const t = useT();
  return (
    <>
      {edges.map((edge) => {
        const target = response.containers.find((candidate) => candidate.id === edge.to);
        return (
          <span className="cluster" key={`${edge.to}:${edge.link_id ?? ""}`}>
            <button type="button" className="link-btn mono" onClick={() => onSelect(edge.to)}>
              {target?.name ?? edge.to}
            </button>
            {edge.proof !== undefined && (
              <Pill tone={proofTone(edge.proof)} small>
                {t(`link.proof_${edge.proof}`)}
              </Pill>
            )}
            {edge.stale === true && (
              <Pill tone="warn" dot={false} small>
                {t("link.stale")}
              </Pill>
            )}
          </span>
        );
      })}
    </>
  );
}

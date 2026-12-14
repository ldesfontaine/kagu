import { useState } from "react";

import { useMachineExposure, type ListeningPort } from "../api/exposure";
import type { SSHAccount } from "../api/sshkeys";
import type { Account, Machine } from "../api/machines";
import { useT } from "../i18n/context";
import { explanationWords, isUnexplained, listeningCommand, reachWords, unreadableReason } from "../lib/exposure";
import { describeAccount } from "../lib/machines";
import { isUnreadable, shortFingerprint, stateSentence } from "../lib/sshkeys";
import { Button } from "./Button";
import { Card, CardBody, CardHeader } from "./Card";
import { CommandLine } from "./Copy";
import { Failure } from "./Failure";
import { Pill } from "./Pill";
import { RecognitionPill } from "./RecognitionPill";
import { Table } from "./Table";
import "./MachineExposure.scss";

// L'onglet « Exposition » d'une machine : ce qui écoute et pourquoi, puis les
// clés qui ouvrent ses comptes. Lecture seule. Le verdict dit « écoute », jamais
// « exposé » : Kagu ne voit pas le pare-feu (R-E2-2).
export function MachineExposure({ machine }: { machine: Machine }) {
  const t = useT();
  const exposure = useMachineExposure(machine.id);
  const report = exposure.data;
  if (exposure.error && !report) {
    return <Failure error={exposure.error} />;
  }
  if (!report) {
    return null;
  }
  return (
    <div className="exposure">
      {exposure.error && <Failure error={exposure.error} />}
      <Card className="scroll-x">
        <CardHeader title={t("exposure.ports_title")} />
        <PortsBody observed={report.ports_observed} ports={report.ports} />
      </Card>
      <Card className="scroll-x">
        <CardHeader title={t("exposure.keys_title")} />
        <KeyTable accounts={report.ssh.accounts} agent={machine.agent?.run_as ?? null} />
      </Card>
    </div>
  );
}

// Un agent qui n'envoie pas `listening` ne dit pas que rien n'écoute : on dit
// qu'on ne l'a pas vu. Les ports d'un relevé plus ancien restent lisibles, dits
// périmés ; l'absence d'observation n'efface rien sans le dire.
function PortsBody({ observed, ports }: { observed: boolean; ports: ListeningPort[] }) {
  const t = useT();
  if (observed && ports.length > 0) {
    return <PortTable ports={ports} />;
  }
  if (observed) {
    return (
      <CardBody gap={8}>
        <span className="secondary">{t("exposure.nothing_listening")}</span>
      </CardBody>
    );
  }
  return (
    <>
      <CardBody gap={8}>
        <span className="secondary">{t("exposure.not_observed")}</span>
        {ports.length > 0 && <span className="secondary">{t("exposure.stale_ports")}</span>}
      </CardBody>
      {ports.length > 0 && <PortTable ports={ports} />}
    </>
  );
}

function PortTable({ ports }: { ports: ListeningPort[] }) {
  const t = useT();
  return (
    <Table>
      <thead>
        <tr>
          <th>{t("exposure.col_port")}</th>
          <th>{t("exposure.col_protocol")}</th>
          <th>{t("exposure.col_reach")}</th>
          <th>{t("exposure.col_explained_by")}</th>
        </tr>
      </thead>
      <tbody>
        {ports.map((port) => (
          <PortRow key={`${port.port}/${port.protocol}/${port.reach}`} port={port} />
        ))}
      </tbody>
    </Table>
  );
}

function PortRow({ port }: { port: ListeningPort }) {
  const t = useT();
  return (
    <tr>
      <td className="num">{port.port}</td>
      <td className="num">{port.protocol}</td>
      <td>{t(reachWords[port.reach])}</td>
      <td>
        <ExplainedBy port={port} />
      </td>
    </tr>
  );
}

function ExplainedBy({ port }: { port: ListeningPort }) {
  const t = useT();
  const [shown, setShown] = useState(false);
  const { kind, service_name: serviceName, note } = port.explained_by;
  if (kind === "service") {
    return <span>{t("exposure.by_service", serviceName)}</span>;
  }
  if (kind === "docker" || kind === "product") {
    return <span>{t(explanationWords[kind])}</span>;
  }
  if (kind === "expected") {
    return (
      <span>
        {t(explanationWords[kind])}
        {note !== "" && <span className="secondary"> · {note}</span>}
      </span>
    );
  }
  const command = isUnexplained(port) ? listeningCommand(port.port) : null;
  return (
    <div className="exposure-unexplained">
      <Pill tone="warn">{t("exposure.unexplained")}</Pill>
      {command !== null && (
        <Button variant="ghost" small onClick={() => setShown(!shown)}>
          {t("exposure.see_listener")}
        </Button>
      )}
      {command !== null && shown && <CommandLine command={command} />}
    </div>
  );
}

function KeyTable({ accounts, agent }: { accounts: SSHAccount[]; agent: Account | null }) {
  const t = useT();
  if (accounts.length === 0) {
    return <NotReported />;
  }
  return (
    <Table>
      <thead>
        <tr>
          <th>{t("exposure.col_account")}</th>
          <th>{t("ssh.col_fingerprint")}</th>
          <th>{t("ssh.col_type")}</th>
          <th>{t("ssh.col_comment")}</th>
          <th>{t("ssh.recognized")}</th>
        </tr>
      </thead>
      <tbody>
        {accounts.map((account) => (
          <AccountRows key={account.name} account={account} agent={agent} />
        ))}
      </tbody>
    </Table>
  );
}

function NotReported() {
  const t = useT();
  return (
    <CardBody gap={8}>
      <span className="secondary">{t("ssh.never_reported")}</span>
    </CardBody>
  );
}

// Un compte : une ligne par clé ; sans clé à montrer, une ligne qui dit
// pourquoi. « Non lisible » n'est jamais « aucune clé » (R-E2-6).
function AccountRows({ account, agent }: { account: SSHAccount; agent: Account | null }) {
  const t = useT();
  if (isUnreadable(account.state)) {
    return (
      <tr>
        <td>{account.name}</td>
        <td colSpan={4}>
          <Pill tone="neutral">{t("exposure.unreadable")}</Pill> <span className="secondary">{unreadableReason(t, account, agent)}</span>
        </td>
      </tr>
    );
  }
  if (account.keys.length === 0) {
    return (
      <tr>
        <td>{account.name}</td>
        <td colSpan={4} className="secondary">
          {stateSentence(t, account.state, describeAccount(agent))}
        </td>
      </tr>
    );
  }
  return (
    <>
      {account.keys.map((key) => (
        <tr key={`${key.file}/${key.fingerprint}`}>
          <td>{account.name}</td>
          <td className="num" title={key.fingerprint}>
            {shortFingerprint(key.fingerprint)}
          </td>
          <td className="num">{key.type}</td>
          <td>{key.comment}</td>
          <td>
            <RecognitionPill recognized={key.recognized} />
          </td>
        </tr>
      ))}
    </>
  );
}

import { useState } from "react";

import { acceptAllExposure, markPortExpected, unmarkPortExpected, useMachineExposure, type ListeningPort } from "../api/exposure";
import type { SSHAccount } from "../api/sshkeys";
import type { Account, Machine } from "../api/machines";
import { useT } from "../i18n/context";
import { useAction } from "../hooks/useAction";
import { useForm } from "../hooks/useForm";
import { explanationWords, isUnexplained, listeningCommand, portName, reachWords, unexplainedPortNames, unrecognisedFingerprints, unreadableReason } from "../lib/exposure";
import { describeAccount } from "../lib/machines";
import { isUnreadable, shortFingerprint, stateSentence } from "../lib/sshkeys";
import { Button } from "./Button";
import { Card, CardBody, CardHeader } from "./Card";
import { ConfirmDialog } from "./ConfirmModal";
import { CommandLine } from "./Copy";
import { Field, Input } from "./Field";
import { Failure } from "./Failure";
import { ModalForm } from "./ModalForm";
import { Pill } from "./Pill";
import { RecognitionPill } from "./RecognitionPill";
import { Table } from "./Table";
import "./MachineExposure.scss";

// L'onglet « Exposition » d'une machine : ce qui écoute et pourquoi, puis les
// clés qui ouvrent ses comptes. Les trois gestes de marque (« C'est attendu »,
// « Plus attendu », « Tout marquer attendu ») sont de niveau 3 (R-E2-5). Le verdict dit « écoute », jamais
// « exposé » : Kagu ne voit pas le pare-feu (R-E2-2).
export function MachineExposure({ machine }: { machine: Machine }) {
  const t = useT();
  const exposure = useMachineExposure(machine.id);
  const report = exposure.data;
  const [expecting, setExpecting] = useState<ListeningPort | null>(null);
  const [unexpecting, setUnexpecting] = useState<ListeningPort | null>(null);
  const [acceptingAll, setAcceptingAll] = useState(false);
  const unexpect = useAction();
  if (exposure.error && !report) {
    return <Failure error={exposure.error} />;
  }
  if (!report) {
    return null;
  }
  const ports = report.ports_observed ? unexplainedPortNames(report.ports) : [];
  const fingerprints = unrecognisedFingerprints(report.ssh.accounts);
  const acceptAll =
    ports.length + fingerprints.length > 0 ? (
      <Button variant="ghost" small onClick={() => setAcceptingAll(true)}>
        {t("exposure.accept_all")}
      </Button>
    ) : undefined;
  return (
    <div className="exposure">
      {exposure.error && <Failure error={exposure.error} />}
      <Failure error={unexpect.error} />
      <Card className="scroll-x">
        <CardHeader title={t("exposure.ports_title")} aside={acceptAll} />
        <PortsBody observed={report.ports_observed} ports={report.ports} onExpect={setExpecting} onUnexpect={setUnexpecting} />
      </Card>
      <Card className="scroll-x">
        <CardHeader title={t("exposure.keys_title")} />
        <KeyTable accounts={report.ssh.accounts} agent={machine.agent?.run_as ?? null} />
      </Card>
      {expecting !== null && <ExpectPortDialog machineID={machine.id} port={expecting} onClose={() => setExpecting(null)} />}
      {unexpecting !== null && (
        <UnexpectPortDialog port={unexpecting} onConfirm={() => unexpect.run(() => unmarkPortExpected(machine.id, unexpecting.port, unexpecting.protocol), { topic: "machines" })} onClose={() => setUnexpecting(null)} />
      )}
      {acceptingAll && <AcceptAllDialog machineID={machine.id} ports={ports} fingerprints={fingerprints} onClose={() => setAcceptingAll(false)} />}
    </div>
  );
}

// Un agent qui n'envoie pas `listening` ne dit pas que rien n'écoute : on dit
// qu'on ne l'a pas vu. Les ports d'un relevé plus ancien restent lisibles, dits
// périmés ; l'absence d'observation n'efface rien sans le dire.
type PortGesture = (port: ListeningPort) => void;

function PortsBody({ observed, ports, onExpect, onUnexpect }: { observed: boolean; ports: ListeningPort[]; onExpect: PortGesture; onUnexpect: PortGesture }) {
  const t = useT();
  if (observed && ports.length > 0) {
    return <PortTable ports={ports} onExpect={onExpect} onUnexpect={onUnexpect} />;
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
      {ports.length > 0 && <PortTable ports={ports} onExpect={onExpect} onUnexpect={onUnexpect} />}
    </>
  );
}

function PortTable({ ports, onExpect, onUnexpect }: { ports: ListeningPort[]; onExpect: PortGesture; onUnexpect: PortGesture }) {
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
          <PortRow key={`${port.port}/${port.protocol}/${port.reach}`} port={port} onExpect={onExpect} onUnexpect={onUnexpect} />
        ))}
      </tbody>
    </Table>
  );
}

function PortRow({ port, onExpect, onUnexpect }: { port: ListeningPort; onExpect: PortGesture; onUnexpect: PortGesture }) {
  const t = useT();
  return (
    <tr>
      <td className="num">{port.port}</td>
      <td className="num">{port.protocol}</td>
      <td>{t(reachWords[port.reach])}</td>
      <td>
        <ExplainedBy port={port} onExpect={onExpect} onUnexpect={onUnexpect} />
      </td>
    </tr>
  );
}

function ExplainedBy({ port, onExpect, onUnexpect }: { port: ListeningPort; onExpect: PortGesture; onUnexpect: PortGesture }) {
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
        {note !== "" && <span className="secondary"> · {note}</span>}{" "}
        <Button variant="link" small onClick={() => onUnexpect(port)}>
          {t("exposure.unexpect")}
        </Button>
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
      <Button variant="ghost" small onClick={() => onExpect(port)}>
        {t("exposure.expect")}
      </Button>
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

// Les gestes de l'onglet Exposition : de niveau 3, ils font taire une alerte
// de sécurité et aucun jeton ne les porte (R-E2-5). Le serveur juge la forme
// de la note (200 caractères) ; la fenêtre la borne seulement.
const noteLimit = 200;

// « C'est attendu » : la note dit pourquoi ce port écoute ; elle est facultative.
function ExpectPortDialog({ machineID, port, onClose }: { machineID: string; port: ListeningPort; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const form = useForm({ note: "" });
  const save = () => action.run(() => markPortExpected(machineID, port.port, port.protocol, form.values.note.trim()), { topic: "machines", onDone: onClose });
  return (
    <ModalForm
      title={t("exposure.expect_title", portName(port))}
      onClose={onClose}
      dirty={form.values.note !== ""}
      onSubmit={save}
      submitLabel={t("exposure.expect")}
      submitIcon="shield"
      busy={action.busy}
      error={action.error}
    >
      <Field label={t("exposure.note_label")} htmlFor="exposure-expect-note" help={t("exposure.expect_help")}>
        <Input id="exposure-expect-note" maxLength={noteLimit} value={form.values.note} onChange={(event) => form.change("note", event.target.value)} autoFocus />
      </Field>
    </ModalForm>
  );
}

// « Plus attendu » : le port est de nouveau signalé s'il ne s'explique pas
// autrement. L'écriture et son erreur restent à l'onglet.
function UnexpectPortDialog({ port, onConfirm, onClose }: { port: ListeningPort; onConfirm: () => void; onClose: () => void }) {
  const t = useT();
  return <ConfirmDialog title={t("exposure.unexpect_title", portName(port))} question={t("exposure.unexpect_question", portName(port))} confirmLabel={t("exposure.unexpect")} onConfirm={onConfirm} onClose={onClose} />;
}

// « Tout marquer attendu » : la fenêtre montre la liste, la requête la porte, et
// le serveur ne marque que ce qu'elle nomme (R-E2-4).
function AcceptAllDialog({ machineID, ports, fingerprints, onClose }: { machineID: string; ports: string[]; fingerprints: string[]; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const form = useForm({ note: "" });
  const save = () => action.run(() => acceptAllExposure(machineID, form.values.note.trim(), ports, fingerprints), { topic: "machines", onDone: onClose });
  return (
    <ModalForm title={t("exposure.accept_all_title")} onClose={onClose} dirty={form.values.note !== ""} onSubmit={save} submitLabel={t("exposure.accept_all")} submitIcon="shield" busy={action.busy} error={action.error}>
      <ul className="mono">
        {ports.map((name) => (
          <li key={name}>{name}</li>
        ))}
        {fingerprints.map((fingerprint) => (
          <li key={fingerprint}>{shortFingerprint(fingerprint)}</li>
        ))}
      </ul>
      <Field label={t("exposure.note_label")} htmlFor="exposure-accept-note" help={t("exposure.accept_all_help")}>
        <Input id="exposure-accept-note" maxLength={noteLimit} value={form.values.note} onChange={(event) => form.change("note", event.target.value)} autoFocus />
      </Field>
    </ModalForm>
  );
}

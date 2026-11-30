import { checkAddresses, type Address, type AddressLine } from "../../api/directory";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, EmptyLine, Note } from "../../components/Card";
import { Failure } from "../../components/Failure";
import { Pill } from "../../components/Pill";
import { Verdict } from "../../components/Verdict";
import { useAction } from "../../hooks/useAction";
import { useT, type Translate } from "../../i18n/context";
import { drawnTone, todoArguments } from "../../lib/addresses";
import { formatClock } from "../../lib/time";

// L'onglet « Adresses » d'un service, en lecture : chaque adresse avec son
// verdict en trois lignes (le nom, le certificat, la réponse) et, pour chaque
// ligne qui n'est pas bonne, la phrase de ce qu'il reste à faire. « Vérifier »
// refait le verdict ; rien n'est écrit sur une machine. Ce que le serveur dit
// (état, phrase) s'affiche tel quel, sans être recalculé.
export function AddressesTab({ serviceID, addresses }: { serviceID: string; addresses: Address[] }) {
  const t = useT();
  const action = useAction();
  return (
    <Card>
      <div id="adresses" />
      <CardHeader
        title={t("address.tab")}
        aside={
          addresses.length > 0 && (
            <Button small onClick={() => action.run(() => checkAddresses(serviceID), { topic: "directory" })} disabled={action.busy}>
              {action.busy ? t("address.checking") : t("address.check")}
            </Button>
          )
        }
      />
      <CardBody gap={16}>
        <Failure error={action.error} />
        {addresses.length === 0 && <EmptyLine text={t("address.empty")} />}
        {addresses.map((address) => (
          <AddressVerdict key={address.id} address={address} />
        ))}
      </CardBody>
    </Card>
  );
}

function AddressVerdict({ address }: { address: Address }) {
  const t = useT();
  const { verdict } = address;
  const kind = address.kind === "routed" ? t("address.kind_routed") : t("address.kind_checked");
  return (
    <>
      <Verdict
        tone={drawnTone(address.tone)}
        pill={<Pill tone={drawnTone(address.tone)}>{t("address.object")}</Pill>}
        fact={`${address.host}${address.path === "/" ? "" : address.path}`}
        context={kind}
      >
        {verdict === null ? (
          <span>{t("address.never_checked")}</span>
        ) : (
          <>
            <LinePill label={t("address.line_name")} line={verdict.name} />
            <span className="sep" />
            <LinePill label={t("address.line_certificate")} line={verdict.certificate} />
            <span className="sep" />
            <LinePill label={t("address.line_answer")} line={verdict.answer} />
            <span className="sep" />
            <span>{t("address.checked_at", formatClock(verdict.checked_at))}</span>
          </>
        )}
      </Verdict>
      {verdict !== null && (
        <>
          <LineNote t={t} line={verdict.name} />
          <LineNote t={t} line={verdict.certificate} />
          <LineNote t={t} line={verdict.answer} />
          {verdict.answer.received !== "" && <p className="secondary mono">{t("address.received", verdict.answer.received)}</p>}
        </>
      )}
    </>
  );
}

function LinePill({ label, line }: { label: string; line: AddressLine }) {
  return (
    <Pill tone={drawnTone(line.tone)} small>
      {label}
    </Pill>
  );
}

// La phrase d'une ligne qui n'est pas bonne ; une ligne bonne n'en a pas, une
// ligne pas essayée dit pourquoi.
function LineNote({ t, line }: { t: Translate; line: AddressLine }) {
  if (line.tone === "idle") {
    return <Note tone="neutral">{t("address.line_idle")}</Note>;
  }
  if (line.todo === null) {
    return null;
  }
  return <Note tone={line.tone === "ok" ? "neutral" : line.tone}>{t(line.todo.key, ...todoArguments(line.todo))}</Note>;
}

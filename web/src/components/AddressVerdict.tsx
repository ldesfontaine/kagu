import type { Address, AddressLine } from "../api/directory";
import { useNow } from "../hooks/useNow";
import { useT } from "../i18n/context";
import { certificateReadingOf, drawnTone, todoArguments } from "../lib/addresses";
import { formatClock } from "../lib/time";
import { CertificatePill } from "./Certificate";
import { CheckResult } from "./CertificateCheck";
import { Pill } from "./Pill";
import { Verdict } from "./Verdict";

// Les trois contrôles d'une adresse (le nom, le certificat, la réponse) et son
// verdict, tels que le serveur les a relevés : il n'en recalcule aucun ton ni
// aucune phrase. Un contrôle qui n'est pas bon dit ce qu'il reste à faire ; un
// contrôle pas essayé le dit. L'écran ne joint jamais l'adresse : il ne passe
// pas par l'inspecteur de certificat (POST /api/certificate/inspect), dont le
// droit au réseau privé n'est pas celui du verdict (R-D5-11).
export function AddressVerdict({ address }: { address: Address }) {
  const t = useT();
  const now = useNow(60_000);
  const { verdict } = address;
  const tone = drawnTone(address.tone);
  const certificate = verdict === null ? null : certificateReadingOf(verdict.certificate, now);
  return (
    <>
      <Verdict
        tone={tone}
        pill={<Pill tone={tone}>{t("address.object")}</Pill>}
        fact={`${address.host}${address.path === "/" ? "" : address.path}`}
        context={address.kind === "routed" ? t("address.kind_routed") : t("address.kind_checked")}
      >
        {verdict === null ? (
          <span>{t("address.never_checked")}</span>
        ) : (
          <>
            <LinePill label={t("address.line_name")} line={verdict.name} />
            <span className="sep" />
            <LinePill label={t("address.line_certificate")} line={verdict.certificate} />
            {certificate !== null && <CertificatePill reading={certificate} />}
            <span className="sep" />
            <LinePill label={t("address.line_answer")} line={verdict.answer} />
            <span className="sep" />
            <span>{t("address.checked_at", formatClock(verdict.checked_at))}</span>
          </>
        )}
      </Verdict>
      {verdict !== null && (
        <>
          <LineResult line={verdict.name} />
          <LineResult line={verdict.certificate} />
          <LineResult line={verdict.answer} />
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
function LineResult({ line }: { line: AddressLine }) {
  const t = useT();
  if (line.tone === "idle") {
    return <CheckResult tone="idle">{t("address.line_idle")}</CheckResult>;
  }
  if (line.todo === null) {
    return null;
  }
  return <CheckResult tone={line.tone}>{t(line.todo.key, ...todoArguments(line.todo))}</CheckResult>;
}

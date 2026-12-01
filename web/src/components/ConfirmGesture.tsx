import { useState, type ReactNode } from "react";

import { reauth } from "../api/auth";
import { useAction } from "../hooks/useAction";
import { useT } from "../i18n/context";
import { reauthThenPerform, typedNameMatches, type Confirm, type ReauthAnswer, type ReauthConfirm } from "../lib/confirmGesture";
import { Note } from "./Card";
import { ConfirmDialog } from "./ConfirmModal";
import { Failure } from "./Failure";
import { Field, Input } from "./Field";

// La fenêtre de confirmation d'un geste (brique B-4), bâtie sur ConfirmDialog
// et Modal. confirm dit ce qu'elle fait confirmer ; les modes « click »,
// « typeName », « reauth » et « request » sont branchés. En « click », le clic
// suffit. En « typeName », elle montre le plan (children) puis fait taper le
// nom : le bouton reste fermé tant qu'il n'est pas exact, ou que blocked
// le dit (le plan pas encore montré). En
// « reauth », en native, elle redemande le mot de passe, et le code s'il est
// actif, puis lance le geste ; en SSO, elle ne demande rien et le dit. En « request », elle montre ce que la demande d'un
// jeton ferait (children), et le clic la confirme. La fenêtre reste ouverte
// tant que le geste n'a pas abouti : un refus s'y affiche, onDone suit la
// réussite.
export function ConfirmGesture({
  confirm,
  title,
  question,
  confirmLabel,
  perform,
  onDone,
  onClose,
  blocked = false,
  children,
}: {
  confirm: Confirm;
  title: string;
  question: string;
  confirmLabel: string;
  perform: () => Promise<void>;
  onDone: () => void;
  onClose: () => void;
  // Le bouton reste fermé tant que la fenêtre n'a pas montré ce qu'elle doit
  // montrer (le plan d'une purge, chargé ou en erreur).
  blocked?: boolean;
  children?: ReactNode;
}) {
  const t = useT();
  const action = useAction();
  const [answer, setAnswer] = useState({ password: "", code: "" });
  const [typedName, setTypedName] = useState("");
  if (confirm.mode === "plan") {
    throw new Error(`ConfirmGesture: mode ${confirm.mode} is not wired yet`);
  }
  const submit = () => {
    action.run(() => (confirm.mode === "reauth" ? reauthThenPerform(confirm, answer, reauth, perform) : perform()), { onDone });
  };

  return (
    <ConfirmDialog
      title={title}
      question={question}
      confirmLabel={confirmLabel}
      onConfirm={submit}
      onClose={onClose}
      stays
      busy={action.busy}
      disabled={blocked || (confirm.mode === "typeName" && !typedNameMatches(confirm.name, typedName))}
      dirty={answer.password !== "" || answer.code !== "" || typedName !== ""}
    >
      {children}
      {confirm.mode === "typeName" && (
        <Field label={t("confirm.type_name", confirm.name)} htmlFor="confirm-gesture-name">
          <Input id="confirm-gesture-name" type="text" value={typedName} onChange={(event) => setTypedName(event.target.value)} autoComplete="off" />
        </Field>
      )}
      {confirm.mode === "reauth" && <ReauthFields confirm={confirm} answer={answer} onChange={setAnswer} />}
      <Failure error={action.error} />
    </ConfirmDialog>
  );
}

// En SSO, rien n'est redemandé, la fenêtre le dit ; en native, le mot de
// passe, et le code quand il est actif.
function ReauthFields({ confirm, answer, onChange }: { confirm: ReauthConfirm; answer: ReauthAnswer; onChange: (answer: ReauthAnswer) => void }) {
  const t = useT();
  if (confirm.sso) {
    return <Note tone="neutral">{t("auth.reauth_sso")}</Note>;
  }
  return (
    <>
      <Field label={t("auth.password_label")} htmlFor="reauth-password">
        <Input
          id="reauth-password"
          type="password"
          value={answer.password}
          onChange={(event) => onChange({ ...answer, password: event.target.value })}
          autoComplete="current-password"
          autoFocus
        />
      </Field>
      {confirm.code && (
        <Field label={t("auth.totp_code_label")} htmlFor="reauth-code">
          <Input
            id="reauth-code"
            type="text"
            mono
            value={answer.code}
            onChange={(event) => onChange({ ...answer, code: event.target.value })}
            inputMode="numeric"
            maxLength={6}
            autoComplete="one-time-code"
          />
        </Field>
      )}
    </>
  );
}

import { recogniseKey } from "../../api/sshkeys";
import { ConfirmDialog } from "../../components/ConfirmModal";
import { Field, Input } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useForm } from "../../hooks/useForm";
import { useT } from "../../i18n/context";
import { shortFingerprint } from "../../lib/sshkeys";

// « Reconnaître » : la fenêtre demande le nom de la clé ; l'empreinte est
// reconnue sur toutes les machines (R-E2-4). Un geste de niveau 3 : il fait
// taire une alerte de sécurité, aucun jeton ne le porte (R-E2-5).
export function RecogniseDialog({ fingerprint, comment, onClose }: { fingerprint: string; comment: string; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const form = useForm({ label: comment });
  const label = form.values.label.trim();
  const save = () => action.run(() => recogniseKey(fingerprint, label), { topic: "machines", onDone: onClose });
  return (
    <ModalForm
      title={t("ssh.recognise_title")}
      onClose={onClose}
      dirty={label !== comment.trim()}
      onSubmit={save}
      submitLabel={t("ssh.recognise")}
      submitIcon="shield"
      busy={action.busy}
      canSubmit={label !== ""}
      error={action.error}
    >
      <p className="secondary mono">{shortFingerprint(fingerprint)}</p>
      <Field label={t("ssh.recognise_label")} htmlFor="ssh-recognise-label" help={t("ssh.recognise_help")}>
        <Input id="ssh-recognise-label" maxLength={80} value={form.values.label} onChange={(event) => form.change("label", event.target.value)} autoFocus required />
      </Field>
    </ModalForm>
  );
}

// « Ne plus reconnaître » : la clé est de nouveau signalée, sur chaque machine
// qui la porte. L'écriture et son erreur restent à la page.
export function ForgetDialog({ fingerprint, onConfirm, onClose }: { fingerprint: string; onConfirm: () => void; onClose: () => void }) {
  const t = useT();
  return <ConfirmDialog title={t("ssh.forget_title")} question={t("ssh.forget_question", shortFingerprint(fingerprint))} confirmLabel={t("ssh.forget")} onConfirm={onConfirm} onClose={onClose} />;
}

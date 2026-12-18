import { useState } from "react";

import { reasonText } from "./ActionsCard";
import { deployService, fetchDeclaredServiceDeletePlan, sendServiceGesture, useDeployPlan, type DeployPlan, type ServiceGesture } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useNow } from "../hooks/useNow";
import { useI18n, useT } from "../i18n/context";
import { stateTones } from "../lib/actions";
import { orderKindLabel } from "../lib/agentUpdate";
import { newExternalDestinationPath } from "../lib/backups";
import { askedSecrets, forgetSecrets, heldSecrets, valuesToSend } from "../lib/heldSecrets";
import { formatWhen } from "../lib/time";
import { AgentGate } from "./AgentGate";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, KeyValue, Note } from "./Card";
import { ConfirmGesture } from "./ConfirmGesture";
import { PlanBody as DeletionPlanBody, useDeletionPlan } from "./DeletePlanDialog";
import { Fold } from "./Disclosure";
import { Failure } from "./Failure";
import { MissingRight } from "./MissingRight";
import { Input, Field } from "./Field";
import { Modal, ModalCancel } from "./Modal";
import { Pill } from "./Pill";
import { PlainText } from "./PlainText";
import { ServiceUpdateNote } from "./ServiceUpdateNote";
import "./DeployCard.scss";

// Déployer un service d'origine Compose : le plan (où, quoi), le dernier
// ordre et son état, et les gestes. Le compose.yml est celui que le serveur
// génère de l'annuaire, montré tel qu'il sera écrit. Une montée
// de version revenue en arrière se dit sous le dernier ordre. Arrêter,
// relancer, retirer et purger sont ceux que le serveur rend (gestures).
export function DeployCard({ serviceID, serviceName }: { serviceID: string; serviceName: string }) {
  const t = useT();
  const plan = useDeployPlan(serviceID);
  const gesture = useAction();
  const [asking, setAsking] = useState<"deploy" | "remove" | "purge" | null>(null);
  const data = plan.data;
  const busy = data?.service_busy === true;
  const shared = data !== null && data.shared_with.length > 0;
  const blocked = data === null || data.right === "missing" || busy || shared;
  const close = () => setAsking(null);
  // Arrêter et relancer partent au clic ; retirer et purger se confirment.
  const start = (chosen: ServiceGesture) => {
    if (chosen === "remove" || chosen === "purge") {
      setAsking(chosen);
      return;
    }
    gesture.run(() => sendServiceGesture(serviceID, chosen), { topic: "actions" });
  };
  return (
    <Card>
      <CardHeader
        title={t("deploy.title")}
        aside={
          data !== null && (
            <AgentGate machineIDs={[data.machine_id]}>
              {(offline) => (
                <span className="cluster">
                  {data.gestures.map((chosen) => (
                    <Button key={chosen} small variant={chosen === "purge" ? "danger" : "secondary"} onClick={() => start(chosen)} disabled={busy || offline || gesture.busy}>
                      {t(gestureLabels[chosen])}
                    </Button>
                  ))}
                  <Button small variant="primary" icon="box" onClick={() => setAsking("deploy")} disabled={blocked || offline}>
                    {t(data.deployed ? "deploy.redeploy" : "deploy.deploy")}
                  </Button>
                </span>
              )}
            </AgentGate>
          )
        }
      />
      <CardBody gap={10}>
        <p className="secondary">{t("deploy.subtitle")}</p>
        {plan.error && <Failure error={plan.error} />}
        {data !== null && <Failure error={gesture.error} gesture={{ machineID: data.machine_id }} />}
        {data !== null && busy && <Note tone="warn">{t("deploy.service_busy")}</Note>}
        {data !== null && shared && <Note tone="warn">{t("deploy.shared_project", data.shared_with.join(", "))}</Note>}
        {data !== null && <PlanBody plan={data} />}
      </CardBody>
      {asking === "deploy" && data !== null && <DeployDialog plan={data} onClose={close} />}
      {asking === "remove" && (
        <ConfirmGesture
          confirm={{ mode: "click" }}
          title={t("deploy.remove")}
          question={t("deploy.remove_question", serviceName)}
          confirmLabel={t("deploy.remove")}
          perform={() => sendServiceGesture(serviceID, "remove").then(() => undefined)}
          onDone={close}
          onClose={close}
        />
      )}
      {asking === "purge" && <PurgeConfirm serviceID={serviceID} serviceName={serviceName} onClose={close} />}
    </Card>
  );
}

const gestureLabels: Record<ServiceGesture, string> = {
  stop: "deploy.stop",
  start: "deploy.start",
  remove: "deploy.remove",
  purge: "deploy.purge",
};

// Purger : la brique B-4 en « typeName » (R-D1-8), sous le plan de ce qui
// part avec le service (sa route delete-plan) ; le nom se tape, et le bouton
// reste fermé tant que le plan n'est pas montré (ARB-50 Q3). La
// déclaration part quand l'agent dit le dossier effacé, par le direct.
function PurgeConfirm({ serviceID, serviceName, onClose }: { serviceID: string; serviceName: string; onClose: () => void }) {
  const { t, language } = useI18n();
  const { plan, loadError } = useDeletionPlan(() => fetchDeclaredServiceDeletePlan(serviceID), null);
  return (
    <ConfirmGesture
      confirm={{ mode: "typeName", name: serviceName, label: t("confirm.type_name", serviceName) }}
      title={t("deploy.purge")}
      question={t("deploy.purge_question", serviceName)}
      confirmLabel={t("deploy.purge")}
      perform={() => sendServiceGesture(serviceID, "purge").then(() => undefined)}
      onDone={onClose}
      onClose={onClose}
      blocked={plan === null}
    >
      <Failure error={loadError} />
      {plan === null && loadError === null && <p className="muted">{t("deletion.loading")}</p>}
      {plan !== null && <DeletionPlanBody plan={plan} t={t} language={language} />}
    </ConfirmGesture>
  );
}

function PlanBody({ plan }: { plan: DeployPlan }) {
  const t = useT();
  const now = useNow();
  const run = plan.last_run;
  return (
    <>
      {plan.right === "missing" && (
        <MissingRight machineID={plan.machine_id} right="docker.deploy">
          {t("deploy.right_missing")}
        </MissingRight>
      )}
      {plan.right === "unavailable" && <Note tone="warn">{t("deploy.right_unavailable", reasonText(t, plan.right_reason ?? ""))}</Note>}
      <BackupBeforeNote plan={plan} />
      <KeyValue label={t("deploy.plan_path")} value={plan.path} mono />
      <KeyValue
        label={t("deploy.plan_units")}
        value={
          <span className="stack">
            {plan.data_dirs.map((name) => (
              <span key={name} className="mono">
                {name} · {t("deploy.plan_unit_data", `data/${name}`)}
              </span>
            ))}
            {plan.data_dirs.length === 0 && <span className="muted">—</span>}
          </span>
        }
      />
      <Fold label={t("deploy.plan_compose")} initiallyOpen={false}>
        <pre className="deploy-compose mono">{plan.compose}</pre>
      </Fold>
      <KeyValue
        label={t("deploy.last_title")}
        value={
          run === null ? (
            <span className="muted">{t("deploy.last_none")}</span>
          ) : (
            <span className="stack">
              <span className="cluster">
                <Pill tone={stateTones[run.state]}>{t(`action.state_${run.state}`)}</Pill>
                <span className="secondary">
                  {orderKindLabel(t, run.kind)} · {formatWhen(run.requested_at, now)}
                </span>
              </span>
              {run.reason !== "" && <span className="secondary">{reasonText(t, run.reason, run.fix)}</span>}
              {run.output.length > 0 && <PlainText className="deploy-output secondary" text={run.output.map((line) => line.line).join("\n")} />}
            </span>
          )
        }
      />
      <ServiceUpdateNote release={plan.latest_release} change={plan.latest_change} />
    </>
  );
}

// La confirmation : le nom de la version, replié, puis l'ordre. Partent les
// valeurs que l'assistant d'installation a laissées en mémoire du navigateur
// (lib/heldSecrets) et celles que le plan dit manquantes et que la personne
// saisit ici ; elles s'oublient quand l'ordre est parti. Fermer avec une saisie demande d'abord s'il faut l'abandonner.
// Un nom laissé vide prend l'étiquette de l'image, que le serveur choisit.
// La sauvegarde d'avant (R-SAUV-7) se dit avant l'ordre ; ratée, « Déployer
// sans sauvegarde » est un second bouton, qui dit ce qu'il coûte.
function DeployDialog({ plan, onClose }: { plan: DeployPlan; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const [label, setLabel] = useState("");
  const held = heldSecrets(plan.service_id);
  // Une valeur que ni la machine ni l'installation n'ont gardée se saisit ici,
  // avec le déploiement : elle part scellée, comme celles de « Poser… ».
  const [typed, setTyped] = useState<Record<string, string>>({});
  const asked = askedSecrets(plan.missing_variables, held);
  const askedFilled = asked.every((name) => (typed[name] ?? "").trim() !== "");
  const send = (withoutBackup: boolean) => {
    action.run(() => deployService(plan.service_id, plan.deployed, valuesToSend(held, typed), label, withoutBackup), {
      topic: "actions",
      onDone: () => {
        forgetSecrets(plan.service_id);
        onClose();
      },
    });
  };
  const offersWithoutBackup = plan.backup_before === "backup" && (plan.backup_before_failed !== null || action.error !== null);
  return (
    <Modal
      title={t(plan.deployed ? "deploy.confirm_redeploy" : "deploy.confirm")}
      onClose={onClose}
      dirty={label !== "" || Object.keys(typed).length > 0}
      wide
      actions={
        <>
          <ModalCancel />
          <AgentGate machineIDs={[plan.machine_id]}>
            {(offline) => (
              <>
                {offersWithoutBackup && (
                  <Button variant="secondary" onClick={() => send(true)} disabled={action.busy || offline || !askedFilled}>
                    {t("deploy.without_backup")}
                  </Button>
                )}
                <Button variant="primary" icon="box" onClick={() => send(false)} disabled={action.busy || offline || !askedFilled}>
                  {t(plan.deployed ? "deploy.redeploy" : "deploy.deploy")}
                </Button>
              </>
            )}
          </AgentGate>
        </>
      }
    >
      <p className="mono deploy-dialog-path">
        {plan.machine_name} · {plan.path}
      </p>
      <Failure error={action.error} gesture={{ machineID: plan.machine_id }} />
      {offersWithoutBackup && <Note tone="warn">{t("deploy.without_backup_hint")}</Note>}
      {held !== null && <Note tone="neutral">{t("deploy.held_secrets", Object.keys(held).join(", "))}</Note>}
      {asked.length > 0 && <Note tone="neutral">{t("deploy.missing_secret_notice")}</Note>}
      {asked.map((name) => (
        <Field key={name} label={name} htmlFor={`deploy-secret-${name}`}>
          <Input
            id={`deploy-secret-${name}`}
            mono
            type="password"
            value={typed[name] ?? ""}
            onChange={(event) => setTyped((current) => ({ ...current, [name]: event.target.value }))}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
          />
        </Field>
      ))}
      <Fold label={t("release.label")} initiallyOpen={false}>
        <Field label={t("release.label")} htmlFor="deploy-label" help={t("release.label_hint", plan.default_label)}>
          <Input id="deploy-label" mono type="text" maxLength={64} value={label} placeholder={plan.default_label} onChange={(event) => setLabel(event.target.value)} />
        </Field>
      </Fold>
    </Modal>
  );
}

// La sauvegarde d'avant (R-SAUV-7), telle que le serveur la juge : ratée, sa
// raison (rien n'est parti) ; sinon elle part d'abord, ou, sans destination,
// l'écran prévient et propose d'en ajouter une.
function BackupBeforeNote({ plan }: { plan: DeployPlan }) {
  const t = useT();
  const failed = plan.backup_before_failed;
  if (failed !== null) {
    return <Note tone="warn">{t("deploy.backup_before_failed", reasonText(t, failed.reason, failed.fix))}</Note>;
  }
  if (plan.backup_before === "no_destination") {
    return (
      <Note tone="warn">
        <p>{t("service.no_backup_warning")}</p>
        <Button small icon="plus" to={newExternalDestinationPath}>
          {t("backup.external_add")}
        </Button>
      </Note>
    );
  }
  if (plan.backup_before === "backup") {
    return <Note tone="neutral">{t("deploy.backup_before")}</Note>;
  }
  return null;
}

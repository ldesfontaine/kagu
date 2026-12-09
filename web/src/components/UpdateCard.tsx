import { useState } from "react";

import { Link } from "react-router";

import type { Container } from "../api/containers";
import { saveUpdatePolicy, upgradeUnit, useDeployPlan, type ContainerDirectory, type UpdatePolicy } from "../api/directory";
import { checkMachineUpdates } from "../api/machines";
import { useAction } from "../hooks/useAction";
import { useNow } from "../hooks/useNow";
import { useI18n } from "../i18n/context";
import { editBeforeAcceptPath, isOrphan } from "../lib/gaps";
import { ago } from "../lib/time";
import { checkText, imageLineChange, shortDigest, updateAvailable, upgradeBlocker, upgradeOffer, upgradeServiceID } from "../lib/updates";
import { AgentGate } from "./AgentGate";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, KeyValue } from "./Card";
import { CopyButton, TokenBox } from "./Copy";
import { Fold } from "./Disclosure";
import { Failure } from "./Failure";
import { MissingRight } from "./MissingRight";
import { Pill } from "./Pill";
import { EnumSelect } from "./Select";
import { ServiceUpdateNote } from "./ServiceUpdateNote";
import { SupportBlock } from "./SupportBlock";
import "./UpdateCard.scss";

// Le nom que Compose prend quand le label ne dit pas le fichier.
const defaultComposeFile = "compose.yaml";

// La carte Mise à jour d'un conteneur : ce que l'agent a constaté sur
// l'image, la ligne du fichier Compose à changer, la commande à copier,
// jamais exécutée, et vérifier maintenant. Quand la fin de support est
// activée, le support de la version suit, sous un trait.
// Sur un service déployé par un ordre signé, le tag plus récent se prend d'un
// geste : « Passer à » change la version déclarée puis redéploie, après une
// confirmation dans la carte. Là, la ligne à copier laisse la place : le
// compose est réécrit par le serveur, pas édité à la main. La machine juge la
// nouvelle version 5 minutes et revient seule à l'ancienne si elle ne tient
// pas : sans ce filet (agent trop ancien), ou pendant qu'une montée est jugée,
// le bouton reste grisé avec sa raison. Une montée revenue en arrière se dit
// au-dessus des gestes.
// Les empreintes et la politique sont repliées : on les règle une fois. La
// politique vit sur l'unité de l'annuaire, pas sur ce conteneur : elle
// survit à sa recréation, et un conteneur non déclaré n'en a pas à régler.
// Le pli s'ouvre seul quand une politique est posée.
const policies: readonly UpdatePolicy[] = ["watch", "hold", "ignore"];

export function UpdateCard({ container, directory, reload }: { container: Container; directory: ContainerDirectory | null; reload: () => void }) {
  const { t } = useI18n();
  const now = useNow();
  const action = useAction();
  const upgrading = useAction();
  const [asked, setAsked] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [upgradeSent, setUpgradeSent] = useState(false);
  // Le plan de déploiement ne se lit que si une offre est possible.
  const plan = useDeployPlan(upgradeServiceID(container, directory));
  const offer = upgradeOffer(container, directory, plan.data);
  // Ce que le bouton et sa confirmation disent ; rien une fois l'ordre parti.
  const upgrade =
    offer !== null && plan.data !== null && directory !== null && !upgradeSent
      ? {
          version: offer.version,
          right: plan.data.right,
          inFlight: plan.data.service_busy,
          blocker: upgradeBlocker(plan.data),
          unitName: directory.unit_name,
          serviceName: directory.service_name,
          machineName: plan.data.machine_name,
        }
      : null;
  const check = container.image_check;
  const available = updateAvailable(container);
  const lineChange = check !== null ? imageLineChange(container, check) : null;

  const unitID = directory !== null && directory.declared ? directory.unit_id : "";
  const sendUpgrade = (version: string) => {
    upgrading.run(() => upgradeUnit(unitID, version), {
      topic: "all",
      onDone: () => {
        setConfirming(false);
        setUpgradeSent(true);
      },
    });
  };
  const setPolicy = (policy: UpdatePolicy) => {
    action.run(() => saveUpdatePolicy(unitID, policy), { topic: "all", onDone: reload });
  };
  // La machine vérifie à son rythme : la carte dit que la demande est
  // partie, le constat se relit seul quand l'agent a répondu.
  const checkNow = () => {
    setAsked(false);
    action.run(() => checkMachineUpdates(container.machine_id), { onDone: () => setAsked(true) });
  };

  return (
    <Card>
      <CardHeader title={t("update.title")} aside={check !== null ? t("update.checked_ago", ago(t, check.checked_at, now)) : undefined} />
      <CardBody gap={12}>
        <Failure error={action.error} />
        <div className="update-state">
          {container.update_policy !== "watch" && <Pill tone="neutral">{t(`update.policy_${container.update_policy}`)}</Pill>}
          {available && check !== null && <Pill tone="accent">{t(`update.kind_${check.kind}`)}</Pill>}
          <span>{check === null ? t("update.never_checked") : checkText(t, check)}</span>
        </div>
        {container.update_policy === "hold" && <span className="secondary">{t("update.hold_note")}</span>}
        {container.update_policy === "ignore" && <span className="secondary">{t("update.ignore_note")}</span>}
        {upgradeSent && directory !== null && (
          <span className="secondary">
            {t("update.upgrade_sent")} <Link to={`/services/annuaire/${directory.service_id}`}>{directory.service_name}</Link>
          </span>
        )}
        {upgrade !== null && upgrade.right === "missing" && (
          <MissingRight machineID={container.machine_id} right="docker.update">
            {t("deploy.right_missing")}
          </MissingRight>
        )}
        <Failure error={plan.error} />
        {plan.data !== null && offer !== null && <ServiceUpdateNote release={plan.data.latest_release} change={plan.data.latest_change} />}
        {upgrade !== null && confirming && (
          <div className="update-confirm" role="group" aria-label={t("update.upgrade_to", upgrade.version)}>
            <Failure error={upgrading.error} gesture={{ machineID: container.machine_id }} />
            <p>{t("update.upgrade_confirm", upgrade.unitName, upgrade.version, upgrade.serviceName, upgrade.machineName)}</p>
            <div className="update-confirm-actions">
              <AgentGate machineIDs={[container.machine_id]}>
                {(offline) => (
                  <Button small variant="primary" icon="box" onClick={() => sendUpgrade(upgrade.version)} disabled={upgrading.busy || offline || upgrade.inFlight || upgrade.blocker !== null}>
                    {t("update.upgrade_to", upgrade.version)}
                  </Button>
                )}
              </AgentGate>
              <Button small onClick={() => setConfirming(false)} disabled={upgrading.busy}>
                {t("update.upgrade_cancel")}
              </Button>
            </div>
          </div>
        )}
        {offer === null && available && check !== null && check.command !== "" && (
          <div className="update-command">
            <span className="secondary">{t("update.command_title")}</span>
            {lineChange !== null && (
              <>
                <span>{t("update.edit_compose", container.compose_file !== "" ? container.compose_file : defaultComposeFile, container.compose_service)}</span>
                <div className="update-diff">
                  <pre className="snippet mono">
                    <span className="diff-line diff-removed">- {lineChange.before}</span>
                    <span className="diff-line diff-added">+ {lineChange.after}</span>
                  </pre>
                  <CopyButton text={lineChange.after} />
                </div>
                <span>{t("update.then_run")}</span>
              </>
            )}
            <TokenBox value={check.command} />
            {container.compose_service === "" && <span className="secondary">{t("update.recreate_hint")}</span>}
          </div>
        )}
        <div className="update-actions">
          {upgrade !== null && !confirming && (
            <Button small variant="primary" icon="box" onClick={() => setConfirming(true)} disabled={upgrade.right === "missing" || upgrade.inFlight || upgrade.blocker !== null}>
              {t("update.upgrade_to", upgrade.version)}
            </Button>
          )}
          <AgentGate machineIDs={[container.machine_id]}>
            {(offline) => (
              <Button small icon="refresh" onClick={checkNow} disabled={action.busy || offline}>
                {t("update.check_now")}
              </Button>
            )}
          </AgentGate>
          {asked && <span className="secondary">{t("update.check_asked")}</span>}
        </div>
        {upgrade !== null && !confirming && upgrade.inFlight && <span className="secondary">{t("deploy.service_busy")}</span>}
        {upgrade !== null && !confirming && upgrade.blocker !== null && <span className="secondary">{t(upgrade.blocker)}</span>}
        <Fold label={t("update.details")} initiallyOpen={container.update_policy !== "watch"}>
          {check !== null && check.local_digest !== "" && (
            <div className="update-digests">
              <KeyValue label={t("update.local_digest")} value={shortDigest(check.local_digest)} mono />
              {check.remote_digest !== "" && <KeyValue label={t("update.remote_digest")} value={shortDigest(check.remote_digest)} mono />}
              {check.newer_digest !== "" && <KeyValue label={t("update.newer_digest")} value={shortDigest(check.newer_digest)} mono />}
            </div>
          )}
          <div className="update-policy">
            <EnumSelect
              aria-label={t("directory.update_policy_label")}
              value={container.update_policy}
              values={policies}
              labelKey="update.policy_"
              disabled={unitID === ""}
              onChange={setPolicy}
            />
            {directory !== null && directory.declared ? (
              <Link to={`/services/annuaire/${directory.service_id}`}>{t("update.policy_on_unit", directory.unit_name, directory.service_name)}</Link>
            ) : (
              <span className="secondary">
                {t("update.policy_needs_declaration")}
                {container.archived_at === null && !isOrphan(directory) && (
                  <>
                    {" "}
                    <Link to={editBeforeAcceptPath(container.id)}>{t("gap.edit_before_accept")}</Link>
                  </>
                )}
              </span>
            )}
          </div>
        </Fold>
        {container.lifecycle !== undefined && <SupportBlock lifecycle={container.lifecycle} subject="image" />}
      </CardBody>
    </Card>
  );
}

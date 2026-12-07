import { useState } from "react";

import {
  deleteExternalDestination,
  excludePlanService,
  setDestinationDatabase,
  fetchExternalDestinationDeletePlan,
  includePlanService,
  setEnvironmentBackup,
  testExternalDestination,
  type BackupEnvironment,
  type BackupMachine,
  type BackupOverview,
  type ExternalDestination,
  type ExternalSource,
  type PlanService,
} from "../../api/backups";
import { reasonText } from "../../components/ActionsCard";
import { Button } from "../../components/Button";
import { EmptyLine, Note } from "../../components/Card";
import { ConfirmGesture } from "../../components/ConfirmGesture";
import { PlanBody, useDeletionPlan } from "../../components/DeletePlanDialog";
import { Failure } from "../../components/Failure";
import { TokenBox } from "../../components/Copy";
import { Checkbox } from "../../components/Field";
import { Icon } from "../../components/Icon";
import { Pill } from "../../components/Pill";
import { SectionHead } from "../../components/SectionHead";
import { Tile, TileGrid } from "../../components/Tile";
import { useAction } from "../../hooks/useAction";
import { useNow } from "../../hooks/useNow";
import { useI18n, useT, type Translate } from "../../i18n/context";
import { declaredRetention, externalTestText, externalTestTones, forgetView, protectionReasonText, repositoryVerifyView } from "../../lib/backupOverview";
import { newExternalDestinationPath } from "../../lib/backups";
import { showsEnvironments, showsMachine } from "../../lib/hierarchy";
import { productName } from "../../lib/product";
import { ago } from "../../lib/time";
import { ExternalSourceDialog } from "./ExternalSourceModal";

// « Destinations externes » : un stockage S3 ou SFTP loué, hors des machines. Une
// carte par destination : où elle est, le verdict de « Tester », le dépôt de
// chaque machine source, et le plan (les services qu'elle sauvegarde
// d'office). Aucun identifiant ni la clé de secours : l'aperçu n'en porte pas,
// et rien ici ne les redemande.
export function ExternalDestinationsSection({ overview }: { overview: BackupOverview }) {
  const t = useT();
  return (
    <section className="stack" aria-labelledby="backup-external-title">
      <SectionHead
        id="backup-external-title"
        title={t("backup.external_title")}
        text={t("backup.external_text")}
        aside={
          <Button icon="plus" to={newExternalDestinationPath}>
            {t("backup.external_add")}
          </Button>
        }
      />
      {overview.destinations.length === 0 ? (
        <EmptyLine text={t("backup.external_none")} />
      ) : (
        <TileGrid>
          {overview.destinations.map((destination) => (
            <DestinationCard key={destination.id} destination={destination} machines={overview.machines} />
          ))}
        </TileGrid>
      )}
    </section>
  );
}

function DestinationCard({ destination, machines }: { destination: ExternalDestination; machines: readonly BackupMachine[] }) {
  const t = useT();
  const action = useAction();
  const [deleting, setDeleting] = useState(false);
  const [adding, setAdding] = useState(false);
  // R-OBJ-10 : une seule machine source, son nom ne se dit pas.
  const namesMachine = showsMachine(destination.sources.length);
  const retention = declaredRetention(t, destination.retention) ?? t("backup.retention_all");
  return (
    <Tile
      attention
      icon="globe"
      name={destination.name}
      line={destination.endpoint}
      state={<TestState destination={destination} />}
      facts={[
        ...(destination.kind === "sftp"
          ? [{ label: t("backup.external_sftp_host_key"), value: destination.sftp_host_key_fp === "" ? t("backup.external_sftp_host_key_unpinned") : destination.sftp_host_key_fp }]
          : [
              { label: t("backup.external_bucket"), value: destination.bucket },
              { label: t("backup.external_region"), value: destination.region === "" ? "—" : destination.region },
            ]),
        ...(destination.prefix === "" ? [] : [{ label: t("backup.external_prefix"), value: destination.prefix }]),
        { label: t("backup.fact_retention"), value: retention, mono: false },
      ]}
    >
      <LockBand destination={destination} />
      <VerdictLines destination={destination} />
      <div className="backup-section">
        <div className="backup-label">{t("backup.external_repositories")}</div>
        {destination.sources.map((source) => (
          <RepositoryLine key={source.machine_id} source={source} namesMachine={namesMachine} />
        ))}
      </div>
      <PlanList destination={destination} namesMachine={namesMachine} />
      <div className="cluster">
        <Button small icon="refresh" disabled={action.busy} onClick={() => action.run(() => testExternalDestination(destination.id), { topic: "backups" })}>
          {t("backup.external_test")}
        </Button>
        {/* Fermée : le serveur refuse toute source de plus (R-SAUV-9). */}
        {!destination.closed && (
          <Button small icon="plus" onClick={() => setAdding(true)}>
            {t("backup.external_source_add")}
          </Button>
        )}
        <Button small variant="danger" icon="x" onClick={() => setDeleting(true)}>
          {t("backup.external_delete")}
        </Button>
      </div>
      <Failure error={action.error} />
      {deleting && <DeleteDestinationDialog destination={destination} onClose={() => setDeleting(false)} />}
      {adding && <ExternalSourceDialog destination={destination} machines={machines} onClose={() => setAdding(false)} />}
    </Tile>
  );
}

// Le verdict de « Tester » ; un échec dit sa raison à côté.
function TestState({ destination }: { destination: ExternalDestination }) {
  const t = useT();
  const now = useNow(30_000);
  const test = destination.test;
  const broken = test.state === "failed" || test.state === "refused";
  return (
    <span className="cluster gap-8">
      <Pill small tone={externalTestTones[test.state]}>
        {externalTestText(t, test, now)}
      </Pill>
      {broken && <span className="secondary">{reasonOf(t, test.reason)}</span>}
    </span>
  );
}

// R-SAUV-8 : la bande orange tant que le verrou n'est pas prouvé. Le verdict
// vient du serveur ; une destination fermée dit déjà tout par son test refusé.
function LockBand({ destination }: { destination: ExternalDestination }) {
  const t = useT();
  const verdict = destination.verdict;
  if (destination.closed || verdict.locked === true) {
    return null;
  }
  if (verdict.locked === null) {
    return <Note tone="warn">{t("backup.external_unchecked")}</Note>;
  }
  return (
    <Note tone="warn">
      <p>{t("backup.external_unlocked")}</p>
      {verdict.unlocked_reason !== "" && <p>{t(`backup.external_unlocked_${verdict.unlocked_reason}`)}</p>}
    </Note>
  );
}

// Ce que « Tester » a prouvé : le verrou, dont la durée n'est pas vérifiée,
// et le bornage des identifiants à chaque machine.
function VerdictLines({ destination }: { destination: ExternalDestination }) {
  const t = useT();
  const verdict = destination.verdict;
  if (verdict.locked !== true && verdict.scoped === false) {
    return null;
  }
  return (
    <div className="backup-section">
      {verdict.locked === true && (
        <span className="backup-note-line">
          <Icon name="lock" />
          <b>{t("backup.external_locked")}</b>
          <span className="secondary">{t("backup.external_locked_retention")}</span>
        </span>
      )}
      {verdict.scoped === true && <span className="secondary">{t("backup.external_scoped")}</span>}
      {verdict.scoped === null && <span className="secondary">{t("backup.external_scope_unchecked")}</span>}
    </div>
  );
}

// Le dépôt d'une machine source : son chemin, sa vérification, sa dernière
// rétention ; tant qu'il n'est pas créé, ce qui l'empêche.
function RepositoryLine({ source, namesMachine }: { source: ExternalSource; namesMachine: boolean }) {
  const t = useT();
  const now = useNow(30_000);
  const verify = repositoryVerifyView(t, source.verify, now);
  const forget = forgetView(t, source.last_forget, now, (reason) => reasonText(t, reason));
  const refused = source.provision_state === "failed" || source.provision_state === "refused";
  return (
    <div className="backup-path">
      <div className="backup-path-line">
        {namesMachine && <b>{source.machine_name}</b>}
        <span className="mono">{source.repo_path}</span>
        <Pill small tone={verify.tone}>
          {verify.text}
        </Pill>
      </div>
      {refused ? (
        <span className="backup-warn">{t(`backup.external_provision_${source.provision_state}`, reasonOf(t, source.provision_reason))}</span>
      ) : (
        source.provisioned_at === null && <span className="secondary">{t("backup.external_not_provisioned")}</span>
      )}
      <span className={forget.tone === "warn" ? "backup-warn" : "secondary"}>{forget.text}</span>
      {source.sftp_public_key !== "" && (
        <div className="stack gap-8">
          <span className="secondary">{t("backup.external_sftp_public_key")}</span>
          <TokenBox value={source.sftp_public_key} />
        </div>
      )}
    </div>
  );
}

function reasonOf(t: Translate, reason: string): string {
  return protectionReasonText(t, reason, (key) => reasonText(t, key)) || t("backup.reason_unreported");
}

// Le plan : chaque service qu'elle sauvegarde d'office, coché d'avance ; un
// service sorti dit qui l'a sorti et quand ; un environnement décoché est un
// choix, sans alerte, et se règle par sa case (section Environnements).
function PlanList({ destination, namesMachine }: { destination: ExternalDestination; namesMachine: boolean }) {
  const t = useT();
  const [toggling, setToggling] = useState<PlanService | null>(null);
  const [togglingDatabase, setTogglingDatabase] = useState(false);
  return (
    <div className="backup-section">
      <div className="backup-label">{t("backup.external_plan")}</div>
      <p className="secondary">{t("backup.external_plan_text")}</p>
      <div className="backup-path-line">
        <Checkbox className="cluster gap-8" label={<b>{t("backup.external_database", productName())}</b>} checked={destination.database_included} onChange={() => setTogglingDatabase(true)} />
        {!destination.database_included && <span className="secondary">{t("backup.external_database_off")}</span>}
      </div>
      {destination.services.length === 0 ? (
        <p className="secondary">{t("backup.external_plan_empty")}</p>
      ) : (
        destination.services.map((service) => (
          <div key={service.service_id} className="backup-path-line">
            <Checkbox
              className="cluster gap-8"
              label={<b>{service.service_name}</b>}
              checked={service.state === "planned"}
              disabled={service.state === "env_off"}
              onChange={() => setToggling(service)}
            />
            {namesMachine && <span className="secondary">{service.machine_name}</span>}
            <PlanServiceState service={service} />
          </div>
        ))
      )}
      {toggling !== null && <PlanToggleDialog destination={destination} service={toggling} onClose={() => setToggling(null)} />}
      {togglingDatabase && <PlanToggleDialog destination={destination} database={destination.database_included} onClose={() => setTogglingDatabase(false)} />}
    </div>
  );
}

function PlanServiceState({ service }: { service: PlanService }) {
  const t = useT();
  const now = useNow(30_000);
  if (service.state === "env_off") {
    return (
      <Pill small tone="neutral">
        {t("backup.env_off")}
      </Pill>
    );
  }
  if (service.state === "excluded") {
    const when = service.excluded_at === null ? "" : ago(t, service.excluded_at, now);
    return <span className="secondary">{t("backup.external_excluded", service.excluded_by, when)}</span>;
  }
  return null;
}

// Sortir un service du plan, ou l'y remettre : un geste de niveau 3, confirmé
// d'un clic dans la fenêtre des gestes. Avec database (l'état de la case), c'est
// la base de Kagu qui sort du plan ou y revient, sans alerte.
export function PlanToggleDialog({
  destination,
  service,
  database,
  onClose,
}: {
  destination: Pick<ExternalDestination, "id" | "name">;
  service?: PlanService;
  database?: boolean;
  onClose: () => void;
}) {
  const t = useT();
  const forDatabase = database !== undefined;
  const including = forDatabase ? !database : service?.state === "excluded";
  const title = t(including ? "backup.external_include" : "backup.external_exclude");
  const subject = forDatabase ? productName() : (service?.service_name ?? "");
  const confirmKey = forDatabase ? (including ? "backup.external_database_on_confirm" : "backup.external_database_off_confirm") : including ? "backup.external_include_confirm" : "backup.external_exclude_confirm";
  const perform = () => {
    if (forDatabase) {
      return setDestinationDatabase(destination.id, including);
    }
    const serviceID = service?.service_id ?? "";
    return including ? includePlanService(destination.id, serviceID) : excludePlanService(destination.id, serviceID);
  };
  return (
    <ConfirmGesture confirm={{ mode: "click" }} title={title} question={t(confirmKey, subject, destination.name)} confirmLabel={title} perform={perform} onDone={onClose} onClose={onClose} />
  );
}

// Supprimer une destination : le plan dit ce qui part (les sauvegardes
// d'office) et ce qui reste chez le fournisseur (les dépôts) ; le nom se
// retape.
export function DeleteDestinationDialog({ destination, onClose }: { destination: Pick<ExternalDestination, "id" | "name">; onClose: () => void }) {
  const t = useT();
  return (
    <ConfirmGesture
      confirm={{ mode: "typeName", name: destination.name, label: t("backup.external_delete_name", destination.name) }}
      title={t("backup.external_delete")}
      question={t("backup.external_delete_confirm", destination.name)}
      confirmLabel={t("backup.external_delete")}
      perform={() => deleteExternalDestination(destination.id, destination.name)}
      onDone={onClose}
      onClose={onClose}
    >
      <DestinationDeletePlan destinationID={destination.id} />
    </ConfirmGesture>
  );
}

function DestinationDeletePlan({ destinationID }: { destinationID: string }) {
  const { t, language } = useI18n();
  const { plan, loadError } = useDeletionPlan(() => fetchExternalDestinationDeletePlan(destinationID), null);
  if (loadError !== null) {
    return <Failure error={loadError} />;
  }
  return plan === null ? <p className="muted">{t("deletion.loading")}</p> : <PlanBody plan={plan} t={t} language={language} />;
}

// « Environnements » : une case par environnement, cochée par défaut.
// Décochée, ses services sortent du plan de chaque destination ; la
// décocher se confirme, recocher part d'un clic.
export function EnvironmentsSection({ environments }: { environments: readonly BackupEnvironment[] }) {
  const t = useT();
  if (environments.length === 0) {
    return null;
  }
  return (
    <section className="stack" aria-labelledby="backup-environments-title">
      <SectionHead id="backup-environments-title" title={t("backup.external_environments_title")} text={t("backup.external_environments_text")} />
      <div className="card stack gap-8">
        {environments.map((environment) => (
          <EnvironmentLine key={environment.id} environment={environment} named={showsEnvironments({ environments: environments.filter((other) => other.project_name === environment.project_name) })} />
        ))}
      </div>
    </section>
  );
}

function EnvironmentLine({ environment, named }: { environment: BackupEnvironment; named: boolean }) {
  const t = useT();
  const action = useAction();
  const [confirming, setConfirming] = useState(false);
  const change = (checked: boolean) => {
    if (checked) {
      action.run(() => setEnvironmentBackup(environment.id, true), { topic: "backups" });
      return;
    }
    setConfirming(true);
  };
  return (
    <div className="backup-path">
      <div className="backup-path-line">
        <b>{environment.project_name}</b>
        {/* R-OBJ-10 : l'environnement ne se nomme qu'à partir du deuxième. */}
        {named && <span className="secondary">{environment.name}</span>}
        <Checkbox className="cluster gap-8" label={t("backup.external_environment_backup")} checked={environment.backup} disabled={action.busy} onChange={change} />
        {!environment.backup && (
          <Pill small tone="neutral">
            {t("backup.env_off")}
          </Pill>
        )}
      </div>
      <Failure error={action.error} />
      {confirming && <EnvironmentOffDialog environment={environment} onClose={() => setConfirming(false)} />}
    </div>
  );
}

// Décocher un environnement : la confirmation de niveau 3 dit que les
// sauvegardes déjà faites restent jusqu'à la fin de leur rétention.
export function EnvironmentOffDialog({ environment, onClose }: { environment: BackupEnvironment; onClose: () => void }) {
  const t = useT();
  return (
    <ConfirmGesture
      confirm={{ mode: "click" }}
      title={t("backup.external_environment_off")}
      question={t("backup.external_environment_off_confirm", environment.project_name)}
      confirmLabel={t("backup.external_environment_off")}
      perform={() => setEnvironmentBackup(environment.id, false)}
      onDone={onClose}
      onClose={onClose}
    />
  );
}

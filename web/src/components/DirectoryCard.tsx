import { Link } from "react-router";

import type { Container } from "../api/containers";
import type { ContainerDirectory, IgnoreKey } from "../api/directory";
import { useProposalActions } from "../hooks/useProposalActions";
import { useT } from "../i18n/context";
import { editBeforeAcceptPath, isOrphan, orphanText } from "../lib/gaps";
import { Button } from "./Button";
import { Card, CardBody, CardHeader } from "./Card";
import { ConfirmInline } from "./ConfirmInline";
import { Failure } from "./Failure";
import { Pill } from "./Pill";

// Ce que l'annuaire sait de ce conteneur : l'unité déclarée à laquelle il se
// rattache, ou, faute d'elle, de quoi l'accepter ou le dire voulu. Une fiche
// archivée garde son dernier rattachement, mais n'a rien à accepter : le
// conteneur n'existe plus. Un conteneur dont le label ne vise rien est dit
// « label orphelin », avec le motif et les deux valeurs : le corriger, ou le
// retirer, ne passe pas par une proposition.
export function DirectoryCard({ container, directory }: { container: Container; directory: ContainerDirectory | null }) {
  const t = useT();
  const actions = useProposalActions();
  if (directory === null) {
    return null;
  }
  const isArchived = container.archived_at !== null;
  if (!directory.declared && isArchived) {
    return null;
  }
  const orphan = isOrphan(directory);
  const key: IgnoreKey = { machine_id: container.machine_id, kind: directory.key_kind, value: directory.key_value };
  return (
    <Card>
      <CardHeader title={t("gap.card_title")} />
      <CardBody gap={10}>
        <Failure error={actions.error} />
        {actions.question.current !== null && (
          <ConfirmInline
            key={actions.question.current.key}
            asking
            question={t("directory.registry_local_question")}
            onConfirm={actions.question.confirm}
            onCancel={actions.question.cancel}
            disabled={actions.busy}
          >
            {t("gap.accept")}
          </ConfirmInline>
        )}
        {directory.declared ? (
          <>
            <span className="cluster">
              <Link to={`/services/annuaire/${directory.service_id}`}>{t(isArchived ? "gap.was_linked" : "gap.linked", directory.service_name)}</Link>
              {directory.weak && (
                <span title={t("gap.weak_help")}>
                  <Pill tone="neutral" dot={false}>
                    {t("gap.weak")}
                  </Pill>
                </span>
              )}
            </span>
            <span className="secondary">
              <span className="mono">{directory.unit_name}</span>
              {directory.match_level !== "" && ` · ${t(`gap.level_${directory.match_level}`)}`}
            </span>
          </>
        ) : (
          <>
            <span className="cluster">
              <Pill tone={directory.ignored ? "neutral" : "warn"}>{t(directory.ignored ? "gap.ignored" : "gap.undeclared")}</Pill>
              {orphan && <Pill tone="warn">{t("gap.orphan")}</Pill>}
              <span className="secondary">
                {t(`gap.key_${directory.key_kind}`)} <span className="mono">{directory.key_value}</span>
              </span>
            </span>
            {orphan && (
              <>
                <span className="secondary">{orphanText(t, directory)}</span>
                <span className="secondary">
                  {t("gap.labels_title")} <code>{directory.label_service === "" ? "—" : directory.label_service}</code> ·{" "}
                  <code>{directory.label_unit === "" ? "—" : directory.label_unit}</code>
                </span>
                <span className="secondary">{t("gap.orphan_help")}</span>
              </>
            )}
            <span className="cluster">
              {directory.ignored ? (
                <Button small variant="ghost" disabled={actions.busy} onClick={() => actions.stopIgnoring(key)}>
                  {t("gap.unignore")}
                </Button>
              ) : (
                <>
                  {!orphan && (
                    <>
                      <Button small variant="primary" disabled={actions.busy} onClick={() => actions.accept({ containerID: container.id, name: directory.key_value })}>
                        {t("gap.accept")}
                      </Button>
                      <Button small variant="ghost" to={editBeforeAcceptPath(container.id)}>
                        {t("gap.edit_before_accept")}
                      </Button>
                    </>
                  )}
                  <Button small variant="ghost" disabled={actions.busy} onClick={() => actions.ignore(key)}>
                    {t("gap.ignore")}
                  </Button>
                </>
              )}
            </span>
          </>
        )}
      </CardBody>
    </Card>
  );
}

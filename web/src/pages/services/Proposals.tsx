import type { ReactNode } from "react";
import { Link } from "react-router";

import type { UndeclaredGroup } from "../../api/directory";
import { proposedExportPath } from "../../api/manifest";
import { Button } from "../../components/Button";
import { Card, CardHeader } from "../../components/Card";
import { ConfirmInline } from "../../components/ConfirmInline";
import { Fold } from "../../components/Disclosure";
import { Failure } from "../../components/Failure";
import { MoreMenu, type MenuAction } from "../../components/MoreMenu";
import { Pill } from "../../components/Pill";
import { Subject, Table } from "../../components/Table";
import { useProposalActions, type AcceptAllResult } from "../../hooks/useProposalActions";
import { useT, type Translate } from "../../i18n/context";
import { acceptanceTarget, containerCount, editBeforeAcceptPath, hasProposals, ignoredOf, ignoreKeyOf, orphanKey, proposalsOf } from "../../lib/gaps";
import "../../components/ServiceTable.scss";

// Ce que les machines font tourner sans que l'annuaire le déclare : une
// proposition par service Compose (traefik, authelia et crowdsec d'un même
// projet sont trois propositions) ou par conteneur. L'opérateur l'accepte
// (le service est déclaré, d'un clic), la modifie avant de l'accepter, ou la
// dit voulue en l'ignorant. Les ignorés se replient dessous, où l'on peut les
// proposer de nouveau. Un conteneur dont le label ne vise rien n'a pas de
// proposition : sa pastille dit le motif, on le corrige par le label. Le
// fichier de l'annuaire peut aussi se proposer d'un coup, à relire avant de
// l'appliquer. Sans proposition ni ignoré, la section n'est pas là.
export function Proposals({ groups }: { groups: UndeclaredGroup[] }) {
  const t = useT();
  const actions = useProposalActions();
  const proposals = proposalsOf(groups);
  const ignored = ignoredOf(groups);
  const adoptable = proposals.filter((group) => group.adoptable);
  if (proposals.length === 0 && ignored.length === 0) {
    return null;
  }
  return (
    <Card className="scroll-x">
      <CardHeader
        title={t("gap.proposals_title")}
        aside={
          <span className="cluster">
            {hasProposals(groups) && (
              <Button small variant="ghost" icon="file" href={proposedExportPath} download="">
                {t("manifest.export_propose")}
              </Button>
            )}
            {adoptable.length > 1 && (
              <Button small icon="check" disabled={actions.busy} onClick={() => actions.acceptAll(adoptable.map((group) => ({ containerID: acceptanceTarget(group), name: nameOf(group) })))}>
                {t("gap.accept_all")}
              </Button>
            )}
            <span className="num">{containerCount(proposals)}</span>
          </span>
        }
      />
      <Failure error={actions.error} />
      {actions.all !== null && <AcceptAllNote result={actions.all} />}
      {actions.question.current !== null && (
        <div className="card-b cluster">
          <span className="mono">{actions.question.current.name}</span>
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
        </div>
      )}
      {proposals.length > 0 && (
        <>
          <p className="secondary card-b">{t("gap.proposals_text")}</p>
          <Table>
            <tbody>
              {proposals.map((group) => (
                <GroupRow key={groupKey(group)} group={group}>
                  {group.adoptable && (
                    <Button small disabled={actions.busy} onClick={() => actions.accept({ containerID: acceptanceTarget(group), name: nameOf(group) })}>
                      {t("gap.accept")}
                    </Button>
                  )}
                  <MoreMenu actions={proposalMenu(t, actions, group)} label={t("entity.more", nameOf(group))} />
                </GroupRow>
              ))}
            </tbody>
          </Table>
        </>
      )}
      {ignored.length > 0 && (
        <div className="card-b">
          <Fold label={t("gap.ignored_fold", ignored.length)} initiallyOpen={false}>
            <p className="secondary">{t("gap.ignored_text")}</p>
            <Table>
              <tbody>
                {ignored.map((group) => (
                  <GroupRow key={groupKey(group)} group={group}>
                    <Button small variant="ghost" disabled={actions.busy} onClick={() => actions.stopIgnoring(ignoreKeyOf(group))}>
                      {t("gap.unignore")}
                    </Button>
                  </GroupRow>
                ))}
              </tbody>
            </Table>
          </Fold>
        </div>
      )}
    </Card>
  );
}

// Les gestes qui ne sont pas « Accepter » : un groupe d'orphelins ne s'accepte
// pas, il ne reste que l'ignorer.
function proposalMenu(t: Translate, actions: ReturnType<typeof useProposalActions>, group: UndeclaredGroup): MenuAction[] {
  const ignore: MenuAction = { label: t("gap.ignore"), disabled: actions.busy, onSelect: () => actions.ignore(ignoreKeyOf(group)) };
  if (!group.adoptable) {
    return [ignore];
  }
  return [{ label: t("gap.edit_before_accept"), to: editBeforeAcceptPath(acceptanceTarget(group)) }, ignore];
}

// Ce que « Tout accepter » a fait : combien sont passées, et lesquelles ont
// été refusées, avec le premier refus. Celles qui attendent la question du
// registre local ne sont ni passées ni refusées : la question les suit.
function AcceptAllNote({ result }: { result: AcceptAllResult }) {
  const t = useT();
  const first = result.refused[0];
  return (
    <div className="card-b" role="status">
      <Pill tone={result.accepted === result.total ? "ok" : "warn"}>{t("gap.accept_all_done", result.accepted, result.total)}</Pill>
      {first !== undefined && (
        <>
          <p className="secondary">{t("gap.accept_all_refused", result.refused.map((refusal) => refusal.name).join(", "))}</p>
          <Failure error={first.error} />
        </>
      )}
    </div>
  );
}

function nameOf(group: UndeclaredGroup): string {
  return group.compose_service === "" ? group.key_value : group.compose_service;
}

function groupKey(group: UndeclaredGroup): string {
  return `${group.machine_id} ${group.key_kind} ${group.key_value}`;
}

// Une ligne : la clé et sa sorte, la machine, les conteneurs du groupe, puis
// les gestes que l'appelant choisit.
function GroupRow({ group, children }: { group: UndeclaredGroup; children: ReactNode }) {
  const t = useT();
  return (
    <tr>
      <td>
        <Subject icon="box">
          <span className="svc-name">
            <span>{nameOf(group)}</span>
            <span className="muted">{group.project === "" ? t(`gap.key_${group.key_kind}`) : t("services.group_project", group.project)}</span>
          </span>
        </Subject>
      </td>
      <td className="wide-only">
        <Link to={`/machines/${group.machine_id}`}>{group.machine_name}</Link>
      </td>
      <td>
        <span className="stack">
          {group.containers.map((container) => (
            <span key={container.id} className="cluster">
              <Link className="mono" to={`/services/conteneurs/${container.id}`}>
                {container.name}
              </Link>
              {container.label_problem !== "" && (
                <span title={t(orphanKey(container.label_problem))}>
                  <Pill tone="warn" dot={false}>
                    {t("gap.orphan")}
                  </Pill>
                </span>
              )}
            </span>
          ))}
        </span>
      </td>
      <td className="td-end">
        <span className="cluster proposal-actions">{children}</span>
      </td>
    </tr>
  );
}

import { useState } from "react";
import { Link, Outlet } from "react-router";

import { deleteProject, fetchProjectDeletePlan, moveService, usePlacementChoices, useProjects, type PlacementChoice, type Project } from "../api/directory";
import { useAction } from "../hooks/useAction";
import { useT, type Translate } from "../i18n/context";
import { placementDestination, projectsSubtitle, publicAddressOf, validatePlacements } from "../lib/projects";
import { publicPagePath } from "../lib/status";
import { ActionButton } from "./ActionButton";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, EmptyCard } from "./Card";
import { Choice } from "./Choice";
import { DeletePlanDialog } from "./DeletePlanDialog";
import { Failure } from "./Failure";
import { PageHead } from "./PageHead";
import { Pill } from "./Pill";
import { ServicesTabs } from "./ServicesTabs";
import { RowLink, Table } from "./Table";
import "./ServiceTable.scss";

// L'onglet Projets : les groupes sous lesquels l'opérateur range ses
// services déclarés. Un projet peut avoir sa page publique, qui se lit sous
// Disponibilité.
export function ProjectsTab() {
  const t = useT();
  const projects = useProjects();
  const [removing, setRemoving] = useState<Project | null>(null);
  const all = projects.data?.projects ?? [];
  return (
    <>
      <PageHead
        title={t("nav.services")}
        subtitle={projects.data ? projectsSubtitle(t, all.length) : ""}
        actions={
          <ActionButton route="POST /api/directory/projects" icon="plus" to="/services/projets/nouveau">
            {t("project.add")}
          </ActionButton>
        }
      />
      <ServicesTabs />
      <PlacementChoices />
      {projects.error && <Failure error={projects.error} />}
      {projects.data && all.length === 0 && <EmptyCard icon="archive" title={t("project.empty_title")} text={t("project.empty_text")} />}
      {projects.data && all.length > 0 && (
        <Card className="scroll-x">
          <Table>
            <thead>
              <tr>
                <th>{t("project.col_project")}</th>
                <th className="wide-only">{t("project.col_title")}</th>
                <th>{t("project.col_publication")}</th>
                <th className="th-num th-end">{t("project.col_services")}</th>
              </tr>
            </thead>
            <tbody>
              {all.map((project) => (
                <tr key={project.id}>
                  <td>
                    <RowLink to={`/services/projets/${project.id}`} icon="archive" actions={[{ label: t("project.delete"), danger: true, onSelect: () => setRemoving(project) }]}>
                      {project.name}
                    </RowLink>
                  </td>
                  <td className="wide-only">{project.title !== "" ? project.title : <span className="muted">—</span>}</td>
                  <td>
                    <PublicationCell project={project} />
                  </td>
                  <td className="num td-num td-end">{project.service_ids.length}</td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
      {removing !== null && (
        <DeletePlanDialog
          question={deleteConfirm(t, removing)}
          confirmLabel={t("project.delete")}
          loadPlan={() => fetchProjectDeletePlan(removing.id)}
          perform={() => deleteProject(removing.id)}
          topic="all"
          onDone={() => setRemoving(null)}
          onClose={() => setRemoving(null)}
        />
      )}
      {/* Les fenêtres de l'adresse : créer ou modifier un projet. */}
      <Outlet />
    </>
  );
}

// Le bandeau d'après la mise à jour : les services qui étaient dans plusieurs
// projets, chacun avec ses anciens projets et le proposé coché. « Valider »
// range un service dans le projet coché, « Tout valider » les range tous ; le
// bandeau part avec le dernier choix fait.
function PlacementChoices() {
  const t = useT();
  const choices = usePlacementChoices();
  const action = useAction();
  const [picked, setPicked] = useState<Record<string, string>>({});
  const all = choices.data?.choices ?? [];
  if (all.length === 0) {
    return null;
  }
  const validateAll = (
    <Button small variant="primary" icon="check" disabled={action.busy} onClick={() => action.run(() => validatePlacements(all, picked, moveService), { topic: "directory" })}>
      {t("placement.validate_all")}
    </Button>
  );
  return (
    <Card>
      <CardHeader title={all.length === 1 ? t("placement.title_one") : t("placement.title", all.length)} aside={validateAll} />
      <CardBody gap={8}>
        <Failure error={action.error} />
        {all.map((choice) => (
          <PlacementRow
            key={choice.service_id}
            choice={choice}
            picked={picked[choice.service_id] ?? choice.proposed_project}
            onPick={(name) => setPicked({ ...picked, [choice.service_id]: name })}
          />
        ))}
      </CardBody>
    </Card>
  );
}

function PlacementRow({ choice, picked, onPick }: { choice: PlacementChoice; picked: string; onPick: (name: string) => void }) {
  const t = useT();
  const action = useAction();
  const option = choice.options.find((candidate) => candidate.project_name === picked) ?? choice.options[0];
  return (
    <div className="cluster">
      <span className="stack gap-8">
        <b>
          {choice.service_name} <span className="secondary">· {choice.machine_name}</span>
        </b>
        <span className="secondary">{t("placement.former_projects", choice.former_projects.join(", "))}</span>
        {choice.former_name !== "" && <span className="secondary">{t("placement.renamed", choice.service_name, choice.former_name)}</span>}
        <Failure error={action.error} />
      </span>
      <Choice
        label={t("placement.choose", choice.service_name)}
        name={`placement-${choice.service_id}`}
        choices={choice.options.map((candidate) => candidate.project_name)}
        value={picked}
        text={(name) => name}
        onChange={onPick}
      />
      <Button
        small
        disabled={action.busy || option === undefined}
        onClick={() => option !== undefined && action.run(() => moveService(choice.service_id, placementDestination(option)), { topic: "directory" })}
      >
        {t("placement.validate")}
      </Button>
    </div>
  );
}

// La page publique du projet : son adresse, qui mène à ses composants.
function PublicationCell({ project }: { project: Project }) {
  const t = useT();
  if (project.publication === null) {
    return <span className="muted">—</span>;
  }
  return (
    <Link to={publicPagePath(project.id)} title={t("project.open_availability")}>
      <Pill tone="ok">{publicAddressOf(project.publication.slug)}</Pill>
    </Link>
  );
}

// Ce que la suppression coûte, dit avant de la faire : les services quittent
// le projet, ils restent dans l'annuaire ; sa page publique part avec lui.
function deleteConfirm(t: Translate, project: Project): string {
  const published = project.publication !== null;
  if (published) {
    return t("project.delete_confirm_published", project.name, publicAddressOf(project.publication?.slug ?? ""));
  }
  switch (project.service_ids.length) {
    case 0:
      return t("project.delete_confirm_none", project.name);
    case 1:
      return t("project.delete_confirm_one", project.name);
    default:
      return t("project.delete_confirm", project.service_ids.length, project.name);
  }
}

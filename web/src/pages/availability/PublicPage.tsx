import { useState } from "react";
import { Link, Outlet, useParams } from "react-router";

import { useProject } from "../../api/directory";
import { returnToAutomatic, useStatusComponents, type StatusComponent } from "../../api/status";
import { ActionButton } from "../../components/ActionButton";
import { Button } from "../../components/Button";
import { Card, EmptyCard } from "../../components/Card";
import { ConfirmGesture } from "../../components/ConfirmGesture";
import { Failure } from "../../components/Failure";
import { Icon } from "../../components/Icon";
import { Loaded } from "../../components/Loaded";
import { PageHead } from "../../components/PageHead";
import { Pill } from "../../components/Pill";
import { Subject, Table } from "../../components/Table";
import { useT } from "../../i18n/context";
import { projectsPath } from "../../lib/hierarchy";
import { projectLabel, publicAddressOf } from "../../lib/projects";
import { componentPath, newComponentPath, publicPagesPath } from "../../lib/status";
import { NotFound } from "../NotFound";
import { StatusStatePill } from "./StatusStatePill";

// La page publique d'un projet : son adresse, son état d'ensemble, et ses
// composants avec les objets qui les font vivre (ce que le visiteur ne voit
// jamais). Sans composant saisi, la page montre un composant par service du
// projet : ils se lisent ici, marqués automatiques. Saisir un premier composant
// les remplace tous. Une page dont tous les composants ont été gardés à la
// mise à jour (figés par la migration des environnements) le dit et offre d'y
// revenir (R-C1-14).
export function PublicPage() {
  const { id = "" } = useParams();
  const t = useT();
  const project = useProject(id);
  const components = useStatusComponents(id);
  if (project.error?.status === 404) {
    return <NotFound />;
  }
  return (
    <Loaded resource={project}>
      {(found) => (
        <>
          <PageHead
            title={projectLabel(found)}
            subtitle={found.publication === null ? t("availability.page_unpublished") : t("availability.page_subtitle", publicAddressOf(found.publication.slug))}
            actions={
              <>
                {found.publication !== null && (
                  <a className="btn btn-secondary" href={found.publication.public_url} target="_blank" rel="noopener noreferrer">
                    <Icon name="external" />
                    {t("availability.open_public")}
                  </a>
                )}
                <Button to={`${projectsPath}/${encodeURIComponent(found.id)}/modifier`}>
                  {t("availability.edit_publication")}
                </Button>
                {found.publication !== null && (
                  <ActionButton route="POST /api/status/components" icon="plus" to={newComponentPath(found.id)}>
                    {t("availability.add_component")}
                  </ActionButton>
                )}
              </>
            }
          />
          <p>
            <Link to={publicPagesPath}>{t("availability.back_to_pages")}</Link>
          </p>
          {components.error && <Failure error={components.error} />}
          <Loaded resource={components}>{(response) => <Components projectID={found.id} components={response.components} global={response.global} published={found.publication !== null} />}</Loaded>
          {/* La fenêtre de l'adresse : ajouter ou modifier un composant. */}
          <Outlet />
        </>
      )}
    </Loaded>
  );
}

function Components({ projectID, components, global, published }: { projectID: string; components: StatusComponent[]; global: StatusComponent["effective"]; published: boolean }) {
  const t = useT();
  if (!published) {
    return <EmptyCard icon="eye" title={t("availability.unpublished_title")} text={t("availability.unpublished_text")} />;
  }
  if (components.length === 0) {
    return <EmptyCard icon="eye" title={t("availability.components_empty_title")} text={t("availability.components_empty_text")} />;
  }
  const allImplicit = components.every((component) => component.implicit);
  const allFrozen = components.every((component) => component.frozen);
  return (
    <>
      <span className="machine-state">
        <span className="field-label">{t("availability.global_label")}</span>
        {global === "" ? <Pill tone="neutral">{t("availability.global_none")}</Pill> : <StatusStatePill state={global} />}
      </span>
      {allImplicit && <p className="secondary">{t("availability.implicit_note")}</p>}
      {allFrozen && <FrozenNote projectID={projectID} count={components.length} />}
      <Card className="scroll-x">
        <Table>
          <thead>
            <tr>
              <th>{t("availability.col_component")}</th>
              <th className="wide-only">{t("availability.col_objects")}</th>
              <th className="wide-only">{t("availability.col_derived")}</th>
              <th className="th-end">{t("availability.col_shown")}</th>
            </tr>
          </thead>
          <tbody>
            {components.map((component) => (
              <ComponentRow key={component.id} projectID={projectID} component={component} />
            ))}
          </tbody>
        </Table>
      </Card>
    </>
  );
}

// FrozenNote dit pourquoi la page ne suit plus les services du projet, et
// offre de revenir aux composants automatiques : un clic confirme, les
// composants gardés partent.
function FrozenNote({ projectID, count }: { projectID: string; count: number }) {
  const t = useT();
  const [confirming, setConfirming] = useState(false);
  return (
    <>
      <p className="secondary">{t("availability.frozen_note")}</p>
      <p>
        <Button onClick={() => setConfirming(true)}>{t("availability.back_to_automatic")}</Button>
      </p>
      {confirming && (
        <ConfirmGesture
          confirm={{ mode: "click" }}
          title={t("availability.back_to_automatic")}
          question={t("availability.back_to_automatic_confirm", count)}
          confirmLabel={t("availability.back_to_automatic")}
          perform={() => returnToAutomatic(projectID)}
          onDone={() => setConfirming(false)}
          onClose={() => setConfirming(false)}
        />
      )}
    </>
  );
}

function ComponentRow({ projectID, component }: { projectID: string; component: StatusComponent }) {
  const t = useT();
  const names = component.members.map((member) => member.name || t("component.missing")).join(", ");
  const imposed = component.effective !== component.derived;
  return (
    <tr>
      <td>
        {component.implicit ? (
          <span className="cell-stack">
            <Subject icon="eye">{component.name}</Subject>
            <span className="secondary">{t("availability.implicit")}</span>
          </span>
        ) : (
          <span className="cell-stack">
            <Link className="svc" to={componentPath(projectID, component.id)}>
              <Subject icon="eye">{component.name}</Subject>
            </Link>
            {component.frozen && <span className="secondary">{t("availability.frozen")}</span>}
          </span>
        )}
      </td>
      <td className="wide-only">
        <span className="cell-stack">
          <span>{t(component.members.length === 1 ? "availability.objects_count" : "availability.objects_counts", component.members.length)}</span>
          {names !== "" && <span className="secondary">{names}</span>}
        </span>
      </td>
      <td className="wide-only">
        <StatusStatePill state={component.derived} />
      </td>
      <td className="td-end">
        <span className="cell-stack end">
          <StatusStatePill state={component.effective} />
          {component.effective === "" && <span className="secondary">{t("availability.hidden")}</span>}
          {imposed && component.effective !== "" && <span className="secondary">{t("availability.imposed")}</span>}
        </span>
      </td>
    </tr>
  );
}

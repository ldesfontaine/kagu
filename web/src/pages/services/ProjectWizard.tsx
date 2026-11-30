import { Link, useNavigate, useParams } from "react-router";

import { saveProject, useProject, useProjects, useProjectServices, type Project, type ProjectsResponse } from "../../api/directory";
import { Failure } from "../../components/Failure";
import { Checkbox, Field, Input, Textarea } from "../../components/Field";
import { Modal } from "../../components/Modal";
import { EnumSelect } from "../../components/Select";
import { Wizard, type WizardStep } from "../../components/Wizard";
import { useAction } from "../../hooks/useAction";
import { useForm } from "../../hooks/useForm";
import { useI18n, useT, type Translate } from "../../i18n/context";
import { isFormModified } from "../../lib/modal";
import { projectsPath } from "../../lib/hierarchy";
import { emptyProjectForm, projectFormOf, projectRequestOf, slugSuggestionOf, type ProjectFormValues } from "../../lib/projects";

// « Nouveau projet » : la fenêtre de la liste des projets, à l'adresse
// /projets/nouveau, ou « Modifier le projet », à /projets/:id/modifier,
// ouvert aussi du menu d'un projet ou de la fiche de son seul service. Un seul écran : le projet (un nom, un titre, et à la
// création le nom de son environnement principal, R-C1-1) et sa page publique, facultative : un projet publié a sa page à /statut/<adresse>,
// qui montre un composant par service du projet et porte son titre. Dépublier
// retire la page, pas le projet. En édition, il remplace le projet entier ; le
// serveur valide et répond par la clé du refus.
export function ProjectWizard() {
  const { id } = useParams();
  const isEditing = id !== undefined;
  const t = useT();
  const { language } = useI18n();
  const navigate = useNavigate();
  const existing = useProject(id ?? null);
  const members = useProjectServices(id ?? null);
  const projects = useProjects(!isEditing);
  const start = startOf(language, isEditing ? existing.data : null, projects.data);
  const form = useForm(emptyProjectForm(language, ""), { source: start, fill: (values) => values });
  const action = useAction();

  const close = () => void navigate(projectsPath, { replace: true });
  const save = () => {
    const body = projectRequestOf(form.values);
    action.run(() => saveProject(id, body), { topic: "all", onDone: close });
  };

  const base = start ?? emptyProjectForm(language, "");
  return (
    <Modal title={isEditing ? t("project.edit_title") : t("project.new_title")} onClose={close} dirty={form.isFilled && isFormModified(form.values, base)} wide>
      <p className="secondary">{isEditing ? t("project.edit_subtitle") : t("project.new_subtitle")}</p>
      {existing.error && <Failure error={existing.error} />}
      {form.isFilled && (
        <Wizard
          steps={stepsOf(t, form, isEditing, members.data?.services ?? [])}
          mode={isEditing ? "edit" : "create"}
          onSubmit={save}
          submitLabel={isEditing ? t("project.save") : t("project.create")}
          submitIcon={isEditing ? "check" : "plus"}
          busy={action.busy}
          error={action.error}
        />
      )}
    </Modal>
  );
}

// Ce dont le formulaire part : le projet modifié ; à la création, un projet
// vide dont le principal porte le nom que le serveur rend (R-C1-1). Nul tant
// que la source n'est pas arrivée.
function startOf(language: string, existing: Project | null, projects: ProjectsResponse | null): ProjectFormValues | null {
  if (existing !== null) {
    return projectFormOf(existing);
  }
  if (projects !== null) {
    return emptyProjectForm(language, projects.main_environment_name);
  }
  return null;
}

type ProjectForm = ReturnType<typeof useForm<ProjectFormValues, ProjectFormValues>>;

function stepsOf(t: Translate, form: ProjectForm, isEditing: boolean, services: { id: string; name: string; machine_name: string }[]): WizardStep[] {
  const { values, change } = form;
  return [
    {
      id: "project",
      title: t("project.step_project"),
      validate: () => (values.published && values.slug.trim() === "" ? "project.publish_slug_invalid" : null),
      render: () => (
        <>
          <Field label={t("project.name_label")} htmlFor="project-name" help={t("project.name_help")}>
            <Input
              id="project-name"
              mono
              type="text"
              value={values.name}
              onChange={(event) => change("name", event.target.value)}
              placeholder={t("project.name_placeholder")}
              maxLength={24}
              autoComplete="off"
              autoFocus
              required
            />
          </Field>
          {!isEditing && (
            <Field label={t("project.environment_label")} htmlFor="project-environment" help={t("project.environment_help")}>
              <Input
                id="project-environment"
                mono
                type="text"
                value={values.environment}
                onChange={(event) => change("environment", event.target.value)}
                maxLength={16}
                autoComplete="off"
                required
              />
            </Field>
          )}
          <Field label={t("project.title_label")} htmlFor="project-title" tip={t("project.title_tip")}>
            <Input id="project-title" type="text" value={values.title} onChange={(event) => change("title", event.target.value)} maxLength={80} autoComplete="off" />
          </Field>
          {services.length > 0 && (
            <p className="secondary">
              {t("project.services_text")}{" "}
              {services.map((service, index) => (
                <span key={service.id}>
                  {index > 0 && ", "}
                  <Link to={`/services/annuaire/${service.id}`}>{service.name}</Link>
                </span>
              ))}
            </p>
          )}
          <Field label={t("project.publish_label")} help={t("project.publish_help")} tip={t("project.publish_tip")}>
            <Checkbox
              label={t("project.publish_check")}
              checked={values.published}
              onChange={(published) => {
                change("published", published);
                if (published && values.slug === "") {
                  change("slug", slugSuggestionOf(values.name));
                }
              }}
            />
          </Field>
          {values.published && (
            <>
              <Field label={t("project.slug_label")} htmlFor="project-slug" help={t("project.slug_help")}>
                <Input
                  id="project-slug"
                  mono
                  type="text"
                  value={values.slug}
                  onChange={(event) => change("slug", event.target.value)}
                  placeholder={t("project.slug_placeholder")}
                  maxLength={63}
                  autoComplete="off"
                  required
                />
              </Field>
              <Field label={t("project.announcement_label")} htmlFor="project-announcement" help={t("project.announcement_help")}>
                <Textarea id="project-announcement" value={values.announcement} onChange={(event) => change("announcement", event.target.value)} maxLength={500} rows={3} />
              </Field>
              <PublicationLanguage form={form} />
            </>
          )}
        </>
      ),
    },
  ];
}

function PublicationLanguage({ form }: { form: ProjectForm }) {
  const t = useT();
  const { languages } = useI18n();
  return (
    <Field label={t("project.language_label")} htmlFor="project-language" tip={t("project.language_tip")}>
      <EnumSelect id="project-language" value={form.values.language} values={languages} labelKey="language." onChange={(chosen) => form.change("language", chosen)} />
    </Field>
  );
}

import { useState } from "react";

import { saveProject, type Project } from "../../api/directory";
import { Button } from "../../components/Button";
import { Failure } from "../../components/Failure";
import { Field, Input } from "../../components/Field";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";

// Créer un projet sans quitter l'assistant d'un service : le nom, son
// environnement principal (prérempli du nom que rend le serveur, R-C1-1), un
// bouton, et le projet est créé puis choisi. Sans cela, l'étape « Projet »
// finissait sur une impasse et un assistant à moitié rempli. Entrée crée le
// projet : elle ne passe pas à l'étape suivante.
export function NewProject({ mainEnvironmentName, onCreated }: { mainEnvironmentName: string; onCreated: (project: Project) => void }) {
  const t = useT();
  const action = useAction();
  const [name, setName] = useState("");
  const [typedEnvironment, setEnvironment] = useState<string | null>(null);
  const environment = typedEnvironment ?? mainEnvironmentName;
  const create = () => {
    if (name.trim() === "") {
      return;
    }
    action.run(() => saveProject(undefined, { name: name.trim(), title: "", environment: environment.trim(), publication: null }), {
      topic: "directory",
      onDone: (project) => {
        setName("");
        setEnvironment(null);
        onCreated(project);
      },
    });
  };
  const createOnEnter = (event: { key: string; preventDefault: () => void }) => {
    if (event.key === "Enter") {
      event.preventDefault();
      create();
    }
  };
  return (
    <div className="new-project">
      <div className="grid-2">
        <Field label={t("directory.projects_new_label")} htmlFor="service-new-project" help={t("project.name_help")}>
          <Input
            id="service-new-project"
            mono
            type="text"
            value={name}
            onChange={(event) => setName(event.target.value)}
            onKeyDown={createOnEnter}
            placeholder={t("directory.projects_new_placeholder")}
            maxLength={24}
            autoComplete="off"
          />
        </Field>
        <Field label={t("project.environment_label")} htmlFor="service-new-environment" help={t("project.environment_help")}>
          <Input
            id="service-new-environment"
            mono
            type="text"
            value={environment}
            onChange={(event) => setEnvironment(event.target.value)}
            onKeyDown={createOnEnter}
            maxLength={16}
            autoComplete="off"
          />
        </Field>
      </div>
      <Button icon="plus" disabled={action.busy || name.trim() === ""} onClick={create}>
        {t("directory.projects_new_create")}
      </Button>
      <Failure error={action.error} />
    </div>
  );
}

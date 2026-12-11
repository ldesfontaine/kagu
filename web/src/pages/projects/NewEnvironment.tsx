import { useState } from "react";
import { useNavigate } from "react-router";

import { createEnvironment } from "../../api/directory";
import { Field, Input } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { projectPagePath } from "../../lib/hierarchy";

// « Ajouter un environnement » : un nom, un geste. L'environnement naît vide ;
// le serveur juge le nom (minuscules et chiffres) et son unicité dans le
// projet. La page du projet s'ouvre ensuite sur le nouvel environnement.
export function NewEnvironment({ projectID, onClose }: { projectID: string; onClose: () => void }) {
  const t = useT();
  const action = useAction();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const trimmed = name.trim();
  const create = () => action.run(() => createEnvironment(projectID, trimmed), { topic: "all", onDone: (created) => {
        onClose();
        navigate(projectPagePath(projectID, created.name));
      },
    });
  return (
    <ModalForm
      title={t("project.environment_add")}
      onClose={onClose}
      dirty={trimmed !== ""}
      onSubmit={create}
      submitLabel={t("project.environment_add_submit")}
      submitIcon="plus"
      busy={action.busy}
      canSubmit={trimmed !== ""}
      error={action.error}
    >
      <Field label={t("project.environment_name_label")} htmlFor="new-environment-name" help={t("project.environment_new_help")}>
        <Input
          id="new-environment-name"
          mono
          type="text"
          value={name}
          onChange={(event) => setName(event.target.value)}
          placeholder={t("project.environment_new_placeholder")}
          maxLength={16}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          autoFocus
          required
        />
      </Field>
    </ModalForm>
  );
}

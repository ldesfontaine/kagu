import { useState, type ReactNode } from "react";
import { useNavigate } from "react-router";

import { createEnvironment, type Project } from "../../api/directory";
import { Field, Input } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { projectPagePath } from "../../lib/hierarchy";
import { mainEnvironmentOf } from "../../lib/projects";
import { CopyEnvironment } from "./CopyEnvironment";
import { EnvironmentKindChoice, type EnvironmentKind } from "./EnvironmentKind";

// « Ajouter un environnement » : vide, ou la copie du principal (C2 §3). Vide :
// un nom, un geste ; l'environnement naît sans service, le serveur juge le nom
// (minuscules et chiffres) et son unicité dans le projet. La copie a son plan
// (CopyEnvironment). La page du projet s'ouvre ensuite sur le nouvel
// environnement.
export function NewEnvironment({ project, onClose }: { project: Project; onClose: () => void }) {
  const main = mainEnvironmentOf(project);
  // Un principal sans service n'a rien à copier : la copie ne se propose pas.
  const copyable = main !== undefined && main.service_ids.length > 0;
  const [kind, setKind] = useState<EnvironmentKind>(copyable ? "copy" : "empty");
  if (kind === "copy" && main !== undefined) {
    return <CopyEnvironment project={project} source={main} onClose={onClose} kindChoice={<EnvironmentKindChoice kind="copy" sourceName={main.name} onChange={setKind} />} />;
  }
  return <EmptyEnvironment project={project} onClose={onClose} kindChoice={copyable ? <EnvironmentKindChoice kind="empty" sourceName={main?.name ?? ""} onChange={setKind} /> : null} />;
}

function EmptyEnvironment({ project, onClose, kindChoice }: { project: Project; onClose: () => void; kindChoice: ReactNode }) {
  const t = useT();
  const action = useAction();
  const navigate = useNavigate();
  const [name, setName] = useState("");
  const trimmed = name.trim();
  const create = () => action.run(() => createEnvironment(project.id, trimmed), { topic: "all", onDone: (created) => {
        onClose();
        navigate(projectPagePath(project.id, created.name));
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
      {kindChoice}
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

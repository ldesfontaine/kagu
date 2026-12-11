import { useState, type ReactNode } from "react";

import type { ServiceVariable } from "../api/directory";
import { useT } from "../i18n/context";
import { pasteChanges, readDotenv, withoutSecretValues, type DotenvEntry, type PasteChanges, type PasteLine, type SecretBirth } from "../lib/dotenv";
import { pasteClashes, type UnitSettings } from "../lib/variables";
import { Button } from "./Button";
import { Field, Textarea } from "./Field";
import { Modal, ModalCancel } from "./Modal";
import { Select } from "./Select";
import { VariableTable } from "./VariableTable";

// « Coller un .env » (D3 R-D3-12) : la fenêtre lit le texte dans le navigateur
// et montre l'aperçu ; elle n'envoie rien. « Appliquer » rend à la page ce qui
// s'applique (onApply) et la page envoie. Le texte collé ne vit que dans l'état
// de la fenêtre : fermée, il disparaît. Les valeurs de secret ne sortent de la
// fenêtre que par onApplyAndDeploy, le temps du geste : la page les envoie dans
// le déploiement sans les garder. Sans lui, la fenêtre ne les garde pas, même
// un instant ; onApply n'en reçoit jamais.
// units : les réglages qui sont déjà là, pour choisir l'unité qui reçoit les
// réglages et signaler un nom déjà dans l'autre groupe ; variables : les
// secrets déjà déclarés. failure : l'erreur de la page, sous la zone.
export function PasteEnvModal({
  units,
  variables,
  busy,
  failure = null,
  onApply,
  onApplyAndDeploy,
  onClose,
}: {
  units: readonly UnitSettings[];
  variables: readonly ServiceVariable[];
  busy: boolean;
  failure?: ReactNode;
  onApply: (changes: PasteChanges, unitName: string) => void;
  onApplyAndDeploy?: ((changes: PasteChanges, unitName: string) => void) | undefined;
  onClose: () => void;
}) {
  const t = useT();
  const [text, setText] = useState("");
  const [moved, setMoved] = useState<ReadonlySet<string>>(new Set());
  const [births, setBirths] = useState<Readonly<Record<string, SecretBirth>>>({});
  const [chosenUnit, setChosenUnit] = useState(units[0]?.name ?? "");
  const keepsValues = onApplyAndDeploy !== undefined;

  const reading = text === "" ? null : readDotenv(text);
  const lines = reading?.ok === true ? reading.entries.map((entry) => lineOf(entry, moved, births, keepsValues)) : [];
  const changes = pasteChanges(lines);
  const clashing = pasteClashes(lines, units, variables);
  const applicable = Object.keys(changes.settings).length + changes.secrets.length > 0 && clashing.size === 0;
  const withValues = keepsValues && Object.keys(changes.secretValues).length > 0;

  const move = (name: string) => setMoved(toggled(moved, name));
  const setBirth = (name: string, birth: SecretBirth) => setBirths({ ...births, [name]: birth });

  return (
    <Modal
      title={t("variables.paste_title")}
      onClose={onClose}
      dirty={text !== ""}
      wide
      actions={
        <>
          <ModalCancel />
          <Button variant={withValues ? "secondary" : "primary"} disabled={busy || !applicable} onClick={() => onApply(withoutSecretValues(changes), chosenUnit)}>
            {t("variables.paste_apply")}
          </Button>
          {withValues && (
            <Button variant="primary" disabled={busy || !applicable} onClick={() => onApplyAndDeploy?.(changes, chosenUnit)}>
              {t("variables.paste_apply_deploy")}
            </Button>
          )}
        </>
      }
    >
      <Field label={t("variables.paste_label")} htmlFor="paste-env" help={t("variables.paste_notice")}>
        <Textarea
          id="paste-env"
          mono
          rows={8}
          value={text}
          onChange={(event) => setText(event.target.value)}
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          autoFocus
        />
      </Field>
      {units.length > 1 && (
        <Field label={t("variables.unit_label")} htmlFor="paste-unit">
          <Select id="paste-unit" value={chosenUnit} options={units.map((unit) => ({ value: unit.name, label: unit.name }))} onChange={setChosenUnit} />
        </Field>
      )}
      {reading?.ok === false && <p role="alert">{t("variables.paste_refused")}</p>}
      {failure}
      {lines.length > 0 && <VariableTable units={units} variables={variables} preview={{ lines, onMove: move, onBirth: setBirth }} />}
    </Modal>
  );
}

// Une ligne de l'aperçu : la lecture, avec le groupe changé d'un clic et la
// naissance choisie. Sans endroit où poser une valeur de secret, elle est vide.
function lineOf(entry: DotenvEntry, moved: ReadonlySet<string>, births: Readonly<Record<string, SecretBirth>>, keepsValues: boolean): PasteLine {
  const group = moved.has(entry.name) ? (entry.group === "setting" ? "secret" : "setting") : entry.group;
  return { ...entry, group, birth: births[entry.name] ?? "typed", value: group === "secret" && !keepsValues ? "" : entry.value };
}

function toggled(names: ReadonlySet<string>, name: string): Set<string> {
  const next = new Set(names);
  if (!next.delete(name)) {
    next.add(name);
  }
  return next;
}

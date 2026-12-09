import { useState } from "react";

import { Checkbox, Field, Input } from "../../components/Field";
import { Choice } from "../../components/Choice";
import { ModalForm } from "../../components/ModalForm";
import { Select } from "../../components/Select";
import type { NewVariableKind } from "../../components/VariableTable";
import { useT } from "../../i18n/context";
import type { UnitSettings } from "../../lib/variables";
import type { ApiError } from "../../api/client";

export type NewVariable = { kind: "setting"; unitName: string; name: string; value: string } | { kind: "secret"; name: string; required: boolean };

const kinds = ["setting", "secret"] as const satisfies readonly NewVariableKind[];

// « Ajouter… » : un réglage (sa valeur se voit) ou un secret (son nom seul ;
// la valeur se pose sur la machine). Le serveur juge le nom.
export function AddVariable({
  units,
  initialKind,
  busy,
  error,
  onAdd,
  onClose,
}: {
  units: readonly UnitSettings[];
  initialKind: NewVariableKind;
  busy: boolean;
  error: ApiError | null;
  onAdd: (variable: NewVariable) => void;
  onClose: () => void;
}) {
  const t = useT();
  const [kind, setKind] = useState<NewVariableKind>(initialKind);
  const [unitName, setUnitName] = useState(units[0]?.name ?? "");
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [required, setRequired] = useState(false);
  const trimmed = name.trim();
  const submit = () => onAdd(kind === "setting" ? { kind, unitName, name: trimmed, value } : { kind, name: trimmed, required });
  return (
    <ModalForm title={t("variables.add_title")} onClose={onClose} dirty={trimmed !== ""} onSubmit={submit} submitLabel={t("variables.add_submit")} submitIcon="plus" busy={busy} canSubmit={trimmed !== ""} error={error}>
      <Choice label={t("variables.kind_label")} name="variable-kind" choices={kinds} value={kind} text={(choice) => t(`variables.kind_${choice}`)} onChange={setKind} />
      {kind === "setting" && units.length > 1 && (
        <Field label={t("variables.unit_label")} htmlFor="variable-unit">
          <Select id="variable-unit" value={unitName} options={units.map((unit) => ({ value: unit.name, label: unit.name }))} onChange={setUnitName} />
        </Field>
      )}
      <Field label={t("variables.name_label")} htmlFor="variable-name" help={t("variables.name_help")}>
        <Input id="variable-name" mono type="text" value={name} onChange={(event) => setName(event.target.value)} maxLength={64} autoComplete="off" autoCapitalize="off" spellCheck={false} autoFocus required />
      </Field>
      {kind === "setting" ? (
        <Field label={t("variables.value_label")} htmlFor="variable-value">
          <Input id="variable-value" mono type="text" value={value} onChange={(event) => setValue(event.target.value)} maxLength={256} autoComplete="off" spellCheck={false} />
        </Field>
      ) : (
        <Checkbox label={t("variables.required_label")} checked={required} onChange={setRequired} />
      )}
    </ModalForm>
  );
}

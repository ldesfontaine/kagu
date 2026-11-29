import type { ReactNode } from "react";

import { Field, Input } from "../../components/Field";
import { ObjectPicker } from "../../components/ObjectPicker";
import { useT } from "../../i18n/context";
import type { MemberChoice } from "../../lib/status";

interface IncidentFieldValues {
  title: string;
  targets: MemberChoice[];
  startsAt: string;
  endsAt: string;
}

interface IncidentFieldsProps<Values extends IncidentFieldValues> {
  values: Values;
  change: <Key extends keyof Values>(key: Key, value: Values[Key]) => void;
  // Début des identifiants des champs : « edit » donne « edit-title ». Les
  // libellés (htmlFor) et les sélecteurs des tests e2e s'y accrochent.
  idPrefix: string;
  // La fenêtre n'appartient qu'à une maintenance.
  maintenance: boolean;
  // Les aides de saisie (bulle « ? » du titre, aide de la fenêtre) : la création les montre, la correction non.
  titleTip?: string | undefined;
  windowHelp?: string | undefined;
  // Un titre qu'on tape tout de suite : focus et pas d'autocomplétion.
  autoFocus?: boolean;
  // Le nom d'une cible que les listes du serveur ne connaissent pas (ou plus).
  nameOf: (choice: MemberChoice) => string;
  // Les champs propres à la création se glissent entre les nôtres : l'ordre à l'écran est celui de la fenêtre.
  afterTitle?: ReactNode;
  afterWindow?: ReactNode;
}

// Ce que la création et la correction d'un incident saisissent de la même
// façon : le titre, la fenêtre d'une maintenance, les objets visés.
export function IncidentFields<Values extends IncidentFieldValues>({ values, change, idPrefix, maintenance, titleTip, windowHelp, autoFocus = false, nameOf, afterTitle, afterWindow }: IncidentFieldsProps<Values>) {
  const t = useT();
  return (
    <>
      <Field label={t("incident.title_label")} htmlFor={`${idPrefix}-title`} {...(titleTip === undefined ? {} : { tip: titleTip })}>
        <Input
          id={`${idPrefix}-title`}
          type="text"
          value={values.title}
          onChange={(event) => change("title", event.target.value)}
          maxLength={120}
          autoComplete={autoFocus ? "off" : undefined}
          autoFocus={autoFocus}
          required
        />
      </Field>
      {afterTitle}
      {maintenance && (
        <div className="grid-2">
          <Field label={t("incident.starts_label")} htmlFor={`${idPrefix}-starts`} help={windowHelp}>
            <Input id={`${idPrefix}-starts`} mono type="datetime-local" value={values.startsAt} onChange={(event) => change("startsAt", event.target.value)} required />
          </Field>
          <Field label={t("incident.ends_label")} htmlFor={`${idPrefix}-ends`}>
            <Input id={`${idPrefix}-ends`} mono type="datetime-local" value={values.endsAt} onChange={(event) => change("endsAt", event.target.value)} required />
          </Field>
        </div>
      )}
      {afterWindow}
      <Field label={t("incident.targets_label")} tip={t("incident.targets_tip")}>
        <ObjectPicker
          value={values.targets}
          onChange={(targets) => change("targets", targets)}
          labelKeyPrefix="component.kind_"
          label={t("incident.targets_label")}
          addLabel={t("incident.add_target")}
          nameOf={nameOf}
        />
      </Field>
    </>
  );
}

import type { ReachEnvironment, ReachMachine, ReachService } from "../../api/apiTokens";
import { useMachines } from "../../api/machines";
import { Select } from "../../components/Select";
import { Note } from "../../components/Card";
import { Checkbox, Input } from "../../components/Field";
import { useT } from "../../i18n/context";
import { kindsByID } from "../../lib/machines";
import { chooseEnvironmentsMode, environmentLabel, parseGuestNumbers, servicesOffered, toggleEnvironment, toggleVerb, type ReachFormValues, type ReachMode } from "../../lib/apiTokens";
import "./VerbChoices.scss";

// Jusqu'où les verbes d'un jeton en écriture portent : toutes les machines ou
// une liste à cocher ; et, si un verbe Proxmox est coché, tous les invités ou
// des numéros ; puis tous les environnements (le socle excepté par le serveur)
// ou une liste, et tous leurs services ou une liste. Rien n'est limité
// d'avance. Une liste vide est permise et dite : le jeton n'agirait sur rien.
export function ReachChoices({
  machines,
  environments,
  services,
  values,
  withGuests,
  idPrefix,
  onChange,
}: {
  machines: ReachMachine[];
  environments: ReachEnvironment[];
  services: ReachService[];
  values: ReachFormValues;
  withGuests: boolean;
  idPrefix: string;
  onChange: (patch: Partial<ReachFormValues>) => void;
}) {
  const t = useT();
  const kinds = kindsByID(useMachines().data?.machines ?? []);
  const modeOptions = (all: string, some: string) => [
    { value: "all", label: all },
    { value: "some", label: some },
  ];
  const modeOf = (chosen: string): ReachMode => (chosen === "some" ? "some" : "all");
  const offeredServices = servicesOffered(values, services);
  const guestsInvalid = withGuests && values.guestsMode === "some" && parseGuestNumbers(values.guests) === null;
  return (
    <div className="reach-choices">
      <span className="field-label">{t("api_token.reach_label")}</span>
      <span className="secondary">{t("api_token.reach_help")}</span>
      <Select
        id={`${idPrefix}-machines`}
        value={values.machinesMode}
        options={modeOptions(t("api_token.reach_machines_all"), t("api_token.reach_machines_some"))}
        onChange={(chosen) => onChange({ machinesMode: chosen === "some" ? "some" : ("all" satisfies ReachMode) })}
      />
      {values.machinesMode === "some" && (
        <fieldset className="verb-choices">
          {machines.length === 0 && <span className="secondary">{t("api_token.reach_machines_empty")}</span>}
          {machines.map((machine) => (
            <Checkbox
              key={machine.id}
              className="verb-choice"
              checked={values.machines.includes(machine.id)}
              onChange={() => onChange({ machines: toggleVerb(values.machines, machine.id) })}
              label={
                <span className="verb-choice-label">
                  {machine.name}
                  {kinds.has(machine.id) && <span className="secondary"> {t(`machine.kind_${kinds.get(machine.id) ?? "unknown"}`)}</span>}
                </span>
              }
            />
          ))}
          {values.machines.length === 0 && <Note tone="warn">{t("api_token.reach_machines_none")}</Note>}
        </fieldset>
      )}
      {withGuests && (
        <>
          <Select
            id={`${idPrefix}-guests`}
            value={values.guestsMode}
            options={modeOptions(t("api_token.reach_guests_all"), t("api_token.reach_guests_some"))}
            onChange={(chosen) => onChange({ guestsMode: chosen === "some" ? "some" : ("all" satisfies ReachMode) })}
          />
          {values.guestsMode === "some" && (
            <>
              <label className="field-label" htmlFor={`${idPrefix}-guest-numbers`}>
                {t("api_token.reach_guests_label")}
              </label>
              <Input
                id={`${idPrefix}-guest-numbers`}
                type="text"
                inputMode="numeric"
                value={values.guests}
                onChange={(event) => onChange({ guests: event.target.value })}
                autoComplete="off"
                aria-invalid={guestsInvalid}
              />
              <span className="secondary">{t("api_token.reach_guests_help")}</span>
              {guestsInvalid && <Note tone="warn">{t("api_token.reach_guests_invalid")}</Note>}
              {!guestsInvalid && values.guests.trim() === "" && <Note tone="warn">{t("api_token.reach_guests_none")}</Note>}
            </>
          )}
        </>
      )}
      <Select
        id={`${idPrefix}-environments`}
        value={values.environmentsMode}
        options={modeOptions(t("api_token.reach_environments_all"), t("api_token.reach_environments_some"))}
        onChange={(chosen) => onChange(chooseEnvironmentsMode(values, modeOf(chosen), services))}
      />
      {values.environmentsMode === "some" && (
        <fieldset className="verb-choices">
          {environments.length === 0 && <span className="secondary">{t("api_token.reach_environments_empty")}</span>}
          {environments.map((environment) => (
            <Checkbox
              key={environment.id}
              className="verb-choice"
              checked={values.environments.includes(environment.id)}
              onChange={() => onChange(toggleEnvironment(values, environment.id, services))}
              label={<span className="verb-choice-label">{environmentLabel(environment)}</span>}
            />
          ))}
          {values.environments.length === 0 && <Note tone="warn">{t("api_token.reach_environments_none")}</Note>}
        </fieldset>
      )}
      <Select
        id={`${idPrefix}-services`}
        value={values.servicesMode}
        options={modeOptions(t("api_token.reach_services_all"), t("api_token.reach_services_some"))}
        onChange={(chosen) => onChange({ servicesMode: modeOf(chosen) })}
      />
      {values.servicesMode === "some" && (
        <fieldset className="verb-choices">
          {offeredServices.length === 0 && <span className="secondary">{t("api_token.reach_services_empty")}</span>}
          {offeredServices.map((service) => (
            <Checkbox
              key={service.id}
              className="verb-choice"
              checked={values.services.includes(service.id)}
              onChange={() => onChange({ services: toggleVerb(values.services, service.id) })}
              label={<span className="verb-choice-label">{service.name}</span>}
            />
          ))}
          {values.services.length === 0 && <Note tone="warn">{t("api_token.reach_services_none")}</Note>}
        </fieldset>
      )}
    </div>
  );
}

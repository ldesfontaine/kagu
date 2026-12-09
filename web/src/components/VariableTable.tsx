import type { ServiceVariable } from "../api/directory";
import { useT } from "../i18n/context";
import { eraseLineOf, type UnitSettings } from "../lib/variables";
import { Button } from "./Button";
import { ConfirmInline } from "./ConfirmInline";
import { Input } from "./Field";
import { Table } from "./Table";

// Ce que l'onglet Variables fait d'une variable. Sans ces gestes (la vitrine),
// les boutons se montrent sans agir.
export interface VariableActions {
  edit: (unitName: string, name: string, value: string) => void;
  add: () => void;
  declare: (name: string) => void;
  undeclare: (name: string) => void;
  // « Poser… » sur un secret saisi : la valeur part avec un déploiement.
  put: (name: string) => void;
  // null tant que le serveur n'a pas dit si le service est déployé : le
  // bouton reste grisé.
  save: (() => void) | null;
  busy: boolean;
}

// Le .env du service, en une table à deux groupes (D3 §3, 06 §4.6). Réglages :
// par unité, les paires de env, valeur visible et modifiable. Secrets : le
// nom et l'état que le serveur rend, jamais la valeur ni sa longueur. Un nom
// vu sur la machine et non déclaré va sous Secrets : on ne sait pas s'il l'est.
// changes : les changements du brouillon des réglages, qui attendent le
// prochain déploiement. erasing : le nom retiré de la déclaration, dont la
// ligne reste dans le .env.
export function VariableTable({
  units,
  variables,
  changes = 0,
  erasing = null,
  actions,
}: {
  units: readonly UnitSettings[];
  variables: readonly ServiceVariable[];
  changes?: number;
  erasing?: string | null;
  actions?: VariableActions;
}) {
  const t = useT();
  const busy = actions?.busy ?? false;
  return (
    <div className="stack">
      <p className="secondary">{t("variables.intro")}</p>
      <div>
        <Button
          icon="plus"
          onClick={actions?.add}
          disabled={actions === undefined || busy}
        >
          {t("variables.add")}
        </Button>
      </div>
      {changes > 0 && (
        <div className="stack">
          <p>{t("variables.pending", changes)}</p>
          <div>
            <Button
              variant="primary"
              onClick={actions?.save ?? undefined}
              disabled={actions === undefined || actions.save === null || busy}
            >
              {t("variables.save_deploy")}
            </Button>
          </div>
        </div>
      )}
      <Table fit>
        <tbody>
          <tr className="row-section">
            <td colSpan={3}>{t("variables.settings")}</td>
          </tr>
          {units.map((unit) => (
            <UnitSettingsRows
              key={unit.name}
              unit={unit}
              named={units.length > 1}
              actions={actions}
            />
          ))}
          <tr className="row-section">
            <td colSpan={3}>{t("variables.secrets")}</td>
          </tr>
          {variables.map((variable) => (
            <SecretRow
              key={variable.name}
              variable={variable}
              actions={actions}
            />
          ))}
        </tbody>
      </Table>
      {erasing !== null && (
        <p className="secondary">
          {t("variables.erase_by_hand", erasing)}{" "}
          <code>{eraseLineOf(erasing)}</code>
        </p>
      )}
    </div>
  );
}

function UnitSettingsRows({
  unit,
  named,
  actions,
}: {
  unit: UnitSettings;
  named: boolean;
  actions: VariableActions | undefined;
}) {
  return (
    <>
      {named && (
        <tr>
          <td colSpan={3} className="mono muted">
            {unit.name}
          </td>
        </tr>
      )}
      {Object.entries(unit.env).map(([name, value]) => (
        <tr key={name}>
          <td className="mono">{name}</td>
          <td colSpan={2}>
            <Input
              mono
              type="text"
              value={value}
              readOnly={actions === undefined}
              onChange={(event) =>
                actions?.edit(unit.name, name, event.target.value)
              }
              aria-label={name}
              autoComplete="off"
              spellCheck={false}
            />
          </td>
        </tr>
      ))}
    </>
  );
}

// Le nom, ce que le serveur dit de lui, d'où il vient, s'il est obligatoire.
// Aucune valeur : ni elle, ni un masque qui en dirait la longueur.
function SecretRow({
  variable,
  actions,
}: {
  variable: ServiceVariable;
  actions: VariableActions | undefined;
}) {
  const t = useT();
  const busy = actions?.busy ?? false;
  const undeclared = variable.state === "undeclared";
  return (
    <tr>
      <td className="mono">{variable.name}</td>
      <td>
        <span>{t(`variables.${variable.state}`)}</span>
        {!undeclared && (
          <span className="muted">
            {" · "}
            {t(`variables.birth_${variable.birth}`)}
            {variable.required && ` · ${t("variables.required")}`}
          </span>
        )}
      </td>
      <td>
        {undeclared ? (
          <Button
            small
            onClick={() => actions?.declare(variable.name)}
            disabled={actions === undefined || busy}
          >
            {t("variables.declare")}
          </Button>
        ) : (
          <>
            {variable.birth === "typed" && (
              <Button
                small
                variant="secondary"
                onClick={() => actions?.put(variable.name)}
                disabled={actions === undefined || busy}
              >
                {t("variables.put")}
              </Button>
            )}{" "}
            <ConfirmInline
              small
              question={t("variables.undeclare_confirm", variable.name)}
              onConfirm={() => actions?.undeclare(variable.name)}
              disabled={actions === undefined || busy}
            >
              {t("variables.undeclare")}
            </ConfirmInline>
          </>
        )}
      </td>
    </tr>
  );
}

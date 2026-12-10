import type { ServiceVariable } from "../api/directory";
import { useT } from "../i18n/context";
import type { PasteLine, SecretBirth } from "../lib/dotenv";
import { eraseLineOf, pasteClashes, type UnitSettings } from "../lib/variables";
import { Button } from "./Button";
import { Choice } from "./Choice";
import { ConfirmInline } from "./ConfirmInline";
import { MoreMenu } from "./MoreMenu";
import { Input } from "./Field";
import { Table } from "./Table";

// Ce que « Ajouter… » propose d'ajouter à la main.
export type NewVariableKind = "setting" | "secret";

// Ce que l'onglet Variables fait d'une variable. Sans ces gestes (la vitrine),
// les boutons se montrent sans agir.
export interface VariableActions {
  edit: (unitName: string, name: string, value: string) => void;
  add: (kind: NewVariableKind) => void;
  paste: () => void;
  declare: (name: string) => void;
  undeclare: (name: string) => void;
  // « Poser… » sur un secret saisi : la valeur part avec un déploiement.
  put: (name: string) => void;
  // null tant que le serveur n'a pas dit si le service est déployé : le
  // bouton reste grisé.
  save: (() => void) | null;
  busy: boolean;
}

// L'aperçu d'un .env collé : ses lignes lues, le groupe et la naissance
// choisis, et les deux gestes qui les changent.
export interface VariablePreview {
  lines: readonly PasteLine[];
  onMove: (name: string) => void;
  onBirth: (name: string, birth: SecretBirth) => void;
}

// Le .env du service, en une table à deux groupes (D3 §3, 06 §4.6). Réglages :
// par unité, les paires de env, valeur visible et modifiable. Secrets : le
// nom et l'état que le serveur rend, jamais la valeur ni sa longueur. Un nom
// vu sur la machine et non déclaré va sous Secrets : on ne sait pas s'il l'est.
// changes : les changements du brouillon des réglages, qui attendent le
// prochain déploiement. erasing : le nom retiré de la déclaration, dont la
// ligne reste dans le .env. preview : la même table montre un .env collé, rien
// que ses lignes, avant « Appliquer » (units et variables ne servent qu'à
// signaler un nom déjà dans l'autre groupe).
export function VariableTable({
  units,
  variables,
  changes = 0,
  erasing = null,
  actions,
  preview,
}: {
  units: readonly UnitSettings[];
  variables: readonly ServiceVariable[];
  changes?: number;
  erasing?: string | null;
  actions?: VariableActions;
  preview?: VariablePreview;
}) {
  const t = useT();
  if (preview !== undefined) {
    return <PastePreview preview={preview} units={units} variables={variables} />;
  }
  const busy = actions?.busy ?? false;
  return (
    <div className="stack">
      <p className="secondary">{t("variables.intro")}</p>
      <div>
        <MoreMenu
          text={t("variables.add")}
          actions={[
            { label: t("variables.kind_setting"), disabled: actions === undefined || busy, onSelect: () => actions?.add("setting") },
            { label: t("variables.kind_secret"), disabled: actions === undefined || busy, onSelect: () => actions?.add("secret") },
            { label: t("variables.paste"), disabled: actions === undefined || busy, onSelect: () => actions?.paste() },
          ]}
        />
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

// Les lignes d'un .env collé, sous Réglages et sous Secrets. Une ligne au nom
// refusé se montre sans sa valeur et sans geste : elle n'est appliquée nulle
// part. Un secret ne montre jamais sa valeur collée, seulement qu'elle est
// gardée dans la page.
function PastePreview({ preview, units, variables }: { preview: VariablePreview; units: readonly UnitSettings[]; variables: readonly ServiceVariable[] }) {
  const t = useT();
  const clashing = pasteClashes(preview.lines, units, variables);
  const settings = preview.lines.filter((line) => line.group === "setting");
  const secrets = preview.lines.filter((line) => line.group === "secret");
  return (
    <Table fit>
      <tbody>
        <tr className="row-section">
          <td colSpan={3}>{t("variables.settings")}</td>
        </tr>
        {settings.map((line) => (
          <PasteRow key={line.name} line={line} clash={clashing.has(line.name)} preview={preview} />
        ))}
        <tr className="row-section">
          <td colSpan={3}>{t("variables.secrets")}</td>
        </tr>
        {secrets.map((line) => (
          <PasteRow key={line.name} line={line} clash={clashing.has(line.name)} preview={preview} />
        ))}
      </tbody>
    </Table>
  );
}

function PasteRow({ line, clash, preview }: { line: PasteLine; clash: boolean; preview: VariablePreview }) {
  const t = useT();
  const isSecret = line.group === "secret";
  return (
    <tr>
      <td className="mono">{line.name}</td>
      <td>
        {!line.nameAllowed ? (
          <span className="muted">{t("variables.paste_name_refused")}</span>
        ) : (
          <>
            {!isSecret && <span className="mono">{line.value}</span>}
            {line.help !== "" && <span className="muted">{isSecret ? line.help : ` · ${line.help}`}</span>}
            {isSecret && (
              <div>
                <Choice
                  label={line.name}
                  name={`birth-${line.name}`}
                  choices={["typed", "generated"] as const}
                  value={line.birth}
                  text={(choice) => t(`variables.birth_${choice}`)}
                  onChange={(choice) => preview.onBirth(line.name, choice)}
                />
                {line.birth === "typed" && line.value !== "" && <span className="muted"> {t("variables.paste_value_kept")}</span>}
              </div>
            )}
            {clash && <p className="secondary">{t("variables.paste_clash")}</p>}
          </>
        )}
      </td>
      <td>
        {line.nameAllowed && (
          <Button small onClick={() => preview.onMove(line.name)}>
            {t(isSecret ? "variables.paste_to_settings" : "variables.paste_to_secrets")}
          </Button>
        )}
      </td>
    </tr>
  );
}

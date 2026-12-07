import type { ModelAdds } from "../../api/catalog";
import { useI18n, type Translate } from "../../i18n/context";
import { formatBytes } from "../../lib/units";
import { levelTone } from "../../lib/catalog";
import { KeyValue, Note } from "../../components/Card";
import { Pill } from "../../components/Pill";

// Ce que le modèle ajoute (06 §4.8, AddsList) : ce que le plan d'apply écrirait pour un
// modèle, et ce que la machine choisie en dit. Le serveur juge le niveau de la
// mémoire, le blocage du disque, le port et la sauvegarde ; ici on les lit.
// Sans machine, ni mémoire, ni disque, ni adresse.
export function AddsList({ adds }: { adds: ModelAdds }) {
  const { t, language } = useI18n();
  const bytes = (count: number) => formatBytes(t, language, count);
  const { memory, disk, address } = adds;
  return (
    <>
      {adds.refusal !== "" && <Note tone="danger">{t(adds.refusal)}</Note>}
      <KeyValue
        label={t("catalog.adds_units")}
        value={
          <span className="stack gap-8">
            {adds.units.map((unit) => (
              <span key={unit.name} className="mono">
                {unit.name} · {unit.image} {unit.version}
              </span>
            ))}
          </span>
        }
      />
      {memory !== undefined && (
        <KeyValue
          label={t("catalog.adds_memory")}
          value={
            <span className="cluster">
              <span>
                {memory.level === "none"
                  ? t("catalog.memory_none_text")
                  : memory.lowest_free === null
                    ? t("catalog.memory_unknown_text", bytes(memory.needed))
                    : t("catalog.memory_text", bytes(memory.needed), bytes(memory.lowest_free))}
              </span>
              {memory.level !== "none" && <Pill tone={levelTone(memory.level)}>{t(`catalog.level_${memory.level}`)}</Pill>}
            </span>
          }
        />
      )}
      {disk !== undefined && (
        <KeyValue
          label={t("catalog.adds_disk")}
          value={
            <span className="stack gap-8">
              <span className="cluster">
                <span>{diskText(disk, bytes, t)}</span>
                {disk.blocked && <Pill tone="danger">{t("catalog.disk_blocked")}</Pill>}
              </span>
              {disk.blocked && <Note tone="danger">{t(`action.reason_${disk.reason}`)}</Note>}
            </span>
          }
        />
      )}
      <KeyValue label={t("catalog.adds_folders")} value={adds.folders.length === 0 ? t("catalog.adds_no_folder") : <span className="mono">{adds.folders.join(", ")}</span>} />
      <KeyValue
        label={t("catalog.adds_ports")}
        value={adds.ports.length === 0 ? t("catalog.adds_no_port") : <span className="mono">{adds.ports.map((port) => t("catalog.adds_port_line", port.published, port.target)).join(", ")}</span>}
      />
      <KeyValue label={t("catalog.adds_variables")} value={<VariablesText variables={adds.variables} t={t} />} />
      {address !== undefined && (
        <KeyValue
          label={t("catalog.adds_address")}
          value={address.kind === "url" ? <span className="mono">{address.url}</span> : address.kind === "port" ? t("catalog.address_port", address.port) : t("catalog.address_none")}
        />
      )}
      <KeyValue label={t("catalog.adds_backup")} value={t(`catalog.backup_${adds.backup.state}`)} />
    </>
  );
}

function diskText(disk: NonNullable<ModelAdds["disk"]>, bytes: (count: number) => string, t: Translate): string {
  if (disk.free === null) {
    return t("catalog.disk_unknown_text", bytes(disk.needed));
  }
  return disk.needed === 0 ? t("catalog.disk_free_text", bytes(disk.free)) : t("catalog.disk_text", bytes(disk.needed), bytes(disk.free));
}

function VariablesText({ variables, t }: { variables: ModelAdds["variables"]; t: Translate }) {
  if (variables.drawn.length === 0 && variables.asked.length === 0) {
    return <>{t("catalog.adds_no_variable")}</>;
  }
  return (
    <span className="stack gap-8">
      {variables.drawn.length > 0 && <span className="mono">{t("catalog.adds_variables_drawn", variables.drawn.join(", "))}</span>}
      {variables.asked.length > 0 && <span className="mono">{t("catalog.adds_variables_asked", variables.asked.join(", "))}</span>}
    </span>
  );
}

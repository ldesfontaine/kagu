import type { Machine } from "../../api/machines";
import type { Current } from "../../api/resources";
import { ActionButton } from "../../components/ActionButton";
import { Glyph } from "../../components/Glyph";
import { MachineKind } from "../../components/MachineKind";
import { MachineStatePill } from "../../components/Pill";
import { MachineMeters } from "../../components/Resources";
import { SectionHead } from "../../components/SectionHead";
import { Tile, TileGrid } from "../../components/Tile";
import { useT } from "../../i18n/context";
import { counted } from "../../lib/counted";
import { glyphShape } from "../../lib/machineKind";
import { machineSeen, machineTone } from "../../lib/machines";
import { tileGroups, type TreeRow } from "../../lib/machineTree";

// La mémoire et le disque : deux mesures au plus sur une tuile (G-3).
const tileMeters = ["memory", "disk"] as const;

// La liste des machines en tuiles : le premier niveau, puis les machines de
// chaque hôte sous son nom (G-12). La grille se termine par « Ajouter une
// machine » ; elle ne dit ni projet ni environnement (R-OBJ-10).
export function MachineTiles({
  rows,
  resources,
  services,
  now,
  canJoin,
}: {
  rows: TreeRow[];
  resources: ReadonlyMap<string, Current>;
  services: ReadonlyMap<string, number>;
  now: number;
  canJoin: boolean;
}) {
  const t = useT();
  const { top, hosted } = tileGroups(rows);
  const tile = (machine: Machine) => <MachineTile key={machine.id} machine={machine} current={resources.get(machine.id)} services={services.get(machine.id) ?? 0} now={now} />;
  return (
    <>
      <TileGrid
        add={{
          action: (
            <ActionButton route="POST /api/machines/tokens" icon="plus" to="/machines/nouvelle" disabled={!canJoin}>
              {t("machine.add")}
            </ActionButton>
          ),
          text: t("machines.add_tile_text"),
        }}
      >
        {top.map(tile)}
      </TileGrid>
      {hosted.map((group) => (
        <section key={group.key} aria-labelledby={`hosted-${group.key}`}>
          <SectionHead id={`hosted-${group.key}`} title={group.host} text={counted(t, "network.map_hosts", group.machines.length)} />
          <TileGrid>{group.machines.map(tile)}</TileGrid>
        </section>
      ))}
    </>
  );
}

// Une machine : son dessin, son type et son état en tête ; son nom et son
// système ; la mémoire et le disque ; ses services et quand elle a parlé.
// Celle qui ne répond pas demande l'opérateur : sa tuile prend deux colonnes.
export function MachineTile({ machine, current, services, now }: { machine: Machine; current: Current | undefined; services: number; now: number }) {
  const t = useT();
  const tone = machineTone(machine);
  return (
    <Tile
      to={`/machines/${machine.id}`}
      head={{ drawing: <Glyph shape={glyphShape(machine)} tone={tone} />, type: <MachineKind machine={machine} withFix={false} /> }}
      name={machine.name}
      line={machine.os}
      state={<MachineStatePill machine={machine} small />}
      attention={tone === "danger"}
      foot={
        <>
          <span>{services === 0 ? t("machines.tile_no_service") : counted(t, "machines.tile_services", services)}</span>
          <span>{machineSeen(t, machine, now)}</span>
        </>
      }
    >
      <MachineMeters current={current} only={tileMeters} />
    </Tile>
  );
}

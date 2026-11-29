import type { ReactNode } from "react";
import { useNavigate, useParams } from "react-router";

import type { Machine } from "../api/machines";
import { useNow } from "../hooks/useNow";
import { useT } from "../i18n/context";
import { showsInMachineHead } from "../lib/lifecycle";
import { glyphShape } from "../lib/machineKind";
import { kaguMachineID, machineSeen, machineTone } from "../lib/machines";
import { machineTabsOf, type ModuleID } from "../lib/modules";
import { Glyph } from "./Glyph";
import { MachineSelect } from "./MachineSelect";
import { ObjectHead } from "./ObjectHead";
import { MachineStatePill } from "./Pill";
import { SupportLine } from "./SupportBlock";
import { TabNav } from "./TabNav";
import "./MachineHead.scss";

// L'en-tête d'une machine, l'en-tête d'objet : son dessin, son nom, sa puce et
// « vu il y a » qui avance tout seul ; dessous, « VPS · Debian 12 · porte
// Kagu ». En tête des actions, le sélecteur de machine. Puis, sur une ligne, la fin de support du système quand elle est
// activée (le détail est sous l'historique). L'adresse, l'architecture et
// l'agent sont dans l'identité, à droite.
export function MachineHead({ machine, all, actions }: { machine: Machine; all: Machine[]; actions?: ReactNode }) {
  const t = useT();
  const now = useNow();
  const navigate = useNavigate();
  const { tab = "" } = useParams();
  // Changer de machine garde l'onglet : on compare deux machines sur la
  // même vue.
  const pathOf = (id: string) => (tab === "" ? `/machines/${id}` : `/machines/${id}/${tab}`);
  const facts = [t(`machine.kind_${machine.kind}`), machine.os];
  if (machine.id === kaguMachineID) {
    facts.push(t("machine.carries_server"));
  }
  return (
    <>
      <ObjectHead
        drawing={<Glyph shape={glyphShape(machine)} tone={machineTone(machine)} />}
        title={machine.name}
        state={
          <span className="machine-state">
            <MachineStatePill machine={machine} />
            <span className="meta">
              <span>{machineSeen(t, machine, now)}</span>
            </span>
          </span>
        }
        line={facts.filter((fact) => fact !== "").join(" · ")}
        actions={
          <>
            <MachineSelect icon="server" aria-label={t("machine.select")} machines={all} value={machine.id} onChange={(id) => void navigate(pathOf(id))} />
            {actions}
          </>
        }
      />
      {machine.lifecycle !== undefined && showsInMachineHead(machine.lifecycle) && <SupportLine lifecycle={machine.lifecycle} subject="system" />}
    </>
  );
}

export function Tabs({ machineID, modules }: { machineID: string; modules: readonly ModuleID[] }) {
  const tabs = machineTabsOf(modules).map((tab) => ({ to: tab.slug === "" ? `/machines/${machineID}` : `/machines/${machineID}/${tab.slug}`, key: tab.label }));
  return <TabNav tabs={tabs} />;
}

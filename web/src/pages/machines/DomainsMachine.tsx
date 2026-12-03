import { useState } from "react";
import { useNavigate } from "react-router";

import { checkMachineBaseDomain, setMachineBaseDomain, setMachinePublicName, type BaseDomainVerdict, type Machine } from "../../api/machines";
import { CheckResult } from "../../components/CertificateCheck";
import { Field, Input } from "../../components/Field";
import { ModalForm } from "../../components/ModalForm";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";
import { todoArguments } from "../../lib/addresses";
import { RoutedMachine } from "./RoutedMachine";

// « Donner un domaine de base » et « Donner un nom public » : la fenêtre de la
// fiche d'une machine, à l'adresse /machines/:id/domaine. Un geste : le
// domaine se pose, puis le serveur vérifie son enregistrement générique par un
// nom tiré au hasard (R-ADR-2) et dit ce qu'il reste à faire. Un domaine qui ne
// répond pas encore reste posé : derrière une box, c'est normal (R-D5-7).
// Vider un champ retire la valeur.
export function DomainsMachine() {
  return <RoutedMachine>{(machine) => <DomainsDialog machine={machine} />}</RoutedMachine>;
}

function DomainsDialog({ machine }: { machine: Machine }) {
  const t = useT();
  const navigate = useNavigate();
  const action = useAction();
  const [baseDomain, setBaseDomain] = useState(machine.base_domain);
  const [publicName, setPublicName] = useState(machine.public_name);
  const [verdict, setVerdict] = useState<BaseDomainVerdict | null>(null);
  const close = () => void navigate(`/machines/${machine.id}`, { replace: true });
  const modified = baseDomain !== machine.base_domain || publicName !== machine.public_name;

  // Le nom public d'abord : la phrase de la vérification le propose.
  const save = () => {
    action.run(
      async () => {
        if (publicName !== machine.public_name) {
          await setMachinePublicName(machine.id, publicName);
        }
        if (baseDomain !== machine.base_domain) {
          await setMachineBaseDomain(machine.id, baseDomain);
        }
        return baseDomain === "" ? null : checkMachineBaseDomain(machine.id);
      },
      { topic: "machines", onDone: (checked) => (checked === null ? close() : setVerdict(checked)) },
    );
  };

  return (
    <ModalForm
      title={t("machine.domains_title", machine.name)}
      onClose={close}
      dirty={modified}
      onSubmit={save}
      submitLabel={t("machine.domains_save")}
      submitIcon="check"
      busy={action.busy}
      canSubmit={modified || baseDomain !== ""}
      error={action.error}
    >
      <Field label={t("machine.base_domain")} htmlFor="machine-base-domain" help={t("machine.base_domain_hint")}>
        <Input id="machine-base-domain" mono value={baseDomain} placeholder="apps.example.org" onChange={(event) => setBaseDomain(event.target.value)} />
      </Field>
      <Field label={t("machine.public_name")} htmlFor="machine-public-name" help={t("machine.public_name_hint")}>
        <Input id="machine-public-name" mono value={publicName} placeholder="vps-1.example.org" onChange={(event) => setPublicName(event.target.value)} />
      </Field>
      {verdict !== null && <VerdictResult verdict={verdict} />}
    </ModalForm>
  );
}

// Ce que le serveur a relevé : le générique vers la machine, ou la phrase de ce
// qu'il reste à faire, au ton de la ligne « Nom » d'une adresse.
function VerdictResult({ verdict }: { verdict: BaseDomainVerdict }) {
  const t = useT();
  if (verdict.valid) {
    return <CheckResult tone="ok">{t("machine.base_domain_valid", verdict.name)}</CheckResult>;
  }
  if (verdict.todo === null) {
    return <CheckResult tone="idle">{t("address.line_idle")}</CheckResult>;
  }
  return <CheckResult tone={verdict.tone}>{t(verdict.todo.key, ...todoArguments(verdict.todo))}</CheckResult>;
}

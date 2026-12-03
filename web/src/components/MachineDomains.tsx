import type { Machine } from "../api/machines";
import { useT } from "../i18n/context";
import { Button } from "./Button";
import { Card, CardBody, CardHeader, KeyValue } from "./Card";

// Le domaine de base et le nom public d'une machine, dans la colonne de faits
// de sa fiche (06 §4.12, D5 R-D5-6, R-D5-22) : la valeur, ou le geste qui la
// donne. Les deux se règlent dans la fenêtre /machines/:id/domaine.
export function MachineDomains({ machine }: { machine: Pick<Machine, "id" | "base_domain" | "public_name"> }) {
  const t = useT();
  const window = `/machines/${machine.id}/domaine`;
  const isSet = machine.base_domain !== "" || machine.public_name !== "";
  return (
    <Card>
      <CardHeader
        title={t("machine.base_domain")}
        aside={
          isSet && (
            <Button small variant="ghost" icon="settings" to={window}>
              {t("machine.identity_correct")}
            </Button>
          )
        }
      />
      <CardBody gap={10}>
        <KeyValue label={t("machine.base_domain")} value={machine.base_domain === "" ? <GiveLink to={window} label={t("machine.base_domain_set")} /> : machine.base_domain} mono={machine.base_domain !== ""} />
        <KeyValue label={t("machine.public_name")} value={machine.public_name === "" ? <GiveLink to={window} label={t("machine.public_name_set")} /> : machine.public_name} mono={machine.public_name !== ""} />
      </CardBody>
    </Card>
  );
}

function GiveLink({ to, label }: { to: string; label: string }) {
  return (
    <Button small variant="link" icon="plus" to={to}>
      {label}
    </Button>
  );
}

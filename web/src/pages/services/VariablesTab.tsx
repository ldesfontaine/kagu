import type { ServiceVariable } from "../../api/directory";
import { Card, CardBody, CardHeader, KeyValue } from "../../components/Card";
import { useT } from "../../i18n/context";

// L'onglet « Variables » d'un service, en lecture (D3, T06-24) : chaque nom
// et son état, tel que le serveur le dit d'après le dernier rapport de
// l'agent. Jamais une valeur : le serveur n'en a pas.
export function VariablesTab({ variables }: { variables: readonly ServiceVariable[] }) {
  const t = useT();
  return (
    <Card>
      <CardHeader title={t("variables.tab")} />
      <CardBody>
        {variables.map((variable) => (
          <KeyValue key={variable.name} label={variable.name} value={t(`variables.${variable.state}`)} />
        ))}
      </CardBody>
    </Card>
  );
}

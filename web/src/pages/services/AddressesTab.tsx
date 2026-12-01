import { checkAddresses, type Address } from "../../api/directory";
import { AddressVerdict } from "../../components/AddressVerdict";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, EmptyLine } from "../../components/Card";
import { Failure } from "../../components/Failure";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";

// L'onglet « Adresses » d'un service, en lecture : chaque adresse avec son
// verdict (AddressVerdict). « Vérifier » refait le verdict sur le serveur ; rien
// n'est écrit sur une machine.
export function AddressesTab({ serviceID, addresses }: { serviceID: string; addresses: Address[] }) {
  const t = useT();
  const action = useAction();
  return (
    <Card>
      <div id="adresses" />
      <CardHeader
        title={t("address.tab")}
        aside={
          addresses.length > 0 && (
            <Button small onClick={() => action.run(() => checkAddresses(serviceID), { topic: "directory" })} disabled={action.busy}>
              {action.busy ? t("address.checking") : t("address.check")}
            </Button>
          )
        }
      />
      <CardBody gap={16}>
        <Failure error={action.error} />
        {addresses.length === 0 && <EmptyLine text={t("address.empty")} />}
        {addresses.map((address) => (
          <AddressVerdict key={address.id} address={address} />
        ))}
      </CardBody>
    </Card>
  );
}

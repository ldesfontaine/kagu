import { useState } from "react";

import { addAddress, checkAddresses, removeAddress, type Address } from "../../api/directory";
import { AddressVerdict } from "../../components/AddressVerdict";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, EmptyLine } from "../../components/Card";
import { ConfirmInline } from "../../components/ConfirmInline";
import { Failure } from "../../components/Failure";
import { Field, Input } from "../../components/Field";
import { FormActions, FormBody } from "../../components/FormBody";
import { ProposedAddress } from "../../components/ProposedAddress";
import { RouteToPaste } from "../../components/RouteToPaste";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";

// L'onglet « Adresses » d'un service : chaque adresse avec son verdict
// (AddressVerdict), de quoi en ajouter et en retirer. « Vérifier » refait le
// verdict sur le serveur ; ajouter et retirer n'écrivent que dans la base,
// aucune route n'est écrite sur une machine : une adresse vérifiée seulement
// montre la route à coller dans le proxy en place (RouteToPaste). Le serveur juge le nom : celui de
// l'interface et celui d'un autre service sont refusés (l'erreur se lit sous
// le formulaire).
export function AddressesTab({ serviceID, machineID, proposedAddress, addresses }: { serviceID: string; machineID: string; proposedAddress: string; addresses: Address[] }) {
  const t = useT();
  const action = useAction();
  return (
    <Card>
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
          <div key={address.id} className="stack">
            <AddressVerdict address={address} />
            {address.route !== null && <RouteToPaste route={address.route} />}
            <RemoveAddress serviceID={serviceID} address={address} />
          </div>
        ))}
      </CardBody>
      <AddAddress serviceID={serviceID} machineID={machineID} proposedAddress={proposedAddress} />
    </Card>
  );
}

function RemoveAddress({ serviceID, address }: { serviceID: string; address: Address }) {
  const t = useT();
  const action = useAction();
  const shown = `${address.host}${address.path === "/" ? "" : address.path}`;
  return (
    <span className="stack">
      <ConfirmInline small icon="x" question={t("address.remove_confirm", shown)} onConfirm={() => action.run(() => removeAddress(serviceID, address.id), { topic: "directory" })} disabled={action.busy}>
        {t("address.remove")}
      </ConfirmInline>
      <Failure error={action.error} />
    </span>
  );
}

// Sans domaine de base sur la machine du service, le geste qui le pose ; avec,
// l'adresse que le serveur propose (il la compose, l'écran la montre).
function AddAddress({ serviceID, machineID, proposedAddress }: { serviceID: string; machineID: string; proposedAddress: string }) {
  const t = useT();
  const action = useAction();
  const [host, setHost] = useState("");
  const [path, setPath] = useState("");
  const submit = () =>
    action.run(() => addAddress(serviceID, { host: host.trim(), path: path.trim() }), {
      topic: "directory",
      onDone: () => {
        setHost("");
        setPath("");
      },
    });
  return (
    <FormBody onSubmit={submit} error={action.error} actions={<FormActions submitLabel={t("address.add")} submitIcon="plus" busy={action.busy} canSubmit={host.trim() !== ""} />}>
      <ProposedAddress host={proposedAddress} machineID={machineID} />
      <Field label={t("address.host_label")} htmlFor="address-host" help={t("address.host_help")}>
        <Input id="address-host" type="text" value={host} onChange={(event) => setHost(event.target.value)} maxLength={253} autoComplete="off" required />
      </Field>
      <Field label={t("address.path_label")} htmlFor="address-path" help={t("address.path_help")}>
        <Input id="address-path" type="text" value={path} onChange={(event) => setPath(event.target.value)} maxLength={200} placeholder="/" autoComplete="off" />
      </Field>
    </FormBody>
  );
}

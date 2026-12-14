import { useState } from "react";

import { addAddress, checkAddresses, protectAddress, removeAddress, setAddressNoIndex, type Address, type ProtectionOffer } from "../../api/directory";
import { AddressVerdict } from "../../components/AddressVerdict";
import { Button } from "../../components/Button";
import { Card, CardBody, CardHeader, EmptyLine } from "../../components/Card";
import { ConfirmInline } from "../../components/ConfirmInline";
import { Failure } from "../../components/Failure";
import { Checkbox, Field, Input } from "../../components/Field";
import { FormActions, FormBody } from "../../components/FormBody";
import { Pill } from "../../components/Pill";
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
// le formulaire). Sous chaque adresse, ce qu'elle demande devant le service
// (AddressGuards) : ce que la fiche offre vient du serveur (protection).
export function AddressesTab({
  serviceID,
  machineID,
  proposedAddress,
  addresses,
  protection,
}: {
  serviceID: string;
  machineID: string;
  proposedAddress: string;
  addresses: Address[];
  protection: ProtectionOffer;
}) {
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
            <AddressGuards serviceID={serviceID} address={address} offer={protection} />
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

// Ce qu'une adresse demande devant son service (R-D5-20, R-D5-21) : « Ne pas
// indexer », changée d'un clic ; le SSO quand la machine en a un, le mot de
// passe sinon (une protection déjà posée se montre toujours, pour se
// retirer). La base change tout de suite, la route au prochain déploiement ;
// un mot de passe part, lui, avec un redéploiement.
function AddressGuards({ serviceID, address, offer }: { serviceID: string; address: Address; offer: ProtectionOffer }) {
  const t = useT();
  const action = useAction();
  const onDeploy = t("address.changes_on_deploy");
  return (
    <span className="stack">
      {address.noindex && (
        <Pill tone="neutral" dot={false} small>
          {t("address.noindex_chip")}
        </Pill>
      )}
      {address.protection_pending && (
        <Pill tone="warn" dot={false} small>
          {t("address.protection_pending_chip")}
        </Pill>
      )}
      <Field label={t("address.noindex_label")} help={`${t("address.noindex_help")} ${onDeploy}`}>
        <Checkbox
          readLabel={t("address.noindex_label")}
          checked={address.noindex}
          disabled={action.busy}
          onChange={(noindex) => action.run(() => setAddressNoIndex(serviceID, address.id, noindex), { topic: "directory" })}
        />
      </Field>
      {(offer.sso || address.sso) && (
        <Field label={t("address.sso_label")} help={`${t("address.sso_help")} ${onDeploy}`}>
          <Checkbox
            readLabel={t("address.sso_label")}
            checked={address.sso}
            disabled={action.busy}
            onChange={(sso) => action.run(() => protectAddress(serviceID, address.id, { sso, basic_user: "", password: "" }), { topic: "directory" })}
          />
        </Field>
      )}
      <Failure error={action.error} />
      {(offer.password || address.basic_user !== "") && <PasswordGuard serviceID={serviceID} address={address} />}
    </span>
  );
}

// Le mot de passe d'une adresse : posé, on le retire ; sinon, l'identifiant
// et, pour une adresse que le serveur route, le mot de passe, qui part vers
// la machine et n'est gardé nulle part. Une adresse d'un proxy déjà en place
// n'envoie rien : la route à coller dit comment créer le fichier.
function PasswordGuard({ serviceID, address }: { serviceID: string; address: Address }) {
  const t = useT();
  const action = useAction();
  const [open, setOpen] = useState(false);
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const routed = address.kind === "routed";
  if (address.basic_user !== "") {
    return (
      <span className="stack">
        <span>{t("address.password_set", address.basic_user)}</span>
        <ConfirmInline small icon="x" question={t("address.password_remove_confirm")} onConfirm={() => action.run(() => protectAddress(serviceID, address.id, { sso: false, basic_user: "", password: "" }), { topic: "directory" })} disabled={action.busy}>
          {t("address.password_remove")}
        </ConfirmInline>
        <Failure error={action.error} />
      </span>
    );
  }
  const submit = () =>
    action.run(() => protectAddress(serviceID, address.id, { sso: false, basic_user: user.trim(), password: routed ? password : "" }), {
      topic: "directory",
      onDone: () => {
        setPassword("");
        setOpen(false);
      },
    });
  return (
    <span className="stack">
      <Field label={t("address.password_label")} help={t("address.password_help")}>
        <Checkbox readLabel={t("address.password_label")} checked={open} onChange={setOpen} />
      </Field>
      {open && (
        <FormBody onSubmit={submit} error={action.error} actions={<FormActions submitLabel={t("address.password_save")} submitIcon="lock" busy={action.busy} canSubmit={user.trim() !== "" && (!routed || password !== "")} />}>
          <Field label={t("address.basic_user_label")} tip={t("address.basic_user_tip")} htmlFor={`basic-user-${address.id}`}>
            <Input id={`basic-user-${address.id}`} type="text" value={user} onChange={(event) => setUser(event.target.value)} maxLength={63} autoComplete="off" required />
          </Field>
          {routed && (
            <Field label={t("address.password_field")} htmlFor={`basic-password-${address.id}`} help={t("address.password_field_help")}>
              <Input id={`basic-password-${address.id}`} type="password" value={password} onChange={(event) => setPassword(event.target.value)} autoComplete="new-password" required />
            </Field>
          )}
        </FormBody>
      )}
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

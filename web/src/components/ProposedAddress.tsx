import { useT } from "../i18n/context";
import { Button } from "./Button";

// L'adresse qu'un service recevra (06 §4.9) ; sans domaine de base, le geste
// qui le pose sur la machine du service. host est ce que le serveur rend, vide
// sans domaine de base ; null tant qu'il se lit : rien.
export function ProposedAddress({ host, machineID }: { host: string | null; machineID: string }) {
  const t = useT();
  if (host === null) {
    return null;
  }
  if (host === "") {
    return (
      <Button small variant="link" icon="plus" to={`/machines/${machineID}/domaine`}>
        {t("machine.base_domain_set")}
      </Button>
    );
  }
  return <p className="secondary mono">{t("address.proposed", host)}</p>;
}

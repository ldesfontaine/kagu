import { settlePublicURL, type PublicURLSettlement } from "../../api/directory";
import { ConfirmInline } from "../../components/ConfirmInline";
import { Failure } from "../../components/Failure";
import { Note } from "../../components/Card";
import { useAction } from "../../hooks/useAction";
import { useT } from "../../i18n/context";

// La ligne « Adresses de services à reprendre » de l'accueil, côté fiche : la
// public_url d'avant les adresses que rien ne reprend. Le serveur dit ce que
// le geste en fera (reprendre en adresse, ou effacer) ; l'écran le nomme sans
// le recalculer, et demande confirmation parce que la valeur s'efface.
export function PublicURLSettle({ serviceID, publicURL, settlement }: { serviceID: string; publicURL: string; settlement: PublicURLSettlement }) {
  const t = useT();
  const action = useAction();
  if (settlement === "") {
    return null;
  }
  return (
    <Note tone="warn">
      <span className="stack">
        <b>{t("address.settle_title")}</b>
        <span className="mono">{publicURL}</span>
        <span>{t(`address.settle_${settlement}_text`)}</span>
        <ConfirmInline small question={t(`address.settle_${settlement}_confirm`)} onConfirm={() => action.run(() => settlePublicURL(serviceID), { topic: "directory" })} disabled={action.busy}>
          {t(`address.settle_${settlement}`)}
        </ConfirmInline>
        <Failure error={action.error} />
      </span>
    </Note>
  );
}

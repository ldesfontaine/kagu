import type { ReadOffer } from "../../api/apiTokens";
import { useT } from "../../i18n/context";
import "./VerbChoices.scss";
import { VerbChoice } from "./VerbChoices";

// Les lectures qui ont leur case (R-A4-2) : du texte que des tiers ont écrit,
// comme les journaux d'un conteneur. « Lecture » seule ne les donne pas : on
// les coche exprès, sur toute portée. Rien n'est coché d'avance.
export function ReadChoices({ offers, chosen, onToggle }: { offers: ReadOffer[]; chosen: string[]; onToggle: (id: string) => void }) {
  const t = useT();
  return (
    <fieldset className="verb-choices">
      <legend className="field-label">{t("api_token.reads_label")}</legend>
      {offers.map((offer) => (
        <VerbChoice key={offer.id} label={t(offer.label)} summary={t(offer.summary)} checked={chosen.includes(offer.id)} onChange={() => onToggle(offer.id)} />
      ))}
    </fieldset>
  );
}

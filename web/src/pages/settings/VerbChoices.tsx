import type { ReactNode } from "react";

import type { VerbOffer } from "../../api/apiTokens";
import { Checkbox } from "../../components/Field";
import { useT } from "../../i18n/context";
import "./VerbChoices.scss";

// Les verbes qu'un jeton en écriture peut déclencher, à cocher : le libellé,
// une phrase de ce que le verbe fait, et celui qui le défait. Rien n'est
// coché d'avance.
export function VerbChoices({ offers, chosen, onToggle }: { offers: VerbOffer[]; chosen: string[]; onToggle: (id: string) => void }) {
  const t = useT();
  const labelOf = (id: string) => {
    const found = offers.find((offer) => offer.id === id);
    return found === undefined ? id : t(found.label);
  };
  return (
    <fieldset className="verb-choices">
      <legend className="field-label">{t("api_token.verbs_label")}</legend>
      {offers.map((offer) => (
        <VerbChoice key={offer.id} label={t(offer.label)} summary={t(offer.summary)} checked={chosen.includes(offer.id)} onChange={() => onToggle(offer.id)}>
          {offer.confirm ? (
            <span className="secondary">{t("api_token.verb_confirm")}</span>
          ) : (
            <span className="secondary">
              {t("api_token.verb_reverse", labelOf(offer.reverse))} <span className="mono">{offer.reverse}</span>
            </span>
          )}
        </VerbChoice>
      ))}
      {chosen.length === 0 && <span className="secondary">{t("api_token.verbs_none")}</span>}
    </fieldset>
  );
}

// Une case de verbe ou de lecture : son libellé, sa phrase, et ce que l'appelant
// y ajoute dessous (l'inverse du verbe, ou rien).
export function VerbChoice({ label, summary, checked, onChange, children }: { label: string; summary: string; checked: boolean; onChange: () => void; children?: ReactNode }) {
  return (
    <Checkbox
      className="verb-choice"
      checked={checked}
      onChange={onChange}
      label={
        <span className="verb-choice-text">
          <span className="verb-choice-label">{label}</span>
          <span className="secondary">{summary}</span>
          {children}
        </span>
      }
    />
  );
}

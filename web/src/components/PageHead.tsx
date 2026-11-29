import type { ReactNode } from "react";

import { ObjectHead } from "./ObjectHead";

// En-tête de page : l'en-tête d'objet sans dessin ni puce, un titre et un
// sous-titre d'une phrase.
export function PageHead({ title, subtitle, actions }: { title: string; subtitle?: string; actions?: ReactNode }) {
  return <ObjectHead title={title} line={subtitle} actions={actions} />;
}

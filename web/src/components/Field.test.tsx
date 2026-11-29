import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { Checkbox, Toggle } from "./Field";

const ignore = () => undefined;

describe("Checkbox", () => {
  it("montre son libellé à côté de la case", () => {
    const markup = renderToStaticMarkup(<Checkbox label="Prévenir" checked onChange={ignore} />);
    expect(markup).toBe('<label><input type="checkbox" class="checkbox" checked=""/>Prévenir</label>');
  });

  it("seule sur sa ligne, son nom est lu sans se montrer", () => {
    const markup = renderToStaticMarkup(<Checkbox readLabel="Choisir l'alerte" checked={false} onChange={ignore} className="row-check" />);
    expect(markup).toBe('<label class="row-check"><input type="checkbox" class="checkbox" aria-label="Choisir l&#x27;alerte"/></label>');
  });

  it("refuse au typage une case sans nom", () => {
    // @ts-expect-error : ni label ni readLabel.
    renderToStaticMarkup(<Checkbox checked onChange={ignore} />);
  });
});

describe("Toggle", () => {
  it("est un interrupteur nommé, coché, pas coché ou grisé", () => {
    expect(renderToStaticMarkup(<Toggle label="Activé" checked onChange={ignore} />)).toBe('<input type="checkbox" class="toggle" role="switch" aria-label="Activé" checked=""/>');
    expect(renderToStaticMarkup(<Toggle label="Désactivé" checked={false} onChange={ignore} />)).not.toContain("checked");
    expect(renderToStaticMarkup(<Toggle label="Grisé" checked onChange={ignore} disabled />)).toContain('disabled=""');
  });
});

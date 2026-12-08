package alert

import "context"

// CatalogImportSetAside ouvre l'alerte d'un modèle importé dont le nom est
// devenu celui d'un modèle officiel (R-D6-4, ARB-103) : une par nom. Elle ne
// se résout jamais, l'officiel ne repart pas ; l'opérateur la lit
// (acquittement) et ré-importe sous un autre nom.
func (e *Engine) CatalogImportSetAside(ctx context.Context, name string) {
	e.Open(ctx, Fact{
		Kind: KindCatalogImportSetAside, Severity: SeverityAttention,
		Object:  Object{Kind: ObjectServer, ID: "catalog-model:" + name, Name: name},
		Details: Details{Target: name},
	})
}

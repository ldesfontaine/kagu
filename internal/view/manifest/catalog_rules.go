package manifest

import "github.com/ldesfontaine/kagu/internal/domain/catalog"

// CatalogRules est la lecture des modèles d'une archive de catalogue : la
// même lecture que celle d'un dossier de modèle (ParseModel), et la même
// borne de taille.
func CatalogRules() catalog.Rules {
	return catalog.Rules{Parse: parseCatalogModel, MaxModelBytes: MaxFileBytes}
}

func parseCatalogModel(data []byte) (catalog.Model, []catalog.Refusal) {
	model, problems := ParseModel(data)
	if len(problems) > 0 {
		refusals := make([]catalog.Refusal, len(problems))
		for index, problem := range problems {
			refusals[index] = catalog.Refusal{Line: problem.Line, Key: problem.Key}
		}
		return catalog.Model{}, refusals
	}
	return catalog.Model{
		Name: model.Name, Version: model.Version, Title: model.Title, Summary: model.Summary,
		Category: string(model.Category), Nature: string(model.Nature),
		NeedsMemory: model.Needs.Memory, NeedsDisk: model.Needs.Disk,
	}, nil
}

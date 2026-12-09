package catalog

import (
	"errors"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// D'où vient une ligne du catalogue : la livraison signée d'une version, ou un
// import à la main.
const (
	SourceRelease = "release"
	SourceImport  = "import"
)

// ErrNotFound : aucun modèle de ce nom au catalogue.
var ErrNotFound = errors.New("catalog: model not found")

// ShownCategories est le filtre de la page Catalogue, dans l'ordre où il
// s'affiche : un choix parmi directory.Categories(), jamais une seconde liste
// de catégories (R-D6-12).
func ShownCategories() []directory.Category {
	return []directory.Category{directory.CategoryFiles, directory.CategoryWeb, directory.CategoryTools, directory.CategorySecurity}
}

package directory

import (
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Category dit ce qu'est un service : un serveur web, un SSO, une base de
// données… Elle se déduit de l'image par la table de shape ; l'opérateur la
// corrige en la posant. Application ne vient qu'à défaut : l'image est
// inconnue.
type Category string

// Les catégories d'une image viennent de la table unique (shape) ;
// Application seule est propre à l'annuaire.
const (
	CategoryApplication Category = "application"
	CategoryWeb         Category = shape.CategoryWeb
	CategorySSO         Category = shape.CategorySSO
	CategoryDatabase    Category = shape.CategoryDatabase
	CategorySecurity    Category = shape.CategorySecurity
	CategoryMonitoring  Category = shape.CategoryMonitoring
	// Files et Tools sont des catégories de modèle : l'image ne les dit jamais,
	// la table de shape ne les connaît pas.
	CategoryFiles Category = "files"
	CategoryTools Category = "tools"
)

func Categories() []Category {
	return []Category{CategoryWeb, CategorySSO, CategoryDatabase, CategorySecurity, CategoryMonitoring, CategoryApplication, CategoryFiles, CategoryTools}
}

// CategoryOfImage rend la catégorie d'une image connue ; faux si elle ne
// l'est pas ou si la référence est illisible.
func CategoryOfImage(image string) (Category, bool) {
	reference, err := registry.Parse(image)
	if err != nil {
		return "", false
	}
	facts, known := shape.FactsOfImage(reference.Repository, reference.ShortName())
	return Category(facts.Category), known
}

// ImageIsDatabase dit si l'image est celle d'une base de données, qu'elle ait
// ou non un moteur à exporter : l'icône d'un conteneur le lit.
func ImageIsDatabase(image string) bool {
	category, known := CategoryOfImage(image)
	return known && category == CategoryDatabase
}

// DeducedCategory est ce que l'image de l'unité principale (la première) dit
// du service ; Application si elle est inconnue ou sans unité. Les autres
// unités (le worker, la base d'une application) ne changent pas ce qu'est le
// service.
func (s Service) DeducedCategory() Category {
	if len(s.Units) == 0 {
		return CategoryApplication
	}
	if category, known := CategoryOfImage(s.Units[0].Image); known {
		return category
	}
	return CategoryApplication
}

// ShownCategory est la catégorie que l'écran affiche : celle de l'opérateur
// si elle est posée, sinon celle de l'image.
func (s Service) ShownCategory() Category {
	if s.Category != "" {
		return s.Category
	}
	return s.DeducedCategory()
}

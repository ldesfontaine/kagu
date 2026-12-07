package directory

import (
	"slices"
	"strings"
	"testing"
)

// T08-01, R-D6-12 : la catégorie d'un modèle est `Category`, la même liste
// que celle d'un service, étendue de `files` et `tools`. Les valeurs sont
// écrites en texte : les constantes n'existent pas encore.

var modelCategories = []Category{"files", "tools"}

func TestR_D6_12_CategoriesAreTheSixOfAServicePlusFilesAndTools(t *testing.T) {
	want := []Category{"web", "sso", "database", "security", "monitoring", "application", "files", "tools"}
	got := Categories()
	if len(got) != len(want) {
		t.Fatalf("Categories() = %v, attendu les huit valeurs %v", got, want)
	}
	for _, category := range want {
		if !slices.Contains(got, category) {
			t.Errorf("%q manque à Categories()", category)
		}
	}
	seen := map[Category]bool{}
	for _, category := range got {
		if seen[category] {
			t.Errorf("%q deux fois", category)
		}
		seen[category] = true
	}
}

func TestR_D6_12_AServiceIsDeclaredWithAModelCategory(t *testing.T) {
	definition := ServiceDefinition{
		MachineID: "m1", Name: "edge", Nature: NatureInfra, Origin: OriginContainer,
		Units: []UnitDefinition{{Name: "t", Image: "traefik", ContainerName: "traefik"}},
	}.Complete()
	for _, category := range modelCategories {
		definition.Category = category
		if err := definition.Validate(); err != nil {
			t.Errorf("%q : %v", category, err)
		}
	}
	definition.Category = "games"
	if err := definition.Validate(); err != ErrCategoryInvalid {
		t.Errorf("games : %v, attendu ErrCategoryInvalid", err)
	}
}

// Le texte du refus nomme les valeurs que le lecteur de modèle accepte aussi.
func TestR_D6_12_TheRefusalTextNamesEveryCategory(t *testing.T) {
	text := ErrCategoryInvalid.Error()
	names := []string{"files", "tools"}
	for _, category := range Categories() {
		names = append(names, string(category))
	}
	for _, name := range names {
		if !strings.Contains(text, name) {
			t.Errorf("le refus ne nomme pas %q : %s", name, text)
		}
	}
}

// Piège : `files` et `tools` sont des catégories de modèle. La déduction
// depuis l'image ne les rend jamais, et la table d'images n'en parle pas.
func TestR_D6_12_TheImageNeverDeducesAModelCategory(t *testing.T) {
	images := []string{
		"traefik", "nginx:1.27", "caddy", "authelia/authelia:4.38", "ghcr.io/goauthentik/server:1.0",
		"postgres:16", "redis:7", "mariadb:11", "grafana/grafana:11", "crowdsecurity/crowdsec",
		"nextcloud:29", "vaultwarden/server:1.32", "forgejo/forgejo:9", "ghcr.io/org/blog:2.1", "",
	}
	for _, image := range images {
		if category, known := CategoryOfImage(image); known && slices.Contains(modelCategories, category) {
			t.Errorf("%q déduit %q", image, category)
		}
		service := Service{Units: []Unit{{Image: image}}}
		if slices.Contains(modelCategories, service.DeducedCategory()) {
			t.Errorf("%q : DeducedCategory = %q", image, service.DeducedCategory())
		}
	}
}

// La catégorie posée passe avant celle de l'image : un service d'un modèle
// `files` sur une image de base de données se montre `files`.
func TestR_D6_12_AModelCategoryWinsOverTheImage(t *testing.T) {
	for _, category := range modelCategories {
		service := Service{Category: category, Units: []Unit{{Image: "postgres:16"}}}
		if got := service.ShownCategory(); got != category {
			t.Errorf("%q : ShownCategory = %q", category, got)
		}
	}
}

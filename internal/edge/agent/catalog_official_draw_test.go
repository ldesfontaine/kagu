package agent

import (
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T08-10 : ce que l'agent écrit pour la variable tirée du modèle officiel de
// WordPress. L'ordre qui la demande est jugé côté serveur
// (TestR_D3_3_TheWordpressModelAsksOneSecretUnderTwoNames).

// R-D3-3 : le .env tiré porte la même valeur sous WORDPRESS_DB_PASSWORD et
// MARIADB_PASSWORD, l'application et la base lisant chacune le sien.
func TestR_D3_3_TheWordpressSecretIsDrawnOnceUnderBothNames(t *testing.T) {
	model, problems, err := manifest.ReadModel(filepath.Join("..", "..", "..", "catalog", "wordpress"))
	if err != nil || len(problems) > 0 {
		t.Fatalf("the WordPress model is not read: %+v, %v", problems, err)
	}
	var generate []agentwire.GeneratedVariable
	for _, variable := range model.Service.Variables {
		if variable.Birth == directory.BirthGenerated {
			generate = append(generate, agentwire.GeneratedVariable{Name: variable.Name, Aliases: variable.Aliases, Generator: string(variable.Generator), Length: variable.Length})
		}
	}

	lines, _, orphan, err := drawMissing(nil, nil, generate, false)
	if err != nil || orphan != "" {
		t.Fatalf("lines %v, orphan %q, %v", lines, orphan, err)
	}
	drawn := lines["WORDPRESS_DB_PASSWORD"]
	if len(drawn) != 32 || lines["MARIADB_PASSWORD"] != drawn || len(lines) != 2 {
		t.Fatalf("the .env lines are %d long and %d names: want one 32-character value under the two names", len(drawn), len(lines))
	}

	// Négatif : un redéploiement ne tire pas deux fois ; sur des données déjà
	// là, un nom qui manque n'est pas tiré (la base garderait l'ancienne valeur).
	again, _, orphan, err := drawMissing(lines, nil, generate, true)
	if err != nil || orphan != "" || len(again) != 0 {
		t.Errorf("a present secret is drawn again: %v, orphan %q, %v", again, orphan, err)
	}
	// Un alias qui manque sur des données déjà là reçoit la valeur présente
	// (FIX-ARB192-P9) ; un secret sans aucun nom dans l'.env reste refusé.
	copied, _, orphan, err := drawMissing(map[string]string{"WORDPRESS_DB_PASSWORD": drawn}, nil, generate, true)
	if err != nil || orphan != "" || copied["MARIADB_PASSWORD"] != drawn {
		t.Errorf("a missing alias is not copied over existing data: %v, orphan %q, %v", copied, orphan, err)
	}
	if _, _, orphan, _ := drawMissing(nil, nil, generate, true); orphan == "" {
		t.Errorf("a secret absent from the .env is drawn over existing data")
	}
}

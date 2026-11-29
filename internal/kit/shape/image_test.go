package shape

import (
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/registry"
)

func mustParse(t *testing.T, image string) registry.Reference {
	t.Helper()
	reference, err := registry.Parse(image)
	if err != nil {
		t.Fatalf("Parse(%q) : %v", image, err)
	}
	return reference
}

// R-SAUV-6 : l'export des bases que la sauvegarde prend vient de la table
// unique ; redis est une base sans rien à exporter, voulu.
func TestR_SAUV_6_TheExportedEngineComesFromTheOneImageTable(t *testing.T) {
	cases := []struct {
		repository string
		category   string
		engine     string
	}{
		{"postgres", CategoryDatabase, EnginePostgres},
		{"postgresql", CategoryDatabase, EnginePostgres},
		{"postgis/postgis", CategoryDatabase, EnginePostgres},
		{"timescale/timescaledb", CategoryDatabase, EnginePostgres},
		{"pgvector/pgvector", CategoryDatabase, EnginePostgres},
		{"mariadb", CategoryDatabase, EngineMariaDB},
		{"mysql", CategoryDatabase, EngineMySQL},
		{"mongo", CategoryDatabase, EngineMongo},
		{"mongodb", CategoryDatabase, EngineMongo},
		{"redis", CategoryDatabase, ""},
		{"valkey/valkey", CategoryDatabase, ""},
		{"elasticsearch", CategoryDatabase, ""},
		{"goauthentik/server", CategorySSO, ""},
		{"traefik", CategoryWeb, ""},
	}
	for _, c := range cases {
		facts, known := FactsOfImage(mustParse(t, c.repository))
		if !known || facts.Category != c.category || facts.Engine != c.engine {
			t.Errorf("FactsOfImage(%q) = %+v, %v ; attendu {%s %s}, vrai", c.repository, facts, known, c.category, c.engine)
		}
	}
}

func TestFactsOfImage_RefusesAnUnknownOrLookalikeName(t *testing.T) {
	for _, repository := range []string{"my-postgres-ui", "postgres-exporter", "server", "ghcr.io/acme/server"} {
		if facts, known := FactsOfImage(mustParse(t, repository)); known {
			t.Errorf("FactsOfImage(%q) = %+v ; attendu inconnu", repository, facts)
		}
	}
}

// Un moteur exporté est toujours celui d'une base, et l'un des quatre que
// l'agent sait lancer.
func TestFactsOfImage_AnEngineIsAKnownDatabaseEngine(t *testing.T) {
	engines := []string{EnginePostgres, EngineMariaDB, EngineMySQL, EngineMongo}
	for repository, facts := range knownImages {
		if facts.Engine == "" {
			continue
		}
		if facts.Category != CategoryDatabase || !slices.Contains(engines, facts.Engine) {
			t.Errorf("%s : %+v ; un moteur exporté va avec la catégorie base et un moteur connu", repository, facts)
		}
	}
}

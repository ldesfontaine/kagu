package shape

import (
	"slices"
	"testing"
)

// R-SAUV-6 : l'export des bases que la sauvegarde prend vient de la table
// unique ; redis est une base sans rien à exporter, voulu. Dépôt et nom
// court tels que registry.Parse les rend.
func TestR_SAUV_6_TheExportedEngineComesFromTheOneImageTable(t *testing.T) {
	cases := []struct {
		repository string
		shortName  string
		category   string
		engine     string
	}{
		{"library/postgres", "postgres", CategoryDatabase, EnginePostgres},
		{"library/postgresql", "postgresql", CategoryDatabase, EnginePostgres},
		{"postgis/postgis", "postgis", CategoryDatabase, EnginePostgres},
		{"timescale/timescaledb", "timescaledb", CategoryDatabase, EnginePostgres},
		{"pgvector/pgvector", "pgvector", CategoryDatabase, EnginePostgres},
		{"library/mariadb", "mariadb", CategoryDatabase, EngineMariaDB},
		{"library/mysql", "mysql", CategoryDatabase, EngineMySQL},
		{"library/mongo", "mongo", CategoryDatabase, EngineMongo},
		{"library/mongodb", "mongodb", CategoryDatabase, EngineMongo},
		{"library/redis", "redis", CategoryDatabase, ""},
		{"valkey/valkey", "valkey", CategoryDatabase, ""},
		{"library/elasticsearch", "elasticsearch", CategoryDatabase, ""},
		{"goauthentik/server", "server", CategorySSO, ""},
		{"library/traefik", "traefik", CategoryWeb, ""},
	}
	for _, c := range cases {
		facts, known := FactsOfImage(c.repository, c.shortName)
		if !known || facts.Category != c.category || facts.Engine != c.engine {
			t.Errorf("FactsOfImage(%q) = %+v, %v ; attendu {%s %s}, vrai", c.repository, facts, known, c.category, c.engine)
		}
	}
}

func TestFactsOfImage_RefusesAnUnknownOrLookalikeName(t *testing.T) {
	// Dépôt et nom court tels que registry.Parse les rend.
	for repository, shortName := range map[string]string{
		"library/my-postgres-ui": "my-postgres-ui", "prometheuscommunity/postgres-exporter": "postgres-exporter",
		"library/server": "server", "acme/server": "server",
	} {
		if facts, known := FactsOfImage(repository, shortName); known {
			t.Errorf("FactsOfImage(%q, %q) = %+v ; attendu inconnu", repository, shortName, facts)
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

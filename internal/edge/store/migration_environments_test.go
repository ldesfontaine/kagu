package store

import (
	"context"
	"testing"
)

// migrateBeforeEnvironments joue les migrations d'avant la 061 et pose un
// annuaire où chaque pas de la 061 a un cas :
//
//	ghost   vps-1  blog                     pas 2 : son principal
//	api     vps-1  shop                     pas 2 : son principal
//	api     vps-1  blog, shop       déployé pas 5 : shop (le plus petit), nom
//	                                        pris -> api-2
//	traefik vps-1  blog, tools      label   pas 5 : socle (infra), créé et appliqué
//	proxy   vps-1  blog, tools      déployé pas 5 : socle (fournit proxy)
//	cron    vps-2  shop, tools              pas 5 : choix en attente (égalité :
//	                                        le premier par nom), non rangé
//	my_very_long_service_name_x vps-1 déployé pas 3 : projet au nom court
//	wiki    vps-1  aucun            déployé pas 3 : « wiki » pris -> wiki-vps-1
//	draft   vps-2  aucun        dossier absent pas 4 : non rangé, rien à choisir
//
// blog est publié sans composant : il perd api, traefik et proxy, ses
// composants se figent (pas 6). tools est publié avec un composant saisi : il
// ne bouge pas. Deux « api » sur vps-1 n'existent pas sous l'ancien index :
// le test le remplace par un index simple pour forcer le nom pris.
func migrateBeforeEnvironments(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if version := migrationVersion(name); version < 61 {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(t, db, `DROP INDEX declared_services_name`)
	exec(t, db, `CREATE INDEX declared_services_name ON declared_services (machine_id, name)`)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1), ('m2', 'vps-2', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, title, slug, created_at, updated_at) VALUES
		('prj_blog', 'blog', 'Blog', 'blog', 1, 1),
		('prj_shop', 'shop', '', NULL, 1, 1),
		('prj_tools', 'tools', '', 'tools', 1, 1),
		('prj_wiki', 'wiki', '', NULL, 1, 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, declared_by, created_at, updated_at) VALUES
		('svc_ghost', 'm1', 'ghost', 'Le blog', 'application', 'container', 'operator', 1, 1),
		('svc_api', 'm1', 'api', '', 'application', 'container', 'operator', 1, 1),
		('svc_api_shop', 'm1', 'api', '', 'application', 'container', 'operator', 1, 1),
		('svc_traefik', 'm1', 'traefik', '', 'infra', 'container', 'operator', 1, 1),
		('svc_proxy', 'm1', 'proxy', '', 'infra', 'container', 'operator', 1, 1),
		('svc_cron', 'm2', 'cron', '', 'application', 'container', 'operator', 1, 1),
		('svc_long0123456789', 'm1', 'my_very_long_service_name_x', '', 'application', 'container', 'operator', 1, 1),
		('svc_wiki', 'm1', 'wiki', '', 'application', 'container', 'operator', 1, 1),
		('svc_draft', 'm2', 'draft', '', 'application', 'container', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO service_provides (service_id, capability) VALUES ('svc_proxy', 'proxy')`)
	exec(t, db, `INSERT INTO project_services (project_id, service_id) VALUES
		('prj_blog', 'svc_ghost'),
		('prj_shop', 'svc_api_shop'),
		('prj_blog', 'svc_api'), ('prj_shop', 'svc_api'),
		('prj_blog', 'svc_traefik'), ('prj_tools', 'svc_traefik'),
		('prj_blog', 'svc_proxy'), ('prj_tools', 'svc_proxy'),
		('prj_shop', 'svc_cron'), ('prj_tools', 'svc_cron')`)
	exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at) VALUES
		('run_api', 'docker.deploy', 'vps-1', 'svc_api', 'succeeded', '', 9, 1, 'operator', 5),
		('run_proxy', 'docker.update', 'vps-1', 'svc_proxy', 'succeeded', '', 9, 2, 'operator', 5),
		('run_long', 'docker.deploy', 'vps-1', 'svc_long0123456789', 'succeeded', '', 9, 4, 'operator', 5),
		('run_wiki', 'docker.deploy', 'vps-1', 'svc_wiki', 'failed', 'compose_failed', 9, 5, 'operator', 5),
		('run_draft_old', 'docker.deploy', 'vps-2', 'svc_draft', 'succeeded', '', 9, 6, 'operator', 5),
		('run_draft', 'docker.deploy', 'vps-2', 'svc_draft', 'refused', 'service_dir_missing', 9, 7, 'operator', 6),
		('run_cron', 'docker.deploy', 'vps-2', 'svc_cron', 'failed', 'agent_unreachable', 9, 8, 'operator', 5)`)
	exec(t, db, `INSERT INTO containers (id, machine_id, name, container_id, state, label_service, created_at, first_seen_at, last_seen_at)
		VALUES ('c_traefik', 'm1', 'traefik', 'abc', 'running', 'svc_traefik', 1, 1, 1)`)
	exec(t, db, `INSERT INTO status_components (id, project_id, name, position, created_at) VALUES ('cmp_tools', 'prj_tools', 'Outils', 0, 1)`)
	exec(t, db, `INSERT INTO status_component_members (component_id, machine_id) VALUES ('cmp_tools', 'm1')`)
	if err := db.apply(ctx, "061_environments.sql", 61); err != nil {
		t.Fatal(err)
	}
	return db
}

// placedIn rend « projet/environnement » du service, ou « » s'il n'est rangé
// nulle part.
func placedIn(t *testing.T, db *DB, serviceID string) string {
	t.Helper()
	return text(t, db, `SELECT COALESCE((SELECT p.name || '/' || e.name FROM declared_services s
		JOIN environments e ON e.id = s.environment_id JOIN projects p ON p.id = e.project_id WHERE s.id = ?), '')`, serviceID)
}

func choiceOf(t *testing.T, db *DB, serviceID string) string {
	t.Helper()
	return text(t, db, `SELECT COALESCE((SELECT former_projects || '|' || proposed_project || '|' || applied || '|' || former_name
		FROM placement_choices WHERE service_id = ?), '')`, serviceID)
}

func TestMigration061_EveryFormerMembershipIsPlacedOrAChoice(t *testing.T) {
	db := migrateBeforeEnvironments(t)

	// Pas 1 : un principal « production » par projet, socle compris.
	if got := count(t, db, `SELECT COUNT(*) FROM projects p WHERE (SELECT COUNT(*) FROM environments e
		WHERE e.project_id = p.id AND e.main = 1 AND e.name = 'production') != 1`); got != 0 {
		t.Errorf("%d projets sans leur principal « production »", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM environments WHERE id NOT GLOB 'env_[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]'`); got != 0 {
		t.Errorf("%d identifiants d'environnement hors de la forme env_ + 16 hexadécimaux", got)
	}
	cases := []struct {
		service, placed, choice string
	}{
		// Pas 2.
		{"svc_ghost", "blog/production", ""},
		{"svc_api_shop", "shop/production", ""},
		// Pas 5 : déployé, rangé dans la proposition, le plus petit projet ;
		// son nom y est pris : « -2 », et le choix le dit.
		{"svc_api", "shop/production", `["blog","shop"]|shop|1|api`},
		// Pas 5 : l'infrastructure va dans socle, créé au besoin.
		{"svc_traefik", "socle/production", `["blog","tools"]|socle|1|`},
		{"svc_proxy", "socle/production", `["blog","tools"]|socle|1|`},
		// Pas 5 : jamais déployé, il attend le choix.
		{"svc_cron", "", `["shop","tools"]|shop|0|`},
		// Pas 3 : le projet prend la forme courte du nom (QA-25), la liste le dit.
		{"svc_long0123456789", "my-very-long-service-nam/production", `[]|my-very-long-service-nam|1|`},
		{"svc_wiki", "wiki-vps-1/production", `[]|wiki-vps-1|1|`},
		// Pas 4 : jamais déployé (son dossier n'existe plus), non rangé.
		{"svc_draft", "", ""},
	}
	for _, c := range cases {
		if got := placedIn(t, db, c.service); got != c.placed {
			t.Errorf("%s rangé dans %q, attendu %q", c.service, got, c.placed)
		}
		if got := choiceOf(t, db, c.service); got != c.choice {
			t.Errorf("%s : choix %q, attendu %q", c.service, got, c.choice)
		}
	}
	// Les noms existants ne changent pas (QA-25), sauf le « -2 ».
	if got := text(t, db, `SELECT group_concat(name, ',') FROM (SELECT name FROM declared_services ORDER BY id)`); got != "api-2,api,cron,draft,ghost,my_very_long_service_name_x,proxy,traefik,wiki" {
		t.Errorf("noms après migration : %q", got)
	}
	// Pas 6 : blog perd des services, ses composants implicites se figent :
	// même ordre (nom, machine, id), mêmes noms (le titre d'abord).
	if got := text(t, db, `SELECT group_concat(name, ',') FROM (SELECT c.name || '=' || m.service_id AS name
		FROM status_components c JOIN status_component_members m ON m.component_id = c.id
		WHERE c.project_id = 'prj_blog' ORDER BY c.position)`); got != "api=svc_api,Le blog=svc_ghost,proxy=svc_proxy,traefik=svc_traefik" {
		t.Errorf("composants figés de blog : %q", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM status_components WHERE project_id = 'prj_blog' AND frozen_at IS NOT NULL`); got != 4 {
		t.Errorf("composants de blog marqués figés : %d, attendu 4", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM status_components WHERE id = 'cmp_tools' AND frozen_at IS NULL`); got != 1 {
		t.Error("le composant saisi de tools ne doit pas porter frozen_at")
	}
	// tools avait un composant saisi : il garde le sien, rien d'autre.
	if got := text(t, db, `SELECT group_concat(id, ',') FROM status_components WHERE project_id = 'prj_tools'`); got != "cmp_tools" {
		t.Errorf("composants de tools : %q", got)
	}
	// Pas 7.
	if got := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'project_services'`); got != 0 {
		t.Error("project_services doit disparaître")
	}
}

// R-C1-8 : chaque ancienne ligne de project_services est gardée comme
// rangement (le service est dans le principal de ce projet), ou écrite comme
// choix (le projet est dans former_projects).
func TestR_C1_8_EveryFormerMembershipIsPlacedOrAChoice(t *testing.T) {
	db := migrateBeforeEnvironments(t)
	former := map[string][]string{
		"svc_ghost":    {"blog"},
		"svc_api_shop": {"shop"},
		"svc_api":      {"blog", "shop"},
		"svc_traefik":  {"blog", "tools"},
		"svc_proxy":    {"blog", "tools"},
		"svc_cron":     {"shop", "tools"},
	}
	for service, projects := range former {
		for _, project := range projects {
			placed := placedIn(t, db, service) == project+"/production"
			chosen := count(t, db, `SELECT COUNT(*) FROM placement_choices, json_each(former_projects)
				WHERE service_id = ? AND json_each.value = ?`, service, project) == 1
			if !placed && !chosen {
				t.Errorf("l'appartenance %s ∈ %s est perdue", service, project)
			}
		}
	}
}

// R-C1-2 : après la migration, aucun service déployé n'est sans
// environnement (QA-24 : « déployé » tient lieu de « non observé » jusqu'au
// mode de D1).
func TestR_C1_2_NoDeployedServiceIsLeftWithoutEnvironment(t *testing.T) {
	db := migrateBeforeEnvironments(t)
	ctx := context.Background()
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ids := []string{}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM declared_services WHERE environment_id IS NULL ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		deployed, err := isDeployedService(ctx, tx, id)
		if err != nil {
			t.Fatal(err)
		}
		if deployed {
			t.Errorf("%s est déployé et n'est rangé nulle part", id)
		}
	}
	if len(ids) != 2 {
		t.Errorf("non rangés : %v, attendu cron et draft", ids)
	}
}

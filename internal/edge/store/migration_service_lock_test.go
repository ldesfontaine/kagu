package store

import (
	"context"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// serviceLockMigrationSuffix : le numéro de la migration de T06-07 se prend à
// la PR ; le test la trouve par son sujet.
const serviceLockMigrationSuffix = "_action_runs_service_lock.sql"

// migrateBeforeServiceLock joue les migrations d'avant celle du verrou, pose
// des runs qu'une base en marche peut porter, puis joue la migration :
//
//	old-sent      svc_a  docker.deploy    sent      5 -> fermé (doublon le plus ancien)
//	new-accepted  svc_a  docker.update    accepted  6 -> reste ouvert
//	veto          svc_a  docker.rollback  accepted  7 -> reste ouvert (jamais tenu)
//	done          svc_a  docker.deploy    succeeded 4 -> inchangé
//	b-queued      svc_b  docker.deploy    queued    6 -> reste ouvert
//	ping-1/2      aucun  agent.ping       queued    6 -> restent ouverts
func migrateBeforeServiceLock(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := openEmpty(t)
	names, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	lock := ""
	for _, name := range names {
		if strings.HasSuffix(name, serviceLockMigrationSuffix) {
			lock = name
		}
	}
	if lock == "" {
		t.Skip("PREP T06-07 : en attente du code (migrations/0xx" + serviceLockMigrationSuffix + ")")
	}
	lockVersion := migrationVersion(lock)
	for _, name := range names {
		if version := migrationVersion(name); version < lockVersion {
			if err := db.apply(ctx, name, version); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO agents (id, machine_id, public_key, enrolled_at) VALUES ('agt_1', 'm1', zeroblob(32), 1)`)
	exec(t, db, `INSERT INTO declared_services (id, machine_id, name, title, nature, origin, compose_project, declared_by, created_at, updated_at) VALUES
		('svc_a', 'm1', 'blog', '', 'application', 'compose', 'blog', 'operator', 1, 1),
		('svc_b', 'm1', 'wiki', '', 'application', 'compose', 'wiki', 'operator', 1, 1)`)
	exec(t, db, `INSERT INTO action_runs (id, action, machine_id, machine_name, agent_id, service_id, state, not_after, seq, requested_by, requested_at) VALUES
		('done', 'docker.deploy', 'm1', 'vps-1', 'agt_1', 'svc_a', 'succeeded', 9, 1, 'operator', 4),
		('old-sent', 'docker.deploy', 'm1', 'vps-1', 'agt_1', 'svc_a', 'sent', 9, 2, 'operator', 5),
		('new-accepted', 'docker.update', 'm1', 'vps-1', 'agt_1', 'svc_a', 'accepted', 9, 3, 'operator', 6),
		('veto', 'docker.rollback', 'm1', 'vps-1', 'agt_1', 'svc_a', 'accepted', 9, 4, 'operator', 7),
		('b-queued', 'docker.deploy', 'm1', 'vps-1', 'agt_1', 'svc_b', 'queued', 9, 5, 'operator', 6),
		('ping-1', 'agent.ping', 'm1', 'vps-1', 'agt_1', NULL, 'queued', 9, 6, 'operator', 6),
		('ping-2', 'agent.ping', 'm1', 'vps-1', 'agt_1', NULL, 'queued', 9, 7, 'operator', 6)`)
	if err := db.apply(ctx, lock, lockVersion); err != nil {
		t.Fatalf("the lock migration fails on a base with two open runs for one service: %v", err)
	}
	return db
}

// Une base en marche peut porter deux runs ouverts pour un service : la
// migration ferme le plus ancien avant de poser l'index, sinon elle échoue et
// serve ne démarre plus.
func TestMigrationServiceLock_ClosesTheOlderOpenRunsBeforeTheIndex(t *testing.T) {
	db := migrateBeforeServiceLock(t)

	for id, want := range map[string]string{
		"done": "succeeded", "new-accepted": "accepted", "veto": "accepted",
		"b-queued": "queued", "ping-1": "queued", "ping-2": "queued",
	} {
		if got := text(t, db, `SELECT state FROM action_runs WHERE id = ?`, id); got != want {
			t.Errorf("%s: %s, want %s", id, got, want)
		}
	}
	closed := action.State(text(t, db, `SELECT state FROM action_runs WHERE id = 'old-sent'`))
	if !closed.IsFinished() {
		t.Errorf("old-sent is still %s: the index holds two open runs for svc_a", closed)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM action_runs WHERE id = 'old-sent' AND finished_at IS NOT NULL`); got != 1 {
		t.Error("old-sent closed without a finished_at")
	}
}

// L'index porte le nom du modèle de données (04 §1, R-VIE-5) et tient : un
// second run ouvert du même service ne s'écrit plus, même en SQL.
func TestMigrationServiceLock_TheIndexHolds(t *testing.T) {
	db := migrateBeforeServiceLock(t)

	if got := count(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'action_runs_service_busy'`); got != 1 {
		t.Fatalf("index action_runs_service_busy: %d", got)
	}
	_, err := db.sql.Exec(`INSERT INTO action_runs (id, action, machine_id, machine_name, agent_id, service_id, state, not_after, seq, requested_by, requested_at)
		VALUES ('again', 'docker.deploy', 'm1', 'vps-1', 'agt_1', 'svc_a', 'queued', 9, 8, 'operator', 8)`)
	if !isUniqueViolation(err) {
		t.Fatalf("a second open run for svc_a: %v", err)
	}
}

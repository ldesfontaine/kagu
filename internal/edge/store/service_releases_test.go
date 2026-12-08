package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// releasesBench : une base migrée, une machine et deux services.
func releasesBench(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO declared_services (id, name, machine_id, nature, origin, declared_by, created_at, updated_at) VALUES
		('svc_a', 'nextcloud', 'm1', 'application', 'compose', 'operator', 1, 1),
		('svc_b', 'wiki', 'm1', 'application', 'compose', 'operator', 1, 1)`)
	return db
}

// insertRelease écrit une version par la base, sans le composant : seules les
// colonnes sans défaut sont posées.
func insertRelease(db *DB, serviceID string, number int, state string) error {
	_, err := db.sql.Exec(`
		INSERT INTO service_releases (id, service_id, number, state, snapshot, actor_kind, requested_at)
		VALUES (?, ?, ?, ?, '{}', 'operator', ?)`,
		fmt.Sprintf("rel_%s_%d", serviceID, number), serviceID, number, state, number)
	return err
}

// writeNextRelease écrit la version suivante d'un service, pending, par le
// chemin qui l'écrit en marche : la transaction du run, purge comprise.
func writeNextRelease(t *testing.T, db *DB, serviceID string) {
	t.Helper()
	ctx := context.Background()
	runID := "run_next_" + serviceID
	exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at)
		VALUES (?, 'docker.update', 'vps-1', ?, 'queued', '', 9, 1, 'operator', 100)`, runID, serviceID)
	run := action.Run{ID: runID, ServiceID: serviceID, RequestedAt: time.Unix(100, 0)}
	draft := action.ReleaseDraft{Snapshot: []byte(`{}`), Actor: audit.Operator("lucas")}
	err := db.inTx(ctx, "write next release", func(tx *sql.Tx) error {
		return insertPendingRelease(ctx, tx, run, draft)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func mustInsertRelease(t *testing.T, db *DB, serviceID string, number int, state string) {
	t.Helper()
	if err := insertRelease(db, serviceID, number, state); err != nil {
		t.Fatalf("release %s #%d %s: %v", serviceID, number, state, err)
	}
}

// R-D2-9 : une version a un état, de la liste de D2 §5, et la base n'en admet
// pas d'autre (CHECK). Les mots de service_updates et de la vie d'un service
// ne sont pas des états de version.
func TestR_D2_9_AReleaseHasOneOfTheSixStates(t *testing.T) {
	db := releasesBench(t)
	for number, state := range []string{"pending", "active", "superseded", "failed", "awaiting_decision", "refused"} {
		mustInsertRelease(t, db, "svc_a", number+1, state)
	}
	for number, state := range []string{"rolled_back", "confirmed", "running", "expired", "", "Active", "active "} {
		if err := insertRelease(db, "svc_b", 100+number, state); err == nil {
			t.Errorf("state %q written", state)
		}
	}

	t.Run("judged_by has its closed list", func(t *testing.T) {
		for number, judge := range []string{"none", "healthcheck", "probes", "stable"} {
			exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, snapshot, judged_by, actor_kind, requested_at)
				VALUES (?, 'svc_b', ?, 'superseded', '{}', ?, 'operator', 1)`, "rel_judge_"+judge, 10+number, judge)
		}
		if _, err := db.sql.Exec(`INSERT INTO service_releases (id, service_id, number, state, snapshot, judged_by, actor_kind, requested_at)
			VALUES ('rel_agent', 'svc_b', 20, 'superseded', '{}', 'agent', 'operator', 1)`); err == nil {
			t.Fatal("judged_by « agent » written")
		}
	})
}

// D2 §5 : une active et une pending au plus par service, le rang unique par
// service et jamais nul ; un autre service a les siens.
func TestServiceReleases_OneActiveAndOnePendingPerService(t *testing.T) {
	db := releasesBench(t)
	mustInsertRelease(t, db, "svc_a", 1, "active")
	mustInsertRelease(t, db, "svc_a", 2, "pending")
	mustInsertRelease(t, db, "svc_b", 1, "active")
	mustInsertRelease(t, db, "svc_b", 2, "pending")

	refused := []struct {
		name   string
		number int
		state  string
	}{
		{"a second active", 3, "active"},
		{"a second pending", 3, "pending"},
		{"a number taken", 1, "failed"},
		{"number zero", 0, "failed"},
		{"a negative number", -1, "failed"},
	}
	for _, c := range refused {
		if err := insertRelease(db, "svc_a", c.number, c.state); err == nil {
			t.Errorf("%s written", c.name)
		}
	}
	// Plusieurs anciennes et plusieurs en échec, elles, cohabitent.
	mustInsertRelease(t, db, "svc_a", 3, "superseded")
	mustInsertRelease(t, db, "svc_a", 4, "superseded")
	mustInsertRelease(t, db, "svc_a", 5, "failed")
	mustInsertRelease(t, db, "svc_a", 6, "failed")
}

// Une version part avec son service (CASCADE) et survit à son run (SET NULL) :
// la purge des runs à 90 jours ne l'emporte pas (R-D2-8).
func TestServiceReleases_FollowTheirServiceAndOutliveTheirRun(t *testing.T) {
	db := releasesBench(t)
	exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at)
		VALUES ('run_1', 'docker.deploy', 'vps-1', 'svc_a', 'succeeded', '', 9, 1, 'operator', 1)`)
	exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, snapshot, run_id, actor_kind, requested_at)
		VALUES ('rel_1', 'svc_a', 1, 'active', '{}', 'run_1', 'operator', 1)`)
	mustInsertRelease(t, db, "svc_b", 1, "active")

	exec(t, db, `DELETE FROM action_runs WHERE id = 'run_1'`)
	if got := text(t, db, `SELECT COALESCE(run_id, '') || '/' || state FROM service_releases WHERE id = 'rel_1'`); got != "/active" {
		t.Fatalf("after the run purge: %q", got)
	}

	exec(t, db, `DELETE FROM declared_services WHERE id = 'svc_b'`)
	if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = 'svc_b'`); n != 0 {
		t.Fatalf("%d releases left by a removed service", n)
	}
}

// R-D2-7 : à l'écriture d'une version, on garde les 50 dernières. Ne partent
// jamais l'active, celle vers laquelle elle reviendrait (la dernière ancienne
// active avant elle), une pending ou une awaiting_decision. Le rang ne se
// réutilise pas : la 51e porte 51.
func TestR_D2_7_TheFiftyFirstDropsTheOldestNeverTheActive(t *testing.T) {
	cases := []struct {
		name string
		// La version d'un rang, sinon failed.
		states  map[int]string
		dropped int
	}{
		{"the oldest goes", map[int]string{49: "superseded", 50: "active"}, 1},
		{"the active is the oldest", map[int]string{1: "active"}, 2},
		{"the one it would return to is the oldest", map[int]string{1: "superseded", 2: "active"}, 3},
		{"an older superseded still goes", map[int]string{1: "superseded", 2: "superseded", 3: "active"}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := releasesBench(t)
			for number := 1; number <= 50; number++ {
				state, set := c.states[number]
				if !set {
					state = "failed"
				}
				mustInsertRelease(t, db, "svc_a", number, state)
			}
			// L'autre service n'est pas touché par la purge de svc_a.
			for number := 1; number <= 3; number++ {
				mustInsertRelease(t, db, "svc_b", number, "failed")
			}

			writeNextRelease(t, db, "svc_a")

			if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = 'svc_a'`); n != 50 {
				t.Fatalf("%d releases kept, want 50", n)
			}
			if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = 'svc_a' AND number = ?`, c.dropped); n != 0 {
				t.Fatalf("release %d kept", c.dropped)
			}
			if got := text(t, db, `SELECT state FROM service_releases WHERE service_id = 'svc_a' AND number = 51`); got != "pending" {
				t.Fatalf("the new release is %q, want pending #51", got)
			}
			for number, state := range c.states {
				if number == c.dropped {
					continue
				}
				if got := text(t, db, `SELECT COALESCE(MAX(state), '') FROM service_releases WHERE service_id = 'svc_a' AND number = ?`, number); got != state {
					t.Errorf("release %d: %q, want %q kept", number, got, state)
				}
			}
			if n := count(t, db, `SELECT COUNT(*) FROM service_releases WHERE service_id = 'svc_b'`); n != 3 {
				t.Fatalf("the other service lost releases: %d", n)
			}
		})
	}
}

// La purge s'arrête à ce qu'elle a le droit d'effacer : la plus vieille qui
// n'est pas à garder part. Une awaiting_decision est close (abandoned) par
// le déploiement suivant dans sa transaction, avant la purge (T06-20) : elle
// n'est plus à garder et part la première ; l'active et celle vers laquelle
// elle reviendrait restent. La règle pure (jamais une awaiting_decision) est
// tenue par deploy.ReleasesToDrop.
func TestR_D2_7_NothingThatMustStayIsDropped(t *testing.T) {
	db := releasesBench(t)
	mustInsertRelease(t, db, "svc_a", 1, "awaiting_decision")
	mustInsertRelease(t, db, "svc_a", 2, "superseded")
	mustInsertRelease(t, db, "svc_a", 3, "active")
	for number := 4; number <= 50; number++ {
		mustInsertRelease(t, db, "svc_a", number, "failed")
	}

	writeNextRelease(t, db, "svc_a")

	kept := strings.Split(text(t, db, `SELECT group_concat(number || ':' || state) FROM (
		SELECT number, state FROM service_releases WHERE service_id = 'svc_a' AND number <= 4 ORDER BY number)`), ",")
	if strings.Join(kept, ",") != "2:superseded,3:active,4:failed" {
		t.Fatalf("kept %v: release 1, abandoned by the new deployment, goes first", kept)
	}
}

// R-D2-8 : le rapport tardif d'une montée se note sur sa version, une fois,
// et seulement sur une version que le serveur a close lui-même (coupée ou
// expirée). Une version close par l'agent, déjà notée, ou d'un autre état ne
// change pas.
func TestR_D2_8_ALateReportIsNotedOnceOnAReleaseTheServerClosed(t *testing.T) {
	ctx := context.Background()
	db := releasesBench(t)
	for index, release := range []struct{ state, reason string }{
		{"failed", action.ReasonTimeout}, {"failed", ""}, {"failed", "compose_failed"}, {"refused", ""}, {"active", ""},
	} {
		runID := fmt.Sprintf("run_%d", index+1)
		exec(t, db, `INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at)
			VALUES (?, 'docker.update', 'vps-1', 'svc_a', 'failed', '', 9, ?, 'operator', 1)`, runID, index+1)
		exec(t, db, `INSERT INTO service_releases (id, service_id, number, state, reason, snapshot, run_id, actor_kind, requested_at)
			VALUES (?, 'svc_a', ?, ?, ?, '{}', ?, 'operator', 1)`, "rel_"+runID, index+1, release.state, release.reason, runID)
	}
	want := map[string]bool{"run_1": true, "run_2": true, "run_3": false, "run_4": false, "run_5": false, "run_404": false}
	for runID, noted := range want {
		got, err := db.NoteLateReport(ctx, runID, "rolled_back_version")
		if err != nil || got != noted {
			t.Errorf("%s: noted %v, want %v (%v)", runID, got, noted, err)
		}
	}
	// Rejoué : déjà noté, rien ne change.
	if again, err := db.NoteLateReport(ctx, "run_1", "rollback_failed"); err != nil || again {
		t.Fatalf("a replayed late report was noted again (%v)", err)
	}
	got := text(t, db, `SELECT group_concat(reason, '/') FROM (SELECT reason FROM service_releases ORDER BY number)`)
	if got != "rolled_back_version/rolled_back_version/compose_failed//" {
		t.Fatalf("reasons %q", got)
	}
}

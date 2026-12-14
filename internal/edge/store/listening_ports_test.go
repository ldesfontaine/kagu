package store

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

func listeningBench(t *testing.T) *DB {
	t.Helper()
	db := openTestDB(t)
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-paris-1', 1)`)
	return db
}

func TestListeningPorts_CountConsecutiveReportsAndRestartAtZero(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	ssh := hostconn.Listener{Port: 22, Reach: hostconn.ReachAny, Account: "root"}
	dns := hostconn.Listener{Port: 53, Protocol: hostconn.ProtocolUDP, Reach: hostconn.ReachLoopback}

	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{ssh, dns}, time.Time{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{ssh}, time.Time{}, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	held, err := db.MachineListening(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Port != 22 || held[0].SeenCount != 2 || held[0].FirstSeen.Unix() != 100 || held[0].CollectedAt.Unix() != 200 {
		t.Fatalf("après deux relevés : %+v", held)
	}

	// Le port disparu repart de zéro quand il revient.
	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{ssh, dns}, time.Time{}, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	held, _ = db.MachineListening(ctx, "m1")
	if len(held) != 2 || held[1].Port != 53 || held[1].Over() != hostconn.ProtocolUDP || held[1].SeenCount != 1 || held[1].FirstSeen.Unix() != 300 || held[0].SeenCount != 3 {
		t.Fatalf("après le retour : %+v", held)
	}
}

// R-E2-3, E2 §6 : un rapport sans la clé « listening » (agent d'avant, table
// illisible) n'efface pas le relevé précédent : ses ports restent, et la lecture
// dit qu'ils ne sont plus observés. Un relevé vide, lui, est observé.
func TestR_E2_6_AReportWithoutPortsKeepsTheOldOnesAndSaysNotObserved(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	if observed, err := db.ListeningObserved(ctx, "m1"); err != nil || observed {
		t.Fatalf("aucun rapport reçu : observed = %v, %v", observed, err)
	}
	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}, time.Time{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if observed, _ := db.ListeningObserved(ctx, "m1"); !observed {
		t.Fatal("un relevé reçu est observé")
	}
	if err := db.RecordListening(ctx, "m1", nil, time.Time{}, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	if observed, _ := db.ListeningObserved(ctx, "m1"); observed {
		t.Error("un rapport sans la clé : les ports ne sont plus observés")
	}
	if held, _ := db.MachineListening(ctx, "m1"); len(held) != 1 || held[0].Port != 22 || held[0].CollectedAt.Unix() != 100 {
		t.Fatalf("le relevé précédent doit rester, daté de son relevé : %+v", held)
	}
	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{}, time.Time{}, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	if observed, _ := db.ListeningObserved(ctx, "m1"); !observed {
		t.Error("un relevé vide est observé : rien n'écoute")
	}
	if held, _ := db.MachineListening(ctx, "m1"); len(held) != 0 {
		t.Fatalf("un relevé vide remplace : %+v", held)
	}
}

// R-E2-3 : un rapport rejoué ou redit à la reconnexion porte la date de lecture
// que l'agent lui a donnée ; il ne compte pas deux fois. Une lecture neuve
// compte ; un agent qui ne date pas (zéro) compte chaque rapport.
func TestR_E2_3_AReplayedReportIsNotCountedTwice(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	ssh := []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}
	seenCount := func() int {
		held, err := db.MachineListening(ctx, "m1")
		if err != nil || len(held) != 1 {
			t.Fatalf("relevé : %+v, %v", held, err)
		}
		return held[0].SeenCount
	}
	read := time.Unix(1000, 5)
	for _, at := range []int64{100, 200, 300} {
		if err := db.RecordListening(ctx, "m1", ssh, read, time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if got := seenCount(); got != 1 {
		t.Fatalf("le même relevé redit deux fois : compte %d, attendu 1", got)
	}
	if err := db.RecordListening(ctx, "m1", ssh, time.Unix(1060, 0), time.Unix(400, 0)); err != nil {
		t.Fatal(err)
	}
	if got := seenCount(); got != 2 {
		t.Fatalf("une lecture neuve compte : %d, attendu 2", got)
	}
	for _, at := range []int64{500, 600} {
		if err := db.RecordListening(ctx, "m1", ssh, time.Time{}, time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if got := seenCount(); got != 4 {
		t.Fatalf("un agent qui ne date pas compte chaque rapport : %d, attendu 4", got)
	}
}

// Deux comptes sur le même port et la même portée : une seule ligne, sans
// refuser le relevé.
func TestListeningPorts_TwoAccountsOnOnePortKeepTheFirst(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	both := []hostconn.Listener{
		{Port: 80, Reach: hostconn.ReachAny, Account: "www"},
		{Port: 80, Reach: hostconn.ReachAny, Account: "root"},
	}
	if err := db.RecordListening(ctx, "m1", both, time.Time{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	held, _ := db.MachineListening(ctx, "m1")
	if len(held) != 1 || held[0].Account != "www" {
		t.Fatalf("lignes : %+v", held)
	}
}

// L'adresse d'écoute n'a pas de colonne, et les ports partent avec la machine.
func TestListeningPorts_NoAddressColumnAndGoWithTheMachine(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	rows, err := db.sql.QueryContext(ctx, `SELECT name FROM pragma_table_info('machine_listening_ports')`)
	if err != nil {
		t.Fatal(err)
	}
	names, err := collect(rows, func(row scanner) (string, error) {
		var name string
		return name, row.Scan(&name)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if name == "address" || name == "ip" || name == "host" {
			t.Errorf("colonne %q : l'adresse d'écoute n'est jamais gardée", name)
		}
	}
	if err := db.RecordListening(ctx, "m1", []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}, time.Time{}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteMachine(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM machine_listening_ports`); got != 0 {
		t.Errorf("%d ligne(s) survivent à la machine", got)
	}
}

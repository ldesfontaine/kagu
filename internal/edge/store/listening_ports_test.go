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

	if err := db.ReplaceListening(ctx, "m1", []hostconn.Listener{ssh, dns}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceListening(ctx, "m1", []hostconn.Listener{ssh}, time.Unix(200, 0)); err != nil {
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
	if err := db.ReplaceListening(ctx, "m1", []hostconn.Listener{ssh, dns}, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	held, _ = db.MachineListening(ctx, "m1")
	if len(held) != 2 || held[1].Port != 53 || held[1].Over() != hostconn.ProtocolUDP || held[1].SeenCount != 1 || held[1].FirstSeen.Unix() != 300 || held[0].SeenCount != 3 {
		t.Fatalf("après le retour : %+v", held)
	}
}

// Un relevé qui ne dit rien (agent d'avant, table illisible) n'est pas un
// relevé vide, mais dans les deux cas rien ne reste : « on ne sait pas » n'est
// pas gardé.
func TestListeningPorts_AReportWithoutPortsLeavesNothing(t *testing.T) {
	ctx := context.Background()
	db := listeningBench(t)
	if err := db.ReplaceListening(ctx, "m1", []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceListening(ctx, "m1", nil, time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}
	if held, _ := db.MachineListening(ctx, "m1"); len(held) != 0 {
		t.Fatalf("restent : %+v", held)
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
	if err := db.ReplaceListening(ctx, "m1", both, time.Unix(100, 0)); err != nil {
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
	if err := db.ReplaceListening(ctx, "m1", []hostconn.Listener{{Port: 22, Reach: hostconn.ReachAny}}, time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteMachine(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM machine_listening_ports`); got != 0 {
		t.Errorf("%d ligne(s) survivent à la machine", got)
	}
}

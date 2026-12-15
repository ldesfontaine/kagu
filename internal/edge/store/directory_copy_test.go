package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	osexec "os/exec"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

const (
	killedCopyDirectory = "KAGU_TEST_KILLED_COPY_DIRECTORY"
	killedExitCode      = 7
)

// copyOf prépare la copie « staging » de jiffy sur vps-1 : deux services avec
// chacun une adresse et une sonde en pause. second reprend le nom du premier :
// l'écriture du second est refusée, après que le premier a tout écrit.
func copyOf(second string) directory.EnvironmentCopy {
	at := time.Unix(1_800_000_000, 0)
	serviceOf := func(id, name string) directory.ServiceCopy {
		service := wordpressOn(id, "m1", "env_jiffy_copy")
		service.Name = name
		service.ComposeProject = "jiffy_" + name + "-staging"
		folder := "jiffy/" + name + "-staging"
		return directory.ServiceCopy{
			Service: service, Folder: folder,
			Addresses: []directory.Address{{
				ID: "adr_" + id, ServiceID: id, Host: id + ".example.org", Path: "/", Kind: directory.AddressRouted,
				NoIndex: true, CreatedAt: at,
			}},
			Probes: []probe.Probe{{
				ID: "probe_" + id, Name: name, Kind: probe.KindHTTP, Target: "https://" + id + ".example.org/", MachineID: "m1",
				ServiceID: id, Status: probe.StatusPaused, Interval: time.Minute, Timeout: 5 * time.Second,
				FailureThreshold: 3, RecoveryThreshold: 1, Method: "GET", CreatedAt: at,
			}},
		}
	}
	return directory.EnvironmentCopy{
		Environment: directory.Environment{ID: "env_jiffy_copy", ProjectID: "prj_jiffy", Name: "staging", CopiedFrom: "env_jiffy", CreatedAt: at, UpdatedAt: at},
		Services:    []directory.ServiceCopy{serviceOf("svc_one", "wordpress"), serviceOf("svc_two", second)},
		At:          at,
	}
}

func requireNoTraceOfTheCopy(t *testing.T, db *DB) {
	t.Helper()
	for table, query := range map[string]string{
		"environments":      `SELECT COUNT(*) FROM environments WHERE name = 'staging'`,
		"declared_services": `SELECT COUNT(*) FROM declared_services WHERE environment_id = 'env_jiffy_copy'`,
		"service_units":     `SELECT COUNT(*) FROM service_units WHERE service_id IN ('svc_one', 'svc_two')`,
		"service_addresses": `SELECT COUNT(*) FROM service_addresses`,
		"address_hosts":     `SELECT COUNT(*) FROM address_hosts`,
		"probes":            `SELECT COUNT(*) FROM probes`,
	} {
		if got := count(t, db, query); got != 0 {
			t.Errorf("%s : %d ligne(s) restent après une copie refusée", table, got)
		}
	}
}

// R-C2-7 : une copie est une transaction. Le second service est refusé après
// que le premier a tout écrit (unité, adresse, sonde) ; rien ne reste, pas
// même l'environnement.
func TestR_C2_7_ARefusedCopyLeavesNoRow(t *testing.T) {
	ctx := context.Background()
	db := environmentsBench(t)
	if err := db.CopyEnvironment(ctx, copyOf("wordpress")); !errors.Is(err, directory.ErrNameTaken) {
		t.Fatalf("copie dont le second service reprend le nom : %v", err)
	}
	requireNoTraceOfTheCopy(t, db)

	if err := db.CopyEnvironment(ctx, copyOf("another")); err != nil {
		t.Fatalf("copie sans conflit : %v", err)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM declared_services WHERE environment_id = 'env_jiffy_copy' AND mode = 'managed' AND life = 'declared'`); got != 2 {
		t.Errorf("services copiés gérés : %d", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM probes WHERE status = 'paused'`); got != 2 {
		t.Errorf("sondes en pause : %d", got)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM environments WHERE name = 'staging' AND copied_from = 'env_jiffy'`); got != 1 {
		t.Errorf("environnement copié : %d", got)
	}
}

// R-C2-7 : un processus tué pendant la copie ne laisse aucune ligne. Le
// processus fils écrit l'environnement et le premier service dans la
// transaction, puis meurt (exit) avant de la valider ; la base rouverte n'en
// garde rien.
func TestR_C2_7_AKilledCopyLeavesNoRow(t *testing.T) {
	if directoryPath := os.Getenv(killedCopyDirectory); directoryPath != "" {
		dieInTheMiddleOfACopy(t, directoryPath)
		return
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	db, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO machines (id, name, created_at) VALUES ('m1', 'vps-1', 1)`)
	exec(t, db, `INSERT INTO projects (id, name, created_at, updated_at) VALUES ('prj_jiffy', 'jiffy', 1, 1)`)
	exec(t, db, `INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES ('env_jiffy', 'prj_jiffy', 'production', 1, 1, 1)`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	child := osexec.Command(os.Args[0], "-test.run=^TestR_C2_7_AKilledCopyLeavesNoRow$")
	child.Env = append(os.Environ(), killedCopyDirectory+"="+root.Name())
	var exited *osexec.ExitError
	if err := child.Run(); !errors.As(err, &exited) || exited.ExitCode() != killedExitCode {
		t.Fatalf("le processus fils devait mourir en cours de copie (code %d) : %v", killedExitCode, err)
	}

	reopened, err := Open(context.Background(), root)
	if err != nil {
		t.Fatalf("rouvrir la base après la coupure : %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	requireNoTraceOfTheCopy(t, reopened)
	if got := count(t, reopened, `SELECT COUNT(*) FROM environments`); got != 1 {
		t.Errorf("environnements : %d, le principal seul attendu", got)
	}
}

// dieInTheMiddleOfACopy est le processus fils : il fait les écritures de la
// copie dans une transaction ouverte et sort sans la valider.
func dieInTheMiddleOfACopy(t *testing.T, directoryPath string) {
	root, err := os.OpenRoot(directoryPath)
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	copied := copyOf("another")
	_ = db.inTx(ctx, "killed copy", func(tx *sql.Tx) error {
		if err := insertNewEnvironment(ctx, tx, copied.Environment); err != nil {
			t.Fatal(err)
		}
		if err := writeServiceCopy(ctx, tx, copied.Services[0], copied.At); err != nil {
			t.Fatal(err)
		}
		os.Exit(killedExitCode)
		return nil
	})
}

package storetest

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/seal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
	"github.com/ldesfontaine/kagu/migrations"
)

// Open rend une base neuve dans un répertoire temporaire, avec une clé de
// chiffrement tirée pour l'occasion. Elle se ferme à la fin du test.
func Open(t testing.TB) *store.DB {
	t.Helper()
	_, db := OpenWithStateDir(t)
	return db
}

// OpenWithStateDir fait comme Open et rend aussi le répertoire d'état, pour
// les tests qui y lisent ou y écrivent des fichiers à côté de la base.
func OpenWithStateDir(t testing.TB) (*os.Root, *store.DB) {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if err := copyMigratedState(root); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	db.SetSealer(seal.Generate())
	// Enregistrée après celle du répertoire : la base se ferme la première.
	t.Cleanup(func() { _ = db.Close() })
	return root, db
}

// OpenBefore rend la base d'une version d'avant, montée comme sur une
// installation : les migrations dont le numéro précède first sont jouées
// seules, seed écrit son annuaire dans ce schéma, puis store.Open joue le
// reste, étapes Go comprises. Les étapes Go d'avant first ne sont pas jouées :
// elles ne trouveraient rien dans une base vide.
func OpenBefore(t testing.TB, first int, seed string) *store.DB {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	raw, err := sql.Open("sqlite", filepath.Join(root.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := playMigrationsBefore(raw, first); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(seed); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	db.SetSealer(seal.Generate())
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// playMigrationsBefore joue les fichiers NNN_sujet.sql de numéro inférieur à
// first, et les note comme store.Open le ferait.
func playMigrationsBefore(raw *sql.DB, first int) error {
	if _, err := raw.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrations.Files, ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		number, _, _ := strings.Cut(entry.Name(), "_")
		version, err := strconv.Atoi(number)
		if err != nil || version >= first {
			continue
		}
		content, err := migrations.Files.ReadFile(entry.Name())
		if err != nil {
			return err
		}
		if _, err := raw.Exec(string(content)); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if _, err := raw.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, 0)`, version); err != nil {
			return err
		}
	}
	return nil
}

// SealKey est la paire X25519 de tous les agents que les bancs enrôlent : le
// serveur y scelle le champ secret des ordres (R-D3-10), le test l'ouvre avec.
var SealKey = func() *ecdh.PrivateKey {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return key
}()

// OpenedOrder rend le corps tel que l'agent des bancs le lit : le champ secret
// scellé par le serveur, ouvert avec SealKey.
func OpenedOrder(body agentwire.OrderBody) (agentwire.OrderBody, error) {
	if len(body.Secret) == 0 {
		return body, nil
	}
	opened, err := agentwire.OpenSecret(SealKey.Bytes(), body.Secret)
	body.Secret = opened
	return body, err
}

// Rejouer toutes les migrations coûte un quart de seconde, à chaque test :
// elles sont jouées une fois par processus, et chaque test part d'une copie.
// store.Open rejoue ce qui manque, donc une migration nouvelle reste couverte.
var (
	templateOnce  sync.Once
	templateFiles map[string][]byte
	templateErr   error
)

func copyMigratedState(destination *os.Root) error {
	templateOnce.Do(func() { templateFiles, templateErr = migrateTemplate() })
	if templateErr != nil {
		return templateErr
	}
	for name, content := range templateFiles {
		if err := destination.WriteFile(name, content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// migrateTemplate rend les fichiers d'une base migrée. La fermer vide son
// journal -wal dans le fichier de la base.
func migrateTemplate() (map[string][]byte, error) {
	dir, err := os.MkdirTemp("", "storetest-template-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	db, err := store.Open(context.Background(), root)
	if err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, entry := range entries {
		content, err := root.ReadFile(entry.Name())
		if err != nil {
			return nil, err
		}
		files[entry.Name()] = content
	}
	return files, nil
}

// SaveLocalMachine inscrit la machine Kagu et son agent par la base
// seule, sans le service des machines : un jeton écrit puis consommé sous
// LocalID, comme le fait l'enrôlement de l'agent qui tourne sur la machine
// du serveur.
func SaveLocalMachine(t testing.TB, db *store.DB, at time.Time) {
	t.Helper()
	ctx := context.Background()
	cleartext, token, err := machine.NewToken(brand.LocalMachineName, "")
	if err != nil {
		t.Fatal(err)
	}
	token.CreatedAt, token.ExpiresAt = at, at.Add(machine.TokenLifetime)
	if err := db.InsertToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	local := machine.Machine{ID: machine.LocalID, Hostname: localHostname, CreatedAt: at}
	agent := machine.Agent{ID: localAgentID, PublicKey: public, SealPublicKey: SealKey.PublicKey().Bytes(), Version: "v0.0.1", EnrolledAt: at}
	if _, err := db.Enroll(ctx, ident.HashToken(cleartext), local, agent, at); err != nil {
		t.Fatal(err)
	}
}

// Ce que les rendus figés voient de la machine Kagu.
const (
	localHostname = brand.ID + "-host"
	localAgentID  = "agt_0000000000000001"
	// LocalFingerprint est l'empreinte que les tests donnent à la machine du
	// serveur : l'agent qui la présente s'enrôle sous LocalID.
	LocalFingerprint = "test-server-host"
)

// InsertProbe écrit une sonde directement en base, sans les règles du
// composant : celle qu'une base ancienne garde d'avant un refus nouveau. La
// définition est complétée, la sonde naît « Nouvelle ».
func InsertProbe(t testing.TB, db *store.DB, id string, definition probe.Definition, at time.Time) probe.Probe {
	t.Helper()
	definition = definition.Complete()
	item := probe.Probe{
		ID: id, Name: definition.Name, Kind: definition.Kind, Target: definition.Target,
		MachineID: definition.MachineID, ServiceID: definition.ServiceID, Status: probe.StatusNew,
		Interval: definition.Interval, Timeout: definition.Timeout,
		FailureThreshold: definition.FailureThreshold, RecoveryThreshold: definition.RecoveryThreshold,
		Method: definition.Method, ExpectedStatus: definition.ExpectedStatus, ExpectedBody: definition.ExpectedBody,
		FollowRedirects: definition.FollowRedirects, TLS: definition.TLS, CreatedAt: at,
	}
	if err := db.InsertProbe(context.Background(), item); err != nil {
		t.Fatal(err)
	}
	return item
}

// PublishedProject écrit un projet publié directement en base, nommé par son
// adresse /statut/<slug> ; rend son identifiant. Un composant naît sur un
// projet : les bancs qui en créent un commencent par lui. Le même slug rend le
// projet déjà écrit.
func PublishedProject(t testing.TB, db *store.DB, slug string) string {
	t.Helper()
	ctx := context.Background()
	projects, err := db.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, found := range projects {
		if found.Publication.Slug == slug {
			return found.ID
		}
	}
	at := time.Unix(1, 0)
	project := directory.Project{
		ID: directory.ProjectPrefix + slug, Name: slug, CreatedAt: at, UpdatedAt: at,
		Publication: directory.Publication{Slug: slug, PublishedAt: at},
	}
	if err := db.InsertProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	return project.ID
}

// EnsureLocalMachine enrôle l'agent de la machine Kagu par le service
// des machines, comme en vrai : un jeton, puis un agent qui arrive par la
// socket des agents locaux avec l'empreinte de la machine du serveur, et
// prend LocalID.
func EnsureLocalMachine(t testing.TB, machines *machine.Service) machine.Machine {
	t.Helper()
	ctx := context.Background()
	machines.SetServerHost(LocalFingerprint, localHostname)
	cleartext, _, err := machines.CreateToken(ctx, brand.LocalMachineName, machine.RoleGeneric, nil)
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := machine.NewID()
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := machines.Enroll(ctx, machine.Enrollment{
		MachineID: id, PublicKey: public, SealPublicKey: SealKey.PublicKey().Bytes(), Token: cleartext, HostFingerprint: LocalFingerprint, ViaLocalSocket: true,
		Hostname: localHostname, Address: "10.8.0.1", OS: "Debian 12", Arch: "amd64", AgentVersion: "v0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return enrolled
}

// EnrollMachine enrôle une machine distante sous l'id et le nom donnés, par
// un vrai jeton et une clé tirée pour l'occasion. Le service fournit
// l'horloge du test, l'id est fixe pour que les rendus restent figés.
func EnrollMachine(t testing.TB, machines *machine.Service, id, name string) machine.Machine {
	t.Helper()
	enrolled, _ := EnrollMachineWithKey(t, machines, id, name)
	return enrolled
}

// AnnounceKinds note que l'agent annonce les genres de ce binaire, comme le
// client à l'ouverture de son flux : un banc qui le connecte sans flux le pose,
// sans quoi aucun ordre ne lui est signé (R-B2-8).
func AnnounceKinds(t testing.TB, machines *machine.Service, agentID string) {
	t.Helper()
	if err := machines.NoteOrderKinds(context.Background(), agentID, agentwire.AnnouncedKinds().Format()); err != nil {
		t.Fatal(err)
	}
}

// EnrollMachineWithKey fait comme EnrollMachine et rend aussi la clé
// privée, pour les tests qui signent comme l'agent.
func EnrollMachineWithKey(t testing.TB, machines *machine.Service, id, name string) (machine.Machine, ed25519.PrivateKey) {
	t.Helper()
	ctx := context.Background()
	cleartext, _, err := machines.CreateToken(ctx, name, machine.RoleGeneric, nil)
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := machines.Enroll(ctx, machine.Enrollment{
		MachineID: id, PublicKey: public, SealPublicKey: SealKey.PublicKey().Bytes(), Token: cleartext,
		Hostname: name, Address: "203.0.113.114", OS: "Debian 12", Arch: "amd64", AgentVersion: "v0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return enrolled, private
}

// InsertAddress écrit une adresse checked directement en base, sans verbe ni
// règle de composant ; rend son identifiant. Le chemin vaut « / ».
func InsertAddress(t testing.TB, db *store.DB, serviceID, host string) string {
	t.Helper()
	suffix, err := ident.New()
	if err != nil {
		t.Fatal(err)
	}
	address := directory.Address{
		ID: directory.AddressPrefix + suffix, ServiceID: serviceID, Host: host,
		Path: directory.DefaultAddressPath, Kind: directory.AddressChecked, CreatedAt: time.Unix(1, 0),
	}
	if err := db.InsertAddress(context.Background(), address); err != nil {
		t.Fatal(err)
	}
	return address.ID
}

// SetLegacyPublicURL écrit la public_url d'un service par une seconde
// connexion à la base du répertoire d'état : celle qu'une base d'avant la 065
// garde encore, que plus aucune écriture du composant ne pose.
func SetLegacyPublicURL(t testing.TB, state *os.Root, serviceID, publicURL string) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`UPDATE declared_services SET public_url = ? WHERE id = ?`, publicURL, serviceID); err != nil {
		t.Fatal(err)
	}
}

// FailDeclarationWrites fait échouer toute réécriture d'une déclaration
// (declared_services), par un déclencheur posé d'une seconde connexion :
// l'échec injecté d'une écriture qui doit partager sa transaction.
func FailDeclarationWrites(t testing.TB, state *os.Root) {
	t.Helper()
	raw, err := sql.Open("sqlite", filepath.Join(state.Name(), brand.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`CREATE TRIGGER fail_declaration_writes BEFORE UPDATE ON declared_services
		BEGIN SELECT RAISE(ABORT, 'injected declaration write failure'); END`); err != nil {
		t.Fatal(err)
	}
}

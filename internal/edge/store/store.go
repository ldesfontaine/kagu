package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pilote SQLite pur Go, enregistré sous le nom "sqlite"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/view/reader"
	"github.com/ldesfontaine/kagu/migrations"
)

// La base est le Reader que le serveur, la page de statut et le fichier de
// l'annuaire reçoivent : une méthode qui lui manque se voit à la compilation.
var _ reader.Reader = (*DB)(nil)

const (
	fileName      = brand.DatabaseFile
	busyTimeoutMs = 5000
)

type DB struct {
	sql *sql.DB
	// Chiffre les secrets qui entrent en base et les ouvre à la lecture ;
	// posé par SetSealer au démarrage.
	sealer Sealer
	// stateDir est le dossier de la base : les copies d'avant montée s'y
	// écrivent, une à la fois (upgradeCopy).
	stateDir    *os.Root
	upgradeCopy sync.Mutex
}

// Open crée ou ouvre la base sous le répertoire d'état, en WAL, et la met
// au niveau du schéma embarqué. SQLite veut un chemin, pas un descripteur :
// c'est le seul accès fichier qui ne passe pas par os.Root.
func Open(ctx context.Context, stateDir *os.Root) (*DB, error) {
	handle, err := openHandle(stateDir)
	if err != nil {
		return nil, err
	}
	db := &DB{sql: handle, stateDir: stateDir}
	if err := db.migrate(ctx); err != nil {
		_ = handle.Close()
		return nil, err
	}
	return db, nil
}

// OpenReadOnly ouvre la base existante sans rien y écrire : ni migration, ni
// création du fichier. Une vérification (audit verify) s'en sert, pour qu'un
// binaire neuf lancé pendant une montée ne migre pas la base sous le serveur
// ancien. Un schéma en retard sur le binaire se lit tel quel.
func OpenReadOnly(stateDir *os.Root) (*DB, error) {
	path := filepath.Join(stateDir.Name(), fileName)
	dsn := "file:" + path + "?" + url.Values{
		"mode": {"ro"},
		"_pragma": {
			"busy_timeout(" + strconv.Itoa(busyTimeoutMs) + ")",
			"query_only(ON)",
		},
	}.Encode()
	handle, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database read-only: %w", err)
	}
	if err := handle.Ping(); err != nil {
		_ = handle.Close()
		return nil, fmt.Errorf("open database read-only: %w", err)
	}
	return &DB{sql: handle, stateDir: stateDir}, nil
}

// openHandle ouvre la base sans y toucher : les tests s'en servent pour
// rejouer les anciennes migrations, ou poser un schéma de leur choix.
func openHandle(stateDir *os.Root) (*sql.DB, error) {
	path := filepath.Join(stateDir.Name(), fileName)
	dsn := "file:" + path + "?" + url.Values{
		"_pragma": {
			"journal_mode(WAL)",
			"busy_timeout(" + strconv.Itoa(busyTimeoutMs) + ")",
			"foreign_keys(ON)",
			// Une ligne effacée est écrasée, pas laissée lisible dans une
			// page libre. Coût : chaque suppression écrit ses pages.
			"secure_delete(ON)",
		},
		// Une transaction prend le verrou d'écriture dès son début : deux
		// écrivains ne se découvrent jamais au COMMIT.
		"_txlock": {"immediate"},
	}.Encode()
	handle, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	return handle, nil
}

// Compact réécrit la base sans page libre, puis vide le journal -wal dans le
// fichier : une valeur effacée avant ne survit dans aucun des deux.
func (db *DB) Compact(ctx context.Context) error {
	if _, err := db.sql.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum database: %w", err)
	}
	var busy, logFrames, checkpointed int
	if err := db.sql.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("checkpoint database: %w", err)
	}
	if busy != 0 {
		return errors.New("checkpoint database: a reader keeps the log busy")
	}
	return nil
}

func (db *DB) Close() error {
	return db.sql.Close()
}

// migrate applique dans l'ordre les fichiers SQL non encore notés dans
// schema_migrations, chacun dans sa transaction. Une base qui note une
// version que le binaire n'embarque pas est refusée : elle vient d'un binaire
// plus récent, ou d'avant le schéma unique, et la monter la corromprait.
func (db *DB) migrate(ctx context.Context) error {
	names, err := migrationFiles()
	if err != nil {
		return err
	}
	if _, err := db.sql.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`,
	); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return err
	}
	if err := refuseUnknownVersions(applied, names); err != nil {
		return err
	}
	for _, name := range names {
		version := migrationVersion(name)
		if applied[version] {
			continue
		}
		if err := db.apply(ctx, name, version); err != nil {
			return err
		}
	}
	return nil
}

// ErrUnknownSchema : la base porte une migration que ce binaire ne connaît pas.
var ErrUnknownSchema = errors.New("store: database schema is unknown to this binary")

func refuseUnknownVersions(applied map[int]bool, names []string) error {
	known := map[int]bool{}
	for _, name := range names {
		known[migrationVersion(name)] = true
	}
	for version := range applied {
		if !known[version] {
			return fmt.Errorf("%w: migration %03d is recorded but not embedded; as root, %s upgrade --resume finishes or rolls back the upgrade, or start from an empty state directory", ErrUnknownSchema, version, brand.Command)
		}
	}
	return nil
}

func (db *DB) appliedVersions(ctx context.Context) (map[int]bool, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	applied := map[int]bool{}
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		applied[version] = true
	}
	return applied, rows.Err()
}

func (db *DB) apply(ctx context.Context, name string, version int) error {
	content, err := fs.ReadFile(migrationSource, name)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", name, err)
	}
	return db.applyContent(ctx, name, version, string(content))
}

// applyContent joue une migration hors clés étrangères, puis les vérifie
// avant de valider. Reconstruire une table que d'autres référencent, selon
// la procédure de SQLite, ne se fait pas clés étrangères en marche : le
// DROP TABLE viderait par cascade l'historique des tables qui en dépendent.
// Le pragma n'a aucun effet dans une transaction : il se pose sur une
// connexion à part, avant le BEGIN, et se remet avant de la rendre au pool.
// Une clé étrangère violée après coup annule tout : la migration est faite en
// entier ou pas du tout.
func (db *DB) applyContent(ctx context.Context, name string, version int, content string) (err error) {
	conn, err := db.sql.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect for migration %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, giveBack(conn)) }()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign keys for migration %s: %w", name, err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, content); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	if step := migrationSteps[version]; step != nil {
		if err := step(ctx, tx); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
	}
	if err := checkForeignKeys(ctx, tx); err != nil {
		return fmt.Errorf("migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, time.Now().Unix(),
	); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", name, err)
	}
	return nil
}

// migrationSteps : ce qu'une migration fait en Go après son SQL, dans la même
// transaction. Une règle qui vit dans un composant ne se recopie pas en SQL.
var migrationSteps = map[int]func(ctx context.Context, tx *sql.Tx) error{
	50:                    rejudgeReportedFields,
	61:                    placeFormerMemberships,
	62:                    manageDeployedServices,
	69:                    openActiveReleases,
	addressesMigration:    addressesFromPublicURLs,
	addressHostsMigration: addressHostsFromAddresses,
	releaseLabelMigration: labelReleases,
}

// checkForeignKeys refuse une base où une clé étrangère pend : la première
// ligne rendue suffit, avec la table et la clé dans l'erreur.
func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("check foreign keys: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err()
	}
	var table, parent string
	var rowID sql.NullInt64
	var key int
	if err := rows.Scan(&table, &rowID, &parent, &key); err != nil {
		return fmt.Errorf("read foreign key violation: %w", err)
	}
	return fmt.Errorf("foreign key violated: table %s, row %d, references %s (key %d)", table, rowID.Int64, parent, key)
}

// giveBack remet les clés étrangères en marche avant de rendre la connexion
// au pool : une connexion sans elles ne doit jamais servir à autre chose. Si
// la remise échoue, la connexion est jetée plutôt que rendue. La transaction
// est déjà finie quand le defer s'exécute, sinon le pragma serait sans effet.
func giveBack(conn *sql.Conn) error {
	reset := context.WithoutCancel(context.Background())
	_, err := conn.ExecContext(reset, `PRAGMA foreign_keys = ON`)
	if err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
		return fmt.Errorf("enable foreign keys again: %w", err)
	}
	return conn.Close()
}

// migrationSource est le schéma embarqué ; seul un test le remplace.
var migrationSource fs.FS = migrations.Files

// Les fichiers s'appellent NNN_sujet.sql ; le numéro fait l'ordre. Deux
// fichiers au même numéro sont refusés : la base n'en noterait qu'un.
func migrationFiles() ([]string, error) {
	entries, err := fs.ReadDir(migrationSource, ".")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if migrationVersion(names[i]) == migrationVersion(names[i-1]) {
			return nil, fmt.Errorf("migrations %s and %s share the number %03d", names[i-1], names[i], migrationVersion(names[i]))
		}
	}
	return names, nil
}

func migrationVersion(name string) int {
	number, _, _ := strings.Cut(name, "_")
	version, err := strconv.Atoi(number)
	if err != nil {
		return 0
	}
	return version
}

// AppliedVersions liste les migrations jouées, pour les tests et le journal.
func (db *DB) AppliedVersions(ctx context.Context) ([]int, error) {
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return nil, err
	}
	versions := make([]int, 0, len(applied))
	for version := range applied {
		versions = append(versions, version)
	}
	sort.Ints(versions)
	return versions, nil
}

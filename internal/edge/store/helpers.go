package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// scanner est satisfait par *sql.Row et *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// querier est satisfait par *sql.DB et *sql.Tx : de quoi lire.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// execer est satisfait par *sql.DB et *sql.Tx : de quoi écrire.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// inTx ouvre une transaction, la confie à write et la valide ; what nomme
// l'opération dans les erreurs (« begin what », « commit what »). Si write
// échoue, la transaction est annulée.
func (db *DB) inTx(ctx context.Context, what string, write func(tx *sql.Tx) error) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s: %w", what, err)
	}
	defer tx.Rollback()

	if err := write(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s: %w", what, err)
	}
	return nil
}

// inReadTx ouvre une transaction en lecture seule : toutes les lectures de read
// voient le même état de la base, même si un écrivain passe entre deux.
func (db *DB) inReadTx(ctx context.Context, what string, read func(tx *sql.Tx) error) error {
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin %s: %w", what, err)
	}
	defer tx.Rollback()
	return read(tx)
}

// collect lit toutes les lignes de rows avec scan et ferme rows. Sans ligne,
// la liste est vide, jamais nil : une seule forme pour tout le store.
func collect[T any](rows *sql.Rows, scan func(scanner) (T, error)) ([]T, error) {
	defer rows.Close()
	list := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}

// notFoundIfNoRow rend notFound quand aucune ligne n'a été touchée ; plusieurs
// lignes ne sont pas une erreur.
func notFoundIfNoRow(result sql.Result, notFound error) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return notFound
	}
	return nil
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Unix()
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Le pilote ne typpe pas ses erreurs : le code SQLite est dans le message.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var target interface{ Code() int }
	if errors.As(err, &target) {
		return target.Code() == 2067 || target.Code() == 1555
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableMillis(d *time.Duration) any {
	if d == nil {
		return nil
	}
	return d.Milliseconds()
}

func timeOf(value sql.NullInt64) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return time.Unix(value.Int64, 0)
}

func intPointer(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	i := int(value.Int64)
	return &i
}

func durationPointer(millis sql.NullInt64) *time.Duration {
	if !millis.Valid {
		return nil
	}
	d := time.Duration(millis.Int64) * time.Millisecond
	return &d
}

// pairs lit une requête de deux colonnes de texte en table : la première est
// la clé, la seconde sa valeur.
func (db *DB) pairs(ctx context.Context, what, query string) (map[string]string, error) {
	rows, err := db.sql.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, rows.Err()
}

// readMachineSnapshot rend le relevé d'une machine par la lecture read de son
// relevé ; machine.ErrNotFound si la machine n'existe pas.
func readMachineSnapshot[S any](ctx context.Context, db *DB, machineID string, read func(ctx context.Context, where string, args ...any) ([]S, error)) (S, error) {
	var none S
	var exists int
	err := db.sql.QueryRowContext(ctx, `SELECT 1 FROM machines WHERE id = ?`, machineID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return none, machine.ErrNotFound
	}
	if err != nil {
		return none, fmt.Errorf("get machine %s: %w", machineID, err)
	}
	snapshots, err := read(ctx, `WHERE m.id = ?`, machineID)
	if err != nil {
		return none, err
	}
	return snapshots[0], nil
}

// readSnapshots lit les machines choisies par where (une clause constante de
// ce fichier) avec leur dernier relevé : head est le SELECT du relevé, écrit en
// clair par son fichier. readParts lit ensuite les parties du relevé de ces
// machines, que setParts pose sur chaque relevé. label nomme le relevé dans
// les erreurs.
func readSnapshots[S, P any](ctx context.Context, db *DB, label, head, table, where string, args []any,
	scan func(scanner) (S, error),
	readParts func(ctx context.Context, where string, args ...any) (map[string][]P, error),
	setParts func(*S, map[string][]P)) ([]S, error) {
	query := head + ` FROM machines m LEFT JOIN ` + table + ` r ON r.machine_id = m.id ` + where + ` ORDER BY m.name, m.id` // #nosec G202 -- where et table sont des constantes du store.
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list %s reports: %w", label, err)
	}
	snapshots, err := collect(rows, scan)
	if err != nil {
		return nil, fmt.Errorf("scan %s reports: %w", label, err)
	}
	byMachine, err := readParts(ctx, where, args...)
	if err != nil {
		return nil, err
	}
	for index := range snapshots {
		setParts(&snapshots[index], byMachine)
	}
	return snapshots, nil
}

// partsOf rend les parties d'une machine ; jamais nil, une machine sans partie
// en rend une liste vide.
func partsOf[P any](byMachine map[string][]P, machineID string) []P {
	if parts := byMachine[machineID]; parts != nil {
		return parts
	}
	return []P{}
}

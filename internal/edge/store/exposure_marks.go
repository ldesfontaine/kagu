package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

// ExpectedPorts rend les ports que l'opérateur dit attendre sur la machine,
// par port puis protocole.
func (db *DB) ExpectedPorts(ctx context.Context, machineID string) ([]exposure.Expected, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT machine_id, port, protocol, note, created_by, created_at
		FROM expected_ports WHERE machine_id = ? ORDER BY port, protocol`, machineID)
	if err != nil {
		return nil, fmt.Errorf("read expected ports: %w", err)
	}
	return collect(rows, scanExpected)
}

func scanExpected(row scanner) (exposure.Expected, error) {
	var (
		mark     exposure.Expected
		protocol string
		created  int64
	)
	if err := row.Scan(&mark.MachineID, &mark.Port, &protocol, &mark.Note, &mark.CreatedBy, &created); err != nil {
		return exposure.Expected{}, fmt.Errorf("scan expected port: %w", err)
	}
	mark.Protocol, mark.CreatedAt = hostconn.Protocol(protocol), time.Unix(created, 0).UTC()
	return mark, nil
}

// MarkPortExpected écrit le port attendu ; le marquer deux fois remplace la
// note et garde la première date.
func (db *DB) MarkPortExpected(ctx context.Context, mark exposure.Expected) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO expected_ports (machine_id, port, protocol, note, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (machine_id, port, protocol) DO UPDATE SET note = excluded.note`,
		mark.MachineID, mark.Port, string(mark.Protocol), mark.Note, mark.CreatedBy, mark.CreatedAt.Unix())
	if err != nil {
		return fmt.Errorf("mark port expected: %w", err)
	}
	return nil
}

// UnmarkPortExpected retire le port attendu ; exposure.ErrNotMarked s'il ne
// l'était pas.
func (db *DB) UnmarkPortExpected(ctx context.Context, machineID string, port int, protocol hostconn.Protocol) error {
	result, err := db.sql.ExecContext(ctx,
		`DELETE FROM expected_ports WHERE machine_id = ? AND port = ? AND protocol = ?`, machineID, port, string(protocol))
	return deletedOne(result, err, "unmark port expected")
}

// KnownKeys rend les clés que l'opérateur reconnaît, par empreinte.
func (db *DB) KnownKeys(ctx context.Context) ([]exposure.KnownKey, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT fingerprint, label, created_by, created_at FROM known_ssh_keys ORDER BY fingerprint`)
	if err != nil {
		return nil, fmt.Errorf("read known ssh keys: %w", err)
	}
	return collect(rows, scanKnownKey)
}

func scanKnownKey(row scanner) (exposure.KnownKey, error) {
	var (
		key     exposure.KnownKey
		created int64
	)
	if err := row.Scan(&key.Fingerprint, &key.Label, &key.CreatedBy, &created); err != nil {
		return exposure.KnownKey{}, fmt.Errorf("scan known ssh key: %w", err)
	}
	key.CreatedAt = time.Unix(created, 0).UTC()
	return key, nil
}

// RecogniseKey écrit la clé reconnue ; la reconnaître deux fois remplace son
// nom et garde la première date.
func (db *DB) RecogniseKey(ctx context.Context, key exposure.KnownKey) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO known_ssh_keys (fingerprint, label, created_by, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (fingerprint) DO UPDATE SET label = excluded.label`,
		key.Fingerprint, key.Label, key.CreatedBy, key.CreatedAt.Unix())
	if err != nil {
		return fmt.Errorf("recognise ssh key: %w", err)
	}
	return nil
}

// ForgetKey retire la clé de la liste ; exposure.ErrNotMarked si elle n'y
// était pas.
func (db *DB) ForgetKey(ctx context.Context, fingerprint string) error {
	result, err := db.sql.ExecContext(ctx, `DELETE FROM known_ssh_keys WHERE fingerprint = ?`, fingerprint)
	return deletedOne(result, err, "forget ssh key")
}

// deletedOne : la suppression a touché une ligne, sinon la marque n'existait pas.
func deletedOne(result sql.Result, err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	removed, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if removed == 0 {
		return exposure.ErrNotMarked
	}
	return nil
}

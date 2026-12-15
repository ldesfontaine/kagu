package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// insertLogCaptures écrit les captures d'un service dans la transaction de
// l'appelant, puis ne garde que MaxCapturesPerUnit par unité et
// MaxCapturesPerService par service (le nom d'unité est choisi par l'agent :
// la borne par unité seule ne borne pas le service). Un service effacé entre-temps n'écrit rien : la capture n'a plus d'objet.
func insertLogCaptures(ctx context.Context, tx *sql.Tx, serviceID, machineID string, captures []agentwire.LogCapture) error {
	for _, capture := range captures {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO service_log_captures (service_id, machine_id, unit, reason, captured_at, lines, truncated, masking, stripped)
			SELECT id, machine_id, ?, ?, ?, ?, ?, ?, ? FROM declared_services WHERE id = ? AND machine_id = ?`,
			capture.Unit, capture.Reason, capture.CapturedAt, strings.Join(capture.Lines, "\n"), capture.Truncated, capture.Masking, capture.Stripped,
			serviceID, machineID)
		if err != nil {
			return fmt.Errorf("insert log capture: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM service_log_captures WHERE service_id = ? AND unit = ? AND id NOT IN (
				SELECT id FROM service_log_captures WHERE service_id = ? AND unit = ?
				ORDER BY captured_at DESC, id DESC LIMIT ?)`,
			serviceID, capture.Unit, serviceID, capture.Unit, agentwire.MaxCapturesPerUnit)
		if err != nil {
			return fmt.Errorf("trim log captures: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM service_log_captures WHERE service_id = ? AND id NOT IN (
				SELECT id FROM service_log_captures WHERE service_id = ?
				ORDER BY captured_at DESC, id DESC LIMIT ?)`,
			serviceID, serviceID, agentwire.MaxCapturesPerService)
		if err != nil {
			return fmt.Errorf("trim log captures of service: %w", err)
		}
	}
	return nil
}

// InsertLogCaptures écrit les captures que le signal d'une machine apporte
// pour un de ses services.
func (db *DB) InsertLogCaptures(ctx context.Context, machineID string, captures []agentwire.LogCaptureOf) error {
	return db.inTx(ctx, "insert log captures", func(tx *sql.Tx) error {
		for _, capture := range captures {
			if err := insertLogCaptures(ctx, tx, capture.ServiceID, machineID, []agentwire.LogCapture{capture.LogCapture}); err != nil {
				return err
			}
		}
		return nil
	})
}

// PurgeLogCaptures retire les captures d'avant before.
func (db *DB) PurgeLogCaptures(ctx context.Context, before time.Time) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM service_log_captures WHERE captured_at < ?`, before.Unix()); err != nil {
		return fmt.Errorf("purge log captures: %w", err)
	}
	return nil
}

// ListLogCaptures rend les captures d'un service, de la plus récente à la plus
// ancienne.
func (db *DB) ListLogCaptures(ctx context.Context, serviceID string) ([]agentwire.LogCapture, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT unit, reason, captured_at, lines, truncated, masking, stripped FROM service_log_captures
		WHERE service_id = ? ORDER BY captured_at DESC, id DESC`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list log captures: %w", err)
	}
	return collect(rows, scanLogCapture)
}

func scanLogCapture(row scanner) (agentwire.LogCapture, error) {
	var capture agentwire.LogCapture
	var lines string
	if err := row.Scan(&capture.Unit, &capture.Reason, &capture.CapturedAt, &lines, &capture.Truncated, &capture.Masking, &capture.Stripped); err != nil {
		return agentwire.LogCapture{}, err
	}
	capture.Lines = strings.Split(lines, "\n")
	return capture, nil
}

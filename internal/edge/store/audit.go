package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

var _ audit.Store = (*DB)(nil)

// InsertAuditEvent ajoute une ligne au journal ; rien ne la modifie ensuite.
// Elle réserve dans la même transaction une livraison par canal qui reçoit
// le journal : une coupure ne laisse jamais un événement sans ses envois.
func (db *DB) InsertAuditEvent(ctx context.Context, event audit.Event) (int64, error) {
	var id int64
	err := db.inTx(ctx, "insert audit event", func(tx *sql.Tx) error {
		var err error
		id, err = insertAuditEventTx(ctx, tx, event)
		return err
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// insertAuditEventTx écrit la ligne et ses livraisons. Le parent de la chaîne
// se lit ici, dans la transaction qui prend le verrou d'écriture (_txlock) :
// deux lignes simultanées ne partagent jamais un parent.
func insertAuditEventTx(ctx context.Context, tx *sql.Tx, event audit.Event) (int64, error) {
	details, err := encodeAuditDetails(event.Details)
	if err != nil {
		return 0, err
	}
	var prevHash string
	err = tx.QueryRowContext(ctx, `SELECT hash FROM audit_events WHERE hash IS NOT NULL ORDER BY id DESC LIMIT 1`).Scan(&prevHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read audit chain head: %w", err)
	}
	hash := audit.ChainHash(prevHash, audit.ChainFields{
		At: event.At.Unix(), ActorKind: string(event.Actor.Kind), ActorName: event.Actor.Name, ActorLabel: event.Actor.Label,
		Action: string(event.Action), ObjectKind: string(event.ObjectKind), ObjectID: event.ObjectID, ObjectName: event.ObjectName,
		Details: details,
	})
	result, err := tx.ExecContext(ctx, `
		INSERT INTO audit_events (at, actor_kind, actor_name, actor_label, action, object_kind, object_id, object_name, details, apply_id, prev_hash, hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.At.Unix(), string(event.Actor.Kind), event.Actor.Name, nullableString(event.Actor.Label), string(event.Action),
		string(event.ObjectKind), event.ObjectID, event.ObjectName, details, nullableString(event.ApplyID), prevHash, hash)
	if err != nil {
		return 0, fmt.Errorf("insert audit event: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read audit event id: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_deliveries (audit_id, channel_id, status, attempts, reason, code, created_at, updated_at)
		SELECT ?, id, 'pending', 0, '', 0, ?, ?
		FROM alert_channels WHERE enabled = 1 AND receives_audit = 1`,
		id, event.At.Unix(), event.At.Unix())
	if err != nil {
		return 0, fmt.Errorf("reserve audit deliveries: %w", err)
	}
	return id, nil
}

const auditEventColumns = `id, at, actor_kind, actor_name, actor_label, action, object_kind, object_id, object_name, details, apply_id`

// ListAuditEvents rend une page du journal, du plus récent au plus ancien.
func (db *DB) ListAuditEvents(ctx context.Context, query audit.Query) ([]audit.Event, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT `+auditEventColumns+`
		FROM audit_events
		WHERE (? = 0 OR id < ?)
		  AND (? = '' OR object_kind = ?)
		  AND (? = '' OR object_id = ?)
		  AND (? = '' OR actor_kind = ?)
		  AND (? = '' OR actor_name = ?)
		  AND (? = '' OR action <> ?)
		  AND (? = '' OR instr(lower(COALESCE(actor_label, '')), lower(?)) > 0
		       OR instr(lower(actor_name), lower(?)) > 0
		       OR instr(lower(COALESCE(json_extract(details, '$.on_behalf_of'), '')), lower(?)) > 0)
		ORDER BY id DESC
		LIMIT ?`,
		query.Before, query.Before,
		string(query.ObjectKind), string(query.ObjectKind),
		query.ObjectID, query.ObjectID,
		string(query.ActorKind), string(query.ActorKind),
		query.ActorName, query.ActorName,
		string(query.Except), string(query.Except),
		query.Actor, query.Actor, query.Actor, query.Actor,
		query.Limit)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	return collect(rows, scanAuditEvent)
}

// PurgeAuditEvents retire les lignes plus anciennes que before : la seule
// suppression du journal. Elle efface d'un seul tenant, depuis la plus
// ancienne jusqu'à la dernière qui a dépassé l'âge, pour que la chaîne perde
// seulement sa tête ; la ligne purge, écrite avant dans la même transaction,
// dit l'empreinte de la dernière effacée.
func (db *DB) PurgeAuditEvents(ctx context.Context, before time.Time, purge audit.Event) (int64, error) {
	var deleted int64
	err := db.inTx(ctx, "purge audit events", func(tx *sql.Tx) error {
		var lastID int64
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM audit_events WHERE at < ?`, before.Unix()).Scan(&lastID)
		if err != nil {
			return fmt.Errorf("find last purged audit event: %w", err)
		}
		if lastID == 0 {
			return nil
		}
		var lastHash sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT hash FROM audit_events WHERE id = ?`, lastID).Scan(&lastHash)
		if err != nil {
			return fmt.Errorf("read last purged audit hash: %w", err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE id <= ?`, lastID).Scan(&deleted); err != nil {
			return fmt.Errorf("count purged audit events: %w", err)
		}
		purge.Details = audit.Details{audit.PurgeLastHashDetail: lastHash.String, audit.PurgeCountDetail: strconv.FormatInt(deleted, 10)}
		if _, err := insertAuditEventTx(ctx, tx, purge); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM audit_events WHERE id <= ?`, lastID); err != nil {
			return fmt.Errorf("purge audit events: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// VerifyAuditChain relit la chaîne et rend le nombre de lignes vérifiées, ou
// *audit.ChainBreak à l'endroit où elle ne tient plus. Les ancres et les
// lignes se lisent dans une même transaction : une purge entre les deux ne
// doit pas faire croire à une rupture.
func (db *DB) VerifyAuditChain(ctx context.Context) (int, error) {
	return db.verifyAuditChain(ctx, func() {})
}

// verifyAuditChain appelle betweenReads entre la lecture des ancres et celle
// des lignes : les tests y glissent une purge.
func (db *DB) verifyAuditChain(ctx context.Context, betweenReads func()) (int, error) {
	checked := 0
	err := db.inReadTx(ctx, "verify audit chain", func(tx *sql.Tx) error {
		anchors, err := purgeAnchors(ctx, tx)
		if err != nil {
			return err
		}
		betweenReads()
		rows, err := tx.QueryContext(ctx, `
			SELECT id, at, actor_kind, actor_name, COALESCE(actor_label, ''), action, object_kind, object_id, object_name, details,
			       COALESCE(prev_hash, ''), COALESCE(hash, '')
			FROM audit_events ORDER BY id`)
		if err != nil {
			return fmt.Errorf("read audit chain: %w", err)
		}
		defer rows.Close()
		walker := audit.NewChainWalker(anchors)
		for rows.Next() {
			var row audit.ChainRow
			f := &row.Fields
			err := rows.Scan(&row.ID, &f.At, &f.ActorKind, &f.ActorName, &f.ActorLabel, &f.Action, &f.ObjectKind, &f.ObjectID,
				&f.ObjectName, &f.Details, &row.PrevHash, &row.Hash)
			if err != nil {
				return fmt.Errorf("scan audit chain: %w", err)
			}
			if broken := walker.Check(row); broken != nil {
				return broken
			}
			if row.Hash != "" {
				checked++
			}
		}
		return rows.Err()
	})
	return checked, err
}

// purgeAnchors rend les empreintes que les lignes audit.purge disent avoir
// effacées en dernier.
func purgeAnchors(ctx context.Context, q querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT COALESCE(json_extract(details, ?), '')
		FROM audit_events WHERE action = ?`, "$."+audit.PurgeLastHashDetail, string(audit.AuditPurge))
	if err != nil {
		return nil, fmt.Errorf("read audit purge anchors: %w", err)
	}
	return collect(rows, func(row scanner) (string, error) {
		var anchor string
		return anchor, row.Scan(&anchor)
	})
}

func scanAuditEvent(row scanner) (audit.Event, error) {
	var event audit.Event
	var at int64
	var actorKind, action, objectKind, details string
	var applyID, actorLabel sql.NullString
	err := row.Scan(&event.ID, &at, &actorKind, &event.Actor.Name, &actorLabel, &action, &objectKind,
		&event.ObjectID, &event.ObjectName, &details, &applyID)
	if err != nil {
		return audit.Event{}, fmt.Errorf("scan audit event: %w", err)
	}
	event.At = time.Unix(at, 0).UTC()
	event.Actor.Kind = audit.ActorKind(actorKind)
	event.Actor.Label = actorLabel.String
	event.Action = audit.Action(action)
	event.ObjectKind = audit.ObjectKind(objectKind)
	event.ApplyID = applyID.String
	if err := json.Unmarshal([]byte(details), &event.Details); err != nil {
		return audit.Event{}, fmt.Errorf("decode audit details: %w", err)
	}
	return event, nil
}

// encodeAuditDetails rend toujours un objet : « {} » sans détail.
func encodeAuditDetails(details audit.Details) (string, error) {
	if details == nil {
		details = audit.Details{}
	}
	encoded, err := json.Marshal(details)
	if err != nil {
		return "", fmt.Errorf("encode audit details: %w", err)
	}
	return string(encoded), nil
}

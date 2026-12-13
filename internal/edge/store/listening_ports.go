package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

// listeningKey est ce qui fait un port : deux lignes de même clé sont le même
// port pour le compte des relevés.
type listeningKey struct {
	port     int
	protocol hostconn.Protocol
	reach    hostconn.Reach
}

func keyOfListener(listener hostconn.Listener) listeningKey {
	return listeningKey{port: listener.Port, protocol: listener.Over(), reach: listener.Reach}
}

// ReplaceListening remplace les ports de la machine par ceux du relevé, en une
// transaction. Un port déjà là garde sa première vue et avance son compte ; un
// port qui n'y est plus part, et repart de zéro s'il revient (R-E2-3).
func (db *DB) ReplaceListening(ctx context.Context, machineID string, listeners []hostconn.Listener, at time.Time) error {
	return db.inTx(ctx, "replace listening ports", func(tx *sql.Tx) error {
		before, err := heldListening(ctx, tx, machineID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM machine_listening_ports WHERE machine_id = ?`, machineID); err != nil {
			return fmt.Errorf("delete listening ports: %w", err)
		}
		for _, listener := range listeners {
			firstSeen, seenCount := at, 1
			if held, found := before[keyOfListener(listener)]; found {
				firstSeen, seenCount = held.FirstSeen, held.SeenCount+1
			}
			// Deux comptes sur le même port et la même portée : le premier
			// garde la ligne.
			_, err := tx.ExecContext(ctx, `
				INSERT INTO machine_listening_ports (machine_id, port, protocol, reach, account, first_seen_at, seen_count, collected_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (machine_id, port, protocol, reach) DO NOTHING`,
				machineID, listener.Port, string(listener.Over()), string(listener.Reach), listener.Account,
				firstSeen.Unix(), seenCount, at.Unix())
			if err != nil {
				return fmt.Errorf("insert listening port %d: %w", listener.Port, err)
			}
		}
		return nil
	})
}

// MachineListening rend les ports à l'écoute que le dernier relevé de la
// machine a portés, par port puis protocole.
func (db *DB) MachineListening(ctx context.Context, machineID string) ([]hostconn.Held, error) {
	return readListening(ctx, db.sql, machineID)
}

func readListening(ctx context.Context, from querier, machineID string) ([]hostconn.Held, error) {
	rows, err := from.QueryContext(ctx, `
		SELECT port, protocol, reach, account, first_seen_at, seen_count, collected_at
		FROM machine_listening_ports WHERE machine_id = ? ORDER BY port, protocol, reach`, machineID)
	if err != nil {
		return nil, fmt.Errorf("read listening ports: %w", err)
	}
	return collect(rows, scanHeld)
}

func heldListening(ctx context.Context, from querier, machineID string) (map[listeningKey]hostconn.Held, error) {
	list, err := readListening(ctx, from, machineID)
	if err != nil {
		return nil, err
	}
	held := make(map[listeningKey]hostconn.Held, len(list))
	for _, port := range list {
		held[keyOfListener(port.Listener)] = port
	}
	return held, nil
}

func scanHeld(row scanner) (hostconn.Held, error) {
	var (
		port                 hostconn.Held
		protocol, reach      string
		firstSeen, collected int64
	)
	if err := row.Scan(&port.Port, &protocol, &reach, &port.Account, &firstSeen, &port.SeenCount, &collected); err != nil {
		return hostconn.Held{}, fmt.Errorf("scan listening port: %w", err)
	}
	port.Protocol, port.Reach = hostconn.Protocol(protocol), hostconn.Reach(reach)
	port.FirstSeen, port.CollectedAt = time.Unix(firstSeen, 0).UTC(), time.Unix(collected, 0).UTC()
	return port, nil
}

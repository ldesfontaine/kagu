package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
)

// ReplaceOSUpdates remplace ce que la machine avait par son dernier relevé,
// en une transaction. Depuis quand la sécurité ou un redémarrage attend se
// garde d'un relevé au suivant (osupdate.Since).
func (db *DB) ReplaceOSUpdates(ctx context.Context, machineID string, report osupdate.Report, at time.Time) error {
	packages, err := json.Marshal(report.Packages)
	if err != nil {
		return fmt.Errorf("encode os update packages: %w", err)
	}
	return db.inTx(ctx, "replace os updates", func(tx *sql.Tx) error {
		var previousSecurity, previousReboot sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT security_since, reboot_since FROM machine_os_updates WHERE machine_id = ?`, machineID).
			Scan(&previousSecurity, &previousReboot)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read previous os updates: %w", err)
		}
		securitySince := osupdate.Since(previousSecurity.Int64, at.Unix(), report.Security > 0, report.CountsKnown())
		rebootSince := osupdate.Since(previousReboot.Int64, at.Unix(), report.RebootExpected(), report.KernelKnown())
		_, err = tx.ExecContext(ctx, `
			INSERT INTO machine_os_updates (machine_id, package_manager, reason, pending, security, reboot_required,
				kernel_running, kernel_installed, lists_refreshed_at, packages, collected_at, security_since, reboot_since)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0))
			ON CONFLICT (machine_id) DO UPDATE SET package_manager = excluded.package_manager, reason = excluded.reason,
				pending = excluded.pending, security = excluded.security, reboot_required = excluded.reboot_required,
				kernel_running = excluded.kernel_running, kernel_installed = excluded.kernel_installed,
				lists_refreshed_at = excluded.lists_refreshed_at, packages = excluded.packages,
				collected_at = excluded.collected_at, security_since = excluded.security_since, reboot_since = excluded.reboot_since`,
			machineID, report.PackageManager, string(report.Reason), report.Pending, report.Security, report.RebootExpected(),
			report.KernelRunning, report.KernelInstalled, report.ListsRefreshedAt, string(packages), at.Unix(), securitySince, rebootSince)
		if err != nil {
			return fmt.Errorf("upsert os updates: %w", err)
		}
		return nil
	})
}

// MachineOSUpdates rend le relevé d'une machine, vide et sans date tant que
// son agent n'en a envoyé aucun.
func (db *DB) MachineOSUpdates(ctx context.Context, machineID string) (osupdate.Snapshot, error) {
	return readMachineSnapshot(ctx, db, machineID, db.readOSUpdates)
}

// OSUpdatesOfMachines rend le relevé de chaque machine, par nom.
func (db *DB) OSUpdatesOfMachines(ctx context.Context) ([]osupdate.Snapshot, error) {
	return db.readOSUpdates(ctx, ``)
}

// readOSUpdates lit les machines choisies par where avec leur relevé ; where
// est une constante de ce fichier.
func (db *DB) readOSUpdates(ctx context.Context, where string, args ...any) ([]osupdate.Snapshot, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT m.id, m.name, r.collected_at, COALESCE(r.package_manager, ''), COALESCE(r.reason, ''), COALESCE(r.pending, 0),
			COALESCE(r.security, 0), COALESCE(r.reboot_required, 0), COALESCE(r.kernel_running, ''), COALESCE(r.kernel_installed, ''),
			COALESCE(r.lists_refreshed_at, 0), COALESCE(r.packages, '[]'), r.security_since, r.reboot_since
		FROM machines m LEFT JOIN machine_os_updates r ON r.machine_id = m.id `+where+` ORDER BY m.name, m.id`, args...) // #nosec G202 -- where est une constante du store.
	if err != nil {
		return nil, fmt.Errorf("list os updates: %w", err)
	}
	snapshots, err := collect(rows, scanOSUpdates)
	if err != nil {
		return nil, fmt.Errorf("scan os updates: %w", err)
	}
	return snapshots, nil
}

func scanOSUpdates(row scanner) (osupdate.Snapshot, error) {
	var snapshot osupdate.Snapshot
	var collectedAt, securitySince, rebootSince sql.NullInt64
	var reason, packages string
	err := row.Scan(&snapshot.MachineID, &snapshot.MachineName, &collectedAt, &snapshot.PackageManager, &reason, &snapshot.Pending,
		&snapshot.Security, &snapshot.RebootHint, &snapshot.KernelRunning, &snapshot.KernelInstalled,
		&snapshot.ListsRefreshedAt, &packages, &securitySince, &rebootSince)
	if err != nil {
		return osupdate.Snapshot{}, err
	}
	snapshot.Reason = osupdate.Reason(reason)
	snapshot.Failed = reason != ""
	snapshot.Packages = []osupdate.Package{}
	if err := json.Unmarshal([]byte(packages), &snapshot.Packages); err != nil {
		return osupdate.Snapshot{}, fmt.Errorf("decode os update packages of %s: %w", snapshot.MachineID, err)
	}
	snapshot.ReportedAt = timeOf(collectedAt)
	snapshot.SecuritySince = timeOf(securitySince)
	snapshot.RebootSince = timeOf(rebootSince)
	return snapshot, nil
}

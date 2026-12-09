package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/kit/recovery"
	"github.com/ldesfontaine/kagu/internal/kit/seal"
)

var _ restic.ExternalStore = (*DB)(nil)

// La clé de secours d'une destination, scellée pour sa ligne : montrée une
// fois à la création, jamais relue par une route.
func externalRecoveryScope(destinationID string) seal.Scope {
	return seal.Scope{Table: "external_destinations", Column: "recovery_key", Row: destinationID}
}

// externalSourceRow est la valeur de ligne qui lie un secret de
// external_sources à sa ligne : la clé double (destination, machine) en un
// texte. secretColumns la calcule par la même expression SQL.
func externalSourceRow(destinationID, machineID string) string {
	return destinationID + "/" + machineID
}

func externalSourceScope(column, destinationID, machineID string) seal.Scope {
	return seal.Scope{Table: "external_sources", Column: column, Row: externalSourceRow(destinationID, machineID)}
}

const externalDestinationColumns = `id, name, kind, endpoint, bucket, region, prefix, keep_daily, keep_weekly, keep_monthly,
	database_included, created_at, tested_at, test_state, test_reason, scoped, locked, single_machine, unlocked_reason, sftp_host_key_fp`

func scanExternalDestination(row scanner) (restic.Destination, error) {
	var destination restic.Destination
	var createdAt int64
	var testedAt sql.NullInt64
	var scoped, locked, singleMachine sql.NullBool
	retention := &destination.Retention
	err := row.Scan(&destination.ID, &destination.Name, &destination.Kind, &destination.Endpoint, &destination.Bucket,
		&destination.Region, &destination.Prefix, &retention.Daily, &retention.Weekly, &retention.Monthly,
		&destination.DatabaseIncluded, &createdAt, &testedAt, &destination.Test.State, &destination.Test.Reason,
		&scoped, &locked, &singleMachine, &destination.Verdict.UnlockedReason, &destination.SFTPHostKeyFP)
	destination.CreatedAt = time.Unix(createdAt, 0)
	destination.Test.At = timeOf(testedAt)
	destination.Verdict.Scoped, destination.Verdict.Locked, destination.Verdict.SingleMachine = boolOf(scoped), boolOf(locked), boolOf(singleMachine)
	return destination, err
}

// boolOf lit un verdict : NULL est « non vérifié », jamais faux.
func boolOf(value sql.NullBool) *bool {
	if !value.Valid {
		return nil
	}
	return new(value.Bool)
}

func nullableBool(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}

// InsertExternalDestination écrit la destination, la clé de secours scellée et
// chaque source (ses trois secrets scellés pour sa ligne), d'un coup : une
// destination sans ses sources ne se voit jamais.
func (db *DB) InsertExternalDestination(ctx context.Context, destination restic.Destination, key recovery.Key, sources []restic.ExternalSource) error {
	sealedKey, err := db.sealSecret(key.Shown(), externalRecoveryScope(destination.ID))
	if err != nil {
		return fmt.Errorf("seal recovery key: %w", err)
	}
	return db.inTx(ctx, "inserting an external destination", func(tx *sql.Tx) error {
		retention := destination.Retention
		_, err := tx.ExecContext(ctx, `
			INSERT INTO external_destinations (id, name, kind, endpoint, bucket, region, prefix, recovery_key,
				keep_daily, keep_weekly, keep_monthly, database_included, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			destination.ID, destination.Name, destination.Kind, destination.Endpoint, destination.Bucket, destination.Region,
			destination.Prefix, sealedKey, retention.Daily, retention.Weekly, retention.Monthly, destination.DatabaseIncluded, destination.CreatedAt.Unix())
		if isUniqueViolation(err) {
			return restic.ErrDestinationExists
		}
		if err != nil {
			return fmt.Errorf("insert external destination: %w", err)
		}
		for _, source := range sources {
			if err := db.insertExternalSource(ctx, tx, source); err != nil {
				return err
			}
		}
		return nil
	})
}

func (db *DB) insertExternalSource(ctx context.Context, tx *sql.Tx, source restic.ExternalSource) error {
	sealed := map[string]string{}
	for column, value := range map[string]string{
		"access_key": source.Secrets.AccessKey, "secret_key": source.Secrets.SecretKey, "repo_password": source.Secrets.RepoPassword,
	} {
		var err error
		if sealed[column], err = db.sealSecret(value, externalSourceScope(column, source.DestinationID, source.MachineID)); err != nil {
			return fmt.Errorf("seal external %s: %w", column, err)
		}
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO external_sources (destination_id, machine_id, repo_path, access_key, secret_key, repo_password)
		VALUES (?, ?, ?, ?, ?, ?)`,
		source.DestinationID, source.MachineID, source.RepoPath, sealed["access_key"], sealed["secret_key"], sealed["repo_password"])
	if err != nil {
		return fmt.Errorf("insert external source: %w", err)
	}
	return nil
}

func (db *DB) ListExternalDestinations(ctx context.Context) ([]restic.Destination, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+externalDestinationColumns+` FROM external_destinations ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list external destinations: %w", err)
	}
	return collect(rows, scanExternalDestination)
}

func (db *DB) GetExternalDestination(ctx context.Context, id string) (restic.Destination, error) {
	return getOne(db.sql.QueryRowContext(ctx, `SELECT `+externalDestinationColumns+` FROM external_destinations WHERE id = ?`, id),
		scanExternalDestination, restic.ErrDestinationNotFound, "external destination")
}

// getOne lit la ligne que scan sait lire : notFound si elle n'existe pas, un
// refus du domaine ne passe jamais par ici.
func getOne[T any](row scanner, scan func(scanner) (T, error), notFound error, what string) (T, error) {
	found, err := scan(row)
	if errors.Is(err, sql.ErrNoRows) {
		return found, notFound
	}
	if err != nil {
		return found, fmt.Errorf("get %s: %w", what, err)
	}
	return found, nil
}

// DeleteExternalDestination efface la destination : ses sources (et leurs
// secrets scellés), ses exclusions et ses sauvegardes partent avec elle.
func (db *DB) DeleteExternalDestination(ctx context.Context, id string) error {
	result, err := db.sql.ExecContext(ctx, `DELETE FROM external_destinations WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete external destination: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

func (db *DB) SetExternalDatabaseIncluded(ctx context.Context, id string, included bool) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE external_destinations SET database_included = ? WHERE id = ?`, included, id)
	if err != nil {
		return fmt.Errorf("set external database included: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

func (db *DB) NoteExternalTest(ctx context.Context, id string, outcome restic.TestOutcome) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE external_destinations SET tested_at = ?, test_state = ?, test_reason = ? WHERE id = ?`,
		nullableTime(outcome.At), outcome.State, outcome.Reason, id)
	if err != nil {
		return fmt.Errorf("note external test: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

// NoteExternalVerdict écrit le verdict de « Tester », qui remplace le précédent.
func (db *DB) NoteExternalVerdict(ctx context.Context, id string, verdict restic.Verdict) error {
	result, err := db.sql.ExecContext(ctx, `UPDATE external_destinations SET scoped = ?, locked = ?, single_machine = ?, unlocked_reason = ? WHERE id = ?`,
		nullableBool(verdict.Scoped), nullableBool(verdict.Locked), nullableBool(verdict.SingleMachine), verdict.UnlockedReason, id)
	if err != nil {
		return fmt.Errorf("note external verdict: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

// NoteExternalSFTP garde la clé publique de la source et épingle l'empreinte
// de l'hôte : une seule fois, la première posée reste. La comparaison se fait
// ici, dans la transaction : un rapport d'une autre empreinte, arrivé en même
// temps que le premier, ne garde rien (ErrHostKeyPinnedOther).
func (db *DB) NoteExternalSFTP(ctx context.Context, destinationID, machineID, publicKey, hostKeyFP string) error {
	return db.inTx(ctx, "noting an external sftp key", func(tx *sql.Tx) error {
		pinned, err := tx.ExecContext(ctx, `UPDATE external_destinations SET sftp_host_key_fp = ? WHERE id = ? AND sftp_host_key_fp IN ('', ?)`,
			hostKeyFP, destinationID, hostKeyFP)
		if err != nil {
			return fmt.Errorf("pin external sftp host key: %w", err)
		}
		if err := notFoundIfNoRow(pinned, restic.ErrHostKeyPinnedOther); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE external_sources SET sftp_public_key = ? WHERE destination_id = ? AND machine_id = ?`,
			publicKey, destinationID, machineID)
		if err != nil {
			return fmt.Errorf("note external sftp public key: %w", err)
		}
		return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
	})
}

// ResetExternalTest efface le verdict et les essais des sources, d'un coup.
func (db *DB) ResetExternalTest(ctx context.Context, id string) error {
	return db.inTx(ctx, "resetting an external test", func(tx *sql.Tx) error {
		return resetExternalTest(ctx, tx, id)
	})
}

func resetExternalTest(ctx context.Context, tx *sql.Tx, id string) error {
	result, err := tx.ExecContext(ctx, `UPDATE external_destinations SET scoped = NULL, locked = NULL, single_machine = NULL, unlocked_reason = ''
		WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("reset external verdict: %w", err)
	}
	if err := notFoundIfNoRow(result, restic.ErrDestinationNotFound); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE external_sources SET witness_run_id = '', witness_state = '', witness_reason = '', witness_outcome = '',
		neighbour_run_id = '', neighbour_state = '', neighbour_reason = '', neighbour_outcome = '' WHERE destination_id = ?`, id); err != nil {
		return fmt.Errorf("reset external probes: %w", err)
	}
	return nil
}

// ExternalRecoveryKey rouvre la clé de secours de la destination ; perdue
// avec la clé du serveur, ErrDestinationSecretLost.
func (db *DB) ExternalRecoveryKey(ctx context.Context, id string) (recovery.Key, error) {
	var sealed string
	err := db.sql.QueryRowContext(ctx, `SELECT recovery_key FROM external_destinations WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return recovery.Key{}, restic.ErrDestinationNotFound
	}
	if err != nil {
		return recovery.Key{}, fmt.Errorf("get external recovery key: %w", err)
	}
	if sealed == "" {
		return recovery.Key{}, restic.ErrDestinationSecretLost
	}
	shown, err := db.openSecret(sealed, externalRecoveryScope(id))
	if err != nil {
		return recovery.Key{}, err
	}
	return recovery.Parse(shown)
}

// AddExternalSource écrit une source de plus. La destination et le nombre de
// ses sources se relisent dans la transaction de l'écriture : deux ajouts
// simultanés ne passent pas tous les deux la porte (R-SAUV-9). Le verdict et
// le test s'effacent : la nouvelle source n'a pas été éprouvée.
func (db *DB) AddExternalSource(ctx context.Context, source restic.ExternalSource) error {
	return db.inTx(ctx, "adding an external source", func(tx *sql.Tx) error {
		destination, err := getOne(tx.QueryRowContext(ctx, `SELECT `+externalDestinationColumns+` FROM external_destinations WHERE id = ?`, source.DestinationID),
			scanExternalDestination, restic.ErrDestinationNotFound, "external destination")
		if err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM external_sources WHERE destination_id = ?`, source.DestinationID).Scan(&count); err != nil {
			return fmt.Errorf("count external sources: %w", err)
		}
		if err := destination.JudgeSources(count + 1); err != nil {
			return err
		}
		err = db.insertExternalSource(ctx, tx, source)
		if isUniqueViolation(err) {
			return restic.ErrDestinationSourceTwice
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE external_destinations SET tested_at = NULL, test_state = '', test_reason = '' WHERE id = ?`, source.DestinationID); err != nil {
			return fmt.Errorf("reset external test: %w", err)
		}
		return resetExternalTest(ctx, tx, source.DestinationID)
	})
}

// externalProbeColumns : les colonnes d'un essai, nommées par le domaine.
func externalProbeColumns(probe restic.TestProbe) (runID, state, reason, outcome string) {
	if probe == restic.TestProbeNeighbour {
		return "neighbour_run_id", "neighbour_state", "neighbour_reason", "neighbour_outcome"
	}
	return "witness_run_id", "witness_state", "witness_reason", "witness_outcome"
}

// NoteExternalProbe écrit le dernier ordre d'un essai d'une source.
func (db *DB) NoteExternalProbe(ctx context.Context, probe restic.TestProbe, destinationID, machineID string, outcome restic.ProbeOutcome) error {
	runID, state, reason, found := externalProbeColumns(probe)
	// Les noms de colonnes viennent de externalProbeColumns, jamais d'une saisie.
	result, err := db.sql.ExecContext(ctx, `UPDATE external_sources SET `+runID+` = ?, `+state+` = ?, `+reason+` = ?, `+found+` = ?`+ // #nosec G202 -- constantes du paquet.
		` WHERE destination_id = ? AND machine_id = ?`, outcome.RunID, outcome.State, outcome.Reason, outcome.Outcome, destinationID, machineID)
	if err != nil {
		return fmt.Errorf("note external %s: %w", probe, err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

func (db *DB) FindExternalSourceByProbeRun(ctx context.Context, probe restic.TestProbe, machineID, runID string) (restic.ExternalSource, error) {
	column, _, _, _ := externalProbeColumns(probe)
	return db.findExternalSource(ctx, `s.`+column+` = ?`, machineID, runID)
}

const externalSourceColumns = `s.destination_id, s.machine_id, m.name, s.repo_path, s.provisioned_at, s.last_run_id, s.last_state, s.last_reason,
	s.retain_at, s.retain_run_id, s.retain_state, s.retain_reason,
	s.verify_at, s.verify_success_at, s.verify_run_id, s.verify_state, s.verify_reason, s.verify_snapshots, s.verify_files, s.verify_bytes,
	s.witness_run_id, s.witness_state, s.witness_reason, s.witness_outcome,
	s.neighbour_run_id, s.neighbour_state, s.neighbour_reason, s.neighbour_outcome, s.sftp_public_key`

const externalSourceFrom = ` FROM external_sources s JOIN machines m ON m.id = s.machine_id`

// scanExternalSource lit une source sans ses secrets.
func scanExternalSource(row scanner) (restic.ExternalSource, error) {
	var source restic.ExternalSource
	var provisionedAt, retainAt, verifyAt, verifySuccessAt sql.NullInt64
	err := row.Scan(&source.DestinationID, &source.MachineID, &source.MachineName, &source.RepoPath, &provisionedAt,
		&source.Provision.RunID, &source.Provision.State, &source.Provision.Reason,
		&retainAt, &source.Retain.RunID, &source.Retain.State, &source.Retain.Reason,
		&verifyAt, &verifySuccessAt, &source.Verify.RunID, &source.Verify.State, &source.Verify.Reason,
		&source.Verify.Snapshots, &source.Verify.Files, &source.Verify.Bytes,
		&source.Witness.RunID, &source.Witness.State, &source.Witness.Reason, &source.Witness.Outcome,
		&source.Neighbour.RunID, &source.Neighbour.State, &source.Neighbour.Reason, &source.Neighbour.Outcome, &source.SFTPPublicKey)
	source.ProvisionedAt = timeOf(provisionedAt)
	source.Retain.At = timeOf(retainAt)
	source.Verify.At = timeOf(verifyAt)
	source.Verify.SuccessAt = timeOf(verifySuccessAt)
	return source, err
}

func (db *DB) ListExternalSources(ctx context.Context) ([]restic.ExternalSource, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+externalSourceColumns+externalSourceFrom+` ORDER BY s.destination_id, m.name, s.machine_id`)
	if err != nil {
		return nil, fmt.Errorf("list external sources: %w", err)
	}
	return collect(rows, scanExternalSource)
}

// GetExternalSource rend la source avec ses secrets ouverts : pour un ordre,
// jamais pour une lecture d'écran.
func (db *DB) GetExternalSource(ctx context.Context, destinationID, machineID string) (restic.ExternalSource, error) {
	var accessKey, secretKey, repoPassword string
	source, err := scanExternalSource(secretsAfter{db.sql.QueryRowContext(ctx,
		`SELECT `+externalSourceColumns+`, s.access_key, s.secret_key, s.repo_password`+externalSourceFrom+
			` WHERE s.destination_id = ? AND s.machine_id = ?`, destinationID, machineID), []*string{&accessKey, &secretKey, &repoPassword}})
	if errors.Is(err, sql.ErrNoRows) {
		return restic.ExternalSource{}, restic.ErrDestinationNotFound
	}
	if err != nil {
		return restic.ExternalSource{}, fmt.Errorf("get external source: %w", err)
	}
	for column, target := range map[string]struct {
		sealed string
		into   *string
	}{
		"access_key":    {accessKey, &source.Secrets.AccessKey},
		"secret_key":    {secretKey, &source.Secrets.SecretKey},
		"repo_password": {repoPassword, &source.Secrets.RepoPassword},
	} {
		if *target.into, err = db.openSecret(target.sealed, externalSourceScope(column, destinationID, machineID)); err != nil {
			return restic.ExternalSource{}, err
		}
	}
	return source, nil
}

// secretsAfter complète une ligne des colonnes scellées qui suivent ses
// colonnes : scanExternalSource ne les connaît pas.
type secretsAfter struct {
	row     *sql.Row
	sealeds []*string
}

func (r secretsAfter) Scan(dest ...any) error {
	for _, sealed := range r.sealeds {
		dest = append(dest, sealed)
	}
	return r.row.Scan(dest...)
}

// NoteExternalProvision écrit le dernier ordre de mise à disposition ; réussi,
// la source est mise à disposition à l'instant donné.
func (db *DB) NoteExternalProvision(ctx context.Context, destinationID, machineID string, outcome restic.ProvisionOutcome, at time.Time) error {
	result, err := db.sql.ExecContext(ctx, `
		UPDATE external_sources SET last_run_id = ?, last_state = ?, last_reason = ?,
			provisioned_at = CASE WHEN ? = 'succeeded' THEN ? ELSE provisioned_at END
		WHERE destination_id = ? AND machine_id = ?`,
		outcome.RunID, outcome.State, outcome.Reason, outcome.State, nullableTime(at), destinationID, machineID)
	if err != nil {
		return fmt.Errorf("note external provision: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

func (db *DB) FindExternalSourceByProvisionRun(ctx context.Context, machineID, runID string) (restic.ExternalSource, error) {
	return db.findExternalSource(ctx, `s.last_run_id = ?`, machineID, runID)
}

func (db *DB) FindExternalSourceByVerifyRun(ctx context.Context, machineID, runID string) (restic.ExternalSource, error) {
	return db.findExternalSource(ctx, `s.verify_run_id = ?`, machineID, runID)
}

func (db *DB) findExternalSource(ctx context.Context, condition, machineID, runID string) (restic.ExternalSource, error) {
	if runID == "" {
		return restic.ExternalSource{}, restic.ErrDestinationNotFound
	}
	// condition vient des appelants ci-dessus, jamais d'une saisie.
	return getOne(db.sql.QueryRowContext(ctx, `SELECT `+externalSourceColumns+externalSourceFrom+ // #nosec G202 -- constantes du paquet.
		` WHERE s.machine_id = ? AND `+condition, machineID, runID), scanExternalSource, restic.ErrDestinationNotFound, "external source by run")
}

func (db *DB) NoteExternalRetain(ctx context.Context, destinationID, machineID string, outcome restic.RetainOutcome) error {
	result, err := db.sql.ExecContext(ctx, `
		UPDATE external_sources SET retain_at = ?, retain_run_id = ?, retain_state = ?, retain_reason = ?
		WHERE destination_id = ? AND machine_id = ?`,
		nullableTime(outcome.At), outcome.RunID, outcome.State, outcome.Reason, destinationID, machineID)
	if err != nil {
		return fmt.Errorf("note external retain: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

// NoteExternalVerify écrit la dernière vérification du dépôt d'une source. La
// dernière réussite n'avance que sur une réussite.
func (db *DB) NoteExternalVerify(ctx context.Context, destinationID, machineID string, outcome restic.VerifyOutcome) error {
	result, err := db.sql.ExecContext(ctx, `
		UPDATE external_sources SET verify_at = ?, verify_run_id = ?, verify_state = ?, verify_reason = ?,
			verify_snapshots = ?, verify_files = ?, verify_bytes = ?,
			verify_success_at = CASE WHEN ? = 'succeeded' THEN ? ELSE verify_success_at END
		WHERE destination_id = ? AND machine_id = ?`,
		nullableTime(outcome.At), outcome.RunID, outcome.State, outcome.Reason,
		outcome.Snapshots, outcome.Files, outcome.Bytes, outcome.State, nullableTime(outcome.At), destinationID, machineID)
	if err != nil {
		return fmt.Errorf("note external verify: %w", err)
	}
	return notFoundIfNoRow(result, restic.ErrDestinationNotFound)
}

func (db *DB) ListExternalExclusions(ctx context.Context) ([]restic.Exclusion, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT destination_id, service_id, created_by, created_at FROM external_exclusions
		ORDER BY destination_id, created_at, service_id`)
	if err != nil {
		return nil, fmt.Errorf("list external exclusions: %w", err)
	}
	return collect(rows, func(row scanner) (restic.Exclusion, error) {
		var exclusion restic.Exclusion
		var createdAt int64
		err := row.Scan(&exclusion.DestinationID, &exclusion.ServiceID, &exclusion.CreatedBy, &createdAt)
		exclusion.CreatedAt = time.Unix(createdAt, 0)
		return exclusion, err
	})
}

// InsertExternalExclusion sort un service du plan ; le sortir deux fois garde
// la première ligne (qui, quand).
func (db *DB) InsertExternalExclusion(ctx context.Context, exclusion restic.Exclusion) error {
	_, err := db.sql.ExecContext(ctx, `
		INSERT INTO external_exclusions (destination_id, service_id, created_by, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (destination_id, service_id) DO NOTHING`,
		exclusion.DestinationID, exclusion.ServiceID, exclusion.CreatedBy, exclusion.CreatedAt.Unix())
	if err != nil {
		return fmt.Errorf("insert external exclusion: %w", err)
	}
	return nil
}

func (db *DB) DeleteExternalExclusion(ctx context.Context, destinationID, serviceID string) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM external_exclusions WHERE destination_id = ? AND service_id = ?`, destinationID, serviceID); err != nil {
		return fmt.Errorf("delete external exclusion: %w", err)
	}
	return nil
}

// ListResticEnvironments rend les environnements, avec leur case « sauvegarder
// cet environnement » (R-E3-18), par projet.
func (db *DB) ListResticEnvironments(ctx context.Context) ([]restic.EnvironmentRef, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT e.id, e.name, p.name, e.main, e.backup
		FROM environments e JOIN projects p ON p.id = e.project_id
		ORDER BY p.name, e.main DESC, e.name`)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	return collect(rows, func(row scanner) (restic.EnvironmentRef, error) {
		var environment restic.EnvironmentRef
		err := row.Scan(&environment.ID, &environment.Name, &environment.ProjectName, &environment.Main, &environment.Backup)
		return environment, err
	})
}

// CountExternalDestinations compte les destinations de sauvegarde : le
// catalogue dit « sans sauvegarde » tant qu'il n'y en a aucune (R-SAUV-5).
func (db *DB) CountExternalDestinations(ctx context.Context) (int, error) {
	var count int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM external_destinations`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count external destinations: %w", err)
	}
	return count, nil
}

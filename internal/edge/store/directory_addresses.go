package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const addressColumns = `
	a.id, a.service_id, a.host, a.path, a.unit_name, a.port, a.kind, a.sso, a.noindex, a.basic_user, a.created_at,
	v.checked_at,
	v.name_tone, v.name_reason, v.name_todo,
	v.certificate_tone, v.certificate_reason, v.certificate_todo, v.certificate_not_after,
	v.answer_tone, v.answer_reason, v.answer_todo, v.answer_code, v.answer_received`

// ListAddresses rend les adresses d'un service, par hôte et chemin, de tous
// si serviceID est vide, chacune avec son dernier relevé.
func (db *DB) ListAddresses(ctx context.Context, serviceID string) ([]directory.Address, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT `+addressColumns+`
		FROM service_addresses a LEFT JOIN address_verdicts v ON v.address_id = a.id
		WHERE ? = '' OR a.service_id = ?
		ORDER BY a.host, a.path`, serviceID, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}
	return collect(rows, scanAddress)
}

func scanAddress(row scanner) (directory.Address, error) {
	var (
		address                                              directory.Address
		createdAt                                            int64
		checkedAt, notAfter, code                            sql.NullInt64
		nameTone, nameReason, nameTodo                       sql.NullString
		certificateTone, certificateReason, certificateTodo  sql.NullString
		answerTone, answerReason, answerTodo, answerReceived sql.NullString
	)
	err := row.Scan(&address.ID, &address.ServiceID, &address.Host, &address.Path, &address.UnitName, &address.Port, &address.Kind,
		&address.SSO, &address.NoIndex, &address.BasicUser, &createdAt,
		&checkedAt,
		&nameTone, &nameReason, &nameTodo,
		&certificateTone, &certificateReason, &certificateTodo, &notAfter,
		&answerTone, &answerReason, &answerTodo, &code, &answerReceived)
	if err != nil {
		return directory.Address{}, err
	}
	address.CreatedAt = time.Unix(createdAt, 0)
	if !checkedAt.Valid {
		return address, nil
	}
	verdict := directory.Verdict{
		CheckedAt:   time.Unix(checkedAt.Int64, 0).UTC(),
		Name:        lineOf(nameTone.String, nameReason.String, nameTodo.String),
		Certificate: directory.CertificateLine{VerdictLine: lineOf(certificateTone.String, certificateReason.String, certificateTodo.String)},
		Answer: directory.AnswerLine{
			VerdictLine: lineOf(answerTone.String, answerReason.String, answerTodo.String),
			Code:        intPointer(code), Received: answerReceived.String,
		},
	}
	if notAfter.Valid {
		verdict.Certificate.NotAfter = time.Unix(notAfter.Int64, 0).UTC()
	}
	address.Verdict = &verdict
	return address, nil
}

// lineOf relit une ligne du verdict ; la phrase est un JSON, vide : aucune.
func lineOf(tone, reason, todo string) directory.VerdictLine {
	line := directory.VerdictLine{Tone: directory.Tone(tone), Reason: reason}
	if todo != "" {
		var sentence directory.Todo
		if err := json.Unmarshal([]byte(todo), &sentence); err == nil {
			line.Todo = &sentence
		}
	}
	return line
}

func todoText(line directory.VerdictLine) (string, error) {
	if line.Todo == nil {
		return "", nil
	}
	encoded, err := json.Marshal(line.Todo)
	return string(encoded), err
}

// SaveAddressVerdict garde le relevé de l'adresse et écrase le précédent.
// L'adresse retirée entre-temps n'a plus de relevé à garder : sans erreur.
func (db *DB) SaveAddressVerdict(ctx context.Context, addressID string, verdict directory.Verdict) error {
	name, err := todoText(verdict.Name)
	if err != nil {
		return fmt.Errorf("encode name sentence: %w", err)
	}
	certificate, err := todoText(verdict.Certificate.VerdictLine)
	if err != nil {
		return fmt.Errorf("encode certificate sentence: %w", err)
	}
	answer, err := todoText(verdict.Answer.VerdictLine)
	if err != nil {
		return fmt.Errorf("encode answer sentence: %w", err)
	}
	_, err = db.sql.ExecContext(ctx, `
		INSERT INTO address_verdicts (address_id, checked_at,
			name_tone, name_reason, name_todo,
			certificate_tone, certificate_reason, certificate_todo, certificate_not_after,
			answer_tone, answer_reason, answer_todo, answer_code, answer_received)
		SELECT id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM service_addresses WHERE id = ?
		ON CONFLICT (address_id) DO UPDATE SET
			checked_at = excluded.checked_at,
			name_tone = excluded.name_tone, name_reason = excluded.name_reason, name_todo = excluded.name_todo,
			certificate_tone = excluded.certificate_tone, certificate_reason = excluded.certificate_reason,
			certificate_todo = excluded.certificate_todo, certificate_not_after = excluded.certificate_not_after,
			answer_tone = excluded.answer_tone, answer_reason = excluded.answer_reason, answer_todo = excluded.answer_todo,
			answer_code = excluded.answer_code, answer_received = excluded.answer_received`,
		verdict.CheckedAt.Unix(),
		verdict.Name.Tone, verdict.Name.Reason, name,
		verdict.Certificate.Tone, verdict.Certificate.Reason, certificate, nullableTime(verdict.Certificate.NotAfter),
		verdict.Answer.Tone, verdict.Answer.Reason, answer, nullableInt(verdict.Answer.Code), verdict.Answer.Received,
		addressID)
	if err != nil {
		return fmt.Errorf("save address verdict: %w", err)
	}
	return nil
}

// MachineReach rend ce que l'annuaire lit d'une machine pour ses adresses :
// l'adresse vue par serve, le domaine de base, le nom public.
func (db *DB) MachineReach(ctx context.Context, machineID string) (directory.MachineReach, error) {
	var reach directory.MachineReach
	var address string
	err := db.sql.QueryRowContext(ctx, `SELECT address, base_domain, public_name FROM machines WHERE id = ?`, machineID).
		Scan(&address, &reach.BaseDomain, &reach.PublicName)
	if err == sql.ErrNoRows {
		return directory.MachineReach{}, machine.ErrNotFound
	}
	if err != nil {
		return directory.MachineReach{}, fmt.Errorf("read machine reach: %w", err)
	}
	if address != "" {
		reach.Addresses = []string{address}
	}
	return reach, nil
}

// ListAddressFaults rend les adresses en défaut, les relevés les plus anciens
// d'abord. Ce qu'est un défaut, Verdict.IsBad le dit : le store ne le recopie pas.
func (db *DB) ListAddressFaults(ctx context.Context) ([]directory.AddressFault, error) {
	addresses, err := db.ListAddresses(ctx, "")
	if err != nil {
		return nil, err
	}
	names, err := db.pairs(ctx, "service names", `SELECT id, name FROM declared_services`)
	if err != nil {
		return nil, err
	}
	faults := []directory.AddressFault{}
	for _, address := range addresses {
		if address.Verdict == nil || !address.Verdict.IsBad() {
			continue
		}
		faults = append(faults, directory.AddressFault{
			AddressID: address.ID, ServiceID: address.ServiceID, ServiceName: names[address.ServiceID],
			Host: address.Host, Path: address.Path, CheckedAt: address.Verdict.CheckedAt,
		})
	}
	slices.SortStableFunc(faults, func(a, b directory.AddressFault) int { return a.CheckedAt.Compare(b.CheckedAt) })
	return faults, nil
}

// ListUnmigratedAddresses rend les services dont la public_url n'a pas
// d'adresse chez eux (hôte et chemin lus par directory.AddressOfURL), par nom.
// Un fait dérivé : la ligne s'éteint dès que l'adresse existe.
func (db *DB) ListUnmigratedAddresses(ctx context.Context) ([]directory.UnmigratedAddress, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT s.id, s.name, s.public_url, COALESCE((SELECT applied_at FROM schema_migrations WHERE version = ?), 0)
		FROM declared_services s WHERE s.public_url != '' ORDER BY s.name, s.id`, addressesMigration)
	if err != nil {
		return nil, fmt.Errorf("list public urls: %w", err)
	}
	type candidate struct {
		unmigrated directory.UnmigratedAddress
		publicURL  string
		appliedAt  int64
	}
	candidates, err := collect(rows, func(row scanner) (candidate, error) {
		var found candidate
		err := row.Scan(&found.unmigrated.ServiceID, &found.unmigrated.ServiceName, &found.publicURL, &found.appliedAt)
		return found, err
	})
	if err != nil {
		return nil, err
	}
	taken, err := db.addressKeys(ctx)
	if err != nil {
		return nil, err
	}
	unmigrated := []directory.UnmigratedAddress{}
	for _, found := range candidates {
		host, path, ok := directory.AddressOfURL(found.publicURL)
		if ok && taken[found.unmigrated.ServiceID+"\x00"+host+"\x00"+path] {
			continue
		}
		found.unmigrated.Since = time.Unix(found.appliedAt, 0).UTC()
		unmigrated = append(unmigrated, found.unmigrated)
	}
	return unmigrated, nil
}

// addressKeys : service, hôte et chemin de chaque adresse, joints par un octet nul.
func (db *DB) addressKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT service_id, host, path FROM service_addresses`)
	if err != nil {
		return nil, fmt.Errorf("list address keys: %w", err)
	}
	keys, err := collect(rows, func(row scanner) (string, error) {
		var service, host, path string
		err := row.Scan(&service, &host, &path)
		return service + "\x00" + host + "\x00" + path, err
	})
	if err != nil {
		return nil, err
	}
	taken := make(map[string]bool, len(keys))
	for _, key := range keys {
		taken[key] = true
	}
	return taken, nil
}

// InsertAddress écrit une adresse et prend son hôte dans address_hosts, dans
// la même transaction : un crash n'en laisse jamais une moitié. L'hôte et le
// chemin ne se comparent pas avant : la clé primaire d'address_hosts est le
// juge de « un hôte, un service » (R-D5-16), UNIQUE(host, path) celui de
// l'adresse (R-D5-2). Le seul SELECT vient après l'écriture et sert à nommer le
// refus.
func (db *DB) InsertAddress(ctx context.Context, address directory.Address) error {
	return db.inTx(ctx, "insert address", func(tx *sql.Tx) error {
		return writeAddress(ctx, tx, address)
	})
}

// writeAddress est l'écriture d'InsertAddress, dans la transaction de
// l'appelant : la copie d'un environnement y écrit les adresses de ses services.
func writeAddress(ctx context.Context, tx *sql.Tx, address directory.Address) error {
	path := address.Path
	if path == "" {
		path = directory.DefaultAddressPath
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO address_hosts (host, service_id) VALUES (?, ?)`, address.Host, address.ServiceID); err != nil {
		return err
	}
	var holder string
	if err := tx.QueryRowContext(ctx, `SELECT service_id FROM address_hosts WHERE host = ?`, address.Host).Scan(&holder); err != nil {
		return err
	}
	if holder != address.ServiceID {
		return directory.ErrAddressHostTaken
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO service_addresses (id, service_id, host, path, unit_name, port, kind, sso, noindex, basic_user, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		address.ID, address.ServiceID, address.Host, path, address.UnitName, address.Port, address.Kind,
		address.SSO, address.NoIndex, address.BasicUser, address.CreatedAt.Unix())
	if isUniqueViolation(err) {
		return directory.ErrAddressTaken
	}
	return err
}

// DeleteAddress retire une adresse ; l'hôte que son service tenait se libère
// avec sa dernière adresse sur cet hôte.
func (db *DB) DeleteAddress(ctx context.Context, address directory.Address) error {
	return db.inTx(ctx, "delete address", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_addresses WHERE id = ?`, address.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `
			DELETE FROM address_hosts WHERE host = ? AND service_id = ?
			AND NOT EXISTS (SELECT 1 FROM service_addresses WHERE host = ? AND service_id = ?)`,
			address.Host, address.ServiceID, address.Host, address.ServiceID)
		return err
	})
}

// UpdateAddressProtection écrit le SSO, la case « Ne pas indexer » et
// l'utilisateur d'une adresse (R-D5-20, R-D5-21) ; le mot de passe n'a pas de
// colonne.
func (db *DB) UpdateAddressProtection(ctx context.Context, address directory.Address) error {
	done, err := db.sql.ExecContext(ctx, `UPDATE service_addresses SET sso = ?, noindex = ?, basic_user = ? WHERE id = ?`,
		address.SSO, address.NoIndex, address.BasicUser, address.ID)
	if err != nil {
		return fmt.Errorf("update address protection: %w", err)
	}
	changed, err := done.RowsAffected()
	if err != nil {
		return fmt.Errorf("update address protection: %w", err)
	}
	if changed == 0 {
		return directory.ErrAddressNotFound
	}
	return nil
}

// AddressHostHolder rend le service qui tient l'hôte ; vide si personne.
func (db *DB) AddressHostHolder(ctx context.Context, host string) (string, error) {
	var holder string
	err := db.sql.QueryRowContext(ctx, `SELECT service_id FROM address_hosts WHERE host = ?`, host).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read address host holder: %w", err)
	}
	return holder, nil
}

// ListAddressesOnHost rend les adresses dont l'hôte, sous sa forme
// canonique, est celui-là, par service : celles qui portent l'hôte de
// l'interface sans que rien ne les ait refusées. Un fait dérivé : la ligne
// s'éteint dès que l'adresse est retirée. Vide pour un hôte vide.
func (db *DB) ListAddressesOnHost(ctx context.Context, host string) ([]directory.AddressOnInterface, error) {
	if host == "" {
		return nil, nil
	}
	rows, err := db.sql.QueryContext(ctx, `
		SELECT a.id, a.service_id, s.name, a.host, a.path, a.created_at
		FROM service_addresses a JOIN declared_services s ON s.id = a.service_id
		ORDER BY s.name, a.host, a.path`)
	if err != nil {
		return nil, fmt.Errorf("list addresses on host: %w", err)
	}
	all, err := collect(rows, func(row scanner) (directory.AddressOnInterface, error) {
		var found directory.AddressOnInterface
		var createdAt int64
		err := row.Scan(&found.AddressID, &found.ServiceID, &found.ServiceName, &found.Host, &found.Path, &createdAt)
		found.Since = time.Unix(createdAt, 0).UTC()
		return found, err
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(found directory.AddressOnInterface) bool {
		return shape.CanonicalHost(found.Host) != host
	}), nil
}

// ClearPublicURL efface la public_url d'un service (D5, ARB-84) : le geste
// d'une personne qui éteint la ligne « à traiter », jamais une édition.
func (db *DB) ClearPublicURL(ctx context.Context, id string, at time.Time) error {
	done, err := db.sql.ExecContext(ctx, `UPDATE declared_services SET public_url = '', updated_at = ? WHERE id = ?`, at.Unix(), id)
	if err != nil {
		return fmt.Errorf("clear public url: %w", err)
	}
	changed, err := done.RowsAffected()
	if err != nil {
		return fmt.Errorf("clear public url: %w", err)
	}
	if changed == 0 {
		return directory.ErrNotFound
	}
	return nil
}

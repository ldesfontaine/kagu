package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// addressHostsMigration est la migration qui a posé address_hosts.
const addressHostsMigration = 70

// addressHostsFromAddresses est la suite de la 070, après son SQL, dans la même
// transaction : chaque hôte de service_addresses, sous sa forme canonique,
// va au service le plus ancien qui l'écrit (le plus ancien a posé le nom le
// premier). Les adresses d'avant cette migration sont toutes nées d'une
// public_url (065) : celle d'un autre service sur le même hôte est retirée,
// la public_url reste et le dit « à traiter ». Une adresse sur l'hôte de
// l'interface, elle, reste : serve la signale, il ne la retire jamais.
func addressHostsFromAddresses(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.service_id, a.host
		FROM service_addresses a JOIN declared_services s ON s.id = a.service_id
		ORDER BY s.created_at, s.id, a.created_at, a.id`)
	if err != nil {
		return fmt.Errorf("list addresses to hold hosts: %w", err)
	}
	type held struct{ addressID, serviceID, host string }
	found, err := collect(rows, func(row scanner) (held, error) {
		var one held
		err := row.Scan(&one.addressID, &one.serviceID, &one.host)
		return one, err
	})
	if err != nil {
		return err
	}
	for _, one := range found {
		host := shape.CanonicalHost(one.host)
		if host == "" {
			continue
		}
		// OR IGNORE : le premier service qui écrit le nom le garde.
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO address_hosts (host, service_id) VALUES (?, ?)`, host, one.serviceID); err != nil {
			return fmt.Errorf("hold host %s: %w", host, err)
		}
		var holder string
		if err := tx.QueryRowContext(ctx, `SELECT service_id FROM address_hosts WHERE host = ?`, host).Scan(&holder); err != nil {
			return fmt.Errorf("read holder of %s: %w", host, err)
		}
		if holder == one.serviceID {
			continue
		}
		// Le service qui perd le nom perd la ligne que sa public_url avait
		// donnée (065) : elle garde sa public_url, et paraît « à traiter »
		// (address_unmigrated).
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_addresses WHERE id = ?`, one.addressID); err != nil {
			return fmt.Errorf("drop address %s: %w", one.addressID, err)
		}
	}
	return nil
}

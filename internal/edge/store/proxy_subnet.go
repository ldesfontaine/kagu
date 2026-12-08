package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// MachineProxySubnets rend la plage réservée d'une machine et les /28 que ses
// services y tiennent déjà (R-D5-15) : de quoi tirer la suivante.
func (db *DB) MachineProxySubnets(ctx context.Context, machineID string) (servicesRange string, taken []string, err error) {
	err = db.sql.QueryRowContext(ctx, `SELECT services_range FROM machines WHERE id = ?`, machineID).Scan(&servicesRange)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, fmt.Errorf("read services range of machine %s: not found", machineID)
	}
	if err != nil {
		return "", nil, fmt.Errorf("read services range: %w", err)
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT proxy_subnet FROM declared_services WHERE machine_id = ? AND proxy_subnet <> '' ORDER BY proxy_subnet`, machineID)
	if err != nil {
		return "", nil, fmt.Errorf("list proxy subnets: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var subnet string
		if err := rows.Scan(&subnet); err != nil {
			return "", nil, fmt.Errorf("scan proxy subnet: %w", err)
		}
		taken = append(taken, subnet)
	}
	if err := rows.Err(); err != nil {
		return "", nil, fmt.Errorf("list proxy subnets: %w", err)
	}
	return servicesRange, taken, nil
}

// errProxySubnetMoved : le service a déjà une autre /28, ou un autre service
// de la machine vient de prendre celle-ci ; le déploiement suivant en tire
// une à jour.
var errProxySubnetMoved = errors.New("proxy subnet changed meanwhile: deploy again")

// HoldDeclaredServiceProxySubnet garde la /28 tirée pour le service, une fois :
// une plage déjà gardée ne change pas, et l'index unique refuse une /28
// qu'un autre service de la machine tient.
func (db *DB) HoldDeclaredServiceProxySubnet(ctx context.Context, id, subnet string) error {
	return db.inTx(ctx, "hold proxy subnet", func(tx *sql.Tx) error {
		var held string
		err := tx.QueryRowContext(ctx, `SELECT proxy_subnet FROM declared_services WHERE id = ?`, id).Scan(&held)
		if errors.Is(err, sql.ErrNoRows) {
			return directory.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read proxy subnet: %w", err)
		}
		if held == subnet {
			return nil
		}
		if held != "" {
			return errProxySubnetMoved
		}
		_, err = tx.ExecContext(ctx, `UPDATE declared_services SET proxy_subnet = ? WHERE id = ?`, subnet, id)
		if isUniqueViolation(err) {
			return errProxySubnetMoved
		}
		if err != nil {
			return fmt.Errorf("hold proxy subnet: %w", err)
		}
		return nil
	})
}

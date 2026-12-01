package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// addressesMigration est la migration qui a posé service_addresses : son
// application date le doublon de public_url que la liste « à traiter » montre.
const addressesMigration = 65

// addressesFromPublicURLs est la suite de la 065, après son SQL, dans la même
// transaction : chaque public_url non vide prend une adresse checked. Un hôte
// et un chemin n'ont qu'un service (R-D5-2) : la plus ancienne déclaration
// prend l'adresse, l'autre garde sa public_url et paraît « à traiter »
// (unmigratedAddresses) ; rien n'est écrit sur une machine.
func addressesFromPublicURLs(ctx context.Context, tx *sql.Tx) error {
	declarations, err := listPublicURLs(ctx, tx)
	if err != nil {
		return err
	}

	now := time.Now().Unix()
	for _, found := range declarations {
		host, path, ok := directory.AddressOfURL(found.publicURL)
		if !ok {
			continue
		}
		suffix, err := ident.New()
		if err != nil {
			return fmt.Errorf("new address id: %w", err)
		}
		// OR IGNORE : le doublon n'a pas d'adresse, UNIQUE(host, path) en est le juge.
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO service_addresses (id, service_id, host, path, kind, created_at)
			VALUES (?, ?, ?, ?, 'checked', ?)`,
			directory.AddressPrefix+suffix, found.serviceID, host, path, now); err != nil {
			return fmt.Errorf("insert address of %s: %w", found.serviceID, err)
		}
	}
	return nil
}

// publicURLDeclaration est un service et la public_url qu'il déclare.
type publicURLDeclaration struct{ serviceID, publicURL string }

// listPublicURLs rend les public_url non vides, la plus ancienne déclaration
// d'abord : c'est elle qui prend l'adresse en cas de doublon.
func listPublicURLs(ctx context.Context, tx *sql.Tx) ([]publicURLDeclaration, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, public_url FROM declared_services WHERE public_url != '' ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list public urls: %w", err)
	}
	defer rows.Close()
	var declarations []publicURLDeclaration
	for rows.Next() {
		var found publicURLDeclaration
		if err := rows.Scan(&found.serviceID, &found.publicURL); err != nil {
			return nil, fmt.Errorf("read public url: %w", err)
		}
		declarations = append(declarations, found)
	}
	return declarations, rows.Err()
}

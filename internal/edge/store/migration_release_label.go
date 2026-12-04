package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// releaseLabelMigration est la migration qui a posé le nom des versions.
const releaseLabelMigration = 76

// labelReleases est la suite de la 076, après son SQL : chaque version
// existante prend le nom que l'écriture lui aurait donné, l'étiquette de
// l'unité principale de son instantané (deploy.MainUnitTag). L'unité de la
// première adresse est celle d'aujourd'hui : la 076 ne sait pas laquelle
// c'était à l'envoi. Une version dont l'instantané ne se lit pas garde le nom
// vide de la colonne.
func labelReleases(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, service_id, snapshot FROM service_releases ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list releases at 076: %w", err)
	}
	type unnamed struct{ id, serviceID, snapshot string }
	releases, err := collect(rows, func(row scanner) (unnamed, error) {
		var release unnamed
		err := row.Scan(&release.id, &release.serviceID, &release.snapshot)
		return release, err
	})
	if err != nil {
		return err
	}
	for _, release := range releases {
		var definition directory.ServiceDefinition
		// Le nom n'est qu'un affichage, que ShownLabels sait déjà rendre pour
		// un instantané illisible : il reste vide plutôt que de bloquer toute
		// la montée (R-B2-3).
		if json.Unmarshal([]byte(release.snapshot), &definition) != nil {
			continue
		}
		addressUnit, err := firstAddressUnitAt76(ctx, tx, release.serviceID)
		if err != nil {
			return err
		}
		label := deploy.MainUnitTag(definition, addressUnit)
		if _, err := tx.ExecContext(ctx, `UPDATE service_releases SET label = ? WHERE id = ?`, label, release.id); err != nil {
			return fmt.Errorf("name release at 076: %w", err)
		}
	}
	return nil
}

// firstAddressUnitAt76 lit l'unité que vise la première adresse du service,
// dans l'ordre de ListAddresses (hôte, chemin), par les seules colonnes
// présentes à la 076 ; vide sans adresse.
func firstAddressUnitAt76(ctx context.Context, tx *sql.Tx, serviceID string) (string, error) {
	var unit string
	err := tx.QueryRowContext(ctx, `SELECT unit_name FROM service_addresses WHERE service_id = ? ORDER BY host, path LIMIT 1`,
		serviceID).Scan(&unit)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read first address at 076: %w", err)
	}
	return unit, nil
}

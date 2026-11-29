package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// checkServiceWrite lit tout ce qui peut refuser l'écriture, du plus
// général au plus précis : la machine, l'environnement, le nom, les clés par
// lesquelles le service sera retrouvé.
func checkServiceWrite(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	var machines int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines WHERE id = ?`, service.MachineID).Scan(&machines)
	if err != nil {
		return fmt.Errorf("find declared service machine: %w", err)
	}
	if machines == 0 {
		return machine.ErrUnknown
	}
	if err := checkPlacement(ctx, tx, service); err != nil {
		return err
	}
	return checkMatchKeys(ctx, tx, service)
}

// checkPlacement juge où le service est rangé : l'environnement existe, un
// service déployé n'est pas laissé nulle part (R-C1-2), son nom est libre là
// où il entre (R-C1-3). Une déclaration et un déplacement le lisent.
func checkPlacement(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if err := checkEnvironmentExists(ctx, tx, service); err != nil {
		return err
	}
	if err := checkDeployedStaysPlaced(ctx, tx, service); err != nil {
		return err
	}
	taken, err := isServiceNameTaken(ctx, tx, service)
	if err != nil {
		return err
	}
	if taken {
		return directory.ErrNameTaken
	}
	return nil
}

// isServiceNameTaken tient R-C1-3 : un nom par environnement et par machine
// pour un service rangé, par machine pour un non rangé, et un non rangé ne
// porte pas le nom d'un rangé de sa machine. Les deux premiers ont leur index
// unique ; le troisième, seul le code le voit.
func isServiceNameTaken(ctx context.Context, tx *sql.Tx, service directory.Service) (bool, error) {
	var others int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM declared_services WHERE machine_id = ? AND name = ? AND id != ?
		AND (environment_id IS NULL OR ? IS NULL OR environment_id = ?)`,
		service.MachineID, service.Name, service.ID,
		nullableString(service.EnvironmentID), nullableString(service.EnvironmentID)).Scan(&others)
	if err != nil {
		return false, fmt.Errorf("check declared service name: %w", err)
	}
	return others > 0, nil
}

// Le nom du conteneur et l'unité systemd retrouvent le service parmi ce que
// la machine montre : deux services ne les partagent pas, ni deux unités du
// même service.
type matchKey struct {
	column string
	value  string
}

func matchKeysOf(unit directory.Unit) []matchKey {
	keys := []matchKey{}
	if unit.ContainerName != "" {
		keys = append(keys, matchKey{column: "container_name", value: unit.ContainerName})
	}
	if unit.SystemdUnit != "" {
		keys = append(keys, matchKey{column: "systemd_unit", value: unit.SystemdUnit})
	}
	return keys
}

func checkMatchKeys(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if err := checkComposeServices(ctx, tx, service); err != nil {
		return err
	}
	seen := map[matchKey]bool{}
	for _, unit := range service.Units {
		for _, key := range matchKeysOf(unit) {
			if seen[key] {
				return directory.ErrUnitKeyDuplicate
			}
			seen[key] = true
			taken, err := isMatchKeyTaken(ctx, tx, service, key)
			if err != nil {
				return err
			}
			if taken {
				return directory.ErrMatchKeyTaken
			}
		}
	}
	return nil
}

// Un service Compose (projet et nom d'unité) se déclare une fois par
// machine : deux services peuvent partager un projet, pas un service Compose,
// sans quoi le rattachement serait ambigu.
func checkComposeServices(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if service.Origin != directory.OriginCompose {
		return nil
	}
	for _, unit := range service.Units {
		var others int
		err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM service_units u JOIN declared_services s ON s.id = u.service_id
			WHERE s.machine_id = ? AND s.origin = ? AND s.compose_project = ? AND u.name = ? AND s.id != ?`,
			service.MachineID, string(directory.OriginCompose), service.ComposeProject, unit.Name, service.ID).Scan(&others)
		if err != nil {
			return fmt.Errorf("check compose service: %w", err)
		}
		if others > 0 {
			return directory.ErrComposeServiceTaken
		}
	}
	return nil
}

// Une requête par colonne, entière : le nom de la colonne ne se colle pas
// à une requête.
var matchKeyQueries = map[string]string{
	"container_name": `
		SELECT COUNT(*) FROM service_units u JOIN declared_services s ON s.id = u.service_id
		WHERE s.machine_id = ? AND s.id != ? AND u.container_name = ?`,
	"systemd_unit": `
		SELECT COUNT(*) FROM service_units u JOIN declared_services s ON s.id = u.service_id
		WHERE s.machine_id = ? AND s.id != ? AND u.systemd_unit = ?`,
}

func isMatchKeyTaken(ctx context.Context, tx *sql.Tx, service directory.Service, key matchKey) (bool, error) {
	var others int
	err := tx.QueryRowContext(ctx, matchKeyQueries[key.column], service.MachineID, service.ID, key.value).Scan(&others)
	if err != nil {
		return false, fmt.Errorf("check %s: %w", key.column, err)
	}
	return others > 0, nil
}

// À l'édition, une unité sans identifiant est nouvelle ; une unité qui en
// porte un doit être, dans cette transaction, une unité de ce service, et
// n'y figurer qu'une fois. Sinon elle serait créée sous un identifiant que
// l'appelant a choisi, ou volée à un autre service.
func checkUnitsBelong(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	seen := make(map[string]bool, len(service.Units))
	for _, unit := range service.Units {
		if unit.ID == "" {
			continue
		}
		if seen[unit.ID] {
			return directory.ErrUnitInvalid
		}
		seen[unit.ID] = true
		var owner string
		err := tx.QueryRowContext(ctx, `SELECT service_id FROM service_units WHERE id = ?`, unit.ID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return directory.ErrUnitInvalid
		}
		if err != nil {
			return fmt.Errorf("find unit owner: %w", err)
		}
		if owner != service.ID {
			return directory.ErrUnitInvalid
		}
	}
	return nil
}

// checkDeployedStaysPlaced tient R-C1-2 à l'écriture : un service déployé
// (isDeployedService, QA-24) ne se range nulle part.
func checkDeployedStaysPlaced(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if service.EnvironmentID != "" {
		return nil
	}
	deployed, err := isDeployedService(ctx, tx, service.ID)
	if err != nil {
		return err
	}
	if deployed {
		return directory.ErrManagedUnplaced
	}
	return nil
}

// DeployedServiceIDs rend les services déclarés qui sont déployés
// (isDeployedService, QA-24) : le plan d'apply refuse d'en laisser un sans
// environnement (R-C1-2) avant d'écrire quoi que ce soit.
func (db *DB) DeployedServiceIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id FROM declared_services ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list declared services: %w", err)
	}
	ids, err := collect(rows, scanString)
	if err != nil {
		return nil, err
	}
	deployed := map[string]bool{}
	for _, id := range ids {
		found, err := isDeployedService(ctx, db.sql, id)
		if err != nil {
			return nil, err
		}
		if found {
			deployed[id] = true
		}
	}
	return deployed, nil
}

func checkEnvironmentExists(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if service.EnvironmentID == "" {
		return nil
	}
	var found int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM environments WHERE id = ?`, service.EnvironmentID).Scan(&found)
	if err != nil {
		return fmt.Errorf("find environment: %w", err)
	}
	if found == 0 {
		return directory.ErrEnvironmentInvalid
	}
	return nil
}

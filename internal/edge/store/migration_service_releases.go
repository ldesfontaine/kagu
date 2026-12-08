package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// migrationActor : l'auteur des versions que la 069 écrit.
var migrationActor = audit.Rule("migration")

// openActiveReleases est la suite de la 069, après son SQL : chaque service
// géré reçoit sa version 1, active, instantané de la déclaration
// d'aujourd'hui (deploy.SnapshotOf), que rien n'a jugée. Aucun run ne la
// porte, aucune empreinte de fichier envoyé n'est connue.
func openActiveReleases(ctx context.Context, tx *sql.Tx) error {
	definitions, err := readManagedDefinitionsAt69(ctx, tx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, managed := range definitions {
		snapshot, err := deploy.SnapshotOf(managed.definition, nil)
		if err != nil {
			return err
		}
		id, err := ident.New()
		if err != nil {
			return fmt.Errorf("generate release id: %w", err)
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO service_releases (id, service_id, number, state, snapshot, judged_by, actor_kind, actor_name, requested_at, settled_at)
			VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
			id, managed.id, string(deploy.ReleaseActive), string(snapshot), deploy.JudgedByNone,
			string(migrationActor.Kind), migrationActor.Name, now, now)
		if err != nil {
			return fmt.Errorf("write first release: %w", err)
		}
	}
	return nil
}

// managedDefinition : un service géré et sa déclaration, lue à la 069.
type managedDefinition struct {
	id         string
	definition directory.ServiceDefinition
}

// readManagedDefinitionsAt69 lit la déclaration des services gérés par les
// seules colonnes présentes à la 069, jamais par les lectures du code
// courant (declaredServiceColumns, unitColumns) : une colonne changée plus
// tard ne casse pas la montée d'une base d'avant.
func readManagedDefinitionsAt69(ctx context.Context, tx *sql.Tx) ([]managedDefinition, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, machine_id, name, title, nature, category, origin, compose_project, COALESCE(environment_id, '')
		FROM declared_services WHERE mode = ? ORDER BY id`, string(directory.ModeManaged))
	if err != nil {
		return nil, fmt.Errorf("list managed services: %w", err)
	}
	services, err := collect(rows, func(row scanner) (managedDefinition, error) {
		var managed managedDefinition
		var nature, category, origin string
		definition := &managed.definition
		err := row.Scan(&managed.id, &definition.MachineID, &definition.Name, &definition.Title, &nature, &category, &origin,
			&definition.ComposeProject, &definition.EnvironmentID)
		definition.Nature, definition.Category, definition.Origin = directory.Nature(nature), directory.Category(category), directory.Origin(origin)
		return managed, err
	})
	if err != nil {
		return nil, err
	}
	for index := range services {
		definition := &services[index].definition
		if definition.Provides, err = readProvidesAt69(ctx, tx, services[index].id); err != nil {
			return nil, err
		}
		if definition.Units, err = readUnitsAt69(ctx, tx, services[index].id); err != nil {
			return nil, err
		}
	}
	return services, nil
}

func readProvidesAt69(ctx context.Context, tx *sql.Tx, serviceID string) ([]directory.Capability, error) {
	rows, err := tx.QueryContext(ctx, `SELECT capability FROM service_provides WHERE service_id = ? ORDER BY capability`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list provides at 069: %w", err)
	}
	return collect(rows, func(row scanner) (directory.Capability, error) {
		var capability string
		err := row.Scan(&capability)
		return directory.Capability(capability), err
	})
}

func readUnitsAt69(ctx context.Context, tx *sql.Tx, serviceID string) ([]directory.UnitDefinition, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, kind, image, version, digest, container_name, systemd_unit, ports, data_path,
			env, expose, depends_on, health, update_policy
		FROM service_units WHERE service_id = ? ORDER BY position, id`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list units at 069: %w", err)
	}
	return collect(rows, scanUnitAt69)
}

// scanUnitAt69 : les colonnes JSON d'une unité telles que la 067 les a
// posées ; des variables vides ou une santé vide n'en sont pas.
func scanUnitAt69(row scanner) (directory.UnitDefinition, error) {
	var unit directory.UnitDefinition
	var kind, policy, ports, dataPath, env, expose, dependsOn, health string
	err := row.Scan(&unit.ID, &unit.Name, &kind, &unit.Image, &unit.Version, &unit.Digest, &unit.ContainerName, &unit.SystemdUnit,
		&ports, &dataPath, &env, &expose, &dependsOn, &health, &policy)
	if err != nil {
		return directory.UnitDefinition{}, err
	}
	unit.Kind, unit.UpdatePolicy = directory.UnitKind(kind), container.UpdatePolicy(policy)
	for _, field := range []struct {
		text   string
		target any
	}{{ports, &unit.Ports}, {env, &unit.Env}, {expose, &unit.Expose}, {dependsOn, &unit.DependsOn}} {
		if err := json.Unmarshal([]byte(field.text), field.target); err != nil {
			return directory.UnitDefinition{}, fmt.Errorf("decode unit at 069: %w", err)
		}
	}
	// La 072 fait de même à la déclaration : data_path devient le dossier
	// « data », rangé sous le nom de l'unité. Commande, entrypoint et limite
	// de mémoire n'existent pas encore.
	if dataPath != "" {
		unit.DataMounts = []directory.DataMount{{Name: directory.DataPathMount, Path: dataPath, Dir: unit.Name}}
	}
	// Une unité sans variable n'en déclare aucune : comme à l'édition.
	if len(unit.Env) == 0 {
		unit.Env = nil
	}
	if health != "" {
		if err := json.Unmarshal([]byte(health), &unit.Health); err != nil {
			return directory.UnitDefinition{}, fmt.Errorf("decode unit health at 069: %w", err)
		}
	}
	return unit, nil
}

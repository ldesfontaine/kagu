package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const unitColumns = `id, service_id, name, kind, image, version, digest, container_name, systemd_unit, ports, data_mounts,
	command, entrypoint, memory_limit_mb, env, env_help, expose, depends_on, health, join_proxy, conf_dir, update_policy, pre_deploy, migrates_on_start`

// rewriteUnits garde les unités dont l'identifiant est donné, supprime les
// autres, crée les nouvelles. Le nom d'une unité est unique dans son
// service : deux unités qui échangent leurs noms se croiseraient en
// route, donc chaque unité gardée prend d'abord un nom que le motif des
// noms interdit (« ~ » et son identifiant), puis son vrai nom.
func rewriteUnits(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	units := make([]directory.Unit, len(service.Units))
	given := make(map[string]bool, len(service.Units))
	for index, unit := range service.Units {
		if unit.ID == "" {
			id, err := directory.NewID(directory.UnitPrefix)
			if err != nil {
				return fmt.Errorf("generate unit id: %w", err)
			}
			unit.ID = id
		}
		unit.ServiceID = service.ID
		units[index] = unit
		given[unit.ID] = true
	}
	existing, err := unitIDsOf(ctx, tx, service.ID)
	if err != nil {
		return err
	}
	for id := range existing {
		if given[id] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_units WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete unit: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE service_units SET name = '~' || id WHERE service_id = ?`, service.ID); err != nil {
		return fmt.Errorf("park unit names: %w", err)
	}
	for position, unit := range units {
		write := insertUnit
		if existing[unit.ID] {
			write = updateUnit
		}
		if err := write(ctx, tx, unit, position); err != nil {
			return err
		}
	}
	return rewriteFiles(ctx, tx, service)
}

func unitIDsOf(ctx context.Context, tx *sql.Tx, serviceID string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM service_units WHERE service_id = ?`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("list unit ids: %w", err)
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// unitTexts : les colonnes JSON d'une unité. Une liste ou une carte vide
// s'écrit [] ou {}, un contrôle de santé absent s'écrit vide : la base ne
// porte jamais NULL.
type unitTexts struct {
	ports, dataMounts, command, entrypoint, env, envHelp, expose, dependsOn, health, preDeploy string
}

func textsOf(unit directory.Unit) (unitTexts, error) {
	var texts unitTexts
	var err error
	if texts.ports, err = jsonText(nonNil(unit.Ports)); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit ports: %w", err)
	}
	mounts := unit.DataMounts
	if mounts == nil {
		mounts = []directory.DataMount{}
	}
	if texts.dataMounts, err = jsonText(mounts); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit data mounts: %w", err)
	}
	if texts.command, err = jsonText(nonNil(unit.Command)); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit command: %w", err)
	}
	if texts.entrypoint, err = jsonText(nonNil(unit.Entrypoint)); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit entrypoint: %w", err)
	}
	env := unit.Env
	if env == nil {
		env = map[string]string{}
	}
	if texts.env, err = jsonText(env); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit env: %w", err)
	}
	envHelp := unit.EnvHelp
	if envHelp == nil {
		envHelp = map[string]string{}
	}
	if texts.envHelp, err = jsonText(envHelp); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit env_help: %w", err)
	}
	if texts.expose, err = jsonText(nonNil(unit.Expose)); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit expose: %w", err)
	}
	if texts.dependsOn, err = jsonText(nonNil(unit.DependsOn)); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit depends_on: %w", err)
	}
	preDeploy := unit.PreDeploy
	if preDeploy == nil {
		preDeploy = [][]string{}
	}
	if texts.preDeploy, err = jsonText(preDeploy); err != nil {
		return unitTexts{}, fmt.Errorf("encode unit pre_deploy: %w", err)
	}
	if unit.Health != nil {
		if texts.health, err = jsonText(unit.Health); err != nil {
			return unitTexts{}, fmt.Errorf("encode unit health: %w", err)
		}
	}
	return texts, nil
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func jsonText(value any) (string, error) {
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

func insertUnit(ctx context.Context, tx *sql.Tx, unit directory.Unit, position int) error {
	texts, err := textsOf(unit)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO service_units (id, service_id, name, kind, image, version, digest,
			container_name, systemd_unit, ports, data_mounts, command, entrypoint, memory_limit_mb,
			env, env_help, expose, depends_on, health, join_proxy, conf_dir, update_policy, pre_deploy, migrates_on_start, position)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		unit.ID, unit.ServiceID, unit.Name, string(unit.Kind), unit.Image, unit.Version, unit.Digest,
		unit.ContainerName, unit.SystemdUnit, texts.ports, texts.dataMounts, texts.command, texts.entrypoint, unit.MemoryLimitMB,
		texts.env, texts.envHelp, texts.expose, texts.dependsOn, texts.health, unit.JoinProxy, unit.ConfDir, string(unit.UpdatePolicy),
		texts.preDeploy, unit.MigratesOnStart, position)
	if err != nil {
		return fmt.Errorf("insert unit: %w", err)
	}
	return nil
}

func updateUnit(ctx context.Context, tx *sql.Tx, unit directory.Unit, position int) error {
	texts, err := textsOf(unit)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE service_units SET name = ?, kind = ?, image = ?, version = ?, digest = ?,
			container_name = ?, systemd_unit = ?, ports = ?, data_mounts = ?, command = ?, entrypoint = ?,
			memory_limit_mb = ?, env = ?, env_help = ?, expose = ?, depends_on = ?, health = ?, join_proxy = ?, conf_dir = ?, update_policy = ?,
			pre_deploy = ?, migrates_on_start = ?, position = ?
		WHERE id = ?`,
		unit.Name, string(unit.Kind), unit.Image, unit.Version, unit.Digest,
		unit.ContainerName, unit.SystemdUnit, texts.ports, texts.dataMounts, texts.command, texts.entrypoint,
		unit.MemoryLimitMB, texts.env, texts.envHelp, texts.expose, texts.dependsOn, texts.health, unit.JoinProxy, unit.ConfDir, string(unit.UpdatePolicy),
		texts.preDeploy, unit.MigratesOnStart, position, unit.ID)
	if err != nil {
		return fmt.Errorf("update unit: %w", err)
	}
	return nil
}

func listUnits(ctx context.Context, q querier, scope partsScope) ([]directory.Unit, error) {
	where, args := scope.where(`service_id`)
	query := `SELECT ` + unitColumns + ` FROM service_units` + where + ` ORDER BY service_id, position, id` // #nosec G202 -- des conditions fixes, les valeurs sont liées.
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list units: %w", err)
	}
	return collect(rows, scanUnit)
}

func scanUnit(row scanner) (directory.Unit, error) {
	var unit directory.Unit
	var kind, policy string
	var texts unitTexts
	err := row.Scan(&unit.ID, &unit.ServiceID, &unit.Name, &kind, &unit.Image, &unit.Version, &unit.Digest,
		&unit.ContainerName, &unit.SystemdUnit, &texts.ports, &texts.dataMounts, &texts.command, &texts.entrypoint,
		&unit.MemoryLimitMB, &texts.env, &texts.envHelp, &texts.expose, &texts.dependsOn, &texts.health, &unit.JoinProxy, &unit.ConfDir, &policy,
		&texts.preDeploy, &unit.MigratesOnStart)
	if err != nil {
		return directory.Unit{}, err
	}
	unit.Kind = directory.UnitKind(kind)
	unit.UpdatePolicy = container.UpdatePolicy(policy)
	if err := texts.decodeInto(&unit); err != nil {
		return directory.Unit{}, err
	}
	return unit, nil
}

// decodeInto relit les colonnes JSON : une liste vide reste une liste, une
// carte vide reste nil, un contrôle de santé vide reste absent. Aucun
// dossier, aucune commande : nil.
func (texts unitTexts) decodeInto(unit *directory.Unit) error {
	var err error
	if unit.Ports, err = decodeList("ports", texts.ports); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(texts.dataMounts), &unit.DataMounts); err != nil {
		return fmt.Errorf("decode unit data mounts: %w", err)
	}
	if len(unit.DataMounts) == 0 {
		unit.DataMounts = nil
	}
	if err := json.Unmarshal([]byte(texts.command), &unit.Command); err != nil {
		return fmt.Errorf("decode unit command: %w", err)
	}
	if err := json.Unmarshal([]byte(texts.entrypoint), &unit.Entrypoint); err != nil {
		return fmt.Errorf("decode unit entrypoint: %w", err)
	}
	if len(unit.Command) == 0 {
		unit.Command = nil
	}
	if len(unit.Entrypoint) == 0 {
		unit.Entrypoint = nil
	}
	if unit.Expose, err = decodeList("expose", texts.expose); err != nil {
		return err
	}
	if unit.DependsOn, err = decodeList("depends_on", texts.dependsOn); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(texts.env), &unit.Env); err != nil {
		return fmt.Errorf("decode unit env: %w", err)
	}
	if len(unit.Env) == 0 {
		unit.Env = nil
	}
	if err := json.Unmarshal([]byte(texts.envHelp), &unit.EnvHelp); err != nil {
		return fmt.Errorf("decode unit env_help: %w", err)
	}
	if len(unit.EnvHelp) == 0 {
		unit.EnvHelp = nil
	}
	if err := json.Unmarshal([]byte(texts.preDeploy), &unit.PreDeploy); err != nil {
		return fmt.Errorf("decode unit pre_deploy: %w", err)
	}
	if len(unit.PreDeploy) == 0 {
		unit.PreDeploy = nil
	}
	if texts.health != "" {
		unit.Health = &agentwire.ComposeHealth{}
		if err := json.Unmarshal([]byte(texts.health), unit.Health); err != nil {
			return fmt.Errorf("decode unit health: %w", err)
		}
	}
	return nil
}

func decodeList(column, text string) ([]string, error) {
	values := []string{}
	if err := json.Unmarshal([]byte(text), &values); err != nil {
		return nil, fmt.Errorf("decode unit %s: %w", column, err)
	}
	return values, nil
}

func (db *DB) GetUnit(ctx context.Context, id string) (directory.Unit, error) {
	unit, err := scanUnit(db.sql.QueryRowContext(ctx, `SELECT `+unitColumns+` FROM service_units WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return directory.Unit{}, directory.ErrUnitNotFound
	}
	return unit, err
}

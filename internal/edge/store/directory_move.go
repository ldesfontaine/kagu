package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// MoveDeclaredService range le service ailleurs, dans une transaction : le
// projet neuf d'abord s'il y en a un, puis les refus d'un rangement
// (checkPlacement), l'environnement écrit, et le choix d'après la migration
// retiré. Rien d'autre ne change : ni nom, ni machine, ni unités (R-C1-4).
func (db *DB) MoveDeclaredService(ctx context.Context, move directory.Move) error {
	return db.inTx(ctx, "move declared service", func(tx *sql.Tx) error {
		return moveInTx(ctx, tx, move)
	})
}

// moveInTx est le corps du déplacement, dans la transaction de l'appelant.
func moveInTx(ctx context.Context, tx *sql.Tx, move directory.Move) error {
	var service directory.Service
	err := tx.QueryRowContext(ctx, `SELECT id, machine_id, name FROM declared_services WHERE id = ?`, move.ServiceID).
		Scan(&service.ID, &service.MachineID, &service.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return directory.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("find declared service: %w", err)
	}
	if move.NewProject != nil {
		if err := insertProject(ctx, tx, *move.NewProject); err != nil {
			return err
		}
	}
	service.EnvironmentID = move.EnvironmentID
	if err := checkPlacement(ctx, tx, service); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE declared_services SET environment_id = ?, updated_at = ? WHERE id = ?`,
		nullableString(move.EnvironmentID), move.UpdatedAt.Unix(), move.ServiceID)
	if err != nil {
		return fmt.Errorf("move declared service: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM placement_choices WHERE service_id = ?`, move.ServiceID); err != nil {
		return fmt.Errorf("clear placement choice: %w", err)
	}
	return nil
}

// ListPlacementChoices rend les choix d'après la migration, par nom de
// service puis de machine, chacun avec ses projets proposables : le proposé
// d'abord, puis ses anciens projets par nom, chacun avec son principal s'il
// existe.
func (db *DB) ListPlacementChoices(ctx context.Context) ([]directory.PlacementChoice, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT c.service_id, s.name, m.name, c.former_name, c.former_projects, c.proposed_project, c.applied
		FROM placement_choices c JOIN declared_services s ON s.id = c.service_id JOIN machines m ON m.id = s.machine_id
		ORDER BY s.name, m.name, c.service_id`)
	if err != nil {
		return nil, fmt.Errorf("list placement choices: %w", err)
	}
	choices, err := collect(rows, scanPlacementChoice)
	if err != nil {
		return nil, err
	}
	mains, err := db.mainEnvironmentsByProjectName(ctx)
	if err != nil {
		return nil, err
	}
	for index, choice := range choices {
		choices[index].Options = placementOptions(choice, mains)
	}
	return choices, nil
}

func scanPlacementChoice(row scanner) (directory.PlacementChoice, error) {
	var choice directory.PlacementChoice
	var formerProjects string
	err := row.Scan(&choice.ServiceID, &choice.ServiceName, &choice.MachineName, &choice.FormerName,
		&formerProjects, &choice.ProposedProject, &choice.Applied)
	if err != nil {
		return directory.PlacementChoice{}, err
	}
	if err := json.Unmarshal([]byte(formerProjects), &choice.FormerProjects); err != nil {
		return directory.PlacementChoice{}, fmt.Errorf("read former projects of %s: %w", choice.ServiceID, err)
	}
	return choice, nil
}

// placementOptions : le projet proposé, puis les anciens qui ne le sont pas.
func placementOptions(choice directory.PlacementChoice, mains map[string]string) []directory.PlacementOption {
	names := []string{choice.ProposedProject}
	for _, name := range slices.Sorted(slices.Values(choice.FormerProjects)) {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	options := make([]directory.PlacementOption, 0, len(names))
	for _, name := range names {
		options = append(options, directory.PlacementOption{ProjectName: name, EnvironmentID: mains[name]})
	}
	return options
}

// mainEnvironmentsByProjectName rend le principal de chaque projet, par nom.
func (db *DB) mainEnvironmentsByProjectName(ctx context.Context) (map[string]string, error) {
	return db.pairs(ctx, "list main environments", `
		SELECT p.name, e.id FROM projects p JOIN environments e ON e.project_id = p.id AND e.main = 1`)
}

// SetEnvironmentBackup écrit la case « sauvegarder cet environnement » et rend
// l'environnement tel qu'il était ; ErrEnvironmentNotFound s'il n'existe pas.
func (db *DB) SetEnvironmentBackup(ctx context.Context, id string, backup bool) (directory.EnvironmentBackup, error) {
	var before directory.EnvironmentBackup
	err := db.inTx(ctx, "setting an environment backup", func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT e.id, e.name, p.name, e.backup FROM environments e JOIN projects p ON p.id = e.project_id WHERE e.id = ?`, id).
			Scan(&before.ID, &before.Name, &before.ProjectName, &before.Backup)
		if errors.Is(err, sql.ErrNoRows) {
			return directory.ErrEnvironmentNotFound
		}
		if err != nil {
			return fmt.Errorf("read environment backup: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE environments SET backup = ? WHERE id = ?`, backup, id); err != nil {
			return fmt.Errorf("set environment backup: %w", err)
		}
		return nil
	})
	return before, err
}

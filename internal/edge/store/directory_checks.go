package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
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
	if err := checkComposeProjectFree(ctx, tx, service.ID, service.MachineID, service.ComposeProject); err != nil {
		return err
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

// checkComposeProjectFree : le projet Compose d'un service géré ou libre
// n'est qu'à lui sur sa machine (D1 §5) ; un autre service qui le
// déclarerait se rattacherait à ses conteneurs.
func checkComposeProjectFree(ctx context.Context, tx *sql.Tx, serviceID, machineID, composeProject string) error {
	var others int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM declared_services
		WHERE machine_id = ? AND compose_project = ? AND id != ? AND `+managedCondition,
		machineID, composeProject, serviceID).Scan(&others)
	if err != nil {
		return fmt.Errorf("check compose project: %w", err)
	}
	if others > 0 {
		return directory.ErrComposeProjectTaken
	}
	return nil
}

// checkProjectFolderFree : le dossier d'un projet n'est jamais celui d'un
// service (R-D1-7, ARB-40). Un service d'avant la règle garde son dossier à
// un étage ; un projet du même nom y écrirait ses services, et la sauvegarde
// de l'autre les emporterait.
func checkProjectFolderFree(ctx context.Context, tx *sql.Tx, machineID, folder string) error {
	projectFolder, nested := agentwire.ProjectFolderOf(folder)
	if !nested {
		return nil
	}
	var others int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM declared_services
		WHERE machine_id = ? AND folder = ? AND `+managedCondition,
		machineID, projectFolder).Scan(&others)
	if err != nil {
		return fmt.Errorf("check project folder: %w", err)
	}
	if others > 0 {
		return directory.ErrProjectFolderTaken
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

// managedCondition : un service géré ou libre, dont le dossier est à lui
// (R-D1-1). Une condition fixe du code, jamais une valeur reçue.
const managedCondition = `mode IN ('managed', 'free')`

// isManagedService : le service est géré ou libre. Depuis la 062, c'est le
// mode qui dit « déployé », plus les runs purgés à 90 jours.
func isManagedService(ctx context.Context, q planQuerier, serviceID string) (bool, error) {
	var managed int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM declared_services WHERE id = ? AND `+managedCondition, serviceID).Scan(&managed)
	if err != nil {
		return false, fmt.Errorf("read service mode: %w", err)
	}
	return managed > 0, nil
}

// checkDeployedStaysPlaced tient R-C1-2 à l'écriture : un service géré ou
// libre (isManagedService) ne se range nulle part.
func checkDeployedStaysPlaced(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if service.EnvironmentID != "" {
		return nil
	}
	managed, err := isManagedService(ctx, tx, service.ID)
	if err != nil {
		return err
	}
	if managed {
		return directory.ErrManagedUnplaced
	}
	return nil
}

// DeployedServiceIDs rend les services gérés ou libres (isManagedService) :
// le plan d'apply refuse d'en laisser un sans environnement (R-C1-2) avant
// d'écrire quoi que ce soit.
func (db *DB) DeployedServiceIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT id FROM declared_services WHERE `+managedCondition+` ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list managed services: %w", err)
	}
	ids, err := collect(rows, scanString)
	if err != nil {
		return nil, err
	}
	deployed := map[string]bool{}
	for _, id := range ids {
		deployed[id] = true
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

// ManageDeclaredService fige le dossier d'un service et le passe en
// « managed », « declared » (R-D1-1, R-OBJ-7) : son projet Compose devient
// celui qui se déduit du dossier. Le service est déjà rangé (R-D1-9) : un
// service non rangé est refusé ; un service déjà géré ou libre garde son
// dossier, rien n'est écrit. L'index declared_services_folder refuse un dossier déjà pris ;
// checkProjectFolderFree, un projet dont le dossier est celui d'un service.
func (db *DB) ManageDeclaredService(ctx context.Context, id, folder, composeProject string, at time.Time) error {
	return db.inTx(ctx, "manage declared service", func(tx *sql.Tx) error {
		var machineID string
		var placed, managed bool
		err := tx.QueryRowContext(ctx, `
			SELECT machine_id, environment_id IS NOT NULL, `+managedCondition+` FROM declared_services WHERE id = ?`, id).
			Scan(&machineID, &placed, &managed)
		if errors.Is(err, sql.ErrNoRows) {
			return directory.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read declared service: %w", err)
		}
		if managed {
			return nil
		}
		if !placed {
			return directory.ErrManagedUnplaced
		}
		if err := checkComposeProjectFree(ctx, tx, id, machineID, composeProject); err != nil {
			return err
		}
		if err := checkProjectFolderFree(ctx, tx, machineID, folder); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE declared_services SET mode = ?, life = ?, folder = ?, compose_project = ?, updated_at = ? WHERE id = ?`,
			string(directory.ModeManaged), string(directory.LifeDeclared), folder, composeProject, at.Unix(), id)
		if isUniqueViolation(err) {
			return directory.ErrFolderTaken
		}
		if err != nil {
			return fmt.Errorf("manage declared service: %w", err)
		}
		return nil
	})
}

// SetDeclaredServiceLife pose la vie d'un service géré ou libre ; faux pour
// un service observé ou absent, ou déjà dans cette vie.
func (db *DB) SetDeclaredServiceLife(ctx context.Context, id string, life directory.Life) (bool, error) {
	result, err := db.sql.ExecContext(ctx, `
		UPDATE declared_services SET life = ? WHERE id = ? AND life != ? AND `+managedCondition, string(life), id, string(life))
	if err != nil {
		return false, fmt.Errorf("set declared service life: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("set declared service life: %w", err)
	}
	return changed > 0, nil
}

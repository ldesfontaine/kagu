package store

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// manageDeployedServices est la suite de la 062, après son SQL. Un service
// Compose déjà déployé passe en « managed », « running », et garde son
// dossier à un étage : son projet Compose (R-OBJ-7). Après elle, « déployé »
// se lit dans le mode, plus dans les runs qui partent à 90 jours. Un service
// passé en « managed » sans environnement est rangé dans la même transaction
// (R-D1-9), comme au pas 3 de la 061.
func manageDeployedServices(ctx context.Context, tx *sql.Tx) error {
	candidates, err := readDeployedComposeServices(ctx, tx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, service := range keepAloneInTheirFolder(candidates) {
		if !service.placed {
			if err := placeInOwnProject(ctx, tx, service.unfiled, now); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE declared_services SET mode = ?, life = ?, folder = compose_project WHERE id = ?`,
			string(directory.ModeManaged), string(directory.LifeRunning), service.unfiled.id); err != nil {
			return fmt.Errorf("manage deployed service: %w", err)
		}
	}
	return checkNoManagedServiceUnplaced(ctx, tx)
}

// deployedComposeService : un service Compose déjà déployé, et ce que la
// migration lit de lui.
type deployedComposeService struct {
	unfiled        unfiledService
	machineID      string
	composeProject string
	placed         bool
}

// readDeployedComposeServices rend les services Compose que le déploiement a
// écrits sur leur machine : par leurs runs (deploy.Deployed), ou par un
// conteneur qui porte leur label et a été lancé de <racine>/<projet>.
func readDeployedComposeServices(ctx context.Context, tx *sql.Tx) ([]deployedComposeService, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.name, m.name, s.environment_id IS NULL
			AND EXISTS (SELECT 1 FROM placement_choices WHERE service_id = s.id AND applied = 0),
			s.machine_id, s.compose_project, s.environment_id IS NOT NULL,
			COALESCE((SELECT root_dir FROM agents WHERE machine_id = s.machine_id AND revoked_at IS NULL), ?)
		FROM declared_services s JOIN machines m ON m.id = s.machine_id
		WHERE s.origin = ? ORDER BY s.machine_id, s.compose_project, s.id`,
		brand.WorkspaceRoot, string(directory.OriginCompose))
	if err != nil {
		return nil, fmt.Errorf("read compose services: %w", err)
	}
	type composeService struct {
		deployedComposeService
		root string
	}
	services, err := collect(rows, func(row scanner) (composeService, error) {
		var service composeService
		err := row.Scan(&service.unfiled.id, &service.unfiled.name, &service.unfiled.machineName, &service.unfiled.awaitsChoice,
			&service.machineID, &service.composeProject, &service.placed, &service.root)
		return service, err
	})
	if err != nil {
		return nil, err
	}
	var deployed []deployedComposeService
	for _, service := range services {
		found, err := isDeployedInItsFolder(ctx, tx, service.unfiled.id, path.Join(service.root, service.composeProject))
		if err != nil {
			return nil, err
		}
		if found {
			deployed = append(deployed, service.deployedComposeService)
		}
	}
	return deployed, nil
}

// isDeployedInItsFolder : le prédicat de la 062 (D1 §5). Un label seul ne
// suffit pas : le conteneur doit avoir été lancé du dossier que le
// déploiement écrit.
func isDeployedInItsFolder(ctx context.Context, tx *sql.Tx, serviceID, folder string) (bool, error) {
	deployed, err := isDeployedByItsRuns(ctx, tx, serviceID)
	if err != nil || deployed {
		return deployed, err
	}
	var labelled int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM containers WHERE label_service = ? AND compose_dir = ?`,
		serviceID, folder).Scan(&labelled)
	if err != nil {
		return false, fmt.Errorf("read service label: %w", err)
	}
	return labelled > 0, nil
}

// keepAloneInTheirFolder écarte les services qui tomberaient à plusieurs dans
// le même dossier d'une machine : l'index les refuserait, ils restent
// « observed » et l'écran le dit (D1 §5). services est rangé par machine
// puis par projet Compose.
func keepAloneInTheirFolder(services []deployedComposeService) []deployedComposeService {
	var alone []deployedComposeService
	for index, service := range services {
		sameAsBefore := index > 0 && sameFolder(services[index-1], service)
		sameAsAfter := index+1 < len(services) && sameFolder(services[index+1], service)
		if !sameAsBefore && !sameAsAfter {
			alone = append(alone, service)
		}
	}
	return alone
}

func sameFolder(a, b deployedComposeService) bool {
	return a.machineID == b.machineID && a.composeProject == b.composeProject
}

// checkNoManagedServiceUnplaced refuse la migration si un service géré ou
// libre reste sans environnement (R-D1-9) : rien n'est alors écrit.
func checkNoManagedServiceUnplaced(ctx context.Context, tx *sql.Tx) error {
	var unplaced int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM declared_services WHERE `+managedCondition+` AND environment_id IS NULL`).Scan(&unplaced)
	if err != nil {
		return fmt.Errorf("check managed services placed: %w", err)
	}
	if unplaced > 0 {
		return fmt.Errorf("%d managed services would be left without environment", unplaced)
	}
	return nil
}

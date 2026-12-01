package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// placeFormerMemberships est la suite de la 061, après son SQL (pas 1, 2 et
// 7), dans la même transaction. Aucune appartenance ne se perd (R-C1-8) :
// chaque ligne de l'ancienne project_services, copiée dans
// temp.former_memberships, devient un rangement ou un choix, et la migration
// le vérifie avant de finir. Elle n'échoue jamais pour un nom : un nom pris se
// suffixe, et la liste des choix le dit.
func placeFormerMemberships(ctx context.Context, tx *sql.Tx) error {
	now := time.Now().Unix()
	shared, err := readSharedServices(ctx, tx)
	if err != nil {
		return err
	}
	// Pas 6 avant tout renommage : les composants figés portent les noms que
	// la page montrait.
	if err := freezePagesLosingServices(ctx, tx, shared, now); err != nil {
		return err
	}
	if err := giveProjectsToUnfiledDeployed(ctx, tx, now); err != nil {
		return err
	}
	for _, service := range shared {
		if err := placeSharedService(ctx, tx, service, now); err != nil {
			return err
		}
	}
	if err := checkEveryMembershipKept(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE temp.former_memberships`); err != nil {
		return fmt.Errorf("drop former memberships: %w", err)
	}
	return nil
}

// checkEveryMembershipKept refuse la migration si une ancienne appartenance
// n'est ni un rangement (le service est dans le principal de ce projet) ni un
// choix (le projet est parmi ses anciens) : rien n'est alors écrit.
func checkEveryMembershipKept(ctx context.Context, tx *sql.Tx) error {
	var lost int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM temp.former_memberships f JOIN projects p ON p.id = f.project_id
		WHERE NOT EXISTS (SELECT 1 FROM declared_services s JOIN environments e ON e.id = s.environment_id
			WHERE s.id = f.service_id AND e.project_id = f.project_id AND e.main = 1)
		AND NOT EXISTS (SELECT 1 FROM placement_choices c, json_each(c.former_projects) former
			WHERE c.service_id = f.service_id AND former.value = p.name)`).Scan(&lost)
	if err != nil {
		return fmt.Errorf("check former memberships: %w", err)
	}
	if lost > 0 {
		return fmt.Errorf("%d former project memberships would be lost", lost)
	}
	return nil
}

// sharedService est un service de plusieurs projets, et ce que la migration
// en fait : proposed, le projet proposé ; il y est rangé s'il est déployé.
type sharedService struct {
	id, name, machineID string
	// infra : nature infra, ou une fourniture.
	infra          bool
	formerProjects []formerProject
	proposed       string
	deployed       bool
}

type formerProject struct {
	id, name string
	services int
}

// readSharedServices lit les services de plusieurs projets, chacun avec sa
// proposition (pas 5).
func readSharedServices(ctx context.Context, tx *sql.Tx) ([]sharedService, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.name, s.machine_id, s.nature,
		       EXISTS (SELECT 1 FROM service_provides WHERE service_id = s.id),
		       p.id, p.name, (SELECT COUNT(*) FROM temp.former_memberships WHERE project_id = p.id)
		FROM declared_services s
		JOIN temp.former_memberships ps ON ps.service_id = s.id
		JOIN projects p ON p.id = ps.project_id
		WHERE (SELECT COUNT(*) FROM temp.former_memberships WHERE service_id = s.id) > 1
		ORDER BY s.id, p.name, p.id`)
	if err != nil {
		return nil, fmt.Errorf("read shared services: %w", err)
	}
	defer rows.Close()
	var services []sharedService
	for rows.Next() {
		var service sharedService
		var nature string
		var provides bool
		var project formerProject
		if err := rows.Scan(&service.id, &service.name, &service.machineID, &nature, &provides,
			&project.id, &project.name, &project.services); err != nil {
			return nil, err
		}
		if len(services) == 0 || services[len(services)-1].id != service.id {
			service.infra = directory.Nature(nature) == directory.NatureInfra || provides
			services = append(services, service)
		}
		last := &services[len(services)-1]
		last.formerProjects = append(last.formerProjects, project)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for index := range services {
		service := &services[index]
		service.proposed = proposedProject(service.formerProjects, service.infra)
		if service.deployed, err = isDeployedService(ctx, tx, service.id); err != nil {
			return nil, err
		}
	}
	return services, nil
}

// proposedProject : « socle » pour ce qui sert les autres (nature infra, ou
// une fourniture) ; sinon celui des anciens projets qui a le moins de
// services, puis le premier par nom. projects est rangé par nom.
func proposedProject(projects []formerProject, infra bool) string {
	if infra {
		return directory.BaseProjectName
	}
	smallest := projects[0]
	for _, project := range projects[1:] {
		if project.services < smallest.services {
			smallest = project
		}
	}
	return smallest.name
}

// isDeployedService est « déployé » pour la 061 (QA-24), avant le mode de
// D1 : comme le déploiement le lit, ou par le label que le déploiement pose
// sur ses conteneurs (les runs sont purgés à 90 jours, le label reste).
// Depuis la 062, c'est le mode qui le dit (isManagedService).
func isDeployedService(ctx context.Context, q planQuerier, serviceID string) (bool, error) {
	deployed, err := isDeployedByItsRuns(ctx, q, serviceID)
	if err != nil || deployed {
		return deployed, err
	}
	var labelled int
	err = q.QueryRowContext(ctx, `SELECT COUNT(*) FROM containers WHERE label_service = ?`, serviceID).Scan(&labelled)
	if err != nil {
		return false, fmt.Errorf("read service label: %w", err)
	}
	return labelled > 0, nil
}

// isDeployedByItsRuns : le dernier ordre qui a dit quelque chose du dossier
// du service, jugé par deploy.Deployed.
func isDeployedByItsRuns(ctx context.Context, q planQuerier, serviceID string) (bool, error) {
	run, found, err := lastFolderRun(ctx, q, serviceID, deploy.DeploymentKinds())
	if err != nil {
		return false, err
	}
	return deploy.Deployed(run, found), nil
}

// freezePagesLosingServices (pas 6) : une page publiée sans composant saisi,
// dont un service part ailleurs ou reste à choisir, reçoit ses composants
// implicites comme composants saisis : mêmes noms, même ordre (celui de
// implicitComponents). Seuls leurs identifiants changent. Chacun porte
// frozen_at : l'écran le dit et offre de revenir aux composants automatiques.
func freezePagesLosingServices(ctx context.Context, tx *sql.Tx, shared []sharedService, now int64) error {
	var losing []string
	for _, service := range shared {
		for _, project := range service.formerProjects {
			keeps := service.deployed && service.proposed == project.name
			if !keeps && !slices.Contains(losing, project.id) {
				losing = append(losing, project.id)
			}
		}
	}
	slices.Sort(losing)
	for _, projectID := range losing {
		if err := freezeImplicitComponents(ctx, tx, projectID, now); err != nil {
			return err
		}
	}
	return nil
}

func freezeImplicitComponents(ctx context.Context, tx *sql.Tx, projectID string, now int64) error {
	var shown int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM projects WHERE id = ? AND slug IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM status_components WHERE project_id = projects.id)`, projectID).Scan(&shown)
	if err != nil {
		return fmt.Errorf("read published page: %w", err)
	}
	if shown == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, CASE WHEN s.title != '' THEN s.title ELSE s.name END
		FROM temp.former_memberships ps JOIN declared_services s ON s.id = ps.service_id
		WHERE ps.project_id = ? ORDER BY s.name, s.machine_id, s.id`, projectID)
	if err != nil {
		return fmt.Errorf("read page services: %w", err)
	}
	members, err := collect(rows, scanServiceLink)
	if err != nil {
		return err
	}
	for position, member := range members {
		componentID, err := ident.New()
		if err != nil {
			return fmt.Errorf("generate component id: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO status_components (id, project_id, name, position, created_at, frozen_at) VALUES (?, ?, ?, ?, ?, ?)`,
			componentID, projectID, member.member, position, now, now); err != nil {
			return fmt.Errorf("freeze component: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO status_component_members (component_id, service_id) VALUES (?, ?)`,
			componentID, member.owner); err != nil {
			return fmt.Errorf("freeze component member: %w", err)
		}
	}
	return nil
}

// giveProjectsToUnfiledDeployed (pas 3) : un service déployé d'aucun projet
// reçoit le sien, nommé par la forme courte de son nom (QA-25) ; un nom pris
// essaie « -<machine> », puis « -<8 car. de l'id> ». Quand le projet ne
// s'appelle pas comme le service, la liste des choix le dit. Un service jamais
// déployé reste non rangé (pas 4).
func giveProjectsToUnfiledDeployed(ctx context.Context, tx *sql.Tx, now int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT s.id, s.name, m.name FROM declared_services s JOIN machines m ON m.id = s.machine_id
		WHERE NOT EXISTS (SELECT 1 FROM temp.former_memberships WHERE service_id = s.id)
		ORDER BY s.name, m.name, s.id`)
	if err != nil {
		return fmt.Errorf("read services without project: %w", err)
	}
	services, err := collect(rows, scanUnfiledService)
	if err != nil {
		return err
	}
	for _, service := range services {
		deployed, err := isDeployedService(ctx, tx, service.id)
		if err != nil {
			return err
		}
		if !deployed {
			continue
		}
		if err := placeInOwnProject(ctx, tx, service, now); err != nil {
			return err
		}
	}
	return nil
}

// placeInOwnProject range un service sans environnement dans le principal
// d'un projet à son nom (pas 3 de la 061, repris par la 062). La liste des
// choix le dit quand le projet ne s'appelle pas comme le service, ou quand
// un choix attendait déjà : il est alors appliqué.
func placeInOwnProject(ctx context.Context, tx *sql.Tx, service unfiledService, now int64) error {
	project, err := freeProjectName(ctx, tx, service.id, service.name, service.machineName)
	if err != nil {
		return err
	}
	environmentID, err := mainEnvironmentOf(ctx, tx, project, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE declared_services SET environment_id = ? WHERE id = ?`, environmentID, service.id); err != nil {
		return fmt.Errorf("place service: %w", err)
	}
	if project == service.name && !service.awaitsChoice {
		return nil
	}
	return writePlacementChoice(ctx, tx, service.id, nil, project, true, "", now)
}

// unfiledService : un service sans projet, et le nom de sa machine.
// awaitsChoice : la 061 lui a laissé un choix à faire (pas 5).
type unfiledService struct {
	id, name, machineName string
	awaitsChoice          bool
}

func scanUnfiledService(row scanner) (unfiledService, error) {
	var service unfiledService
	err := row.Scan(&service.id, &service.name, &service.machineName)
	return service, err
}

// freeProjectName : le premier nom libre parmi la forme courte du nom du
// service, suivie de sa machine, puis de 8 caractères de son identifiant,
// puis d'un numéro. « socle » n'est jamais libre ici : le pas 5 y range
// l'infrastructure.
func freeProjectName(ctx context.Context, tx *sql.Tx, serviceID, serviceName, machineName string) (string, error) {
	base := shape.Shorten(serviceName, shape.MaxProjectName)
	idPart := strings.TrimPrefix(serviceID, directory.ServicePrefix)
	idPart = idPart[:min(len(idPart), 8)]
	candidates := []string{
		base,
		shape.Suffixed(base, shape.Shorten(machineName, shape.MaxProjectName), shape.MaxProjectName),
		shape.Suffixed(base, shape.Shorten(idPart, 8), shape.MaxProjectName),
	}
	for number := 2; ; number++ {
		for _, name := range candidates {
			var taken int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE name = ?`, name).Scan(&taken); err != nil {
				return "", fmt.Errorf("check project name: %w", err)
			}
			if taken == 0 && name != directory.BaseProjectName {
				return name, nil
			}
		}
		candidates = []string{shape.Suffixed(base, strconv.Itoa(number), shape.MaxProjectName)}
	}
}

// mainEnvironmentOf rend le principal du projet de ce nom, créé au besoin avec
// lui (« socle », un projet du pas 3).
func mainEnvironmentOf(ctx context.Context, tx *sql.Tx, projectName string, now int64) (string, error) {
	var environmentID string
	err := tx.QueryRowContext(ctx, `
		SELECT e.id FROM environments e JOIN projects p ON p.id = e.project_id
		WHERE p.name = ? AND e.main = 1`, projectName).Scan(&environmentID)
	if err == nil {
		return environmentID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("find main environment: %w", err)
	}
	projectID, err := directory.NewID(directory.ProjectPrefix)
	if err != nil {
		return "", fmt.Errorf("generate project id: %w", err)
	}
	if environmentID, err = directory.NewID(directory.EnvironmentPrefix); err != nil {
		return "", fmt.Errorf("generate environment id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO projects (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		projectID, projectName, now, now); err != nil {
		return "", fmt.Errorf("create project: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO environments (id, project_id, name, main, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?)`,
		environmentID, projectID, directory.MainEnvironmentName, now, now); err != nil {
		return "", fmt.Errorf("create main environment: %w", err)
	}
	return environmentID, nil
}

// placeSharedService (pas 5) écrit le choix ; un service déployé est rangé
// tout de suite dans le principal du projet proposé (R-C1-2), sous
// « <nom>-2 » si son nom y est pris sur sa machine. Les autres attendent le
// choix, non rangés.
func placeSharedService(ctx context.Context, tx *sql.Tx, service sharedService, now int64) error {
	formerNames := make([]string, 0, len(service.formerProjects))
	for _, project := range service.formerProjects {
		formerNames = append(formerNames, project.name)
	}
	if !service.deployed {
		return writePlacementChoice(ctx, tx, service.id, formerNames, service.proposed, false, "", now)
	}
	environmentID, err := mainEnvironmentOf(ctx, tx, service.proposed, now)
	if err != nil {
		return err
	}
	name := service.name
	for number := 2; ; number++ {
		taken, err := isServiceNameTaken(ctx, tx, directory.Service{
			ID: service.id, MachineID: service.machineID, Name: name, EnvironmentID: environmentID,
		})
		if err != nil {
			return err
		}
		if !taken {
			break
		}
		name = service.name + "-" + strconv.Itoa(number)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE declared_services SET environment_id = ?, name = ? WHERE id = ?`,
		environmentID, name, service.id); err != nil {
		return fmt.Errorf("place shared service: %w", err)
	}
	formerName := ""
	if name != service.name {
		formerName = service.name
	}
	return writePlacementChoice(ctx, tx, service.id, formerNames, service.proposed, true, formerName, now)
}

func writePlacementChoice(ctx context.Context, tx *sql.Tx, serviceID string, formerProjects []string, proposed string, applied bool, formerName string, now int64) error {
	if formerProjects == nil {
		formerProjects = []string{}
	}
	encoded, err := json.Marshal(formerProjects)
	if err != nil {
		return fmt.Errorf("encode former projects: %w", err)
	}
	// Un choix qui attendait garde ses anciens projets : c'est la 062 qui
	// l'applique.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO placement_choices (service_id, former_projects, proposed_project, applied, former_name, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (service_id) DO UPDATE SET proposed_project = excluded.proposed_project, applied = excluded.applied`,
		serviceID, string(encoded), proposed, applied, formerName, now)
	if err != nil {
		return fmt.Errorf("write placement choice: %w", err)
	}
	return nil
}

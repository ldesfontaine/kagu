package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const declaredServiceColumns = `s.id, s.machine_id, m.name, s.name, s.title, s.nature, s.category, s.origin,
	s.compose_project, s.public_url, s.declared_by, COALESCE(s.environment_id, ''), COALESCE(e.project_id, ''),
	COALESCE(p.name, ''), COALESCE(e.name, ''), s.mode, s.life, s.folder, s.first_start, s.first_start_done,
	COALESCE(s.former_compose_project, ''), COALESCE(s.former_compose_dir, ''), s.proxy_subnet,
	s.model_name, s.model_version, s.model_digest, s.created_at, s.updated_at`

const declaredServiceFrom = ` FROM declared_services s JOIN machines m ON m.id = s.machine_id
	LEFT JOIN environments e ON e.id = s.environment_id LEFT JOIN projects p ON p.id = e.project_id`

// InsertDeclaredService écrit le service, ses unités et ses fournitures d'un
// coup. Les refus se lisent avant d'écrire : un index
// unique violé ne dirait pas lequel des noms est pris.
func (db *DB) InsertDeclaredService(ctx context.Context, service directory.Service) error {
	return db.inTx(ctx, "insert declared service", func(tx *sql.Tx) error {
		return insertDeclaredService(ctx, tx, service)
	})
}

// InsertDeclaredServiceWith écrit ce que la déclaration crée (le projet et son
// principal, ou l'environnement), puis le service, puis son adresse, dans la
// même transaction.
func (db *DB) InsertDeclaredServiceWith(ctx context.Context, service directory.Service, created directory.Creation) error {
	return db.inTx(ctx, "insert declared service with what it creates", func(tx *sql.Tx) error {
		switch {
		case created.Project != nil:
			if err := insertProject(ctx, tx, *created.Project); err != nil {
				return err
			}
		case created.Environment != nil:
			if err := insertEnvironment(ctx, tx, *created.Environment); err != nil {
				return err
			}
		}
		if err := insertDeclaredService(ctx, tx, service); err != nil {
			return err
		}
		if created.Address == nil {
			return nil
		}
		return writeAddress(ctx, tx, *created.Address)
	})
}

// IsServiceNameTaken : le nom est pris dans l'environnement, sur la machine.
func (db *DB) IsServiceNameTaken(ctx context.Context, machineID, environmentID, name string) (bool, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("check declared service name: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	return isServiceNameTaken(ctx, tx, directory.Service{MachineID: machineID, Name: name, EnvironmentID: environmentID})
}

func insertDeclaredService(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	if err := checkServiceWrite(ctx, tx, service); err != nil {
		return err
	}
	firstStart, err := firstStartText(service.FirstStart)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
	INSERT INTO declared_services (id, machine_id, name, title, nature, category, origin, compose_project,
		public_url, declared_by, environment_id, first_start, model_name, model_version, model_digest, created_at, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		service.ID, service.MachineID, service.Name, service.Title, string(service.Nature), string(service.Category), string(service.Origin),
		service.ComposeProject, service.PublicURL, string(service.DeclaredBy), nullableString(service.EnvironmentID), firstStart,
		service.Model.Name, service.Model.Version, service.Model.Digest, service.CreatedAt.Unix(), service.UpdatedAt.Unix())
	if err != nil {
		return fmt.Errorf("insert declared service: %w", err)
	}
	for position, unit := range service.Units {
		if err := insertUnit(ctx, tx, unit, position); err != nil {
			return err
		}
	}
	if err := insertFiles(ctx, tx, service); err != nil {
		return err
	}
	// Un service neuf n'a encore aucune ligne à garder.
	if len(service.Variables) > 0 {
		if err := rewriteVariables(ctx, tx, service); err != nil {
			return err
		}
	}
	return writeProvides(ctx, tx, service)
}

// UpdateDeclaredService réécrit la définition. Les unités dont l'identifiant
// est gardé sont modifiées sur place, les autres supprimées ou créées ; les
// fournitures sont remplacées, pas rapprochées. La provenance ne
// se réécrit pas ici.
func (db *DB) UpdateDeclaredService(ctx context.Context, service directory.Service) error {
	return db.inTx(ctx, "update declared service", func(tx *sql.Tx) error {
		return updateDeclaredService(ctx, tx, service)
	})
}

// updateDeclaredService est l'écriture de UpdateDeclaredService, dans la
// transaction de l'appelant.
func updateDeclaredService(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	var found int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM declared_services WHERE id = ?`, service.ID).Scan(&found)
	if err != nil {
		return fmt.Errorf("find declared service: %w", err)
	}
	if found == 0 {
		return directory.ErrNotFound
	}
	if err := checkUnitsBelong(ctx, tx, service); err != nil {
		return err
	}
	if err := checkServiceWrite(ctx, tx, service); err != nil {
		return err
	}
	firstStart, err := firstStartText(service.FirstStart)
	if err != nil {
		return err
	}
	// first_start_done ne s'écrit pas ici : seule la fin d'un déploiement
	// réussi le pose (settleRelease).
	_, err = tx.ExecContext(ctx, `
	UPDATE declared_services SET machine_id = ?, name = ?, title = ?, nature = ?, category = ?, origin = ?,
		compose_project = ?, public_url = ?, environment_id = ?, first_start = ?, updated_at = ?
	WHERE id = ?`,
		service.MachineID, service.Name, service.Title, string(service.Nature), string(service.Category), string(service.Origin),
		service.ComposeProject, service.PublicURL, nullableString(service.EnvironmentID), firstStart, service.UpdatedAt.Unix(), service.ID)
	if err != nil {
		return fmt.Errorf("update declared service: %w", err)
	}
	if err := rewriteUnits(ctx, tx, service); err != nil {
		return err
	}
	if err := rewriteVariables(ctx, tx, service); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_provides WHERE service_id = ?`, service.ID); err != nil {
		return fmt.Errorf("clear provides: %w", err)
	}
	return writeProvides(ctx, tx, service)
}

// firstStartText écrit la commande de premier démarrage en JSON ; vide s'il
// n'y en a pas.
func firstStartText(command *agentwire.UnitCommand) (string, error) {
	if command == nil {
		return "", nil
	}
	encoded, err := json.Marshal(command)
	if err != nil {
		return "", fmt.Errorf("encode first_start: %w", err)
	}
	return string(encoded), nil
}

func writeProvides(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	for _, capability := range service.Provides {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO service_provides (service_id, capability) VALUES (?, ?)`, service.ID, string(capability))
		if err != nil {
			return fmt.Errorf("insert provide: %w", err)
		}
	}
	return nil
}

func (db *DB) GetDeclaredService(ctx context.Context, id string) (directory.Service, error) {
	return getDeclaredService(ctx, db.sql, id)
}

// getDeclaredService lit un service et ses parties, seul ou dans une
// transaction.
func getDeclaredService(ctx context.Context, q planQuerier, id string) (directory.Service, error) {
	row := q.QueryRowContext(ctx, `SELECT `+declaredServiceColumns+declaredServiceFrom+` WHERE s.id = ?`, id)
	service, err := scanDeclaredService(row)
	if errors.Is(err, sql.ErrNoRows) {
		return directory.Service{}, directory.ErrNotFound
	}
	if err != nil {
		return directory.Service{}, err
	}
	services := []directory.Service{service}
	if err := attachServiceParts(ctx, q, services, partsScope{serviceID: id}); err != nil {
		return directory.Service{}, err
	}
	return services[0], nil
}

// ListDeclaredServices rend les services par nom, ceux d'une machine, d'un
// projet, d'un environnement ou les non rangés si le filtre le dit.
func (db *DB) ListDeclaredServices(ctx context.Context, filter directory.Filter) ([]directory.Service, error) {
	query := `SELECT ` + declaredServiceColumns + declaredServiceFrom + ` WHERE 1 = 1`
	var args []any
	if filter.MachineID != "" {
		query += ` AND s.machine_id = ?`
		args = append(args, filter.MachineID)
	}
	if filter.ProjectID != "" {
		query += ` AND e.project_id = ?`
		args = append(args, filter.ProjectID)
	}
	if filter.EnvironmentID != "" {
		query += ` AND s.environment_id = ?`
		args = append(args, filter.EnvironmentID)
	}
	if filter.Unplaced {
		query += ` AND s.environment_id IS NULL`
	}
	rows, err := db.sql.QueryContext(ctx, query+` ORDER BY s.name, m.name, s.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list declared services: %w", err)
	}
	services, err := collect(rows, scanDeclaredService)
	if err != nil {
		return nil, err
	}
	if err := attachServiceParts(ctx, db.sql, services, partsScope{filter: filter}); err != nil {
		return nil, err
	}
	return services, nil
}

func scanDeclaredService(row scanner) (directory.Service, error) {
	var service directory.Service
	var nature, category, origin, declaredBy, mode, life, firstStart string
	var createdAt, updatedAt int64
	err := row.Scan(&service.ID, &service.MachineID, &service.MachineName, &service.Name, &service.Title,
		&nature, &category, &origin, &service.ComposeProject, &service.PublicURL, &declaredBy,
		&service.EnvironmentID, &service.ProjectID, &service.ProjectName, &service.EnvironmentName,
		&mode, &life, &service.Folder, &firstStart, &service.FirstStartDone,
		&service.FormerComposeProject, &service.FormerComposeDir, &service.ProxySubnet,
		&service.Model.Name, &service.Model.Version, &service.Model.Digest, &createdAt, &updatedAt)
	if err != nil {
		return directory.Service{}, err
	}
	if firstStart != "" {
		service.FirstStart = &agentwire.UnitCommand{}
		if err := json.Unmarshal([]byte(firstStart), service.FirstStart); err != nil {
			return directory.Service{}, fmt.Errorf("decode first_start: %w", err)
		}
	}
	service.Nature = directory.Nature(nature)
	service.Category = directory.Category(category)
	service.Origin = directory.Origin(origin)
	service.DeclaredBy = directory.DeclaredBy(declaredBy)
	service.Mode = directory.Mode(mode)
	service.Life = directory.Life(life)
	service.CreatedAt = time.Unix(createdAt, 0)
	service.UpdatedAt = time.Unix(updatedAt, 0)
	service.Provides = []directory.Capability{}
	service.Units = []directory.Unit{}
	service.Variables = []directory.ServiceVariable{}
	return service, nil
}

// partsScope dit de quels services lire les unités et les fournitures : un
// seul, ceux d'un filtre, ou tous.
type partsScope struct {
	serviceID string
	filter    directory.Filter
}

// where rend la condition sur la colonne qui porte l'identifiant du
// service, précédée de « WHERE », ou rien si tous les services sont lus.
func (scope partsScope) where(column string) (string, []any) {
	var conditions []string
	var args []any
	if scope.serviceID != "" {
		conditions = append(conditions, column+` = ?`)
		args = append(args, scope.serviceID)
	}
	if scope.filter.MachineID != "" {
		conditions = append(conditions, column+` IN (SELECT id FROM declared_services WHERE machine_id = ?)`)
		args = append(args, scope.filter.MachineID)
	}
	if scope.filter.ProjectID != "" {
		conditions = append(conditions, column+` IN (SELECT s.id FROM declared_services s
			JOIN environments e ON e.id = s.environment_id WHERE e.project_id = ?)`)
		args = append(args, scope.filter.ProjectID)
	}
	if scope.filter.EnvironmentID != "" {
		conditions = append(conditions, column+` IN (SELECT id FROM declared_services WHERE environment_id = ?)`)
		args = append(args, scope.filter.EnvironmentID)
	}
	if scope.filter.Unplaced {
		conditions = append(conditions, column+` IN (SELECT id FROM declared_services WHERE environment_id IS NULL)`)
	}
	if len(conditions) == 0 {
		return "", nil
	}
	return ` WHERE ` + strings.Join(conditions, ` AND `), args
}

// attachServiceParts remplit les unités, leurs fichiers, les fournitures et
// les variables des services lus : quatre lectures pour la liste entière,
// jamais une par ligne.
func attachServiceParts(ctx context.Context, q querier, services []directory.Service, scope partsScope) error {
	position := make(map[string]int, len(services))
	for index, service := range services {
		position[service.ID] = index
	}
	units, err := listUnits(ctx, q, scope)
	if err != nil {
		return err
	}
	for _, unit := range units {
		if index, ok := position[unit.ServiceID]; ok {
			services[index].Units = append(services[index].Units, unit)
		}
	}
	files, err := listFiles(ctx, q, scope)
	if err != nil {
		return err
	}
	attachFiles(services, position, files)
	provides, err := listProvides(ctx, q, scope)
	if err != nil {
		return err
	}
	for _, link := range provides {
		if index, ok := position[link.owner]; ok {
			services[index].Provides = append(services[index].Provides, directory.Capability(link.member))
		}
	}
	variables, err := listVariables(ctx, q, scope)
	if err != nil {
		return err
	}
	for _, variable := range variables {
		if index, ok := position[variable.serviceID]; ok {
			services[index].Variables = append(services[index].Variables, variable.ServiceVariable)
		}
	}
	return nil
}

type serviceLink struct {
	owner  string
	member string
}

func listProvides(ctx context.Context, q querier, scope partsScope) ([]serviceLink, error) {
	where, args := scope.where(`service_id`)
	return listServiceLinks(ctx, q,
		`SELECT service_id, capability FROM service_provides`+where+` ORDER BY service_id, capability`, args...)
}

func listServiceLinks(ctx context.Context, q querier, query string, args ...any) ([]serviceLink, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list service links: %w", err)
	}
	return collect(rows, scanServiceLink)
}

func scanServiceLink(row scanner) (serviceLink, error) {
	var link serviceLink
	if err := row.Scan(&link.owner, &link.member); err != nil {
		return serviceLink{}, err
	}
	return link, nil
}

// PurgeDeclaredService efface un service retiré dans une transaction : ses
// membres de page de statut, puis détache ses sondes et les met en pause
// (RESTRICT : elles restent, avec leur historique), puis la déclaration, qui
// emporte le reste (CASCADE). directory.ErrNotFound pour un service absent ou
// qui n'est plus retiré. Rend le numéro de la dernière version, lu avant que
// la déclaration emporte ses versions (0 : aucune).
func (db *DB) PurgeDeclaredService(ctx context.Context, id string) (int, error) {
	var lastRelease int
	err := db.inTx(ctx, "purge declared service", func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM declared_services WHERE id = ? AND life = ?`,
			id, string(directory.LifeRemoved)).Scan(&found); err != nil {
			return fmt.Errorf("find removed service: %w", err)
		}
		if found == 0 {
			return directory.ErrNotFound
		}
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) FROM service_releases WHERE service_id = ?`,
			id).Scan(&lastRelease); err != nil {
			return fmt.Errorf("read last release: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM status_component_members WHERE service_id = ?`, id); err != nil {
			return fmt.Errorf("remove status page members: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE probes SET service_id = NULL, status = 'paused' WHERE service_id = ?`, id); err != nil {
			return fmt.Errorf("detach and pause probes: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM declared_services WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete declared service: %w", err)
		}
		return purgeFileContents(ctx, tx)
	})
	return lastRelease, err
}

// DeleteDeclaredService efface le service ; ses unités et ses fournitures
// partent avec lui, son environnement reste, ses conteneurs
// redeviennent non déclarés. Des sondes ou des composants de statut qui le
// visent le retiennent : le plan est relu et la suppression faite dans la
// même transaction, pour qu'un lien posé entre les deux ne passe pas. La clé
// étrangère en restrict reste le filet.
func (db *DB) DeleteDeclaredService(ctx context.Context, id string) error {
	return db.inTx(ctx, "delete declared service", func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM declared_services WHERE id = ?`, id).Scan(&found); err != nil {
			return fmt.Errorf("find declared service: %w", err)
		}
		if found == 0 {
			return directory.ErrNotFound
		}
		plan, err := declaredServiceDeletionPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := directory.RefuseServiceDeletion(plan); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM declared_services WHERE id = ?`, id); err != nil {
			return fmt.Errorf("delete declared service: %w", err)
		}
		return purgeFileContents(ctx, tx)
	})
}

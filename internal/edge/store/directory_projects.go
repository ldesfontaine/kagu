package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

const projectColumns = `id, name, title, slug, announcement, language, published_at, created_at, updated_at`

// InsertProject écrit le projet et ses environnements, son principal
// compris, dans la même transaction (R-C1-1).
func (db *DB) InsertProject(ctx context.Context, project directory.Project) error {
	return db.inTx(ctx, "insert project", func(tx *sql.Tx) error {
		return insertProject(ctx, tx, project)
	})
}

// insertProject écrit le projet dans la transaction d'un geste : la sienne,
// ou celle d'un déplacement qui le crée.
func insertProject(ctx context.Context, tx *sql.Tx, project directory.Project) error {
	if err := checkProjectKeysFree(ctx, tx, project); err != nil {
		return err
	}
	publication := project.Publication
	_, err := tx.ExecContext(ctx,
		`INSERT INTO projects (`+projectColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		project.ID, project.Name, project.Title, nullableString(publication.Slug), publication.Announcement,
		string(publication.Language), nullableTime(publication.PublishedAt), project.CreatedAt.Unix(), project.UpdatedAt.Unix())
	if err != nil {
		return fmt.Errorf("insert project: %w", err)
	}
	for _, environment := range project.Environments {
		environment.ProjectID = project.ID
		if err := insertEnvironment(ctx, tx, environment); err != nil {
			return err
		}
	}
	return nil
}

// insertEnvironment écrit un environnement neuf ; copied_from nomme celui dont
// il est la copie (C2), vide pour un environnement ajouté vide.
func insertEnvironment(ctx context.Context, tx *sql.Tx, environment directory.Environment) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO environments (id, project_id, name, main, copied_from, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		environment.ID, environment.ProjectID, environment.Name, environment.Main, nullableString(environment.CopiedFrom),
		environment.CreatedAt.Unix(), environment.UpdatedAt.Unix())
	if err != nil {
		return fmt.Errorf("insert environment: %w", err)
	}
	return nil
}

// UpdateProject réécrit le nom, le titre et la publication ; ses
// environnements ne changent pas, et un service ne se range que depuis le
// service.
func (db *DB) UpdateProject(ctx context.Context, project directory.Project) error {
	return db.inTx(ctx, "update project", func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, project.ID).Scan(&found); err != nil {
			return fmt.Errorf("find project: %w", err)
		}
		if found == 0 {
			return directory.ErrProjectNotFound
		}
		if err := checkProjectKeysFree(ctx, tx, project); err != nil {
			return err
		}
		publication := project.Publication
		_, err := tx.ExecContext(ctx, `
			UPDATE projects SET name = ?, title = ?, slug = ?, announcement = ?, language = ?, published_at = ?, updated_at = ?
			WHERE id = ?`,
			project.Name, project.Title, nullableString(publication.Slug), publication.Announcement, string(publication.Language),
			nullableTime(publication.PublishedAt), project.UpdatedAt.Unix(), project.ID)
		if err != nil {
			return fmt.Errorf("update project: %w", err)
		}
		return nil
	})
}

// checkProjectKeysFree refuse un nom ou un slug porté par un autre projet, et
// une publication de plus quand le plafond est atteint. Les index uniques
// restent le filet.
func checkProjectKeysFree(ctx context.Context, tx *sql.Tx, project directory.Project) error {
	var others int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE name = ? AND id != ?`,
		project.Name, project.ID).Scan(&others)
	if err != nil {
		return fmt.Errorf("check project name: %w", err)
	}
	if others > 0 {
		return directory.ErrProjectNameTaken
	}
	if !project.Publication.IsPublished() {
		return nil
	}
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug = ? AND id != ?`,
		project.Publication.Slug, project.ID).Scan(&others)
	if err != nil {
		return fmt.Errorf("check project slug: %w", err)
	}
	if others > 0 {
		return directory.ErrSlugTaken
	}
	return checkPublicationCeiling(ctx, tx, project)
}

// checkPublicationCeiling ne compte que les autres projets publiés : un projet
// déjà publié garde sa place quand il se réécrit.
func checkPublicationCeiling(ctx context.Context, tx *sql.Tx, project directory.Project) error {
	var published int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE slug IS NOT NULL AND id != ?`, project.ID).Scan(&published)
	if err != nil {
		return fmt.Errorf("count publications: %w", err)
	}
	if published >= directory.MaxPublications {
		return directory.ErrTooManyPublications
	}
	return nil
}

func (db *DB) GetProject(ctx context.Context, id string) (directory.Project, error) {
	row := db.sql.QueryRowContext(ctx, `SELECT `+projectColumns+` FROM projects WHERE id = ?`, id)
	project, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return directory.Project{}, directory.ErrProjectNotFound
	}
	if err != nil {
		return directory.Project{}, err
	}
	projects := []directory.Project{project}
	if err := db.attachEnvironments(ctx, projects, id); err != nil {
		return directory.Project{}, err
	}
	return projects[0], nil
}

func (db *DB) ListProjects(ctx context.Context) ([]directory.Project, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+projectColumns+` FROM projects ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	projects, err := collect(rows, scanProject)
	if err != nil {
		return nil, err
	}
	if err := db.attachEnvironments(ctx, projects, ""); err != nil {
		return nil, err
	}
	return projects, nil
}

func scanProject(row scanner) (directory.Project, error) {
	var project directory.Project
	var slug sql.NullString
	var language string
	var publishedAt sql.NullInt64
	var createdAt, updatedAt int64
	err := row.Scan(&project.ID, &project.Name, &project.Title, &slug, &project.Publication.Announcement, &language, &publishedAt, &createdAt, &updatedAt)
	if err != nil {
		return directory.Project{}, err
	}
	project.Publication.Slug = slug.String
	project.Publication.Language = lang.Code(language)
	if publishedAt.Valid {
		project.Publication.PublishedAt = time.Unix(publishedAt.Int64, 0)
	}
	project.Environments = []directory.Environment{}
	project.CreatedAt = time.Unix(createdAt, 0)
	project.UpdatedAt = time.Unix(updatedAt, 0)
	return project, nil
}

// attachEnvironments remplit les environnements de chaque projet lu, le
// principal d'abord, et les services de chacun par nom de service, de
// machine, puis identifiant ; projectID vide les lit pour tous.
func (db *DB) attachEnvironments(ctx context.Context, projects []directory.Project, projectID string) error {
	query := `SELECT id, project_id, name, main, COALESCE(copied_from, ''), created_at, updated_at FROM environments`
	var args []any
	if projectID != "" {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	rows, err := db.sql.QueryContext(ctx, query+` ORDER BY project_id, main DESC, name, id`, args...)
	if err != nil {
		return fmt.Errorf("list environments: %w", err)
	}
	environments, err := collect(rows, scanEnvironment)
	if err != nil {
		return err
	}
	if err := db.attachEnvironmentServices(ctx, environments, projectID); err != nil {
		return err
	}
	position := make(map[string]int, len(projects))
	for index, project := range projects {
		position[project.ID] = index
	}
	for _, environment := range environments {
		if index, ok := position[environment.ProjectID]; ok {
			projects[index].Environments = append(projects[index].Environments, environment)
		}
	}
	return nil
}

func scanEnvironment(row scanner) (directory.Environment, error) {
	var environment directory.Environment
	var createdAt, updatedAt int64
	err := row.Scan(&environment.ID, &environment.ProjectID, &environment.Name, &environment.Main, &environment.CopiedFrom, &createdAt, &updatedAt)
	if err != nil {
		return directory.Environment{}, err
	}
	environment.ServiceIDs = []string{}
	environment.CreatedAt = time.Unix(createdAt, 0)
	environment.UpdatedAt = time.Unix(updatedAt, 0)
	return environment, nil
}

func (db *DB) attachEnvironmentServices(ctx context.Context, environments []directory.Environment, projectID string) error {
	query := `SELECT s.environment_id, s.id FROM declared_services s JOIN environments e ON e.id = s.environment_id`
	var args []any
	if projectID != "" {
		query += ` WHERE e.project_id = ?`
		args = append(args, projectID)
	}
	links, err := listServiceLinks(ctx, db.sql, query+` ORDER BY s.environment_id, s.name, s.machine_id, s.id`, args...)
	if err != nil {
		return err
	}
	position := make(map[string]int, len(environments))
	for index, environment := range environments {
		position[environment.ID] = index
	}
	for _, link := range links {
		if index, ok := position[link.owner]; ok {
			environments[index].ServiceIDs = append(environments[index].ServiceIDs, link.member)
		}
	}
	return nil
}

// DeleteProject défait le groupe : sa page publique et ses composants
// partent, ses environnements aussi ; ses services restent, non rangés. Le
// plan relu dans la transaction le retient (RefuseProjectDeletion) : rien
// n'est écrit. Les services sortent de leurs environnements avant eux, que la
// clé étrangère garde (RESTRICT).
func (db *DB) DeleteProject(ctx context.Context, id string) error {
	return db.inTx(ctx, "delete project", func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, id).Scan(&found); err != nil {
			return fmt.Errorf("find project: %w", err)
		}
		if found == 0 {
			return directory.ErrProjectNotFound
		}
		plan, err := projectDeletionPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := directory.RefuseProjectDeletion(plan); err != nil {
			return err
		}
		for _, statement := range []string{
			`UPDATE declared_services SET environment_id = NULL WHERE environment_id IN (SELECT id FROM environments WHERE project_id = ?)`,
			`DELETE FROM environments WHERE project_id = ?`,
			`DELETE FROM projects WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, statement, id); err != nil {
				return fmt.Errorf("delete project: %w", err)
			}
		}
		return nil
	})
}

// deployedServicesOf nomme les services gérés ou libres du projet
// (isManagedService) : non rangés, ils perdraient leur chez-lui (R-C1-2).
func deployedServicesOf(ctx context.Context, q planQuerier, projectID string) ([]deletion.Object, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, name FROM declared_services
		WHERE environment_id IN (SELECT id FROM environments WHERE project_id = ?) AND `+managedCondition+`
		ORDER BY name, id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list project services: %w", err)
	}
	return collect(rows, scanDeletionObject)
}

// InsertEnvironment ajoute un environnement à son projet : ErrProjectNotFound
// si le projet n'existe plus, ErrEnvironmentNameTaken si le nom y est déjà.
func (db *DB) InsertEnvironment(ctx context.Context, environment directory.Environment) error {
	return db.inTx(ctx, "insert environment", func(tx *sql.Tx) error {
		return insertNewEnvironment(ctx, tx, environment)
	})
}

// insertNewEnvironment lit les refus d'un ajout, puis l'écrit, dans la
// transaction de l'appelant : celle d'un ajout vide, ou d'une copie.
func insertNewEnvironment(ctx context.Context, tx *sql.Tx, environment directory.Environment) error {
	var projects, same int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, environment.ProjectID).Scan(&projects); err != nil {
		return fmt.Errorf("find project: %w", err)
	}
	if projects == 0 {
		return directory.ErrProjectNotFound
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM environments WHERE project_id = ? AND name = ?`,
		environment.ProjectID, environment.Name).Scan(&same); err != nil {
		return fmt.Errorf("check environment name: %w", err)
	}
	if same > 0 {
		return directory.ErrEnvironmentNameTaken
	}
	return insertEnvironment(ctx, tx, environment)
}

// DeleteEnvironment défait l'environnement : ses déclarations gérées ou
// libres partent, ses services observés restent, non rangés. Le plan relu
// dans la transaction le retient (RefuseEnvironmentDeletion) : rien n'est
// écrit. Il rend les machines des déclarations parties, que l'annuaire
// rattache de nouveau. Le principal ne se juge pas ici : c'est le domaine
// (removableEnvironment), qui n'appelle pas ce retrait pour lui.
func (db *DB) DeleteEnvironment(ctx context.Context, id string) ([]string, error) {
	var machineIDs []string
	err := db.inTx(ctx, "delete environment", func(tx *sql.Tx) error {
		var found int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM environments WHERE id = ?`, id).Scan(&found); err != nil {
			return fmt.Errorf("find environment: %w", err)
		}
		if found == 0 {
			return directory.ErrEnvironmentNotFound
		}
		plan, err := environmentDeletionPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := directory.RefuseEnvironmentDeletion(plan); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT machine_id FROM declared_services WHERE id IN (`+leavingServices+`)`, id)
		if err != nil {
			return fmt.Errorf("list machines of environment: %w", err)
		}
		if machineIDs, err = collect(rows, scanString); err != nil {
			return err
		}
		for _, statement := range []string{
			`DELETE FROM declared_services WHERE environment_id = ? AND ` + managedCondition,
			`UPDATE declared_services SET environment_id = NULL WHERE environment_id = ?`,
			`DELETE FROM environments WHERE id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, statement, id); err != nil {
				return fmt.Errorf("delete environment: %w", err)
			}
		}
		return purgeFileContents(ctx, tx)
	})
	return machineIDs, err
}

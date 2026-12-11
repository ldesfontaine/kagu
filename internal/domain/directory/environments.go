package directory

import (
	"context"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
)

// CreateEnvironment ajoute un environnement vide au projet : jamais le
// principal, que seul CreateProject pose (R-C1-1). Le nom se juge comme celui
// d'un principal (R-C1-13).
func (d *Directory) CreateEnvironment(ctx context.Context, projectID, name string) (Environment, error) {
	if err := CheckEnvironmentName(name); err != nil {
		return Environment{}, err
	}
	project, err := d.store.GetProject(ctx, projectID)
	if err != nil {
		return Environment{}, err
	}
	id, err := NewID(EnvironmentPrefix)
	if err != nil {
		return Environment{}, fmt.Errorf("generate environment id: %w", err)
	}
	now := d.now()
	created := Environment{ID: id, ProjectID: projectID, Name: name, ServiceIDs: []string{}, CreatedAt: now, UpdatedAt: now}
	if err := d.store.InsertEnvironment(ctx, created); err != nil {
		return Environment{}, err
	}
	d.logger.Info("environment created", "environment_id", id, "project_id", projectID, "name", name)
	d.auditor.Record(ctx, environmentEvent(audit.EnvironmentCreate, created, project.Name))
	d.changed()
	return created, nil
}

// DeleteEnvironmentPlan dit ce que DeleteEnvironment ferait. Le principal ne
// se retire pas : il n'a pas de plan, il a un refus.
func (d *Directory) DeleteEnvironmentPlan(ctx context.Context, id string) (deletion.Plan, error) {
	if _, _, err := d.removableEnvironment(ctx, id); err != nil {
		return deletion.Plan{}, err
	}
	return d.store.EnvironmentDeletionPlan(ctx, id)
}

// DeleteEnvironment retire un environnement qui n'est pas le principal, avec
// les déclarations de ses services, tant qu'aucun n'a quitté « declared »
// (R-C2-10) : le plan est relu dans la transaction du retrait, un plan
// retenu n'écrit rien (RefuseEnvironmentDeletion). Ses services observés
// restent, non rangés.
func (d *Directory) DeleteEnvironment(ctx context.Context, id string) error {
	project, environment, err := d.removableEnvironment(ctx, id)
	if err != nil {
		return err
	}
	machineIDs, err := d.store.DeleteEnvironment(ctx, id)
	if err != nil {
		return err
	}
	d.logger.Info("environment deleted", "environment_id", id, "project_id", project.ID, "name", environment.Name)
	d.auditor.Record(ctx, environmentEvent(audit.EnvironmentDelete, environment, project.Name))
	d.settle(ctx, machineIDs...)
	d.changed()
	return nil
}

// removableEnvironment rend l'environnement et son projet, ou le refus du
// principal : le seul endroit qui juge R-C1-1 pour le retrait.
func (d *Directory) removableEnvironment(ctx context.Context, id string) (Project, Environment, error) {
	projects, err := d.store.ListProjects(ctx)
	if err != nil {
		return Project{}, Environment{}, err
	}
	project, environment, err := EnvironmentOf(projects, id)
	if err != nil {
		return Project{}, Environment{}, err
	}
	if environment.Main {
		return Project{}, Environment{}, ErrMainEnvironment
	}
	return project, environment, nil
}

func environmentEvent(action audit.Action, written Environment, projectName string) audit.Event {
	return audit.Event{
		Action: action, ObjectID: written.ID, ObjectName: written.Name,
		Details: audit.Details{"project_id": written.ProjectID, "project": projectName},
	}
}

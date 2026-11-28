package directory

import (
	"context"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
)

// CreateProject crée le projet et son environnement principal, écrits dans
// la même transaction (R-C1-1) : celui que l'opérateur a nommé, sinon
// « production ». Un projet neuf n'en a pas d'autre.
func (d *Directory) CreateProject(ctx context.Context, definition ProjectDefinition) (Project, error) {
	definition = definition.Complete()
	if err := CheckProjectName(definition.Name, ""); err != nil {
		return Project{}, err
	}
	if err := definition.Validate(); err != nil {
		return Project{}, err
	}
	if err := CheckEnvironmentName(definition.Environment); err != nil {
		return Project{}, err
	}
	id, err := NewID(ProjectPrefix)
	if err != nil {
		return Project{}, fmt.Errorf("generate project id: %w", err)
	}
	environmentID, err := NewID(EnvironmentPrefix)
	if err != nil {
		return Project{}, fmt.Errorf("generate environment id: %w", err)
	}
	now := d.now()
	created := Project{
		ID: id, Name: definition.Name, Title: definition.Title,
		Environments: []Environment{{
			ID: environmentID, ProjectID: id, Name: definition.Environment, Main: true,
			CreatedAt: now, UpdatedAt: now,
		}},
		Publication: publicationOf(definition.Publication, Publication{}, now),
		CreatedAt:   now, UpdatedAt: now,
	}
	if err := d.store.InsertProject(ctx, created); err != nil {
		return Project{}, err
	}
	d.logger.Info("project created", "project_id", id, "name", created.Name)
	d.auditor.Record(ctx, projectEvent(audit.ProjectCreate, created))
	d.changed()
	return d.store.GetProject(ctx, id)
}

func (d *Directory) UpdateProject(ctx context.Context, id string, definition ProjectDefinition) (Project, error) {
	before, err := d.store.GetProject(ctx, id)
	if err != nil {
		return Project{}, err
	}
	definition = definition.Complete()
	if err := CheckProjectName(definition.Name, before.Name); err != nil {
		return Project{}, err
	}
	if err := definition.Validate(); err != nil {
		return Project{}, err
	}
	now := d.now()
	before.Name = definition.Name
	before.Title = definition.Title
	before.Publication = publicationOf(definition.Publication, before.Publication, now)
	before.UpdatedAt = now
	if err := d.store.UpdateProject(ctx, before); err != nil {
		return Project{}, err
	}
	d.logger.Info("project updated", "project_id", id, "name", before.Name)
	d.auditor.Record(ctx, projectEvent(audit.ProjectUpdate, before))
	d.changed()
	return d.store.GetProject(ctx, id)
}

// DeleteProjectPlan dit ce que DeleteProject ferait : sa page publique, ses
// composants et ses environnements partent avec lui ; ses services restent,
// sans environnement.
func (d *Directory) DeleteProjectPlan(ctx context.Context, id string) (deletion.Plan, error) {
	if _, err := d.store.GetProject(ctx, id); err != nil {
		return deletion.Plan{}, err
	}
	return d.store.ProjectDeletionPlan(ctx, id)
}

// DeleteProject défait le groupe, ses environnements et sa page publique :
// les services qu'il regroupait restent dans l'annuaire, sans environnement.
func (d *Directory) DeleteProject(ctx context.Context, id string) error {
	found, err := d.store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	if err := d.store.DeleteProject(ctx, id); err != nil {
		return err
	}
	d.logger.Info("project deleted", "project_id", id, "name", found.Name, "services", len(found.ServiceIDs()))
	d.auditor.Record(ctx, projectEvent(audit.ProjectDelete, found))
	d.changed()
	return nil
}

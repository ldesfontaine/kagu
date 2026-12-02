package directory

import (
	"context"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrMoveInvalid : un déplacement nomme un environnement qui existe, ou un
// projet neuf, pas les deux ; un environnement vide, sans projet, le rend non
// rangé.
var ErrMoveInvalid = refusal.Invalid("directory.move_invalid", "a move names an existing environment or a new project, not both")

// Destination dit où ranger un service : un environnement, ou un projet à
// créer avec son principal (ProjectName). Les deux vides : nulle part.
type Destination struct {
	EnvironmentID string
	ProjectName   string
}

// Move est ce que le store écrit d'un déplacement, dans une transaction :
// le projet neuf s'il y en a un, le service dans son environnement, et son
// choix d'après la migration retiré (placement_choices).
type Move struct {
	ServiceID     string
	EnvironmentID string
	NewProject    *Project
	UpdatedAt     time.Time
}

// PlacementChoice est un service qui était dans plusieurs projets avant les
// environnements (R-C1-8) : ses anciens projets, celui que la migration
// propose, et s'il y est déjà rangé (Applied). FormerName est son nom
// d'avant quand il est entré sous « <nom>-2 ».
type PlacementChoice struct {
	ServiceID       string
	ServiceName     string
	MachineName     string
	FormerName      string
	FormerProjects  []string
	ProposedProject string
	Applied         bool
	// Options : un projet par nom proposable, le proposé d'abord, avec son
	// principal ; vide si le projet n'existe plus ou pas encore.
	Options []PlacementOption
}

// PlacementOption est un projet où ranger le service, et son principal.
type PlacementOption struct {
	ProjectName   string
	EnvironmentID string
}

// MoveService range le service ailleurs, sans rien écrire sur sa machine
// (R-C1-4) : dans un environnement qui existe, dans le principal d'un projet
// créé du même geste, ou nulle part (refusé pour un service déployé,
// R-C1-2). Son choix d'après la migration, s'il en a un, est fait.
func (d *Directory) MoveService(ctx context.Context, id string, to Destination) (Service, error) {
	before, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	move := Move{ServiceID: id, EnvironmentID: to.EnvironmentID, UpdatedAt: d.now()}
	if to.ProjectName != "" {
		if to.EnvironmentID != "" {
			return Service{}, ErrMoveInvalid
		}
		project, err := d.newProject(ProjectDefinition{Name: to.ProjectName})
		if err != nil {
			return Service{}, err
		}
		main, _ := project.Main()
		move.NewProject, move.EnvironmentID = &project, main.ID
	}
	if err := d.store.MoveDeclaredService(ctx, move); err != nil {
		return Service{}, err
	}
	if move.NewProject != nil {
		d.auditor.Record(ctx, projectEvent(audit.ProjectCreate, *move.NewProject))
	}
	if move.EnvironmentID != before.EnvironmentID {
		d.logger.Info("declared service moved", "service_id", id, "from", before.EnvironmentID, "to", move.EnvironmentID)
		d.auditor.Record(ctx, moveEvent(before, move.EnvironmentID))
	}
	d.changed()
	return d.store.GetDeclaredService(ctx, id)
}

// EnvironmentBackup est un environnement tel que la case de sauvegarde le lit :
// son nom et son projet, pour l'audit, et la case avant le geste.
type EnvironmentBackup struct {
	ID          string
	Name        string
	ProjectName string
	Backup      bool
}

// SetEnvironmentBackup coche ou décoche la sauvegarde d'un environnement
// (R-E3-18) : décoché, ses services sortent du plan de chaque destination et de
// la sauvegarde d'avant déploiement ; ce qui est déjà sauvegardé reste jusqu'à
// la fin de sa rétention. Un geste vers l'état où il est déjà n'écrit rien. Le
// plan se remet d'accord ensuite, chez la sauvegarde (restic.SyncPlan).
func (d *Directory) SetEnvironmentBackup(ctx context.Context, id string, backup bool) error {
	before, err := d.store.SetEnvironmentBackup(ctx, id, backup)
	if err != nil {
		return err
	}
	if before.Backup == backup {
		return nil
	}
	d.logger.Info("environment backup set", "environment_id", id, "backup", backup)
	d.auditor.Record(ctx, audit.Event{
		Action: audit.EnvironmentBackupSet, ObjectID: id, ObjectName: before.Name,
		Details: audit.Details{"project": before.ProjectName, "backup": strconv.FormatBool(backup)},
	})
	d.changed()
	return nil
}

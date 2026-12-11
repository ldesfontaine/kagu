package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/deletion"
)

// planQuerier est satisfait par *sql.DB et *sql.Tx : un plan se lit seul
// (l'écran le montre) ou dans la transaction de la suppression qu'il juge.
type planQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// planQuery est une ligne du plan et la requête qui la lit, dont le seul
// paramètre est l'objet supprimé : (id, nom) pour ce qui retient, un COUNT
// pour ce qui part ou se détache. Les fenêtres pour taire partent avec leur
// objet par la clé étrangère ; l'écran les appelle « silences ».
type planQuery struct {
	kind  deletion.Kind
	query string
}

// componentsShowing liste les composants de statut dont un membre vise
// l'objet par la colonne donnée, une constante de ce fichier.
func componentsShowing(column string) string {
	return componentsShowingWhere(column + ` = ?`)
}

// componentsShowingWhere liste les composants dont un membre répond à la
// condition, une constante de ce fichier.
func componentsShowingWhere(condition string) string {
	return `SELECT id, name FROM status_components
		WHERE id IN (SELECT component_id FROM status_component_members WHERE ` + condition + `)
		ORDER BY position, name, id`
}

const probesWatchingService = `SELECT id, name FROM probes WHERE service_id = ? ORDER BY name, id`

// MachineDeletionPlan : la machine est retenue par ce qui y est déclaré ou
// la vise ; elle emporte ce qu'elle a observé et mesuré.
func (db *DB) MachineDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return machineDeletionPlan(ctx, db.sql, id)
}

func machineDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindDeclaredServices, `SELECT id, name FROM declared_services WHERE machine_id = ? ORDER BY name, id`},
			{deletion.KindProbes, `SELECT id, name FROM probes WHERE machine_id = ? ORDER BY name, id`},
			{deletion.KindHeartbeats, `SELECT id, name FROM heartbeats WHERE machine_id = ? ORDER BY name, id`},
			{deletion.KindComponents, componentsShowing("machine_id")},
			{deletion.KindBackupDestinations, `SELECT id, name FROM backup_destinations WHERE machine_id = ? ORDER BY name, id`},
			{deletion.KindBackupPlans, `SELECT id, COALESCE(NULLIF(name, ''), subject) FROM backup_plans WHERE source_machine_id = ? ORDER BY subject, id`},
		},
		[]planQuery{
			{deletion.KindAgents, `SELECT COUNT(*) FROM agents WHERE machine_id = ?`},
			{deletion.KindEnrollmentTokens, `SELECT COUNT(*) FROM enrollment_tokens WHERE machine_id = ?`},
			{deletion.KindMachineSamples, `SELECT COUNT(*) FROM (
				SELECT machine_id FROM machine_samples
				UNION ALL SELECT machine_id FROM machine_rollups) WHERE machine_id = ?`},
			{deletion.KindMachineNetworks, `SELECT COUNT(*) FROM machine_networks WHERE machine_id = ?`},
			{deletion.KindMachineVolumes, `SELECT COUNT(*) FROM machine_volumes WHERE machine_id = ?`},
			{deletion.KindContainers, `SELECT COUNT(*) FROM containers WHERE machine_id = ?`},
			{deletion.KindContainerEvents, `SELECT COUNT(*) FROM container_events
				WHERE container_id IN (SELECT id FROM containers WHERE machine_id = ?)`},
			{deletion.KindImageChecks, `SELECT COUNT(*) FROM image_checks WHERE machine_id = ?`},
			{deletion.KindSSHKeys, `SELECT COUNT(*) FROM ssh_keys WHERE machine_id = ?`},
			{deletion.KindSystemdUnits, `SELECT COUNT(*) FROM systemd_units WHERE machine_id = ?`},
			{deletion.KindProxmoxHosts, `SELECT COUNT(*) FROM machine_proxmox WHERE machine_id = ?`},
			{deletion.KindIgnoredKeys, `SELECT COUNT(*) FROM ignored_keys WHERE machine_id = ?`},
			// Celles de la machine, et celles de ses conteneurs, qui partent avec eux.
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes, (SELECT ? AS id) AS gone
				WHERE mutes.machine_id = gone.id OR mutes.container_id IN (SELECT id FROM containers WHERE machine_id = gone.id)`},
		},
		[]planQuery{
			{deletion.KindAlerts, `SELECT COUNT(*) FROM alerts WHERE machine_id = ?`},
			{deletion.KindIncidentLinks, `SELECT COUNT(*) FROM incident_targets WHERE machine_id = ?`},
			{deletion.KindProxmoxLinks, `SELECT COUNT(*) FROM proxmox_guests WHERE linked_machine_id = ?`},
		})
}

// DeclaredServiceDeletionPlan : le service est retenu par ce qui le surveille
// ou l'affiche ; il emporte ses unités, ses conteneurs redeviennent non
// déclarés. Rien ne touche la machine.
func (db *DB) DeclaredServiceDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return declaredServiceDeletionPlan(ctx, db.sql, id)
}

func declaredServiceDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindFolders, `SELECT id, name FROM declared_services WHERE id = ? AND ` + managedCondition},
			{deletion.KindProbes, probesWatchingService},
			{deletion.KindComponents, componentsShowing("service_id")},
		},
		[]planQuery{
			{deletion.KindUnits, `SELECT COUNT(*) FROM service_units WHERE service_id = ?`},
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes WHERE service_id = ?`},
		},
		[]planQuery{
			{deletion.KindProjectLinks, `SELECT COUNT(*) FROM declared_services WHERE id = ? AND environment_id IS NOT NULL`},
			{deletion.KindContainers, `SELECT COUNT(*) FROM containers
				WHERE unit_id IN (SELECT id FROM service_units WHERE service_id = ?)`},
			{deletion.KindAlerts, `SELECT COUNT(*) FROM alerts WHERE service_id = ?`},
			{deletion.KindIncidentLinks, `SELECT COUNT(*) FROM incident_targets WHERE service_id = ?`},
		})
}

// DeclaredServicePurgePlan : purger un service retiré (R-D1-8) n'est retenu
// par rien. Les membres de page de statut partent avec lui, les sondes
// restent, détachées ; le reste comme DeclaredServiceDeletionPlan.
func (db *DB) DeclaredServicePurgePlan(ctx context.Context, id string) (deletion.Plan, error) {
	return declaredServicePurgePlan(ctx, db.sql, id)
}

func declaredServicePurgePlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id, nil,
		[]planQuery{
			{deletion.KindMembers, `SELECT COUNT(*) FROM status_component_members WHERE service_id = ?`},
			{deletion.KindUnits, `SELECT COUNT(*) FROM service_units WHERE service_id = ?`},
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes WHERE service_id = ?`},
		},
		[]planQuery{
			{deletion.KindProbes, `SELECT COUNT(*) FROM probes WHERE service_id = ?`},
			{deletion.KindProjectLinks, `SELECT COUNT(*) FROM declared_services WHERE id = ? AND environment_id IS NOT NULL`},
			{deletion.KindContainers, `SELECT COUNT(*) FROM containers
				WHERE unit_id IN (SELECT id FROM service_units WHERE service_id = ?)`},
			{deletion.KindAlerts, `SELECT COUNT(*) FROM alerts WHERE service_id = ?`},
			{deletion.KindIncidentLinks, `SELECT COUNT(*) FROM incident_targets WHERE service_id = ?`},
		})
}

// ProjectDeletionPlan : un projet est retenu par ses services déployés
// (R-C1-7) et par ceux qui, non rangés, porteraient le nom d'un autre service
// de leur machine (R-C1-3). Il emporte sa page publique, ses composants et
// leurs membres ; ses services observés restent, non rangés.
func (db *DB) ProjectDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return projectDeletionPlan(ctx, db.sql, id)
}

func projectDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	plan, err := readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindNameClashes, unplacedNameClashes(`s.environment_id IN (SELECT id FROM environments WHERE project_id = ?)`)},
		},
		[]planQuery{
			{deletion.KindPublications, `SELECT COUNT(*) FROM projects WHERE id = ? AND slug IS NOT NULL`},
			{deletion.KindComponents, `SELECT COUNT(*) FROM status_components WHERE project_id = ?`},
			{deletion.KindMembers, `SELECT COUNT(*) FROM status_component_members
				WHERE component_id IN (SELECT id FROM status_components WHERE project_id = ?)`},
		},
		[]planQuery{
			{deletion.KindProjectLinks, `SELECT COUNT(*) FROM declared_services
				WHERE environment_id IN (SELECT id FROM environments WHERE project_id = ?)`},
		})
	if err != nil {
		return deletion.Plan{}, err
	}
	// Le prédicat « déployé » est du code, pas une requête : il passe en tête,
	// c'est le refus que l'opérateur lit d'abord.
	deployed, err := deployedServicesOf(ctx, db, id)
	if err != nil {
		return deletion.Plan{}, err
	}
	var retained deletion.Plan
	retained.Block(deletion.KindDeployedServices, deployed)
	plan.Blockers = append(retained.Blockers, plan.Blockers...)
	return plan, nil
}

// unplacedNameClashes liste les services du périmètre qui, non rangés,
// porteraient le nom d'un autre service de leur machine, rangé ou non
// (R-C1-3). Le périmètre est une condition fixe du code sur l'alias s, dont
// l'unique paramètre est l'objet retiré.
func unplacedNameClashes(scope string) string {
	return `SELECT DISTINCT s.id, s.name FROM declared_services s JOIN declared_services other
		ON other.machine_id = s.machine_id AND other.name = s.name AND other.id != s.id
		WHERE ` + scope + `
		ORDER BY s.name, s.id`
}

// leavingServices : les services d'un environnement qui partent avec lui, ses
// déclarations gérées ou libres (managedCondition). Les observés restent,
// non rangés.
const leavingServices = `SELECT id FROM declared_services WHERE environment_id = ? AND ` + managedCondition

// leftDeclaredCondition : le service a quitté « declared », un déploiement
// l'a écrit sur sa machine (R-C2-10). Une condition fixe du code.
const leftDeclaredCondition = `life != 'declared'`

// EnvironmentDeletionPlan : un environnement est retenu par un service qui a
// quitté « declared », jugé service par service (R-C2-10) ; par ce qui vise
// un service qui partirait avec lui, sondes et composants de statut ; et par
// un service observé qui, non rangé, porterait le nom d'un autre de sa
// machine (R-C1-3). Sinon ses déclarations gérées partent avec lui, ses
// services observés restent, non rangés.
func (db *DB) EnvironmentDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return environmentDeletionPlan(ctx, db.sql, id)
}

func environmentDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindStartedServices, `SELECT id, name FROM declared_services
				WHERE environment_id = ? AND ` + leftDeclaredCondition + ` ORDER BY name, id`},
			{deletion.KindProbes, `SELECT id, name FROM probes WHERE service_id IN (` + leavingServices + `) ORDER BY name, id`},
			{deletion.KindComponents, componentsShowingWhere(`service_id IN (` + leavingServices + `)`)},
			{deletion.KindNameClashes, unplacedNameClashes(`s.environment_id = ? AND NOT (s.` + managedCondition + `)`)},
		},
		[]planQuery{
			{deletion.KindDeclaredServices, `SELECT COUNT(*) FROM (` + leavingServices + `)`},
			{deletion.KindUnits, `SELECT COUNT(*) FROM service_units WHERE service_id IN (` + leavingServices + `)`},
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes WHERE service_id IN (` + leavingServices + `)`},
		},
		[]planQuery{
			{deletion.KindProjectLinks, `SELECT COUNT(*) FROM declared_services WHERE environment_id = ? AND NOT (` + managedCondition + `)`},
		})
}

// ProbeDeletionPlan : la sonde est retenue par une page publique qui
// l'affiche ; elle emporte son historique.
func (db *DB) ProbeDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return probeDeletionPlan(ctx, db.sql, id)
}

func probeDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindComponents, componentsShowing("probe_id")},
		},
		[]planQuery{
			{deletion.KindProbeResults, `SELECT COUNT(*) FROM probe_results WHERE probe_id = ?`},
			{deletion.KindProbeDays, `SELECT COUNT(*) FROM probe_days WHERE probe_id = ?`},
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes WHERE probe_id = ?`},
		},
		[]planQuery{
			{deletion.KindAlerts, `SELECT COUNT(*) FROM alerts WHERE probe_id = ?`},
			{deletion.KindIncidentLinks, `SELECT COUNT(*) FROM incident_targets WHERE probe_id = ?`},
		})
}

// HeartbeatDeletionPlan : la tâche est retenue par une page publique qui
// l'affiche ; elle emporte son historique.
func (db *DB) HeartbeatDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return heartbeatDeletionPlan(ctx, db.sql, id)
}

func heartbeatDeletionPlan(ctx context.Context, db planQuerier, id string) (deletion.Plan, error) {
	return readPlan(ctx, db, id,
		[]planQuery{
			{deletion.KindComponents, componentsShowing("heartbeat_id")},
		},
		[]planQuery{
			{deletion.KindHeartbeatPings, `SELECT COUNT(*) FROM heartbeat_pings WHERE heartbeat_id = ?`},
			{deletion.KindHeartbeatRuns, `SELECT COUNT(*) FROM heartbeat_runs WHERE heartbeat_id = ?`},
			{deletion.KindSilences, `SELECT COUNT(*) FROM mutes WHERE heartbeat_id = ?`},
		},
		[]planQuery{
			{deletion.KindAlerts, `SELECT COUNT(*) FROM alerts WHERE heartbeat_id = ?`},
			{deletion.KindIncidentLinks, `SELECT COUNT(*) FROM incident_targets WHERE heartbeat_id = ?`},
		})
}

// ComponentDeletionPlan : un composant ne retient rien ; il emporte ses
// membres. Les incidents visent des objets, ils n'en retiennent aucun.
func (db *DB) ComponentDeletionPlan(ctx context.Context, id string) (deletion.Plan, error) {
	return readPlan(ctx, db.sql, id, nil,
		[]planQuery{
			{deletion.KindMembers, `SELECT COUNT(*) FROM status_component_members WHERE component_id = ?`},
		},
		nil)
}

// readPlan lit un plan : ce qui retient, ce qui part, ce qui se détache. Un
// genre vide n'y figure pas.
func readPlan(ctx context.Context, db planQuerier, id string, blockers, removes, detaches []planQuery) (deletion.Plan, error) {
	var plan deletion.Plan
	for _, blocker := range blockers {
		objects, err := blockingObjects(ctx, db, blocker.query, id)
		if err != nil {
			return deletion.Plan{}, fmt.Errorf("list %s: %w", blocker.kind, err)
		}
		plan.Block(blocker.kind, objects)
	}
	for _, removed := range removes {
		count, err := countFor(ctx, db, removed.query, id)
		if err != nil {
			return deletion.Plan{}, fmt.Errorf("count %s: %w", removed.kind, err)
		}
		plan.Remove(removed.kind, count)
	}
	for _, detached := range detaches {
		count, err := countFor(ctx, db, detached.query, id)
		if err != nil {
			return deletion.Plan{}, fmt.Errorf("count %s: %w", detached.kind, err)
		}
		plan.Detach(detached.kind, count)
	}
	return plan, nil
}

func blockingObjects(ctx context.Context, db planQuerier, query, id string) ([]deletion.Object, error) {
	rows, err := db.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	return collect(rows, scanDeletionObject)
}

func scanDeletionObject(row scanner) (deletion.Object, error) {
	var object deletion.Object
	if err := row.Scan(&object.ID, &object.Name); err != nil {
		return deletion.Object{}, err
	}
	return object, nil
}

func countFor(ctx context.Context, db planQuerier, query, id string) (int, error) {
	var count int
	if err := db.QueryRowContext(ctx, query, id).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

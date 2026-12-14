package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/backup"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// Ce que la page Sauvegardes lit : la clé (jamais sa part privée, ni la
// phrase), les destinations avec le droit de leur agent, les plans et le
// dernier ordre de chacun.
type backupsJSON struct {
	Keyring      *backupKeyringJSON      `json:"keyring"`
	Destinations []backupDestinationJSON `json:"destinations"`
	Plans        []backupPlanJSON        `json:"plans"`
	NightHour    int                     `json:"night_hour"`
}

type backupKeyringJSON struct {
	Recipient   string    `json:"recipient"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
}

type backupDestinationJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Path        string `json:"path"`
	// ok, missing, unavailable ou unknown : l'agent peut-il écrire dans ce
	// dossier. Avec unavailable, right_reason dit pourquoi son compte ne le
	// peut pas ; l'envoi reste permis, l'agent refusera avec la raison.
	Right       string    `json:"right"`
	RightReason string    `json:"right_reason,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type backupPlanJSON struct {
	Subject string `json:"subject"`
	// Le libellé affiché ; vide, la page montre le sujet.
	Name string `json:"name"`
	// database ou agent. Avec agent, la machine qui produit, le producteur et
	// ce qu'il en prend ; vides pour la base.
	SourceKind        string     `json:"source_kind"`
	SourceMachineID   string     `json:"source_machine_id"`
	SourceMachineName string     `json:"source_machine_name"`
	Producer          string     `json:"producer"`
	Selector          string     `json:"selector"`
	DestinationID     string     `json:"destination_id"`
	Keep              int        `json:"keep"`
	Schedule          string     `json:"schedule"`
	LastAttemptAt     *time.Time `json:"last_attempt_at"`
	// La clé du refus de la dernière tentative qui n'a pas pu partir, ou le
	// premier souci de son passage (« backup.target_failed:312:producer_failed »).
	LastError string `json:"last_error"`
	// Le dernier ordre du plan : le backup.receive du dernier passage, ou
	// l'ordre en cours pendant qu'il dure ; null s'il n'y en a pas ou plus.
	LastRun *actionRunJSON `json:"last_run"`
	// Les cibles du dernier passage d'un plan machine, reçues et en échec ;
	// zéro et zéro pour la base, ou après un redémarrage de serve (les comptes
	// ne sont pas gardés en base).
	LastTargetsOK     int `json:"last_targets_ok"`
	LastTargetsFailed int `json:"last_targets_failed"`
}

type backupKeyringRequest struct {
	Passphrase string `json:"passphrase"`
	Replace    bool   `json:"replace"`
}

type backupDestinationRequest struct {
	Name      string `json:"name"`
	MachineID string `json:"machine_id"`
	Path      string `json:"path"`
}

// Le sujet du plan vient de l'adresse, pas du corps.
type backupPlanRequest struct {
	Name            string `json:"name"`
	SourceKind      string `json:"source_kind"`
	SourceMachineID string `json:"source_machine_id"`
	Producer        string `json:"producer"`
	Selector        string `json:"selector"`
	DestinationID   string `json:"destination_id"`
	Keep            int    `json:"keep"`
}

func backupKeyringToJSON(keyring backup.Keyring) backupKeyringJSON {
	return backupKeyringJSON{Recipient: keyring.Recipient, Fingerprint: keyring.Fingerprint, CreatedAt: keyring.CreatedAt.UTC()}
}

func backupDestinationToJSON(view backup.DestinationView) backupDestinationJSON {
	return backupDestinationJSON{
		ID: view.ID, Name: view.Name, MachineID: view.MachineID, MachineName: view.MachineName, Path: view.Path,
		Right: string(view.Right), RightReason: view.RightReason, CreatedAt: view.CreatedAt.UTC(),
	}
}

// backupPlanToJSON pose le dernier ordre du plan ; run est nil s'il n'y en a
// pas.
func backupPlanToJSON(ctx context.Context, plan backup.Plan, run *action.Run) backupPlanJSON {
	out := backupPlanJSON{
		Subject: plan.Subject, Name: plan.Name, SourceKind: plan.SourceKind, SourceMachineID: plan.SourceMachineID,
		SourceMachineName: plan.SourceMachineName, Producer: plan.Producer, Selector: plan.Selector,
		DestinationID: plan.DestinationID, Keep: plan.Keep, Schedule: plan.Schedule,
		LastAttemptAt: httpx.TimeOrNil(plan.LastAttemptAt), LastError: plan.LastError,
		LastTargetsOK: plan.LastTargetsOK, LastTargetsFailed: plan.LastTargetsFailed,
	}
	if run != nil {
		converted := actionRunToJSON(ctx, *run)
		out.LastRun = &converted
	}
	return out
}

// lastBackupRun relit le dernier ordre du plan ; la purge des runs a pu
// l'emporter, ce n'est pas une erreur.
func (s *Server) lastBackupRun(ctx context.Context, plan backup.Plan) (*action.Run, error) {
	if plan.LastRunID == "" {
		return nil, nil
	}
	run, err := s.reader.GetActionRun(ctx, plan.LastRunID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

func (s *Server) getBackups(w http.ResponseWriter, r *http.Request) {
	overview, err := s.backups.Overview(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	response := backupsJSON{Destinations: orEmpty(httpx.ConvertAll(overview.Destinations, backupDestinationToJSON)), NightHour: int(overview.Night)}
	if overview.Keyring != nil {
		keyring := backupKeyringToJSON(*overview.Keyring)
		response.Keyring = &keyring
	}
	response.Plans = make([]backupPlanJSON, 0, len(overview.Plans))
	for _, plan := range overview.Plans {
		run, err := s.lastBackupRun(r.Context(), plan)
		if s.failed(w, r, err, nil) {
			return
		}
		response.Plans = append(response.Plans, backupPlanToJSON(r.Context(), plan, run))
	}
	s.writeAPI(w, http.StatusOK, response)
}

// La phrase arrive ici et nulle part ailleurs : le composant la voit le
// temps de sceller la clé, rien ne l'écrit.
func (s *Server) createBackupKeyring(w http.ResponseWriter, r *http.Request) {
	var request backupKeyringRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	keyring, err := s.backups.CreateKeyring(r.Context(), request.Passphrase, request.Replace)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, backupKeyringToJSON(keyring))
}

func (s *Server) createBackupDestination(w http.ResponseWriter, r *http.Request) {
	var request backupDestinationRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	created, err := s.backups.CreateDestination(r.Context(), backup.DestinationDefinition(request))
	if s.failed(w, r, err, nil) {
		return
	}
	// Le droit se relit avec la liste : la création rend la destination telle
	// que la liste la montrerait.
	overview, err := s.backups.Overview(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	for _, view := range overview.Destinations {
		if view.ID == created.ID {
			s.writeAPI(w, http.StatusCreated, backupDestinationToJSON(view))
			return
		}
	}
	s.writeAPI(w, http.StatusCreated, backupDestinationToJSON(backup.DestinationView{Destination: created, Right: agentpolicy.FitUnknown}))
}

func (s *Server) deleteBackupDestination(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.backups.DeleteDestination(r.Context(), r.PathValue("id")), backup.ErrNotFound)
}

func (s *Server) saveBackupPlan(w http.ResponseWriter, r *http.Request) {
	var request backupPlanRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	plan, err := s.backups.SavePlan(r.Context(), backup.PlanDefinition{
		Subject: r.PathValue("subject"), Name: request.Name, SourceKind: request.SourceKind,
		SourceMachineID: request.SourceMachineID, Producer: request.Producer, Selector: request.Selector,
		DestinationID: request.DestinationID, Keep: request.Keep,
	})
	if s.failed(w, r, err, nil) {
		return
	}
	run, err := s.lastBackupRun(r.Context(), plan)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, backupPlanToJSON(r.Context(), plan, run))
}

func (s *Server) deleteBackupPlan(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.backups.DeletePlan(r.Context(), r.PathValue("subject")), backup.ErrNotFound)
}

// runBackup lance la sauvegarde du plan tout de suite ; la réponse est son
// premier ordre, dont l'état avance ensuite par le direct : backup.receive pour
// la base, backup.produce pour un plan machine, dont le passage dure des heures.
func (s *Server) runBackup(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !s.readAPI(w, r, &request) {
		return
	}
	run, err := s.backups.RunNow(r.Context(), r.PathValue("subject"))
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

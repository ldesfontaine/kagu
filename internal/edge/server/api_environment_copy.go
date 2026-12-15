package server

import (
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Copier un environnement (C2) : le plan se lit d'abord, la copie le refait et
// refuse un plan périmé. Elle déclare seulement : rien ne part vers une machine.

// copyEnvironmentRequest : plan_hash est l'empreinte du plan lu ; vide (un
// jeton ne lit pas le plan), rien n'est comparé. machine_id vide : chaque
// service garde la machine de sa source.
type copyEnvironmentRequest struct {
	Name      string `json:"name"`
	MachineID string `json:"machine_id"`
	PlanHash  string `json:"plan_hash"`
}

// copyPlanJSON est le plan de la copie : ce que chaque service devient, ce que
// la copie laisse, et ce qui l'arrête. Jamais une valeur de variable.
type copyPlanJSON struct {
	EnvironmentID string                `json:"environment_id"`
	SourceName    string                `json:"source_name"`
	ProjectID     string                `json:"project_id"`
	ProjectName   string                `json:"project_name"`
	Name          string                `json:"name"`
	MachineID     string                `json:"machine_id"`
	Services      []plannedCopyJSON     `json:"services"`
	Recreate      []string              `json:"recreate"`
	CopiedOnce    []string              `json:"copied_once"`
	Machines      []copyMachineNoteJSON `json:"machines"`
	Conflicts     []copyConflictJSON    `json:"conflicts"`
	Applicable    bool                  `json:"applicable"`
	Hash          string                `json:"hash"`
}

type plannedCopyJSON struct {
	SourceID           string   `json:"source_id"`
	Name               string   `json:"name"`
	MachineID          string   `json:"machine_id"`
	MachineName        string   `json:"machine_name"`
	Folder             string   `json:"folder"`
	ComposeProject     string   `json:"compose_project"`
	Addresses          []string `json:"addresses"`
	DroppedPorts       []int    `json:"dropped_ports"`
	PortOnly           []int    `json:"port_only"`
	Variables          []string `json:"variables"`
	PausedProbes       []string `json:"paused_probes"`
	SkippedProbes      []string `json:"skipped_probes"`
	PasswordsNotCopied []string `json:"passwords_not_copied"`
}

type copyMachineNoteJSON struct {
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Kind        string `json:"kind"`
}

type copyConflictJSON struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
}

// copyRefusalJSON est le refus d'une copie dont le plan a changé ou retient :
// il rend le plan d'aujourd'hui, que l'écran montre sans le redemander.
type copyRefusalJSON struct {
	Error string       `json:"error"`
	Plan  copyPlanJSON `json:"plan"`
}

// copiedEnvironmentJSON : l'environnement né de la copie, et le plan écrit.
type copiedEnvironmentJSON struct {
	environmentJSON
	Plan copyPlanJSON `json:"plan"`
}

func copyPlanToJSON(plan directory.CopyPlan) copyPlanJSON {
	return copyPlanJSON{
		EnvironmentID: plan.EnvironmentID, SourceName: plan.SourceName, ProjectID: plan.ProjectID, ProjectName: plan.ProjectName,
		Name: plan.Name, MachineID: plan.MachineID,
		Services:   httpx.ConvertAll(plan.Services, plannedCopyToJSON),
		Recreate:   orEmpty(plan.Recreate),
		CopiedOnce: orEmpty(plan.CopiedOnce),
		Machines: httpx.ConvertAll(plan.Machines, func(note directory.CopyMachineNote) copyMachineNoteJSON {
			return copyMachineNoteJSON{MachineID: note.MachineID, MachineName: note.MachineName, Kind: string(note.Kind)}
		}),
		Conflicts: httpx.ConvertAll(plan.Conflicts, func(conflict directory.CopyConflict) copyConflictJSON {
			return copyConflictJSON{Kind: string(conflict.Kind), Subject: conflict.Subject}
		}),
		Applicable: plan.Applicable(),
		Hash:       plan.Hash,
	}
}

func plannedCopyToJSON(planned directory.PlannedCopy) plannedCopyJSON {
	return plannedCopyJSON{
		SourceID: planned.SourceID, Name: planned.Name, MachineID: planned.MachineID, MachineName: planned.MachineName,
		Folder: planned.Folder, ComposeProject: planned.ComposeProject,
		Addresses: orEmpty(planned.Addresses), DroppedPorts: orEmpty(planned.DroppedPorts), PortOnly: orEmpty(planned.PortOnly),
		Variables: orEmpty(planned.Variables), PausedProbes: orEmpty(planned.PausedProbes), SkippedProbes: orEmpty(planned.SkippedProbes),
		PasswordsNotCopied: orEmpty(planned.PasswordsNotCopied),
	}
}

// getEnvironmentCopyPlan dit ce que copier l'environnement ferait, sans rien
// écrire : une lecture de session, comme les plans de retrait.
func (s *Server) getEnvironmentCopyPlan(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	plan, err := s.directory.PlanCopy(r.Context(), r.PathValue("id"), directory.CopyRequest{Name: query.Get("name"), MachineID: query.Get("machine_id")})
	if s.failed(w, r, err, directory.ErrEnvironmentNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, copyPlanToJSON(plan))
}

// copyEnvironment copie l'environnement si son plan est celui qu'on a lu.
func (s *Server) copyEnvironment(w http.ResponseWriter, r *http.Request) {
	var request copyEnvironmentRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	created, plan, err := s.directory.CopyEnvironment(r.Context(), r.PathValue("id"),
		directory.CopyRequest{Name: request.Name, MachineID: request.MachineID, PlanHash: request.PlanHash})
	// Ces deux refus rendent le plan d'aujourd'hui : on relit ce qui a changé
	// ou ce qui retient.
	if errors.Is(err, directory.ErrCopyPlanChanged) || errors.Is(err, directory.ErrCopyNotApplicable) {
		key, _ := refusal.KeyOf(err)
		// Le plan est une lecture de session (R-A4-15) : un jeton reçoit la clé seule.
		if _, byToken := apiTokenFrom(r.Context()); byToken {
			s.apiRefuse(w, refusalStatus(err), key)
			return
		}
		s.writeAPI(w, refusalStatus(err), copyRefusalJSON{Error: key, Plan: copyPlanToJSON(plan)})
		return
	}
	if s.failed(w, r, err, directory.ErrEnvironmentNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, copiedEnvironmentJSON{environmentJSON: environmentToJSON(created), Plan: copyPlanToJSON(plan)})
}

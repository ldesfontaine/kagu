package server

import (
	"context"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// « Remplacer par cette machine » (R-E3-11, R-OBJ-12) : depuis la fiche d'une
// machine hors ligne, niveau 3 ; et, pour la machine Kagu, par setup --restore
// sur la socket de contrôle, à root seul.

type replaceMachineRequest struct {
	By   string `json:"by"`
	Name string `json:"name"`
}

// replacementJSON : pour chaque service restauré, le sujet de ses étapes ; les
// services passés sans sauvegarde à restaurer ; et, par machine dont l'agent
// n'a pas la clé du serveur, la ligne que root y colle (R-E3-3).
type replacementJSON struct {
	Subjects    map[string]string `json:"subjects"`
	NotRestored []string          `json:"not_restored"`
	TrustLines  []trustLineJSON   `json:"trust_lines"`
}

type trustLineJSON struct {
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Line        string `json:"line"`
}

func (s *Server) replaceMachine(w http.ResponseWriter, r *http.Request) {
	var request replaceMachineRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	replaced, err := s.restic.ReplaceMachine(r.Context(), r.PathValue("id"), request.By, request.Name)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeReplacement(w, r, replaced)
}

// offerLocalReplacementToRoot rend le jeton du nouvel agent de la machine Kagu
// restaurée (machine.OfferLocalReplacement).
func (s *Server) offerLocalReplacementToRoot(w http.ResponseWriter, r *http.Request) {
	if !s.readEmptyBody(w, r) {
		return
	}
	cleartext, token, err := s.machines.OfferLocalReplacement(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, localEnrollmentResponse{Token: cleartext, ExpiresAt: token.ExpiresAt})
}

// replaceLocalMachine joue « Remplacer par cette machine » pour la machine
// Kagu, qui se remplace elle-même : root a lancé setup --restore, c'est sa
// confirmation ; le nom est celui que la base restaurée porte.
func (s *Server) replaceLocalMachine(w http.ResponseWriter, r *http.Request) {
	if !s.readEmptyBody(w, r) {
		return
	}
	local, err := s.machines.Get(r.Context(), machine.LocalID)
	if s.failed(w, r, err, nil) {
		return
	}
	replaced, err := s.restic.ReplaceMachine(r.Context(), machine.LocalID, machine.LocalID, local.Name)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeReplacement(w, r, replaced)
}

func (s *Server) writeReplacement(w http.ResponseWriter, r *http.Request, replaced restic.Replacement) {
	lines, err := s.trustLines(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusAccepted, replacementJSON{
		Subjects: replaced.Subjects, NotRestored: nonNil(replaced.NotRestored), TrustLines: lines,
	})
}

// trustLines rend, par machine dont l'agent actif n'a pas épinglé une clé que
// le serveur signe, la ligne « trust set » qui la remplace (jamais « trust add »,
// R-A3-14). Avec une seule machine, la machine Kagu, elle est vide : setup a
// posé la clé lui-même.
func (s *Server) trustLines(ctx context.Context) ([]trustLineJSON, error) {
	public, fingerprint, err := s.actions.ServerKey()
	if err != nil {
		return nil, err
	}
	machines, err := s.machines.List(ctx)
	if err != nil {
		return nil, err
	}
	lines := []trustLineJSON{}
	for _, status := range machines {
		if !status.Agent.IsActive() || status.Agent.TrustsServerKey(fingerprint, s.actions.PreviousServerKey()) {
			continue
		}
		lines = append(lines, trustLineJSON{MachineID: status.ID, MachineName: status.Name, Line: agentpolicy.ServerKeyLine(public)})
	}
	return lines, nil
}

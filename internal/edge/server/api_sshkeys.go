package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
)

// Les clés SSH autorisées d'une machine, telles que son agent les a relevées :
// des faits sur chaque clé publique (type, longueur, empreinte, commentaire,
// nom des options), rien du contenu d'un fichier. Le serveur ne juge pas une
// clé « faible » ; le front le déduit de la longueur et du type.
type sshKeyJSON struct {
	File        string   `json:"file"`
	Fingerprint string   `json:"fingerprint"`
	Type        string   `json:"type"`
	Bits        int      `json:"bits"`
	Comment     string   `json:"comment"`
	Options     []string `json:"options"`
	// Recognized : l'empreinte est dans la liste des clés reconnues, sur toutes
	// les machines (R-E2-4).
	Recognized bool `json:"recognized"`
}

type sshAccountJSON struct {
	Name      string       `json:"name"`
	UID       int64        `json:"uid"`
	State     string       `json:"state"`
	Truncated bool         `json:"truncated"`
	Ignored   int          `json:"ignored"`
	Keys      []sshKeyJSON `json:"keys"`
}

// Le relevé d'une machine. reported_at est nul tant que son agent n'en a
// envoyé aucun : un agent plus ancien n'en envoie pas.
type sshReportJSON struct {
	MachineID   string           `json:"machine_id"`
	MachineName string           `json:"machine_name"`
	ReportedAt  *time.Time       `json:"reported_at"`
	Truncated   bool             `json:"truncated"`
	Accounts    []sshAccountJSON `json:"accounts"`
}

// La vue « quelle clé ouvre quoi » : le relevé de chaque machine ; le front
// regroupe par empreinte.
type sshMatrixResponse struct {
	Machines []sshReportJSON `json:"machines"`
}

func (s *Server) getMachineSSHKeys(w http.ResponseWriter, r *http.Request) {
	snapshot, err := s.sshKeys.Machine(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	recognized, err := s.exposure.Recognized(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, sshReportOf(snapshot, recognized))
}

func (s *Server) getSSHKeyMatrix(w http.ResponseWriter, r *http.Request) {
	snapshots, err := s.sshKeys.Matrix(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	recognized, err := s.exposure.Recognized(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	reports := make([]sshReportJSON, 0, len(snapshots))
	for _, snapshot := range snapshots {
		reports = append(reports, sshReportOf(snapshot, recognized))
	}
	s.writeAPI(w, http.StatusOK, sshMatrixResponse{Machines: reports})
}

func sshReportOf(snapshot sshkeys.Snapshot, recognized map[string]bool) sshReportJSON {
	return sshReportJSON{
		MachineID:   snapshot.MachineID,
		MachineName: snapshot.MachineName,
		ReportedAt:  httpx.TimeOrNil(snapshot.ReportedAt),
		Truncated:   snapshot.Truncated,
		Accounts:    httpx.ConvertAll(snapshot.Accounts, func(account sshkeys.Account) sshAccountJSON { return sshAccountOf(account, recognized) }),
	}
}

func sshAccountOf(account sshkeys.Account, recognized map[string]bool) sshAccountJSON {
	return sshAccountJSON{
		Name:      account.Name,
		UID:       account.UID,
		State:     string(account.State),
		Truncated: account.Truncated,
		Ignored:   account.Ignored,
		Keys:      httpx.ConvertAll(account.Keys, func(key sshkeys.Key) sshKeyJSON { return sshKeyOf(key, recognized) }),
	}
}

func sshKeyOf(key sshkeys.Key, recognized map[string]bool) sshKeyJSON {
	return sshKeyJSON{
		File: key.File, Fingerprint: key.Fingerprint, Type: key.Type, Bits: key.Bits,
		Comment: key.Comment, Options: orEmpty(key.Options), Recognized: recognized[key.Fingerprint],
	}
}

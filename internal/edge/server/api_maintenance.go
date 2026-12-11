package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
)

// L'entretien d'une machine (E1) : ce que son agent a relevé des mises à jour
// du système, l'état que ce relevé permet d'affirmer et la fin de maintenance
// du système. Aucune écriture : l'entretien n'a que des lectures (R-E1-8).
// Sans compte (pending, security : null) tant que l'état n'est pas observed ;
// jamais « à jour ».
type maintenanceJSON struct {
	MachineID       string `json:"machine_id"`
	State           string `json:"state"`
	Reason          string `json:"reason"`
	PackageManager  string `json:"package_manager"`
	Pending         *int   `json:"pending"`
	Security        *int   `json:"security"`
	RebootRequired  *bool  `json:"reboot_required"`
	KernelRunning   string `json:"kernel_running"`
	KernelInstalled string `json:"kernel_installed"`
	// null : les listes n'ont jamais été rafraîchies, ou rien n'a été relevé.
	ListsRefreshedAt *time.Time            `json:"lists_refreshed_at"`
	CollectedAt      *time.Time            `json:"collected_at"`
	Packages         []maintenancePackJSON `json:"packages"`
	Lifecycle        *lifecycleJSON        `json:"lifecycle,omitempty"`
}

type maintenancePackJSON struct {
	Name     string `json:"name"`
	From     string `json:"from"`
	To       string `json:"to"`
	Security bool   `json:"security"`
}

// Les champs de tiers de cette lecture (R-E1-10) : les noms de paquets, leurs
// versions et les noms de noyau viennent de dépôts tiers (source
// « systemd_unit », A4 §5). Les comptes et la date des listes, calculés par
// l'agent et bornés par le serveur, restent sans marque. Tant que la marque
// n'existe pas (T11-02), un jeton ne les reçoit pas ; la personne les lit.
const maintenanceThirdPartySource = "systemd_unit"

var maintenanceThirdPartyFields = []string{"packages[].name", "packages[].from", "packages[].to", "kernel_running", "kernel_installed"}

func (s *Server) getMachineMaintenance(w http.ResponseWriter, r *http.Request) {
	machineID := r.PathValue("id")
	found, err := s.machines.Get(r.Context(), machineID)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	snapshot, err := s.osUpdates.Machine(r.Context(), machineID)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	response := maintenanceOf(snapshot, s.now())
	enabled, err := s.lifecycleEnabled(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	if enabled {
		response.Lifecycle = lifecycleToJSON(s.lifecycle.OfSystem(found.OS))
	}
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		response = withoutMaintenanceThirdPartyText(response)
	}
	s.writeAPI(w, http.StatusOK, response)
}

// maintenanceOf rend le relevé à l'heure now : tant que l'état n'est pas
// observed, aucun compte ni aucune liste ne sort.
func maintenanceOf(snapshot osupdate.Snapshot, now time.Time) maintenanceJSON {
	state := snapshot.StateAt(now)
	response := maintenanceJSON{
		MachineID:      snapshot.MachineID,
		State:          string(state),
		Reason:         string(snapshot.Reason),
		PackageManager: snapshot.PackageManager,
		CollectedAt:    httpx.TimeOrNil(snapshot.ReportedAt),
		Packages:       []maintenancePackJSON{},
	}
	if snapshot.KernelKnown() {
		reboot := snapshot.RebootExpected()
		response.RebootRequired = &reboot
		response.KernelRunning, response.KernelInstalled = snapshot.KernelRunning, snapshot.KernelInstalled
	}
	if snapshot.ListsRefreshedAt > 0 {
		response.ListsRefreshedAt = httpx.TimeOrNil(time.Unix(snapshot.ListsRefreshedAt, 0))
	}
	if state != osupdate.StateObserved {
		return response
	}
	response.Pending, response.Security = &snapshot.Pending, &snapshot.Security
	response.Packages = httpx.ConvertAll(snapshot.Packages, func(update osupdate.Package) maintenancePackJSON {
		return maintenancePackJSON{Name: update.Name, From: update.From, To: update.To, Security: update.Security}
	})
	return response
}

// withoutMaintenanceThirdPartyText retire de la réponse les champs de
// maintenanceThirdPartyFields.
func withoutMaintenanceThirdPartyText(response maintenanceJSON) maintenanceJSON {
	response.KernelRunning, response.KernelInstalled = "", ""
	packages := make([]maintenancePackJSON, 0, len(response.Packages))
	for _, update := range response.Packages {
		packages = append(packages, maintenancePackJSON{Security: update.Security})
	}
	response.Packages = packages
	return response
}

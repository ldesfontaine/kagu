package server

import (
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Ce qui écoute sur une machine et pourquoi (E2). Le verdict est « écoute » :
// Kagu ne dit jamais « exposé », il ne voit pas le pare-feu (R-E2-2). La portée
// est l'un de trois mots ; l'adresse d'écoute n'est jamais gardée. L'explication
// est calculée à chaque lecture, jamais stockée (R-E2-1).
type exposurePortJSON struct {
	Port        int             `json:"port"`
	Protocol    string          `json:"protocol"`
	Reach       string          `json:"reach"`
	Account     string          `json:"account"`
	Verdict     string          `json:"verdict"`
	ExplainedBy explanationJSON `json:"explained_by"`
	FirstSeenAt time.Time       `json:"first_seen_at"`
	SeenCount   int             `json:"seen_count"`
	CollectedAt time.Time       `json:"collected_at"`
}

// explanationJSON : kind vaut service, docker, product, expected ou
// unexplained ; le service n'est nommé que pour kind = service, la note que
// pour kind = expected.
type explanationJSON struct {
	Kind        string `json:"kind"`
	ServiceID   string `json:"service_id"`
	ServiceName string `json:"service_name"`
	Note        string `json:"note"`
}

type exposureResponse struct {
	MachineID string `json:"machine_id"`
	// PortsObserved : le dernier rapport portait les ports. Faux, `ports` est
	// vide ou celui d'un relevé plus ancien (collected_at) : « non observé ».
	PortsObserved bool               `json:"ports_observed"`
	Ports         []exposurePortJSON `json:"ports"`
	SSH           sshReportJSON      `json:"ssh"`
}

// Les champs de tiers de cette lecture (R-E2-10) : le nom d'un compte et le
// commentaire d'une clé viennent de fichiers de la machine (source
// « host_name »). Ports, protocoles, portées et empreintes sont bornés par
// l'agent et le serveur : sans marque. Tant que la marque n'existe pas
// (T11-02), un jeton ne les reçoit pas ; la personne les lit.
const exposureThirdPartySource = "host_name"

var exposureThirdPartyFields = []string{"ports[].account", "ssh.accounts[].name", "ssh.accounts[].keys[].comment"}

func (s *Server) getMachineExposure(w http.ResponseWriter, r *http.Request) {
	machineID := r.PathValue("id")
	keys, err := s.sshKeys.Machine(r.Context(), machineID)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	ports, err := s.exposure.Machine(r.Context(), machineID)
	if s.failed(w, r, err, nil) {
		return
	}
	observed, err := s.exposure.PortsObserved(r.Context(), machineID)
	if s.failed(w, r, err, nil) {
		return
	}
	recognized, err := s.exposure.Recognized(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	response := exposureResponse{
		MachineID:     machineID,
		PortsObserved: observed,
		Ports:         httpx.ConvertAll(ports, exposurePortOf),
		SSH:           sshReportOf(keys, recognized),
	}
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		response = withoutThirdPartyText(response)
	}
	s.writeAPI(w, http.StatusOK, response)
}

func exposurePortOf(port exposure.Port) exposurePortJSON {
	return exposurePortJSON{
		Port:     port.Port,
		Protocol: string(port.Over()),
		Reach:    string(port.Reach),
		Account:  port.Account,
		Verdict:  exposure.VerdictListening,
		ExplainedBy: explanationJSON{
			Kind: string(port.Explanation.Kind), ServiceID: port.Explanation.ServiceID, ServiceName: port.Explanation.ServiceName, Note: port.Explanation.Note,
		},
		FirstSeenAt: port.FirstSeen,
		SeenCount:   port.SeenCount,
		CollectedAt: port.CollectedAt,
	}
}

// withoutThirdPartyText retire de la réponse les champs de
// exposureThirdPartyFields.
func withoutThirdPartyText(response exposureResponse) exposureResponse {
	for index := range response.Ports {
		response.Ports[index].Account = ""
	}
	accounts := make([]sshAccountJSON, 0, len(response.SSH.Accounts))
	for _, account := range response.SSH.Accounts {
		account.Name = ""
		keys := make([]sshKeyJSON, 0, len(account.Keys))
		for _, key := range account.Keys {
			key.Comment = ""
			keys = append(keys, key)
		}
		account.Keys = keys
		accounts = append(accounts, account)
	}
	response.SSH.Accounts = accounts
	return response
}

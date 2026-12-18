package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

// L'offre d'ajout d'une machine : prête quand le serveur a une adresse
// publique en https (R-B1-13), sinon la commande qui lui donne un domaine ;
// et les trois jeux, chacun avec ses droits groupés pour « Voir le détail ».
type joinOfferJSON struct {
	Ready      bool          `json:"ready"`
	DomainLine string        `json:"domain_line"`
	Sets       []joinSetJSON `json:"sets"`
}

type joinSetJSON struct {
	Set    string          `json:"set"`
	Groups []joinGroupJSON `json:"groups"`
}

type joinGroupJSON struct {
	Name   string   `json:"name"`
	Rights []string `json:"rights"`
}

// Un ajout nomme la machine, son rôle (les modules affichés) et le jeu de
// droits que la ligne portera.
type tokenRequest struct {
	Name string `json:"name"`
	// Le rôle de la machine ; absent, générique.
	Role string `json:"role"`
	Set  string `json:"set"`
}

// Ré-enrôler, avec le jeu que la ligne portera.
type reenrollRequest struct {
	Set string `json:"set"`
}

// Le jeton en clair, une seule fois, à part de la ligne d'ajout, qui ne le
// porte jamais (R-B1-10) : l'écran copie la ligne puis le jeton.
type tokenResponse struct {
	// L'identifiant du jeton : la tuile en lit l'avancement.
	ID      string `json:"id"`
	Name    string `json:"name"`
	Token   string `json:"token"`
	Set     string `json:"set"`
	Command string `json:"command"`
	// Le bloc #cloud-config d'une VM neuve, qui porte le jeton dans son
	// fichier (R-E6-1).
	CloudInit string `json:"cloud_init"`
	// Ré-enrôler : les deux commandes qui arrêtent l'agent en place et
	// retirent son identité, à jouer avant, l'une après l'autre ; vide pour
	// un ajout.
	ReenrollLines []string  `json:"reenroll_lines"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// arrivalJSON est l'avancement d'une machine qui arrive, lu sur son jeton :
// la tuile « en cours d'arrivée » le dessine (StepTrail) sans le recalculer.
type arrivalJSON struct {
	State     machine.ArrivalState `json:"state"`
	ExpiresAt time.Time            `json:"expires_at"`
	Steps     []step.Step          `json:"steps"`
}

// getTokenProgress rend l'avancement d'un jeton, servi ou non (niveau 0) :
// ses étapes, sans le jeton.
func (s *Server) getTokenProgress(w http.ResponseWriter, r *http.Request) {
	arrival, err := s.machines.ArrivalOf(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrTokenNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, arrivalJSON{State: arrival.State, ExpiresAt: arrival.ExpiresAt.UTC(), Steps: arrival.Steps})
}

// La migration d'un agent installé avant le retour arrière automatique : les
// lignes à coller sur la machine, avec le téléchargement vérifié du binaire.
// commands : pour un compte non root qui a sudo ; root_commands : pour root
// (su -), sans sudo, comme sur un hôte Proxmox. Les mêmes pour toutes les
// machines ; la version est celle de ce serveur. L'écran propose root_commands
// d'office quand la machine est un hôte Proxmox ou que son agent dit que sudo
// manque.
type agentMigrationJSON struct {
	Version      string `json:"version"`
	Commands     string `json:"commands"`
	RootCommands string `json:"root_commands"`
}

func (s *Server) getAgentMigration(w http.ResponseWriter, r *http.Request) {
	number := version.Number()
	if s.releases == nil {
		s.failed(w, r, release.ErrNoTrustedKey, nil)
		return
	}
	// Les empreintes du bloc sont celles que la bibliothèque relit, signature
	// vérifiée, au moment de servir : une version absente ou refusée ne donne
	// aucun bloc.
	current, err := release.ParseVersion(number)
	if err != nil {
		s.apiInternalError(w, r, err)
		return
	}
	signed, err := s.releases.Signed(current)
	if s.failed(w, r, err, release.ErrNoRelease) {
		return
	}
	commands, err := machine.GuardMigrationText(s.releasesURL, number, signed, false)
	if s.failed(w, r, err, release.ErrNoRelease) {
		return
	}
	rootCommands, err := machine.GuardMigrationText(s.releasesURL, number, signed, true)
	if s.failed(w, r, err, release.ErrNoRelease) {
		return
	}
	s.writeAPI(w, http.StatusOK, agentMigrationJSON{Version: number, Commands: commands, RootCommands: rootCommands})
}

// L'opérateur nomme la machine et choisit le jeu ; le jeton naît et se
// montre une seule fois. Sans adresse publique en https, aucun jeton ne
// naît : il n'y aurait pas de ligne pour lui.
func (s *Server) createMachineToken(w http.ResponseWriter, r *http.Request) {
	var request tokenRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	role, err := machine.ParseRole(request.Role)
	if s.failed(w, r, err, nil) {
		return
	}
	set, err := agentpolicy.ParseSet(request.Set)
	if s.failed(w, r, err, nil) {
		return
	}
	if s.failed(w, r, s.joinReady(), nil) {
		return
	}
	cleartext, token, err := s.machines.CreateToken(r.Context(), request.Name, role, setRightsShown(set))
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeToken(w, r, token, cleartext, set, []string{})
}

// setRightsShown : ce que le jeton garde du jeu, pour l'écran seulement ;
// aucun droit ne se pose depuis le jeton (R-DROIT-6), le jeu vient de la
// ligne.
func setRightsShown(set agentpolicy.Set) []agentpolicy.Capability {
	return set.Rights(agentpolicy.SetHost{ServicesRoot: brand.WorkspaceRoot})
}

// joinReady refuse l'ajout d'une machine tant que le serveur n'a pas
// d'adresse publique en https.
func (s *Server) joinReady() error {
	if !machine.JoinReady(s.publicURL) {
		return machine.ErrJoinNeedsDomain
	}
	return nil
}

func (s *Server) writeToken(w http.ResponseWriter, r *http.Request, token machine.Token, cleartext string, set agentpolicy.Set, reenrollLines []string) {
	_, fingerprint, err := s.actions.ServerKey()
	if s.failed(w, r, err, nil) {
		return
	}
	serverURL := strings.TrimRight(s.publicURL, "/")
	command, err := machine.JoinLine(s.releasesURL, version.Number(), serverURL, fingerprint, set)
	if s.failed(w, r, err, nil) {
		return
	}
	// Le bloc cloud-init est celui d'une VM neuve : un ré-enrôlement (des
	// lignes à jouer avant) ne l'offre pas, l'écran non plus.
	cloudInit := ""
	if len(reenrollLines) == 0 {
		cloudInit, err = machine.CloudInit(s.releasesURL, version.Number(), serverURL, fingerprint, set, cleartext)
		if s.failed(w, r, err, nil) {
			return
		}
	}
	s.writeAPI(w, http.StatusCreated, tokenResponse{
		ID:            token.ID,
		Name:          token.Name,
		Token:         cleartext,
		Set:           string(set),
		Command:       command,
		CloudInit:     cloudInit,
		ReenrollLines: reenrollLines,
		ExpiresAt:     token.ExpiresAt.UTC(),
	})
}

// joinOffer : ce que l'écran « Ajouter une machine » montre.
func (s *Server) joinOffer() *joinOfferJSON {
	offer := &joinOfferJSON{Ready: s.joinReady() == nil, DomainLine: machine.DomainLine()}
	for _, set := range agentpolicy.Sets() {
		shown := joinSetJSON{Set: string(set), Groups: []joinGroupJSON{}}
		for _, grouped := range set.Groups() {
			shown.Groups = append(shown.Groups, joinGroupJSON{Name: string(grouped.Group), Rights: grouped.Rights})
		}
		offer.Sets = append(offer.Sets, shown)
	}
	return offer
}

// Un jeton déjà parti est un jeton annulé : 204 dans les deux cas.
func (s *Server) cancelMachineToken(w http.ResponseWriter, r *http.Request) {
	err := s.machines.CancelToken(r.Context(), r.PathValue("id"))
	if err != nil && !errors.Is(err, machine.ErrTokenNotFound) {
		s.apiInternalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Ré-enrôler : un nouveau jeton pour la même machine, qui garde son id, et
// la ligne d'ajout avec le jeu choisi ; l'agent en place s'arrête d'abord.
// La machine Kagu ne se ré-enrôle que par setup.
func (s *Server) reenrollMachine(w http.ResponseWriter, r *http.Request) {
	var request reenrollRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	set, err := agentpolicy.ParseSet(request.Set)
	if s.failed(w, r, err, nil) {
		return
	}
	if s.failed(w, r, s.joinReady(), nil) {
		return
	}
	cleartext, token, err := s.machines.CreateReenrollToken(r.Context(), r.PathValue("id"), setRightsShown(set))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeToken(w, r, token, cleartext, set, machine.ReenrollLines())
}

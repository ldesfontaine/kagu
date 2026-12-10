package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les routes de root dont setup a besoin pour l'agent de la machine Kagu
// (B1) : le jeton qui l'enrôle, puis ce qu'il rapporte.

// localEnrollmentResponse porte le jeton en clair : il ne part que vers root,
// par la socket, et n'entre jamais au journal.
type localEnrollmentResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// offerLocalEnrollmentToRoot rend le jeton de l'agent de la machine Kagu
// (machine.OfferLocalEnrollment) : celui qui attend encore, sinon un neuf.
// 409 machine.local_enrolled quand elle a, ou a eu, un agent.
func (s *Server) offerLocalEnrollmentToRoot(w http.ResponseWriter, r *http.Request) {
	if !s.readEmptyBody(w, r) {
		return
	}
	cleartext, token, err := s.machines.OfferLocalEnrollment(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, localEnrollmentResponse{Token: cleartext, ExpiresAt: token.ExpiresAt})
}

// localAgentResponse dit où en est l'agent de la machine Kagu : enrôlé, en
// ligne, ses droits rapportés, et s'il peut déployer dans la racine des
// services (le verdict de agentpolicy.Fit, que setup affiche sans le
// recalculer).
type localAgentResponse struct {
	Enrolled bool    `json:"enrolled"`
	Online   bool    `json:"online"`
	Reported bool    `json:"reported"`
	Deploy   fitJSON `json:"deploy"`
}

func (s *Server) readLocalAgent(w http.ResponseWriter, r *http.Request) {
	local, err := s.machines.Get(r.Context(), machine.LocalID)
	if errors.Is(err, machine.ErrNotFound) {
		s.writeAPI(w, http.StatusOK, localAgentResponse{Deploy: fitJSON{State: string(agentpolicy.FitMissing)}})
		return
	}
	if s.failed(w, r, err, nil) {
		return
	}
	agent := local.Agent
	deploy := agent.Fit(agentpolicy.CapabilityDockerDeploy, "", action.OrderEnd(s.now()))
	s.writeAPI(w, http.StatusOK, localAgentResponse{
		Enrolled: agent.IsActive(), Online: local.Online, Reported: !agent.ReportedAt.IsZero(),
		Deploy: fitJSON{State: string(deploy.State), Reason: deploy.Reason},
	})
}

// recordLocalProgress écrit le parcours de setup sous le jeton de l'agent de
// la machine Kagu (R-B1-11), dans le corps de join : toutes ses lignes
// depuis la première. 404 tant qu'aucun jeton ne lui est offert.
func (s *Server) recordLocalProgress(w http.ResponseWriter, r *http.Request) {
	var request agentwire.JoinProgress
	if !s.readAPI(w, r, &request) {
		return
	}
	err := s.machines.RecordLocalProgress(r.Context(), request.Steps)
	if errors.Is(err, machine.ErrBadField) {
		s.apiRefuse(w, http.StatusBadRequest, codeBadJSON)
		return
	}
	if s.failed(w, r, err, machine.ErrTokenNotFound) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Le proxy de la machine Kagu et l'adresse de l'interface, quand setup reçoit
// un domaine (B1 §5, D5 §5) : setup juge lui-même les ports, le serveur
// déclare le modèle du proxy dans le socle avec la route fixe vers serve,
// le déploie par l'agent local, et relève le verdict de l'interface.

// localProxyRequest : l'adresse du forwardAuth du SSO devant l'interface,
// vide sans SSO.
type localProxyRequest struct {
	ForwardAuth string `json:"forward_auth"`
}

// localProxyResponse dit où en est le proxy de la machine Kagu : sa vie
// (directory.Life), et son dossier sous la racine des services, vide avant
// le premier déploiement.
type localProxyResponse struct {
	ServiceID string `json:"service_id"`
	Life      string `json:"life"`
	Folder    string `json:"folder"`
}

// installLocalProxy déclare le proxy de la machine Kagu s'il manque, puis
// l'envoie au déploiement s'il n'a jamais été déployé. Relancé, il ne refait
// rien. Les ports se rejugent sous le verrou de l'annuaire, comme pour
// « Installer le proxy » (R-D5-13).
func (s *Server) installLocalProxy(w http.ResponseWriter, r *http.Request) {
	var request localProxyRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	proxy, found, err := s.localProxy(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	if !found {
		proxy, err = s.declareLocalProxy(r.Context(), request.ForwardAuth)
		if s.failed(w, r, err, nil) {
			return
		}
	}
	if !proxy.HasFolder() {
		if _, err := s.deploy.Deploy(r.Context(), proxy.ID, nil, "", false); s.failed(w, r, err, nil) {
			return
		}
		if proxy, err = s.reader.GetDeclaredService(r.Context(), proxy.ID); s.failed(w, r, err, nil) {
			return
		}
	}
	s.writeAPI(w, http.StatusCreated, localProxyOf(proxy))
}

// readLocalProxy rend le proxy de la machine Kagu ; 404 s'il n'est pas
// déclaré.
func (s *Server) readLocalProxy(w http.ResponseWriter, r *http.Request) {
	proxy, found, err := s.localProxy(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	if !found {
		s.apiNotFound(w)
		return
	}
	s.writeAPI(w, http.StatusOK, localProxyOf(proxy))
}

func localProxyOf(proxy directory.Service) localProxyResponse {
	return localProxyResponse{ServiceID: proxy.ID, Life: string(proxy.Life), Folder: proxy.Folder}
}

// localProxy rend le proxy du socle de la machine Kagu, found faux s'il n'y
// en a pas.
func (s *Server) localProxy(ctx context.Context) (directory.Service, bool, error) {
	services, err := s.reader.ListDeclaredServices(ctx, directory.Filter{MachineID: machine.LocalID})
	if err != nil {
		return directory.Service{}, false, err
	}
	index := slices.IndexFunc(services, directory.Service.SeatsTheProxy)
	if index < 0 {
		return directory.Service{}, false, nil
	}
	return services[index], true, nil
}

// declareLocalProxy déclare le modèle du proxy dans le socle, créé s'il
// manque, avec la route fixe parmi ses fichiers (R-D5-12).
func (s *Server) declareLocalProxy(ctx context.Context, forwardAuth string) (directory.Service, error) {
	environmentID, err := s.baseEnvironment(ctx)
	if err != nil {
		return directory.Service{}, err
	}
	definition, err := manifest.ModelDefinition(proxymodel.Model(), machine.LocalID, "")
	if err != nil {
		return directory.Service{}, err
	}
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return directory.Service{}, err
	}
	place, err := directory.PlacementOfEnvironment(projects, environmentID)
	if err != nil {
		return directory.Service{}, err
	}
	route, err := s.fixedRoute(forwardAuth)
	if err != nil {
		return directory.Service{}, err
	}
	for index := range definition.Units {
		if definition.Units[index].Name == agentwire.ProxySeatUnit {
			definition.Units[index].Files = append(definition.Units[index].Files, directory.FileDefinition{Name: agentwire.FixedRouteFile, Content: route})
		}
	}
	// Le secret du SSO que la route cite est une variable secrète du proxy :
	// une référence ne cite qu'un nom déclaré (R-D4-5). Sa valeur est dans
	// l'.env du proxy, que setup écrit ; elle n'est pas exigée au déploiement.
	if forwardAuth != "" {
		definition.Variables = append(definition.Variables, directory.Variable{
			Name: agentwire.ForwardSecretKey, Birth: directory.BirthTyped, Aliases: []string{}, Source: directory.SourceOperator,
		})
	}
	admit := func(ctx context.Context) error {
		verdict, err := s.proxyVerdictOf(ctx, machine.LocalID)
		if err != nil {
			return err
		}
		return verdict.Refusal()
	}
	installed, err := s.directory.InstallService(ctx, directory.Installation{
		Definition: definition, Model: proxymodel.Ref(), Place: place, Admit: admit,
	})
	return installed.Service, err
}

// baseEnvironment rend l'environnement du socle, et crée le socle sur une
// installation neuve.
func (s *Server) baseEnvironment(ctx context.Context) (string, error) {
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	if id := directory.BaseEnvironmentID(projects); id != "" {
		return id, nil
	}
	created, err := s.directory.CreateProject(ctx, directory.ProjectDefinition{Name: directory.BaseProjectName})
	if err != nil {
		return "", err
	}
	return directory.BaseEnvironmentID([]directory.Project{created}), nil
}

// fixedRoute rend la route fixe vers serve (R-ADR-5) : l'hôte de
// public_url, le port où serve écoute, et le SSO quand setup en donne un.
// Le SSO laisse passer les chemins qui ne passent jamais par
// l'authentification de l'opérateur (openRoutePrefixes), et ce que la page
// de statut charge (statusPageFiles).
func (s *Server) fixedRoute(forwardAuth string) (string, error) {
	host := s.directory.InterfaceHost()
	if host == "" {
		return "", directory.ErrInterfaceHostMissing
	}
	_, portText, err := net.SplitHostPort(s.listen)
	if err != nil {
		return "", fmt.Errorf("read the port of listen: %w", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return "", fmt.Errorf("read the port of listen: %w", err)
	}
	var sso *agentwire.FixedRouteSSO
	if forwardAuth != "" {
		sso = &agentwire.FixedRouteSSO{ForwardAuth: forwardAuth, OpenPaths: slices.Concat(openRoutePrefixes, statusPageFiles)}
	}
	route, err := agentwire.RenderFixedRoute([]string{host}, port, sso)
	if errors.Is(err, agentwire.ErrRouteInvalid) {
		return "", ErrForwardAuthInvalid
	}
	return route, err
}

// ErrForwardAuthInvalid : l'adresse du SSO ne s'écrit pas dans une route.
var ErrForwardAuthInvalid = refusal.Invalid("setup.forward_auth_invalid", "the SSO address is not an http(s) address that a route can carry")

// judgeInterface relève l'adresse de l'interface sur la machine Kagu
// (directory.JudgeInterface) ; setup l'affiche sans la recalculer. Une
// lecture, qui n'écrit rien : GET, la ligne « Nom » seule avec
// ?name_only=true, les trois sinon.
func (s *Server) judgeInterface(w http.ResponseWriter, r *http.Request) {
	nameOnly := r.URL.Query().Get("name_only") == "true"
	verdict, err := s.directory.JudgeInterface(r.Context(), machine.LocalID, nameOnly)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, verdictToJSON(verdict))
}

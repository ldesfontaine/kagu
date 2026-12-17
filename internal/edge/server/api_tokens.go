package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// Ce que le serveur attend du composant des jetons d'API : le réglage de
// Paramètres, la révocation à la création du compte, et la vérification
// d'un Bearer.
type APITokenService interface {
	List(ctx context.Context) ([]apitoken.Token, error)
	Create(ctx context.Context, request apitoken.Request) (string, apitoken.Token, error)
	Revoke(ctx context.Context, id string) error
	RevokeAll(ctx context.Context) (int, error)
	Verify(ctx context.Context, bearer string) (apitoken.Token, error)
	SetReach(ctx context.Context, id string, reach apitoken.Reach) (apitoken.Token, error)
	RecordDenied(ctx context.Context, token apitoken.Token, verbID string)
	RecordOutOfScope(ctx context.Context, token apitoken.Token, verbID string, refused apitoken.OutOfScope)
	RecordProtected(ctx context.Context, token apitoken.Token, verbID, objectID string)
	NoteRead(token apitoken.Token, route, object string)
}

const (
	codeAPITokenInvalid        = "api_token.invalid"           // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenRouteForbidden = "api_token.route_forbidden"   // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenVerbForbidden  = "api_token.verb_forbidden"    // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenReadForbidden  = "api_token.read_forbidden"    // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenOutOfScope     = "api_token.out_of_scope"      // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenProtected      = "api_token.protected_service" // #nosec G101 -- une clé de catalogue, pas un secret.
	codeAPITokenOnly           = "api_token.token_only"        // #nosec G101 -- une clé de catalogue, pas un secret.
	// L'en-tête où mcp-maison dit pour qui il appelle (le sub OIDC). Posé
	// par lui, indicatif : il n'ouvre aucun droit.
	onBehalfOfHeader = "X-MCP-Maison-User"
	// L'identifiant que le point MCP du serveur donne à l'appel d'un jeton ;
	// l'audit d'un geste le recopie (R-A4-18).
	mcpRequestIDHeader   = "X-MCP-Request-Id"
	maxMCPRequestIDRunes = 64
	// La borne de l'émetteur (MAX_HEADER_VALUE chez mcp-maison).
	maxOnBehalfOfRunes = 200
	// La borne d'un identifiant de machine journalisé quand il vient du
	// chemin de la requête : un identifiant de Kagu est plus court.
	maxAuditedMachineRunes = 64
	// La borne de l'objet d'une lecture comptée : un identifiant de conteneur
	// (machine, deux-points, 64 caractères) fait 101 caractères.
	maxAuditedObjectRunes = 128
	// Le port d'écoute de mcp-maison, que Kagu suggère de lire.
	mcpDefaultPort = "3000"
	// Le port de Kagu quand l'adresse d'écoute n'en dit pas (config.go).
	defaultListenPort = "8080"

	// Le débit des gestes d'un jeton, par jeton, distinct des échecs
	// d'authentification (authLimit, par adresse). Un agent enchaîne quelques
	// gestes puis attend le résultat : dix d'un coup, puis un toutes les
	// deux secondes. Plus vite, c'est une boucle, pas une tâche. Le 429
	// porte Retry-After.
	apiVerbRate  = 0.5
	apiVerbBurst = 10
	// Le débit des lectures d'un jeton, par jeton, distinct de celui des
	// verbes : un agent qui lit en boucle ne prend pas le serveur. Valeurs par
	// défaut, réglables dans config.toml (api_read_per_second, api_read_burst).
	DefaultAPIReadPerSecond = 10
	DefaultAPIReadBurst     = 20
	// Les attentes ?wait= qu'un jeton tient à la fois (R-D8-11) : une de plus
	// reçoit l'état du moment, sans attendre. Réglable (run_waits_per_token).
	DefaultRunWaitsPerToken = 4
	// Les refus de verbe qu'on journalise, par jeton : cinq d'un coup, puis
	// un par minute. Le premier refus est le signal ; mille identiques
	// noieraient l'audit. Les refus au-delà sont quand même renvoyés, seule
	// leur trace est limitée.
	apiVerbDenyRate  = 1.0 / 60
	apiVerbDenyBurst = 5
	// Un seau silencieux plus longtemps que le temps de remplir l'un ou
	// l'autre est oublié.
	apiVerbIdle = 30 * time.Minute
)

// --- Admission d'un Bearer ---

// bearerOf lit le jeton d'un en-tête Authorization: Bearer, schéma insensible
// à la casse. Le booléen dit si le schéma est Bearer, jeton vide compris.
func bearerOf(r *http.Request) (string, bool) {
	scheme, token, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(token), true
}

type apiTokenKey struct{}

// apiTokenFrom rend le jeton qui a admis la requête : les handlers qui
// rendent des secrets s'y masquent.
func apiTokenFrom(ctx context.Context) (apitoken.Token, bool) {
	token, ok := ctx.Value(apiTokenKey{}).(apitoken.Token)
	return token, ok
}

// admitAPIToken juge un Bearer : une route que le jeton n'ouvre pas, 403 ; un
// jeton inconnu, révoqué ou échu, 401 sous le limiteur des échecs de connexion.
// Admis, la requête porte le jeton et l'acteur api:<id> ; aucune route
// admise n'accorde d'autorité ni ne tient un flux, d'où pas d'état
// d'authentification dans le contexte.
func (s *Server) admitAPIToken(w http.ResponseWriter, r *http.Request, bearer string, access tokenAccess, next http.HandlerFunc) {
	if !access.isRead() && !access.isVerb() {
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenRouteForbidden)
		return
	}
	token, err := s.apiTokens.Verify(r.Context(), bearer)
	if errors.Is(err, apitoken.ErrInvalid) {
		source := s.clientAddress(r)
		if !s.authLimit.Allow(source) {
			s.logger.Warn("api token rate limited", "source", source)
			httpx.WriteTooMany(w)
			return
		}
		// Jamais le jeton présenté : un presque juste resterait lisible.
		s.logger.Warn("api token refused", "source", source, "path", r.URL.Path)
		w.Header().Set("WWW-Authenticate", "Bearer")
		s.writeAPIError(w, http.StatusUnauthorized, codeAPITokenInvalid)
		return
	}
	if err != nil {
		s.apiInternalError(w, r, err)
		return
	}
	if access.isRead() && !s.admitReading(w, r, token, access.reading) {
		return
	}
	if access.isVerb() {
		admitted, ok := s.admitVerb(w, r, token, access.verb)
		if !ok {
			return
		}
		r = admitted
	}
	ctx := context.WithValue(r.Context(), apiTokenKey{}, token)
	ctx = tokenAuditContext(ctx, r, token)
	next(w, r.WithContext(ctx))
}

// admitReading juge la lecture d'un jeton : une lecture qui a sa case
// (R-A4-2) exige qu'il l'ait cochée, sinon 403 read_forbidden, journalisé
// comme un verbe refusé (même limite de trace). « La lecture » ne la donne pas.
// Puis le débit de lecture du jeton : 429 avec Retry-After.
func (s *Server) admitReading(w http.ResponseWriter, r *http.Request, token apitoken.Token, reading verb.Reading) bool {
	if reading.Box && !token.CanRead(reading.ID) {
		ctx := tokenAuditContext(r.Context(), r, token)
		if s.verbDenyLimit.Allow(token.ID) {
			s.apiTokens.RecordDenied(ctx, token, reading.ID)
		}
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenReadForbidden)
		return false
	}
	// Le débit se compte après le droit, comme celui des verbes : un refus ne
	// coûte rien à l'agent.
	if !s.readLimit.Allow(token.ID) {
		s.logger.Warn("api token rate limited", "token_id", token.ID, "read", reading.ID)
		httpx.WriteTooMany(w)
		return false
	}
	return true
}

// admitVerb juge l'action d'un verbe pour ce jeton, déjà vérifié : ce que
// admitVerbRights tient, puis le débit (429 pour un jeton qui va trop vite).
// Le débit se compte après le droit : un refus ne coûte rien à l'agent, il se
// voit à l'audit. La requête admise porte le corps lu (readVerbBody).
func (s *Server) admitVerb(w http.ResponseWriter, r *http.Request, token apitoken.Token, offered verb.Verb) (*http.Request, bool) {
	admitted, ok := s.admitVerbRights(w, r, token, offered)
	if !ok {
		return r, false
	}
	if !s.verbLimit.Allow(token.ID) {
		s.logger.Warn("api token rate limited", "token_id", token.ID, "verb", offered.ID)
		httpx.WriteTooMany(w)
		return r, false
	}
	return admitted, true
}

// admitVerbRights juge le droit d'un jeton à un verbe, sans débit : une portée
// read n'écrit jamais (route_forbidden) ; un verbe que le jeton ne porte pas
// est refusé et journalisé (verb_forbidden) ; son corps est lu une fois,
// exact (readVerbBody, 400 sinon) ; ce qui tient la porte est hors de tout
// jeton (protected_service, admitDoor) ; la machine visée tient dans sa
// portée (admitReach). Confirmer une demande le rejoue tel quel. La requête
// rendue porte le corps lu : c'est elle que le handler reçoit.
func (s *Server) admitVerbRights(w http.ResponseWriter, r *http.Request, token apitoken.Token, offered verb.Verb) (*http.Request, bool) {
	if token.Scope != apitoken.ScopeWrite {
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenRouteForbidden)
		return r, false
	}
	if !token.CanDo(offered.ID) {
		// Le contexte de l'audit n'a pas encore son acteur : on le pose ici.
		ctx := tokenAuditContext(r.Context(), r, token)
		if s.verbDenyLimit.Allow(token.ID) {
			s.apiTokens.RecordDenied(ctx, token, offered.ID)
		}
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenVerbForbidden)
		return r, false
	}
	r, read := s.readVerbBody(w, r, offered)
	return r, read && s.admitDoor(w, r, token, offered) && s.admitReach(w, r, token, offered)
}

// admitReach juge la portée du jeton : 403 out_of_scope, journalisé comme un
// refus de verbe (même limite de trace). Un jeton sans limite ne coûte aucune
// lecture. Un verbe de service, d'environnement ou de projet se juge sur les
// environnements, puis sur les services (outOfEnvironments) ; un verbe de
// machine, de sonde ou de tâche, sur les machines et l'invité visé
// (outOfMachines) ; un dépôt restic, sur la source et la cible. Ce qu'on ne
// sait pas rattacher (objet inconnu, tâche sans machine) est hors portée : le
// doute ferme, et un 404 ne dirait pas à un jeton limité que l'objet existe
// ailleurs. Une suite, un plan et un verbe sans objet ne sont dans aucune
// portée limitée (beyondReach).
func (s *Server) admitReach(w http.ResponseWriter, r *http.Request, token apitoken.Token, offered verb.Verb) bool {
	reach := token.Reach
	if !reach.IsLimited() {
		return true
	}
	judge := s.outOfMachines
	switch {
	case beyondReach(reach, offered):
		s.refuseOutOfScope(w, r, token, offered.ID, apitoken.OutOfScope{})
		return false
	case judgedByEnvironment(reach, offered):
		judge = s.outOfEnvironments
	}
	refused, isOut, err := judge(r, reach, offered)
	if err != nil {
		s.apiInternalError(w, r, err)
		return false
	}
	if isOut {
		s.refuseOutOfScope(w, r, token, offered.ID, refused)
		return false
	}
	return true
}

// targetsOfNoReach sont les cibles qu'aucune portée limitée ne contient. Un
// verbe sans objet (none) crée un objet qu'aucune liste ne nomme, et reste
// refusé à tout jeton limité (R-A4-2, ARB-12) ; un plan a une machine source
// (machine.LocalID pour la base) mais aucun verbe ne le vise encore : refusé
// jusqu'au verbe qui le juge (#926) ; les cibles d'une suite sont figées dans
// la suite.
var targetsOfNoReach = []verb.Target{verb.TargetSuite, verb.TargetPlan, verb.TargetNone}

// targetsOfEnvironments sont les cibles qu'on juge sur les environnements.
// Pour un jeton sans limite d'environnement, elles ne sont dans aucune portée :
// ni un environnement ni un projet ne sont portés par une machine.
var targetsOfEnvironments = []verb.Target{verb.TargetEnvironment, verb.TargetProject}

// beyondReach dit si le verbe vise, ou range son objet dans, ce que la portée
// ne sait pas juger (Into : le départ et l'arrivée se jugent tous deux).
func beyondReach(reach apitoken.Reach, offered verb.Verb) bool {
	beyond := func(target verb.Target) bool {
		return slices.Contains(targetsOfNoReach, target) ||
			(!reach.IsLimitedByEnvironment() && slices.Contains(targetsOfEnvironments, target))
	}
	return beyond(offered.Target) || beyond(offered.Into)
}

// judgedByEnvironment dit si le verbe se juge sur les environnements : la
// portée en limite, et le verbe vise un service, un environnement ou un
// projet, ou range un service dans un environnement. Un jeton limité aux
// seules machines garde le jugement d'un service par sa machine.
func judgedByEnvironment(reach apitoken.Reach, offered verb.Verb) bool {
	return reach.IsLimitedByEnvironment() &&
		(offered.Target == verb.TargetService || slices.Contains(targetsOfEnvironments, offered.Target) || offered.Into != "")
}

// outOfMachines juge chaque machine qui recevra un ordre, et l'invité que le
// verbe vise.
func (s *Server) outOfMachines(r *http.Request, reach apitoken.Reach, offered verb.Verb) (apitoken.OutOfScope, bool, error) {
	machineIDs, err := s.machinesTargeted(r, offered)
	if err != nil {
		return apitoken.OutOfScope{}, false, err
	}
	vmid := 0
	if offered.TargetsGuest() {
		// Un numéro illisible reste zéro : aucune liste ne le contient.
		vmid, _ = strconv.Atoi(r.PathValue("vmid"))
	}
	refusedIndex := slices.IndexFunc(machineIDs, func(machineID string) bool { return !reach.AllowsMachine(machineID) })
	if refusedIndex < 0 && (!offered.TargetsGuest() || reach.AllowsGuest(vmid)) {
		return apitoken.OutOfScope{}, false, nil
	}
	// Seul l'invité est refusé : la machine nommée à l'audit est la première.
	return apitoken.OutOfScope{MachineID: machineIDs[max(refusedIndex, 0)], VMID: vmid}, true, nil
}

// outOfEnvironments juge l'objet visé sur les environnements de la portée,
// puis sur ses services, jamais à la place des environnements. Un service
// vaut par son environnement (rangé nulle part : hors portée) et par sa place
// dans la liste des services. Un environnement et un projet valent par les
// environnements seuls : un jeton resserré à des services n'agit sur aucun
// environnement entier, ni n'en crée. Un projet n'est dans la portée que si
// tous ses environnements y sont. Le service qu'on range (Into) doit arriver
// dans un environnement de la portée.
func (s *Server) outOfEnvironments(r *http.Request, reach apitoken.Reach, offered verb.Verb) (apitoken.OutOfScope, bool, error) {
	id := objectOf(r, offered)
	refused := apitoken.OutOfScope{ObjectID: id}
	switch offered.Target {
	case verb.TargetService:
		found, err := s.serviceTargeted(r.Context(), offered, id)
		if errors.Is(err, directory.ErrNotFound) {
			return refused, true, nil
		}
		if err != nil {
			return apitoken.OutOfScope{}, false, err
		}
		refused.ObjectID = found.ID
		if !serviceInReach(reach, found) {
			return refused, true, nil
		}
	case verb.TargetEnvironment:
		if reach.OnlyServices || !reach.AllowsEnvironment(id) {
			return refused, true, nil
		}
	case verb.TargetProject:
		projects, err := s.reader.ListProjects(r.Context())
		if err != nil {
			return apitoken.OutOfScope{}, false, err
		}
		index := slices.IndexFunc(projects, func(project directory.Project) bool { return project.ID == id })
		if reach.OnlyServices || index < 0 || !projectInReach(reach, projects[index]) {
			return refused, true, nil
		}
	}
	if offered.Into != "" && !s.arrivesInReach(r, reach) {
		return refused, true, nil
	}
	return apitoken.OutOfScope{}, false, nil
}

// serviceInReach est le seul juge d'un service contre la portée par
// environnement : son environnement, puis sa place dans la liste des services.
// admitReach l'appelle ; toute lecture qui suit l'objet d'un service (un run)
// l'appelle aussi, jamais un second juge.
func serviceInReach(reach apitoken.Reach, service directory.Service) bool {
	return reach.AllowsEnvironment(service.EnvironmentID) && reach.AllowsService(service.ID)
}

// projectInReach dit si tous les environnements du projet sont dans la
// portée : on n'agit pas sur un projet dont on ne tient qu'une partie.
func projectInReach(reach apitoken.Reach, project directory.Project) bool {
	return !slices.ContainsFunc(project.Environments, func(environment directory.Environment) bool {
		return !reach.AllowsEnvironment(environment.ID)
	})
}

// arrivesInReach dit si le corps range le service dans un environnement de la
// portée, lu comme service.move le lit. Un projet nommé plutôt qu'un
// environnement n'est dans aucune liste : refusé.
func (s *Server) arrivesInReach(r *http.Request, reach apitoken.Reach) bool {
	var destination moveRequest
	if !verbBodyOf(r).decode(&destination) {
		return false
	}
	return destination.EnvironmentID != nil && reach.AllowsEnvironment(*destination.EnvironmentID)
}

// refuseOutOfScope répond 403 out_of_scope et le journalise, sous la limite
// de trace des refus de verbe.
func (s *Server) refuseOutOfScope(w http.ResponseWriter, r *http.Request, token apitoken.Token, verbID string, refused apitoken.OutOfScope) {
	if s.verbDenyLimit.Allow(token.ID) {
		ctx := tokenAuditContext(r.Context(), r, token)
		refused.MachineID = printable(refused.MachineID, maxAuditedMachineRunes)
		refused.ObjectID = printable(refused.ObjectID, maxAuditedMachineRunes)
		s.apiTokens.RecordOutOfScope(ctx, token, verbID, refused)
	}
	s.apiRefuse(w, http.StatusForbidden, codeAPITokenOutOfScope)
}

// machinesTargeted rend les machines qui recevront un ordre du verbe : celle
// du chemin, celle d'une sonde, d'une tâche ou d'un service (pour un lien, le
// service qui dépend), ou, pour un dépôt
// restic, la source puis la cible. Une machine vide veut dire objet inconnu,
// ou tâche sans machine. Une sauvegarde inconnue ou d'une autre source ne
// désigne aucune cible : la route répondra 404, rien ne part.
func (s *Server) machinesTargeted(r *http.Request, offered verb.Verb) ([]string, error) {
	id := objectOf(r, offered)
	switch offered.Target {
	case verb.TargetProbe:
		found, err := s.reader.GetProbe(r.Context(), id)
		if errors.Is(err, probe.ErrNotFound) {
			return []string{""}, nil
		}
		return []string{found.MachineID}, err
	case verb.TargetJob:
		found, err := s.reader.GetHeartbeat(r.Context(), id)
		if errors.Is(err, heartbeat.ErrNotFound) {
			return []string{""}, nil
		}
		return []string{found.MachineID}, err
	case verb.TargetService:
		found, err := s.serviceTargeted(r.Context(), offered, id)
		if errors.Is(err, directory.ErrNotFound) {
			return []string{""}, nil
		}
		return []string{found.MachineID}, err
	case verb.TargetResticLink:
		found, err := s.restic.OwnedBackup(r.Context(), id, r.PathValue("backup"))
		if errors.Is(err, restic.ErrBackupNotFound) {
			return []string{id}, nil
		}
		return []string{id, found.TargetMachineID}, err
	default:
		return []string{id}, nil
	}
}

// serviceTargeted rend le service que le verbe vise : celui de l'identifiant,
// ou, quand l'identifiant nomme un lien (link.remove), le service qui en
// dépend, celui de son extrémité from. Jamais l'autre bout : un jeton défait
// le lien d'un service de sa portée vers un service partagé hors d'elle.
func (s *Server) serviceTargeted(ctx context.Context, offered verb.Verb, id string) (directory.Service, error) {
	if offered.ThroughLink {
		return s.directory.DependentOf(ctx, id)
	}
	return s.reader.GetDeclaredService(ctx, id)
}

// objectOf est l'objet visé par la requête d'un jeton, le seul que la porte,
// la portée et la demande jugent : le segment {id}, ou le champ TargetField
// du corps lu par readVerbBody, dont les clés sont exactement celles du
// verbe. "" pour un champ absent ou qui n'est pas une chaîne : la porte et la
// portée ferment sur ce vide.
func objectOf(r *http.Request, offered verb.Verb) string {
	if offered.TargetField == "" {
		return r.PathValue("id")
	}
	var id string
	if json.Unmarshal(verbBodyOf(r).fields[offered.TargetField], &id) != nil {
		return ""
	}
	return id
}

// onBehalfOf est la valeur de X-MCP-Maison-User. Lue seulement sur une
// requête admise par jeton ; sur une session ou en forward, ignorée.
func onBehalfOf(r *http.Request) string {
	return singleHeader(r, onBehalfOfHeader, maxOnBehalfOfRunes)
}

// mcpRequestID est la valeur de X-MCP-Request-Id, lue comme onBehalfOf.
func mcpRequestID(r *http.Request) string {
	return singleHeader(r, mcpRequestIDHeader, maxMCPRequestIDRunes)
}

// singleHeader lit un en-tête que le point MCP pose : exactement une valeur,
// sans caractère de contrôle, bornée.
func singleHeader(r *http.Request, name string, limit int) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return printable(values[0], limit)
}

// tokenAuditContext pose ce que l'audit écrit d'un geste fait par un jeton :
// l'acteur, et l'identifiant de requête du point MCP quand il y en a un.
func tokenAuditContext(ctx context.Context, r *http.Request, token apitoken.Token) context.Context {
	ctx = audit.WithActor(ctx, audit.API(token.ID, token.Name, onBehalfOf(r)))
	return audit.WithMCPRequest(ctx, mcpRequestID(r))
}

// --- Réponse d'un verbe ---

// verbReplyJSON est ce que mcp-maison lit après une action : le contrat est
// dans 22-fonctionnement.md. RunID est l'ordre envoyé à un agent quand le
// verbe en écrit un (agent.ping), nul quand le geste est fait sur place
// (pause, reprise) ; State « done » dans ce cas. ObjectID est l'objet que le
// geste a créé sur place (link.declare : le lien), celui que son inverse
// vise ; nul sinon. ReverseWith est le verbe qui défait celui-ci.
type verbReplyJSON struct {
	Verb        string  `json:"verb"`
	RunID       *string `json:"run_id"`
	State       string  `json:"state"`
	ObjectID    *string `json:"object_id"`
	ReverseWith string  `json:"reverse_with"`
}

// shapeVerbReply fait répondre à un jeton le contrat des verbes, et laisse
// l'opérateur à la réponse de sa route. La route est la même : le handler
// de l'opérateur s'exécute tel quel, sa réponse est lue puis reformulée,
// jamais refaite. Un échec (404, 409, 422…) passe inchangé.
func (s *Server) shapeVerbReply(verbID string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, byToken := apiTokenFrom(r.Context()); !byToken {
			next(w, r)
			return
		}
		captured := &capturedReply{header: http.Header{}}
		next(captured, r)
		if captured.status != 0 && (captured.status < 200 || captured.status > 299) {
			captured.replayTo(w)
			return
		}
		offered, _ := verb.Default.Lookup(verbID)
		reply := verbReplyJSON{Verb: verbID, State: "done", ReverseWith: offered.Reverse}
		// L'identifiant rendu par la route est un run quand le geste envoie un
		// ordre, l'objet créé sinon.
		var written struct {
			ID    string `json:"id"`
			State string `json:"state"`
		}
		if json.Unmarshal(captured.body.Bytes(), &written) == nil && written.ID != "" {
			if offered.Order != "" {
				reply.RunID, reply.State = &written.ID, written.State
			} else {
				reply.ObjectID = &written.ID
			}
		}
		s.writeAPI(w, http.StatusOK, reply)
	}
}

// capturedReply garde la réponse d'un handler au lieu de l'envoyer.
type capturedReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capturedReply) Header() http.Header { return c.header }

func (c *capturedReply) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *capturedReply) Write(body []byte) (int, error) {
	c.WriteHeader(http.StatusOK)
	return c.body.Write(body)
}

func (c *capturedReply) replayTo(w http.ResponseWriter) {
	maps.Copy(w.Header(), c.header)
	w.WriteHeader(c.status)
	_, _ = w.Write(c.body.Bytes())
}

// --- Les verbes du jeton appelant ---

// tokenVerbJSON est un verbe tel que le client d'un jeton le lit : la
// requête à faire (méthode, chemin, paramètres de chemin, champs du corps),
// son inverse et ses textes. mcp-maison n'a ainsi aucune table de verbes
// écrite en dur.
type tokenVerbJSON struct {
	ID      string   `json:"id"`
	Method  string   `json:"method"`
	Path    string   `json:"path"`
	Params  []string `json:"params"`
	Body    []string `json:"body"`
	Reverse string   `json:"reverse"`
	// Level : 1, le verbe s'exécute ; 2, il dépose une demande que
	// l'opérateur confirme dans l'interface (réponse 202). Confirm le redit,
	// déduit du niveau.
	Level   int  `json:"level"`
	Confirm bool `json:"confirm"`
	// Bounded : le niveau 1 ne vaut que pour ce qui se défait ; le reste
	// dépose une demande (202), selon la requête (service.declare, R-A4-13).
	Bounded bool   `json:"bounded"`
	Label   string `json:"label"`
	Summary string `json:"summary"`
	// Also : les autres routes du même verbe (service.declare modifie par
	// PUT sur {id}) ; [] sinon.
	Also []tokenRouteJSON `json:"also"`
}

// tokenRouteJSON est une autre route d'un verbe : sa méthode, son chemin et
// ses segments.
type tokenRouteJSON struct {
	Method string   `json:"method"`
	Path   string   `json:"path"`
	Params []string `json:"params"`
}

type tokenVerbsResponse struct {
	Scope string          `json:"scope"`
	Verbs []tokenVerbJSON `json:"verbs"`
	// Où ces verbes portent : mcp-maison n'offre pas à l'agent ce qui sera
	// refusé.
	Reach tokenReachJSON `json:"reach"`
}

// tokenReachJSON dit la portée d'un jeton : null pour « toutes », une liste
// sinon, vide pour « aucune ».
type tokenReachJSON struct {
	Machines     []string `json:"machines"`
	Guests       []int    `json:"guests"`
	Environments []string `json:"environments"`
	Services     []string `json:"services"`
}

func tokenReachToJSON(reach apitoken.Reach) tokenReachJSON {
	var converted tokenReachJSON
	if reach.OnlyMachines {
		converted.Machines = orEmpty(reach.Machines)
	}
	if reach.OnlyGuests {
		converted.Guests = orEmpty(reach.Guests)
	}
	if reach.OnlyEnvironment {
		converted.Environments = orEmpty(reach.Environments)
	}
	if reach.OnlyServices {
		converted.Services = orEmpty(reach.Services)
	}
	return converted
}

// reachRequest est la portée demandée, à la création comme au
// remplacement : une clé absente ou null vaut « toutes », une liste, même
// vide, limite.
type reachRequest struct {
	Machines     *[]string `json:"machines,omitempty"`
	Guests       *[]int    `json:"guests,omitempty"`
	Environments *[]string `json:"environments,omitempty"`
	Services     *[]string `json:"services,omitempty"`
}

func (request reachRequest) reach() apitoken.Reach {
	var reach apitoken.Reach
	if request.Machines != nil {
		reach.OnlyMachines, reach.Machines = true, *request.Machines
	}
	if request.Guests != nil {
		reach.OnlyGuests, reach.Guests = true, *request.Guests
	}
	if request.Environments != nil {
		reach.OnlyEnvironment, reach.Environments = true, *request.Environments
	}
	if request.Services != nil {
		reach.OnlyServices, reach.Services = true, *request.Services
	}
	return reach
}

// listTokenVerbs rend les seuls verbes du jeton appelant, dans la langue du
// serveur. La route est ouverte à tout jeton valide, en lecture ; pour
// l'opérateur elle répond 403 : elle parle du jeton, qu'il n'a pas. Elle est
// enregistrée pour tous plutôt que cachée, un refus clair vaut mieux qu'un
// 404 qui laisse croire à une panne.
func (s *Server) listTokenVerbs(w http.ResponseWriter, r *http.Request) {
	token, byToken := apiTokenFrom(r.Context())
	if !byToken {
		s.apiRefuse(w, http.StatusForbidden, codeAPITokenOnly)
		return
	}
	code, err := s.language(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	catalog := s.catalogs.For(code)
	verbs := []tokenVerbJSON{}
	for _, offered := range verb.Default.OpenToTokens() {
		if !token.CanDo(offered.ID) {
			continue
		}
		method, path, _ := strings.Cut(offered.Route, " ")
		also := []tokenRouteJSON{}
		for _, form := range offered.Also {
			formMethod, formPath, _ := strings.Cut(form.Route, " ")
			also = append(also, tokenRouteJSON{Method: formMethod, Path: formPath, Params: orEmpty(form.Params)})
		}
		verbs = append(verbs, tokenVerbJSON{
			ID: offered.ID, Method: method, Path: path, Params: orEmpty(offered.Params), Body: orEmpty(offered.Body),
			Reverse: offered.Reverse, Level: offered.Level, Confirm: offered.AsksConfirmation(), Bounded: offered.Bounded,
			Label: catalog.Get(offered.Label), Summary: catalog.Get(offered.Summary), Also: also,
		})
	}
	s.writeAPI(w, http.StatusOK, tokenVerbsResponse{Scope: string(token.Scope), Verbs: verbs, Reach: tokenReachToJSON(token.Reach)})
}

// --- Masquage ---

// redactedProbe est la seule règle « un jeton masque la cible » : la liste
// et la fiche d'une sonde passent par elle.
func redactedProbe(converted probeJSON) probeJSON {
	converted.Target = probe.RedactTarget(converted.Target)
	return converted
}

// originOf réduit une URL à son schéma et son hôte : le chemin d'un
// webhook Discord est son jeton.
func originOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

// --- Le réglage, sous Paramètres ---

type apiTokenJSON struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Client     string     `json:"client"`
	Masked     string     `json:"masked"`
	Scope      string     `json:"scope"`
	Usage      string     `json:"usage"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	// NarrowedAt : l'instant où la mise à jour a resserré ce jeton (échéance
	// ramenée à 90 jours, machines posées) ; nul pour un jeton neuf.
	NarrowedAt *time.Time `json:"narrowed_at"`
	// Les verbes que le jeton déclenche : [] pour une lecture, ou une
	// écriture que l'opérateur n'a rien cochée.
	Verbs []string `json:"verbs"`
	// Où ils portent : null pour toutes les machines, les invités, les
	// environnements, les services, une liste sinon.
	Machines     []string `json:"machines"`
	Guests       []int    `json:"guests"`
	Environments []string `json:"environments"`
	Services     []string `json:"services"`
	// Quand les demandes du jeton ont été suspendues (R-G2-9) ; null sinon.
	RequestsSuspendedAt *time.Time `json:"requests_suspended_at"`
}

// Une machine que la liste à cocher offre.
type reachMachineJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Un environnement que la liste à cocher offre, avec son projet. Le socle n'y
// est jamais (R-A4-14).
type reachEnvironmentJSON struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	Name    string `json:"name"`
}

// Un service que la liste à cocher offre, avec l'environnement où il est
// rangé : un service rangé nulle part, ou dans le socle, n'y est pas.
type reachServiceJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environment_id"`
}

// Un verbe offert à la création, avec ses clés de catalogue, son inverse, son
// niveau, et s'il demande une confirmation (niveau 2, alors il n'a pas
// d'inverse).
type verbOfferJSON struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Summary string `json:"summary"`
	Reverse string `json:"reverse"`
	Level   int    `json:"level"`
	Confirm bool   `json:"confirm"`
}

// Une case de lecture offerte à la création (R-A4-2) : « lire les journaux ».
// Elle se coche sur toute portée.
type readOfferJSON struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Summary string `json:"summary"`
}

// Les durées offertes, en jours : aucune n'est sans échéance.
type apiTokenLifetimesJSON struct {
	Days        []int `json:"days"`
	DefaultDays int   `json:"default_days"`
}

// env est ce que mcp-maison lit dans son .env, tiré de l'adresse d'écoute :
// il joint Kagu en direct, jamais par Traefik ni par le SSO.
type apiTokenEnvJSON struct {
	MCPHost    string
	ProductURL string
}

// MarshalJSON écrit l'adresse sous brand.ID + "_url" : une balise de champ ne
// lit pas brand.
func (env apiTokenEnvJSON) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string{"mcp_host": env.MCPHost, brand.ID + "_url": env.ProductURL})
}

// Ce que « Brancher un agent IA » préremplit (R-G2-10) : l'usage, la portée
// d'écriture, les verbes et les cases cochés d'avance, la durée. Aucune liste
// d'environnements ni de machines : la portée est « tous », y compris ceux
// créés plus tard, et le socle reste fermé par la porte.
type apiTokenConnectJSON struct {
	Usage string   `json:"usage"`
	Scope string   `json:"scope"`
	Verbs []string `json:"verbs"`
	Days  int      `json:"days"`
}

type apiTokensResponse struct {
	Tokens    []apiTokenJSON        `json:"tokens"`
	Limit     int                   `json:"limit"`
	Lifetimes apiTokenLifetimesJSON `json:"lifetimes"`
	Verbs     []verbOfferJSON       `json:"verbs"`
	Reads     []readOfferJSON       `json:"reads"`
	// Les machines connues, par nom, pour limiter un jeton.
	Machines     []reachMachineJSON     `json:"machines"`
	Environments []reachEnvironmentJSON `json:"environments"`
	Services     []reachServiceJSON     `json:"services"`
	Env          apiTokenEnvJSON        `json:"env"`
	// Connect : les valeurs de « Brancher un agent IA ».
	Connect apiTokenConnectJSON `json:"connect"`
}

// Le jeton en clair, une seule fois, avec sa ligne.
type apiTokenCreated struct {
	Token string       `json:"token"`
	Item  apiTokenJSON `json:"item"`
}

// Une portée absente vaut read ; une durée absente, 90 jours ; 7, 30 ou 90.
type apiTokenRequest struct {
	Name          string `json:"name"`
	Client        string `json:"client"`
	Scope         string `json:"scope,omitempty"`
	Usage         string `json:"usage,omitempty"`
	ExpiresInDays *int   `json:"expires_in_days,omitempty"`
	// Les verbes cochés, pour la portée write seule, et les cases de lecture,
	// pour toute portée.
	Verbs []string `json:"verbs,omitempty"`
	// Où ils portent, pour la portée write seule.
	reachRequest
}

func apiTokenToJSON(token apitoken.Token) apiTokenJSON {
	reach := tokenReachToJSON(token.Reach)
	return apiTokenJSON{
		ID: token.ID, Name: token.Name, Client: token.Client, Masked: token.Masked(), Scope: string(token.Scope), Usage: string(token.Usage),
		CreatedAt: token.CreatedAt.UTC(), ExpiresAt: token.ExpiresAt.UTC(), LastUsedAt: httpx.TimeOrNil(token.LastUsedAt),
		NarrowedAt: httpx.TimeOrNil(token.NarrowedAt),
		Verbs:      orEmpty(token.Verbs), Machines: reach.Machines, Guests: reach.Guests,
		Environments: reach.Environments, Services: reach.Services,
		RequestsSuspendedAt: httpx.TimeOrNil(token.RequestsSuspendedAt),
	}
}

func verbOfferToJSON(offered verb.Verb) verbOfferJSON {
	return verbOfferJSON{
		ID: offered.ID, Label: offered.Label, Summary: offered.Summary, Reverse: offered.Reverse,
		Level: offered.Level, Confirm: offered.AsksConfirmation(),
	}
}

func readOfferToJSON(reading verb.Reading) readOfferJSON {
	return readOfferJSON{ID: reading.ID, Label: reading.Label, Summary: reading.Summary}
}

func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.apiTokens.List(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	names, err := s.reader.MachineNames(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	environments, services, err := s.reachChoices(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	host, productURL := mcpEnvOf(s.listen)
	s.writeAPI(w, http.StatusOK, apiTokensResponse{
		Machines:     machineChoices(names),
		Environments: environments,
		Services:     services,
		Tokens:       httpx.ConvertAll(tokens, apiTokenToJSON),
		Limit:        apitoken.MaxTokens,
		Lifetimes:    apiTokenLifetimesJSON{Days: apitoken.Lifetimes(), DefaultDays: apitoken.DefaultDays},
		Verbs:        httpx.ConvertAll(verb.Default.OpenToTokens(), verbOfferToJSON),
		Reads:        httpx.ConvertAll(verb.Default.Boxes(), readOfferToJSON),
		Env:          apiTokenEnvJSON{MCPHost: host, ProductURL: productURL},
		Connect: apiTokenConnectJSON{
			Usage: string(apitoken.UsageAgent), Scope: string(apitoken.ScopeWrite),
			Verbs: verb.Default.AgentConnectionVerbs(), Days: apitoken.DefaultDays,
		},
	})
}

// createAPIToken tire un jeton et le montre une seule fois.
func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	var request apiTokenRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	cleartext, token, err := s.apiTokens.Create(r.Context(), apitoken.Request{
		Name: request.Name, Client: request.Client, Scope: apitoken.Scope(request.Scope), Usage: apitoken.Usage(request.Usage), Days: request.ExpiresInDays, Verbs: request.Verbs,
		Reach: request.reach(),
	})
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusCreated, apiTokenCreated{Token: cleartext, Item: apiTokenToJSON(token)})
}

// setAPITokenReach remplace la portée d'un jeton existant : tout ce qui n'est
// pas dans la requête redevient « toutes ». Route d'opérateur : elle n'est ni
// une lecture ni un verbe, un jeton la reçoit en 403 (route_forbidden), le
// sien comme celui d'un autre.
func (s *Server) setAPITokenReach(w http.ResponseWriter, r *http.Request) {
	var request reachRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	token, err := s.apiTokens.SetReach(r.Context(), r.PathValue("id"), request.reach())
	if s.failed(w, r, err, apitoken.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, apiTokenToJSON(token))
}

// reachChoices rend les environnements et les services que la liste à cocher
// offre : ceux de l'annuaire, hors socle, les services rangés seulement, sans
// ceux qui tiennent la porte où qu'ils soient rangés (R-A4-14).
func (s *Server) reachChoices(ctx context.Context) ([]reachEnvironmentJSON, []reachServiceJSON, error) {
	projects, err := s.reader.ListProjects(ctx)
	if err != nil {
		return nil, nil, err
	}
	declared, err := s.reader.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		return nil, nil, err
	}
	environments := []reachEnvironmentJSON{}
	for _, project := range projects {
		if project.IsTheBase() {
			continue
		}
		for _, environment := range project.Environments {
			environments = append(environments, reachEnvironmentJSON{ID: environment.ID, Project: project.Name, Name: environment.Name})
		}
	}
	services := []reachServiceJSON{}
	for _, service := range declared {
		if service.Definition().HoldsTheDoor(projects) {
			continue
		}
		if slices.ContainsFunc(environments, func(offered reachEnvironmentJSON) bool { return offered.ID == service.EnvironmentID }) {
			services = append(services, reachServiceJSON{ID: service.ID, Name: service.Name, EnvironmentID: service.EnvironmentID})
		}
	}
	return environments, services, nil
}

// machineChoices met les machines connues par nom, puis par identifiant.
func machineChoices(names map[string]string) []reachMachineJSON {
	choices := make([]reachMachineJSON, 0, len(names))
	for id, name := range names {
		choices = append(choices, reachMachineJSON{ID: id, Name: name})
	}
	slices.SortFunc(choices, func(a, b reachMachineJSON) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return choices
}

func (s *Server) revokeAPIToken(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.apiTokens.Revoke(r.Context(), r.PathValue("id")), apitoken.ErrNotFound)
}

type revokedAPITokensResponse struct {
	Revoked int `json:"revoked"`
}

// revokeAllAPITokens révoque tous les jetons d'API : « Tout révoquer » de la
// page des jetons, ou root par la socket (admin tokens revoke-all).
func (s *Server) revokeAllAPITokens(w http.ResponseWriter, r *http.Request) {
	if !s.readEmptyBody(w, r) {
		return
	}
	revoked, err := s.apiTokens.RevokeAll(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, revokedAPITokensResponse{Revoked: revoked})
}

// mcpEnvOf tire de l'adresse d'écoute l'hôte où mcp-maison écoute (MCP_HOST)
// et l'adresse où il joint Kagu (KAGU_URL). Un hôte joker ou vide
// vaut la boucle locale.
func mcpEnvOf(listen string) (host, productURL string) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = "", ""
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	if port == "" {
		port = defaultListenPort
	}
	return host, "http://" + net.JoinHostPort(host, port)
}

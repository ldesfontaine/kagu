package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Les derniers ordres : ce que la fiche d'une machine montre d'un coup.
	actionsDefaultLimit = 20
	actionsMaxLimit     = 100
)

// Un ordre et ce qu'il est devenu, tel que le front le lit.
type actionRunJSON struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Les paramètres de l'ordre, sans secret ; {} pour un ordre qui n'en
	// prend pas. Sans compose ni contenu de fichier pour un jeton.
	Params      json.RawMessage `json:"params"`
	MachineID   *string         `json:"machine_id"`
	MachineName string          `json:"machine_name"`
	AgentID     *string         `json:"agent_id"`
	// Le service déclaré qu'un ordre de déploiement vise ; null pour les
	// autres.
	ServiceID *string `json:"service_id"`
	State     string  `json:"state"`
	// Pourquoi l'ordre n'a pas abouti : la raison de l'agent, ou
	// « undelivered » ; vide sinon.
	Reason string `json:"reason"`
	Seq    int64  `json:"seq"`
	// L'acteur enregistré et signé (la session d'un opérateur) ; l'écran
	// montre requested_by_label, le compte ou le nom du jeton, vide pour un
	// acteur qui n'en a pas.
	RequestedBy      string        `json:"requested_by"`
	RequestedByLabel string        `json:"requested_by_label"`
	RequestedAt      time.Time     `json:"requested_at"`
	NotAfter         time.Time     `json:"not_after"`
	FinishedAt       *time.Time    `json:"finished_at"`
	Output           []runLineJSON `json:"output"`
	// Ce qui lève le refus de l'ordre par un droit (right_missing:<droit>) ou
	// une ancre (anchor_*:<type>) ; absent sinon.
	Fix *fixJSON `json:"fix,omitempty"`
}

type runLineJSON struct {
	At     time.Time `json:"at"`
	Stream string    `json:"stream"`
	Line   string    `json:"line"`
	// Stripped : le serveur a remplacé au moins un caractère de la ligne
	// reçue de l'agent (R-G1-4).
	Stripped bool `json:"stripped"`
}

type actionsResponse struct {
	Runs []actionRunJSON `json:"runs"`
}

// Un run suivi : l'ordre, ses étapes cochées (gesture_steps, dans l'ordre) et
// la version du service qu'il a produite ; release est null pour un ordre qui
// ne déploie pas, ou dont la version est partie avec le service. waited : le
// serveur a retenu la réponse (?wait=), la fin du run ou le délai l'a levée ;
// state dit où en est le run.
type runStateJSON struct {
	Run     actionRunJSON   `json:"run"`
	Steps   []step.Step     `json:"steps"`
	Release *runReleaseJSON `json:"release"`
	Waited  bool            `json:"waited"`
}

// La version d'un run : son rang, son nom, où elle en est et pourquoi, et le
// rang de la version vers laquelle l'agent est revenu (null hors retour).
type runReleaseJSON struct {
	Number        int    `json:"number"`
	Label         string `json:"label"`
	ShownLabel    string `json:"shown_label"`
	State         string `json:"state"`
	Reason        string `json:"reason"`
	RevertsNumber *int   `json:"reverts_number"`
}

// La clé publique qui signe les ordres, et son empreinte : ce que chaque
// agent épingle à l'enrôlement et que l'opérateur compare.
type serverKeyJSON struct {
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	// La clé précédente, le temps d'une rotation : un agent qui l'accepte
	// encore la garde jusqu'à ce que root colle TrustLine. null hors rotation.
	PreviousFingerprint *string `json:"previous_fingerprint"`
	// La ligne que root colle sur une machine qui accepte une autre clé :
	// « trust set », qui remplace (R-A3-14) ; vide si elle ne s'écrit pas.
	TrustLine string `json:"trust_line"`
}

func actionRunToJSON(ctx context.Context, run action.Run) actionRunJSON {
	params := json.RawMessage(run.Params)
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	if _, byToken := apiTokenFrom(ctx); byToken {
		params = withoutOrderText(params)
	}
	return actionRunJSON{
		Fix: runFixOf(run),
		ID:  run.ID, Kind: string(run.Kind), Params: params,
		MachineID: stringOrNil(run.MachineID), MachineName: run.MachineName, AgentID: stringOrNil(run.AgentID),
		ServiceID: stringOrNil(run.ServiceID),
		State:     string(run.State), Reason: run.Reason, Seq: run.Seq,
		RequestedBy: run.RequestedBy, RequestedByLabel: run.RequestedByLabel, RequestedAt: run.RequestedAt.UTC(), NotAfter: run.NotAfter.UTC(),
		FinishedAt: httpx.TimeOrNil(run.FinishedAt),
		Output:     httpx.ConvertAll(run.Output, runLineToJSON),
	}
}

// withoutOrderText retire des paramètres d'un ordre rendus à un jeton le
// compose et le contenu des fichiers déclarés : un texte que Kagu n'a pas
// écrit ne sort pas sans sa forme marquée (R-GESTE-7, comme withoutContent).
// Les noms et les empreintes restent. Des paramètres qui ne se lisent pas ne
// sortent pas du tout.
func withoutOrderText(params json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(params, &fields) != nil {
		return json.RawMessage("{}")
	}
	delete(fields, "compose")
	if raw, found := fields["files"]; found {
		var files []map[string]json.RawMessage
		if json.Unmarshal(raw, &files) != nil {
			delete(fields, "files")
		} else {
			for _, file := range files {
				delete(file, "content")
			}
			fields["files"], _ = json.Marshal(files)
		}
	}
	stripped, err := json.Marshal(fields)
	if err != nil {
		return json.RawMessage("{}")
	}
	return stripped
}

// runFixOf rend ce qui lèverait le refus dont l'ordre porte la raison : le
// droit qui manque à l'agent de sa machine, ou la commande de l'ancre calculée
// de ses paramètres ; nil pour tout autre run.
func runFixOf(run action.Run) *fixJSON {
	if right, ok := agentwire.RightOfReason(run.Reason); ok {
		return rightFixJSON(refusal.Fix{Right: right, Machine: run.MachineID})
	}
	name, ok := agentwire.AnchorOfReason(run.Reason)
	if !ok {
		return nil
	}
	command, exact := anchor.FixFor(name, agentwire.PresentedOf(run.Kind, json.RawMessage(run.Params)))
	return anchorFixJSON(run.MachineID, command, exact)
}

func runLineToJSON(line action.LogLine) runLineJSON {
	return runLineJSON{At: line.At.UTC(), Stream: line.Stream, Line: line.Line, Stripped: line.Stripped}
}

func stringOrNil(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// pingAgent envoie l'ordre agent.ping à l'agent de la machine : le run est
// écrit et journalisé avant de partir, la réponse de l'agent le fait avancer.
func (s *Server) pingAgent(w http.ResponseWriter, r *http.Request) {
	run, err := s.actions.Ping(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// Le droit que « Demander ce droit à la machine » demande, et son
// producteur quand il en prend un (agentpolicy.CheckRequested). Pas de champ
// value : aucun verbe n'en porte (R-SEC-4).
type rightRequestJSON struct {
	Right    string `json:"right"`
	Producer string `json:"producer"`
}

// requestRight envoie right.request (ARB-1) : geste de niveau 3, que le
// registre des verbes ferme aux jetons.
func (s *Server) requestRight(w http.ResponseWriter, r *http.Request) {
	var request rightRequestJSON
	if !s.readAPI(w, r, &request) {
		return
	}
	run, err := s.actions.RequestRight(r.Context(), r.PathValue("id"), request.Right, request.Producer)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// Ce que la fiche de la machine propose à son agent : la version du serveur,
// ou pourquoi pas. reason est vide quand la mise à jour est disponible, sauf
// right_unavailable : elle l'est quand même, le compte de l'agent ne peut pas
// exercer le droit et l'agent refusera avec la raison.
type agentUpdateOfferJSON struct {
	Current   string `json:"current"`
	Target    string `json:"target"`
	Arch      string `json:"arch"`
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
}

// getAgentUpdate dit si l'agent de la machine peut recevoir la version du
// serveur, et sinon pourquoi.
func (s *Server) getAgentUpdate(w http.ResponseWriter, r *http.Request) {
	offer, err := s.actions.OfferUpdate(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, agentUpdateOfferJSON{
		Current: offer.Current, Target: offer.Target, Arch: offer.Arch, Available: offer.Available, Reason: offer.Reason,
	})
}

// updateAgent envoie l'ordre agent.update : le serveur revérifie la version
// importée, l'agent la revérifie à son tour. L'ordre est fini quand l'agent
// revient avec la nouvelle version.
func (s *Server) updateAgent(w http.ResponseWriter, r *http.Request) {
	run, err := s.actions.UpdateAgent(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// rollbackAgent envoie l'ordre agent.rollback : l'agent rebascule sur la
// version d'avant et redémarre ; elle est confirmée ou annulée comme une mise
// à jour.
func (s *Server) rollbackAgent(w http.ResponseWriter, r *http.Request) {
	run, err := s.actions.RollbackAgent(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, actionRunToJSON(r.Context(), run))
}

// Le plan des mises à jour d'agent : une ligne par machine, et la mise à jour
// en vol s'il y en a une. order est le rang recommandé, null quand rien n'est
// à faire ou que rien ne peut partir. Le serveur n'exécute rien du plan.
type agentUpdatePlanJSON struct {
	Target string `json:"target"`
	// Une version importée plus récente que le serveur, que root n'a pas
	// installée, et la ligne qui l'installe ; vides sinon.
	ImportedAhead string                     `json:"imported_ahead"`
	UpgradeLine   string                     `json:"upgrade_line"`
	InProgress    *agentUpdateInProgressJSON `json:"in_progress"`
	Machines      []agentUpdatePlanEntryJSON `json:"machines"`
}

type agentUpdateInProgressJSON struct {
	RunID       string    `json:"run_id"`
	Kind        string    `json:"kind"`
	MachineID   *string   `json:"machine_id"`
	MachineName string    `json:"machine_name"`
	RequestedAt time.Time `json:"requested_at"`
}

type agentUpdatePlanEntryJSON struct {
	MachineID string `json:"machine_id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Target    string `json:"target"`
	UpToDate  bool   `json:"up_to_date"`
	// Plus ancien que le serveur ; et les genres d'ordres qu'il ne reçoit pas.
	Behind          bool     `json:"behind"`
	MissingKinds    []string `json:"missing_kinds"`
	RollbackCapable bool     `json:"rollback_capable"`
	Online          bool     `json:"online"`
	UpdateLast      bool     `json:"update_last"`
	// Une raison de la fiche (machine.agent_update_reason_*) ; vide si l'ordre
	// peut partir, ou si la machine est à jour.
	BlockedReason string `json:"blocked_reason"`
	Order         *int   `json:"order"`
}

func planEntryToJSON(entry action.PlanEntry) agentUpdatePlanEntryJSON {
	var order *int
	if entry.Order > 0 {
		order = &entry.Order
	}
	return agentUpdatePlanEntryJSON{
		MachineID: entry.MachineID, Name: entry.MachineName, Version: entry.Version, Target: entry.Target,
		UpToDate: entry.UpToDate, Behind: entry.Behind, MissingKinds: orEmpty(entry.Missing),
		RollbackCapable: entry.RollbackCapable, Online: entry.Online,
		UpdateLast: entry.UpdateLast, BlockedReason: entry.Blocked, Order: order,
	}
}

// listAgentUpdates lit le plan. Ouverte aux jetons en lecture : un agent IA
// y voit l'ordre recommandé, puis met à jour une machine à la fois.
func (s *Server) listAgentUpdates(w http.ResponseWriter, r *http.Request) {
	entries, err := s.actions.UpdatePlan(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	importedAhead, err := s.actions.ImportedAhead()
	if s.failed(w, r, err, nil) {
		return
	}
	plan := agentUpdatePlanJSON{
		Target: s.actions.TargetVersion(), ImportedAhead: importedAhead,
		Machines: httpx.ConvertAll(entries, planEntryToJSON),
	}
	if importedAhead != "" {
		plan.UpgradeLine = release.UpgradeLine()
	}
	inFlight, found, err := s.actions.UpdateInFlight(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	if found {
		plan.InProgress = &agentUpdateInProgressJSON{
			RunID: inFlight.ID, Kind: string(inFlight.Kind), MachineID: stringOrNil(inFlight.MachineID),
			MachineName: inFlight.MachineName, RequestedAt: inFlight.RequestedAt.UTC(),
		}
	}
	s.writeAPI(w, http.StatusOK, plan)
}

// listActions rend les derniers ordres, d'une machine ou de toutes.
func (s *Server) listActions(w http.ResponseWriter, r *http.Request) {
	query, ok := actionQueryOf(r.URL.Query())
	if !ok {
		s.writeAPIError(w, http.StatusBadRequest, codeBadQuery)
		return
	}
	response, err := s.actionsPage(r.Context(), query)
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, response)
}

// getActionRun rend un run et l'état de sa version. ?wait=N retient la
// réponse jusqu'à la fin du run, N secondes au plus (runWaitMax), puis rend
// l'état du moment. Un run hors de la portée du jeton est un 404 : un 403
// dirait qu'il existe.
func (s *Server) getActionRun(w http.ResponseWriter, r *http.Request) {
	wait, ok := runWaitOf(r.URL.Query())
	if !ok {
		s.writeAPIError(w, http.StatusBadRequest, codeBadQuery)
		return
	}
	run, err := s.reader.GetActionRun(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, sql.ErrNoRows) {
		return
	}
	if token, isToken := apiTokenFrom(r.Context()); isToken {
		inReach, err := s.runInReach(r.Context(), token.Reach, run)
		if s.failed(w, r, err, nil) {
			return
		}
		if !inReach {
			s.apiNotFound(w)
			return
		}
	}
	waited := wait > 0 && !run.State.IsFinished()
	if waited {
		if giveBackWait, held := s.takeRunWait(r.Context()); held {
			defer giveBackWait()
			run = s.waitForRun(r.Context(), run, wait)
		} else {
			waited = false
		}
	}
	release, err := s.releaseOfRun(r.Context(), run)
	if s.failed(w, r, err, nil) {
		return
	}
	state := runStateJSON{Run: actionRunToJSON(r.Context(), run), Steps: orEmpty(run.Steps), Release: release, Waited: waited}
	if _, byToken := apiTokenFrom(r.Context()); byToken {
		state = withoutRunThirdPartyText(state)
	}
	s.writeAPI(w, http.StatusOK, state)
}

// withoutRunThirdPartyText retire ce que l'agent a écrit : la sortie du run et
// le détail de chaque étape. Règle d'attente, disparaît à T11-02 (R-A4-15) ;
// l'écran les lit, un jeton non.
func withoutRunThirdPartyText(state runStateJSON) runStateJSON {
	state.Run.Output = []runLineJSON{}
	steps := make([]step.Step, 0, len(state.Steps))
	for _, reported := range state.Steps {
		reported.Detail = ""
		steps = append(steps, reported)
	}
	state.Steps = steps
	return state
}

// runWaitOf lit ?wait= : des secondes entières, ramenées à runWaitMax ; absent
// vaut zéro, une valeur qui n'est pas un nombre positif ou nul est refusée.
func runWaitOf(values url.Values) (time.Duration, bool) {
	text := values.Get("wait")
	if text == "" {
		return 0, true
	}
	seconds, err := strconv.Atoi(text)
	if err != nil || seconds < 0 {
		return 0, false
	}
	// Borné en secondes d'abord : un grand nombre ferait déborder la durée.
	return time.Duration(min(seconds, int(runWaitMax/time.Second))) * time.Second, true
}

// takeRunWait réserve une attente au jeton de la requête ; la fonction rendue
// la libère. Une session de l'opérateur n'est pas comptée ici : le plafond de
// connexions la borne. Faux quand le jeton tient déjà toutes ses attentes : la
// lecture répond alors l'état du moment, en 200 (un 429 ferait échouer un
// `curl -f` alors que rien n'a raté).
func (s *Server) takeRunWait(ctx context.Context) (release func(), held bool) {
	token, isToken := apiTokenFrom(ctx)
	if !isToken {
		return func() {}, true
	}
	if !s.runWaitSlots.Take(token.ID) {
		return nil, false
	}
	return func() { s.runWaitSlots.Release(token.ID) }, true
}

// waitForRun attend la fin du run au plus wait ; au délai, ou si l'attente
// échoue, le run est celui du moment, relu.
func (s *Server) waitForRun(ctx context.Context, run action.Run, wait time.Duration) action.Run {
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	finished, err := s.actions.Wait(waitCtx, run.ID)
	if err != nil {
		return s.latestRun(ctx, run)
	}
	return finished
}

// latestRun relit le run ; en cas d'échec de la lecture, celui qu'on avait.
func (s *Server) latestRun(ctx context.Context, run action.Run) action.Run {
	latest, err := s.reader.GetActionRun(ctx, run.ID)
	if err != nil {
		return run
	}
	return latest
}

// runInReach juge un run comme admitReach juge son verbe : par serviceInReach
// quand la portée limite les environnements ou les services et que l'ordre vise
// un service ; par la machine de l'ordre et l'invité qu'il nomme sinon (vmid > 0
// dans les paramètres, écrits par le serveur). Un service ou une machine
// disparus ne sont dans aucune liste : le doute ferme.
func (s *Server) runInReach(ctx context.Context, reach apitoken.Reach, run action.Run) (bool, error) {
	if !reach.IsLimited() {
		return true, nil
	}
	if run.ServiceID != "" && reach.IsLimitedByEnvironment() {
		service, err := s.reader.GetDeclaredService(ctx, run.ServiceID)
		if errors.Is(err, directory.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return serviceInReach(reach, service), nil
	}
	if !reach.AllowsMachine(run.MachineID) {
		return false, nil
	}
	var guest struct {
		VMID int `json:"vmid"`
	}
	_ = json.Unmarshal(run.Params, &guest)
	return guest.VMID == 0 || reach.AllowsGuest(guest.VMID), nil
}

// releaseOfRun rend la version que ce run a produite, nil s'il n'en a pas.
func (s *Server) releaseOfRun(ctx context.Context, run action.Run) (*runReleaseJSON, error) {
	if run.ServiceID == "" {
		return nil, nil
	}
	releases, err := s.deploy.Releases(ctx, run.ServiceID)
	if errors.Is(err, directory.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	index := slices.IndexFunc(releases, func(release deploy.Release) bool { return release.RunID == run.ID })
	if index < 0 {
		return nil, nil
	}
	shown, err := s.shownReleaseLabels(ctx, releases)
	if err != nil {
		return nil, err
	}
	release := releases[index]
	out := &runReleaseJSON{Number: release.Number, Label: release.Label, ShownLabel: shown[release.Number], State: string(release.State), Reason: release.Reason}
	if release.RevertsNumber > 0 {
		out.RevertsNumber = &release.RevertsNumber
	}
	return out, nil
}

func actionQueryOf(values url.Values) (action.Query, bool) {
	query := action.Query{MachineID: values.Get("machine")}
	if text := values.Get("limit"); text != "" {
		limit, err := strconv.Atoi(text)
		if err != nil || limit < 1 {
			return action.Query{}, false
		}
		query.Limit = limit
	}
	return query, true
}

// actionsPage borne la liste et l'assemble : l'API la rend telle quelle.
func (s *Server) actionsPage(ctx context.Context, query action.Query) (actionsResponse, error) {
	if query.Limit <= 0 {
		query.Limit = actionsDefaultLimit
	}
	query.Limit = min(query.Limit, actionsMaxLimit)
	runs, err := s.reader.ListActionRuns(ctx, query)
	if err != nil {
		return actionsResponse{}, err
	}
	return actionsResponse{Runs: httpx.ConvertAll(runs, func(run action.Run) actionRunJSON { return actionRunToJSON(ctx, run) })}, nil
}

// getServerKey rend la clé publique qui signe les ordres et son empreinte.
func (s *Server) getServerKey(w http.ResponseWriter, r *http.Request) {
	public, fingerprint, err := s.actions.ServerKey()
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, serverKeyJSON{
		PublicKey: base64.StdEncoding.EncodeToString(public), Fingerprint: fingerprint,
		PreviousFingerprint: stringOrNil(s.actions.PreviousServerKey()),
		TrustLine:           agentpolicy.ServerKeyLine(public),
	})
}

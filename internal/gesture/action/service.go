package action

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const watchPeriod = 30 * time.Second

// Store est ce que le composant attend de la base ; le paquet store le
// fournit.
type Store interface {
	// InsertRun prend le rang suivant de l'agent et écrit le run, dans une
	// seule transaction ; il rend le run avec son rang. machine.ErrNoAgent
	// si l'agent n'est plus actif ; le refus deploy.service_busy si le
	// service a déjà un run ouvert.
	InsertRun(ctx context.Context, run Run) (Run, error)
	// InsertServiceRun fait comme InsertRun et écrit, dans la même
	// transaction, la version pending que l'ordre porte (R-D2-2) : un refus
	// du verrou n'écrit ni run ni version.
	InsertServiceRun(ctx context.Context, run Run, release ReleaseDraft) (Run, error)
	// SetRunState pose un état que le serveur décide (sent, failed) ;
	// finishedAt zéro laisse le run ouvert.
	SetRunState(ctx context.Context, id string, state State, reason string, finishedAt time.Time) error
	// ApplyRunResult fait avancer un run de cette machine selon ce que son
	// agent rapporte, sortie comprise ; changed est faux pour un run inconnu,
	// d'une autre machine ou déjà fini.
	// Le run rendu porte son genre, sa machine et son nouvel état.
	ApplyRunResult(ctx context.Context, machineID string, result Result, at time.Time) (run Run, changed bool, err error)
	// ExpireRuns pose expired sur ce qui attend encore après not_after ; il
	// rend les machines touchées.
	ExpireRuns(ctx context.Context, now time.Time) ([]string, error)
	// TimeoutRuns pose failed, timeout sur ce qu'un agent a accepté avant
	// acceptedBefore sans le finir ; il rend ces runs, fermés.
	TimeoutRuns(ctx context.Context, acceptedBefore, now time.Time) ([]Run, error)
	PurgeRuns(ctx context.Context, before time.Time) error
	// InsertLogCaptures écrit les captures d'un signal pour les services de
	// la machine ; PurgeLogCaptures retire celles d'avant before.
	InsertLogCaptures(ctx context.Context, machineID string, captures []agentwire.LogCaptureOf) error
	PurgeLogCaptures(ctx context.Context, before time.Time) error
	// CompleteAgentUpdates pose succeeded sur les mises à jour en attente de
	// cet agent qui visaient cette version ; il rend les runs touchés.
	CompleteAgentUpdates(ctx context.Context, agentID, version string, at time.Time) ([]Run, error)
	// GetActionRun rend un run et sa sortie ; une erreur si la purge l'a
	// emporté.
	GetActionRun(ctx context.Context, id string) (Run, error)
	// FindUpdateInFlight rend un ordre agent.update ou agent.rollback pas fini
	// et demandé depuis since ; faux s'il n'y en a pas.
	FindUpdateInFlight(ctx context.Context, since time.Time) (Run, bool, error)
	// ChainSteps rend les étapes d'un enchaînement (Chain), dans l'ordre où
	// ses maillons sont partis ; SetChainStep écrit celle d'un maillon à la
	// place de celle de même clé.
	ChainSteps(ctx context.Context, subject string) ([]LinkStep, error)
	SetChainStep(ctx context.Context, subject string, link LinkStep) error
}

// Machines est ce que le composant lit des machines : l'agent courant et
// s'il tient son flux.
type Machines interface {
	Get(ctx context.Context, id string) (machine.Status, error)
	List(ctx context.Context) ([]machine.Status, error)
	// AgentProtocol rend le protocole que parle le flux ouvert de la machine,
	// vide sans flux.
	AgentProtocol(machineID string) string
}

// Commander pousse une commande à l'agent d'une machine par son flux : le
// serveur, qui tient les flux.
type Commander interface {
	Command(machineID string, command agentwire.Command) error
}

// Watcher reçoit chaque changement visible d'un run ; le direct s'y
// branche, nil est toléré.
type Watcher interface {
	ActionsChanged(machineID string)
}

// Result est ce qu'un agent rapporte d'un run, déjà jugé lisible.
type Result struct {
	RunID  string
	State  State
	Reason string
	Output []LogLine
	// Le parcours entier que l'agent rapporte ; il remplace le précédent.
	Steps []step.Step
	// Les captures de journal des unités en défaut, filtrées par readCaptures ;
	// elles sont gardées avec le service (service_log_captures), l'alerte d'un
	// retour arrière en prend un extrait.
	LogCaptures []agentwire.LogCapture
	// Ce que la version d'un déploiement garde de son rapport, borné par
	// readDeploy : les empreintes et ce qui a jugé la santé, jamais les noms
	// de l'.env. Nil sans section.
	Deploy *agentwire.DeployReport
	// Les noms de l'.env que docker.env_names a lus, bornés par readResult ;
	// ils vont à la requête qui attend (SendAndAwait), jamais en base.
	EnvNames []string
}

type Service struct {
	store     Store
	machines  Machines
	commander Commander
	watcher   Watcher
	key       *Key
	outbox    *Outbox
	auditor   *audit.Recorder
	alerter   Alerter
	updates   ServiceUpdates
	deployed  Deployed
	lives     ServiceLives
	logger    *slog.Logger
	now       func() time.Time

	// Les versions importées et celle du serveur, que reçoivent ses agents ;
	// nil sans bibliothèque (voir SetReleases).
	releases      Releases
	serverVersion release.Version

	// updateMu tient « rien en vol puis écrire le run » d'une seule main : une
	// mise à jour d'agent à la fois.
	updateMu sync.Mutex

	// Ce qui réveille Wait : voir wait.go.
	changes changeSignal
	// Les lectures qu'une requête attend : voir await.go.
	awaited awaited
}

func New(store Store, machines Machines, logger *slog.Logger) *Service {
	return &Service{store: store, machines: machines, logger: logger, now: time.Now}
}

// SetServiceUpdates branche le composant qui tient les montées de version des
// services ; sans lui, un rapport de montée ne touche ni l'annuaire ni les
// alertes.
func (s *Service) SetServiceUpdates(updates ServiceUpdates) {
	s.updates = updates
}

// Deployed est ce que le composant dit à celui qui doit relire un service
// après son déploiement : ses adresses se vérifient alors (D5 §5).
type Deployed interface {
	ServiceDeployed(serviceID string)
}

// SetDeployed branche la suite d'un déploiement réussi ; sans lui, rien ne
// suit.
func (s *Service) SetDeployed(deployed Deployed) {
	s.deployed = deployed
}

// SetServiceLives branche le composant qui tient la vie des services
// (R-D1-1) ; sans lui, le résultat d'un déploiement ne la pose pas.
func (s *Service) SetServiceLives(lives ServiceLives) {
	s.lives = lives
}

// SetKey branche la clé qui signe les ordres ; sans elle, rien ne part.
func (s *Service) SetKey(key *Key) {
	s.key = key
}

// SetOutbox branche les colis que les agents téléchargent ; sans lui,
// OpenParcel ne trouve rien.
func (s *Service) SetOutbox(outbox *Outbox) {
	s.outbox = outbox
}

func (s *Service) SetCommander(commander Commander) {
	s.commander = commander
}

func (s *Service) SetWatcher(watcher Watcher) {
	s.watcher = watcher
}

func (s *Service) SetAuditor(auditor *audit.Recorder) {
	s.auditor = auditor
}

// SetAlerter branche le moteur des alertes ; nil est toléré.
func (s *Service) SetAlerter(alerter Alerter) {
	s.alerter = alerter
}

func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

func (s *Service) changed(machineID string) {
	s.changes.fire()
	if s.watcher != nil {
		s.watcher.ActionsChanged(machineID)
	}
}

// ServerKey rend la clé publique et son empreinte, ce que l'opérateur
// compare à ce que chaque agent a épinglé.
func (s *Service) ServerKey() (public []byte, fingerprint string, err error) {
	if s.key == nil {
		return nil, "", ErrNoServerKey
	}
	return s.key.PublicKey(), s.key.Fingerprint(), nil
}

// PreviousServerKey rend l'empreinte de la clé précédente, vide hors
// rotation.
func (s *Service) PreviousServerKey() string {
	if s.key == nil {
		return ""
	}
	return s.key.PreviousFingerprint()
}

// Ping envoie l'ordre agent.ping : il ne change rien sur la machine et
// prouve le chemin d'un ordre de bout en bout.
func (s *Service) Ping(ctx context.Context, machineID string) (Run, error) {
	return s.Send(ctx, machineID, agentwire.KindAgentPing, nil)
}

// RequestRight envoie l'ordre right.request (R-DROIT-8, ARB-1) : il demande
// ce droit à l'agent, qui le refuse et le note pour « agent grant
// --pending », ou réussit à vide s'il le tient déjà. Le droit et sa valeur
// se jugent par agentpolicy.CheckRequested avant tout run.
func (s *Service) RequestRight(ctx context.Context, machineID, right, value string) (Run, error) {
	if err := agentpolicy.CheckRequested(right, value); err != nil {
		return Run{}, err
	}
	params, err := json.Marshal(agentwire.RightRequestParams{Right: right, Value: value})
	if err != nil {
		return Run{}, fmt.Errorf("encode right request: %w", err)
	}
	return s.Send(ctx, machineID, agentwire.KindRightRequest, params)
}

// Send écrit le run, le journalise, le signe, le marque envoyé, puis le
// pousse par le flux de la machine : une trace existe avant que l'ordre ne
// parte. Un ordre qui ne part pas finit failed, undelivered. C'est le geste
// commun des ordres ; l'API n'en offre que Ping.
//
// Un ordre dont le serveur sait déjà que le droit manque (l'agent a rapporté
// ses droits, celui-là n'y est pas) est refusé tout de suite, sans run : il
// serait refusé par l'agent. Tant que l'agent n'a rien rapporté, c'est lui
// qui juge.
func (s *Service) Send(ctx context.Context, machineID string, kind agentwire.Kind, params json.RawMessage) (Run, error) {
	return s.send(ctx, ServiceOrder{MachineID: machineID, Kind: kind, Params: params})
}

// SendWithSecret fait comme Send et signe en plus un secret avec l'ordre : il
// part à l'agent, qui le passe à l'exécuteur du genre, et c'est tout. Il
// n'entre ni dans le run, ni dans le journal d'audit, ni dans un journal
// slog. label dit, dans l'audit, qu'un secret est parti (« env: sent »).
func (s *Service) SendWithSecret(ctx context.Context, machineID string, kind agentwire.Kind, params json.RawMessage, secret json.RawMessage, label string) (Run, error) {
	return s.send(ctx, ServiceOrder{MachineID: machineID, Kind: kind, Params: params, Secret: secret, SecretLabel: label})
}

// ServiceOrder est un ordre à envoyer : la machine, le genre, ses
// paramètres, et ce qui s'y ajoute selon le geste. ServiceID rattache le run
// au service déclaré qu'il vise (le déploiement) ; Secret et SecretLabel
// sont ceux de SendWithSecret.
type ServiceOrder struct {
	MachineID   string
	ServiceID   string
	Kind        agentwire.Kind
	Params      json.RawMessage
	Secret      json.RawMessage
	SecretLabel string
	// Ce que l'audit retient de plus pour cet ordre (les versions de départ et
	// d'arrivée d'une mise à jour) : jamais un secret.
	AuditDetails audit.Details
	// Release, s'il est donné, est la version que l'ordre crée (R-VIE-1) :
	// elle s'écrit avec le run, jamais avant un refus.
	Release *ReleaseDraft
	// Locked, s'il est donné, est appelé une fois le run écrit, le verrou du
	// service pris, avant l'audit et la livraison : ce que seul le geste qui
	// tient le service doit écrire (la version d'une montée). Il n'annule
	// pas l'ordre ; un second geste refusé ne l'appelle jamais.
	Locked func(ctx context.Context, run Run)
}

// ReleaseDraft est la version d'un service qu'un ordre de déploiement écrit
// avec son run : l'instantané de la déclaration envoyée et l'empreinte du
// compose.yml, et son nom, jugé ou pris de l'outil, préparés par deploy.
// L'auteur est celui du run.
type ReleaseDraft struct {
	Snapshot      json.RawMessage
	ComposeSHA256 string
	Label         string
	Actor         audit.Actor
	// Le rang de la version que l'ordre reprend (R-D2-3), 0 hors d'un
	// retour : le magasin réécrit alors la déclaration depuis son instantané
	// dans la transaction du run, et en prend l'instantané.
	RevertsNumber int
	// Les adresses que l'ordre route : l'instantané d'un retour les garde
	// (R-D5-12).
	Addresses []agentwire.RouteAddress
	// Les images que l'ordre fait prendre à des unités : le magasin les
	// écrit, version et empreinte, dans la transaction du run (R-D2-2).
	Images []container.UnitImage
}

// SendForService fait comme SendWithSecret pour un ordre qui vise un service
// déclaré : le run garde le service, l'audit aussi. L'écriture du run prend
// le verrou du service (R-D1-6) : un second geste est refusé
// (deploy.service_busy) avant Locked, l'audit et l'envoi ; le veto ne l'est
// jamais.
func (s *Service) SendForService(ctx context.Context, order ServiceOrder) (Run, error) {
	return s.send(ctx, order)
}

func (s *Service) send(ctx context.Context, order ServiceOrder) (Run, error) {
	machineID, kind, params, secret := order.MachineID, order.Kind, order.Params, order.Secret
	if s.key == nil {
		return Run{}, ErrNoServerKey
	}
	spec, known := agentwire.SpecOf(kind)
	if !known {
		return Run{}, fmt.Errorf("%q: %w", kind, ErrUnknownKind)
	}
	if len(secret) > agentwire.MaxSecretBytes {
		return Run{}, ErrSecretTooLarge
	}
	// Le droit se calcule sur les paramètres : s'ils ne se lisent pas, il n'y a
	// rien à juger, et l'ordre ne part pas.
	right, err := agentwire.RightOfParams(kind, params)
	if err != nil {
		return Run{}, fmt.Errorf("%s: %w", kind, ErrOrderMalformed)
	}
	target, err := s.machines.Get(ctx, machineID)
	if err != nil {
		return Run{}, err
	}
	if !target.Agent.IsActive() {
		return Run{}, machine.ErrNoAgent
	}
	// Le droit que le registre déclare pour le genre, et lui seul (R-A1-1),
	// porté jusqu'à la fin de l'ordre : un droit qui échoit avant not_after
	// ne suffit pas (R-A3-5). Le producteur de backup.produce n'est pas jugé
	// ici : backup le juge avant d'envoyer (judgeSource), l'agent à la
	// réception. Le seul genre que le registre exempte (right.request, ARB-1)
	// part sans ce jugement : l'agent le refuse et le note. Le même juge que
	// l'écran (agentpolicy.Fit) : un agent qui n'a pas encore rapporté ses
	// droits est inconnu, il juge seul.
	if !spec.AgentJudgesAlone && target.Agent.Fit(right, "", OrderEnd(s.now())).State == agentpolicy.FitMissing {
		return Run{}, refusal.Missing(ErrRightMissing, right, machineID)
	}
	// Une ancre que l'agent a dit tenir et que l'ordre ne satisfait pas : il le
	// refuserait, la commande qui la pose est dans le refus.
	if finding := anchor.JudgeReported(target.Agent.Anchors, agentwire.PresentedOf(kind, params)); finding != nil {
		return Run{}, &anchor.Refused{Finding: *finding}
	}
	if !target.Online {
		return Run{}, ErrMachineOffline
	}
	// Lu au moment de signer : un ordre signé v2 pour un agent revenu entre-temps
	// en protocole 2 est refusé par lui, et c'est voulu.
	version, err := envelopeFor(s.machines.AgentProtocol(machineID), target.Agent.OrderKinds, target.Agent.SealPublicKey, spec)
	if err != nil {
		return Run{}, err
	}
	run, err := s.newRun(ctx, target, kind, params)
	if err != nil {
		return Run{}, err
	}
	run.ServiceID = order.ServiceID
	run, err = s.insertRun(ctx, run, order.Release)
	if err != nil {
		return Run{}, fmt.Errorf("insert run: %w", err)
	}
	if order.Locked != nil {
		order.Locked(ctx, run)
	}
	s.auditor.Record(ctx, orderEvent(run, order.SecretLabel, order.AuditDetails))
	run, err = s.deliver(ctx, run, target.Agent, version, secret)
	s.changed(machineID)
	return run, err
}

// insertRun écrit le run, et la version que l'ordre porte s'il en porte une.
func (s *Service) insertRun(ctx context.Context, run Run, release *ReleaseDraft) (Run, error) {
	if release == nil {
		return s.store.InsertRun(ctx, run)
	}
	draft := *release
	draft.Actor = audit.ActorFrom(ctx)
	return s.store.InsertServiceRun(ctx, run, draft)
}

func (s *Service) newRun(ctx context.Context, target machine.Status, kind agentwire.Kind, params json.RawMessage) (Run, error) {
	id, err := ident.New()
	if err != nil {
		return Run{}, fmt.Errorf("generate run id: %w", err)
	}
	now := s.now()
	requester := audit.ActorFrom(ctx)
	return Run{
		ID: id, Kind: kind, Params: params,
		MachineID: target.ID, MachineName: target.Name, AgentID: target.Agent.ID,
		State: StateQueued, NotAfter: OrderEnd(now),
		RequestedBy: requesterOf(requester), RequestedByLabel: requester.WrittenLabel(), RequestedAt: now,
	}, nil
}

// deliver scelle le secret pour l'agent, puis signe le run écrit avec la clé
// que l'agent a épinglée, dans l'enveloppe qu'il lit, le marque envoyé, puis
// le pousse. On scelle avant de signer : la signature couvre les octets qui
// voyagent, champ scellé compris (R-D3-10). Marqué avant de partir : la
// réponse de l'agent trouve toujours un run envoyé.
func (s *Service) deliver(ctx context.Context, run Run, agent machine.Agent, version int, secret json.RawMessage) (Run, error) {
	order := run.order()
	order.Version = version
	if len(secret) != 0 {
		sealed, err := agentwire.SealSecret(agent.SealPublicKey, secret)
		if err != nil {
			return s.failUndelivered(ctx, run, err)
		}
		order.Secret = sealed
	}
	signed, err := s.key.Sign(order, agent.ServerKeyFingerprint)
	if err != nil {
		return s.failUndelivered(ctx, run, err)
	}
	if err := s.store.SetRunState(ctx, run.ID, StateSent, "", time.Time{}); err != nil {
		return run, fmt.Errorf("mark run sent: %w", err)
	}
	run.State = StateSent
	if s.commander == nil {
		return s.failUndelivered(ctx, run, ErrMachineOffline)
	}
	if err := s.commander.Command(run.MachineID, agentwire.OrderCommand(run.Kind, signed)); err != nil {
		return s.failUndelivered(ctx, run, err)
	}
	s.logger.Info("order sent", "run_id", run.ID, "kind", string(run.Kind), "machine_id", run.MachineID, "seq", run.Seq)
	return run, nil
}

func (s *Service) failUndelivered(ctx context.Context, run Run, cause error) (Run, error) {
	if err := s.undelivered(ctx, run, cause); err != nil {
		return run, err
	}
	run.State, run.Reason, run.FinishedAt = StateFailed, ReasonUndelivered, s.now()
	return run, nil
}

func (s *Service) undelivered(ctx context.Context, run Run, cause error) error {
	s.logger.Warn("order undelivered", "run_id", run.ID, "machine_id", run.MachineID, "error", cause)
	if err := s.store.SetRunState(ctx, run.ID, StateFailed, ReasonUndelivered, s.now()); err != nil {
		return fmt.Errorf("mark run undelivered: %w", err)
	}
	return nil
}

// requesterOf recopie l'acteur : son genre, et son nom s'il en a un.
func requesterOf(actor audit.Actor) string {
	if actor.Name == "" {
		return string(actor.Kind)
	}
	return string(actor.Kind) + ":" + actor.Name
}

// orderEvent dit qu'un ordre est écrit et part. Un secret signé avec lui se
// dit par son nom (« env: sent »), jamais par sa valeur.
func orderEvent(run Run, secretLabel string, extra audit.Details) audit.Event {
	details := audit.Details{"kind": string(run.Kind), "machine_id": run.MachineID, "agent_id": run.AgentID}
	for name, value := range extra {
		details[name] = value
	}
	if run.ServiceID != "" {
		details["service_id"] = run.ServiceID
	}
	if secretLabel != "" {
		details[secretLabel] = "sent"
	}
	return audit.Event{Action: audit.ActionOrder, ObjectID: run.ID, ObjectName: run.MachineName, Details: details}
}

// refusedEvent dit qu'un agent a refusé un ordre : un droit qui manque, ou
// une signature, un rang, une échéance qui ne tiennent pas. L'acteur est
// l'agent, que le signal porte.
func refusedEvent(run Run) audit.Event {
	return audit.Event{
		Action: audit.ActionRefused, ObjectID: run.ID, ObjectName: run.MachineName,
		Details: audit.Details{"kind": string(run.Kind), "machine_id": run.MachineID, "agent_id": run.AgentID, "reason": run.Reason},
	}
}

// Watch est la boucle de fond : ce qui attend après not_after expire, un
// ordre accepté depuis plus de MaxRunDuration échoue, les colis échus
// partent, ce qui a passé Retention part.
func (s *Service) Watch(ctx context.Context) {
	ticker := time.NewTicker(watchPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tidy(ctx)
		}
	}
}

func (s *Service) tidy(ctx context.Context) {
	if err := s.Expire(ctx); err != nil && ctx.Err() == nil {
		s.logger.Error("expire runs", "error", err)
	}
	if err := s.Timeout(ctx); err != nil && ctx.Err() == nil {
		s.logger.Error("time out runs", "error", err)
	}
	s.outbox.Sweep()
	if err := s.store.PurgeRuns(ctx, s.now().Add(-Retention)); err != nil && ctx.Err() == nil {
		s.logger.Error("purge runs", "error", err)
	}
	if err := s.store.PurgeLogCaptures(ctx, s.now().Add(-agentwire.LogCaptureRetention)); err != nil && ctx.Err() == nil {
		s.logger.Error("purge log captures", "error", err)
	}
}

// Expire pose expired sur les runs qui attendent encore leur agent après
// not_after. Un run accepté n'expire pas : l'agent y travaille (Timeout le
// borne).
func (s *Service) Expire(ctx context.Context) error {
	machines, err := s.store.ExpireRuns(ctx, s.now())
	if err != nil {
		return err
	}
	for _, machineID := range machines {
		s.changed(machineID)
	}
	return nil
}

// Timeout pose failed, timeout sur les ordres que l'agent a acceptés il y a
// plus de MaxRunDuration sans les finir : un ordre long ne reste pas
// « accepté » pour toujours. Il ne rend pas la main à l'agent, qui a pu
// mourir en route.
func (s *Service) Timeout(ctx context.Context) error {
	now := s.now()
	runs, err := s.store.TimeoutRuns(ctx, now.Add(-MaxRunDuration), now)
	if err != nil {
		return err
	}
	machines := map[string]bool{}
	for _, run := range runs {
		// Coupé, un déploiement a pu écrire le dossier : la vie le dit.
		s.settleServiceLife(ctx, run)
		machines[run.MachineID] = true
	}
	for _, machineID := range slices.Sorted(maps.Keys(machines)) {
		s.changed(machineID)
	}
	return nil
}

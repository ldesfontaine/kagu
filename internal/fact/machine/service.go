package machine

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/clocksync"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

const (
	TokenLifetime = time.Hour
	// Une machine est perdue passé ce délai depuis son dernier signal :
	// quatre signaux manqués, pas un hoquet de réseau. Observed en tire
	// aussi l'état « inconnu » de ses services.
	LostAfter       = 2 * time.Minute
	lostCheckPeriod = 15 * time.Second
)

// Ce que le service attend de la base ; le package store le fournit.
type Store interface {
	ListMachines(ctx context.Context) ([]Machine, error)
	GetMachine(ctx context.Context, id string) (Machine, error)
	// DeleteMachine relit le plan dans sa transaction et refuse tant qu'il
	// est bloqué (RefuseDeletion) : un lien posé entre le plan et la
	// suppression ne passe pas.
	DeleteMachine(ctx context.Context, id string) error
	MachineDeletionPlan(ctx context.Context, id string) (deletion.Plan, error)
	TouchAgent(ctx context.Context, agentID string, at time.Time) error
	RecordConnection(ctx context.Context, connection Connection) error
	RecordSystem(ctx context.Context, id, system string) error
	// NoteReportRefusal garde le refus d'un champ que l'agent a dit
	// (ReportField…), ou l'efface quand refused est faux.
	NoteReportRefusal(ctx context.Context, machineID, field string, refused bool) error
	RecordServerKey(ctx context.Context, agentID, fingerprint string) error
	// RecordProtocol garde le protocole annoncé par l'agent ; vide : NULL.
	RecordProtocol(ctx context.Context, agentID, protocol string) error
	// RecordOrderKinds garde les genres annoncés par l'agent ; nil : NULL.
	RecordOrderKinds(ctx context.Context, agentID string, kinds OrderKinds) error
	RecordRootDir(ctx context.Context, agentID, root string) error
	RecordRollbackVersion(ctx context.Context, agentID string, version int) error
	RecordServiceRollbackVersion(ctx context.Context, agentID string, version int) error
	// RecordAnchors garde le texte des ancres que l'agent a dit ; "" ne change rien.
	RecordAnchors(ctx context.Context, agentID, anchors string) error
	// RecordPolicy garde la source des droits, l'empreinte de la politique et
	// la raison de son refus que l'agent a dites ; "" s'écrit vide.
	RecordPolicy(ctx context.Context, agentID, source, digest string, refused agentpolicy.Refusal) error
	// RecordRightsUntil garde l'échéance de chaque droit rapporté ; une table
	// vide s'écrit NULL.
	RecordRightsUntil(ctx context.Context, agentID string, until map[string]time.Time) error
	// RecordRootEquivalent garde ce que vaut le compte de l'agent.
	RecordRootEquivalent(ctx context.Context, agentID string, rootEquivalent bool) error
	SetUpdateLast(ctx context.Context, machineID string, updateLast bool) error
	SetRole(ctx context.Context, machineID string, role Role) error
	// SetBaseDomain rend ErrBaseDomainTaken quand une autre machine porte déjà
	// le domaine : l'index en est le seul juge.
	SetBaseDomain(ctx context.Context, machineID, baseDomain string) error
	SetPublicName(ctx context.Context, machineID, publicName string) error
	// SetPlacement pose la correction de type et l'hôte désigné par l'opérateur ;
	// vides, ils les retirent.
	SetPlacement(ctx context.Context, machineID string, kindOverride Kind, hostOverride string) error
	// ReplaceHostReport remplace ce que l'agent a rapporté de l'endroit où
	// tourne la machine (type, cartes, disques, pools) et dit si quelque chose
	// a changé.
	ReplaceHostReport(ctx context.Context, machineID string, kind Kind, report hostinfo.Report) (changed bool, err error)
	InsertToken(ctx context.Context, token Token) error
	ListPendingTokens(ctx context.Context, now time.Time) ([]Token, error)
	DeleteToken(ctx context.Context, id string) error
	// TokenByHash et TokenByID lisent un jeton sans le consommer ;
	// TokenOfAgent, celui qu'un agent a consommé. ErrTokenNotFound sinon.
	TokenByHash(ctx context.Context, hash string) (Token, error)
	TokenByID(ctx context.Context, id string) (Token, error)
	TokenOfAgent(ctx context.Context, agentID string) (Token, error)
	// Le parcours d'arrivée d'une machine, sous son jeton (gesture_steps,
	// sujet enrollment:<id>).
	ReplaceEnrollmentSteps(ctx context.Context, tokenID string, steps []step.Step) error
	AppendEnrollmentStep(ctx context.Context, tokenID string, reported step.Step) error
	EnrollmentSteps(ctx context.Context, tokenID string) ([]step.Step, error)
	// Enroll consomme le jeton, crée la machine ou la retrouve, révoque son
	// agent actif et inscrit le nouveau, dans une seule transaction ; il
	// renvoie la machine telle qu'elle est en base.
	Enroll(ctx context.Context, tokenHash string, machine Machine, agent Agent, now time.Time) (Machine, error)
	// RevokeAgent révoque l'agent actif de la machine et annule ses jetons
	// de ré-enrôlement en attente, dans une seule transaction ; il rend
	// l'identifiant de l'agent révoqué, ErrNoAgent s'il n'y en a pas.
	RevokeAgent(ctx context.Context, machineID string, now time.Time) (string, error)
}

// Connection est ce que l'ouverture d'un flux note : l'adresse sur la
// machine, la version et les droits sur l'agent.
type Connection struct {
	MachineID string
	AgentID   string
	Address   string
	Version   string
	// nil : l'agent n'a rien rapporté (un agent d'avant les droits), ce qui
	// est en base reste.
	Capabilities []agentpolicy.Capability
	// Les droits rapportés qu'il ne peut pas exercer, avec la raison. nil :
	// rien d'indisponible, ou un agent qui ne sait pas le juger ; les droits
	// rapportés se réécrivent alors sans raison.
	Unavailable map[string]string
	// nil : l'agent n'a pas dit son compte (ou illisible), ce qui est en base
	// reste.
	Account *Account
	At      time.Time
}

// Presence dit si l'agent d'une machine est joint. Le service ne sait pas
// d'où vient la réponse : serve la lit dans les flux ouverts.
type Presence interface {
	IsOnline(machine Machine, now time.Time) bool
}

// Watcher reçoit chaque changement qui se voit dans l'interface : une
// machine qui entre, se connecte, part ; un jeton émis ou annulé. Le
// signal des 30 s n'en est pas un.
// Le direct s'y branche ; nil est toléré.
type Watcher interface {
	MachineChanged(machineID string)
}

// Alerter reçoit ce qui mérite une alerte : une machine perdue, revenue,
// retirée. Le moteur des alertes s'y branche ; nil est toléré.
type Alerter interface {
	MachineLost(ctx context.Context, machine Machine)
	MachineBack(ctx context.Context, machineID string)
	MachineRemoved(ctx context.Context, machineID string)
}

type Service struct {
	store    Store
	sessions *Sessions
	presence Presence
	nonces   *nonces
	watcher  Watcher
	alerter  Alerter
	auditor  *audit.Recorder
	logger   *slog.Logger
	// La machine où tourne serve, et la ligne d'installation de son agent :
	// voir local.go.
	server    serverHost
	offerLock sync.Mutex
	offer     localOffer
	// now est remplaçable dans les tests : « vu il y a » se compare à lui.
	now func() time.Time
}

func New(store Store, sessions *Sessions, logger *slog.Logger) *Service {
	return &Service{
		store:    store,
		sessions: sessions,
		presence: openStreams{sessions: sessions},
		nonces:   newNonces(),
		logger:   logger,
		now:      time.Now,
	}
}

// SetClock remplace l'horloge, pour les tests et les rendus figés.
func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

func (s *Service) SetWatcher(watcher Watcher) {
	s.watcher = watcher
}

func (s *Service) SetAlerter(alerter Alerter) {
	s.alerter = alerter
}

func (s *Service) changed(machineID string) {
	if s.watcher != nil {
		s.watcher.MachineChanged(machineID)
	}
}

func (s *Service) List(ctx context.Context) ([]Status, error) {
	machines, err := s.store.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make([]Status, 0, len(machines))
	for _, machine := range machines {
		statuses = append(statuses, s.status(machine))
	}
	return statuses, nil
}

// AgentProtocol rend le protocole que parle le flux ouvert de la machine, vide
// sans flux : l'enveloppe des ordres qu'il lit en dépend.
func (s *Service) AgentProtocol(machineID string) string {
	return s.sessions.Protocol(machineID)
}

func (s *Service) Get(ctx context.Context, id string) (Status, error) {
	machine, err := s.store.GetMachine(ctx, id)
	if err != nil {
		return Status{}, err
	}
	return s.status(machine), nil
}

// Une machine est en ligne selon la présence installée : le flux ouvert de
// son agent, ou son dernier signal. La machine Kagu comme les autres.
func (s *Service) status(machine Machine) Status {
	return Status{Machine: machine, Online: s.presence.IsOnline(machine, s.now())}
}

// Count renvoie le nombre de machines et celles en ligne. Une machine
// archivée (plus d'agent actif) reste dans la liste mais ne compte pas : elle
// n'est ni attendue ni en défaut.
func (s *Service) Count(ctx context.Context) (total, online int, err error) {
	statuses, err := s.List(ctx)
	if err != nil {
		return 0, 0, err
	}
	total, online = CountPresence(statuses)
	return total, online, nil
}

// CountPresence compte les machines attendues et celles en ligne parmi les
// états donnés : Count sur toutes, un jeton limité sur les siennes.
func CountPresence(statuses []Status) (total, online int) {
	for _, status := range statuses {
		switch status.PresenceState() {
		case PresenceOnline:
			total++
			online++
		case PresenceOffline:
			total++
		}
	}
	return total, online
}

// CreateToken émet le jeton d'une nouvelle machine, nommée par l'opérateur,
// avec le rôle qu'il lui donne et les droits du jeu qu'il a choisi, gardés
// pour l'écran seulement : aucun ne se pose depuis le jeton (R-DROIT-6), le
// jeu vient de la ligne. Ils se lisent comme dans la politique, où le jeu
// les pose ; observe s'y ajoute toujours.
func (s *Service) CreateToken(ctx context.Context, name string, role Role, capabilities []agentpolicy.Capability) (string, Token, error) {
	if err := ValidateName(name); err != nil {
		return "", Token{}, err
	}
	if !slices.Contains(Roles(), role) {
		return "", Token{}, ErrRoleUnknown
	}
	normalized, err := agentpolicy.NormalizePolicyRights(capabilities)
	if err != nil {
		return "", Token{}, err
	}
	return s.issueToken(ctx, name, "", role, normalized)
}

// CreateReenrollToken émet un jeton qui installe un nouvel agent sur une
// machine existante : elle garde son id et son historique, l'agent d'avant
// est révoqué à l'enrôlement. C'est aussi la seule façon de changer les
// droits d'un agent (décision 10) : capabilities les donne ; nil reprend ce
// que le jeton du précédent demandait, observe seul s'il n'en demandait
// aucun.
func (s *Service) CreateReenrollToken(ctx context.Context, machineID string, capabilities []agentpolicy.Capability) (string, Token, error) {
	if machineID == LocalID {
		return "", Token{}, ErrLocalReenrollBySetup
	}
	machine, err := s.store.GetMachine(ctx, machineID)
	if err != nil {
		return "", Token{}, err
	}
	if capabilities == nil {
		capabilities = machine.Agent.Requested
	}
	normalized, err := agentpolicy.NormalizePolicyRights(capabilities)
	if err != nil {
		return "", Token{}, err
	}
	return s.issueToken(ctx, machine.Name, machine.ID, machine.Role, normalized)
}

func (s *Service) issueToken(ctx context.Context, name, machineID string, role Role, capabilities []agentpolicy.Capability) (string, Token, error) {
	cleartext, token, err := NewToken(name, machineID)
	if err != nil {
		return "", Token{}, fmt.Errorf("generate token: %w", err)
	}
	token.Role = role
	token.Capabilities = capabilities
	now := s.now()
	token.CreatedAt = now
	token.ExpiresAt = now.Add(TokenLifetime)
	if err := s.store.InsertToken(ctx, token); err != nil {
		return "", Token{}, fmt.Errorf("insert token: %w", err)
	}
	s.auditor.Record(ctx, tokenEvent(token))
	s.changed(machineID)
	return cleartext, token, nil
}

func (s *Service) PendingTokens(ctx context.Context) ([]Token, error) {
	return s.store.ListPendingTokens(ctx, s.now())
}

func (s *Service) CancelToken(ctx context.Context, id string) error {
	if err := s.store.DeleteToken(ctx, id); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.EnrollmentTokenCancel, ObjectID: id})
	s.changed("")
	return nil
}

// DeletePlan dit ce que Remove ferait : ce qui le retient (services, sondes,
// tâches, membres de la page de statut), ce qui part avec la machine et ce
// qui s'en détache. Rien n'est écrit.
func (s *Service) DeletePlan(ctx context.Context, id string) (deletion.Plan, error) {
	if _, err := s.store.GetMachine(ctx, id); err != nil {
		return deletion.Plan{}, err
	}
	return s.store.MachineDeletionPlan(ctx, id)
}

// RemoveOptions dit comment retirer une machine. KeepHistory la garde,
// archivée : son agent est coupé, tout le reste demeure (Q9).
type RemoveOptions struct {
	KeepHistory bool
}

// Remove retire une machine et coupe son flux, la machine Kagu comme les
// autres. Tant que son plan est bloqué, le refus porte ce plan. Avec
// KeepHistory, rien ne part : la machine est archivée, et le plan ne la
// retient pas.
func (s *Service) Remove(ctx context.Context, id string, options RemoveOptions) error {
	machine, err := s.store.GetMachine(ctx, id)
	if err != nil {
		return err
	}
	if options.KeepHistory {
		return s.archive(ctx, machine)
	}
	if err := s.store.DeleteMachine(ctx, id); err != nil {
		return err
	}
	s.sessions.Close(id)
	s.logger.Info("machine removed", "machine_id", id, "name", machine.Name)
	s.auditor.Record(ctx, machineEvent(audit.MachineDelete, machine))
	if s.alerter != nil {
		s.alerter.MachineRemoved(ctx, id)
	}
	s.changed(id)
	return nil
}

// CheckLost signale au moteur des alertes chaque machine non observée :
// son dernier signal date de plus de LostAfter, même si son flux paraît
// encore ouvert. Sans état en mémoire : le moteur déduplique, et une
// machine tombée pendant que le serveur était éteint est vue au premier
// passage.
func (s *Service) CheckLost(ctx context.Context) error {
	if s.alerter == nil {
		return nil
	}
	statuses, err := s.List(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, status := range statuses {
		// Sans agent actif, rien à perdre : la machine attend son agent, ou
		// l'opérateur l'a révoqué.
		if !status.Agent.IsActive() {
			continue
		}
		if Observed(status, now) {
			// Un flux resté ouvert pendant que les signaux manquaient : la
			// machine revient sans se reconnecter, l'alerte ne se résoudrait
			// pas à la connexion.
			s.alerter.MachineBack(ctx, status.ID)
			continue
		}
		s.alerter.MachineLost(ctx, status.Machine)
	}
	return nil
}

// Watch est la boucle de fond : les machines perdues, toutes les 15 s.
func (s *Service) Watch(ctx context.Context) {
	ticker := time.NewTicker(lostCheckPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.CheckLost(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error("check lost machines", "error", err)
			}
		}
	}
}

// Enroll vérifie ce que l'agent envoie puis laisse la base consommer le jeton
// et écrire la machine d'un seul coup.
func (s *Service) Enroll(ctx context.Context, request Enrollment) (Machine, error) {
	if err := ValidateID(request.MachineID); err != nil {
		return Machine{}, err
	}
	if len(request.PublicKey) != ed25519.PublicKeySize {
		return Machine{}, ErrBadKey
	}
	// La moitié publique X25519 a la taille d'une clé, ou manque (un agent
	// d'avant) ; jugée avant le jeton, qu'une clé mal formée ne brûle pas.
	if len(request.SealPublicKey) != 0 && len(request.SealPublicKey) != SealKeySize {
		return Machine{}, ErrBadKey
	}
	// Avant le jeton : un champ refusé ne brûle pas la ligne de l'opérateur.
	said := Reported{Hostname: request.Hostname, System: request.OS, Arch: request.Arch, Version: request.AgentVersion}
	if RefusedFields(said) != nil {
		return Machine{}, ErrBadField
	}
	agentID, err := NewAgentID()
	if err != nil {
		return Machine{}, fmt.Errorf("generate agent id: %w", err)
	}
	now := s.now()
	candidate := Machine{
		ID:        s.machineIDFor(request),
		Hostname:  request.Hostname,
		Address:   request.Address,
		OS:        request.OS,
		Arch:      request.Arch,
		CreatedAt: now,
	}
	agent := Agent{ID: agentID, PublicKey: request.PublicKey, SealPublicKey: request.SealPublicKey, Version: request.AgentVersion, EnrolledAt: now}
	machine, err := s.store.Enroll(ctx, ident.HashToken(request.Token), candidate, agent, now)
	if errors.Is(err, ErrTokenExpired) || errors.Is(err, ErrTokenConsumed) {
		s.noteRefusedEnrollment(ctx, request.Token, err)
		return Machine{}, err
	}
	if err != nil {
		return Machine{}, err
	}
	// Un ré-enrôlement révoque l'agent d'avant : son flux ne vaut plus rien.
	s.sessions.Close(machine.ID)
	s.logger.Info("agent enrolled", "machine_id", machine.ID, "agent_id", machine.Agent.ID, "name", machine.Name)
	s.auditor.Record(ctx, agentEvent(audit.AgentEnroll, machine))
	s.changed(machine.ID)
	return machine, nil
}

// archive garde la machine et coupe son agent : il est refusé à sa prochaine
// preuve, son flux est coupé, les jetons de ré-enrôlement en attente sont
// annulés. Son historique, ses conteneurs et ses services restent ; ré-enrôler
// installe un nouvel agent et la sort de l'archive. Plus d'agent attendu, donc
// plus de machine perdue : son alerte se résout.
func (s *Service) archive(ctx context.Context, machine Machine) error {
	now := s.now()
	revokedID, err := s.store.RevokeAgent(ctx, machine.ID, now)
	if err != nil {
		return err
	}
	s.sessions.Close(machine.ID)
	machine.Agent.ID, machine.Agent.RevokedAt = revokedID, now
	s.logger.Info("agent revoked", "machine_id", machine.ID, "agent_id", revokedID, "name", machine.Name)
	s.auditor.Record(ctx, agentEvent(audit.AgentRevoke, machine))
	if s.alerter != nil {
		s.alerter.MachineBack(ctx, machine.ID)
	}
	s.changed(machine.ID)
	return nil
}

// Ce que l'agent présente pour ouvrir son flux : l'aléa qu'il a tiré,
// l'horodatage et sa signature des deux, liés à la machine.
type Proof struct {
	MachineID string
	Nonce     []byte
	Timestamp int64
	Signature []byte
}

// Authenticate vérifie la preuve (protocole 2) : horloge dans la tolérance,
// signature de la clé de l'agent sur (aléa, machine, horodatage), couple
// (machine, aléa) jamais servi. Le couple n'est retenu qu'une fois la
// signature vérifiée : qui n'a pas la clé ne remplit rien. Un agent révoqué
// qui prouve sa clé apprend qu'il l'est (ErrAgentRevoked) ; sans sa clé, il
// n'apprend rien de plus qu'un autre.
func (s *Service) Authenticate(ctx context.Context, proof Proof) (Machine, error) {
	now := s.now()
	skew := now.Sub(time.Unix(proof.Timestamp, 0))
	if skew > clocksync.AgentClockTolerance || skew < -clocksync.AgentClockTolerance {
		return Machine{}, ErrClockSkew
	}
	payload, err := SignedPayload(proof.Nonce, proof.MachineID, proof.Timestamp)
	if err != nil {
		return Machine{}, err
	}
	machine, err := s.store.GetMachine(ctx, proof.MachineID)
	if err != nil {
		return Machine{}, err
	}
	if !machine.Agent.Exists() {
		return Machine{}, ErrNotFound
	}
	if !Verify(machine.Agent.PublicKey, payload, proof.Signature) {
		return Machine{}, ErrBadSignature
	}
	if !s.nonces.remember(proof.MachineID, proof.Nonce, now) {
		return Machine{}, ErrReplayed
	}
	if machine.Agent.IsRevoked() {
		return Machine{}, ErrAgentRevoked
	}
	return machine, nil
}

// Connect ouvre la session d'une machine authentifiée et note sa venue :
// l'adresse sur la machine, la version, les droits, le compte et les droits
// indisponibles sur son agent. Un texte illisible n'est pas gardé, le flux
// s'ouvre quand même. Le protocole de l'agent ne va qu'à la session : il ne
// vaut que pour ce flux.
func (s *Service) Connect(ctx context.Context, authenticated Machine, address, agentVersion, capabilities, account, unavailable, protocol string) (*Session, error) {
	machineID := authenticated.ID
	now := s.now()
	version, err := s.acceptedVersion(ctx, authenticated, agentVersion)
	if err != nil {
		return nil, err
	}
	connection := Connection{
		MachineID: machineID, AgentID: authenticated.Agent.ID,
		Address: address, Version: version, At: now,
	}
	if capabilities != "" {
		reported, err := agentpolicy.ParsePolicyRights(capabilities)
		if err != nil {
			s.logger.Warn("agent capabilities unreadable", "machine_id", machineID, "error", err)
		}
		connection.Capabilities = reported
	}
	s.readAgentAccount(&connection, account, unavailable)
	if err := s.store.RecordConnection(ctx, connection); err != nil {
		return nil, fmt.Errorf("record connection: %w", err)
	}
	session, err := s.sessions.Open(machineID, authenticated.Agent.ID, protocol, now)
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	// Une révocation (ou un retrait) arrivée entre l'authentification et
	// l'ouverture n'a trouvé aucune session à fermer : relire l'agent une fois
	// la session ouverte, pour qu'une révocation ne laisse jamais un flux vivant.
	if err := s.refuseIfRevoked(ctx, authenticated); err != nil {
		return nil, err
	}
	s.logger.Info("machine connected", "machine_id", machineID, "address", address)
	if s.alerter != nil {
		s.alerter.MachineBack(ctx, machineID)
	}
	s.changed(machineID)
	return session, nil
}

// acceptedVersion rend la version que l'agent dit, ou celle d'avant si le texte
// est refusé : le refus est noté, le flux s'ouvre quand même.
func (s *Service) acceptedVersion(ctx context.Context, authenticated Machine, said string) (string, error) {
	// Un agent qui ne dit rien n'annonce pas de valeur valable : un refus gardé
	// le reste.
	if said == "" {
		return said, nil
	}
	refused := !isReportedText(said)
	if err := s.noteRefusal(ctx, authenticated.ID, ReportFieldVersion, refused); err != nil {
		return "", err
	}
	if refused {
		s.logger.Warn("agent version refused", "machine_id", authenticated.ID)
		return authenticated.Agent.Version, nil
	}
	return said, nil
}

// refuseIfRevoked ferme la session qui vient de s'ouvrir si son agent n'est
// plus celui de la machine, ou a été révoqué depuis son authentification.
func (s *Service) refuseIfRevoked(ctx context.Context, authenticated Machine) error {
	current, err := s.store.GetMachine(ctx, authenticated.ID)
	if err == nil && current.Agent.Exists() && !current.Agent.IsRevoked() && current.Agent.ID == authenticated.Agent.ID {
		return nil
	}
	s.sessions.Close(authenticated.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("reread machine: %w", err)
	}
	return ErrAgentRevoked
}

// readAgentAccount lit le compte et les droits indisponibles que l'agent dit.
// Le texte vient d'un pair : un compte ou un en-tête illisible n'est pas
// gardé (le compte reste celui d'avant, les raisons s'effacent), le flux
// s'ouvre quand même.
func (s *Service) readAgentAccount(connection *Connection, account, unavailable string) {
	if account != "" {
		if parsed, ok := ParseAccount(account); ok {
			connection.Account = &parsed
		} else {
			s.logger.Warn("agent account unreadable", "machine_id", connection.MachineID)
		}
	}
	reasons, err := ParseUnavailable(unavailable)
	if err != nil {
		s.logger.Warn("agent unavailable rights unreadable", "machine_id", connection.MachineID, "error", err)
	}
	connection.Unavailable = reasons
}

// NoteServerKey garde l'empreinte de la clé du serveur que l'agent dit avoir
// épinglée, redite à chaque ouverture de flux : la fiche montre un agent qui
// ne vérifierait pas les ordres de ce serveur. Une forme qui n'est pas une
// empreinte, ou rien, s'écrit vide.
func (s *Service) NoteServerKey(ctx context.Context, agentID, fingerprint string) error {
	if !ident.IsKeyFingerprint(fingerprint) {
		fingerprint = ""
	}
	return s.store.RecordServerKey(ctx, agentID, fingerprint)
}

// NoteProtocol garde le protocole que l'agent annonce à chaque ouverture du
// flux : « secrets rotate-server-key » le lit pour refuser une rotation qu'un
// agent plus ancien ne suivrait pas. Ce qui n'est pas un numéro court
// s'écrit vide, compté en retard.
func (s *Service) NoteProtocol(ctx context.Context, agentID, protocol string) error {
	if !isShortNumber(protocol) {
		protocol = ""
	}
	return s.store.RecordProtocol(ctx, agentID, protocol)
}

// isShortNumber : un à trois chiffres, sans zéro en tête (un protocole, le
// numéro d'un genre annoncé).
func isShortNumber(text string) bool {
	if len(text) == 0 || len(text) > 3 || text[0] == '0' {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// NoteOrderKinds garde les genres que l'agent annonce à chaque ouverture du
// flux (R-B2-8) : le serveur ne lui signe que ceux-là. Rien (un agent du
// protocole 2) ou une annonce illisible s'écrivent vides : aucun genre
// annoncé.
func (s *Service) NoteOrderKinds(ctx context.Context, agentID, announced string) error {
	var kinds OrderKinds
	if announced != "" {
		parsed, err := ParseOrderKinds(announced)
		if err != nil {
			s.logger.Warn("agent order kinds unreadable", "agent_id", agentID, "error", err)
		}
		kinds = parsed
	}
	return s.store.RecordOrderKinds(ctx, agentID, kinds)
}

// NoteRootDir garde la racine des services que l'agent dit avoir dans son
// fichier, redite à l'ouverture du flux : c'est là que le plan d'un
// déploiement montre le dossier. Un agent plus vieux ne la dit pas, et un
// chemin qui n'en est pas un n'est pas gardé : on reste sur ce que la base
// avait.
func (s *Service) NoteRootDir(ctx context.Context, agentID, root string) error {
	if root == "" {
		return nil
	}
	if !agentpolicy.ValidCapabilityPath(root) {
		s.logger.Warn("agent root unreadable", "agent_id", agentID)
		return nil
	}
	return s.store.RecordRootDir(ctx, agentID, root)
}

// maxRollbackVersion borne ce qu'un agent dit de son retour arrière : un
// entier court, jamais un texte long.
const maxRollbackVersion = 1000

// rollbackVersionOf lit la version de retour arrière qu'un agent rapporte :
// un petit entier positif, sinon 0 (« ne sait pas revenir »). La seule
// définition, pour le retour de l'agent comme pour celui d'un service.
func rollbackVersionOf(reported string) int {
	version, err := strconv.Atoi(reported)
	if err != nil || version < 1 || version > maxRollbackVersion {
		return 0
	}
	return version
}

// NoteRollbackVersion garde la version du retour arrière que l'agent dit
// savoir faire, redite à chaque ouverture du flux. Rien, ou un texte qui n'est
// pas un petit entier positif, vaut 0 : l'agent ne sait pas revenir en arrière
// (aucune mise à jour ne lui sera envoyée).
func (s *Service) NoteRollbackVersion(ctx context.Context, agentID, reported string) error {
	return s.store.RecordRollbackVersion(ctx, agentID, rollbackVersionOf(reported))
}

// NoteServiceRollbackVersion garde la version du retour arrière d'un service
// que l'agent dit savoir faire, comme NoteRollbackVersion : rien, ou autre
// chose qu'un petit entier positif, vaut 0.
func (s *Service) NoteServiceRollbackVersion(ctx context.Context, agentID, reported string) error {
	return s.store.RecordServiceRollbackVersion(ctx, agentID, rollbackVersionOf(reported))
}

// NoteAnchors garde les ancres de confiance locales que l'agent dit tenir,
// redites à chaque ouverture du flux. Rien (un agent d'avant) n'écrit rien :
// le serveur ne juge alors aucun ordre par les ancres. Un texte qui ne se lit
// pas est ignoré en entier, comme des droits illisibles.
func (s *Service) NoteAnchors(ctx context.Context, agentID, reported string) error {
	if _, err := anchor.Parse(reported); err != nil {
		s.logger.Warn("agent anchors unreadable", "agent_id", agentID, "error", err)
		reported = ""
	}
	return s.store.RecordAnchors(ctx, agentID, reported)
}

// NotePolicy garde d'où l'agent dit tenir ses droits, l'empreinte de sa
// politique et la raison de son refus, redites à chaque ouverture du flux :
// la fiche montre une machine dont la politique est refusée (observe seul),
// et pourquoi. Une source inconnue ou une empreinte qui n'en a pas la forme
// s'écrivent vides ; une raison hors de l'ensemble fermé, ou hors de la
// source refused, aussi (agentpolicy.ParseRefusal).
func (s *Service) NotePolicy(ctx context.Context, agentID, source, digest, refusal string) error {
	if !slices.Contains(agentpolicy.Sources(), source) {
		source = ""
	}
	if !agentpolicy.IsDigest(digest) {
		digest = ""
	}
	var refused agentpolicy.Refusal
	if source == agentpolicy.SourceRefused {
		refused = agentpolicy.ParseRefusal(refusal)
	}
	return s.store.RecordPolicy(ctx, agentID, source, digest, refused)
}

// NoteRightsUntil garde l'échéance de chaque droit que l'agent rapporte,
// redite à chaque ouverture du flux : le pré-jugement d'un ordre la lit. Un
// texte illisible s'écrit vide : l'agent jugera, lui.
func (s *Service) NoteRightsUntil(ctx context.Context, agentID, until string) error {
	parsed, err := agentpolicy.ParseRightsUntil(until)
	if err != nil {
		s.logger.Warn("agent rights until unreadable", "agent_id", agentID, "error", err)
		parsed = nil
	}
	return s.store.RecordRightsUntil(ctx, agentID, parsed)
}

// NoteRootEquivalent garde ce que l'agent dit valoir sur sa machine (root, le
// groupe docker, terminal.host : R-A3-12), redit à chaque ouverture du flux.
// Absent ou illisible : faux, ce qu'un agent d'avant ne dit pas.
func (s *Service) NoteRootEquivalent(ctx context.Context, agentID, reported string) error {
	rootEquivalent, err := strconv.ParseBool(reported)
	if err != nil && reported != "" {
		s.logger.Warn("agent root equivalence unreadable", "agent_id", agentID, "reported", reported)
	}
	return s.store.RecordRootEquivalent(ctx, agentID, err == nil && rootEquivalent)
}

// SetUpdateLast pose ou retire « à mettre à jour en dernier » : la machine
// porte le chemin des ordres. Réservé à l'opérateur, par la route que les
// jetons n'ouvrent pas.
func (s *Service) SetUpdateLast(ctx context.Context, machineID string, updateLast bool) (Machine, error) {
	target, err := s.store.GetMachine(ctx, machineID)
	if err != nil {
		return Machine{}, err
	}
	if target.UpdateLast == updateLast {
		return target, nil
	}
	if err := s.store.SetUpdateLast(ctx, machineID, updateLast); err != nil {
		return Machine{}, err
	}
	target.UpdateLast = updateLast
	s.auditor.Record(ctx, audit.Event{
		Action: audit.MachineUpdateLast, ObjectID: target.ID, ObjectName: target.Name,
		Details: audit.Details{"update_last": strconv.FormatBool(updateLast)},
	})
	s.changed(machineID)
	return target, nil
}

// SetRole change le rôle de la machine. Il ne touche ni aux droits de
// l'agent ni à ses objets : il change les modules que la machine porte. Les
// droits que le nouveau rôle préréglerait, c'est le ré-enrôlement qui les
// donne. Réservé à l'opérateur, comme SetUpdateLast.
func (s *Service) SetRole(ctx context.Context, machineID string, role Role) (Machine, error) {
	if !slices.Contains(Roles(), role) {
		return Machine{}, ErrRoleUnknown
	}
	target, err := s.store.GetMachine(ctx, machineID)
	if err != nil {
		return Machine{}, err
	}
	if target.Role == role {
		return target, nil
	}
	if err := s.store.SetRole(ctx, machineID, role); err != nil {
		return Machine{}, err
	}
	previous := target.Role
	target.Role = role
	s.auditor.Record(ctx, audit.Event{
		Action: audit.MachineRole, ObjectID: target.ID, ObjectName: target.Name,
		Details: audit.Details{"role": string(role), "previous": string(previous)},
	})
	s.changed(machineID)
	return target, nil
}

// SetBaseDomain pose, change ou retire (vide) le domaine de base de la
// machine. Redire la même valeur n'écrit rien ; l'audit garde l'ancienne, qui
// défait le geste.
func (s *Service) SetBaseDomain(ctx context.Context, machineID, raw string) (Machine, error) {
	return s.setDomainName(ctx, machineID, raw, domainName{
		parse: ParseBaseDomain, of: func(m *Machine) *string { return &m.BaseDomain },
		write: s.store.SetBaseDomain, action: audit.MachineBaseDomain, detail: "base_domain",
	})
}

// SetPublicName pose, change ou retire (vide) le nom public de la machine,
// comme SetBaseDomain ; plusieurs machines peuvent porter le même.
func (s *Service) SetPublicName(ctx context.Context, machineID, raw string) (Machine, error) {
	return s.setDomainName(ctx, machineID, raw, domainName{
		parse: ParsePublicName, of: func(m *Machine) *string { return &m.PublicName },
		write: s.store.SetPublicName, action: audit.MachinePublicName, detail: "public_name",
	})
}

// domainName est ce qui distingue les deux noms DNS d'une machine : leur
// forme, leur champ, leur écriture et leur ligne d'audit.
type domainName struct {
	parse  func(raw string) (string, error)
	of     func(m *Machine) *string
	write  func(ctx context.Context, machineID, value string) error
	action audit.Action
	detail string
}

func (s *Service) setDomainName(ctx context.Context, machineID, raw string, name domainName) (Machine, error) {
	value, err := name.parse(raw)
	if err != nil {
		return Machine{}, err
	}
	target, err := s.store.GetMachine(ctx, machineID)
	if err != nil {
		return Machine{}, err
	}
	current := name.of(&target)
	if *current == value {
		return target, nil
	}
	if err := name.write(ctx, machineID, value); err != nil {
		return Machine{}, err
	}
	previous := *current
	*current = value
	s.auditor.Record(ctx, audit.Event{
		Action: name.action, ObjectID: target.ID, ObjectName: target.Name,
		Details: audit.Details{name.detail: value, "previous": previous},
	})
	s.changed(machineID)
	return target, nil
}

// maxHostChain borne la remontée des hôtes désignés : une chaîne plus longue
// est une boucle qu'on n'a pas su voir.
const maxHostChain = 16

// SetPlacement corrige où tourne la machine : son type, et l'hôte qui la porte.
// L'hôte est une autre machine ; il ne peut pas être porté par elle, de près
// ou de loin. Vides, les deux champs retirent la correction. Réservé à
// l'opérateur, comme SetRole.
func (s *Service) SetPlacement(ctx context.Context, machineID string, kindOverride Kind, hostOverride string) (Machine, error) {
	if kindOverride != "" && !slices.Contains(Kinds(), kindOverride) {
		return Machine{}, ErrKindUnknown
	}
	target, err := s.store.GetMachine(ctx, machineID)
	if err != nil {
		return Machine{}, err
	}
	if err := s.checkHost(ctx, machineID, hostOverride); err != nil {
		return Machine{}, err
	}
	if target.KindOverride == kindOverride && target.HostOverride == hostOverride {
		return target, nil
	}
	if err := s.store.SetPlacement(ctx, machineID, kindOverride, hostOverride); err != nil {
		return Machine{}, err
	}
	previous := target
	target.KindOverride, target.HostOverride = kindOverride, hostOverride
	s.auditor.Record(ctx, audit.Event{
		Action: audit.MachinePlacement, ObjectID: target.ID, ObjectName: target.Name,
		Details: audit.Details{
			"kind": string(kindOverride), "host": hostOverride,
			"previous_kind": string(previous.KindOverride), "previous_host": previous.HostOverride,
		},
	})
	s.changed(machineID)
	return target, nil
}

// checkHost refuse un hôte inconnu, la machine elle-même, ou une machine qu'elle
// porte déjà : la remontée des hôtes désignés ne revient jamais à elle.
func (s *Service) checkHost(ctx context.Context, machineID, hostID string) error {
	for range maxHostChain {
		if hostID == "" {
			return nil
		}
		if hostID == machineID {
			return ErrHostInvalid
		}
		host, err := s.store.GetMachine(ctx, hostID)
		if errors.Is(err, ErrNotFound) {
			return ErrHostInvalid
		}
		if err != nil {
			return err
		}
		hostID = host.HostOverride
	}
	return ErrHostInvalid
}

// RecordHost garde ce que l'agent rapporte de l'endroit où tourne sa machine :
// son type et ses disques. Un rapport hors bornes est refusé en entier. Rien
// n'est journalisé à l'audit : c'est une lecture de l'agent, qui ne change
// aucun réglage.
func (s *Service) RecordHost(ctx context.Context, machineID string, report hostinfo.Report) error {
	if err := report.Validate(); err != nil {
		return err
	}
	changed, err := s.store.ReplaceHostReport(ctx, machineID, KindOfVirt(report.Virt), report)
	if err != nil {
		return err
	}
	if changed {
		s.changed(machineID)
	}
	return nil
}

// MaxSystemLength borne ce qu'un agent dit de son système.
const MaxSystemLength = 120

// NoteSystem tient à jour le système d'une machine, dit par son agent à
// l'ouverture du flux. Un agent plus vieux ne le dit pas, et un texte qui
// ne ressemble pas à un nom de système n'est pas gardé : on reste sur ce
// que l'enrôlement a noté ; le refus d'un texte dit mais mauvais est noté.
func (s *Service) NoteSystem(ctx context.Context, machineID, system string) error {
	if system == "" {
		return nil
	}
	refused := !IsSystemName(system)
	if err := s.noteRefusal(ctx, machineID, ReportFieldSystem, refused); err != nil {
		return err
	}
	if refused {
		return nil
	}
	return s.store.RecordSystem(ctx, machineID, system)
}

// IsSystemName : du texte ASCII imprimable, sur une ligne, de longueur
// bornée. C'est aussi ce qui passe dans un en-tête : l'agent n'envoie rien
// d'autre.
func IsSystemName(system string) bool {
	if system == "" || len(system) > MaxSystemLength {
		return false
	}
	for _, character := range system {
		if character < ' ' || character > '~' {
			return false
		}
	}
	return true
}

// Systems rend le système de chaque machine, tel que son agent le nomme.
func (s *Service) Systems(ctx context.Context) ([]string, error) {
	machines, err := s.store.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	systems := make([]string, 0, len(machines))
	for _, machine := range machines {
		systems = append(systems, machine.OS)
	}
	return systems, nil
}

// Disconnect libère la session quand son flux se termine.
func (s *Service) Disconnect(session *Session) {
	s.sessions.Release(session)
	s.logger.Info("machine disconnected", "machine_id", session.MachineID)
	s.changed(session.MachineID)
}

// Signal note qu'une machine dont le flux est ouvert vient de donner signe
// de vie, et rend son identifiant : ce que le signal porte avec lui, les
// échantillons de ressources, s'écrit à ce nom. Il ne publie rien : un
// signal n'arrive que sur un flux ouvert, la machine est déjà en ligne et
// Connect l'a dit, avec son système et sa version ; seul le dernier signal
// bouge, et l'écran n'en a pas besoin en direct.
func (s *Service) Signal(ctx context.Context, sessionToken string) (string, error) {
	session, ok := s.sessions.Lookup(sessionToken)
	if !ok {
		return "", ErrNotConnected
	}
	if err := s.store.TouchAgent(ctx, session.AgentID, s.now()); err != nil {
		return "", err
	}
	return session.MachineID, nil
}

// SessionMachine rend la machine d'une session ouverte, sans rien écrire
// ni publier : un lot de journaux n'est pas un signe de vie, le signal des
// 30 s s'en charge.
func (s *Service) SessionMachine(sessionToken string) (string, error) {
	session, ok := s.sessions.Lookup(sessionToken)
	if !ok {
		return "", ErrNotConnected
	}
	return session.MachineID, nil
}

// Push pousse un événement à l'agent d'une machine par son flux ouvert.
func (s *Service) Push(machineID string, event StreamEvent) error {
	return s.sessions.Push(machineID, event)
}

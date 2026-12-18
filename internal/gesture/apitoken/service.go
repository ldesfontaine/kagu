package apitoken

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// Ce que le service attend du store.
type Store interface {
	InsertAPIToken(ctx context.Context, token Token) error
	GetAPIToken(ctx context.Context, hash string) (Token, error)
	ListAPITokens(ctx context.Context) ([]Token, error)
	TouchAPIToken(ctx context.Context, id string, at time.Time) error
	DeleteAPIToken(ctx context.Context, id string) error
	DeleteAllAPITokens(ctx context.Context, now time.Time) ([]Revoked, error)
	PurgeExpiredAPITokens(ctx context.Context, before time.Time) error
	// MachineExists juge les machines d'une portée.
	MachineExists(ctx context.Context, id string) (bool, error)
	// EnvironmentState juge les environnements d'une portée.
	EnvironmentState(ctx context.Context, id string) (EnvironmentState, error)
	// ServiceState juge les services d'une portée.
	ServiceState(ctx context.Context, id string) (ServiceState, error)
	// UpdateAPITokenReach remplace la portée du jeton.
	UpdateAPITokenReach(ctx context.Context, id string, reach Reach) error
}

// EnvironmentState dit si un environnement existe et s'il est rangé dans le
// socle, que nul jeton ne reçoit (R-A4-14).
type EnvironmentState struct {
	Exists    bool
	InTheBase bool
}

// ServiceState dit si un service déclaré existe, où il est rangé (vide s'il
// n'est rangé nulle part) et s'il tient la porte, que nul jeton ne reçoit
// (R-A4-14) : le store le juge par directory.ServiceDefinition.HoldsTheDoor.
type ServiceState struct {
	Exists        bool
	EnvironmentID string
	HoldsTheDoor  bool
}

type Service struct {
	store   Store
	auditor *audit.Recorder
	logger  *slog.Logger
	now     func() time.Time
	// creating tient compter-puis-insérer d'un seul tenant : deux créations
	// simultanées ne passent pas toutes deux sur la dernière place.
	creating sync.Mutex
	// reads compte les lectures tracées de l'heure (R-A4-18) ; readsMu le tient.
	readsMu sync.Mutex
	reads   map[readKey]*readCount
}

func New(store Store, logger *slog.Logger) *Service {
	return &Service{store: store, logger: logger, now: time.Now, reads: map[readKey]*readCount{}}
}

func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

// SetAuditor branche le journal d'audit ; nil est toléré.
func (s *Service) SetAuditor(auditor *audit.Recorder) {
	s.auditor = auditor
}

// Create tire un jeton de la portée et de la durée demandées, rendu en
// clair une fois.
func (s *Service) Create(ctx context.Context, request Request) (string, Token, error) {
	if err := ValidateName(request.Name); err != nil {
		return "", Token{}, err
	}
	if err := ValidateClient(request.Client); err != nil {
		return "", Token{}, err
	}
	scope, err := scopeOf(request.Scope)
	if err != nil {
		return "", Token{}, err
	}
	usage, err := usageOf(request.Usage)
	if err != nil {
		return "", Token{}, err
	}
	verbs, err := verbsOf(scope, request.Verbs)
	if err != nil {
		return "", Token{}, err
	}
	reach, err := s.reachOf(ctx, scope, request.Reach)
	if err != nil {
		return "", Token{}, err
	}
	if usage == UsageCI {
		if err := judgeCIShape(scope, verbs, reach); err != nil {
			return "", Token{}, err
		}
	}
	now := s.now()
	expiresAt, err := expiryOf(request.Days, now)
	if err != nil {
		return "", Token{}, err
	}
	secret, err := newSecret()
	if err != nil {
		return "", Token{}, fmt.Errorf("generate api token: %w", err)
	}
	token := Token{
		ID: secret.id, Hash: secret.hash, Prefix: secret.prefix, Scope: scope, Usage: usage,
		Name: strings.TrimSpace(request.Name), Client: strings.TrimSpace(request.Client), CreatedAt: now, ExpiresAt: expiresAt,
		Verbs: verbs, Reach: reach,
	}
	if err := s.insertUnderCeiling(ctx, token); err != nil {
		return "", Token{}, err
	}
	s.logger.Info("api token created", "token_id", token.ID, "name", token.Name, "scope", string(scope), "usage", string(usage), "verbs", strings.Join(verbs, ","), "reach", reachSummary(reach), "expires_at", expiresAt)
	s.auditor.Record(ctx, createEvent(token))
	return secret.cleartext, token, nil
}

func (s *Service) insertUnderCeiling(ctx context.Context, token Token) error {
	s.creating.Lock()
	defer s.creating.Unlock()
	existing, err := s.List(ctx)
	if err != nil {
		return err
	}
	if len(existing) >= MaxTokens {
		return ErrTooMany
	}
	// Deux jetons vivants au même nom ne se distinguent plus à l'audit.
	if slices.ContainsFunc(existing, func(other Token) bool { return strings.EqualFold(other.Name, token.Name) }) {
		return ErrNameTaken
	}
	return s.store.InsertAPIToken(ctx, token)
}

// List rend les jetons vivants, les plus récents d'abord. Un jeton échu que
// la purge n'a pas encore effacé n'y figure plus.
func (s *Service) List(ctx context.Context) ([]Token, error) {
	tokens, err := s.store.ListAPITokens(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	return slices.DeleteFunc(tokens, func(token Token) bool { return token.IsExpired(now) }), nil
}

// SetReach remplace la portée d'un jeton vivant. La nouvelle liste vaut
// tout de suite : le jeton est relu à chaque requête.
func (s *Service) SetReach(ctx context.Context, id string, requested Reach) (Token, error) {
	tokens, err := s.List(ctx)
	if err != nil {
		return Token{}, err
	}
	index := slices.IndexFunc(tokens, func(token Token) bool { return token.ID == id })
	if index < 0 {
		return Token{}, ErrNotFound
	}
	token := tokens[index]
	reach, err := s.reachOf(ctx, token.Scope, requested)
	if err != nil {
		return Token{}, err
	}
	// Un jeton de CI garde sa forme à tout changement de portée (R-D8-4).
	if token.Usage == UsageCI {
		if err := judgeCIShape(token.Scope, token.Verbs, reach); err != nil {
			return Token{}, err
		}
	}
	if err := s.store.UpdateAPITokenReach(ctx, id, reach); err != nil {
		return Token{}, err
	}
	token.Reach = reach
	s.logger.Info("api token reach changed", "token_id", id, "reach", reachSummary(reach))
	s.auditor.Record(ctx, audit.Event{
		Action: audit.APITokenUpdate, ObjectID: token.ID, ObjectName: token.Name,
		Details: audit.Details{"reach": reachSummary(reach)},
	})
	return token, nil
}

// Revoke efface le jeton : présenté ensuite, il est inconnu, comme un faux.
func (s *Service) Revoke(ctx context.Context, id string) error {
	if err := s.store.DeleteAPIToken(ctx, id); err != nil {
		return err
	}
	s.logger.Info("api token revoked", "token_id", id)
	s.auditor.Record(ctx, audit.Event{Action: audit.APITokenRevoke, ObjectID: id})
	return nil
}

// Revoked est un jeton que RevokeAll vient d'effacer : de quoi nommer sa
// ligne d'audit, car il n'existe plus pour être relu.
type Revoked struct {
	ID   string
	Name string
}

// RevokeAll efface tous les jetons et dit combien. Un compte créé ou
// recréé n'a pas à hériter des jetons de l'époque d'avant. Chaque jeton a sa
// ligne d'audit, comme à Revoke, puis une ligne dit le total : le journal
// montre ce que chacun a fait et que tous sont partis d'un coup.
func (s *Service) RevokeAll(ctx context.Context) (int, error) {
	revoked, err := s.store.DeleteAllAPITokens(ctx, s.now())
	if err != nil {
		return 0, err
	}
	s.logger.Warn("api tokens revoked", "api_tokens", len(revoked))
	for _, token := range revoked {
		s.auditor.Record(ctx, audit.Event{
			Action: audit.APITokenRevoke, ObjectID: token.ID, ObjectName: token.Name,
			Details: audit.Details{"bulk": "true"},
		})
	}
	s.auditor.Record(ctx, audit.Event{
		Action:  audit.APITokenRevoke,
		Details: audit.Details{"all": "true", "api_tokens": strconv.Itoa(len(revoked))},
	})
	return len(revoked), nil
}

// Verify accepte un jeton vivant et note son usage, au plus une fois par
// minute : un client peut enchaîner les lectures.
func (s *Service) Verify(ctx context.Context, bearer string) (Token, error) {
	token, err := s.store.GetAPIToken(ctx, ident.HashToken(bearer))
	if errors.Is(err, ErrNotFound) {
		return Token{}, ErrInvalid
	}
	if err != nil {
		return Token{}, err
	}
	now := s.now()
	if token.IsExpired(now) {
		return Token{}, ErrInvalid
	}
	if token.LastUsedAt.IsZero() || now.Sub(token.LastUsedAt) >= time.Minute {
		if err := s.store.TouchAPIToken(ctx, token.ID, now); err != nil {
			return Token{}, err
		}
		token.LastUsedAt = now
	}
	return token, nil
}

// Purge efface les jetons échus.
func (s *Service) Purge(ctx context.Context) error {
	return s.store.PurgeExpiredAPITokens(ctx, s.now())
}

// Watch purge à cadence fixe, écrit les lectures comptées à chaque heure
// pleine, puis une dernière fois à l'arrêt : un arrêt propre ne perd aucun
// compte.
func (s *Service) Watch(ctx context.Context) {
	purge := time.NewTicker(PurgeEvery)
	defer purge.Stop()
	flush := time.NewTimer(untilNextHour(s.now()))
	defer flush.Stop()
	for {
		select {
		case <-ctx.Done():
			s.FlushReads(ctx)
			return
		case <-purge.C:
			if err := s.Purge(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error("purge api tokens", "error", err)
			}
		case <-flush.C:
			s.FlushReads(ctx)
			flush.Reset(untilNextHour(s.now()))
		}
	}
}

// createEvent dit le nom, la portée et l'échéance ; ni le jeton ni son
// préfixe.
func createEvent(created Token) audit.Event {
	expires := created.ExpiresAt.UTC().Format(time.RFC3339)
	return audit.Event{
		Action: audit.APITokenCreate, ObjectID: created.ID, ObjectName: created.Name,
		Details: audit.Details{"client": created.Client, "scope": string(created.Scope), "usage": string(created.Usage), "verbs": strings.Join(created.Verbs, ","), "reach": reachSummary(created.Reach), "expires_at": expires},
	}
}

// RecordDenied journalise un jeton qui a tenté un verbe qu'il ne porte pas :
// un agent essaie ce qu'il n'a pas le droit de faire, l'opérateur doit le
// voir. Le verbe tenté est un identifiant du registre, jamais ce que le
// client a écrit.
func (s *Service) RecordDenied(ctx context.Context, token Token, verbID string) {
	s.logger.Warn("api token verb refused", "token_id", token.ID, "verb", verbID)
	s.auditor.Record(ctx, audit.Event{
		Action: audit.APITokenDeny, ObjectID: token.ID, ObjectName: token.Name,
		Details: audit.Details{"verb": verbID},
	})
}

// reachSummary dit la portée en une ligne pour le journal : « machines=a,b
// guests=200 environments=all services=all », « all » pour ce qui n'est pas
// limité, « none » pour une liste vide.
func reachSummary(reach Reach) string {
	guests := make([]string, len(reach.Guests))
	for i, vmid := range reach.Guests {
		guests[i] = strconv.Itoa(vmid)
	}
	return "machines=" + listSummary(reach.OnlyMachines, reach.Machines) +
		" guests=" + listSummary(reach.OnlyGuests, guests) +
		" environments=" + listSummary(reach.OnlyEnvironment, reach.Environments) +
		" services=" + listSummary(reach.OnlyServices, reach.Services)
}

func listSummary(limited bool, items []string) string {
	if !limited {
		return "all"
	}
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ",")
}

// OutOfScope est ce qu'un refus de portée dit à l'audit : la machine et
// l'invité en cause, ou, quand aucune machine ne l'est, l'objet visé (un
// environnement, un projet, un service). Chaque champ est borné par
// l'appelant ; vmid est zéro quand le geste ne vise aucun invité.
type OutOfScope struct {
	MachineID string
	VMID      int
	ObjectID  string
}

// RecordOutOfScope journalise un jeton qui a visé hors de sa portée : une
// machine ou un invité, ou un environnement ou un service (ARB-12).
func (s *Service) RecordOutOfScope(ctx context.Context, token Token, verbID string, refused OutOfScope) {
	s.logger.Warn("api token out of scope", "token_id", token.ID, "verb", verbID, "machine_id", refused.MachineID, "guest", refused.VMID, "object_id", refused.ObjectID)
	details := audit.Details{"verb": verbID, "reason": "out_of_scope", "machine": refused.MachineID}
	if refused.VMID != 0 {
		details["guest"] = strconv.Itoa(refused.VMID)
	}
	if refused.MachineID == "" {
		details["object"] = refused.ObjectID
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.APITokenDeny, ObjectID: token.ID, ObjectName: token.Name, Details: details,
	})
}

// RecordProtected journalise un jeton qui a touché la porte (R-A4-14,
// R-GESTE-6) : un service du projet « socle », ou qui fournit le proxy ou le
// SSO, le socle lui-même, ou un objet que la porte ne sait pas rattacher.
// objectID est l'objet visé : vide quand le verbe n'en vise aucun (une
// création) ou que la requête ne le nomme pas.
func (s *Service) RecordProtected(ctx context.Context, token Token, verbID, objectID string) {
	s.logger.Warn("api token at the door", "token_id", token.ID, "verb", verbID, "object_id", objectID)
	s.auditor.Record(ctx, audit.Event{
		Action: audit.APITokenDeny, ObjectID: token.ID, ObjectName: token.Name,
		Details: audit.Details{"verb": verbID, "reason": "protected_service", "object": objectID},
	})
}

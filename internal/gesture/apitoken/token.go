package apitoken

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

const (
	MaxTokens     = 16
	MaxNameLength = 80
	// Le nom du client qui porte le jeton (R-A4-19).
	MaxClientLength = 64
	// L'échéance d'un jeton quand la demande n'en dit rien.
	DefaultDays = 90
	// La purge efface les jetons échus.
	PurgeEvery = 15 * time.Minute
)

// Lifetimes sont les durées de vie offertes à un jeton, en jours (R-A4-5) :
// aucun jeton n'est sans échéance, aucun ne vit plus de 90 jours.
func Lifetimes() []int {
	return []int{7, 30, 90}
}

// Scope est ce qu'un jeton peut faire.
type Scope string

const (
	ScopeRead Scope = "read"
	// Lit comme read, et ne déclenche que les verbes que le jeton porte
	// (internal/gesture/verb) : sans verbe, il n'agit sur rien.
	ScopeWrite Scope = "write"
)

// CreatableScopes sont les portées que la création accepte.
func CreatableScopes() []Scope {
	return []Scope{ScopeRead, ScopeWrite}
}

// Usage dit à quoi sert un jeton : un agent IA, ou une intégration continue
// qui ne déploie qu'un service (D8).
type Usage string

const (
	UsageAgent Usage = "agent"
	UsageCI    Usage = "ci"
)

// Token est un jeton stocké haché.
type Token struct {
	ID     string
	Hash   string
	Prefix string
	Scope  Scope
	Usage  Usage
	Name   string
	// Le client qui porte ce jeton, et lui seul (R-A4-19) : le jeton le désigne.
	Client     string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
	// NarrowedAt : l'instant où la migration T11-03 a resserré ce jeton
	// (échéance ramenée à 90 jours, machines posées) ; zéro sinon. La page le
	// dit.
	NarrowedAt time.Time
	// Les verbes que le jeton peut déclencher et les cases de lecture cochées
	// (logs.read), triés ; vide pour un jeton read sans case, et pour un
	// jeton write que l'opérateur n'a rien coché.
	Verbs []string
	// Jusqu'où ces verbes portent : partout (zéro valeur), ou des listes.
	Reach Reach
	// L'instant où les demandes du jeton ont été suspendues (trois refus en
	// une heure, R-G2-9) ; zéro tant qu'il peut en déposer.
	RequestsSuspendedAt time.Time
}

// CanDo dit si le jeton porte ce verbe. Seule une portée write en porte.
func (t Token) CanDo(verbID string) bool {
	return t.Scope == ScopeWrite && slices.Contains(t.Verbs, verbID)
}

// CanRead dit si le jeton porte la case d'une lecture (R-A4-2). Une case se
// coche exprès, sur toute portée : « la lecture » ne la donne pas.
func (t Token) CanRead(boxID string) bool {
	return slices.Contains(t.Verbs, boxID)
}

// Reach dit où un jeton en écriture agit : sur quelles machines, et pour
// Proxmox sur quels invités (verbes de machine) ; dans quels environnements,
// puis dans quels services de ces environnements (verbes de service,
// d'environnement, de projet). La zéro valeur est « partout » : un jeton créé
// sans limite. Une liste limitée peut être vide, et ne laisse alors rien
// passer. Retirer une machine, un environnement ou un service d'une liste ne
// l'élargit jamais.
type Reach struct {
	OnlyMachines bool
	// Les identifiants des machines admises, triés ; sans effet si
	// OnlyMachines est faux.
	Machines   []string
	OnlyGuests bool
	// Les numéros d'invités Proxmox admis, triés ; sans effet si OnlyGuests
	// est faux. Un numéro vaut sur tout hôte que la liste des machines admet.
	Guests          []int
	OnlyEnvironment bool
	// Les identifiants des environnements admis, triés ; sans effet si
	// OnlyEnvironment est faux.
	Environments []string
	OnlyServices bool
	// Les identifiants des services admis, triés ; sans effet si OnlyServices
	// est faux. Jugés après les environnements, jamais à leur place.
	Services []string
}

// IsLimited dit si le jeton est limité d'une façon ou d'une autre.
func (r Reach) IsLimited() bool {
	return r.OnlyMachines || r.OnlyGuests || r.IsLimitedByEnvironment()
}

// IsLimitedByEnvironment dit si les verbes de service, d'environnement et de
// projet se jugent sur les environnements et les services (R-A4-5). Sinon, un
// jeton limité aux seules machines garde le jugement d'un service par sa
// machine, et reste refusé sur un environnement ou un projet.
func (r Reach) IsLimitedByEnvironment() bool {
	return r.OnlyEnvironment || r.OnlyServices
}

// AllowsMachine juge la machine visée : celle de l'agent qui reçoit l'ordre,
// ou la machine d'une sonde ou d'une tâche. Un identifiant vide (une tâche
// sans machine) n'est dans aucune liste.
func (r Reach) AllowsMachine(machineID string) bool {
	return !r.OnlyMachines || (machineID != "" && slices.Contains(r.Machines, machineID))
}

// AllowsGuest juge l'invité Proxmox visé, en plus de l'hôte.
func (r Reach) AllowsGuest(vmid int) bool {
	return !r.OnlyGuests || slices.Contains(r.Guests, vmid)
}

// AllowsEnvironment juge l'environnement visé, ou celui d'un service. Un
// identifiant vide (un service rangé nulle part) n'est dans aucune liste.
func (r Reach) AllowsEnvironment(environmentID string) bool {
	return !r.OnlyEnvironment || (environmentID != "" && slices.Contains(r.Environments, environmentID))
}

// AllowsService juge le service visé, une fois son environnement admis.
func (r Reach) AllowsService(serviceID string) bool {
	return !r.OnlyServices || (serviceID != "" && slices.Contains(r.Services, serviceID))
}

func (t Token) IsExpired(now time.Time) bool {
	return !now.Before(t.ExpiresAt)
}

// Masked est tout ce qu'une page peut montrer d'un jeton.
func (t Token) Masked() string {
	return t.Prefix + "…"
}

// Request est ce que l'opérateur choisit en créant un jeton. Une portée
// vide vaut read ; Days nil vaut DefaultDays.
type Request struct {
	Name string
	// Le client qui portera le jeton : obligatoire (R-A4-19).
	Client string
	Scope  Scope
	// Usage vide vaut agent.
	Usage Usage
	Days  *int
	// Les verbes cochés : réservés à la portée write, tous connus du
	// registre.
	Verbs []string
	// Où ces verbes portent ; réservé à la portée write, comme les verbes.
	Reach Reach
}

var (
	ErrNotFound = errors.New("api token: not found")
	// Inconnu, révoqué (donc effacé) ou échu : le même refus, rien ne dit à
	// qui présente un jeton ce qu'il a deviné.
	ErrInvalid     = errors.New("api token: invalid")
	ErrNameInvalid = refusal.Invalid("api_token.name_invalid", "api token: name invalid")
	// Un jeton sert un seul client, nommé à sa création (R-A4-19, W-M3).
	ErrClientInvalid = refusal.Invalid("api_token.client_invalid", "api token: client missing or invalid")
	ErrTooMany       = refusal.Invalid("api_token.too_many", "api token: too many tokens")
	ErrNameTaken     = refusal.Conflict("api_token.name_taken", "api token: name already used by a live token")
	ErrScopeInvalid  = refusal.Invalid("api_token.scope_invalid", "api token: scope invalid")
	ErrUsageInvalid  = refusal.Invalid("api_token.usage_invalid", "api token: usage invalid")
	// Un jeton de CI n'a qu'une forme (R-D8-4).
	ErrCIShape            = refusal.Invalid("api_token.ci_shape", "api token: a CI token is write, carries service.deploy alone and is limited to one service")
	ErrLifetimeInvalid    = refusal.Invalid("api_token.lifetime_invalid", "api token: lifetime invalid")
	ErrVerbUnknown        = refusal.Invalid("api_token.verb_unknown", "api token: verb unknown")
	ErrVerbsNeedWrite     = refusal.Invalid("api_token.verbs_need_write", "api token: verbs need the write scope")
	ErrReachNeedsWrite    = refusal.Invalid("api_token.reach_needs_write", "api token: a reach needs the write scope")
	ErrGuestInvalid       = refusal.Invalid("api_token.guest_invalid", "api token: guest number invalid")
	ErrEnvironmentUnknown = refusal.Invalid("api_token.environment_unknown", "api token: environment unknown")
	ErrServiceUnknown     = refusal.Invalid("api_token.service_unknown", "api token: service unknown")
	// Le socle tient la porte (R-A4-14) : aucun jeton ne le reçoit en portée.
	ErrBaseOutOfReach = refusal.Invalid("api_token.socle_out_of_reach", "api token: the base environment is out of reach of any token")
	// Un service d'une portée doit se trouver dans ses environnements : sans
	// quoi la liste des services ne dit rien.
	ErrServiceOutsideEnvironments = refusal.Invalid("api_token.service_outside_environments", "api token: a service of the reach is not in its environments")
)

// MaxGuestID est le plus grand numéro d'invité que Proxmox attribue.
const MaxGuestID = 999999999

// verbsOf juge les cases cochées : un verbe connu et ouvert aux jetons (un
// geste de niveau 3 ou 4 est refusé comme un inconnu), ou la case d'une
// lecture ; sans doublon, triées. Une portée read ne porte aucun verbe, et le
// dit plutôt que de les ignorer en silence ; une case de lecture vaut sur
// toute portée.
func verbsOf(scope Scope, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, nil
	}
	verbs := make([]string, 0, len(requested))
	for _, id := range requested {
		if reading, known := verb.Default.LookupRead(id); known && reading.Box {
			if !slices.Contains(verbs, id) {
				verbs = append(verbs, id)
			}
			continue
		}
		if scope != ScopeWrite {
			return nil, ErrVerbsNeedWrite
		}
		if offered, known := verb.Default.Lookup(id); !known || !offered.Token {
			return nil, ErrVerbUnknown
		}
		if !slices.Contains(verbs, id) {
			verbs = append(verbs, id)
		}
	}
	slices.Sort(verbs)
	return verbs, nil
}

// reachOf juge la portée demandée : des machines, des environnements et des
// services connus, des numéros d'invité valides, sans doublon, triés. Une portée read n'agit sur rien, et
// le dit plutôt que de garder une limite qui ne sert à rien.
func (s *Service) reachOf(ctx context.Context, scope Scope, requested Reach) (Reach, error) {
	if !requested.IsLimited() {
		return Reach{}, nil
	}
	if scope != ScopeWrite {
		return Reach{}, ErrReachNeedsWrite
	}
	reach := Reach{
		OnlyMachines: requested.OnlyMachines, OnlyGuests: requested.OnlyGuests,
		OnlyEnvironment: requested.OnlyEnvironment, OnlyServices: requested.OnlyServices,
	}
	if reach.OnlyMachines {
		for _, id := range requested.Machines {
			exists, err := s.store.MachineExists(ctx, id)
			if err != nil {
				return Reach{}, err
			}
			if !exists {
				return Reach{}, machine.ErrUnknown
			}
			if !slices.Contains(reach.Machines, id) {
				reach.Machines = append(reach.Machines, id)
			}
		}
		slices.Sort(reach.Machines)
	}
	if reach.OnlyGuests {
		for _, vmid := range requested.Guests {
			if vmid < 1 || vmid > MaxGuestID {
				return Reach{}, ErrGuestInvalid
			}
			if !slices.Contains(reach.Guests, vmid) {
				reach.Guests = append(reach.Guests, vmid)
			}
		}
		slices.Sort(reach.Guests)
	}
	if err := s.environmentsOf(ctx, requested, &reach); err != nil {
		return Reach{}, err
	}
	return reach, nil
}

// environmentsOf juge les environnements puis les services demandés : tous
// connus, ni environnement ni service du socle, chaque service dans un
// environnement de la liste quand elle limite.
func (s *Service) environmentsOf(ctx context.Context, requested Reach, reach *Reach) error {
	if reach.OnlyEnvironment {
		for _, id := range requested.Environments {
			state, err := s.store.EnvironmentState(ctx, id)
			if err != nil {
				return err
			}
			if !state.Exists {
				return ErrEnvironmentUnknown
			}
			if state.InTheBase {
				return ErrBaseOutOfReach
			}
			if !slices.Contains(reach.Environments, id) {
				reach.Environments = append(reach.Environments, id)
			}
		}
		slices.Sort(reach.Environments)
	}
	if reach.OnlyServices {
		for _, id := range requested.Services {
			environmentID, exists, err := s.store.ServiceEnvironment(ctx, id)
			if err != nil {
				return err
			}
			if !exists {
				return ErrServiceUnknown
			}
			state, err := s.store.EnvironmentState(ctx, environmentID)
			if err != nil {
				return err
			}
			if state.InTheBase {
				return ErrBaseOutOfReach
			}
			if !reach.AllowsEnvironment(environmentID) {
				return ErrServiceOutsideEnvironments
			}
			if !slices.Contains(reach.Services, id) {
				reach.Services = append(reach.Services, id)
			}
		}
		slices.Sort(reach.Services)
	}
	return nil
}

// usageOf lit l'usage demandé : vide vaut agent.
func usageOf(requested Usage) (Usage, error) {
	switch requested {
	case "", UsageAgent:
		return UsageAgent, nil
	case UsageCI:
		return UsageCI, nil
	}
	return "", ErrUsageInvalid
}

// judgeCIShape dit si le jeton est de la seule forme d'un jeton de CI
// (R-D8-4) : en écriture, le verbe service.deploy et lui seul, un service et
// lui seul. L'échéance est déjà bornée à 90 jours par expiryOf.
func judgeCIShape(scope Scope, verbs []string, reach Reach) error {
	if scope != ScopeWrite || !slices.Equal(verbs, []string{verb.DeployService}) || !reach.OnlyServices || len(reach.Services) != 1 {
		return ErrCIShape
	}
	return nil
}

// scopeOf lit la portée demandée : vide vaut lecture seule.
func scopeOf(requested Scope) (Scope, error) {
	if requested == "" {
		return ScopeRead, nil
	}
	if slices.Contains(CreatableScopes(), requested) {
		return requested, nil
	}
	return "", ErrScopeInvalid
}

// expiryOf rend l'échéance d'un jeton créé maintenant ; une durée hors de la
// liste est refusée, « jamais » comme 365 jours (R-A4-5).
func expiryOf(requested *int, now time.Time) (time.Time, error) {
	days := DefaultDays
	if requested != nil {
		days = *requested
	}
	if !slices.Contains(Lifetimes(), days) {
		return time.Time{}, ErrLifetimeInvalid
	}
	// Des jours de 24 h, pas des jours du calendrier local : un passage à
	// l'heure d'hiver ne décale pas l'échéance.
	return now.Add(time.Duration(days) * 24 * time.Hour), nil
}

// ValidateName borne le nom d'un jeton : un mot pour le reconnaître.
func ValidateName(name string) error {
	if shape.Label(name, MaxNameLength) != nil {
		return ErrNameInvalid
	}
	return nil
}

// ValidateClient juge le client qui porte un jeton : un libellé de 64
// caractères au plus (R-A4-19).
func ValidateClient(client string) error {
	if shape.Label(client, MaxClientLength) != nil {
		return ErrClientInvalid
	}
	return nil
}

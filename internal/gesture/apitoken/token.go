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
	// L'échéance d'un jeton quand la demande n'en dit rien.
	DefaultDays = 90
	// La purge efface les jetons échus.
	PurgeEvery = 15 * time.Minute
)

// Lifetimes sont les durées de vie offertes à un jeton, en jours ; 0 veut
// dire sans échéance, un choix explicite.
func Lifetimes() []int {
	return []int{30, 90, 365, 0}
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

// Token est un jeton stocké haché. ExpiresAt est zéro pour un jeton créé
// sans échéance.
type Token struct {
	ID         string
	Hash       string
	Prefix     string
	Scope      Scope
	Name       string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastUsedAt time.Time
	// Les verbes que le jeton peut déclencher et les cases de lecture cochées
	// (logs.read), triés ; vide pour un jeton read sans case, et pour un
	// jeton write que l'opérateur n'a rien coché.
	Verbs []string
	// Jusqu'où ces verbes portent : toutes les machines (zéro valeur), ou une
	// liste.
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

// Reach dit sur quelles machines, et pour Proxmox sur quels invités, un jeton
// en écriture agit. La zéro valeur est « partout » : un jeton d'avant cette
// limite, ou créé sans elle, garde son comportement. Une liste limitée peut
// être vide, et ne laisse alors rien passer.
type Reach struct {
	OnlyMachines bool
	// Les identifiants des machines admises, triés ; sans effet si
	// OnlyMachines est faux.
	Machines   []string
	OnlyGuests bool
	// Les numéros d'invités Proxmox admis, triés ; sans effet si OnlyGuests
	// est faux. Un numéro vaut sur tout hôte que la liste des machines admet.
	Guests []int
}

// IsLimited dit si le jeton est limité d'une façon ou d'une autre.
func (r Reach) IsLimited() bool {
	return r.OnlyMachines || r.OnlyGuests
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

func (t Token) IsExpired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && !now.Before(t.ExpiresAt)
}

// Masked est tout ce qu'une page peut montrer d'un jeton.
func (t Token) Masked() string {
	return t.Prefix + "…"
}

// Request est ce que l'opérateur choisit en créant un jeton. Une portée
// vide vaut read ; Days nil vaut DefaultDays.
type Request struct {
	Name  string
	Scope Scope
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
	ErrInvalid         = errors.New("api token: invalid")
	ErrNameInvalid     = refusal.Invalid("api_token.name_invalid", "api token: name invalid")
	ErrTooMany         = refusal.Invalid("api_token.too_many", "api token: too many tokens")
	ErrNameTaken       = refusal.Conflict("api_token.name_taken", "api token: name already used by a live token")
	ErrScopeInvalid    = refusal.Invalid("api_token.scope_invalid", "api token: scope invalid")
	ErrLifetimeInvalid = refusal.Invalid("api_token.lifetime_invalid", "api token: lifetime invalid")
	ErrVerbUnknown     = refusal.Invalid("api_token.verb_unknown", "api token: verb unknown")
	ErrVerbsNeedWrite  = refusal.Invalid("api_token.verbs_need_write", "api token: verbs need the write scope")
	ErrReachNeedsWrite = refusal.Invalid("api_token.reach_needs_write", "api token: a reach needs the write scope")
	ErrGuestInvalid    = refusal.Invalid("api_token.guest_invalid", "api token: guest number invalid")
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

// reachOf juge la portée demandée : des machines connues, des numéros
// d'invité valides, sans doublon, triés. Une portée read n'agit sur rien, et
// le dit plutôt que de garder une limite qui ne sert à rien.
func (s *Service) reachOf(ctx context.Context, scope Scope, requested Reach) (Reach, error) {
	if !requested.IsLimited() {
		return Reach{}, nil
	}
	if scope != ScopeWrite {
		return Reach{}, ErrReachNeedsWrite
	}
	reach := Reach{OnlyMachines: requested.OnlyMachines, OnlyGuests: requested.OnlyGuests}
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
	return reach, nil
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

// expiryOf rend l'échéance d'un jeton créé maintenant : zéro pour 0 jour,
// sans échéance ; une durée hors de la liste est refusée.
func expiryOf(requested *int, now time.Time) (time.Time, error) {
	days := DefaultDays
	if requested != nil {
		days = *requested
	}
	if !slices.Contains(Lifetimes(), days) {
		return time.Time{}, ErrLifetimeInvalid
	}
	if days == 0 {
		return time.Time{}, nil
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

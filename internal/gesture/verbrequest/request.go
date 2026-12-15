package verbrequest

import (
	"errors"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// State est où en est une demande. Seule « awaiting_confirmation » attend
// quelqu'un ; les quatre autres sont des fins. La contrainte CHECK de la
// migration 043 est la liste fermée.
type State string

const (
	StateAwaiting  State = "awaiting_confirmation"
	StateConfirmed State = "confirmed"
	StateRejected  State = "rejected"
	StateExpired   State = "expired"
	// Le jeton qui a déposé la demande ne la permet plus à l'instant de la confirmer.
	StateLapsed State = "lapsed"
)

const (
	// TTL est le temps laissé à l'opérateur : passé ce délai, la demande est
	// échue et ne se confirme plus.
	TTL = 15 * time.Minute
	// Retention est le temps que la ligne d'une demande terminée reste lisible ;
	// le journal d'audit garde la trace bien plus longtemps.
	Retention = 30 * 24 * time.Hour
	// MaxPendingPerToken borne les demandes en attente d'un même jeton : un
	// agent qui boucle ne noie pas l'écran de l'opérateur.
	MaxPendingPerToken = 10
	// SuspendAfterRefusals refus d'une personne, dans RefusalWindow, suspendent
	// les demandes du jeton (R-G2-9) : un agent qui insiste sur ce qu'on lui
	// refuse n'occupe plus l'opérateur.
	SuspendAfterRefusals = 3
	RefusalWindow        = time.Hour
	// SweepEvery est la cadence du passage qui échoit et purge.
	SweepEvery = time.Minute
)

// Request est une demande de verbe. Params porte les segments {…} du chemin
// de la route du verbe, Body le corps JSON tel que le jeton l'a envoyé (vide
// sans corps) : confirmer rejoue la route avec exactement eux.
type Request struct {
	ID         string
	Verb       string
	ObjectName string
	Params     map[string]string
	Body       string
	// Le jeton qui a demandé, son nom d'alors, et pour qui il dit appeler.
	TokenID    string
	TokenName  string
	OnBehalfOf string
	State      State
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// ObjectID est l'objet que le verbe vise : le segment {id} de son chemin.
func (r Request) ObjectID() string {
	return r.Params["id"]
}

var (
	ErrNotFound = errors.New("verb request not found")

	ErrTooMany = refusal.Conflict("verb_request.too_many", "too many requests awaiting a confirmation for this token")
	// Le jeton a vu trois de ses demandes refusées en une heure : tant que
	// l'opérateur ne le relance pas, rien ne se dépose.
	ErrSuspended = refusal.Throttled("verb_request.suspended", "the requests of this token are suspended after repeated refusals")
	ErrExpired   = refusal.Conflict("verb_request.expired", "the request expired before it was confirmed")
	// Le verbe a quitté le registre depuis le dépôt de la demande : elle est
	// refusée, rien n'est rejoué.
	ErrVerbRemoved = refusal.Conflict("verb_request.verb_removed", "the verb of the request is no longer offered: the request is refused")
	ErrLapsed      = refusal.Conflict("verb_request.lapsed", "the token that filed the request no longer allows it: the request is closed")
	// « Relancer » vise un jeton qui n'est pas suspendu : rien n'est changé.
	ErrNotSuspended = refusal.Conflict("verb_request.not_suspended", "the requests of this token are not suspended")
	ErrDecided      = refusal.Conflict("verb_request.already_decided", "the request was already confirmed or rejected")
)

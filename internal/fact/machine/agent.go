package machine

import (
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
)

// Agent est le logiciel installé sur une machine : sa clé, sa version, son
// dernier signe de vie, ses droits. Ré-enrôler en installe un nouveau et
// révoque l'ancien ; la machine, elle, reste.
type Agent struct {
	ID        string
	MachineID string
	PublicKey []byte
	// La moitié publique X25519 que l'agent a tirée à l'enrôlement (R-B1-18),
	// pour sceller le champ secret de ses ordres ; vide chez un agent d'avant.
	SealPublicKey []byte
	Version       string
	RootDir       string
	EnrolledAt    time.Time
	// Zéro tant qu'il n'a donné aucun signe de vie.
	LastSeenAt time.Time
	// Zéro tant qu'il n'est pas révoqué.
	RevokedAt time.Time
	// Ce que l'agent rapporte de son fichier à l'ouverture de son flux ;
	// vide tant qu'il n'a rien rapporté (un agent d'avant les droits).
	Capabilities []agentpolicy.Capability
	ReportedAt   time.Time
	// L'échéance de chacun des droits rapportés qui en a une (R-A3-5) ; vide
	// quand aucun n'échoit, et chez un agent qui ne le dit pas.
	RightsUntil map[string]time.Time
	// Pourquoi un droit rapporté ne peut pas s'exercer sur la machine (une
	// raison de UnavailableReasons, par nom de droit) ; vide quand tout est
	// réalisable, et chez un agent qui ne sait pas le juger. À part de
	// Capabilities : la raison n'entre pas dans la comparaison avec le jeton.
	Unavailable map[string]string
	// Le compte sous lequel l'agent dit tourner ; nil tant qu'il ne l'a pas
	// dit (un agent d'avant).
	RunAs *Account
	// Ce que le jeton qui l'a enrôlé demandait ; vide pour un agent d'avant
	// les droits.
	Requested []agentpolicy.Capability
	// L'empreinte de la clé du serveur que l'agent dit avoir épinglée ; vide
	// tant qu'il n'a rien dit, ou s'il n'en a pas.
	ServerKeyFingerprint string
	// La version du retour arrière que l'agent dit savoir faire ; 0 : aucun.
	RollbackVersion int
	// La version du retour arrière d'un service que l'agent dit savoir faire ;
	// 0 : aucun.
	ServiceRollbackVersion int
	// Les ancres de confiance locales que l'agent dit tenir ; Reported faux
	// tant qu'il n'a rien dit (un agent d'avant les ancres, qui ne les applique
	// pas).
	Anchors anchor.State
	// D'où l'agent dit tenir ses droits (agentpolicy.SourcePolicy,
	// SourceIdentity, SourceRefused) et l'empreinte du fichier de sa politique ;
	// vides tant qu'il n'a rien dit (un agent d'avant la politique).
	PolicySource string
	PolicyDigest string
	// Pourquoi l'agent refuse sa politique, sous la source refused ; nulle
	// sinon, et chez un agent d'avant.
	PolicyRefusal agentpolicy.Refusal
	// RootEquivalent : l'agent dit valoir root sur sa machine (root, groupe
	// docker, terminal.host ; R-A3-12) ; faux tant qu'il n'a rien dit.
	RootEquivalent bool
	// Le protocole que l'agent a annoncé à sa dernière ouverture du flux
	// (« 3 ») ; vide tant qu'il n'est pas revenu depuis qu'on le garde.
	Protocol string
	// Les genres que l'agent a annoncés à sa dernière ouverture du flux ; nil
	// tant qu'il n'a rien annoncé : le serveur ne lui signe alors aucun ordre,
	// hors agent.update vers un agent du protocole 2.
	OrderKinds OrderKinds
}

// CanRollBack dit si l'agent revient seul à sa version d'avant quand une
// mise à jour n'est pas confirmée : sans cela, le serveur ne lui en envoie
// aucune.
func (a Agent) CanRollBack() bool {
	return a.RollbackVersion > 0
}

// CanRollBackService dit si l'agent revient seul à la version d'avant d'un
// service dont la montée n'est pas saine : sans cela, le serveur ne lui en
// envoie aucune.
func (a Agent) CanRollBackService() bool {
	return a.ServiceRollbackVersion > 0
}

func (a Agent) Exists() bool {
	return a.ID != ""
}

func (a Agent) IsRevoked() bool {
	return !a.RevokedAt.IsZero()
}

// TrustsServerKey dit si l'agent a épinglé l'une des clés que le serveur
// accepte de signer (la sienne et, le temps d'une rotation, la précédente).
// Faux : ses ordres sont refusés bad_signature tant que root n'a pas posé la
// clé par « agent trust set server-key » (R-E3-3, R-A3-14).
func (a Agent) TrustsServerKey(accepted ...string) bool {
	return a.ServerKeyFingerprint != "" && slices.Contains(accepted, a.ServerKeyFingerprint)
}

// IsActive : un agent installé et pas révoqué, le seul qui peut se
// connecter.
func (a Agent) IsActive() bool {
	return a.Exists() && !a.IsRevoked()
}

// UnavailableReason rend pourquoi le droit ne peut pas s'exercer, vide s'il le
// peut ou si l'agent ne l'a pas dit.
func (a Agent) UnavailableReason(capability string) string {
	return a.Unavailable[capability]
}

// Fit dit si l'agent peut exercer ce droit, avec cette valeur, jusqu'à at
// (agentpolicy.Fit).
func (a Agent) Fit(right, value string, at time.Time) agentpolicy.RightFit {
	return agentpolicy.Fit(a.status(), right, value, at)
}

// GroupFits rend le verdict des cinq groupes de l'onglet Droits à l'heure at
// (agentpolicy.GroupFits).
func (a Agent) GroupFits(at time.Time) []agentpolicy.GroupFit {
	return agentpolicy.GroupFits(a.status(), at)
}

// status est ce que les verdicts d'agentpolicy lisent de l'agent.
func (a Agent) status() agentpolicy.AgentStatus {
	return agentpolicy.AgentStatus{
		Active: a.IsActive(), Reported: !a.ReportedAt.IsZero(), Rights: a.Capabilities, Until: a.RightsUntil, Unavailable: a.Unavailable,
	}
}

// CapabilitiesDiffer dit si le fichier de l'agent ne dit pas ce que le jeton
// demandait. Rien à comparer tant que l'un des deux manque, ni quand les droits
// viennent d'ailleurs que d'identity.json : root les a changés par la
// politique, ou la politique est refusée (la fiche le dit à part).
func (a Agent) CapabilitiesDiffer() bool {
	if len(a.Requested) == 0 || a.ReportedAt.IsZero() {
		return false
	}
	if a.PolicySource != "" && a.PolicySource != agentpolicy.SourceIdentity {
		return false
	}
	return !agentpolicy.SameCapabilities(a.Requested, a.Capabilities)
}

// Le préfixe rend un identifiant d'agent lisible dans un journal, jamais
// confondu avec celui d'une machine.
const agentIDPrefix = "agt_"

func NewAgentID() (string, error) {
	id, err := ident.New()
	if err != nil {
		return "", err
	}
	return agentIDPrefix + id, nil
}

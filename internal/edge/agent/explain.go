package agent

import (
	"errors"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Explain traduit ce qui a arrêté l'agent en une phrase pour l'opérateur,
// dans sa langue. Le booléen dit si c'est un refus (rien à réparer côté
// machine, il faut un nouveau jeton) ou une erreur (le détail suit).
func Explain(err error, text lang.Catalog) (string, bool) {
	var refused *ServerError
	switch {
	case errors.Is(err, ErrNotEnrolled):
		return text.Get("agent.not_enrolled"), true
	case errors.Is(err, ErrTokenMissing):
		return text.Get("agent.token_missing"), true
	case errors.Is(err, ErrServerKeyMissing):
		return text.Get("agent.server_key_missing"), true
	// Avant le refus d'identité qui l'enveloppe : la clé est la bonne, c'est
	// l'opérateur qui a révoqué l'agent.
	case errors.As(err, &refused) && refused.Code == agentwire.CodeRevoked:
		return text.Get("agent.revoked"), true
	case errors.As(err, &refused) && refused.Code == agentwire.CodeProtocolUnsupported:
		if announced, older := serverOlderThanAgent(refused); older {
			return text.Format("agent.server_older", announced, agentwire.ProtocolVersion), true
		}
		return text.Get("agent.protocol_unsupported"), true
	case errors.Is(err, ErrIdentityRefused):
		return text.Get("agent.identity_refused"), true
	case errors.Is(err, ErrPlainRefused):
		return text.Get("agent.plain_refused"), true
	case errors.Is(err, ErrServerKeyMismatch):
		return text.Get("agent.server_key_mismatch"), true
	case errors.Is(err, ErrServerKeyRequired):
		return text.Get("agent.server_key_required"), true
	case errors.As(err, &refused):
		if key, ok := refusalKeys[refused.Code]; ok {
			return text.Get(key), true
		}
		if refused.Status >= http.StatusInternalServerError {
			return text.Format("agent.server_failed", refused.Status), false
		}
		return text.Format("agent.failed", err.Error()), false
	default:
		return text.Format("agent.failed", err.Error()), false
	}
}

// serverOlderThanAgent dit si un 426 vient d'un serveur plus ancien que
// l'agent, d'après le protocole qu'il a annoncé sur sa réponse. Sans cette
// annonce, rien ne dit de quel côté est l'écart : le texte reste le général.
func serverOlderThanAgent(refused *ServerError) (int, bool) {
	if refused.Code != agentwire.CodeProtocolUnsupported {
		return 0, false
	}
	return agentwire.ServerProtocolBehind(refused.Protocol)
}

// Les codes que le serveur renvoie et qui se disent à l'opérateur.
var refusalKeys = map[string]string{ // #nosec G101 -- des codes de refus, pas des secrets.
	"token_not_found":              "agent.token_not_found",
	"token_consumed":               "agent.token_consumed",
	"token_expired":                "agent.token_expired",
	"name_taken":                   "agent.name_taken",
	agentwire.CodeLocalAgentActive: "agent.local_agent_active",
	"clock_skew":                   "agent.clock_skew",
	"machine_not_found":            "agent.identity_refused",
	"bad_proof":                    "agent.identity_refused",
	"server_key_missing":           "agent.server_key_missing",
}

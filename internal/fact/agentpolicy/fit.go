package agentpolicy

import (
	"slices"
	"strconv"
	"time"
)

// FitState dit où en est un droit sur l'agent d'une machine : le seul type
// d'état de cette question, que l'API rend et que l'écran affiche sans le
// recalculer.
type FitState string

const (
	FitOK      FitState = "ok"
	FitMissing FitState = "missing"
	// L'agent porte le droit, mais son compte ne peut pas l'exercer : le
	// serveur l'affiche sans refuser le geste, l'agent refuse au moment de
	// l'ordre, avec la raison.
	FitUnavailable FitState = "unavailable"
	// L'agent n'a pas encore rapporté ses droits : c'est lui qui jugera.
	FitUnknown FitState = "unknown"
)

// AgentStatus est ce que Fit lit de l'agent d'une machine.
type AgentStatus struct {
	// Installé et pas révoqué.
	Active bool
	// Faux tant que l'agent n'a pas rapporté ses droits.
	Reported bool
	Rights   []Capability
	// L'échéance de chacun des droits rapportés qui en a une (R-A3-5).
	Until map[string]time.Time
	// Par nom de droit, pourquoi un droit porté ne peut pas s'exercer.
	Unavailable map[string]string
}

// RightFit est le verdict d'un droit : son état et, pour un droit porté mais
// inexerçable, la raison que l'agent a rapportée.
type RightFit struct {
	Right  string
	State  FitState
	Reason string
}

// Fit dit si l'agent peut exercer ce droit, avec cette valeur, jusqu'à at :
// la valeur se juge selon la grammaire du droit (voir Covers et knownRights).
// Un droit dont l'échéance tombe avant at manque (R-A3-5) :
// l'écran et l'envoi passent la même heure, la fin de l'ordre qu'il
// permettrait. Un agent révoqué ou absent n'a aucun droit ; un agent qui n'a
// pas encore parlé est inconnu, quoi que son jeton ait demandé.
func Fit(status AgentStatus, right, value string, at time.Time) RightFit {
	fit := RightFit{Right: right, State: FitMissing}
	switch {
	case !status.Active:
		return fit
	case !status.Reported:
		fit.State = FitUnknown
		return fit
	}
	// Le droit demandé, ou celui qui le couvre : le premier tenu, jusqu'à at,
	// dit l'état et la raison.
	index := slices.IndexFunc(holders(right), func(held string) bool {
		return coversDirectly(status.Rights, held, value) && !lapsesBefore(status.Until, held, at)
	})
	if index < 0 {
		return fit
	}
	holder := holders(right)[index]
	fit.State = FitOK
	if reason := status.Unavailable[holder]; reason != "" {
		fit.State, fit.Reason = FitUnavailable, reason
	}
	return fit
}

// lapsesBefore dit si l'échéance du droit tombe avant at ; un droit sans
// échéance ne tombe jamais.
func lapsesBefore(until map[string]time.Time, right string, at time.Time) bool {
	expiry, bounded := until[right]
	return bounded && expiry.Before(at)
}

// Covers dit si les droits portent celui-ci et, quand une valeur est dite,
// si sa portée la couvre, selon la grammaire du droit (knownRights) : un
// chemin sous les siens, un producteur nommé, le même compte, au plus autant
// de pairs. Un droit sans valeur n'en couvre aucune : le sens sûr. Un droit
// que celui d'un autre couvre (coveredBy) est tenu par l'un ou l'autre.
func Covers(rights []Capability, right, value string) bool {
	return slices.ContainsFunc(holders(right), func(held string) bool { return coversDirectly(rights, held, value) })
}

// coversDirectly dit si les droits portent celui-ci lui-même, sans couverture.
func coversDirectly(rights []Capability, right, value string) bool {
	if value == "" {
		return HasCapability(rights, right)
	}
	known, ok := knownRightOf(right)
	if !ok {
		return false
	}
	switch known.value {
	case valueOnePath, valuePaths:
		return CoversPath(rights, right, value)
	case valueProducers:
		return CoversProducer(rights, value)
	case valueAccount:
		return holdsExactly(rights, right, value)
	case valuePeers:
		return coversPeers(rights, right, value)
	}
	return false
}

// holdsExactly dit si un des droits de ce nom tient exactement cette valeur.
func holdsExactly(rights []Capability, right, value string) bool {
	return slices.ContainsFunc(rights, func(held Capability) bool {
		return held.Name == right && slices.Contains(held.Paths, value)
	})
}

// coversPeers dit si le droit tenu autorise au moins ce nombre de pairs ; une
// valeur que normalizePeers refuse n'est couverte par rien.
func coversPeers(rights []Capability, right, value string) bool {
	if _, err := normalizePeers([]string{value}); err != nil {
		return false
	}
	wanted, _ := strconv.Atoi(value)
	return slices.ContainsFunc(rights, func(held Capability) bool {
		if held.Name != right || len(held.Paths) != 1 {
			return false
		}
		allowed, err := strconv.Atoi(held.Paths[0])
		return err == nil && wanted <= allowed
	})
}

// CheckRequested juge un droit que le serveur demande à l'agent par l'ordre
// right.request (R-DROIT-8, ARB-1) : un nom que la politique connaît, et une
// valeur seulement quand elle vient de la liste fermée des producteurs,
// pour backup.produce. Un chemin ne se demande jamais : root le choisit
// lui-même. L'agent note la même valeur d'un ordre refusé.
func CheckRequested(right, value string) error {
	switch {
	case !IsKnown(right):
		return ErrCapabilityUnknown
	case value == "":
		return nil
	case right != CapabilityBackupProduce || !slices.Contains(Producers(), value):
		return ErrCapabilityProducer
	}
	return nil
}

package osupdate

import (
	"errors"
	"slices"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// ErrReportInvalid : le rapport sort de ce qu'un agent peut avoir relevé. Il
// est refusé en entier, comme ses autres sections.
var ErrReportInvalid = errors.New("os updates report out of range")

// Reasons rend la liste fermée des raisons d'un échec d'apt.
func Reasons() []Reason {
	return []Reason{ReasonTimeout, ReasonAptFailed, ReasonUnreadable}
}

// Validate refuse en bloc un rapport hors de ce qu'un agent peut avoir relevé :
// le texte vient de dépôts tiers, un seul nom piégé refuse tout le relevé
// (R-E1-10).
func (r Report) Validate() error {
	if !r.hasValidFacts() || !r.hasValidCounts() || !r.hasValidText() {
		return ErrReportInvalid
	}
	return nil
}

// hasValidFacts juge ce qui dit si apt a été lu : sans apt, rien d'autre
// n'est relevé ; en échec, aucun compte ne l'est.
func (r Report) hasValidFacts() bool {
	switch {
	case r.PackageManager == "":
		return !r.Failed && r.Reason == "" && r.isEmpty()
	case r.PackageManager != PackageManagerApt:
		return false
	case r.Failed:
		return slices.Contains(Reasons(), r.Reason) && r.Pending == 0 && r.Security == 0 && len(r.Packages) == 0
	}
	return r.Reason == ""
}

func (r Report) isEmpty() bool {
	return r.Pending == 0 && r.Security == 0 && len(r.Packages) == 0 &&
		r.KernelRunning == "" && r.KernelInstalled == "" && !r.RebootHint && r.ListsRefreshedAt == 0
}

func (r Report) hasValidCounts() bool {
	if r.Pending < 0 || r.Security < 0 || r.Security > r.Pending || r.ListsRefreshedAt < 0 {
		return false
	}
	if len(r.Packages) > MaxPackages || len(r.Packages) > r.Pending {
		return false
	}
	secured := 0
	for _, update := range r.Packages {
		if update.Security {
			secured++
		}
	}
	return secured <= r.Security
}

// hasValidText juge chaque texte de la machine : sans caractère de contrôle
// (untrusted.HasControl, l'unique juge), puis selon la règle de Debian.
func (r Report) hasValidText() bool {
	if !isFit(r.KernelRunning, true) || !isFit(r.KernelInstalled, true) {
		return false
	}
	for _, update := range r.Packages {
		if !isFit(update.To, false) || !isFit(update.From, true) {
			return false
		}
		if untrusted.HasControl(update.Name) || !shape.DebianPackage(update.Name) {
			return false
		}
	}
	return true
}

// isFit juge une version : sans contrôle, de la forme d'une version Debian ;
// le vide n'est permis que si orEmpty.
func isFit(version string, orEmpty bool) bool {
	if version == "" {
		return orEmpty
	}
	return !untrusted.HasControl(version) && shape.DebianVersion(version)
}

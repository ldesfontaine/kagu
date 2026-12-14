package proxymodel

import (
	"embed"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Name est le nom du modèle, celui que catalog.install reçoit, et celui du
// service qu'il déclare.
const Name = "proxy"

// Version est la version du modèle livré avec le binaire : « proxy@1 » est
// ce que le service déclaré dit de son origine (R-D6-2).
const Version = 1

// Ref dit d'où vient le service du proxy : son nom, sa version, l'empreinte du
// fichier livré.
func Ref() directory.ModelRef {
	return directory.ModelRef{Name: Name, Version: Version, Digest: shape.DigestOf(Model())}
}

// Les ports qu'un proxy tient : 80 (défi du certificat, redirection) et 443.
var Ports = []int{80, 443}

// files : proxy.yml est le modèle ; traefik.yml est la configuration statique
// qu'il porte en fichier déclaré, gardée à côté pour qu'on la lise et la
// relise seule (un test compare les deux).
//
//go:embed proxy.yml traefik.yml
var files embed.FS

// Model rend le modèle tel que livré avec le binaire.
func Model() []byte {
	raw, err := files.ReadFile("proxy.yml")
	if err != nil {
		// Embarqué à la compilation : il ne peut pas manquer.
		panic(err)
	}
	return raw
}

var (
	ErrModelUnknown = refusal.Invalid("catalog.model_unknown", "only the proxy model can be installed")
	ErrNotTheBase   = refusal.Invalid("catalog.environment_not_base", "the proxy is installed in an environment of the base project")
	ErrPortsTaken   = refusal.Conflict("catalog.proxy_ports_taken", "port 80 or 443 is already listened to on this machine: a proxy is in place")
	ErrPortsUnknown = refusal.Conflict("catalog.proxy_ports_unknown", "the agent has not said which ports listen on this machine")
	ErrPresent      = refusal.Conflict("catalog.proxy_present", "this machine already has a proxy")
)

// Reason dit pourquoi le proxy n'est pas offert ; vide, il l'est.
type Reason string

const (
	ReasonPresent      Reason = "present"
	ReasonPortsUnknown Reason = "ports_unknown"
	ReasonPortsTaken   Reason = "ports_taken"
)

// Verdict est le jugement de l'offre : la fiche de la machine l'affiche, le
// geste le rejoue (R-D5-13, R-D5-1, R-ADR-6).
type Verdict struct {
	Offered bool
	Reason  Reason
}

// Judge dit si le proxy s'installe sur une machine. services sont ceux de la
// machine ; listening, le dernier relevé de ses ports, known faux quand il
// n'y en a pas. Le doute ferme : « libre » s'établit, il ne se suppose pas.
// Un proxy déjà déclaré passe avant les ports : il n'est jamais remplacé.
func Judge(services []directory.Service, listening []hostconn.Listener, known bool) Verdict {
	switch {
	case slices.ContainsFunc(services, func(service directory.Service) bool { return service.Definition().ProvidesTheProxy() }):
		return Verdict{Reason: ReasonPresent}
	case !known:
		return Verdict{Reason: ReasonPortsUnknown}
	case slices.ContainsFunc(listening, func(listener hostconn.Listener) bool {
		return listener.OverTCP() && slices.Contains(Ports, listener.Port)
	}):
		return Verdict{Reason: ReasonPortsTaken}
	}
	return Verdict{Offered: true}
}

// Refusal rend le refus d'un verdict ; nil s'il est offert.
func (v Verdict) Refusal() error {
	switch v.Reason {
	case ReasonPresent:
		return ErrPresent
	case ReasonPortsUnknown:
		return ErrPortsUnknown
	case ReasonPortsTaken:
		return ErrPortsTaken
	}
	return nil
}

package verb

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Reading est une lecture de niveau 0 (R-A4-2) : une route lisible par jeton,
// nommée au registre sans être un verbe. Un jeton la lit s'il a la lecture ;
// on ne la coche pas. Route est « GET /api/... ».
//
// Une lecture qui livre ce que des tiers ont écrit (les journaux d'un
// conteneur) a sa case à part : Box est vrai, ID est la case que l'opérateur
// coche à la création du jeton, jamais donnée par « la lecture », et Label
// et Summary sont ses clés de catalogue. Sans case, les deux restent vides.
type Reading struct {
	ID      string
	Route   string
	Box     bool
	Label   string
	Summary string
}

// LogsRead est la case « lire les journaux » : les journaux d'un conteneur.
const LogsRead = "logs.read"

var (
	ErrReadRouteInvalid = errors.New("verb: a reading is a GET on /api/")
	ErrReadBoxCatalog   = errors.New("verb: a reading with its own box has label and summary keys, and one without has none")
)

// RegisterRead ajoute une lecture. Son nom et sa route ne sont ceux d'aucun
// verbe ni d'aucune autre lecture : un jeton porte ses verbes et ses cases
// dans une seule liste.
func (r *Registry) RegisterRead(reading Reading) error {
	if !idPattern.MatchString(reading.ID) {
		return fmt.Errorf("%w: %q", ErrIDInvalid, reading.ID)
	}
	if !strings.HasPrefix(reading.Route, "GET /api/") {
		return fmt.Errorf("%w: %q", ErrReadRouteInvalid, reading.Route)
	}
	hasCatalog := reading.Label != "" && reading.Summary != ""
	hasNone := reading.Label == "" && reading.Summary == ""
	if (reading.Box && !hasCatalog) || (!reading.Box && !hasNone) {
		return fmt.Errorf("%w: %s", ErrReadBoxCatalog, reading.ID)
	}
	_, isVerb := r.Lookup(reading.ID)
	_, isReading := r.LookupRead(reading.ID)
	_, routeOfVerb := r.ByRoute(reading.Route)
	_, routeOfReading := r.ReadByRoute(reading.Route)
	if isVerb || isReading || routeOfVerb || routeOfReading {
		return fmt.Errorf("%w: %s", ErrDuplicate, reading.ID)
	}
	r.readings = append(r.readings, reading)
	return nil
}

// MustRegisterRead est RegisterRead pour le câblage au démarrage.
func (r *Registry) MustRegisterRead(reading Reading) {
	if err := r.RegisterRead(reading); err != nil {
		panic(err)
	}
}

func (r *Registry) LookupRead(id string) (Reading, bool) {
	index := slices.IndexFunc(r.readings, func(reading Reading) bool { return reading.ID == id })
	if index < 0 {
		return Reading{}, false
	}
	return r.readings[index], true
}

// ReadByRoute rend la lecture que cette route ouvre aux jetons.
func (r *Registry) ReadByRoute(route string) (Reading, bool) {
	index := slices.IndexFunc(r.readings, func(reading Reading) bool { return reading.Route == route })
	if index < 0 {
		return Reading{}, false
	}
	return r.readings[index], true
}

// Readings rend une copie des lectures, dans l'ordre d'enregistrement.
func (r *Registry) Readings() []Reading {
	return slices.Clone(r.readings)
}

// Boxes rend les lectures qui ont leur case, dans l'ordre d'enregistrement.
func (r *Registry) Boxes() []Reading {
	return slices.DeleteFunc(r.Readings(), func(reading Reading) bool { return !reading.Box })
}

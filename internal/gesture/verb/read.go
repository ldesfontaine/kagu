package verb

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Reading est une lecture de niveau 0 (R-A4-2) : une route nommée au
// registre sans être un verbe. Ouverte aux jetons (Token), un jeton la lit
// s'il a la lecture ; on ne la coche pas. Fermée, elle reste à l'écran, et
// Reason dit pourquoi (une clé de catalogue), comme pour un verbe. Route est
// « GET /api/... », ou « POST /api/... » pour une lecture à corps qui
// n'écrit rien (R-A4-2).
//
// Une lecture qui livre ce que des tiers ont écrit (les journaux d'un
// conteneur) a sa case à part : Box est vrai, ID est la case que l'opérateur
// coche à la création du jeton, jamais donnée par « la lecture », et Label
// et Summary sont ses clés de catalogue. Sans case, les deux restent vides.
//
// Une lecture ouverte aux jetons dit aussi (R-A4-15, R-A4-17) :
//   - ses champs de tiers (ThirdParty), chacun avec sa source ; OwnText dit que
//     tout son texte est écrit par Kagu : l'un ou l'autre, jamais les deux ni
//     aucun ;
//   - son filtre de portée (Filter) et, pour environment et machine, les
//     lignes qu'il juge (Rows).
type Reading struct {
	ID         string
	Route      string
	Token      bool
	Reason     string
	Box        bool
	Label      string
	Summary    string
	ThirdParty []ThirdPartyField
	OwnText    bool
	Filter     Filter
	Rows       []Rows
	// Subject est la sorte de l'objet que le {id} de la route nomme (machine,
	// service, container, probe, heartbeat, environment, project) : un jeton
	// limité qui le vise hors de sa portée reçoit 403 out_of_scope, avant toute lecture.
	Subject string
	// ByHandler dit que le handler juge lui-même ses objets contre la portée
	// du jeton : un compte, une liste dont le total suit la portée.
	ByHandler bool
	// Unscoped dit que le serveur ne sait pas encore juger les objets de la
	// réponse contre une portée limitée : la lecture n'est ouverte qu'aux
	// jetons sans limite (R-A4-17).
	Unscoped bool
	// Counted dit que la lecture livre du texte de tiers ou l'export : le
	// serveur compte ses lectures par jeton, route et objet, et en écrit une
	// ligne d'audit par heure (R-A4-18).
	Counted bool
	// Egress dit que la lecture fait partir du serveur une requête vers une
	// destination que le jeton ne choisit pas : seul le verdict d'une adresse
	// (D5) le fait (R-A4-20).
	Egress bool
}

// ThirdPartyField est un champ de la réponse que Kagu n'a pas écrit. Path est la suite
// des clés JSON séparées par des points : « [] » pour chaque tableau
// traversé, « * » pour toute clé d'une table ; « [].name » quand la réponse
// est un tableau. Ex. : « runs[].output[].line ».
type ThirdPartyField struct {
	Path   string
	Source untrusted.Source
	// Where limite la marque aux objets dont un champ voisin (celui du dernier
	// objet du chemin) vaut une valeur : « source=import » (le modèle importé,
	// pas l'officiel), « kind=container » pour « object.name » ; une clé qui commence par « / »
	// se lit à la racine de la réponse. Vide, tout
	// texte du chemin est marqué.
	Where string
}

// Filter dit comment une lecture se tient dans la portée d'un jeton limité
// (R-A4-17).
type Filter string

const (
	// Le serveur ne rend que les objets des environnements (et des services)
	// de la portée ; un jeton limité aux seules machines juge par la machine.
	FilterEnvironment Filter = "environment"
	// Le serveur ne rend que les objets des machines de la portée.
	FilterMachine Filter = "machine"
	// La lecture ne rend aucun objet de portée.
	FilterNone Filter = "none"
)

// Rows dit où une lecture porte les objets que son filtre juge : Path est la
// liste (« containers[] »), vide pour la réponse d'un objet seul ; Machine,
// Service et Environment sont des champs de la ligne qui la rattachent à une
// machine, à un service ou à un environnement. Une ligne qui vise son objet
// par sorte et identifiant (l'audit) les nomme dans Kind et
// Object. Une ligne hors portée disparaît ; un objet seul hors portée est refusé
// (out_of_scope).
type Rows struct {
	Path        string
	Machine     string
	Service     string
	Environment string
	Kind        string
	Object      string
}

// ReadingLabelKey est la clé de catalogue du libellé d'une lecture sans case :
// l'identifiant, points changés en tirets bas (une clé de catalogue n'a pas
// de point dans son nom).
func ReadingLabelKey(id string) string {
	return "reading_label." + strings.ReplaceAll(id, ".", "_")
}

// LabelKey est la clé du libellé de la lecture : celui de sa case, ou celui
// que tient ReadingLabelKey.
func (reading Reading) LabelKey() string {
	if reading.Label != "" {
		return reading.Label
	}
	return ReadingLabelKey(reading.ID)
}

// LogsRead est la case « lire les journaux » : les journaux d'un conteneur.
const LogsRead = "logs.read"

var (
	ErrReadRouteInvalid = errors.New("verb: a reading is a GET or a POST on /api/")
	ErrReadBoxCatalog   = errors.New("verb: a reading with its own box has label and summary keys, and one without has none")
	ErrReadReason       = errors.New("verb: a reading closed to tokens says why, an open one does not")
	ErrReadBoxClosed    = errors.New("verb: a reading with its own box is open to tokens")
	ErrReadFields       = errors.New("verb: a reading open to tokens lists its third-party fields, or says all its text is its own")
	ErrReadFilter       = errors.New("verb: a reading open to tokens names its scope filter, and rows go with a filter that judges them")
	ErrReadField        = errors.New("verb: a third-party field has a path and a source of the closed list")
)

// RegisterRead ajoute une lecture. Son nom et sa route ne sont ceux d'aucun
// verbe ni d'aucune autre lecture : un jeton porte ses verbes et ses cases
// dans une seule liste.
func (r *Registry) RegisterRead(reading Reading) error {
	if !idPattern.MatchString(reading.ID) {
		return fmt.Errorf("%w: %q", ErrIDInvalid, reading.ID)
	}
	if !strings.HasPrefix(reading.Route, "GET /api/") && !strings.HasPrefix(reading.Route, "POST /api/") {
		return fmt.Errorf("%w: %q", ErrReadRouteInvalid, reading.Route)
	}
	if reading.Token == (reading.Reason != "") {
		return fmt.Errorf("%w: %s", ErrReadReason, reading.ID)
	}
	if reading.Box && !reading.Token {
		return fmt.Errorf("%w: %s", ErrReadBoxClosed, reading.ID)
	}
	if err := validateTokenRead(reading); err != nil {
		return err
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

// ReadByRoute rend la lecture de cette route, ouverte aux jetons ou non.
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

// validateTokenRead tient R-A4-15 et R-A4-17 : une lecture ouverte aux jetons
// porte la liste de ses champs de tiers (ou dit qu'elle n'en a aucun) et son
// filtre de portée. Une lecture fermée ne porte ni l'un ni l'autre.
func validateTokenRead(reading Reading) error {
	if !reading.Token {
		if len(reading.ThirdParty) > 0 || reading.OwnText || reading.Filter != "" || len(reading.Rows) > 0 || reading.Subject != "" || reading.ByHandler || reading.Unscoped {
			return fmt.Errorf("%w: %s is closed to tokens", ErrReadFields, reading.ID)
		}
		return nil
	}
	if (len(reading.ThirdParty) > 0) == reading.OwnText {
		return fmt.Errorf("%w: %s", ErrReadFields, reading.ID)
	}
	for _, field := range reading.ThirdParty {
		if field.Path == "" || !field.Source.IsKnown() {
			return fmt.Errorf("%w: %s %q %q", ErrReadField, reading.ID, field.Path, field.Source)
		}
	}
	switch reading.Filter {
	case FilterNone:
		if len(reading.Rows) > 0 || reading.Subject != "" || reading.ByHandler || reading.Unscoped {
			return fmt.Errorf("%w: %s judges nothing", ErrReadFilter, reading.ID)
		}
	case FilterEnvironment, FilterMachine:
		judged := 0
		for _, named := range []bool{len(reading.Rows) > 0 || reading.Subject != "", reading.ByHandler, reading.Unscoped} {
			if named {
				judged++
			}
		}
		if judged != 1 {
			return fmt.Errorf("%w: %s judges its objects by rows or subject, by its handler, or says it does not yet", ErrReadFilter, reading.ID)
		}
	default:
		return fmt.Errorf("%w: %s", ErrReadFilter, reading.ID)
	}
	return nil
}

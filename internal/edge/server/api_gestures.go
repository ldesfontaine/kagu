package server

import (
	"net/http"
	"strings"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
)

// gestureJSON est un geste du registre tel que le client le lit : un verbe
// (niveaux 1 à 4) ou une lecture (niveau 0). Aucun client n'en tient la liste
// à part (R-G2-5).
type gestureJSON struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Object : ce que le geste vise (sa cible, ou la sorte de l'objet du {id}
	// d'une lecture) ; vide quand il n'en vise aucun.
	Object string `json:"object"`
	Level  int    `json:"level"`
	// Token : un jeton peut le porter. Verb nomme le verbe des niveaux 1 et 2,
	// Route la route lisible par jeton du niveau 0 ; les deux restent vides
	// pour un geste fermé aux jetons.
	Token bool            `json:"token"`
	Verb  string          `json:"verb"`
	Route *tokenRouteJSON `json:"route"`
	// Right : le droit de la machine que le geste demande ; vide s'il n'en
	// demande aucun.
	Right string `json:"right"`
	// Reason : pourquoi un geste fermé aux jetons l'est (niveaux 3 et 4), la
	// clé et sa phrase ; vides sinon.
	Reason     string                  `json:"reason"`
	ReasonText string                  `json:"reason_text"`
	ThirdParty []gestureThirdPartyJSON `json:"third_party"`
	// OwnText : tout le texte de la lecture est écrit par Kagu.
	OwnText bool `json:"own_text"`
}

// gestureThirdPartyJSON est un champ de la réponse d'une lecture que Kagu
// n'a pas écrit : où il est, d'où il vient, et pourquoi s'en méfier.
type gestureThirdPartyJSON struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	Why    string `json:"why"`
	Where  string `json:"where"`
}

type gesturesResponse struct {
	Gestures []gestureJSON `json:"gestures"`
}

// listGestures rend le registre des gestes d'A4, dans la langue du serveur :
// les verbes dans l'ordre du registre, puis les lectures. Un jeton la lit
// comme un opérateur, le registre n'a rien de secret.
func (s *Server) listGestures(w http.ResponseWriter, r *http.Request) {
	code, err := s.language(r.Context())
	if s.failed(w, r, err, nil) {
		return
	}
	s.writeAPI(w, http.StatusOK, gesturesResponse{Gestures: gesturesIn(verb.Default, s.catalogs.For(code))})
}

func gesturesIn(registry *verb.Registry, catalog lang.Catalog) []gestureJSON {
	gestures := []gestureJSON{}
	for _, registered := range registry.All() {
		gestures = append(gestures, verbGesture(registered, catalog))
	}
	for _, reading := range registry.Readings() {
		gestures = append(gestures, readingGesture(reading, catalog))
	}
	return gestures
}

func verbGesture(registered verb.Verb, catalog lang.Catalog) gestureJSON {
	gesture := gestureJSON{
		ID: registered.ID, Label: catalog.Get(registered.Label), Object: string(registered.Target),
		Level: registered.Level, Token: registered.Token, Right: registered.Right,
		Reason: registered.Reason, ThirdParty: []gestureThirdPartyJSON{},
	}
	if registered.Reason != "" {
		gesture.ReasonText = catalog.Get(registered.Reason)
	}
	if registered.Token {
		gesture.Verb = registered.ID
		gesture.Route = routeOf(registered.Route)
	}
	return gesture
}

func readingGesture(reading verb.Reading, catalog lang.Catalog) gestureJSON {
	gesture := gestureJSON{
		ID: reading.ID, Label: catalog.Get(reading.LabelKey()), Object: reading.Subject,
		Token: reading.Token, Reason: reading.Reason, OwnText: reading.OwnText,
		ThirdParty: []gestureThirdPartyJSON{},
	}
	if reading.Reason != "" {
		gesture.ReasonText = catalog.Get(reading.Reason)
	}
	if reading.Token {
		gesture.Route = routeOf(reading.Route)
	}
	for _, field := range reading.ThirdParty {
		gesture.ThirdParty = append(gesture.ThirdParty, gestureThirdPartyJSON{
			Path: field.Path, Source: string(field.Source), Why: catalog.Get(field.Source.WhyKey()), Where: field.Where,
		})
	}
	return gesture
}

// routeOf coupe « METHOD /chemin » comme listTokenVerbs.
func routeOf(route string) *tokenRouteJSON {
	method, path, _ := strings.Cut(route, " ")
	return &tokenRouteJSON{Method: method, Path: path, Params: verb.PathParams(route)}
}

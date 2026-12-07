package server

import (
	"context"
	"net/http"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
)

// Une adresse d'un service et son dernier relevé. Les tons, les raisons et
// les clés des phrases sont des mots d'une liste fermée : l'écran les
// traduit, il ne lit jamais un texte du serveur.
type addressJSON struct {
	ID   string `json:"id"`
	Host string `json:"host"`
	Path string `json:"path"`
	Kind string `json:"kind"`
	// tone : l'état de l'adresse, celui de sa pire ligne (Verdict.Tone) ; idle
	// tant qu'elle n'a pas été vérifiée. L'écran l'affiche sans le recalculer.
	Tone string `json:"tone"`
	// verdict nul : l'adresse n'a pas encore été vérifiée.
	Verdict *verdictJSON `json:"verdict"`
	// route : ce que la personne colle dans le proxy en place ; nul pour une
	// adresse que Kagu route, et nul hors de la fiche du service.
	Route *routeJSON `json:"route"`
}

// routeJSON : le texte exact à coller, composé par directory.RoutesOf ; l'écran
// le montre sans le recalculer. reason est vide, « port_unknown » ou
// « unsafe » ; alors forms est vide. Les notes sont des clés de phrase.
type routeJSON struct {
	Proxy  string          `json:"proxy"`
	Host   string          `json:"host"`
	Path   string          `json:"path"`
	Target string          `json:"target"`
	Reason string          `json:"reason"`
	Forms  []routeFormJSON `json:"forms"`
	Notes  []routeNoteJSON `json:"notes"`
}

type routeFormJSON struct {
	Form string `json:"form"`
	Text string `json:"text"`
}

type routeNoteJSON struct {
	Key  string            `json:"key"`
	Args map[string]string `json:"args"`
}

// addressesWithRoutes écrit les adresses d'un service avec leur route à coller.
func (s *Server) addressesWithRoutes(ctx context.Context, service directory.Service, addresses []directory.Address) ([]addressJSON, error) {
	machineServices, err := s.reader.ListDeclaredServices(ctx, directory.Filter{MachineID: service.MachineID})
	if err != nil {
		return nil, err
	}
	routes := directory.RoutesOf(service, addresses, directory.ProxyProductOf(machineServices))
	written := httpx.ConvertAll(addresses, addressToJSON)
	for index, route := range routes {
		if route != nil {
			written[index].Route = routeToJSON(*route)
		}
	}
	return written, nil
}

func routeToJSON(route directory.AddressRoute) *routeJSON {
	return &routeJSON{
		Proxy: route.Proxy, Host: route.Host, Path: route.Path, Target: route.Target, Reason: string(route.Reason),
		Forms: httpx.ConvertAll(route.Forms, func(form directory.RouteText) routeFormJSON {
			return routeFormJSON{Form: form.Form, Text: form.Text}
		}),
		Notes: httpx.ConvertAll(route.Notes, func(note directory.RouteNote) routeNoteJSON {
			return routeNoteJSON{Key: note.Key, Args: orEmptyMap(note.Args)}
		}),
	}
}

type verdictJSON struct {
	CheckedAt   time.Time           `json:"checked_at"`
	Name        verdictLineJSON     `json:"name"`
	Certificate certificateLineJSON `json:"certificate"`
	Answer      answerLineJSON      `json:"answer"`
}

type verdictLineJSON struct {
	Tone   string          `json:"tone"`
	Reason string          `json:"reason"`
	Todo   *directory.Todo `json:"todo"`
}

type certificateLineJSON struct {
	verdictLineJSON
	NotAfter *time.Time `json:"not_after"`
}

// received : le sujet du certificat que le service a présenté, un texte de
// tiers nettoyé et borné ; il ne sort que par la fiche et par « Vérifier »,
// toutes deux fermées aux jetons.
type answerLineJSON struct {
	verdictLineJSON
	Code     *int   `json:"code"`
	Received string `json:"received"`
}

type addressesResponse struct {
	Addresses []addressJSON `json:"addresses"`
}

func addressToJSON(address directory.Address) addressJSON {
	written := addressJSON{ID: address.ID, Host: address.Host, Path: address.Path, Kind: string(address.Kind), Tone: string(directory.ToneIdle)}
	if address.Verdict != nil {
		written.Verdict = verdictToJSON(*address.Verdict)
		written.Tone = string(address.Verdict.Tone())
	}
	return written
}

func verdictToJSON(verdict directory.Verdict) *verdictJSON {
	return &verdictJSON{
		CheckedAt:   verdict.CheckedAt.UTC(),
		Name:        lineToJSON(verdict.Name),
		Certificate: certificateLineJSON{verdictLineJSON: lineToJSON(verdict.Certificate.VerdictLine), NotAfter: httpx.TimeOrNil(verdict.Certificate.NotAfter)},
		Answer:      answerLineJSON{verdictLineJSON: lineToJSON(verdict.Answer.VerdictLine), Code: verdict.Answer.Code, Received: verdict.Answer.Received},
	}
}

func lineToJSON(line directory.VerdictLine) verdictLineJSON {
	return verdictLineJSON{Tone: string(line.Tone), Reason: line.Reason, Todo: line.Todo}
}

// checkServiceAddresses refait le verdict de chaque adresse du service et le
// rend : « Vérifier ». Une lecture, jamais un geste : rien n'est écrit sur une
// machine, et la route est fermée aux jetons jusqu'au registre des lectures
// (ARB-28).
func (s *Server) checkServiceAddresses(w http.ResponseWriter, r *http.Request) {
	addresses, err := s.directory.CheckAddresses(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, addressesResponse{Addresses: httpx.ConvertAll(addresses, addressToJSON)})
}

type addressRequest struct {
	Host string `json:"host"`
	Path string `json:"path"`
}

// addressCreatedJSON : l'identifiant de l'adresse écrite, celui que son retrait
// vise (service.address.remove).
type addressCreatedJSON struct {
	ID string `json:"id"`
}

// addServiceAddress ajoute une adresse à un service (service.address.add) : en
// base seule, « checked » ; aucune route n'est écrite avant T07-07. Une
// personne et un jeton passent par le même juge (directory.JudgeAddress) :
// 409 address.host_reserved, 409 address.host_taken.
func (s *Server) addServiceAddress(w http.ResponseWriter, r *http.Request) {
	var request addressRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	created, err := s.directory.AddAddress(r.Context(), r.PathValue("id"), directory.AddressRequest{Host: request.Host, Path: request.Path})
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusCreated, addressCreatedJSON{ID: created.ID})
}

// publicURLSettledJSON : ce que le geste a fait de la public_url, « take » ou
// « clear » (directory.PublicURLSettlement).
type publicURLSettledJSON struct {
	Outcome string `json:"outcome"`
}

// settlePublicURL éteint la ligne « à traiter » d'une public_url héritée
// (service.public_url.settle, niveau 3) : 409 directory.public_url_settled
// quand il n'y a rien à régler.
func (s *Server) settlePublicURL(w http.ResponseWriter, r *http.Request) {
	outcome, err := s.directory.SettlePublicURL(r.Context(), r.PathValue("id"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, publicURLSettledJSON{Outcome: string(outcome)})
}

// removeServiceAddress retire une adresse du service (service.address.remove) ;
// 404 si elle n'est pas la sienne.
func (s *Server) removeServiceAddress(w http.ResponseWriter, r *http.Request) {
	err := s.directory.RemoveAddress(r.Context(), r.PathValue("id"), r.PathValue("address"))
	if s.failed(w, r, err, directory.ErrNotFound) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

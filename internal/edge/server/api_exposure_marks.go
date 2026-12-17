package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Ce que l'opérateur dit de l'exposition (E2, R-E2-4, R-E2-5) : cinq routes de
// niveau 3, de l'interface seule. Aucune n'est dans apiTokenRoutes ni dans un
// verbe ouvert aux jetons, aucune n'entre dans apply : un agent trompé ferait
// taire l'alerte du port qu'on vient de lui faire ouvrir. Le serveur est
// celui qui juge ; l'écran envoie ce que la personne a tapé.

type expectedPortRequest struct {
	Note string `json:"note"`
}

type knownKeyRequest struct {
	Label string `json:"label"`
}

// acceptAllRequest porte ce que l'écran a montré : « 9100/tcp » et des
// empreintes ; le serveur ne marque que cela.
type acceptAllRequest struct {
	Note         string   `json:"note"`
	Ports        []string `json:"ports"`
	Fingerprints []string `json:"fingerprints"`
}

// acceptAllResponse : ce que « Tout marquer attendu » a écrit.
type acceptAllResponse struct {
	Ports int `json:"ports"`
	Keys  int `json:"keys"`
}

func (s *Server) markPortExpected(w http.ResponseWriter, r *http.Request) {
	port, protocol, ok := s.portOfPath(w, r)
	if !ok {
		return
	}
	var request expectedPortRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.exposure.MarkPortExpected(r.Context(), r.PathValue("id"), port, protocol, request.Note), machine.ErrNotFound)
}

func (s *Server) unmarkPortExpected(w http.ResponseWriter, r *http.Request) {
	port, protocol, ok := s.portOfPath(w, r)
	if !ok {
		return
	}
	err := s.exposure.UnmarkPortExpected(r.Context(), r.PathValue("id"), port, protocol)
	s.finishAPIAction(w, r, err, notMarkedOrMachine(err))
}

func (s *Server) recogniseKey(w http.ResponseWriter, r *http.Request) {
	var request knownKeyRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	s.finishAPIAction(w, r, s.exposure.RecogniseKey(r.Context(), r.PathValue("fingerprint"), request.Label), nil)
}

func (s *Server) forgetKey(w http.ResponseWriter, r *http.Request) {
	s.finishAPIAction(w, r, s.exposure.ForgetKey(r.Context(), r.PathValue("fingerprint")), exposure.ErrNotMarked)
}

func (s *Server) acceptAllExposure(w http.ResponseWriter, r *http.Request) {
	var request acceptAllRequest
	if !s.readAPI(w, r, &request) {
		return
	}
	accepted, err := s.exposure.AcceptAll(r.Context(), r.PathValue("id"), request.Note, request.Ports, request.Fingerprints)
	if s.failed(w, r, err, machine.ErrNotFound) {
		return
	}
	s.writeAPI(w, http.StatusOK, acceptAllResponse{Ports: accepted.Ports, Keys: accepted.Keys})
}

// portOfPath lit {port} et {proto} du chemin ; un port qui n'est pas un entier
// est refusé comme un port hors bornes.
func (s *Server) portOfPath(w http.ResponseWriter, r *http.Request) (int, hostconn.Protocol, bool) {
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil {
		s.failed(w, r, exposure.ErrPortInvalid, nil)
		return 0, "", false
	}
	return port, hostconn.Protocol(r.PathValue("proto")), true
}

// notMarkedOrMachine rend ce que la route traite en 404 : le port n'était pas
// attendu, ou la machine n'existe pas.
func notMarkedOrMachine(err error) error {
	if errors.Is(err, machine.ErrNotFound) {
		return machine.ErrNotFound
	}
	return exposure.ErrNotMarked
}

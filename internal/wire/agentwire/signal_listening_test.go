package agentwire

import (
	"testing"
)

// R-D5-13 : la clé `listening` voyage dans la section facultative
// `host_connections` du signal (B-10), sans nouvelle section : la liste des
// sections (Sections) ne bouge pas, et la lecture stricte du serveur
// l'accepte. Aujourd'hui elle refuse le champ inconnu : le test rougit.
func TestR_D5_13_TheSignalCarriesTheListeningKeyInHostConnections(t *testing.T) {
	raw := []byte(`{"host_connections":{"available":true,"connections":[],"listening":[{"port":80,"reach":"any"},{"port":443,"reach":"any"}]}}`)
	var request SignalRequest
	if err := StrictDecode(raw, &request); err != nil {
		t.Fatalf("the signal with the listening key is refused: %v", err)
	}
	if request.HostConnections == nil || request.HostConnections.Validate() != nil {
		t.Fatalf("the report does not survive the signal: %+v", request.HostConnections)
	}
}

// Sécurité : la lecture reste stricte. Une clé de plus dans une ligne, ou à
// côté de `listening`, est refusée : l'agent ne glisse rien d'autre.
func TestR_D5_13_TheSignalStaysStrictAroundTheListeningKey(t *testing.T) {
	for name, raw := range map[string]string{
		"a field on a line":      `{"host_connections":{"available":true,"connections":[],"listening":[{"port":80,"reach":"any","process":"nginx"}]}}`,
		"a field next to it":     `{"host_connections":{"available":true,"connections":[],"listening":[],"processes":[]}}`,
		"a section of its own":   `{"listening":[{"port":80,"reach":"any"}]}`,
		"a port as a string":     `{"host_connections":{"available":true,"connections":[],"listening":[{"port":"80","reach":"any"}]}}`,
		"the key as an object":   `{"host_connections":{"available":true,"connections":[],"listening":{"80":"any"}}}`,
		"a trailing second body": `{"host_connections":{"available":true,"connections":[],"listening":[]}}{"x":1}`,
	} {
		var request SignalRequest
		if err := StrictDecode([]byte(raw), &request); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Un agent d'avant, sans la clé, passe toujours (garde verte).
func TestR_D5_13_ASignalWithoutTheKeyIsStillRead(t *testing.T) {
	var request SignalRequest
	raw := []byte(`{"host_connections":{"available":true,"connections":[{"port":3000,"origin":"internet"}]}}`)
	if err := StrictDecode(raw, &request); err != nil {
		t.Fatalf("an older signal is refused: %v", err)
	}
}

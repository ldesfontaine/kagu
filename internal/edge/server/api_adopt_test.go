package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// La page « Prendre en main » lit des listes toujours présentes, et le chemin
// fautif d'un refus, venu de la machine, en texte nettoyé et borné.
func TestAdoptionJSON_ListsArePresentAndSubjectsAreCleaned(t *testing.T) {
	adoption := deploy.Adoption{Adoption: directory.Adoption{
		Service:  directory.Service{ID: "svc_1", Mode: directory.ModeObserved},
		Refusals: []directory.AdoptRefusal{{Key: "directory.adopt_path_unsafe", Subject: "/opt/x\u202e; touch " + strings.Repeat("a", 2*maxRefusalSubject)}},
	}}
	encoded, err := json.Marshal(adoptionToJSON(adoption))
	if err != nil {
		t.Fatal(err)
	}
	var read map[string]any
	if err := json.Unmarshal(encoded, &read); err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{"units", "mounts", "env_names"} {
		if _, isList := read[list].([]any); !isList {
			t.Errorf("%s is not a list: %s", list, encoded)
		}
	}
	subject := read["refusals"].([]any)[0].(map[string]any)["subject"].(string)
	if strings.ContainsRune(subject, '\u202e') || len(subject) > maxRefusalSubject {
		t.Errorf("subject not cleaned or bounded: %q", subject)
	}
	if read["adopted"] != false || read["env_names_read"] != false {
		t.Errorf("adopted %v, env names read %v", read["adopted"], read["env_names_read"])
	}
}

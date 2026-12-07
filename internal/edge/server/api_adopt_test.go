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

// La fiche garde « Prendre en main » tant que le service est pris en main et
// pas encore démarré : le serveur le rend (directory.IsAdopted), l'écran ne
// le déduit pas de la marque, vide une fois le service géré.
func TestR_MODE_5_TheSheetKnowsAnAdoptedServiceNotYetStarted(t *testing.T) {
	adopted := directory.Service{ID: "svc_1", Origin: directory.OriginCompose, Mode: directory.ModeManaged, Life: directory.LifeDeclared, FormerComposeProject: "wiki"}
	started := adopted
	started.Life, started.FormerComposeProject = directory.LifeRunning, ""
	observed := directory.Service{ID: "svc_2", Origin: directory.OriginCompose, Mode: directory.ModeObserved, Life: directory.LifeDeclared}
	for _, test := range []struct {
		name    string
		service directory.Service
		want    bool
	}{{"adopted", adopted, true}, {"started", started, false}, {"observed", observed, false}} {
		encoded, err := json.Marshal(declaredServiceToJSON(test.service))
		if err != nil {
			t.Fatal(err)
		}
		var read map[string]any
		if err := json.Unmarshal(encoded, &read); err != nil {
			t.Fatal(err)
		}
		if read["adopting"] != test.want {
			t.Errorf("%s: adopting %v, want %v", test.name, read["adopting"], test.want)
		}
	}
}

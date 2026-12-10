package agentwire

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// T06-14 : « Confirmer » prépare le dossier sans rien lancer, par
// docker.deploy avec prepare vrai (D1 §3, ARB-77 P4) : un booléen simple,
// après env_change, absent quand il est faux. Un ordre d'aujourd'hui ne change
// pas d'un octet.
func TestDockerParams_PrepareIsCanonicalAndAbsentKeepsTodaysBytes(t *testing.T) {
	today := DockerParams{ServiceID: "svc_1", Project: "wiki_wiki-production", Folder: "wiki/wiki-production", Compose: "x", DataDirs: []string{"app"}}
	encoded, err := json.Marshal(today)
	if err != nil {
		t.Fatal(err)
	}
	// Garde : sans le champ, l'ordre est celui d'aujourd'hui, qui se relit.
	var read DockerParams
	if err := StrictDecode(encoded, &read); err != nil {
		t.Fatalf("today's order no longer decodes: %v", err)
	}
	if bytes.Contains(encoded, []byte(`"prepare"`)) {
		t.Fatalf("an order without prepare carries it: %s", encoded)
	}

	prepare := append(bytes.TrimSuffix(encoded, []byte("}")), []byte(`,"prepare":true}`)...)
	var prepared DockerParams
	if err := StrictDecode(prepare, &prepared); err != nil {
		t.Fatalf("docker.deploy with prepare is refused: %v\n%s", err, prepare)
	}
	again, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, prepare) {
		t.Errorf("prepare does not round-trip:\n got %s\nwant %s", again, prepare)
	}
}

// ARB-104 : prepare n'a pas de numéro à lui ; docker.deploy et docker.update
// s'annoncent au même numéro, et un agent des trains 124 à 126
// (docker.deploy@4, docker.update@3) n'est pas au numéro courant.
func TestDockerPrepare_IsAtTheSingleRevisionOfBothKinds(t *testing.T) {
	for _, kind := range []Kind{KindDockerDeploy, KindDockerUpdate} {
		spec, _ := SpecOf(kind)
		if spec.Revision != DockerDeployRevision || AnnouncedKinds()[string(kind)] != DockerDeployRevision {
			t.Errorf("%s: registry @%d, announced @%d, want @%d", kind, spec.Revision, AnnouncedKinds()[string(kind)], DockerDeployRevision)
		}
	}
	older := machine.OrderKinds{string(KindDockerDeploy): 4, string(KindDockerUpdate): 3}
	if AnnouncesCurrentDockerOrders(older) {
		t.Error("an agent at docker.deploy@4, docker.update@3 is taken as current")
	}
	// Un agent de T06-25 sans T07-09 n'a pas les mots de passe d'adresse.
	if AnnouncesCurrentDockerOrders(machine.OrderKinds{string(KindDockerDeploy): 8, string(KindDockerUpdate): 8}) {
		t.Error("an agent at docker.deploy@8, docker.update@8 is taken as current")
	}
	if !AnnouncesCurrentDockerOrders(AnnouncedKinds()) {
		t.Error("this agent is not at the current revision")
	}
}

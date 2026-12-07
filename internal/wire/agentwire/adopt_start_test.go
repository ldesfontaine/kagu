package agentwire

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// T06-14 : « Confirmer » prépare le dossier sans rien lancer, par
// docker.deploy avec prepare vrai (D1 §3, ARB-77 P4) : un booléen simple,
// après env_sent, absent quand il est faux. Un ordre d'aujourd'hui ne change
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

// ARB-77 P4 : l'agent annonce docker.deploy@4, mais un déploiement ordinaire
// part toujours vers un agent @3 ; seul le geste qui prépare exige @4.
func TestDockerPrepare_OnlyThePrepareNeedsTheFourthRevision(t *testing.T) {
	if got := AnnouncedKinds()[string(KindDockerDeploy)]; got != DockerPrepareRevision {
		t.Errorf("the agent announces docker.deploy@%d, want @%d", got, DockerPrepareRevision)
	}
	spec, _ := SpecOf(KindDockerDeploy)
	if spec.Revision != DockerDeployRevision {
		t.Errorf("every docker.deploy needs @%d, want @%d", spec.Revision, DockerDeployRevision)
	}
	older := machine.OrderKinds{string(KindDockerDeploy): DockerDeployRevision, string(KindDockerUpdate): DockerDeployRevision}
	if !AnnouncesCurrentDockerOrders(older) || KnowsPrepare(older) {
		t.Errorf("an agent at @3: orders %v prepare %v", AnnouncesCurrentDockerOrders(older), KnowsPrepare(older))
	}
	if !KnowsPrepare(AnnouncedKinds()) {
		t.Error("this agent does not know prepare")
	}
}

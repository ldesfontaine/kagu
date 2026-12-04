package server

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les empreintes d'image d'une version (R-D2-1, T06-17) : l'agent les
// rapporte dans la section deploy de son résultat, la version les garde, la
// lecture …/releases les rend.

// digestReply : une version telle que l'API la rend, son auteur et ses
// empreintes.
type digestReply struct {
	Number       int               `json:"number"`
	ActorName    string            `json:"actor_name"`
	ImageDigests map[string]string `json:"image_digests"`
	JudgedBy     string            `json:"judged_by"`
}

func imageDigest(letter string) string {
	return "sha256:" + strings.Repeat(letter, 64)
}

// deployReporting poste le geste, puis l'agent rapporte sa réussite avec
// cette section deploy (nil : sans section).
func (b *releaseBench) deployReporting(t *testing.T, path string, section *agentwire.DeployReport) {
	t.Helper()
	run := b.send(t, path, map[string]any{}, "", "")
	report := agentwire.ActionReport{Results: []agentwire.ActionResult{{RunID: run.ID, State: agentwire.ActionSucceeded, Deploy: section}}}
	if got := b.server.agentPost(b.session.Token, "/agent/signal", agentwire.SignalRequest{Actions: &report}); got.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", got.Code, got.Body.String())
	}
}

// releasesAs lit …/releases et décode chaque version dans le type T, selon ce
// que le test regarde.
func releasesAs[T any](t *testing.T, b *releaseBench) []T {
	t.Helper()
	got := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("releases: %d %s", got.Code, got.Body.String())
	}
	var reply struct {
		Releases []T `json:"releases"`
	}
	decodeAPI(t, got, &reply)
	return reply.Releases
}

// R-D2-1 : trois déploiements donnent trois versions, chacune avec son auteur
// et les empreintes d'image que son rapport a dites.
func TestR_D2_1_ThreeDeploymentsGiveThreeReleasesWithTheirDigests(t *testing.T) {
	b := newReleaseBench(t)
	sections := []*agentwire.DeployReport{
		{ImageDigests: agentwire.ImageDigests{"app": imageDigest("a"), "db": imageDigest("b")}},
		{ImageDigests: agentwire.ImageDigests{"app": imageDigest("c"), "db": imageDigest("b")}, JudgedBy: agentwire.JudgedByStable},
		{ImageDigests: agentwire.ImageDigests{"app": imageDigest("d"), "db": imageDigest("e")}, JudgedBy: agentwire.JudgedByHealthcheck},
	}
	b.deployReporting(t, "/actions/deploy", sections[0])
	b.deployReporting(t, "/actions/redeploy", sections[1])
	b.deployReporting(t, "/actions/redeploy", sections[2])

	listed := releasesAs[digestReply](t, b)
	if len(listed) != 3 {
		t.Fatalf("%d releases, want 3: %+v", len(listed), listed)
	}
	for _, release := range listed {
		sent := sections[release.Number-1]
		if !maps.Equal(release.ImageDigests, sent.ImageDigests) {
			t.Errorf("release %d keeps %v, want %v", release.Number, release.ImageDigests, sent.ImageDigests)
		}
		if release.ActorName == "" {
			t.Errorf("release %d has no author", release.Number)
		}
	}
}

// Une image construite sur la machine n'a pas d'empreinte tirée : l'agent ne
// la nomme pas, la version non plus. Un ordre qui ne rapporte aucune
// empreinte laisse image_digests à null, jamais un objet inventé.
func TestR_D2_1_ALocallyBuiltImageLeavesTheReleaseWithoutItsDigest(t *testing.T) {
	b := newReleaseBench(t)
	b.deployReporting(t, "/actions/deploy", &agentwire.DeployReport{ImageDigests: agentwire.ImageDigests{"db": imageDigest("b")}})
	b.deployReporting(t, "/actions/redeploy", nil)

	listed := releasesAs[digestReply](t, b)
	if len(listed) != 2 {
		t.Fatalf("releases %+v", listed)
	}
	built, bare := listed[1], listed[0]
	if want := map[string]string{"db": imageDigest("b")}; !maps.Equal(built.ImageDigests, want) {
		t.Errorf("release with a locally built app keeps %v, want %v", built.ImageDigests, want)
	}
	if bare.ImageDigests != nil {
		t.Errorf("release without a report keeps %v, want null", bare.ImageDigests)
	}
	raw := callAPI(b.server.Server, http.MethodGet, "/api/directory/services/"+b.id+"/releases/2", nil).Body.String()
	if !strings.Contains(raw, `"image_digests":null`) {
		t.Errorf("release 2 does not say null: %s", raw)
	}
}

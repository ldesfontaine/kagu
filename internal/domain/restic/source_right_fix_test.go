package restic

import (
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le refus d'une source qui n'observe que nomme le droit de la portée : le
// libellé ne le cite pas, la ligne à coller vient du fix.right.
func TestR_DROIT_4_SourceRightMissingNamesTheRightOfTheScope(t *testing.T) {
	observer := machine.Status{}
	observer.ID = "m-src"
	observer.Agent = machine.Agent{
		ID: "agt_1", ReportedAt: time.Unix(1, 0),
		Capabilities: []agentpolicy.Capability{{Name: agentpolicy.CapabilityObserve}},
	}
	cases := map[string]string{
		agentwire.ResticScopeDatabase: agentpolicy.CapabilityResticDatabase,
		agentwire.ResticScopeService:  agentpolicy.CapabilityResticProduce,
	}
	for scope, wantRight := range cases {
		judged := judgeSourceRights(observer, scope, time.Unix(2, 0))
		if key, _ := refusal.KeyOf(judged); key != "restic.source_right_missing" {
			t.Fatalf("%s: key %q", scope, key)
		}
		fix, ok := refusal.FixOf(judged)
		if !ok || fix != (refusal.Fix{Right: wantRight, Machine: "m-src"}) {
			t.Fatalf("%s: fix %+v", scope, fix)
		}
	}
}

func TestR_DROIT_4_SourceRightMissingLabelCitesNoRight(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range lang.Codes() {
		label := catalogs.For(code).Get("restic.source_right_missing")
		if strings.Contains(label, "restic.") {
			t.Fatalf("%s: %q cites a right", code, label)
		}
	}
}

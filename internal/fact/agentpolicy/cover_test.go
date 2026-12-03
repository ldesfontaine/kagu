package agentpolicy

import (
	"testing"
	"time"
)

func statusWith(rights ...Capability) AgentStatus {
	return AgentStatus{Active: true, Reported: true, Rights: rights}
}

// R-SAUV-2 : restic.produce couvre restic.database, jamais l'inverse ; la
// couverture est écrite une fois (coveredBy) et Covers comme Fit la lisent.
func TestR_SAUV_2_ProduceCoversDatabaseAndNeverTheOtherWay(t *testing.T) {
	produce, database := Capability{Name: CapabilityResticProduce}, Capability{Name: CapabilityResticDatabase}
	at := time.Unix(1_000_000, 0)
	for name, tc := range map[string]struct {
		held  []Capability
		right string
		want  FitState
	}{
		"produce covers database":         {[]Capability{produce}, CapabilityResticDatabase, FitOK},
		"database alone":                  {[]Capability{database}, CapabilityResticDatabase, FitOK},
		"database does not cover produce": {[]Capability{database}, CapabilityResticProduce, FitMissing},
		"neither":                         {[]Capability{{Name: CapabilityObserve}}, CapabilityResticDatabase, FitMissing},
	} {
		if got := Fit(statusWith(tc.held...), tc.right, "", at).State; got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
		if got := Covers(tc.held, tc.right, ""); got != (tc.want == FitOK) {
			t.Errorf("%s: Covers %v", name, got)
		}
	}
}

// Le droit qui couvre garde son échéance et sa raison : restic.produce échu
// ne vaut plus restic.database ; restic absent de la machine se dit par la
// raison de restic.produce.
func TestR_SAUV_2_CoveringRightKeepsItsExpiryAndReason(t *testing.T) {
	at := time.Unix(1_000_000, 0)
	status := statusWith(Capability{Name: CapabilityResticProduce})
	status.Until = map[string]time.Time{CapabilityResticProduce: at.Add(-time.Minute)}
	if got := Fit(status, CapabilityResticDatabase, "", at).State; got != FitMissing {
		t.Errorf("expired produce: %s, want missing", got)
	}
	status = statusWith(Capability{Name: CapabilityResticProduce})
	status.Unavailable = map[string]string{CapabilityResticProduce: "restic_missing"}
	if fit := Fit(status, CapabilityResticDatabase, "", at); fit.State != FitUnavailable || fit.Reason != "restic_missing" {
		t.Errorf("unavailable produce: %+v", fit)
	}
	// Le droit propre, expiré, laisse restic.produce tenir.
	status = statusWith(Capability{Name: CapabilityResticProduce}, Capability{Name: CapabilityResticDatabase})
	status.Until = map[string]time.Time{CapabilityResticDatabase: at.Add(-time.Minute)}
	if got := Fit(status, CapabilityResticDatabase, "", at).State; got != FitOK {
		t.Errorf("own right expired, produce held: %s, want ok", got)
	}
}

// R-A3-10 : restic.database ne se lit que dans la politique, sans valeur.
func TestR_SAUV_2_DatabaseRightIsPolicyOnlyAndTakesNoValue(t *testing.T) {
	if _, err := ParseCapabilities("restic.database"); err == nil {
		t.Error("enrollment accepted restic.database")
	}
	if _, err := ParsePolicyRights("restic.database"); err != nil {
		t.Errorf("policy refused restic.database: %v", err)
	}
	if _, err := ParsePolicyRights("restic.database=/etc"); err == nil {
		t.Error("restic.database took a value")
	}
}

// R-SAUV-2 : « grant --set » garde restic.database, comme backup.receive.
func TestR_SAUV_2_GrantSetKeepsTheDatabaseRight(t *testing.T) {
	for _, set := range []Set{SetObserve, SetManage, SetRoot} {
		document := Document{Rights: []Capability{{Name: CapabilityObserve}, {Name: CapabilityResticDatabase}, {Name: CapabilityResticProduce}}}
		got, err := document.GrantSet(set, SetHost{ServicesRoot: "/srv/kagu"})
		if err != nil || !HasCapability(got.Rights, CapabilityResticDatabase) {
			t.Errorf("%s: %v %v", set, FormatCapabilities(got.Rights), err)
		}
	}
	document := Document{Rights: []Capability{{Name: CapabilityObserve}, {Name: CapabilityProbeLAN}, {Name: CapabilityResticDatabase}}}
	if set, ok := SetOf(document.Rights, nil); !ok || set != SetObserve {
		t.Errorf("SetOf %q %v, want observe", set, ok)
	}
}

// R-SAUV-2 : la table de couverture entière, pas le seul couple présent.
// Une entrée va d'un droit étroit (hors de tout jeu : seule la politique le
// pose) vers un droit large (posé par un jeu), sans chaîne.
func TestR_SAUV_2_CoverageTableOnlyGoesFromNarrowToWideWithoutChains(t *testing.T) {
	for narrow, wide := range coveredBy {
		if inSomeSet(narrow) {
			t.Errorf("%s -> %s: the covered right is in a set, it would be granted by --set", narrow, wide)
		}
		if !inSomeSet(wide) {
			t.Errorf("%s -> %s: the covering right is in no set", narrow, wide)
		}
		if _, chained := coveredBy[wide]; chained {
			t.Errorf("%s -> %s: the covering right is itself covered, no chains", narrow, wide)
		}
	}
}

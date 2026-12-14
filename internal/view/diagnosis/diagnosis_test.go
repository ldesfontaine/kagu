package diagnosis

import (
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

var testNow = time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)

func reportingAgent() machine.Agent {
	return machine.Agent{
		ID: "agt_1", EnrolledAt: testNow.Add(-24 * time.Hour), ReportedAt: testNow.Add(-time.Minute),
		Capabilities: []agentpolicy.Capability{{Name: agentpolicy.CapabilityObserve}, {Name: agentpolicy.CapabilityDockerDeploy}},
		Unavailable:  map[string]string{agentpolicy.CapabilityDockerDeploy: "docker_denied"},
	}
}

// Un droit porté que la machine ne peut pas exercer est nommé avec sa raison ;
// l'agent qui n'a rien rapporté n'a aucun droit observé.
func TestRights_NameWhatCannotBeExercised(t *testing.T) {
	rights := rightsOf(reportingAgent(), testNow)
	if rights.State != StateObserved || len(rights.Held) != 2 || len(rights.Unexercisable) != 1 {
		t.Fatalf("droits %+v", rights)
	}
	if got := rights.Unexercisable[0]; got.Right != agentpolicy.CapabilityDockerDeploy || got.Reason != "docker_denied" {
		t.Errorf("droit inexerçable %+v", got)
	}

	silent := reportingAgent()
	silent.ReportedAt = time.Time{}
	if rights := rightsOf(silent, testNow); rights.State != StateNotObserved {
		t.Errorf("agent muet : %+v", rights)
	}
	if rights := rightsOf(machine.Agent{}, testNow); rights.State != StateNotObserved {
		t.Errorf("sans agent : %+v", rights)
	}
	revoked := reportingAgent()
	revoked.RevokedAt = testNow
	if rights := rightsOf(revoked, testNow); rights.State != StateNotObserved {
		t.Errorf("agent révoqué : %+v", rights)
	}
}

// Un document rendu à un jeton ne garde aucun texte de tiers, et celui de la
// personne n'est pas modifié.
func TestWithoutThirdPartyText_DoesNotTouchTheOriginal(t *testing.T) {
	document := Document{
		Subject: Subject{Hostname: fieldOf("vps"), OS: fieldOf("Debian"), AgentVersion: fieldOf("v0.0.1")},
		Orders:  Orders{Runs: []Run{{Output: Output{State: StateObserved, Lines: []OutputLine{{Text: "x"}}}}}},
	}
	held := document.WithoutThirdPartyText()
	if held.Subject.Hostname.State != StateWithheld || held.Orders.Runs[0].Output.State != StateWithheld || len(held.Orders.Runs[0].Output.Lines) != 0 {
		t.Errorf("rendu à un jeton : %+v", held)
	}
	if document.Subject.Hostname.Text != "vps" || document.Orders.Runs[0].Output.Lines[0].Text != "x" {
		t.Errorf("l'original est modifié : %+v", document)
	}
}

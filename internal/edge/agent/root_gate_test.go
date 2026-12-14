package agent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// R-A5-9 : la porte root n'est posée que si un droit qui passe par elle est
// accordé ; sa copie signée d'abord, puis ses deux unités, puis la socket.
// grant ne la repose pas telle quelle, et ne touche pas à une copie déjà là
// (« agent gate update » la met à jour). revoke du dernier de ces droits la
// retire.
func TestR_A5_9_TheRootGateIsLaidWithAGateRightAndRemovedWithTheLastOne(t *testing.T) {
	b := newPolicyBench(t)
	b.grant(t, "docker.deploy")
	if done := b.system.take(); slices.ContainsFunc(done, func(gesture string) bool { return gesture == "install gate" }) || len(b.system.units) != 0 {
		t.Fatalf("a right without the gate laid it: %q %v", done, b.system.units)
	}

	change := grantPolicyRights(t, b, "terminal.host=root")
	group := currentGroup(t)
	want := []string{
		"install gate", "unit " + machine.GateSocketUnit, "unit " + machine.GateServiceUnit,
		"systemctl daemon-reload", "systemctl enable " + machine.GateSocketUnit, "systemctl restart " + machine.GateSocketUnit,
	}
	if done := b.system.take(); !slices.Equal(done, want) {
		t.Fatalf("laid %q\nwant %q", done, want)
	}
	if !slices.Equal(kindsOf(change.Laid), []PrerequisiteKind{PrerequisiteRootGate}) {
		t.Fatalf("laid %v: the gate does not restart the agent", kindsOf(change.Laid))
	}
	if b.system.units[machine.GateSocketUnit] != string(machine.UnitContent(machine.GateSocketLines(group))) ||
		b.system.units[machine.GateServiceUnit] != string(machine.UnitContent(machine.GateServiceLines())) {
		t.Fatalf("units %v", b.system.units)
	}
	// Déjà posée telle quelle, une seconde porte ne se pose pas ; un droit de
	// plus qui passe par elle non plus.
	grantPolicyRights(t, b, "network.private=1")
	if done := b.system.take(); len(done) != 0 {
		t.Fatalf("a second right laid the gate again: %q", done)
	}

	// Une copie qui vit déjà (mise à jour à part) n'est pas reposée quand les
	// unités changent : seules elles se réécrivent.
	b.system.units[machine.GateServiceUnit] = "[Service]\nold\n"
	grantPolicyRights(t, b, "network.private=1")
	if done := b.system.take(); slices.Contains(done, "install gate") || !slices.Contains(done, "unit "+machine.GateServiceUnit) {
		t.Fatalf("an existing copy was copied again, or the unit not rewritten: %q", done)
	}

	// Retirer l'un des deux droits garde la porte ; retirer le dernier la retire.
	if _, err := RevokeRights(b.opts, []string{agentpolicy.CapabilityTerminalHost}, accept); err != nil {
		t.Fatal(err)
	}
	if done := b.system.take(); slices.ContainsFunc(done, func(gesture string) bool { return gesture == "systemctl disable --now "+machine.GateSocketUnit }) {
		t.Fatalf("one right left, the gate was removed: %q", done)
	}
	change, err := RevokeRights(b.opts, []string{agentpolicy.CapabilityNetworkPrivate}, accept)
	if err != nil {
		t.Fatal(err)
	}
	removed := []string{
		"systemctl disable --now " + machine.GateSocketUnit,
		"remove " + machine.UnitDir + "/" + machine.GateSocketUnit, "remove " + machine.UnitDir + "/" + machine.GateServiceUnit, "remove " + brand.GatePath,
		"systemctl daemon-reload",
	}
	if done := b.system.take(); !slices.Equal(done, removed) {
		t.Fatalf("removed %q\nwant %q", done, removed)
	}
	if !slices.Equal(kindsOf(change.Laid), []PrerequisiteKind{PrerequisiteRootGateRemoved}) || len(b.system.units) != 0 {
		t.Fatalf("laid %v, units %v", kindsOf(change.Laid), b.system.units)
	}
}

// R-A5-10 : sans chemin de copie signée, rien ne pose la porte : HostSystem
// refuse, aucune unité ne s'écrit sur un binaire absent.
func TestR_A5_10_WithoutASignedCopyPathTheGateIsNotLaid(t *testing.T) {
	if err := (HostSystem{}).InstallGate(); !errors.Is(err, ErrNoGateCopy) {
		t.Fatalf("InstallGate = %v", err)
	}
	copied := 0
	system := HostSystem{GateCopy: func() error { copied++; return nil }}
	if err := system.InstallGate(); err != nil || copied != 1 {
		t.Fatalf("InstallGate = %v, copies %d", err, copied)
	}
	// La pose s'arrête à la copie qui échoue : les unités ne la suivent pas.
	b := newPolicyBench(t)
	b.system.gateCopyErr = errors.New("no network")
	if _, err := GrantRights(b.opts, mustCapabilities(t, "terminal.host=root"), agentpolicy.Term{}, accept); err == nil {
		t.Fatal("the grant went on without the copy")
	}
	if len(b.system.units) != 0 {
		t.Fatalf("units written on a binary that is not there: %v", b.system.units)
	}
}

func mustCapabilities(t *testing.T, text string) []agentpolicy.Capability {
	t.Helper()
	granted, err := agentpolicy.ParsePolicyRights(text)
	if err != nil {
		t.Fatal(err)
	}
	return granted
}

// grantPolicyRights pose des droits que la politique seule porte
// (terminal.host, network.private) : l'agent ne les rapporte pas.
func grantPolicyRights(t *testing.T, b *policyBench, text string) PolicyChange {
	t.Helper()
	change, err := GrantRights(b.opts, mustCapabilities(t, text), agentpolicy.Term{}, accept)
	if err != nil {
		t.Fatal(err)
	}
	return change
}

// R-A5-3 : la porte lit la politique que root a écrite, jamais l'identité de
// l'agent, que son compte écrit : ses droits d'identité ne comptent pas, une
// machine sans politique ou à la politique refusée n'a rien à lui faire juger.
func TestR_A5_3_TheGateReadsThePolicyOfRootAndNeverTheIdentity(t *testing.T) {
	b := newPolicyBench(t, agentpolicy.CapabilityDockerDeploy)
	clock := agentpolicy.Clock{Now: time.Now()}
	// Sans politique écrite : seule l'identité porte des droits, la porte n'en lit aucun.
	if _, err := readPolicyForGate(b.opts.Place, clock); err == nil {
		t.Fatal("the gate read a machine without a policy")
	}
	b.grant(t, "probe.lan")
	policy, err := readPolicyForGate(b.opts.Place, clock)
	if err != nil {
		t.Fatal(err)
	}
	if policy.MachineID != "m-grant" || !agentpolicy.HasCapability(policy.Rights, agentpolicy.CapabilityProbeLAN) {
		t.Fatalf("policy %+v", policy)
	}
	if agentpolicy.HasCapability(policy.Rights, agentpolicy.CapabilityDockerDeploy) {
		t.Fatalf("a right of identity.json reached the gate: %+v", policy.Rights)
	}
	// Une politique à un autre propriétaire que root est refusée : jamais
	// d'élargissement sur une erreur.
	if err := os.Chmod(filepath.Join(b.opts.Place.Dir, policyFile), 0o666); err != nil { // #nosec G302 -- le défaut que l'essai provoque.
		t.Fatal(err)
	}
	if _, err := readPolicyForGate(b.opts.Place, clock); err == nil {
		t.Fatal("the gate read a policy that others can write")
	}
}

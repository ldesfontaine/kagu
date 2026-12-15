package agent

import (
	"os/user"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// R-A5-9 : « grant » retire l'héritage d'avant la porte — la règle sudo, le
// script de root, le drop-in produce.conf et la porte vzdump provisoire — puis
// relance l'agent, qui retrouve NoNewPrivileges=true. La porte root, qui la
// remplace, est posée avant que l'ancienne ne parte ; un grant suivant n'a
// plus rien à retirer.
func TestR_A5_9_GrantRemovesTheSudoRuleAndTheDropIn(t *testing.T) {
	b := newPolicyBench(t)
	for _, path := range machine.LegacyProducePreparation() {
		b.system.files[path] = true
	}
	b.system.dropIns["produce.conf"] = "[Service]\nNoNewPrivileges=false\n"
	b.system.units[machine.LegacyVzdumpSocketUnit] = "[Socket]\n"
	b.system.units[machine.LegacyVzdumpServiceUnit] = "[Service]\n"
	b.system.files[machine.UnitDir+"/"+machine.LegacyVzdumpSocketUnit] = true
	b.system.files[machine.LegacyVzdumpSocket] = true

	change := b.grant(t, "backup.produce=proxmox-vzdump")
	done := b.system.take()

	for _, path := range machine.LegacyProducePreparation() {
		if b.system.Exists(path) {
			t.Errorf("%s is still there after grant", path)
		}
	}
	if len(b.system.units) != 2 || b.system.units[machine.GateSocketUnit] == "" || b.system.units[machine.GateServiceUnit] == "" {
		t.Errorf("the units after grant: %v (the root gate alone)", b.system.units)
	}
	for _, step := range change.Prerequisites {
		if step.Kind == PrerequisiteOtherDropIn {
			t.Errorf("produce.conf is said to stay: %+v", step)
		}
	}
	// La règle d'abord, qui ouvrait root ; la porte root avant la porte
	// provisoire ; la relance de l'agent en dernier.
	index := func(gesture string) int { return slices.Index(done, gesture) }
	if !(index("remove "+machine.LegacySudoersFile) >= 0 &&
		index("remove "+machine.LegacySudoersFile) < index("unit "+machine.GateSocketUnit) &&
		index("unit "+machine.GateSocketUnit) < index("systemctl disable --now "+machine.LegacyVzdumpSocketUnit)) {
		t.Errorf("laid in the wrong order: %q", done)
	}
	if disable, socket := index("systemctl disable --now "+machine.LegacyVzdumpSocketUnit), index("remove "+machine.LegacyVzdumpSocket); disable < 0 || socket < disable {
		t.Errorf("the socket node is not removed after the disable: %q", done)
	}
	if !slices.Contains(kindsOf(change.Laid), PrerequisiteLegacySudoRemoved) || done[len(done)-1] != "systemctl try-restart "+brand.AgentUnit {
		t.Errorf("laid %v: %q", kindsOf(change.Laid), done)
	}
	if lines := machine.AgentUnitLines(); !slices.Contains(lines, "NoNewPrivileges=true") {
		t.Error("the agent unit does not carry NoNewPrivileges=true")
	}

	// Le reste parti, le grant suivant n'a plus rien à retirer.
	b.grant(t, "backup.produce=proxmox-vzdump")
	if done := b.system.take(); len(done) != 0 {
		t.Fatalf("a second grant laid %q", done)
	}
}

// R-A5-9 : backup.produce est un des droits qui exigent la porte root : « grant »
// la pose, même sans vzdump sur la machine (l'agent dit alors producer_missing),
// jamais un produce.conf ni une règle sudo ; revoke du dernier la retire.
func TestR_A5_9_BackupProduceLaysTheRootGateAndRevokeRemovesIt(t *testing.T) {
	b := newPolicyBench(t)
	change := b.grant(t, "backup.produce=proxmox-vzdump")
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
	if b.system.units[machine.GateSocketUnit] != string(machine.UnitContent(machine.GateSocketLines(group))) {
		t.Fatalf("units %v", b.system.units)
	}
	for name, content := range b.system.dropIns {
		if strings.Contains(content, "NoNewPrivileges") || name != "droits.conf" {
			t.Fatalf("drop-in %s: %q", name, content)
		}
	}

	change, err := RevokeRights(b.opts, []string{"backup.produce"}, accept)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kindsOf(change.Laid), []PrerequisiteKind{PrerequisiteRootGateRemoved}) || len(b.system.units) != 0 {
		t.Fatalf("laid %v, units %v", kindsOf(change.Laid), b.system.units)
	}
}

// currentGroup est le groupe principal du compte du test, qui possède l'état
// du banc : la socket de la porte lui est ouverte.
func currentGroup(t *testing.T) string {
	t.Helper()
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatal(err)
	}
	return group.Name
}

// R-A5-9 : systemd laisse le nœud de la socket à l'arrêt ; un nœud resté seul,
// sans unité, se retire sans systemctl disable (l'unité n'existe plus).
func TestR_A5_9_AStaleLegacySocketAloneIsRemovedWithoutDisabling(t *testing.T) {
	b := newPolicyBench(t)
	b.system.files[machine.LegacyVzdumpSocket] = true

	change := b.grant(t, "backup.produce=proxmox-vzdump")
	done := b.system.take()

	if !slices.Contains(kindsOf(change.Laid), PrerequisiteVzdumpGateRemoved) {
		t.Errorf("laid %v: the stale socket is not removed", kindsOf(change.Laid))
	}
	if !slices.Contains(done, "remove "+machine.LegacyVzdumpSocket) {
		t.Errorf("the socket node stays: %q", done)
	}
	for _, gesture := range done {
		if strings.HasPrefix(gesture, "systemctl disable") {
			t.Errorf("disabled a unit that is not there: %q", done)
		}
	}
}

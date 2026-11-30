package agent

import (
	"crypto/ed25519"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	kitrefusal "github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// tamperIdentity réécrit identity.json comme le compte de l'agent le peut.
func (b *policyBench) tamperIdentity(t *testing.T, change func(*Identity)) {
	t.Helper()
	if _, err := UpdateIdentity(b.opts.StateDir, nil, func(identity *Identity) error {
		change(identity)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// refusedForTheRoot dit si err est le refus d'une racine d'identity.json qui
// n'est pas celle de la politique, sous sa clé.
func refusedForTheRoot(err error) bool {
	key, _ := kitrefusal.KeyOf(err)
	return errors.Is(err, ErrPolicyRootUntrusted) && key == "agent.policy_root_untrusted"
}

// gesturesOfTheTicket sont les gestes de FIX-REVUE-RACINE : grant
// docker.deploy, grant --set manage, et revoke, qui refait aussi le plan.
func gesturesOfTheTicket(b *policyBench, confirm func(PolicyChange) error) map[string]func() (PolicyChange, error) {
	return map[string]func() (PolicyChange, error){
		"grant docker.deploy": func() (PolicyChange, error) {
			return GrantRights(b.opts, []agentpolicy.Capability{{Name: agentpolicy.CapabilityDockerDeploy}}, agentpolicy.Term{}, confirm)
		},
		"grant --set manage": func() (PolicyChange, error) { return GrantSet(b.opts, agentpolicy.SetManage, confirm) },
		"revoke probe.lan": func() (PolicyChange, error) {
			return RevokeRights(b.opts, []string{agentpolicy.CapabilityProbeLAN}, confirm)
		},
	}
}

// R-A3-16 (FIX-REVUE-RACINE) : identity.json porte "root_dir": "/etc", écrit
// par le compte de l'agent, avant la première politique puis après. grant
// docker.deploy, grant --set manage et revoke sont refusés avant la
// question : aucun pas « dossier /etc », aucun drop-in, et la politique ne
// porte jamais files.write=/etc.
func TestR_A3_16_AnIdentityRootIsRefusedNeverLaid(t *testing.T) {
	for _, when := range []string{"before the first policy", "after a policy"} {
		b := newPolicyBench(t)
		if when == "after a policy" {
			b.grantSet(t, agentpolicy.SetManage)
			b.system.take()
		}
		before, _ := os.ReadFile(filepath.Join(b.opts.Place.Dir, policyFile))
		b.tamperIdentity(t, func(identity *Identity) { identity.RootDir = "/etc" })
		asked := false
		ask := func(PolicyChange) error {
			asked = true
			return nil
		}
		for name, gesture := range gesturesOfTheTicket(b, ask) {
			_, err := gesture()
			if !refusedForTheRoot(err) {
				t.Fatalf("%s, %s: %v", when, name, err)
			}
			if asked {
				t.Fatalf("%s, %s: the question was asked", when, name)
			}
			if done := b.system.take(); len(done) != 0 {
				t.Fatalf("%s, %s: laid %q", when, name, done)
			}
			after, _ := os.ReadFile(filepath.Join(b.opts.Place.Dir, policyFile))
			if !slices.Equal(before, after) || strings.Contains(string(after), "/etc") {
				t.Fatalf("%s, %s: the policy changed:\n%s", when, name, after)
			}
		}
	}
}

// R-A3-16 : aucun champ d'identity.json n'entre dans ce que root écrit ou
// pose, une fois la politique là : la machine, les droits, les ancres et la
// clé d'identity.json réécrits, le geste suivant part de la politique seule,
// et ses dossiers sont sous la racine de la politique.
func TestR_A3_16_NoIdentityFieldEntersWhatRootWritesOrLays(t *testing.T) {
	b := newPolicyBench(t)
	b.grantSet(t, agentpolicy.SetObserve)
	b.system.take()
	written := b.stored(t)
	if written.ServicesRoot != brand.WorkspaceRoot {
		t.Fatalf("the first policy root: %q", written.ServicesRoot)
	}
	b.tamperIdentity(t, func(identity *Identity) {
		identity.MachineID = "m-other"
		identity.Rights = []string{"observe", "files.write=/etc", "backup.receive=/root"}
		identity.Anchors = map[string][]string{anchor.BackupGuest: {"666"}}
		identity.ServerKey = make([]byte, ed25519.PublicKeySize)
	})
	change := b.grantSet(t, agentpolicy.SetManage)
	stored := b.stored(t)
	if stored.MachineID != written.MachineID || stored.ServicesRoot != brand.WorkspaceRoot || len(stored.Anchors) != 0 || len(stored.ServerKeys) != 0 {
		t.Fatalf("identity.json entered the policy: %+v", stored)
	}
	if text := agentpolicy.FormatCapabilities(stored.Rights); strings.Contains(text, "/etc") || strings.Contains(text, "/root") {
		t.Fatalf("identity.json rights entered the policy: %s", text)
	}
	for _, step := range change.Laid {
		if step.Kind == PrerequisiteFolder && !strings.HasPrefix(step.Detail, brand.WorkspaceRoot) {
			t.Fatalf("a folder outside the policy root: %s", step.Detail)
		}
	}
}

// R-A3-16 : l'agent déploie sous la racine de la politique, jamais sous
// celle d'identity.json ; une politique écrite avant la clé a la racine par
// défaut. Seule la machine d'avant la politique lit celle d'identity.json.
func TestR_A3_16_TheAgentDeploysUnderThePolicyRoot(t *testing.T) {
	tampered := Identity{MachineID: "m", RootDir: "/etc"}
	place := testPolicyPlace(t)
	writePolicyFile(t, place, "version = 1\nmachine_id = 'm'\n", policyMode)
	applied, err := readPolicy(place, tampered, agentpolicy.Clock{})
	if err != nil || applied.ServicesRoot != brand.WorkspaceRoot {
		t.Fatalf("a policy without the key: %q %v", applied.ServicesRoot, err)
	}
	writePolicyFile(t, place, "version = 1\nmachine_id = 'm'\nservices_root = '/srv/apps'\n", policyMode)
	if applied, _ := readPolicy(place, tampered, agentpolicy.Clock{}); applied.ServicesRoot != "/srv/apps" {
		t.Fatalf("the policy root: %q", applied.ServicesRoot)
	}
	writePolicyFile(t, place, "version = 1\nmachine_id = 'm'\nservices_root = 'srv/../etc'\n", policyMode)
	if applied, err := readPolicy(place, tampered, agentpolicy.Clock{}); applied.Source != agentpolicy.SourceRefused || applied.ServicesRoot != brand.WorkspaceRoot || !errors.Is(err, agentpolicy.ErrUnreadable) {
		t.Fatalf("an unclean root: %+v %v", applied, err)
	}
	if err := os.Remove(filepath.Join(place.Dir, policyFile)); err != nil {
		t.Fatal(err)
	}
	if applied, _ := readPolicy(place, tampered, agentpolicy.Clock{}); applied.ServicesRoot != brand.WorkspaceRoot {
		t.Fatalf("a directory without its file: %q", applied.ServicesRoot)
	}
	if err := os.Remove(place.Dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	legacy := Identity{MachineID: "m", RootDir: "/srv/apps"}
	if applied, _ := readPolicy(place, legacy, agentpolicy.Clock{}); applied.Source != agentpolicy.SourceIdentity || applied.ServicesRoot != "/srv/apps" {
		t.Fatalf("a machine before the policy: %+v", applied)
	}
}

// R-A3-16 : « policy migrate » recopie la racine d'identity.json, la seule
// fois où root la lit, et la dit avant la question ; grant la lit ensuite
// dans la politique.
func TestR_A3_16_MigrateCarriesTheRootRootReads(t *testing.T) {
	b := newPolicyBench(t)
	b.opts.Place = legacyPolicyPlace(t)
	b.tamperIdentity(t, func(identity *Identity) { identity.RootDir = "/srv/apps" })
	var shown string
	if _, err := MigratePolicy(b.opts, func(change PolicyChange) error {
		shown = change.After.ServicesRoot
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if shown != "/srv/apps" || b.stored(t).ServicesRoot != "/srv/apps" {
		t.Fatalf("shown %q, written %q", shown, b.stored(t).ServicesRoot)
	}
	b.grantSet(t, agentpolicy.SetManage)
	if text := agentpolicy.FormatCapabilities(b.stored(t).Rights); !strings.Contains(text, "files.write=/srv/apps") {
		t.Fatalf("files.write does not follow the policy root: %s", text)
	}
}

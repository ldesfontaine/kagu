package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// migratedAgent range l'état d'un agent déjà passé à la politique, comme une
// machine Kagu installée avant T09-09 : ses droits d'avant, sans restic.database,
// et bin/current qui vise la version dite (vide : pas de lien).
func (b *upgradeBench) migratedAgent(current string, rights ...string) {
	b.t.Helper()
	var place agent.PolicyPlace
	b.paths.agentStateDir, place = legacyState(b.t, rights...)
	root, err := os.OpenRoot(b.paths.agentStateDir)
	if err != nil {
		b.t.Fatal(err)
	}
	defer root.Close()
	opts := agent.PolicyOptions{StateDir: root, StatePath: b.paths.agentStateDir, Place: place, EUID: 0, System: nil}
	if _, err := agent.MigratePolicy(opts, func(agent.PolicyChange) error { return nil }); err != nil {
		b.t.Fatal(err)
	}
	b.place = place
	if current == "" {
		return
	}
	bin := filepath.Join(b.paths.agentStateDir, brand.AgentBinDir)
	if err := os.MkdirAll(bin, 0o700); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Symlink(brand.AgentBinaryPrefix+current, filepath.Join(bin, brand.AgentCurrentLink)); err != nil {
		b.t.Fatal(err)
	}
}

// R-SAUV-2, ARB-69 : la montée pose restic.database sur la machine Kagu
// installée avant, mais APRÈS la mise à jour de son agent : un agent plus ancien
// lit le droit comme inconnu, refuse la politique et ne garde que observe
// (R-A3-6). Tant que l'agent n'est pas à la version visée, rien n'est écrit et
// la coche dit la ligne à lancer ensuite.
func TestR_SAUV_2_UpgradeLaysTheDatabaseRightOnlyOnceTheAgentIsUpdated(t *testing.T) {
	t.Run("agent à jour", func(t *testing.T) {
		b := newUpgradeBench(t)
		b.publish(b.private)
		b.migratedAgent(upgradeTarget, "docker.deploy")
		if err := b.upgrade("--" + inUnitFlag); err != nil {
			t.Fatalf("upgrade : %v\n%s", err, b.terminal)
		}
		stored := storedPolicy(t, b.place)
		if !slices.ContainsFunc(stored.Rights, func(right agentpolicy.Capability) bool { return right.Name == agentpolicy.CapabilityResticDatabase }) {
			t.Fatalf("restic.database n'est pas posé : %+v", stored.Rights)
		}
		if !strings.Contains(b.terminal.String(), "+ restic.database") || !strings.Contains(b.terminal.String(), testCatalog(t).Get("upgrade.database_right_laid")) {
			t.Errorf("le changement n'est pas dit :\n%s", b.terminal)
		}
		if !slices.ContainsFunc(stored.Rights, func(right agentpolicy.Capability) bool { return right.Name == "docker.deploy" }) {
			t.Errorf("un droit d'avant a disparu : %+v", stored.Rights)
		}
	})
	t.Run("agent pas encore à jour", func(t *testing.T) {
		for name, current := range map[string]string{"lien vers l'ancienne version": "v0.0.1", "pas de lien": ""} {
			t.Run(name, func(t *testing.T) {
				b := newUpgradeBench(t)
				b.publish(b.private)
				b.migratedAgent(current, "docker.deploy")
				before := policyContent(t, b.place)
				if err := b.upgrade("--" + inUnitFlag); err != nil {
					t.Fatalf("upgrade : %v\n%s", err, b.terminal)
				}
				if policyContent(t, b.place) != before {
					t.Error("la politique a été écrite avant la mise à jour de l'agent")
				}
				if !strings.Contains(b.terminal.String(), "sudo "+brand.ID+" agent grant restic.database") {
					t.Errorf("la ligne à lancer n'est pas dite :\n%s", b.terminal)
				}
			})
		}
	})
	t.Run("déjà posé", func(t *testing.T) {
		b := newUpgradeBench(t)
		b.publish(b.private)
		b.migratedAgent(upgradeTarget, "docker.deploy")
		if err := b.upgrade("--" + inUnitFlag); err != nil {
			t.Fatal(err)
		}
		written := policyContent(t, b.place)
		again := newUpgradeBench(t)
		again.publish(again.private)
		again.paths.agentStateDir, again.place = b.paths.agentStateDir, b.place
		if err := again.upgrade("--" + inUnitFlag); err != nil {
			t.Fatal(err)
		}
		if policyContent(t, b.place) != written {
			t.Error("une seconde montée a réécrit une politique qui a déjà le droit")
		}
	})
}

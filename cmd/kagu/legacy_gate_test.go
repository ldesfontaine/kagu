package main

import (
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// legacyGateSystem est une machine préparée avant le train 269 : les deux
// unités de la porte vzdump provisoire sont là, et chaque geste de root qui
// les retire est noté.
type legacyGateSystem struct {
	quietSystem
	units map[string]bool
}

func newLegacyGateSystem() *legacyGateSystem {
	return &legacyGateSystem{units: map[string]bool{machine.LegacyVzdumpSocketUnit: true, machine.LegacyVzdumpServiceUnit: true}}
}

func (s *legacyGateSystem) ReadUnit(name string) ([]byte, error) {
	if s.units[name] {
		return []byte("[Unit]\n"), nil
	}
	return nil, fs.ErrNotExist
}

func (s *legacyGateSystem) RemoveFile(path string) error {
	if name, found := strings.CutPrefix(path, machine.UnitDir+"/"); found {
		delete(s.units, name)
	}
	return s.quietSystem.RemoveFile(path)
}

// removedTheLegacyGate dit si les gestes notés sont ceux du retrait, dans
// l'ordre : la socket s'arrête, les deux fichiers s'effacent, systemd relit.
func (s *legacyGateSystem) removedTheLegacyGate() bool {
	want := []string{
		"systemctl disable --now " + machine.LegacyVzdumpSocketUnit,
		"remove " + machine.LegacyVzdumpSocket,
		"remove " + machine.UnitDir + "/" + machine.LegacyVzdumpSocketUnit,
		"remove " + machine.UnitDir + "/" + machine.LegacyVzdumpServiceUnit,
		"systemctl daemon-reload",
	}
	start := slices.Index(s.laid, want[0])
	return start >= 0 && len(s.units) == 0 && slices.Equal(s.laid[start:start+len(want)], want)
}

// R-A5-9 : la porte vzdump provisoire ne juge ni ordre ni droit et tourne
// hors de portée des mises à jour : tout geste de root de Kagu sur la machine
// la retire, pas seulement le grant qui pose la porte root.
func TestR_A5_9_TheLegacyVzdumpGateIsRemovedByEveryRootGesture(t *testing.T) {
	gestures := map[string]func(t *testing.T, system *legacyGateSystem){
		"grant": func(t *testing.T, system *legacyGateSystem) {
			stateDir, place := policyState(t)
			if _, err := runPolicyOn(t, place, system, noTerminal, policyGrant, "-state", stateDir, "-yes", "probe.lan"); err != nil {
				t.Fatal(err)
			}
		},
		"revoke": func(t *testing.T, system *legacyGateSystem) {
			stateDir, place := policyState(t, "probe.lan")
			if _, err := runPolicyOn(t, place, system, noTerminal, policyRevoke, "-state", stateDir, "-yes", "probe.lan"); err != nil {
				t.Fatal(err)
			}
		},
		"agent gate update": func(t *testing.T, system *legacyGateSystem) {
			b := newGateBench(t)
			b.placeCopy("the gate in place")
			b.inPlace, b.hasInPlace = mustVersion(t, "v0.0.1"), true
			folder := b.publish("v0.0.2", b.private)
			command := policyCommand{out: io.Discard, openTerminal: noTerminalOpener, euid: 0, system: system}
			if err := runAgentGate([]string{gateUpdateVerb, "--from", folder, "--yes"}, command, b.host); err != nil {
				t.Fatal(err)
			}
		},
		"upgrade": func(t *testing.T, system *legacyGateSystem) {
			b := newUpgradeBench(t)
			b.paths.system = system
			b.publish(b.private)
			if err := b.upgrade("--" + inUnitFlag); err != nil {
				t.Fatalf("upgrade: %v\n%s", err, b.terminal)
			}
		},
	}
	for name, gesture := range gestures {
		t.Run(name, func(t *testing.T) {
			system := newLegacyGateSystem()
			gesture(t, system)
			if !system.removedTheLegacyGate() {
				t.Fatalf("the legacy vzdump gate stands or went the wrong way: units %v, laid %q", system.units, system.laid)
			}
		})
	}
}

// Sans porte provisoire, aucun geste de root n'en défait rien : pas de
// systemctl disable pour une unité qui n'est pas là.
func TestR_A5_9_NoLegacyVzdumpGateMeansNothingToRemove(t *testing.T) {
	system := &legacyGateSystem{units: map[string]bool{}}
	b := newUpgradeBench(t)
	b.paths.system = system
	b.publish(b.private)
	if err := b.upgrade("--" + inUnitFlag); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	if len(system.laid) != 0 {
		t.Fatalf("laid %q", system.laid)
	}
}

// failingDisableSystem refuse l'arrêt de la socket de la porte provisoire.
type failingDisableSystem struct{ *legacyGateSystem }

func (s failingDisableSystem) Run(name string, args ...string) error {
	if name == "systemctl" && len(args) > 0 && args[0] == "disable" {
		return errors.New("systemctl disable refused")
	}
	return s.legacyGateSystem.Run(name, args...)
}

// R-A5-10 : la copie posée est journalisée même quand le retrait de la porte
// provisoire échoue ensuite.
func TestR_A5_10_GateUpdateIsAuditedWhenTheLegacyGateRemovalFails(t *testing.T) {
	b := newGateBench(t)
	b.placeCopy("the gate in place")
	b.inPlace, b.hasInPlace = mustVersion(t, "v0.0.1"), true
	folder := b.publish("v0.0.2", b.private)
	command := policyCommand{out: io.Discard, openTerminal: noTerminalOpener, euid: 0, system: failingDisableSystem{newLegacyGateSystem()}}
	err := runAgentGate([]string{gateUpdateVerb, "--from", folder, "--yes"}, command, b.host)
	if err == nil || !strings.Contains(err.Error(), "disable refused") {
		t.Fatalf("the removal error is lost: %v", err)
	}
	b.copyIs(signedBinary("v0.0.2"))
	if len(b.audited) != 1 || !strings.HasPrefix(b.audited[0], "gate update: ") {
		t.Fatalf("journal: %q", b.audited)
	}
}

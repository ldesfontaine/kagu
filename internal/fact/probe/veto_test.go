package probe_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

// recordingVetoer note chaque sonde que le service passe au crochet du
// déploiement (R-VIE-3).
type recordingVetoer struct {
	mu     sync.Mutex
	failed []probe.Probe
}

func (v *recordingVetoer) ProbeFailed(_ context.Context, found probe.Probe) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.failed = append(v.failed, found)
}

func (v *recordingVetoer) calls() []probe.Probe {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]probe.Probe(nil), v.failed...)
}

// vetoBench : le banc des sondes, un service déclaré sur la machine Kagu et
// le crochet branché.
func vetoBench(t *testing.T) (*bench, *recordingVetoer) {
	t.Helper()
	fixture := newBench(t)
	fixture.addService(t, "svc_local", machine.LocalID)
	vetoer := &recordingVetoer{}
	fixture.service.SetVetoer(vetoer)
	return fixture, vetoer
}

// says rapporte times essais de ce résultat, une seconde d'écart chacun.
func (b *bench) says(t *testing.T, id string, outcome probe.Outcome, times int) {
	t.Helper()
	for range times {
		b.now = b.now.Add(time.Second)
		b.record(t, id, b.now, outcome)
	}
}

// R-VIE-3 : une sonde liée à un service qui passe « Hors ligne » appelle le
// crochet, avec son service ; un hoquet sous le seuil ne l'appelle pas.
func TestR_VIE_3_ALinkedProbeThatGoesDownCallsTheVetoer(t *testing.T) {
	fixture, vetoer := vetoBench(t)
	linked, err := fixture.createWithService(machine.LocalID, "svc_local")
	if err != nil {
		t.Fatal(err)
	}
	fixture.says(t, linked.ID, probe.OutcomeUp, 1)
	fixture.says(t, linked.ID, probe.OutcomeDown, linked.FailureThreshold-1)
	if calls := vetoer.calls(); len(calls) != 0 {
		t.Fatalf("a hiccup under the threshold vetoes nothing: %+v", calls)
	}
	fixture.says(t, linked.ID, probe.OutcomeDown, 1)
	calls := vetoer.calls()
	if len(calls) == 0 {
		t.Fatal("a linked probe that went down did not call the vetoer")
	}
	if calls[0].ID != linked.ID || calls[0].ServiceID != "svc_local" || calls[0].Status != probe.StatusDown {
		t.Fatalf("the vetoer should get the probe as written: %+v", calls[0])
	}
}

// R-VIE-3, sécurité : ce qui ne dit pas « le service tombe » n'appelle jamais
// le crochet. Une sonde libre, un succès ou une nuance de succès, une sonde
// suspendue (un droit retiré par root, pas une panne), un essai rejoué (de
// l'histoire), une sonde en pause.
func TestR_VIE_3_OnlyALinkedProbeThatFailsCallsTheVetoer(t *testing.T) {
	cases := []struct {
		name string
		play func(t *testing.T, fixture *bench, linked probe.Probe)
	}{
		{"sonde libre", func(t *testing.T, fixture *bench, _ probe.Probe) {
			free := fixture.create(t, "libre", "https://libre.example.org/")
			fixture.says(t, free.ID, probe.OutcomeDown, free.FailureThreshold+1)
		}},
		{"en ligne puis dégradée", func(t *testing.T, fixture *bench, linked probe.Probe) {
			fixture.says(t, linked.ID, probe.OutcomeUp, 2)
			fixture.says(t, linked.ID, probe.OutcomeDegraded, 2)
		}},
		{"suspendue", func(t *testing.T, fixture *bench, linked probe.Probe) {
			fixture.says(t, linked.ID, probe.OutcomeUp, 1)
			fixture.now = fixture.now.Add(time.Second)
			fixture.recordResult(t, probe.Result{ProbeID: linked.ID, CheckedAt: fixture.now, Outcome: probe.OutcomeDown, Reason: probe.ReasonLAN, DurationMs: 1})
		}},
		{"essais rejoués", func(t *testing.T, fixture *bench, linked probe.Probe) {
			fixture.says(t, linked.ID, probe.OutcomeUp, 1)
			for range linked.FailureThreshold + 1 {
				fixture.now = fixture.now.Add(time.Second)
				fixture.recordResult(t, probe.Result{ProbeID: linked.ID, CheckedAt: fixture.now, Outcome: probe.OutcomeDown, Replayed: true, DurationMs: 1})
			}
		}},
		{"en pause", func(t *testing.T, fixture *bench, linked probe.Probe) {
			fixture.says(t, linked.ID, probe.OutcomeUp, 1)
			if err := fixture.service.Pause(context.Background(), linked.ID); err != nil {
				t.Fatal(err)
			}
			fixture.says(t, linked.ID, probe.OutcomeDown, linked.FailureThreshold+1)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fixture, vetoer := vetoBench(t)
			linked, err := fixture.createWithService(machine.LocalID, "svc_local")
			if err != nil {
				t.Fatal(err)
			}
			c.play(t, fixture, linked)
			if calls := vetoer.calls(); len(calls) != 0 {
				t.Fatalf("the vetoer was called: %+v", calls)
			}
		})
	}
}

// Sans crochet branché, un échec s'écrit comme avant : nil est toléré.
func TestR_VIE_3_ProbesRecordWithoutAVetoer(t *testing.T) {
	fixture := newBench(t)
	fixture.addService(t, "svc_local", machine.LocalID)
	fixture.service.SetVetoer(nil)
	linked, err := fixture.createWithService(machine.LocalID, "svc_local")
	if err != nil {
		t.Fatal(err)
	}
	fixture.says(t, linked.ID, probe.OutcomeDown, linked.FailureThreshold+1)
	if got := fixture.get(t, linked.ID); got.Status != probe.StatusDown {
		t.Fatalf("status %q, want down", got.Status)
	}
}

package action_test

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Un ordre d'un genre que l'agent n'a pas annoncé est refusé avant tout :
// aucun run écrit, rien de signé ni de mis en file, rien dans l'audit. Le refus
// dit « Mettre à jour l'agent » (action.agent_outdated). Seul ce que l'agent
// annonce compte : un agent qui n'annonce rien ne reçoit rien, agent.update
// compris.
func TestR_B2_8_AnOrderOfAKindNotAnnouncedIsRefusedBeforeSending(t *testing.T) {
	cases := map[string]struct {
		announced string
		refused   []agentwire.Kind
		sent      []agentwire.Kind
	}{
		"ping only": {
			announced: "agent.ping@1",
			refused:   []agentwire.Kind{agentwire.KindDockerDeploy, agentwire.KindAgentUpdate, agentwire.KindResticBackup},
			sent:      []agentwire.Kind{agentwire.KindAgentPing},
		},
		"another kind only": {
			announced: "docker.deploy@1",
			refused:   []agentwire.Kind{agentwire.KindAgentPing},
		},
		// ARB-40 : docker.update s'est élargi comme docker.deploy ; un agent
		// qui l'annonce au numéro d'avant ne le reçoit pas.
		"docker.update before its folder": {
			announced: "agent.ping@1,docker.deploy@2,docker.update@1,sealed_secret@1",
			refused:   []agentwire.Kind{agentwire.KindDockerUpdate},
			sent:      []agentwire.Kind{agentwire.KindAgentPing},
		},
		// ARB-97 : un seul numéro par genre ; @2 des deux genres, c'est le
		// dossier sans `files` : aucun déploiement, fichier ou non.
		"docker.deploy and docker.update at 2": {
			announced: "agent.ping@1,docker.deploy@2,docker.update@2,sealed_secret@1",
			refused:   []agentwire.Kind{agentwire.KindDockerDeploy, agentwire.KindDockerUpdate},
			sent:      []agentwire.Kind{agentwire.KindAgentPing},
		},
		// ARB-104 : @4 est brûlé, les agents des trains 124 à 126 l'annoncent
		// pour un docker.deploy qui ne lit pas les commandes d'avant ; un
		// numéro annoncé ne se réemploie pas, @4 des deux genres ne reçoit rien.
		"docker.deploy and docker.update at 4": {
			announced: "agent.ping@1,docker.deploy@4,docker.update@4,sealed_secret@1",
			refused:   []agentwire.Kind{agentwire.KindDockerDeploy, agentwire.KindDockerUpdate},
			sent:      []agentwire.Kind{agentwire.KindAgentPing},
		},
		"nothing announced": {
			refused: agentwire.OrderKinds(),
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			if err := b.machines.NoteOrderKinds(context.Background(), b.agentID, c.announced); err != nil {
				t.Fatal(err)
			}
			for _, kind := range c.refused {
				_, err := b.service.Send(operator(), machineID, kind, readableParams(t, kind))
				if key, _ := refusal.KeyOf(err); !errors.Is(err, action.ErrAgentOutdated) || key != "action.agent_outdated" {
					t.Errorf("%s: %v (key %q)", kind, err, key)
				}
			}
			events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 10, ObjectKind: audit.ObjectAction})
			if runs := b.runs(t); len(runs) != 0 || len(b.pusher.sent) != 0 || err != nil || len(events) != 0 {
				t.Fatalf("a refused order left a trace: %d runs, %d sent, %d audited, %v", len(runs), len(b.pusher.sent), len(events), err)
			}
			for _, kind := range c.sent {
				if run, err := b.service.Send(operator(), machineID, kind, nil); err != nil || run.State != action.StateSent {
					t.Errorf("%s, announced: %+v, %v", kind, run, err)
				}
			}
		})
	}
}

// R-B2-8 : tout genre élargi (Revision > 1) est refusé avant l'envoi à un agent
// qui l'annonce au numéro d'avant, et l'agent de ce binaire l'annonce à son
// numéro exact. Un genre à venir n'a pas à y penser : le registre est parcouru.
func TestR_B2_8_EveryWidenedKindIsRefusedBelowItsRevision(t *testing.T) {
	current := agentwire.AnnouncedKinds()
	for _, kind := range agentwire.OrderKinds() {
		spec, ok := agentwire.SpecOf(kind)
		if !ok {
			t.Fatalf("%s is not in the registry", kind)
		}
		if spec.Revision <= 1 {
			continue
		}
		t.Run(string(kind), func(t *testing.T) {
			if current[string(kind)] != spec.Revision {
				t.Fatalf("the agent announces %s@%d, the registry says @%d", kind, current[string(kind)], spec.Revision)
			}
			announced := make([]string, 0, len(current))
			for name, revision := range current {
				if name == string(kind) {
					revision = spec.Revision - 1
				}
				announced = append(announced, fmt.Sprintf("%s@%d", name, revision))
			}
			sort.Strings(announced)
			b := newBench(t)
			if err := b.machines.NoteOrderKinds(context.Background(), b.agentID, strings.Join(announced, ",")); err != nil {
				t.Fatal(err)
			}
			_, err := b.service.Send(operator(), machineID, kind, readableParams(t, kind))
			if key, _ := refusal.KeyOf(err); !errors.Is(err, action.ErrAgentOutdated) || key != "action.agent_outdated" {
				t.Fatalf("%s@%d: %v (key %q)", kind, spec.Revision-1, err, key)
			}
			if runs := b.runs(t); len(runs) != 0 || len(b.pusher.sent) != 0 {
				t.Fatalf("a refused order left a trace: %d runs, %d sent", len(runs), len(b.pusher.sent))
			}
		})
	}
}

package action_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const chainSubject = "deploy:test"

var errLinkJudged = errors.New("the run did not succeed")

// pingLink est un maillon qui envoie agent.ping et compte ses envois ; il
// passe si le run a réussi.
func pingLink(b *bench, key step.Key, sends *int) action.Link {
	return action.Link{
		Key: key,
		Send: func(ctx context.Context) (action.Run, error) {
			*sends++
			return b.service.Ping(ctx, machineID)
		},
		Judge: func(run action.Run) error {
			if run.State != action.StateSucceeded {
				return errLinkJudged
			}
			return nil
		},
	}
}

// chainInBackground lance Chain et rend le canal de son erreur.
func chainInBackground(ctx context.Context, b *bench, links []action.Link) <-chan error {
	done := make(chan error, 1)
	service := b.service
	go func() { done <- service.Chain(ctx, chainSubject, links) }()
	return done
}

// sentRuns rend les runs envoyés dont l'agent n'a encore rien dit.
func sentRuns(t *testing.T, b *bench) []string {
	t.Helper()
	var sent []string
	for _, run := range b.runs(t) {
		if run.State == action.StateSent {
			sent = append(sent, run.ID)
		}
	}
	return sent
}

// awaitSentRun attend qu'un ordre de la chaîne soit parti et rend son run.
func awaitSentRun(t *testing.T, b *bench) string {
	t.Helper()
	var sent []string
	waittest.Until(t, "an order of the chain is sent", func() bool {
		sent = sentRuns(t, b)
		return len(sent) == 1
	})
	return sent[0]
}

// answerUntilDone tient lieu de l'agent : il dit réussi tout run envoyé,
// jusqu'à ce que la chaîne rende son erreur.
func answerUntilDone(t *testing.T, b *bench, done <-chan error) error {
	t.Helper()
	var chainErr error
	waittest.Until(t, "the chain ends", func() bool {
		for _, runID := range sentRuns(t, b) {
			report(t, b, runID, agentwire.ActionSucceeded, "")
		}
		select {
		case chainErr = <-done:
			return true
		default:
			return false
		}
	})
	return chainErr
}

// Critère 18 d'E3 : serve s'arrête dès que l'ordre du premier maillon est
// parti, avant son issue, et repart ; le premier n'est jamais renvoyé, le
// second part une fois.
func TestR_E3_18_RestartDuringAWaitSendsNoOrderTwice(t *testing.T) {
	b := newBench(t)
	var firstSends, secondSends int
	links := func() []action.Link {
		return []action.Link{pingLink(b, "step.test.first", &firstSends), pingLink(b, "step.test.second", &secondSends)}
	}

	stopped, stop := context.WithCancel(operator())
	stoppedAfterSend := links()
	send := stoppedAfterSend[0].Send
	stoppedAfterSend[0].Send = func(ctx context.Context) (action.Run, error) {
		run, err := send(ctx)
		stop()
		return run, err
	}
	if err := b.service.Chain(stopped, chainSubject, stoppedAfterSend); !errors.Is(err, context.Canceled) {
		t.Fatalf("serve stopped: %v", err)
	}

	b.service = b.serve(slog.New(slog.DiscardHandler))
	done := chainInBackground(operator(), b, links())
	if err := answerUntilDone(t, b, done); err != nil {
		t.Fatalf("chain after restart: %v", err)
	}
	if firstSends != 1 || secondSends != 1 || len(b.pusher.sent) != 2 {
		t.Fatalf("sends: first %d, second %d, orders %d", firstSends, secondSends, len(b.pusher.sent))
	}

	// Rappelée une fois finie, la chaîne n'envoie plus rien.
	if err := b.service.Chain(operator(), chainSubject, links()); err != nil || len(b.pusher.sent) != 2 {
		t.Fatalf("chain done: %v, orders %d", err, len(b.pusher.sent))
	}
}

// Critère 18 d'E3 : un premier maillon jugé en échec arrête la chaîne, le
// second ne part pas, ni à cet appel ni après un redémarrage.
func TestR_E3_18_AFailedLinkStopsTheChain(t *testing.T) {
	b := newBench(t)
	var firstSends, secondSends int
	links := []action.Link{pingLink(b, "step.test.first", &firstSends), pingLink(b, "step.test.second", &secondSends)}

	done := chainInBackground(operator(), b, links)
	report(t, b, awaitSentRun(t, b), agentwire.ActionFailed, agentwire.ReasonProducerFailed)
	if err := <-done; !errors.Is(err, errLinkJudged) {
		t.Fatalf("judged failed: %v", err)
	}

	b.service = b.serve(slog.New(slog.DiscardHandler))
	if err := b.service.Chain(operator(), chainSubject, links); !errors.Is(err, action.ErrLinkFailed) {
		t.Fatalf("after restart: %v", err)
	}
	if firstSends != 1 || secondSends != 0 || len(b.pusher.sent) != 1 {
		t.Fatalf("sends: first %d, second %d, orders %d", firstSends, secondSends, len(b.pusher.sent))
	}
	written, err := b.db.ChainSteps(context.Background(), chainSubject)
	if err != nil || len(written) != 1 || written[0].State != step.StateFailed {
		t.Fatalf("steps: %+v %v", written, err)
	}
}

// Un ordre qui ne part pas (aucune clé de serveur) arrête la chaîne sur une
// étape échouée, sans run à relire.
func TestChain_AnOrderThatCannotLeaveStopsTheChain(t *testing.T) {
	b := newBench(t)
	b.service.SetKey(nil)
	var firstSends, secondSends int
	links := []action.Link{pingLink(b, "step.test.first", &firstSends), pingLink(b, "step.test.second", &secondSends)}
	if err := b.service.Chain(operator(), chainSubject, links); !errors.Is(err, action.ErrNoServerKey) {
		t.Fatalf("chain: %v", err)
	}
	written, err := b.db.ChainSteps(context.Background(), chainSubject)
	if err != nil || len(written) != 1 || written[0].State != step.StateFailed || written[0].RunID != "" || secondSends != 0 {
		t.Fatalf("steps: %+v %v, second sent %d", written, err, secondSends)
	}
}

// failingWrites tient lieu d'un serve qui meurt : les écritures d'étape que
// refuse rejette ne se font jamais.
type failingWrites struct {
	*store.DB
	refuse func(action.LinkStep) bool
}

var errServeDied = errors.New("serve died before this write")

func (f failingWrites) SetChainStep(ctx context.Context, subject string, link action.LinkStep) error {
	if f.refuse(link) {
		return errServeDied
	}
	return f.DB.SetChainStep(ctx, subject, link)
}

// diesAfter lance le premier maillon sur une base qui perd les écritures que
// refuse rejette, puis relance serve sur la vraie base et rappelle la chaîne.
func diesAfter(t *testing.T, b *bench, refuse func(action.LinkStep) bool, first action.Link, links []action.Link) error {
	t.Helper()
	b.store = failingWrites{DB: b.db, refuse: refuse}
	b.service = b.serve(slog.New(slog.DiscardHandler))
	if err := b.service.Chain(operator(), chainSubject, []action.Link{first}); !errors.Is(err, errServeDied) {
		t.Fatalf("serve died: %v", err)
	}
	b.store = b.db
	b.service = b.serve(slog.New(slog.DiscardHandler))
	// Borné : un ordre renvoyé attendrait un agent qui ne répond pas.
	bounded, cancel := context.WithTimeout(operator(), waitBound)
	defer cancel()
	return b.service.Chain(bounded, chainSubject, links)
}

// Critère 18 d'E3, la fenêtre : serve meurt entre l'écriture de l'étape et
// l'envoi, ou entre l'envoi et l'écriture de son run. Au redémarrage, on ne
// sait pas si l'ordre est parti : la chaîne s'arrête en échec, rien ne part.
func TestR_E3_18_AnUnknownRunNeverResends(t *testing.T) {
	onlyThePreWrite := func(link action.LinkStep) bool {
		return link.State != step.StateRunning || link.RunID != ""
	}
	t.Run("before the sending", func(t *testing.T) {
		b := newBench(t)
		var firstSends, secondSends int
		links := []action.Link{pingLink(b, "step.test.first", &firstSends), pingLink(b, "step.test.second", &secondSends)}
		dying := links[0]
		dying.Send = func(context.Context) (action.Run, error) { return action.Run{}, errServeDied }
		if err := diesAfter(t, b, onlyThePreWrite, dying, links); !errors.Is(err, action.ErrLinkInterrupted) {
			t.Fatalf("after restart: %v", err)
		}
		expectStoppedUnsent(t, b, firstSends+secondSends, 0)
	})
	t.Run("after the sending", func(t *testing.T) {
		b := newBench(t)
		var firstSends, secondSends int
		links := []action.Link{pingLink(b, "step.test.first", &firstSends), pingLink(b, "step.test.second", &secondSends)}
		theRunID := func(link action.LinkStep) bool { return link.RunID != "" }
		if err := diesAfter(t, b, theRunID, links[0], links); !errors.Is(err, action.ErrLinkInterrupted) {
			t.Fatalf("after restart: %v", err)
		}
		expectStoppedUnsent(t, b, firstSends+secondSends, 1)
	})
}

// expectStoppedUnsent : la chaîne est arrêtée sur son premier maillon, en
// échec, sans run, et seuls ces ordres sont partis.
func expectStoppedUnsent(t *testing.T, b *bench, sends, orders int) {
	t.Helper()
	if sends != orders || len(b.pusher.sent) != orders {
		t.Fatalf("sends %d, orders %d, want %d", sends, len(b.pusher.sent), orders)
	}
	written, err := b.db.ChainSteps(context.Background(), chainSubject)
	if err != nil || len(written) != 1 || written[0].State != step.StateFailed || written[0].RunID != "" {
		t.Fatalf("steps: %+v %v", written, err)
	}
}

// Le détail d'une étape refusée garde la clé et les noms qui tiennent dans la
// borne ; il se relit à l'identique.
func TestLinkStepDetailKeepsTheRefusalAndTheNamesThatFit(t *testing.T) {
	link := action.LinkStep{Refusal: "deploy.variable_missing", Names: []string{"A_KEY", "B_KEY"}}
	key, names := action.ReadDetail(link.Detail())
	if key != "deploy.variable_missing" || !slices.Equal(names, link.Names) {
		t.Fatalf("read back %q %v", key, names)
	}
	if got := (action.LinkStep{}).Detail(); got != "" {
		t.Fatalf("a step without refusal has detail %q", got)
	}
	long := action.LinkStep{Refusal: "deploy.variable_missing"}
	for range 50 {
		long.Names = append(long.Names, "A_VERY_LONG_VARIABLE_NAME")
	}
	if got := len([]rune(long.Detail())); got > step.MaxDetailRunes {
		t.Fatalf("detail of %d runes, over the %d bound", got, step.MaxDetailRunes)
	}
}

package verbrequest_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
)

var start = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

type counter struct{ changes atomic.Int32 }

func (c *counter) VerbRequestsChanged() { c.changes.Add(1) }

type bench struct {
	*verbrequest.Service
	now     *time.Time
	changes *counter
	tokenID string
}

func newBench(t *testing.T) bench {
	t.Helper()
	db := storetest.Open(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, token, err := apitoken.New(db, logger).Create(context.Background(), apitoken.Request{Client: "test", Name: "agent", Scope: apitoken.ScopeWrite})
	if err != nil {
		t.Fatal(err)
	}
	now := start
	service := verbrequest.New(db, logger)
	service.SetClock(func() time.Time { return now })
	changes := &counter{}
	service.SetWatcher(changes)
	return bench{Service: service, now: &now, changes: changes, tokenID: token.ID}
}

func (b bench) submission(machineID string) verbrequest.Submission {
	return verbrequest.Submission{
		Verb: "machine.delete", ObjectName: machineID, Params: map[string]string{"id": machineID},
		TokenID: b.tokenID, TokenName: "agent", OnBehalfOf: "alice",
	}
}

// Redemander la même chose pendant qu'elle attend rend la même demande, sans
// rien ajouter ni annoncer de nouveau.
func TestSubmit_AnIdenticalPendingRequestIsReturnedNotDuplicated(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	first, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.Submit(ctx, b.submission("m1"))
	if err != nil || second.ID != first.ID {
		t.Fatalf("second : %+v %v, attendu %s", second, err, first.ID)
	}
	pending, _ := b.ListPending(ctx)
	if len(pending) != 1 || b.changes.changes.Load() != 1 {
		t.Fatalf("%d demandes, %d annonces", len(pending), b.changes.changes.Load())
	}
	if first.ExpiresAt.Sub(first.CreatedAt) != verbrequest.TTL {
		t.Fatalf("délai : %v", first.ExpiresAt.Sub(first.CreatedAt))
	}
}

// Un agent qui boucle sur des machines différentes est borné.
func TestSubmit_ATokenCannotFloodTheOperator(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	for i := range verbrequest.MaxPendingPerToken {
		if _, err := b.Submit(ctx, b.submission(fmt.Sprintf("m%d", i))); err != nil {
			t.Fatalf("demande %d : %v", i, err)
		}
	}
	if _, err := b.Submit(ctx, b.submission("une-de-trop")); !errors.Is(err, verbrequest.ErrTooMany) {
		t.Fatalf("got %v, want ErrTooMany", err)
	}
	// Retrouver une demande qui attend déjà ne dépasse rien.
	if _, err := b.Submit(ctx, b.submission("m0")); err != nil {
		t.Fatalf("la même demande : %v", err)
	}
}

// Deux confirmations simultanées : une seule gagne, l'autre voit une demande
// déjà décidée.
func TestConfirm_OnlyOneOfTwoSimultaneousConfirmationsWins(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	request, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	var wins, refused atomic.Int32
	var wait sync.WaitGroup
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := b.Confirm(ctx, request.ID, offeredAll, holdsAlways)
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, verbrequest.ErrDecided):
				refused.Add(1)
			default:
				t.Errorf("confirm : %v", err)
			}
		}()
	}
	wait.Wait()
	if wins.Load() != 1 || refused.Load() != 7 {
		t.Fatalf("%d gagnent, %d refusées", wins.Load(), refused.Load())
	}
}

func TestConfirm_RefusesAnExpiredAndAnUnknownRequest(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	request, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	*b.now = start.Add(verbrequest.TTL)
	if _, err := b.Confirm(ctx, request.ID, offeredAll, holdsAlways); !errors.Is(err, verbrequest.ErrExpired) {
		t.Fatalf("échue : %v", err)
	}
	if _, err := b.Reject(ctx, request.ID); !errors.Is(err, verbrequest.ErrExpired) {
		t.Fatalf("échue, refus : %v", err)
	}
	if _, err := b.Confirm(ctx, "inconnue", offeredAll, holdsAlways); !errors.Is(err, verbrequest.ErrNotFound) {
		t.Fatalf("inconnue : %v", err)
	}
}

// Une demande échue libère la place du jeton.
func TestSubmit_AnExpiredRequestFreesTheCeiling(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	for i := range verbrequest.MaxPendingPerToken {
		if _, err := b.Submit(ctx, b.submission(fmt.Sprintf("m%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	*b.now = start.Add(verbrequest.TTL + time.Second)
	if _, err := b.Submit(ctx, b.submission("neuve")); err != nil {
		t.Fatalf("après échéance : %v", err)
	}
}

func offeredAll(string) bool { return true }

func holdsAlways(verbrequest.Request) (bool, error) { return true, nil }

// Un verbe retiré du registre depuis le dépôt de la demande : la confirmation
// la refuse (elle ne reste pas en attente), rien n'est rejoué, et une seconde
// tentative la voit décidée.
func TestConfirm_ARequestOfARemovedVerbIsRefusedNotReplayed(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	request, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	offeredNothing := func(string) bool { return false }
	if _, err := b.Confirm(ctx, request.ID, offeredNothing, holdsAlways); !errors.Is(err, verbrequest.ErrVerbRemoved) {
		t.Fatalf("verbe retiré : %v", err)
	}
	if pending, _ := b.ListPending(ctx); len(pending) != 0 {
		t.Fatalf("la demande reste en attente : %+v", pending)
	}
	if _, err := b.Confirm(ctx, request.ID, offeredAll, holdsAlways); !errors.Is(err, verbrequest.ErrDecided) {
		t.Fatalf("seconde confirmation : %v", err)
	}
}

// R-A4-16 : un jeton qui ne tient plus clôt la demande « caduque » ; elle ne
// reste pas en attente, ne se confirme plus, et l'audit garde la clôture.
func TestConfirm_ARequestWhoseTokenNoLongerHoldsLapses(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	request, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	notHolding := func(verbrequest.Request) (bool, error) { return false, nil }
	if _, err := b.Confirm(ctx, request.ID, offeredAll, notHolding); !errors.Is(err, verbrequest.ErrLapsed) {
		t.Fatalf("jeton qui ne tient plus : %v", err)
	}
	if pending, _ := b.ListPending(ctx); len(pending) != 0 {
		t.Fatalf("la demande reste en attente : %+v", pending)
	}
	if _, err := b.Confirm(ctx, request.ID, offeredAll, holdsAlways); !errors.Is(err, verbrequest.ErrDecided) {
		t.Fatalf("confirmation d'une demande caduque : %v", err)
	}
}

// Une erreur en relisant le jeton n'est ni une confirmation ni une clôture :
// la demande attend toujours.
func TestConfirm_AFailureRereadingTheTokenLeavesTheRequestWaiting(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	request, err := b.Submit(ctx, b.submission("m1"))
	if err != nil {
		t.Fatal(err)
	}
	broken := errors.New("base indisponible")
	if _, err := b.Confirm(ctx, request.ID, offeredAll, func(verbrequest.Request) (bool, error) { return false, broken }); !errors.Is(err, broken) {
		t.Fatalf("erreur de relecture : %v", err)
	}
	if pending, _ := b.ListPending(ctx); len(pending) != 1 {
		t.Fatalf("la demande n'attend plus : %+v", pending)
	}
}

func (b bench) submitAndReject(t *testing.T, machineID string) {
	t.Helper()
	request, err := b.Submit(context.Background(), b.submission(machineID))
	if err != nil {
		t.Fatalf("dépôt de %s : %v", machineID, err)
	}
	if _, err := b.Reject(context.Background(), request.ID); err != nil {
		t.Fatalf("refus de %s : %v", machineID, err)
	}
}

// R-G2-9 : trois demandes refusées par une personne dans l'heure suspendent
// les demandes du jeton ; « Relancer » les rouvre. Une demande échue, caduque
// ou refusée parce que son verbe a quitté le registre ne compte pas.
func TestR_G2_9_ThreeRefusalsInAnHourSuspendTheTokenRequests(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	for _, machineID := range []string{"m1", "m2", "m3"} {
		b.submitAndReject(t, machineID)
	}
	if _, err := b.Submit(ctx, b.submission("m4")); !errors.Is(err, verbrequest.ErrSuspended) {
		t.Fatalf("quatrième demande : %v, attendu ErrSuspended", err)
	}
	// Même une demande déjà déposée n'est pas rendue à un jeton suspendu.
	if _, err := b.Submit(ctx, b.submission("m1")); !errors.Is(err, verbrequest.ErrSuspended) {
		t.Fatalf("redépôt : %v", err)
	}
	if err := b.Resume(ctx, b.tokenID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Submit(ctx, b.submission("m4")); err != nil {
		t.Fatalf("après « Relancer » : %v", err)
	}
	// Relancé, les refus d'avant sont oubliés : deux de plus ne suspendent pas.
	b.submitAndReject(t, "m5")
	b.submitAndReject(t, "m6")
	if _, err := b.Submit(ctx, b.submission("m7")); err != nil {
		t.Fatalf("deux refus après relance : %v", err)
	}
}

func TestR_G2_9_RefusalsOlderThanAnHourDoNotCount(t *testing.T) {
	b := newBench(t)
	b.submitAndReject(t, "m1")
	b.submitAndReject(t, "m2")
	*b.now = start.Add(verbrequest.RefusalWindow + time.Second)
	b.submitAndReject(t, "m3")
	if _, err := b.Submit(context.Background(), b.submission("m4")); err != nil {
		t.Fatalf("refus hors de l'heure : %v", err)
	}
}

func TestR_G2_9_ExpiredLapsedAndRemovedVerbRequestsDoNotCount(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	notHolding := func(verbrequest.Request) (bool, error) { return false, nil }
	offeredNothing := func(string) bool { return false }
	for i := range 4 {
		machineID := fmt.Sprintf("m%d", i)
		request, err := b.Submit(ctx, b.submission(machineID))
		if err != nil {
			t.Fatal(err)
		}
		switch i % 3 {
		case 0:
			_, err = b.Confirm(ctx, request.ID, offeredNothing, holdsAlways)
			if !errors.Is(err, verbrequest.ErrVerbRemoved) {
				t.Fatalf("verbe retiré : %v", err)
			}
		case 1:
			_, err = b.Confirm(ctx, request.ID, offeredAll, notHolding)
			if !errors.Is(err, verbrequest.ErrLapsed) {
				t.Fatalf("caduque : %v", err)
			}
		case 2:
			*b.now = b.now.Add(verbrequest.TTL + time.Second)
			b.Sweep(ctx)
		}
	}
	if _, err := b.Submit(ctx, b.submission("neuve")); err != nil {
		t.Fatalf("jeton suspendu sans refus de personne : %v", err)
	}
}

// La suspension est celle d'un jeton : un autre jeton continue de déposer, et
// un jeton inconnu ne se relance pas.
func TestR_G2_9_SuspensionBelongsToOneTokenAndResumeNeedsAToken(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	for _, machineID := range []string{"m1", "m2", "m3"} {
		b.submitAndReject(t, machineID)
	}
	if err := b.Resume(ctx, "inconnu"); !errors.Is(err, verbrequest.ErrNotFound) {
		t.Fatalf("jeton inconnu : %v", err)
	}
}

// « Relancer » un jeton qui n'est pas suspendu ne change rien : refus 409, ni
// audit, ni annonce, et les refus en cours du jeton restent comptés.
func TestR_G2_9_ResumingATokenThatIsNotSuspendedChangesNothing(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	b.submitAndReject(t, "m1")
	b.submitAndReject(t, "m2")
	announced := b.changes.changes.Load()

	if err := b.Resume(ctx, b.tokenID); !errors.Is(err, verbrequest.ErrNotSuspended) {
		t.Fatalf("jeton non suspendu : %v, attendu ErrNotSuspended", err)
	}
	if got := b.changes.changes.Load(); got != announced {
		t.Fatalf("%d annonces de plus, aucune attendue", got-announced)
	}
	// Les deux refus ne sont pas effacés : le troisième suspend encore.
	b.submitAndReject(t, "m3")
	if _, err := b.Submit(ctx, b.submission("m4")); !errors.Is(err, verbrequest.ErrSuspended) {
		t.Fatalf("après le troisième refus : %v, attendu ErrSuspended", err)
	}
}

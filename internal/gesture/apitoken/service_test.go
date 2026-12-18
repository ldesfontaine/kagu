package apitoken_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

var testNow = time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)

// clock est une horloge que le test avance.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func newService(t *testing.T) (*apitoken.Service, *clock, *store.DB, *bytes.Buffer) {
	t.Helper()
	db := storetest.Open(t)
	var logs bytes.Buffer
	service := apitoken.New(db, slog.New(slog.NewTextHandler(&logs, nil)))
	tick := &clock{now: testNow}
	service.SetClock(tick.Now)
	return service, tick, db, &logs
}

// La machine Kagu, enregistrée par storetest.SaveLocalMachine.
const machineLocal = machine.LocalID

func TestCreate_DefaultsToReadAndNinetyDays(t *testing.T) {
	service, _, _, logs := newService(t)
	ctx := context.Background()
	cleartext, token, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "  mcp-maison  "})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cleartext, brand.APITokenScheme) || len(cleartext) < 40 {
		t.Fatalf("cleartext %q", cleartext)
	}
	if token.Scope != apitoken.ScopeRead || token.Name != "mcp-maison" || !token.ExpiresAt.Equal(testNow.Add(90*24*time.Hour)) {
		t.Fatalf("token %+v", token)
	}
	if token.Hash == cleartext || strings.Contains(token.Hash, cleartext) || !strings.HasPrefix(cleartext, strings.TrimSuffix(token.Masked(), "…")) {
		t.Fatalf("hash %q, masked %q", token.Hash, token.Masked())
	}
	if strings.Contains(logs.String(), cleartext) {
		t.Fatal("the process log carries the token")
	}
	verified, err := service.Verify(ctx, cleartext)
	if err != nil || verified.ID != token.ID {
		t.Fatalf("verify: %+v %v", verified, err)
	}
	// Deux tirages ne donnent jamais le même jeton.
	other, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "autre"})
	if err != nil || other == cleartext {
		t.Fatalf("second token %q %v", other, err)
	}
}

func TestCreate_RefusesWhatTheListDoesNotOffer(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	cases := map[string]struct {
		request apitoken.Request
		want    error
	}{
		"empty name":        {apitoken.Request{Client: "test", Name: "   "}, apitoken.ErrNameInvalid},
		"long name":         {apitoken.Request{Client: "test", Name: strings.Repeat("é", apitoken.MaxNameLength+1)}, apitoken.ErrNameInvalid},
		"control in name":   {apitoken.Request{Client: "test", Name: "a\x1bb"}, apitoken.ErrNameInvalid},
		"verbs on read":     {apitoken.Request{Client: "test", Name: "x", Verbs: []string{"probe.pause"}}, apitoken.ErrVerbsNeedWrite},
		"unknown verb":      {apitoken.Request{Client: "test", Name: "x", Scope: apitoken.ScopeWrite, Verbs: []string{"machine.rename"}}, apitoken.ErrVerbUnknown},
		"unknown scope":     {apitoken.Request{Client: "test", Name: "x", Scope: "admin"}, apitoken.ErrScopeInvalid},
		"a year":            {apitoken.Request{Client: "test", Name: "x", Days: new(365)}, apitoken.ErrLifetimeInvalid},
		"no expiry":         {apitoken.Request{Client: "test", Name: "x", Days: new(0)}, apitoken.ErrLifetimeInvalid},
		"unlisted lifetime": {apitoken.Request{Client: "test", Name: "x", Days: new(14)}, apitoken.ErrLifetimeInvalid},
		"negative":          {apitoken.Request{Client: "test", Name: "x", Days: new(-1)}, apitoken.ErrLifetimeInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := service.Create(ctx, c.request); !errors.Is(err, c.want) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
		})
	}
	if tokens, _ := service.List(ctx); len(tokens) != 0 {
		t.Fatalf("a refused request left %d token(s)", len(tokens))
	}
}

func TestCreate_EveryOfferedLifetimeWorks(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	for _, days := range apitoken.Lifetimes() {
		_, token, err := service.Create(ctx, apitoken.Request{Client: "test", Name: fmt.Sprintf("durée %d", days), Days: new(days)})
		if err != nil {
			t.Fatalf("%d days: %v", days, err)
		}
		if !token.ExpiresAt.Equal(testNow.Add(time.Duration(days) * 24 * time.Hour)) {
			t.Fatalf("%d days: expires %v", days, token.ExpiresAt)
		}
	}
}

func TestCreate_StopsAtTheCeilingAndARevocationFreesASlot(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	var first apitoken.Token
	for i := range apitoken.MaxTokens {
		_, token, err := service.Create(ctx, apitoken.Request{Client: "test", Name: fmt.Sprintf("jeton %d", i)})
		if err != nil {
			t.Fatalf("token %d: %v", i, err)
		}
		if i == 0 {
			first = token
		}
	}
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "de trop"}); !errors.Is(err, apitoken.ErrTooMany) {
		t.Fatalf("over the ceiling: %v", err)
	}
	if err := service.Revoke(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "à nouveau"}); err != nil {
		t.Fatalf("after a revocation: %v", err)
	}
}

// Vingt créations simultanées ne passent pas toutes sur les dernières places.
func TestCreate_TheCeilingHoldsUnderConcurrency(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	const attempts = 24
	results := make(chan error, attempts)
	var wait sync.WaitGroup
	for attempt := range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: fmt.Sprintf("course %d", attempt)})
			results <- err
		}()
	}
	wait.Wait()
	close(results)
	created, refused := 0, 0
	for err := range results {
		switch {
		case err == nil:
			created++
		case errors.Is(err, apitoken.ErrTooMany):
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if created != apitoken.MaxTokens || refused != attempts-apitoken.MaxTokens {
		t.Fatalf("created %d, refused %d", created, refused)
	}
	if tokens, _ := service.List(ctx); len(tokens) != apitoken.MaxTokens {
		t.Fatalf("%d tokens stored", len(tokens))
	}
}

func TestVerify_RefusesUnknownRevokedAndExpiredTheSameWay(t *testing.T) {
	service, tick, _, _ := newService(t)
	ctx := context.Background()
	if _, err := service.Verify(ctx, brand.APITokenScheme+"inconnu"); !errors.Is(err, apitoken.ErrInvalid) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := service.Verify(ctx, ""); !errors.Is(err, apitoken.ErrInvalid) {
		t.Fatalf("empty: %v", err)
	}
	revoked, token, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "révoqué"})
	if err := service.Revoke(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Verify(ctx, revoked); !errors.Is(err, apitoken.ErrInvalid) {
		t.Fatalf("revoked: %v", err)
	}
	if err := service.Revoke(ctx, token.ID); !errors.Is(err, apitoken.ErrNotFound) {
		t.Fatalf("revoke twice: %v", err)
	}
	short, _, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "court", Days: new(30)})
	long, _, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "long", Days: new(90)})
	tick.now = testNow.Add(30 * 24 * time.Hour)
	if _, err := service.Verify(ctx, short); !errors.Is(err, apitoken.ErrInvalid) {
		t.Fatalf("expired at its deadline: %v", err)
	}
	if _, err := service.Verify(ctx, long); err != nil {
		t.Fatalf("not expired yet: %v", err)
	}
	if tokens, _ := service.List(ctx); len(tokens) != 1 {
		t.Fatalf("an expired token is still listed: %+v", tokens)
	}
}

// Le dernier usage se note au plus une fois par minute : un client qui
// enchaîne les lectures n'écrit pas à chacune.
func TestVerify_NotesTheLastUseAtMostOncePerMinute(t *testing.T) {
	service, tick, db, _ := newService(t)
	ctx := context.Background()
	cleartext, token, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "lecteur"})
	lastUsed := func() time.Time {
		t.Helper()
		stored, err := db.GetAPIToken(ctx, ident.HashToken(cleartext))
		if err != nil {
			t.Fatal(err)
		}
		return stored.LastUsedAt
	}
	if !lastUsed().IsZero() {
		t.Fatal("never used yet")
	}
	if _, err := service.Verify(ctx, cleartext); err != nil {
		t.Fatal(err)
	}
	first := lastUsed()
	if !first.Equal(testNow.Truncate(time.Second)) {
		t.Fatalf("first use %v", first)
	}
	tick.now = testNow.Add(30 * time.Second)
	if _, err := service.Verify(ctx, cleartext); err != nil {
		t.Fatal(err)
	}
	if got := lastUsed(); !got.Equal(first) {
		t.Fatalf("written again within the minute: %v", got)
	}
	tick.now = testNow.Add(61 * time.Second)
	verified, err := service.Verify(ctx, cleartext)
	if err != nil || !verified.LastUsedAt.Equal(tick.now) || verified.ID != token.ID {
		t.Fatalf("after the minute: %+v %v", verified, err)
	}
	if got := lastUsed(); !got.Equal(tick.now.Truncate(time.Second)) {
		t.Fatalf("not written after the minute: %v", got)
	}
}

func TestRevokeAll_CountsTheLiveTokensAndLeavesNothing(t *testing.T) {
	service, tick, _, _ := newService(t)
	ctx := context.Background()
	live, _, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "vivant"})
	other, _, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "autre", Days: new(90)})
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "court", Days: new(30)}); err != nil {
		t.Fatal(err)
	}
	tick.now = testNow.Add(31 * 24 * time.Hour)
	// Le jeton de 90 jours vit encore, celui de 30 est échu.
	revoked, err := service.RevokeAll(ctx)
	if err != nil || revoked != 2 {
		t.Fatalf("revoked %d, %v", revoked, err)
	}
	for _, cleartext := range []string{live, other} {
		if _, err := service.Verify(ctx, cleartext); !errors.Is(err, apitoken.ErrInvalid) {
			t.Fatalf("a token survived: %v", err)
		}
	}
	if again, err := service.RevokeAll(ctx); err != nil || again != 0 {
		t.Fatalf("second pass %d, %v", again, err)
	}
}

func TestPurge_RemovesTheExpiredOnly(t *testing.T) {
	service, tick, db, _ := newService(t)
	ctx := context.Background()
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "court", Days: new(30)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "long", Days: new(90)}); err != nil {
		t.Fatal(err)
	}
	tick.now = testNow.Add(40 * 24 * time.Hour)
	if err := service.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListAPITokens(ctx)
	if err != nil || len(rows) != 1 || rows[0].Name != "long" {
		t.Fatalf("rows %+v %v", rows, err)
	}
}

func TestWatch_StopsWithItsContext(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		service.Watch(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not stop")
	}
}

// Le journal d'audit dit le nom, la portée et l'échéance d'un jeton créé,
// jamais le jeton ni son préfixe ; révoquer tout dit combien.
func TestAudit_NamesTheTokenNeverItsSecret(t *testing.T) {
	service, _, db, _ := newService(t)
	recorder := audit.New(db, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	recorder.SetClock(func() time.Time { return testNow })
	service.SetAuditor(recorder)
	ctx := audit.WithActor(context.Background(), audit.Operator("lucas"))

	cleartext, token, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "mcp-maison", Days: new(7)})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Revoke(ctx, token.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "second"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RevokeAll(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := db.ListAuditEvents(context.Background(), audit.Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Fatalf("events: %+v", events)
	}
	// Du plus récent au plus ancien : le total, la révocation du second
	// jeton par « tout révoquer », sa création, puis le premier jeton.
	all, secondRevoked, second, revoke, first := events[0], events[1], events[2], events[3], events[4]
	if secondRevoked.Action != audit.APITokenRevoke || secondRevoked.ObjectID != second.ObjectID || secondRevoked.ObjectName != "second" {
		t.Fatalf("revoke all names no token: %+v", secondRevoked)
	}
	if first.Action != audit.APITokenCreate || first.ObjectID != token.ID || first.ObjectName != "mcp-maison" ||
		first.Details["scope"] != "read" || first.Details["expires_at"] != testNow.Add(7*24*time.Hour).Format(time.RFC3339) || first.ObjectKind != audit.ObjectAPIToken {
		t.Fatalf("create event %+v", first)
	}
	if second.Details["expires_at"] == "never" || second.Details["expires_at"] == "" {
		t.Fatalf("second create %+v", second)
	}
	if revoke.Action != audit.APITokenRevoke || revoke.ObjectID != token.ID {
		t.Fatalf("revoke event %+v", revoke)
	}
	if all.Action != audit.APITokenRevoke || all.Details["all"] != "true" || all.Details["api_tokens"] != "1" {
		t.Fatalf("revoke all event %+v", all)
	}
	for _, event := range events {
		for _, value := range event.Details {
			if strings.Contains(value, cleartext) || strings.Contains(value, token.Prefix) {
				t.Fatalf("event %+v carries the secret", event)
			}
		}
	}
}

func TestCreate_WriteTokenCarriesItsVerbs(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	cleartext, token, err := service.Create(ctx, apitoken.Request{
		Client: "test", Name: "agent", Scope: apitoken.ScopeWrite, Verbs: []string{"probe.pause", "agent.ping", "probe.pause"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"agent.ping", "probe.pause"}
	if !slices.Equal(token.Verbs, want) {
		t.Fatalf("created verbs %v, want %v", token.Verbs, want)
	}
	verified, err := service.Verify(ctx, cleartext)
	if err != nil || !slices.Equal(verified.Verbs, want) {
		t.Fatalf("verified %+v %v", verified, err)
	}
	if !verified.CanDo("probe.pause") || verified.CanDo("probe.resume") {
		t.Fatal("CanDo does not follow the verbs")
	}
	listed, _ := service.List(ctx)
	if len(listed) != 1 || !slices.Equal(listed[0].Verbs, want) {
		t.Fatalf("listed %+v", listed)
	}
}

func TestCreate_WriteTokenWithoutVerbCanDoNothing(t *testing.T) {
	service, _, _, _ := newService(t)
	_, token, err := service.Create(context.Background(), apitoken.Request{Client: "test", Name: "muet", Scope: apitoken.ScopeWrite})
	if err != nil || len(token.Verbs) != 0 || token.CanDo("agent.ping") {
		t.Fatalf("%+v %v", token, err)
	}
}

func TestCreate_ReadTokenNeverCanDo(t *testing.T) {
	token := apitoken.Token{Scope: apitoken.ScopeRead, Verbs: []string{"agent.ping"}}
	if token.CanDo("agent.ping") {
		t.Fatal("a read token carries no verb")
	}
}

// Deux jetons vivants au même nom ne se distinguent plus à l'audit : le
// second est refusé, sans égard à la casse ; un nom libéré par une
// révocation redevient disponible.
func TestCreate_RefusesANameALiveTokenAlreadyBears(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	_, first, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "agent-veille"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent-veille", "  agent-veille ", "Agent-Veille"} {
		if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: name}); !errors.Is(err, apitoken.ErrNameTaken) {
			t.Fatalf("%q: %v", name, err)
		}
	}
	if key, _ := refusal.KeyOf(apitoken.ErrNameTaken); key != "api_token.name_taken" || !refusal.IsConflict(apitoken.ErrNameTaken) {
		t.Fatalf("refusal %q", key)
	}
	if err := service.Revoke(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "agent-veille"}); err != nil {
		t.Fatalf("after a revocation: %v", err)
	}
}

func writeRequest(name string, reach apitoken.Reach) apitoken.Request {
	return apitoken.Request{Client: "test", Name: name, Scope: apitoken.ScopeWrite, Verbs: []string{"agent.ping"}, Reach: reach}
}

// Une portée neuve est jugée : machines connues, numéros valides, doublons
// retirés, listes triées ; sur une lecture, elle est dite et refusée.
func TestCreate_JudgesTheReach(t *testing.T) {
	service, _, db, _ := newService(t)
	ctx := context.Background()
	storetest.SaveLocalMachine(t, db, testNow)

	_, token, err := service.Create(ctx, writeRequest("limité", apitoken.Reach{
		OnlyMachines: true, Machines: []string{machineLocal, machineLocal},
		OnlyGuests: true, Guests: []int{312, 200, 312},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !token.Reach.OnlyMachines || !slices.Equal(token.Reach.Machines, []string{machineLocal}) || !slices.Equal(token.Reach.Guests, []int{200, 312}) {
		t.Fatalf("reach %+v", token.Reach)
	}

	cases := map[string]struct {
		request apitoken.Request
		want    error
	}{
		"unknown machine": {writeRequest("a", apitoken.Reach{OnlyMachines: true, Machines: []string{"fantôme"}}), machine.ErrUnknown},
		"guest zero":      {writeRequest("b", apitoken.Reach{OnlyGuests: true, Guests: []int{0}}), apitoken.ErrGuestInvalid},
		"guest too large": {writeRequest("c", apitoken.Reach{OnlyGuests: true, Guests: []int{apitoken.MaxGuestID + 1}}), apitoken.ErrGuestInvalid},
		"read with a reach": {
			apitoken.Request{Client: "test", Name: "d", Reach: apitoken.Reach{OnlyMachines: true}}, apitoken.ErrReachNeedsWrite,
		},
	}
	for name, c := range cases {
		if _, _, err := service.Create(ctx, c.request); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}

// Le jeton relu garde sa portée ; une liste vide limitée reste vide (aucune
// machine), et n'est pas confondue avec « toutes ».
func TestReach_SurvivesAReadAndAnEmptyListStaysEmpty(t *testing.T) {
	service, _, db, _ := newService(t)
	ctx := context.Background()
	storetest.SaveLocalMachine(t, db, testNow)
	secret, _, err := service.Create(ctx, writeRequest("vide", apitoken.Reach{OnlyMachines: true, OnlyGuests: true}))
	if err != nil {
		t.Fatal(err)
	}
	verified, err := service.Verify(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if !verified.Reach.OnlyMachines || !verified.Reach.OnlyGuests || len(verified.Reach.Machines) != 0 || len(verified.Reach.Guests) != 0 {
		t.Fatalf("reach %+v", verified.Reach)
	}
	if verified.Reach.AllowsMachine(machineLocal) || verified.Reach.AllowsMachine("") || verified.Reach.AllowsGuest(200) {
		t.Fatal("an empty limited reach lets something through")
	}
}

func TestSetReach_ReplacesTheReachAndRecordsIt(t *testing.T) {
	service, _, db, _ := newService(t)
	ctx := context.Background()
	storetest.SaveLocalMachine(t, db, testNow)
	secret, token, err := service.Create(ctx, writeRequest("agent", apitoken.Reach{OnlyMachines: true}))
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.SetReach(ctx, token.ID, apitoken.Reach{OnlyMachines: true, Machines: []string{machineLocal}})
	if err != nil || !updated.Reach.AllowsMachine(machineLocal) {
		t.Fatalf("set: %+v %v", updated, err)
	}
	verified, _ := service.Verify(ctx, secret)
	if !verified.Reach.AllowsMachine(machineLocal) {
		t.Fatalf("the stored reach did not change: %+v", verified.Reach)
	}
	// Remplacer par une portée vide : redevient « partout ».
	if _, err := service.SetReach(ctx, token.ID, apitoken.Reach{}); err != nil {
		t.Fatal(err)
	}
	verified, _ = service.Verify(ctx, secret)
	if verified.Reach.IsLimited() || len(verified.Reach.Machines) != 0 {
		t.Fatalf("reach %+v", verified.Reach)
	}
	if _, err := service.SetReach(ctx, "inconnu", apitoken.Reach{}); !errors.Is(err, apitoken.ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	_, reader, _ := service.Create(ctx, apitoken.Request{Client: "test", Name: "lecteur"})
	if _, err := service.SetReach(ctx, reader.ID, apitoken.Reach{OnlyMachines: true}); !errors.Is(err, apitoken.ErrReachNeedsWrite) {
		t.Fatalf("read token: %v", err)
	}
}

func TestReach_Allows(t *testing.T) {
	everywhere := apitoken.Reach{}
	if !everywhere.AllowsMachine("m") || !everywhere.AllowsMachine("") || !everywhere.AllowsGuest(7) {
		t.Fatal("the zero reach must allow everything: tokens from before keep working")
	}
	limited := apitoken.Reach{OnlyMachines: true, Machines: []string{"a"}, OnlyGuests: true, Guests: []int{200}}
	if !limited.AllowsMachine("a") || limited.AllowsMachine("b") || limited.AllowsMachine("") || !limited.AllowsGuest(200) || limited.AllowsGuest(201) {
		t.Fatal("a limited reach must allow only its lists")
	}
	// Les listes sans le drapeau ne comptent pas.
	stale := apitoken.Reach{Machines: []string{"a"}, Guests: []int{200}}
	if !stale.AllowsMachine("z") || !stale.AllowsGuest(1) {
		t.Fatal("a list without its flag must not limit")
	}
}

package apitoken_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// readLines rend les lignes api_token.read du journal.
func readLines(t *testing.T, ctx context.Context, listing interface {
	ListAuditEvents(context.Context, audit.Query) ([]audit.Event, error)
}) []audit.Event {
	t.Helper()
	events, err := listing.ListAuditEvents(ctx, audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var lines []audit.Event
	for _, event := range events {
		if event.Action == audit.APITokenRead {
			lines = append(lines, event)
		}
	}
	return lines
}

// R-A4-18 : les comptes se gardent en mémoire, une ligne par compte à
// l'écriture, avec la première et la dernière heure ; une écriture à vide ne
// laisse rien, et la suivante repart de zéro.
func TestR_A4_18_TheCountsAreWrittenOnceAndStartOverAfterTheFlush(t *testing.T) {
	service, tick, db, _ := newService(t)
	recorder := audit.New(db, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	recorder.SetClock(tick.Now)
	service.SetAuditor(recorder)
	ctx := context.Background()
	_, token, err := service.Create(ctx, apitoken.Request{Client: "test", Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}

	service.NoteRead(token, "logs.read", "c1")
	tick.now = tick.now.Add(20 * time.Minute)
	service.NoteRead(token, "logs.read", "c1")
	service.NoteRead(token, "logs.read", "c2")
	service.FlushReads(ctx)
	lines := readLines(t, ctx, db)
	if len(lines) != 2 {
		t.Fatalf("%d lines, want 2: %+v", len(lines), lines)
	}
	byObject := map[string]audit.Event{}
	for _, line := range lines {
		byObject[line.Details["object"]] = line
	}
	first := byObject["c1"]
	if first.Details["count"] != "2" || first.Details["first_at"] != testNow.Format(time.RFC3339) || first.Details["last_at"] != testNow.Add(20*time.Minute).Format(time.RFC3339) || first.Details["route"] != "logs.read" {
		t.Errorf("c1: %+v", first)
	}
	if byObject["c2"].Details["count"] != "1" {
		t.Errorf("c2: %+v", byObject["c2"])
	}

	service.FlushReads(ctx)
	if again := readLines(t, ctx, db); len(again) != 2 {
		t.Errorf("an empty flush wrote lines: %d", len(again))
	}
	service.NoteRead(token, "logs.read", "c1")
	service.FlushReads(ctx)
	if after := readLines(t, ctx, db); len(after) != 3 || after[0].Details["count"] != "1" {
		t.Errorf("the count did not start over: %+v", after)
	}
}

// R-A4-18 : l'arrêt propre de Watch écrit les comptes de l'heure en cours ;
// sans lui, un redémarrage les perdrait.
func TestR_A4_18_WatchWritesTheCountsWhenItStops(t *testing.T) {
	service, tick, db, _ := newService(t)
	recorder := audit.New(db, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	recorder.SetClock(tick.Now)
	service.SetAuditor(recorder)
	_, token, err := service.Create(context.Background(), apitoken.Request{Client: "test", Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	service.NoteRead(token, "manifest.export", "")

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		service.Watch(ctx)
		close(done)
	}()
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch did not stop")
	}
	lines := readLines(t, context.Background(), db)
	if len(lines) != 1 || lines[0].Details["route"] != "manifest.export" || lines[0].Details["count"] != "1" {
		t.Fatalf("lines %+v", lines)
	}
	if _, found := lines[0].Details["object"]; found {
		t.Errorf("an export has no object: %+v", lines[0].Details)
	}
}

// R-A4-19 : sans client, ou au-delà de 64 caractères, la création est refusée
// et rien n'est écrit.
func TestR_A4_19_ACreationNeedsAClientOfSixtyFourCharactersAtMost(t *testing.T) {
	service, _, _, _ := newService(t)
	ctx := context.Background()
	long := string(bytes.Repeat([]byte("c"), apitoken.MaxClientLength+1))
	for name, client := range map[string]string{"absent": "", "blanc": "   ", "trop long": long, "contrôle": "a\tb"} {
		if _, _, err := service.Create(ctx, apitoken.Request{Client: client, Name: "x-" + name}); err != apitoken.ErrClientInvalid {
			t.Errorf("%s: %v, want ErrClientInvalid", name, err)
		}
	}
	if tokens, err := service.List(ctx); err != nil || len(tokens) != 0 {
		t.Errorf("tokens %v %v", tokens, err)
	}
	if _, token, err := service.Create(ctx, apitoken.Request{Client: long[:apitoken.MaxClientLength], Name: "borne"}); err != nil || len(token.Client) != apitoken.MaxClientLength {
		t.Errorf("64 characters: %+v %v", token, err)
	}
}

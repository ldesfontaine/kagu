package hostconn

import (
	"context"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/link"
)

type countingWatcher struct{ changes int }

func (w *countingWatcher) DirectoryChanged() { w.changes++ }

func TestService_SeenAdvancesAndNeverForgets(t *testing.T) {
	service := New()
	watcher := &countingWatcher{}
	service.SetWatcher(watcher)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time { return now })
	report := Report{Available: true, Connections: []Connection{
		{Port: 3000, Origin: OriginAccount, Name: "forgejo"},
		{Port: 3000, Origin: OriginInternet},
	}}
	if err := service.Record(context.Background(), "m1", report); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	// Un second rapport, sans le compte : il n'efface rien, et n'avance que l'autre.
	if err := service.Record(context.Background(), "m1", Report{Available: true, Connections: report.Connections[1:]}); err != nil {
		t.Fatal(err)
	}
	seen := service.Seen("m1")
	if len(seen) != 2 {
		t.Fatalf("seen = %+v", seen)
	}
	byKey := map[string]link.Sighting{}
	for _, sighting := range seen {
		byKey[sighting.Source] = sighting
	}
	account, internet := byKey[link.AccountKey("forgejo")], byKey[link.InternetKey()]
	if !account.LastSeen.Equal(now.Add(-time.Hour)) || !internet.LastSeen.Equal(now) || !internet.FirstSeen.Equal(now.Add(-time.Hour)) {
		t.Errorf("account = %+v, internet = %+v", account, internet)
	}
	if watcher.changes != 1 {
		t.Errorf("the live stream is told when a source appears, not at each report: %d", watcher.changes)
	}
	if got := service.Seen("another"); len(got) != 0 {
		t.Errorf("another machine = %+v", got)
	}
}

func TestService_RefusesOutOfRangeAndBoundsMemory(t *testing.T) {
	service := New()
	if err := service.Record(context.Background(), "m1", Report{Available: true, Connections: []Connection{{Port: 0, Origin: OriginInternet}}}); err == nil {
		t.Fatal("out of range report accepted")
	}
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	service.SetClock(func() time.Time { return now })
	for batch := 0; batch < 8; batch++ {
		var connections []Connection
		for port := batch*400 + 1; port <= batch*400+400 && port <= 65535; port++ {
			connections = append(connections, Connection{Port: port, Origin: OriginInternet})
		}
		connections = connections[:min(len(connections), MaxConnections)]
		now = now.Add(time.Minute)
		if err := service.Record(context.Background(), "m1", Report{Available: true, Connections: connections}); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(service.Seen("m1")); got != MaxSightingsPerMachine {
		t.Errorf("%d sightings, want the bound %d", got, MaxSightingsPerMachine)
	}
}

type listeningStoreSpy struct {
	calls   int
	last    []Listener
	cleared bool
}

func (s *listeningStoreSpy) RecordListening(_ context.Context, _ string, listeners []Listener, _, _ time.Time) error {
	s.calls++
	s.last, s.cleared = listeners, listeners == nil
	return nil
}

// Les ports vont en base à chaque relevé ; un relevé qui n'en dit rien est transmis sans ports (la base les garde, non observés),
// un relevé refusé n'écrit rien.
func TestService_ListeningGoesToTheStore(t *testing.T) {
	service := New()
	spy := &listeningStoreSpy{}
	service.SetStore(spy)
	ports := []Listener{{Port: 22, Reach: ReachAny}}
	if err := service.Record(context.Background(), "m1", Report{Available: true, Listening: &ports}); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 1 || len(spy.last) != 1 || spy.last[0].Port != 22 {
		t.Fatalf("le relevé n'est pas gardé : %+v", spy)
	}
	if err := service.Record(context.Background(), "m1", Report{Available: true}); err != nil {
		t.Fatal(err)
	}
	if !spy.cleared {
		t.Error("un relevé sans la clé est transmis nil, jamais vide")
	}
	bad := []Listener{{Port: 0, Reach: ReachAny}}
	if err := service.Record(context.Background(), "m1", Report{Available: true, Listening: &bad}); err == nil || spy.calls != 2 {
		t.Errorf("un relevé hors bornes est refusé avant la base : %v, %d appel(s)", err, spy.calls)
	}
}

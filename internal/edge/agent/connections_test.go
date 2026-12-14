package agent

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

func connectionReport(port int) hostconn.Report {
	return hostconn.Report{Available: true, Connections: []hostconn.Connection{{Port: port, Origin: hostconn.OriginInternet}}}
}

func TestConnectionReports_SendOnChangeAndAgainOnANewStream(t *testing.T) {
	reports := &connectionReports{}
	if !reports.update(connectionReport(80)) || reports.take() == nil {
		t.Fatal("the first reading must be delivered")
	}
	if reports.update(connectionReport(80)) || reports.take() != nil {
		t.Fatal("an unchanged reading is not delivered again")
	}
	reports.markReplayed()
	if reports.take() == nil {
		t.Fatal("a new stream hears it again")
	}
	if !reports.update(connectionReport(443)) || reports.take() == nil {
		t.Fatal("a changed reading is delivered")
	}
	// Un signal que le réseau a perdu : le rapport repart.
	reports.restore(&hostconn.Report{})
	if reports.take() == nil {
		t.Fatal("a lost signal puts the report back")
	}
}

func TestConnectionsLoop_HeartbeatRepeatsAnUnchangedReport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reports := &connectionReports{}
	reads := make(chan struct{}, 64)
	go connectionsLoop(ctx, func() hostconn.Report {
		reads <- struct{}{}
		return connectionReport(80)
	}, reports, 5*time.Millisecond, 20*time.Millisecond, slog.New(slog.DiscardHandler))

	deadline := time.After(2 * time.Second)
	delivered := 0
	for delivered < 3 {
		select {
		case <-deadline:
			t.Fatalf("only %d deliveries, the heartbeat must repeat the unchanged report", delivered)
		case <-time.After(2 * time.Millisecond):
			if reports.take() != nil {
				delivered++
			}
		}
	}
}

// R-E2-3 : chaque lecture livrée porte son instant ; le battement d'un rapport
// inchangé est une lecture neuve (autre instant), le rapport redit à
// l'ouverture d'un flux garde le sien : le serveur ne le compte pas deux fois.
func TestR_E2_3_EachDeliveredReadingCarriesItsOwnInstant(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reports := &connectionReports{}
	go connectionsLoop(ctx, func() hostconn.Report { return connectionReport(80) }, reports, 5*time.Millisecond, 20*time.Millisecond, slog.New(slog.DiscardHandler))

	var instants []time.Time
	deadline := time.After(2 * time.Second)
	for len(instants) < 2 {
		select {
		case <-deadline:
			t.Fatalf("%d livraison(s) seulement", len(instants))
		case <-time.After(2 * time.Millisecond):
			if report := reports.take(); report != nil {
				instants = append(instants, report.ReadAt)
			}
		}
	}
	if instants[0].IsZero() || !instants[1].After(instants[0]) {
		t.Fatalf("instants de lecture : %v", instants)
	}
	cancel()
	time.Sleep(20 * time.Millisecond)
	reports.markReplayed()
	first := reports.take()
	reports.markReplayed()
	again := reports.take()
	if first == nil || again == nil || !again.ReadAt.Equal(first.ReadAt) {
		t.Fatalf("un rapport redit garde son instant : %+v puis %+v", first, again)
	}
}

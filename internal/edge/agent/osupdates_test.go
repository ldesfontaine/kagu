package agent

import (
	"bytes"
	"context"
	"log/slog"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
)

func anOSUpdateReport(pending int) osupdate.Report {
	return osupdate.Report{PackageManager: osupdate.PackageManagerApt, Pending: pending, Security: 1, Packages: []osupdate.Package{{Name: "openssl", From: "3.0.14-1", To: "3.0.15-1", Security: true}}}
}

func TestOSUpdateReports_AnUnchangedReportIsSentOnceAndAgainOnANewStream(t *testing.T) {
	reports := &osUpdateReports{}
	if !reports.update(anOSUpdateReport(3)) || reports.take() == nil {
		t.Fatal("le premier relevé doit partir")
	}
	if reports.update(anOSUpdateReport(3)) || reports.take() != nil {
		t.Fatal("un relevé identique ne repart pas")
	}
	reports.markReplayed()
	if reports.take() == nil {
		t.Fatal("un flux neuf redit le relevé")
	}
	if !reports.update(anOSUpdateReport(4)) || reports.take() == nil {
		t.Fatal("un relevé qui change repart")
	}
}

// Le journal de l'agent ne dit que des comptes : aucun nom de paquet.
func TestOSUpdatesLoop_ReadsAtStartThenEveryPeriodAndLogsOnlyCounts(t *testing.T) {
	reports := &osUpdateReports{}
	var reads atomic.Int32
	read := func(context.Context) osupdate.Report {
		reads.Add(1)
		return anOSUpdateReport(3)
	}
	var journal bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		osUpdatesLoop(ctx, read, reports, 5*time.Millisecond, slog.New(slog.NewTextHandler(&journal, nil)))
		close(done)
	}()
	waittest.Until(t, "plusieurs lectures", func() bool { return reads.Load() >= 3 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("la boucle survit à l'agent")
	}
	if strings.Contains(journal.String(), "openssl") {
		t.Errorf("le journal nomme un paquet : %s", journal.String())
	}
	if reports.take() == nil || reports.take() != nil {
		t.Fatal("des lectures identiques ne repartent pas")
	}
}

func TestOSUpdatesLoop_AnAgentWithoutAptSendsAnEmptyPackageManager(t *testing.T) {
	reports := &osUpdateReports{}
	read := func(ctx context.Context) osupdate.Report {
		return osupdate.Read(ctx, func(context.Context, string, ...string) ([]byte, error) {
			return nil, exec.ErrNotFound
		}, osupdate.SystemPaths())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		osUpdatesLoop(ctx, read, reports, time.Hour, slog.New(slog.DiscardHandler))
		close(done)
	}()
	// take, sous le verrou du rapport : la boucle l'écrit pendant l'attente.
	var sent *osupdate.Report
	waittest.Until(t, "un relevé", func() bool {
		sent = reports.take()
		return sent != nil
	})
	cancel()
	<-done
	if sent.PackageManager != "" {
		t.Fatalf("relevé %+v", sent)
	}
}

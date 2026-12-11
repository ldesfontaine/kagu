package osupdate

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validReport() Report {
	return Report{
		PackageManager: PackageManagerApt, Pending: 2, Security: 1,
		KernelRunning: "6.1.0-25-amd64", KernelInstalled: "6.1.0-26-amd64",
		ListsRefreshedAt: 1762790400,
		Packages: []Package{
			{Name: "openssl", From: "3.0.14-1~deb12u2", To: "3.0.15-1~deb12u1", Security: true},
			{Name: "libc6", To: "2.36-9+deb12u9"},
		},
	}
}

func TestValidate_AcceptsWhatAnAgentReports(t *testing.T) {
	failed := Report{PackageManager: PackageManagerApt, Failed: true, Reason: ReasonTimeout, Packages: []Package{}}
	for name, report := range map[string]Report{
		"complete": validReport(),
		"no apt":   {Packages: []Package{}},
		"failed":   failed,
	} {
		if err := report.Validate(); err != nil {
			t.Errorf("%s : %v", name, err)
		}
	}
}

// Critère 5 d'E1 : un nom, une version ou un noyau avec un caractère de
// contrôle refuse le relevé entier.
func TestValidate_ATextWithAControlCharacterRefusesTheWholeReport(t *testing.T) {
	for _, hostile := range []string{"bad\x1bname", "bad\nname", "bad\u202ename", "bad\xffname", "bad\x00name"} {
		for name, mutate := range map[string]func(*Report){
			"package name":     func(r *Report) { r.Packages[1].Name = hostile },
			"package version":  func(r *Report) { r.Packages[1].To = "1.0" + hostile },
			"previous version": func(r *Report) { r.Packages[1].From = "1.0" + hostile },
			"running kernel":   func(r *Report) { r.KernelRunning = "6.1" + hostile },
			"installed kernel": func(r *Report) { r.KernelInstalled = "6.1" + hostile },
		} {
			report := validReport()
			mutate(&report)
			if err := report.Validate(); !errors.Is(err, ErrReportInvalid) {
				t.Errorf("%s %q : %v", name, hostile, err)
			}
		}
	}
}

func TestValidate_RefusesWhatNoAgentCouldHaveRead(t *testing.T) {
	tooMany := validReport()
	tooMany.Pending = MaxPackages + 2
	tooMany.Packages = make([]Package, MaxPackages+1)
	for index := range tooMany.Packages {
		tooMany.Packages[index] = Package{Name: "pkg-" + strings.Repeat("a", 3), To: "1.0"}
	}
	for name, mutate := range map[string]func(*Report){
		"too many packages":  func(r *Report) { *r = tooMany },
		"uppercase name":     func(r *Report) { r.Packages[0].Name = "OpenSSL" },
		"one letter name":    func(r *Report) { r.Packages[0].Name = "a" },
		"long version":       func(r *Report) { r.Packages[0].To = "1." + strings.Repeat("0", 64) },
		"empty new version":  func(r *Report) { r.Packages[0].To = "" },
		"unknown manager":    func(r *Report) { r.PackageManager = "dnf" },
		"security > pending": func(r *Report) { r.Security = 3 },
		"negative count":     func(r *Report) { r.Pending = -1; r.Security = -1 },
		"more listed":        func(r *Report) { r.Pending = 1; r.Security = 1 },
		"too many secured":   func(r *Report) { r.Security = 0 },
		"reason when read":   func(r *Report) { r.Reason = ReasonTimeout },
		"failed no reason":   func(r *Report) { *r = Report{PackageManager: PackageManagerApt, Failed: true} },
		"failed with counts": func(r *Report) {
			*r = Report{PackageManager: PackageManagerApt, Failed: true, Reason: ReasonAptFailed, Pending: 1}
		},
		"unknown reason":     func(r *Report) { *r = Report{PackageManager: PackageManagerApt, Failed: true, Reason: "other"} },
		"no apt with counts": func(r *Report) { *r = Report{Pending: 1} },
		"no apt with kernel": func(r *Report) { *r = Report{KernelRunning: "6.1.0"} },
		"negative lists age": func(r *Report) { r.ListsRefreshedAt = -1 },
	} {
		report := validReport()
		mutate(&report)
		if err := report.Validate(); !errors.Is(err, ErrReportInvalid) {
			t.Errorf("%s : %v", name, err)
		}
	}
}

func TestStateAt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	reported := func(report Report) Snapshot {
		return Snapshot{ReportedAt: now, Report: report}
	}
	fresh := validReport()
	fresh.ListsRefreshedAt = now.Add(-ListsStaleAfter).Unix()
	stale := validReport()
	stale.ListsRefreshedAt = now.Add(-ListsStaleAfter - time.Second).Unix()
	never := validReport()
	never.ListsRefreshedAt = 0
	failed := Report{PackageManager: PackageManagerApt, Failed: true, Reason: ReasonTimeout}
	for name, test := range map[string]struct {
		snapshot Snapshot
		want     State
	}{
		"never reported":    {Snapshot{}, StateNotObserved},
		"no apt":            {reported(Report{}), StateNotObserved},
		"apt failed":        {reported(failed), StateNotObserved},
		"exactly 7 days":    {reported(fresh), StateObserved},
		"over 7 days":       {reported(stale), StateListsStale},
		"lists never fresh": {reported(never), StateListsStale},
	} {
		if got := test.snapshot.StateAt(now); got != test.want {
			t.Errorf("%s : %s, %s attendu", name, got, test.want)
		}
	}
}

func TestSince(t *testing.T) {
	for name, test := range map[string]struct {
		previous, at int64
		waiting      bool
		known        bool
		want         int64
	}{
		"starts":            {0, 100, true, true, 100},
		"continues":         {40, 100, true, true, 40},
		"ends":              {40, 100, false, true, 0},
		"unknown keeps":     {40, 100, false, false, 40},
		"unknown not start": {0, 100, true, false, 0},
	} {
		if got := Since(test.previous, test.at, test.waiting, test.known); got != test.want {
			t.Errorf("%s : %d, %d attendu", name, got, test.want)
		}
	}
}

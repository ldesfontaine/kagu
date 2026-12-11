package report_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/report"
)

type note struct{ Text string }

var errTooLong = errors.New("note too long")

func (n note) Validate() error {
	if len(n.Text) > 5 {
		return errTooLong
	}
	return nil
}

type kept struct {
	Note note
	At   time.Time
}

// memory est une base minimale : un relevé gardé par machine connue.
type memory struct{ byMachine map[string]kept }

func (m *memory) ports() report.Ports[note, kept] {
	return report.Ports[note, kept]{
		Replace: func(_ context.Context, machineID string, n note, at time.Time) error {
			m.byMachine[machineID] = kept{Note: n, At: at}
			return nil
		},
		Machine: func(_ context.Context, machineID string) (kept, error) {
			value, known := m.byMachine[machineID]
			if !known {
				return kept{}, machine.ErrNotFound
			}
			return value, nil
		},
		All: func(context.Context) ([]kept, error) {
			list := []kept{}
			for _, value := range m.byMachine {
				list = append(list, value)
			}
			return list, nil
		},
	}
}

func TestService_RecordsThenReadsOneMachineAndAll(t *testing.T) {
	ctx := context.Background()
	at := time.Unix(100, 0)
	memory := &memory{byMachine: map[string]kept{}}
	service := report.New(memory.ports())
	service.SetClock(func() time.Time { return at })
	var told []string
	service.OnChange(func(machineID string) { told = append(told, machineID) })

	if err := service.Record(ctx, "m1", note{Text: "ok"}); err != nil {
		t.Fatal(err)
	}
	got, err := service.Machine(ctx, "m1")
	if err != nil || got.Note.Text != "ok" || !got.At.Equal(at) {
		t.Fatalf("Machine = %+v, %v", got, err)
	}
	all, err := service.All(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("All = %+v, %v", all, err)
	}
	if len(told) != 1 || told[0] != "m1" {
		t.Fatalf("watcher told %v", told)
	}
}

func TestService_UnknownMachineIsNotFound(t *testing.T) {
	service := report.New((&memory{byMachine: map[string]kept{}}).ports())
	if _, err := service.Machine(context.Background(), "ghost"); !errors.Is(err, machine.ErrNotFound) {
		t.Fatalf("err = %v, want machine.ErrNotFound", err)
	}
}

func TestService_RefusesAnInvalidReportWithoutWritingOrTelling(t *testing.T) {
	memory := &memory{byMachine: map[string]kept{}}
	service := report.New(memory.ports())
	told := false
	service.OnChange(func(string) { told = true })

	err := service.Record(context.Background(), "m1", note{Text: "far too long"})
	if !errors.Is(err, errTooLong) {
		t.Fatalf("err = %v, want errTooLong", err)
	}
	if len(memory.byMachine) != 0 || told {
		t.Fatalf("written %v, told %v", memory.byMachine, told)
	}
}

package diagnosis

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// Gesture : l'ordre en cours sur la machine, s'il y en a un. idle : aucun.
type Gesture struct {
	State            string    `json:"state"`
	RunID            string    `json:"run_id,omitempty"`
	Kind             string    `json:"kind,omitempty"`
	RunState         string    `json:"run_state,omitempty"`
	Since            time.Time `json:"since,omitzero"`
	RequestedByLabel string    `json:"requested_by_label,omitempty"`
}

// L'état de Gesture.
const (
	GestureIdle       = "idle"
	GestureInProgress = "in_progress"
)

// Orders : les derniers ordres de la machine, du plus récent au plus ancien.
// More : d'autres, plus anciens, ne sont pas montrés.
type Orders struct {
	State string `json:"state"`
	Runs  []Run  `json:"runs"`
	More  bool   `json:"-"`
}

// Run : un ordre et ce qu'il est devenu.
type Run struct {
	ID               string     `json:"id"`
	Kind             string     `json:"kind"`
	State            string     `json:"state"`
	Reason           string     `json:"reason,omitempty"`
	RequestedByLabel string     `json:"requested_by_label"`
	RequestedAt      time.Time  `json:"requested_at"`
	FinishedAt       *time.Time `json:"finished_at"`
	Output           Output     `json:"output"`
}

// Output : la sortie de l'ordre, déjà filtrée des caractères de contrôle à la
// réception (R-G1-4). not_observed : l'agent n'en a rien rendu.
type Output struct {
	State string       `json:"state"`
	Lines []OutputLine `json:"lines"`
}

// OutputLine : une ligne ; Stripped dit que le serveur en a remplacé des
// caractères.
type OutputLine struct {
	At       time.Time `json:"at"`
	Stream   string    `json:"stream"`
	Text     string    `json:"text"`
	Stripped bool      `json:"stripped"`
}

func ordersOf(ctx context.Context, sources Sources, found machine.Status) (Orders, Gesture, error) {
	// Un de plus que montré : il dit s'il en reste.
	runs, err := sources.Orders.ListActionRuns(ctx, action.Query{MachineID: found.ID, Limit: OrdersShown + 1})
	if err != nil {
		return Orders{}, Gesture{}, err
	}
	orders := Orders{State: StateObserved, Runs: []Run{}, More: len(runs) > OrdersShown}
	gesture := Gesture{State: GestureIdle}
	for _, run := range runs[:min(len(runs), OrdersShown)] {
		orders.Runs = append(orders.Runs, runOf(run))
		if !run.State.IsFinished() && gesture.State == GestureIdle {
			gesture = Gesture{
				State: GestureInProgress, RunID: run.ID, Kind: string(run.Kind), RunState: string(run.State),
				Since: run.RequestedAt.UTC(), RequestedByLabel: run.RequestedByLabel,
			}
		}
	}
	return orders, gesture, nil
}

func runOf(run action.Run) Run {
	shown := Run{
		ID: run.ID, Kind: string(run.Kind), State: string(run.State), Reason: run.Reason,
		RequestedByLabel: run.RequestedByLabel, RequestedAt: run.RequestedAt.UTC(),
		Output: Output{State: StateNotObserved, Lines: []OutputLine{}},
	}
	if !run.FinishedAt.IsZero() {
		finished := run.FinishedAt.UTC()
		shown.FinishedAt = &finished
	}
	for _, line := range run.Output {
		shown.Output.State = StateObserved
		shown.Output.Lines = append(shown.Output.Lines, OutputLine{At: line.At.UTC(), Stream: line.Stream, Text: line.Line, Stripped: line.Stripped})
	}
	return shown
}

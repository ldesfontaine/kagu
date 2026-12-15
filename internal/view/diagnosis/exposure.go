package diagnosis

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
)

// Exposure résume l'exposition (E2) : ce qui écoute, sans dire « exposé »
// (Kagu ne voit pas le pare-feu, R-E2-2). Sans relevé, not_observed : une liste
// vide ne dirait pas que rien n'écoute.
type Exposure struct {
	State       string    `json:"state"`
	CollectedAt time.Time `json:"collected_at,omitzero"`
	AgeSeconds  *int64    `json:"age_seconds"`
	Listening   *int      `json:"listening"`
	Unexplained *int      `json:"unexplained"`
}

func exposureOf(ctx context.Context, sources Sources, found machine.Status) (Exposure, error) {
	ports, err := sources.Exposure.Machine(ctx, found.ID)
	if err != nil {
		return Exposure{}, err
	}
	keys, err := sources.SSHKeys.Machine(ctx, found.ID)
	if err != nil {
		return Exposure{}, err
	}
	if len(ports) == 0 && keys.ReportedAt.IsZero() {
		return Exposure{State: StateNotObserved}, nil
	}
	summary := Exposure{State: StateObserved, CollectedAt: keys.ReportedAt}
	listening, unexplained := len(ports), 0
	for _, port := range ports {
		if port.CollectedAt.After(summary.CollectedAt) {
			summary.CollectedAt = port.CollectedAt
		}
		if port.Explanation.Kind == exposure.Unexplained {
			unexplained++
		}
	}
	summary.CollectedAt = summary.CollectedAt.UTC()
	summary.AgeSeconds = ageSeconds(summary.CollectedAt, sources.Now)
	summary.Listening, summary.Unexplained = &listening, &unexplained
	return summary, nil
}

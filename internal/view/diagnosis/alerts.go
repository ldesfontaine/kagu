package diagnosis

import (
	"context"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
)

// Alerts : les alertes ouvertes de la machine. Sans nom d'objet : celui d'un
// conteneur vient de Docker (texte de tiers).
type Alerts struct {
	State string      `json:"state"`
	Open  []AlertLine `json:"open"`
}

// AlertLine : une alerte ouverte.
type AlertLine struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	Severity     string    `json:"severity"`
	ObjectKind   string    `json:"object_kind"`
	ObjectID     string    `json:"object_id"`
	OpenedAt     time.Time `json:"opened_at"`
	Acknowledged bool      `json:"acknowledged"`
}

// alertsOf lit les alertes ouvertes que le filtre retient (Status y est posé
// ici) : celles d'une machine, ou celles d'un service.
func alertsOf(ctx context.Context, source AlertsSource, filter alert.Filter) (Alerts, error) {
	filter.Status = alert.StatusOpen
	open, err := source.ListAlerts(ctx, filter)
	if err != nil {
		return Alerts{}, err
	}
	alerts := Alerts{State: StateObserved, Open: make([]AlertLine, 0, len(open))}
	for _, each := range open {
		alerts.Open = append(alerts.Open, AlertLine{
			ID: each.ID, Kind: string(each.Kind), Severity: string(each.Severity),
			ObjectKind: string(each.Object.Kind), ObjectID: each.Object.ID,
			OpenedAt: each.OpenedAt.UTC(), Acknowledged: each.IsAcknowledged(),
		})
	}
	return alerts, nil
}

// Gaps : les écarts entre ce qui est déclaré sur la machine et ce que son
// agent y a vu, tels que la base les garde. Sans agent qui ait parlé, rien
// n'a été vu : not_observed.
type Gaps struct {
	State string `json:"state"`
	// Services : les services déclarés dont l'état n'est pas conforme.
	Services []ServiceGap `json:"services"`
	// Undeclared : les groupes de conteneurs qui tournent sans être déclarés
	// ni ignorés.
	Undeclared int `json:"undeclared"`
}

// ServiceGap : un service déclaré et son écart.
type ServiceGap struct {
	ServiceID string `json:"service_id"`
	Name      string `json:"name"`
	State     string `json:"state"`
}

func gapsOf(ctx context.Context, sources Sources, machineID string) (Gaps, error) {
	engines, err := sources.Engines.ListEngines(ctx)
	if err != nil {
		return Gaps{}, err
	}
	if !slices.ContainsFunc(engines, func(engine container.Engine) bool { return engine.MachineID == machineID && engine.Present }) {
		return Gaps{State: StateNotObserved, Services: []ServiceGap{}}, nil
	}
	report, err := sources.Gaps.Gaps(ctx, directory.Filter{MachineID: machineID})
	if err != nil {
		return Gaps{}, err
	}
	gaps := Gaps{State: StateObserved, Services: []ServiceGap{}}
	// Declared suit l'ordre de Services.
	for index, gap := range report.Services {
		if gap.State != directory.GapConform {
			gaps.Services = append(gaps.Services, ServiceGap{ServiceID: gap.ServiceID, Name: report.Declared[index].Name, State: string(gap.State)})
		}
	}
	for _, group := range report.Undeclared {
		if !group.Ignored {
			gaps.Undeclared++
		}
	}
	return gaps, nil
}

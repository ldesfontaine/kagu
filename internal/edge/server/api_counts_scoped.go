package server

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/edge/server/httpx"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/module"
)

// scopedCountsResponse est ce qu'un jeton à la portée limitée lit de
// /api/counts (R-A4-17) : les comptes des objets de sa portée seulement.
// Sans les mises à jour d'images et les certificats, que le serveur ne
// compte que pour toutes les machines : une portée limitée ne les lit pas.
type scopedCountsResponse struct {
	Machines   machineCounts         `json:"machines"`
	Projects   int                   `json:"projects"`
	Jobs       jobCounts             `json:"jobs"`
	Containers scopedContainerCounts `json:"containers"`
	Probes     jobCounts             `json:"probes"`
	Status     statusCounts          `json:"status"`
	Alerts     alertCountsJSON       `json:"alerts"`
	Modules    []moduleStateJSON     `json:"modules"`
}

type scopedContainerCounts struct {
	Total     int `json:"total"`
	Attention int `json:"attention"`
	Unknown   int `json:"unknown"`
}

// countsInReach compte ce que la portée du jeton voit, avec les mêmes règles
// que countsOf : les machines attendues et en ligne (machine.CountPresence),
// les tâches et les conteneurs qui demandent attention (heartbeat.NeedsAttention,
// container.NeedsAttention), les sondes en panne, les alertes ouvertes. Un
// projet se compte quand tous ses environnements sont dans la portée.
func (s *Server) countsInReach(ctx context.Context, judge *scopeJudge) (scopedCountsResponse, error) {
	var response scopedCountsResponse
	statuses, err := s.machines.List(ctx)
	if err != nil {
		return response, err
	}
	observed := map[string]bool{}
	for _, status := range statuses {
		observed[status.ID] = machine.Observed(status, s.now())
	}
	reached := filterReached(statuses, func(status machine.Status) bool { return judge.reach.AllowsMachine(status.ID) })
	response.Machines.Total, response.Machines.Online = machine.CountPresence(reached)
	if response.Projects, err = s.projectCountInReach(ctx, judge); err != nil {
		return response, err
	}
	if err = s.jobCountInReach(ctx, judge, &response.Jobs); err != nil {
		return response, err
	}
	if err = s.containerCountInReach(ctx, judge, observed, &response.Containers); err != nil {
		return response, err
	}
	if err = s.probeCountInReach(ctx, judge, &response.Probes); err != nil {
		return response, err
	}
	alerts, err := s.alertCountsInReach(ctx, judge)
	if err != nil {
		return response, err
	}
	response.Alerts = alertCountsJSON{Open: alerts.Open, Unacknowledged: alerts.Unacknowledged}
	if response.Status.OpenIncidents, err = s.status.CountOpenIncidents(ctx); err != nil {
		return response, err
	}
	modules, err := s.reader.InstallationModules(ctx)
	if err != nil {
		return response, err
	}
	response.Modules = httpx.ConvertAll(modules, func(state module.State) moduleStateJSON {
		return moduleStateJSON{ID: string(state.ID), Configured: state.Configured}
	})
	return response, nil
}

func filterReached[T any](items []T, keep func(T) bool) []T {
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if keep(item) {
			kept = append(kept, item)
		}
	}
	return kept
}

func (s *Server) projectCountInReach(ctx context.Context, judge *scopeJudge) (int, error) {
	if !judge.reach.IsLimitedByEnvironment() {
		return 0, nil
	}
	shown, err := s.shownProjects(ctx, nil)
	if err != nil {
		return 0, err
	}
	return len(filterReached(shown.Projects, func(project directory.ShownProject) bool {
		return !judge.reach.OnlyServices && projectInReach(judge.reach, project.Project)
	})), nil
}

func (s *Server) jobCountInReach(ctx context.Context, judge *scopeJudge, counts *jobCounts) error {
	heartbeats, err := s.reader.ListHeartbeats(ctx)
	if err != nil {
		return err
	}
	for _, found := range heartbeats {
		if !judge.reach.AllowsMachine(found.MachineID) {
			continue
		}
		counts.Total++
		if heartbeat.NeedsAttention(found.Status) {
			counts.Attention++
		}
	}
	return nil
}

func (s *Server) containerCountInReach(ctx context.Context, judge *scopeJudge, observed map[string]bool, counts *scopedContainerCounts) error {
	containers, err := s.containers.List(ctx, "")
	if err != nil {
		return err
	}
	visible, err := keepInReach(judge, containers, func(found container.Container) reachedObject {
		return reachedObject{machineID: found.MachineID, serviceID: found.DeclaredServiceID, environmental: true}
	})
	if err != nil {
		return err
	}
	for _, found := range visible {
		if found.IsArchived() {
			continue
		}
		counts.Total++
		switch {
		case !observed[found.MachineID]:
			counts.Unknown++
		case container.NeedsAttention(found):
			counts.Attention++
		}
	}
	return nil
}

func (s *Server) probeCountInReach(ctx context.Context, judge *scopeJudge, counts *jobCounts) error {
	probes, err := s.reader.ListProbes(ctx, "")
	if err != nil {
		return err
	}
	for _, found := range probes {
		if !judge.reach.AllowsMachine(found.MachineID) {
			continue
		}
		counts.Total++
		if found.Status == probe.StatusDown {
			counts.Attention++
		}
	}
	return nil
}

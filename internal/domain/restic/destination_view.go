package restic

import (
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
)

// DestinationView est une destination externe telle que la page Sauvegardes la
// montre : ses dépôts, un par machine source, et son plan. La clé de secours,
// les identifiants et les mots de passe n'y sont jamais : le serveur ne les
// rend à aucune route.
type DestinationView struct {
	ID       string
	Name     string
	Kind     string
	Endpoint string
	Bucket   string
	Region   string
	Prefix   string
	// L'empreinte de la clé de l'hôte SFTP, épinglée au premier test ; vide
	// avant, et pour S3.
	SFTPHostKeyFP string
	Retention     Retention
	CreatedAt     time.Time
	Test          TestOutcome
	// Le verdict tel que « Tester » l'a établi, nil pour « non vérifié » :
	// l'écran le dit, il ne le déduit pas.
	Verdict Verdict
	// Closed : la destination ouvre le dépôt des autres machines et en a
	// plusieurs ; aucun ordre ne part plus vers ses sources (R-SAUV-9).
	Closed bool
	// La base de Kagu part chez cette destination (R-E3-2).
	DatabaseIncluded bool
	Sources          []DestinationSourceView
	Services         []PlanServiceView
}

// DestinationSourceView est le dépôt d'une machine source chez la destination.
type DestinationSourceView struct {
	MachineID   string
	MachineName string
	RepoPath    string
	// La clé publique de la machine, à poser chez un fournisseur SFTP.
	SFTPPublicKey string
	ProvisionedAt time.Time
	Provision     ProvisionOutcome
	Retain        RetainOutcome
	// La vérification du dépôt par la source : « vérifiée il y a 3 jours ».
	Verify VerifyView
}

// PlanServiceView est un service que le plan d'office d'une destination
// pourrait sauvegarder (géré, avec des données), et où il en est.
type PlanServiceView struct {
	ServiceID   string
	ServiceName string
	MachineID   string
	MachineName string
	State       string
	// Qui l'a sorti du plan, et quand ; vides sinon.
	ExcludedBy string
	ExcludedAt time.Time
}

// destinationsOf rend les destinations, leurs dépôts et leur plan. Le plan
// est celui de PlanOf, jamais recalculé ailleurs.
func destinationsOf(inputs overviewInputs, now time.Time) []DestinationView {
	views := []DestinationView{}
	excluded := excludedBy(inputs.exclusions)
	for _, destination := range inputs.destinations {
		view := DestinationView{
			ID: destination.ID, Name: destination.Name, Kind: destination.Kind, Endpoint: destination.Endpoint, Bucket: destination.Bucket,
			Region: destination.Region, Prefix: destination.Prefix, SFTPHostKeyFP: destination.SFTPHostKeyFP, Retention: destination.Retention, CreatedAt: destination.CreatedAt,
			Test: destination.Test, Verdict: destination.shownVerdict(), DatabaseIncluded: destination.DatabaseIncluded, Sources: []DestinationSourceView{}, Services: []PlanServiceView{},
		}
		for key, external := range inputs.externals {
			if key.destination != destination.ID {
				continue
			}
			right := inputs.machineMap[external.MachineID].Agent.Fit(agentpolicy.CapabilityResticDatabase, "", inputs.orderEnd)
			since := inputs.oldest[external.repo()]
			if since.IsZero() {
				since = destination.CreatedAt
			}
			view.Sources = append(view.Sources, DestinationSourceView{
				MachineID: external.MachineID, MachineName: external.MachineName, RepoPath: external.RepoPath, SFTPPublicKey: external.SFTPPublicKey,
				ProvisionedAt: external.ProvisionedAt, Provision: external.Provision, Retain: external.Retain,
				Verify: *verifyViewOf(external.Verify, right, since, now),
			})
		}
		view.Closed = destination.JudgeSources(len(view.Sources)) != nil
		slices.SortFunc(view.Sources, func(a, b DestinationSourceView) int { return strings.Compare(a.MachineName, b.MachineName) })
		view.Services = planViewOf(inputs, destination.ID, excluded[destination.ID])
		views = append(views, view)
	}
	return views
}

func planViewOf(inputs overviewInputs, destinationID string, excluded map[string]bool) []PlanServiceView {
	services := []PlanServiceView{}
	for _, service := range inputs.services {
		state, isCandidate := planStateOf(service, inputs.docker[service.ID], excluded)
		if !isCandidate {
			continue
		}
		entry := PlanServiceView{ServiceID: service.ID, ServiceName: service.Name, MachineID: service.MachineID, MachineName: service.MachineName, State: state}
		if state == PlanExcluded {
			for _, exclusion := range inputs.exclusions {
				if exclusion.DestinationID == destinationID && exclusion.ServiceID == service.ID {
					entry.ExcludedBy, entry.ExcludedAt = exclusion.CreatedBy, exclusion.CreatedAt
				}
			}
		}
		services = append(services, entry)
	}
	return services
}

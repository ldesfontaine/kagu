package diagnosis

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les sections du dossier d'un service que `truncated` peut nommer, dans
// l'ordre où la coupe les retire (R-G1-5). SectionOrders est celui du dossier
// d'une machine.
const (
	SectionOlderLogs = "logs"
	SectionHealth    = "health"
	SectionAlerts    = "alerts"
	// SectionOutput : la sortie du dernier geste, retirée en dernier recours
	// par sa tête ; sa fin reste.
	SectionOutput = "gesture"
)

// Les états de Logs en plus de ceux d'une information : l'agent n'a rien
// capturé (aucun échec depuis trente jours).
const StateNotCaptured = "not_captured"

// Ce que le dossier d'un service lit en plus de ce que lit celui d'une
// machine, chacun chez son composant.
type (
	ServicesSource interface {
		GetDeclaredService(ctx context.Context, id string) (directory.Service, error)
		ServicesWithOpenRun(ctx context.Context) (map[string]bool, error)
	}
	ContainersSource interface {
		ListContainers(ctx context.Context, machineID string) ([]container.Container, error)
	}
	RunSource interface {
		GetActionRun(ctx context.Context, id string) (action.Run, error)
	}
	ReleasesSource interface {
		ListServiceReleases(ctx context.Context, serviceID string) ([]deploy.Release, error)
	}
	CapturesSource interface {
		ListLogCaptures(ctx context.Context, serviceID string) ([]agentwire.LogCapture, error)
	}
)

// ServiceSources : ce que Service lit. Now juge l'âge de chaque relevé.
type ServiceSources struct {
	Services   ServicesSource
	Machines   MachinesSource
	Containers ContainersSource
	Orders     OrdersSource
	Run        RunSource
	Releases   ReleasesSource
	Captures   CapturesSource
	Alerts     AlertsSource
	Engines    EnginesSource
	Gaps       GapsSource
	Now        time.Time
	Catalog    lang.Catalog
}

// Audience : ce que le lecteur ne reçoit pas. Une session reçoit tout.
type Audience struct {
	// WithoutLogs : le jeton n'a pas la case « lire les journaux »
	// (verb.LogsRead, R-G1-7).
	WithoutLogs bool
}

// ServiceDocument est le dossier d'un service ; même schéma que celui d'une
// machine, les clés sont stables.
type ServiceDocument struct {
	Schema           string           `json:"schema"`
	Subject          ServiceSubject   `json:"subject"`
	Online           Online           `json:"online"`
	State            ServiceState     `json:"state"`
	Gesture          ServiceGesture   `json:"gesture"`
	Orders           Orders           `json:"orders"`
	Version          Version          `json:"version"`
	Health           Health           `json:"health"`
	Logs             Logs             `json:"logs"`
	VariablesMissing VariablesMissing `json:"variables_missing"`
	Address          Unobserved       `json:"address"`
	Backup           Unobserved       `json:"backup"`
	Links            Unobserved       `json:"links"`
	Disk             Unobserved       `json:"disk"`
	Alerts           Alerts           `json:"alerts"`
	Gaps             ServiceGaps      `json:"gaps"`
	// Truncated : les sections dont une partie manque, dans l'ordre de la
	// coupe ; vide quand rien n'est coupé.
	Truncated []string `json:"truncated"`
}

// Unobserved : une section dont la fiche n'est pas encore livrée (R-G1-6).
type Unobserved struct {
	State string `json:"state"`
}

// ServiceSubject : le service. Son nom est celui que la personne a posé.
type ServiceSubject struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Mode        string `json:"mode"`
}

// ServiceState : l'état que l'écran montre, lu dans directory.ServiceState
// et nulle part ailleurs. Busy : un geste tient le verrou du service.
type ServiceState struct {
	State string `json:"state"`
	Value string `json:"value,omitempty"`
	Busy  bool   `json:"busy"`
}

// ServiceGesture : le dernier geste du service, ses étapes cochées et sa
// sortie, et le dernier qui ait échoué (qui peut être le même : il reste même
// quand la coupe retire l'historique).
type ServiceGesture struct {
	State   string     `json:"state"`
	Run     *Run       `json:"run"`
	Steps   []StepLine `json:"steps"`
	Failure *Run       `json:"failure"`
}

// StepLine : une étape cochée ; Detail est le texte de l'agent.
type StepLine struct {
	Key    string          `json:"key"`
	State  string          `json:"state"`
	Detail *untrusted.Text `json:"detail,omitempty"`
	At     time.Time       `json:"at"`
}

// Version : la dernière version du service (D2).
type Version struct {
	State        string          `json:"state"`
	Number       int             `json:"number,omitempty"`
	Label        *untrusted.Text `json:"label,omitempty"`
	ReleaseState string          `json:"release_state,omitempty"`
	Reason       *untrusted.Text `json:"reason,omitempty"`
	RequestedAt  time.Time       `json:"requested_at,omitzero"`
	SettledAt    *time.Time      `json:"settled_at"`
}

// Health : la santé de chaque unité, ce que Docker en dit.
type Health struct {
	State string       `json:"state"`
	Units []HealthLine `json:"units"`
}

// HealthLine : une unité du service et son conteneur vivant.
type HealthLine struct {
	Unit         string `json:"unit"`
	State        string `json:"state"`
	Health       string `json:"health,omitempty"`
	RestartCount int    `json:"restart_count"`
}

// Logs : les extraits pris à l'échec, du plus récent au plus ancien. observed,
// not_captured (aucun échec gardé) ou withheld (R-G1-7).
type Logs struct {
	State    string    `json:"state"`
	Captures []Capture `json:"captures"`
}

// Capture : les dernières lignes d'une unité, déjà masquées par l'agent
// (R-G1-3). Chaque ligne est du texte de tiers, sous la source container_log
// (R-G1-4).
type Capture struct {
	Unit       untrusted.Text   `json:"unit"`
	Reason     string           `json:"reason"`
	CapturedAt time.Time        `json:"captured_at"`
	Lines      []untrusted.Text `json:"lines"`
	Truncated  bool             `json:"truncated"`
	Masking    string           `json:"masking"`
	// Stripped dit que le serveur a remplacé des caractères de contrôle (R-G1-4).
	Stripped bool `json:"stripped"`
}

// VariablesMissing : les variables obligatoires que le dossier du service n'a
// pas. not_observed pour un service sans dossier que Kagu écrive.
type VariablesMissing struct {
	State string   `json:"state"`
	Names []string `json:"names"`
}

// ServiceGaps : l'écart du service entre ce qui est déclaré et ce que
// l'agent a vu ; Gap est un directory.GapState.
type ServiceGaps struct {
	State string `json:"state"`
	Gap   string `json:"gap,omitempty"`
}

// Service assemble le dossier du service, pour ce lecteur, et le tient à
// MaxServiceBytes. directory.ErrNotFound si le service n'existe pas.
func Service(ctx context.Context, sources ServiceSources, audience Audience, serviceID string) (ServiceDocument, error) {
	service, err := sources.Services.GetDeclaredService(ctx, serviceID)
	if err != nil {
		return ServiceDocument{}, err
	}
	found, err := sources.Machines.Get(ctx, service.MachineID)
	if err != nil {
		return ServiceDocument{}, err
	}
	document := ServiceDocument{
		Schema: Schema,
		Subject: ServiceSubject{
			ID: service.ID, Name: service.Name, MachineID: service.MachineID, MachineName: found.Name, Mode: string(service.Mode),
		},
		Online:           onlineOf(found, sources.Now),
		Address:          Unobserved{State: StateNotObserved},
		Backup:           Unobserved{State: StateNotObserved},
		Links:            Unobserved{State: StateNotObserved},
		Disk:             Unobserved{State: StateNotObserved},
		VariablesMissing: variablesMissingOf(service),
		Truncated:        []string{},
	}
	containers, err := sources.Containers.ListContainers(ctx, service.MachineID)
	if err != nil {
		return ServiceDocument{}, err
	}
	if document.State, err = serviceStateOf(ctx, sources, service, containers, found); err != nil {
		return ServiceDocument{}, err
	}
	document.Health = healthOf(service, containers, found, sources.Now)
	if document.Gesture, document.Orders, err = serviceGestureOf(ctx, sources, serviceID); err != nil {
		return ServiceDocument{}, err
	}
	if document.Version, err = versionOf(ctx, sources.Releases, serviceID, sources.Catalog); err != nil {
		return ServiceDocument{}, err
	}
	if document.Logs, err = logsOf(ctx, sources.Captures, serviceID, audience, sources.Catalog); err != nil {
		return ServiceDocument{}, err
	}
	if document.Alerts, err = alertsOf(ctx, sources.Alerts, alert.Filter{ObjectKind: alert.ObjectService, ObjectID: serviceID}); err != nil {
		return ServiceDocument{}, err
	}
	if document.Gaps, err = serviceGapsOf(ctx, sources, service); err != nil {
		return ServiceDocument{}, err
	}
	return document.fit(), nil
}

// serviceStateOf : directory.ServiceState, le seul calcul de l'état d'un
// service ; le dossier le recopie.
func serviceStateOf(ctx context.Context, sources ServiceSources, service directory.Service, containers []container.Container, found machine.Status) (ServiceState, error) {
	busy, err := sources.Services.ServicesWithOpenRun(ctx)
	if err != nil {
		return ServiceState{}, err
	}
	shown := directory.ShownStates([]directory.Service{service}, containers, []machine.Status{found}, sources.Now, busy)[service.ID]
	state := ServiceState{State: StateNotObserved, Busy: busy[service.ID]}
	if shown.Known {
		state.State, state.Value = StateObserved, string(shown.State)
	}
	return state, nil
}

func healthOf(service directory.Service, containers []container.Container, found machine.Status, now time.Time) Health {
	health := Health{State: StateNotObserved, Units: []HealthLine{}}
	if !machine.Observed(found, now) {
		return health
	}
	for _, each := range containers {
		if each.IsArchived() || each.DeclaredServiceID != service.ID {
			continue
		}
		health.State = StateObserved
		health.Units = append(health.Units, HealthLine{
			Unit: unitNameOf(service, each.UnitID), State: string(each.State), Health: string(each.Health), RestartCount: each.RestartCount,
		})
	}
	return health
}

func unitNameOf(service directory.Service, unitID string) string {
	for _, unit := range service.Units {
		if unit.ID == unitID {
			return unit.Name
		}
	}
	return ""
}

func variablesMissingOf(service directory.Service) VariablesMissing {
	if !service.HasFolder() {
		return VariablesMissing{State: StateNotObserved, Names: []string{}}
	}
	missing := VariablesMissing{State: StateObserved, Names: []string{}}
	for _, variable := range service.Variables {
		if variable.IsMissingRequired() {
			missing.Names = append(missing.Names, variable.Name)
		}
	}
	return missing
}

// serviceGestureOf : le dernier ordre du service avec ses étapes, le dernier
// qui ait échoué, et les ordres plus anciens (l'historique).
func serviceGestureOf(ctx context.Context, sources ServiceSources, serviceID string) (ServiceGesture, Orders, error) {
	orders, inProgress, err := ordersOf(ctx, sources.Orders, action.Query{ServiceID: serviceID}, sources.Catalog)
	if err != nil {
		return ServiceGesture{}, Orders{}, err
	}
	gesture := ServiceGesture{State: inProgress.State, Steps: []StepLine{}}
	if len(orders.Runs) == 0 {
		return gesture, orders, nil
	}
	last, err := sources.Run.GetActionRun(ctx, orders.Runs[0].ID)
	if err != nil {
		return ServiceGesture{}, Orders{}, err
	}
	shown := runOf(last, sources.Catalog)
	gesture.Run = &shown
	for _, ticked := range last.Steps {
		gesture.Steps = append(gesture.Steps, stepLineOf(ticked, sources.Catalog))
	}
	// L'historique n'a pas le dernier ordre : il est dans gesture.
	orders.Runs = orders.Runs[1:]
	if failure, ok := lastFailure(shown, orders.Runs); ok {
		gesture.Failure = &failure
	}
	return gesture, orders, nil
}

// lastFailure : le plus récent des ordres qui aient échoué, le dernier ordre
// compris.
func lastFailure(last Run, older []Run) (Run, bool) {
	if last.State == string(action.StateFailed) {
		return last, true
	}
	for _, run := range older {
		if run.State == string(action.StateFailed) {
			return run, true
		}
	}
	return Run{}, false
}

func stepLineOf(ticked step.Step, catalog lang.Catalog) StepLine {
	return StepLine{Key: string(ticked.Key), State: string(ticked.State), Detail: markedIfAny(untrusted.CommandOutput, ticked.Detail, catalog), At: ticked.At.UTC()}
}

func versionOf(ctx context.Context, source ReleasesSource, serviceID string, catalog lang.Catalog) (Version, error) {
	releases, err := source.ListServiceReleases(ctx, serviceID)
	if err != nil {
		return Version{}, err
	}
	if len(releases) == 0 {
		return Version{State: StateNotObserved}, nil
	}
	latest := releases[0]
	version := Version{
		State: StateObserved, Number: latest.Number, Label: markedIfAny(untrusted.ReleaseLabel, latest.Label, catalog), ReleaseState: string(latest.State),
		Reason: markedIfAny(untrusted.CommandOutput, latest.Reason, catalog), RequestedAt: latest.RequestedAt.UTC(),
	}
	if !latest.SettledAt.IsZero() {
		settled := latest.SettledAt.UTC()
		version.SettledAt = &settled
	}
	return version, nil
}

func logsOf(ctx context.Context, source CapturesSource, serviceID string, audience Audience, catalog lang.Catalog) (Logs, error) {
	if audience.WithoutLogs {
		return Logs{State: StateWithheld, Captures: []Capture{}}, nil
	}
	captured, err := source.ListLogCaptures(ctx, serviceID)
	if err != nil {
		return Logs{}, err
	}
	logs := Logs{State: StateNotCaptured, Captures: []Capture{}}
	for _, each := range captured {
		logs.State = StateObserved
		logs.Captures = append(logs.Captures, Capture{
			Unit: marked(untrusted.ContainerName, each.Unit, catalog), Reason: each.Reason, CapturedAt: time.Unix(each.CapturedAt, 0).UTC(),
			Lines: markedLines(each.Lines, catalog), Truncated: each.Truncated, Masking: each.Masking, Stripped: each.Stripped,
		})
	}
	return logs, nil
}

func markedLines(lines []string, catalog lang.Catalog) []untrusted.Text {
	shown := make([]untrusted.Text, 0, len(lines))
	for _, line := range lines {
		shown = append(shown, marked(untrusted.ContainerLog, line, catalog))
	}
	return shown
}

func serviceGapsOf(ctx context.Context, sources ServiceSources, service directory.Service) (ServiceGaps, error) {
	gaps, err := gapsOf(ctx, Sources{Engines: sources.Engines, Gaps: sources.Gaps}, service.MachineID)
	if err != nil {
		return ServiceGaps{}, err
	}
	if gaps.State != StateObserved {
		return ServiceGaps{State: gaps.State}, nil
	}
	for _, gap := range gaps.Services {
		if gap.ServiceID == service.ID {
			return ServiceGaps{State: StateObserved, Gap: gap.State}, nil
		}
	}
	return ServiceGaps{State: StateObserved, Gap: string(directory.GapConform)}, nil
}

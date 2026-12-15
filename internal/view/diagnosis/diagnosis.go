package diagnosis

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/exposure"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/fact/resource"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
)

// Schema est la version du document ; une clé qui change de sens la change.
const Schema = "diagnosis/1"

// Les états d'une information (R-G1-6) : observée, ou absente et dite telle.
const (
	StateObserved    = "observed"
	StateNotObserved = "not_observed"
	StateWithheld    = "withheld"
)

// OrdersShown est le nombre d'ordres du document.
const OrdersShown = 10

// SectionOrders est le nom de la section d'`truncated` quand des ordres plus
// anciens ne sont pas montrés.
const SectionOrders = "orders"

// Ce que le dossier lit, chacun chez son composant. Rien ici ne parle à
// l'agent : tout se lit en base.
type (
	MachinesSource interface {
		Get(ctx context.Context, id string) (machine.Status, error)
	}
	ResourcesSource interface {
		Current(ctx context.Context, machineID string) (resource.Current, error)
	}
	OrdersSource interface {
		ListActionRuns(ctx context.Context, query action.Query) ([]action.Run, error)
	}
	AlertsSource interface {
		ListAlerts(ctx context.Context, filter alert.Filter) ([]alert.Alert, error)
	}
	EnginesSource interface {
		ListEngines(ctx context.Context) ([]container.Engine, error)
	}
	GapsSource interface {
		Gaps(ctx context.Context, filter directory.Filter) (directory.GapReport, error)
	}
	OSUpdatesSource interface {
		Machine(ctx context.Context, machineID string) (osupdate.Snapshot, error)
	}
	ExposureSource interface {
		Machine(ctx context.Context, machineID string) ([]exposure.Port, error)
	}
	SSHKeysSource interface {
		Machine(ctx context.Context, machineID string) (sshkeys.Snapshot, error)
	}
)

// Sources : ce que Machine lit ; Now juge l'âge de chaque relevé ; Catalog
// donne la phrase (why) de chaque texte de tiers marqué.
type Sources struct {
	Machines  MachinesSource
	Resources ResourcesSource
	Orders    OrdersSource
	Alerts    AlertsSource
	Engines   EnginesSource
	Gaps      GapsSource
	OSUpdates OSUpdatesSource
	Exposure  ExposureSource
	SSHKeys   SSHKeysSource
	Now       time.Time
	Catalog   lang.Catalog
}

// Document est le dossier d'une machine. Les clés sont stables.
type Document struct {
	Schema      string      `json:"schema"`
	Subject     Subject     `json:"subject"`
	Online      Online      `json:"online"`
	Gesture     Gesture     `json:"gesture"`
	Rights      Rights      `json:"rights"`
	Disk        Disk        `json:"disk"`
	Maintenance Maintenance `json:"maintenance"`
	Exposure    Exposure    `json:"exposure"`
	Alerts      Alerts      `json:"alerts"`
	Gaps        Gaps        `json:"gaps"`
	Orders      Orders      `json:"orders"`
	// Truncated : les sections dont une partie manque ; vide quand rien n'est
	// coupé.
	Truncated []string `json:"truncated"`
}

// Machine assemble le dossier de la machine. machine.ErrNotFound si elle
// n'existe pas.
func Machine(ctx context.Context, sources Sources, machineID string) (Document, error) {
	found, err := sources.Machines.Get(ctx, machineID)
	if err != nil {
		return Document{}, err
	}
	document := Document{
		Schema:    Schema,
		Subject:   subjectOf(found, sources.Catalog),
		Online:    onlineOf(found, sources.Now),
		Rights:    rightsOf(found.Agent, sources.Now),
		Truncated: []string{},
	}
	if document.Disk, err = diskOf(ctx, sources, found); err != nil {
		return Document{}, err
	}
	if document.Maintenance, err = maintenanceOf(ctx, sources, found); err != nil {
		return Document{}, err
	}
	if document.Exposure, err = exposureOf(ctx, sources, found); err != nil {
		return Document{}, err
	}
	if document.Alerts, err = alertsOf(ctx, sources.Alerts, alert.Filter{MachineID: found.ID}); err != nil {
		return Document{}, err
	}
	if document.Gaps, err = gapsOf(ctx, sources, found.ID); err != nil {
		return Document{}, err
	}
	if document.Orders, document.Gesture, err = ordersOf(ctx, sources.Orders, action.Query{MachineID: found.ID}, sources.Catalog); err != nil {
		return Document{}, err
	}
	if document.Orders.More {
		document.Truncated = append(document.Truncated, SectionOrders)
	}
	return document, nil
}

// marked : un texte de tiers du dossier, sous sa source et sa borne (R-G1-4).
func marked(source untrusted.Source, text string, catalog lang.Catalog) untrusted.Text {
	return untrusted.Mark(source, text, source.Limit(), catalog)
}

// markedIfAny : comme marked, nil quand le texte manque (la clé s'omet).
func markedIfAny(source untrusted.Source, text string, catalog lang.Catalog) *untrusted.Text {
	if text == "" {
		return nil
	}
	shown := marked(source, text, catalog)
	return &shown
}

// ageSeconds : l'âge d'un instant, nil quand l'instant manque.
func ageSeconds(at, now time.Time) *int64 {
	if at.IsZero() {
		return nil
	}
	age := max(int64(now.Sub(at).Seconds()), 0)
	return &age
}

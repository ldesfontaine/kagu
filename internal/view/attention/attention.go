// Package attention est la liste « à traiter » (G1 R-G1-11) : ce qui a
// cassé ou attend une personne. Il ne garde rien : List lit les demandes,
// les machines et les alertes au moment de la lecture. C'est la seule
// source : l'accueil et, à l'étape 11, les jetons lisent la même fonction ;
// aucun écran ni aucune route ne refait le calcul.
package attention

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/verbrequest"
)

// Kind est le genre d'une ligne ; son libellé est « attention.kind_<genre> ».
type Kind string

const (
	labelPrefix    = "attention.kind_"
	kindCharacters = "abcdefghijklmnopqrstuvwxyz_"
)

var defined []Kind

// Define déclare un genre, une fois, sur le patron de step.Define. Un genre
// mal formé ou déclaré deux fois arrête le programme au démarrage : c'est
// une faute du code.
func Define(name string) Kind {
	if name == "" || strings.Trim(name, kindCharacters) != "" {
		panic(fmt.Sprintf("attention kind %q is malformed", name))
	}
	if slices.Contains(defined, Kind(name)) {
		panic(fmt.Sprintf("attention kind %q is defined twice", name))
	}
	defined = append(defined, Kind(name))
	return Kind(name)
}

// Kinds rend les genres déclarés, dans l'ordre de la liste : le garde des
// catalogues (composed_keys_test.go) les lit pour juger leurs libellés.
func Kinds() []Kind {
	return slices.Clone(defined)
}

// Les genres de l'étape 5. Les étapes 6, 7 et 9 ajoutent les leurs ici.
// address_bad : une adresse dont le verdict a une ligne rouge (objet : l'adresse).
// address_unmigrated : un service dont la public_url n'a pas pris d'adresse
// (objet : le service, qui reçoit une autre adresse ou en perd la public_url).
var (
	KindRequestPending    = Define("request_pending")
	KindMachineOffline    = Define("machine_offline")
	KindAlertOpen         = Define("alert_open")
	KindAddressBad        = Define("address_bad")
	KindAddressUnmigrated = Define("address_unmigrated")
)

// Une ligne par sujet (QA-32) : alert_open laisse les alertes dont le sujet
// a déjà sa ligne sous un autre genre. À compléter à chaque genre ajouté.
var alertsWithTheirOwnLine = []alert.Kind{
	// Le sujet est la machine hors ligne : sa ligne machine_offline.
	alert.KindMachineLost,
}

// Les types d'objet qu'attention nomme lui-même ; une alerte garde le type
// de son objet (alert.ObjectKind).
const (
	ObjectVerbRequest = "verb_request"
	ObjectMachine     = "machine"
	ObjectAddress     = "address"
	ObjectService     = "service"
)

// Object est ce que la ligne désigne.
type Object struct {
	Type string
	ID   string
	Name string
}

// Line : le genre, l'objet, depuis quand, et l'écran où se fait le geste.
// AlertKind est le genre de l'alerte d'une ligne alert_open, dont l'écran
// tire le titre ; vide pour les autres genres.
type Line struct {
	Kind      Kind
	Object    Object
	Since     time.Time
	Screen    string
	AlertKind alert.Kind
}

// Group : les lignes d'un genre (décision de Lucas, 29/11/2026 : l'accueil
// les montre regroupées, avec leur compte, et déplie un genre d'un clic).
type Group struct {
	Kind  Kind
	Lines []Line
}

// Les écrans des lignes. Les demandes se confirment sur l'accueil, dans leur
// carte, jusqu'à T11-17.
const (
	requestsScreen = "/"
	machineScreen  = "/machines/"
	// La fiche d'un service ; son onglet « Adresses » (…/adresses) n'existe que
	// quand il a une adresse : une adresse en défaut y mène, un service dont la
	// public_url n'a pas d'adresse reste sur la fiche.
	serviceScreen        = "/services/annuaire/"
	serviceAddressesPart = "/adresses"
)

// Ce que List lit, chacun chez son composant.
type (
	Requests interface {
		ListPending(ctx context.Context) ([]verbrequest.Request, error)
	}
	Machines interface {
		List(ctx context.Context) ([]machine.Status, error)
	}
	Alerts interface {
		List(ctx context.Context, status alert.Status) ([]alert.Alert, error)
	}
	Addresses interface {
		ListAddressFaults(ctx context.Context) ([]directory.AddressFault, error)
		ListUnmigratedAddresses(ctx context.Context) ([]directory.UnmigratedAddress, error)
	}
)

type Sources struct {
	Requests Requests
	Machines Machines
	Alerts   Alerts
	// Addresses : le store, qui garde les relevés d'adresses ; nil, aucune.
	Addresses Addresses
}

// List rend ce qui attend, un groupe par genre qui a des lignes, dans
// l'ordre de Kinds ; dans un groupe, l'ordre de son composant (les demandes
// les plus anciennes, les machines par nom, les alertes les plus graves).
// L'écran l'affiche tel quel.
func List(ctx context.Context, sources Sources) ([]Group, error) {
	requests, err := pendingRequests(ctx, sources.Requests)
	if err != nil {
		return nil, err
	}
	machines, err := offlineMachines(ctx, sources.Machines)
	if err != nil {
		return nil, err
	}
	alerts, err := openAlerts(ctx, sources.Alerts)
	if err != nil {
		return nil, err
	}
	faults, unmigrated, err := addressLines(ctx, sources.Addresses)
	if err != nil {
		return nil, err
	}
	var groups []Group
	for _, lines := range [][]Line{requests, machines, alerts, faults, unmigrated} {
		if len(lines) > 0 {
			groups = append(groups, Group{Kind: lines[0].Kind, Lines: lines})
		}
	}
	return groups, nil
}

func pendingRequests(ctx context.Context, source Requests) ([]Line, error) {
	pending, err := source.ListPending(ctx)
	if err != nil {
		return nil, err
	}
	lines := make([]Line, 0, len(pending))
	for _, request := range pending {
		lines = append(lines, Line{
			Kind:   KindRequestPending,
			Object: Object{Type: ObjectVerbRequest, ID: request.ID, Name: request.ObjectName},
			Since:  request.CreatedAt,
			Screen: requestsScreen,
		})
	}
	return lines, nil
}

func offlineMachines(ctx context.Context, source Machines) ([]Line, error) {
	statuses, err := source.List(ctx)
	if err != nil {
		return nil, err
	}
	var lines []Line
	for _, status := range statuses {
		if status.PresenceState() != machine.PresenceOffline {
			continue
		}
		lines = append(lines, Line{
			Kind:   KindMachineOffline,
			Object: Object{Type: ObjectMachine, ID: status.ID, Name: status.Name},
			Since:  silentSince(status.Machine),
			Screen: machineScreen + status.ID,
		})
	}
	return lines, nil
}

// silentSince : le dernier signe de vie, ou l'enrôlement d'un agent qui n'en
// a encore donné aucun.
func silentSince(found machine.Machine) time.Time {
	if found.LastSeenAt.IsZero() {
		return found.Agent.EnrolledAt
	}
	return found.LastSeenAt
}

func openAlerts(ctx context.Context, source Alerts) ([]Line, error) {
	open, err := source.List(ctx, alert.StatusOpen)
	if err != nil {
		return nil, err
	}
	var lines []Line
	for _, found := range open {
		if slices.Contains(alertsWithTheirOwnLine, found.Kind) {
			continue
		}
		lines = append(lines, Line{
			Kind:      KindAlertOpen,
			Object:    Object{Type: string(found.Object.Kind), ID: found.Object.ID, Name: found.Object.Name},
			Since:     found.OpenedAt,
			Screen:    alert.ScreenPath(found.ID),
			AlertKind: found.Kind,
		})
	}
	return lines, nil
}

// addressLines : une ligne par adresse au verdict rouge, une par service dont la
// public_url n'a pas d'adresse. Sans source, aucune.
func addressLines(ctx context.Context, source Addresses) (faults, unmigrated []Line, err error) {
	if source == nil {
		return nil, nil, nil
	}
	found, err := source.ListAddressFaults(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, fault := range found {
		faults = append(faults, Line{
			Kind:   KindAddressBad,
			Object: Object{Type: ObjectAddress, ID: fault.AddressID, Name: fault.Host + fault.Path},
			Since:  fault.CheckedAt,
			Screen: serviceScreen + fault.ServiceID + serviceAddressesPart,
		})
	}
	services, err := source.ListUnmigratedAddresses(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, service := range services {
		unmigrated = append(unmigrated, Line{
			Kind:   KindAddressUnmigrated,
			Object: Object{Type: ObjectService, ID: service.ServiceID, Name: service.ServiceName},
			Since:  service.Since,
			Screen: serviceScreen + service.ServiceID,
		})
	}
	return faults, unmigrated, nil
}

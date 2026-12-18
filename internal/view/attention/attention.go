// Package attention est la liste « à traiter » (G1 R-G1-11) : ce qui a
// cassé ou attend une personne. Il ne garde rien : List lit les demandes,
// les machines, les alertes, l'état des services et leurs variables au moment de la lecture. C'est la seule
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
	"github.com/ldesfontaine/kagu/internal/fact/container"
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
var (
	KindRequestPending = Define("request_pending")
	KindMachineOffline = Define("machine_offline")
	KindAlertOpen      = Define("alert_open")
)

// Les genres de l'étape 6 : l'état d'un service (directory.ServiceState).
// Un service en échec est un déploiement en échec quand Kagu le déploie,
// un service arrêté par erreur sinon.
var (
	KindDeployFailed     = Define("deploy_failed")
	KindRolledBack       = Define("rolled_back")
	KindAwaitingDecision = Define("awaiting_decision")
	KindStoppedByError   = Define("stopped_by_error")
)

// variable_missing : un service déployé par Kagu dont une variable
// obligatoire manque à son .env et ne se tire pas (D3), selon le dernier
// rapport de son agent ; une ligne par service. Après les genres de service
// (fiche G1:133-134).
var KindVariableMissing = Define("variable_missing")

// address_bad : une adresse dont le verdict a une ligne rouge (objet : l'adresse).
// address_unmigrated : un service dont la public_url n'a pas pris d'adresse
// (objet : le service, qui reçoit une autre adresse ou en perd la public_url).
// address_on_interface : une adresse de service sur l'hôte de l'interface
// (objet : l'adresse), née avant que cet hôte soit réservé (R-ADR-8) ; elle
// reste en base jusqu'au geste d'une personne.
// Après les genres de service (fiche G1:133-135, R-G1-11).
var (
	KindAddressBad         = Define("address_bad")
	KindAddressUnmigrated  = Define("address_unmigrated")
	KindAddressOnInterface = Define("address_on_interface")
)

// Une ligne par sujet (QA-32) : alert_open laisse les alertes dont le sujet
// a déjà sa ligne sous un autre genre. À compléter à chaque genre ajouté.
var alertsWithTheirOwnLine = []alert.Kind{
	// Le sujet est la machine hors ligne : sa ligne machine_offline.
	alert.KindMachineLost,
	// Le sujet est le service revenu à la version d'avant : sa ligne
	// rolled_back.
	alert.KindServiceRolledBack,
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
	// Diagnosis : l'adresse du dossier de diagnostic de l'objet (G1) ; vide
	// pour un genre dont l'objet n'en a pas encore.
	Diagnosis string
	// MachineID et ServiceID : ce que la portée d'un jeton juge d'une ligne
	// d'alerte, la machine et le service de l'alerte. Jamais sérialisés.
	MachineID string
	ServiceID string
}

// Group : les lignes d'un genre (décision de Lucas, 29/11/2026 : l'accueil
// les montre regroupées, avec leur compte, et déplie un genre d'un clic).
type Group struct {
	Kind  Kind
	Lines []Line
}

// Les écrans des lignes. Les demandes se confirment sur la page « Agents IA »
// (R-G2-2).
const (
	requestsScreen = "/agents-ia"
	machineScreen  = "/machines/"
	// Le dossier d'une machine (G1) : GET /api/machines/{id}/diagnosis.
	machineDiagnosisPrefix = "/api/machines/"
	diagnosisSuffix        = "/diagnosis"
	// Le dossier d'un service (G1) : GET /api/services/{id}/diagnosis.
	serviceDiagnosisPrefix = "/api/services/"
	// La fiche d'un service ; son onglet « Adresses » (…/adresses) n'existe que
	// quand il a une adresse : une adresse en défaut y mène, un service dont la
	// public_url n'a pas d'adresse reste sur la fiche.
	serviceScreen        = "/services/annuaire/"
	serviceAddressesPart = "/adresses"
	serviceVariablesPart = "/variables"
)

// DiagnosisAddress est l'adresse du dossier de diagnostic (G1) d'une machine
// ou d'un service ; vide pour tout autre objet et sans objet. La liste « à
// traiter » et l'activité des jetons y mènent par cette seule définition.
func DiagnosisAddress(objectType, id string) string {
	if id == "" {
		return ""
	}
	switch objectType {
	case ObjectMachine:
		return machineDiagnosisPrefix + id + diagnosisSuffix
	case ObjectService:
		return serviceDiagnosisPrefix + id + diagnosisSuffix
	}
	return ""
}

// ScreenOf est la fiche d'une machine ou d'un service, où se lit son dossier ;
// vide pour tout autre objet et sans objet.
func ScreenOf(objectType, id string) string {
	if id == "" {
		return ""
	}
	switch objectType {
	case ObjectMachine:
		return machineScreen + id
	case ObjectService:
		return serviceScreen + id
	}
	return ""
}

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
		ListAddressesOnHost(ctx context.Context, host string) ([]directory.AddressOnInterface, error)
	}
	Services interface {
		ListDeclaredServices(ctx context.Context, filter directory.Filter) ([]directory.Service, error)
		ServicesWithOpenRun(ctx context.Context) (map[string]bool, error)
	}
	Containers interface {
		List(ctx context.Context, machineID string) ([]container.Container, error)
	}
)

// Sources : ce que List lit ; Now juge la présence des machines des
// services (machine.Observed).
type Sources struct {
	Requests   Requests
	Machines   Machines
	Alerts     Alerts
	Services   Services
	Containers Containers
	Now        time.Time
	// Addresses : le store, qui garde les relevés d'adresses ; nil, aucune.
	Addresses Addresses
	// InterfaceHost : l'hôte canonique de l'interface, que serve lit de
	// public_url au démarrage ; vide, aucune adresse n'est sur lui.
	InterfaceHost string
}

// List rend ce qui attend, un groupe par genre qui a des lignes, dans
// l'ordre de Kinds ; dans un groupe, l'ordre de son composant (les demandes
// les plus anciennes, les machines par nom, les alertes les plus graves, les
// services par nom).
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
	declared, err := sources.Services.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(declared, func(a, b directory.Service) int { return strings.Compare(a.Name, b.Name) })
	services, err := troubledServices(ctx, sources, declared)
	if err != nil {
		return nil, err
	}
	faults, unmigrated, onInterface, err := addressLines(ctx, sources)
	if err != nil {
		return nil, err
	}
	var groups []Group
	for _, lines := range [][]Line{requests, machines, alerts} {
		if len(lines) > 0 {
			groups = append(groups, Group{Kind: lines[0].Kind, Lines: lines})
		}
	}
	for _, kind := range []Kind{KindDeployFailed, KindRolledBack, KindAwaitingDecision, KindStoppedByError} {
		if lines := services[kind]; len(lines) > 0 {
			groups = append(groups, Group{Kind: kind, Lines: lines})
		}
	}
	for _, lines := range [][]Line{missingVariables(declared), faults, unmigrated, onInterface} {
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
			Kind:      KindMachineOffline,
			Object:    Object{Type: ObjectMachine, ID: status.ID, Name: status.Name},
			Since:     silentSince(status.Machine),
			Screen:    machineScreen + status.ID,
			Diagnosis: DiagnosisAddress(ObjectMachine, status.ID),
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
			MachineID: found.MachineID,
			ServiceID: found.ServiceID,
		})
	}
	return lines, nil
}

// troubledServices range par genre les services dont l'état demande une
// personne ; un service dont rien ne dit l'état n'en a pas (sa machine
// muette a sa ligne machine_offline). Since est la dernière écriture du
// service : aucune date de changement d'état n'est gardée.
func troubledServices(ctx context.Context, sources Sources, services []directory.Service) (map[Kind][]Line, error) {
	containers, err := sources.Containers.List(ctx, "")
	if err != nil {
		return nil, err
	}
	machines, err := sources.Machines.List(ctx)
	if err != nil {
		return nil, err
	}
	busy, err := sources.Services.ServicesWithOpenRun(ctx)
	if err != nil {
		return nil, err
	}
	shown := directory.ShownStates(services, containers, machines, sources.Now, busy)
	lines := map[Kind][]Line{}
	for _, service := range services {
		kind, troubled := kindOf(service, shown[service.ID])
		if !troubled {
			continue
		}
		lines[kind] = append(lines[kind], Line{
			Kind:      kind,
			Object:    Object{Type: ObjectService, ID: service.ID, Name: service.Name},
			Since:     service.UpdatedAt,
			Screen:    serviceScreen + service.ID,
			Diagnosis: DiagnosisAddress(ObjectService, service.ID),
		})
	}
	return lines, nil
}

// kindOf : le genre de la ligne d'un service, faux quand son état ne demande
// personne.
func kindOf(service directory.Service, shown directory.Shown) (Kind, bool) {
	if !shown.Known {
		return "", false
	}
	switch shown.State {
	case directory.LifeFailed:
		if service.HasFolder() {
			return KindDeployFailed, true
		}
		return KindStoppedByError, true
	case directory.LifeRolledBack:
		return KindRolledBack, true
	case directory.LifeAwaitingDecision:
		return KindAwaitingDecision, true
	}
	return "", false
}

// missingVariables : une ligne par service qui a son dossier sur la machine
// et une variable obligatoire qui manque (directory.ServiceVariable). Un
// service observé n'a pas de .env que Kagu écrive : aucun rapport ne la
// dirait jamais posée. Since est le dernier rapport qui l'a dite manquante,
// sinon la dernière écriture du service.
func missingVariables(services []directory.Service) []Line {
	var lines []Line
	for _, service := range services {
		if !service.HasFolder() {
			continue
		}
		index := slices.IndexFunc(service.Variables, directory.ServiceVariable.IsMissingRequired)
		if index < 0 {
			continue
		}
		since := service.UpdatedAt
		if seen := service.Variables[index]; seen.Seen {
			since = seen.SeenAt
		}
		lines = append(lines, Line{
			Kind:   KindVariableMissing,
			Object: Object{Type: ObjectService, ID: service.ID, Name: service.Name},
			Since:  since,
			Screen: serviceScreen + service.ID + serviceVariablesPart,
		})
	}
	return lines
}

// addressLines : une ligne par adresse au verdict rouge, une par service dont la
// public_url n'a pas d'adresse, une par adresse sur l'hôte de l'interface.
// Sans source, aucune.
func addressLines(ctx context.Context, sources Sources) (faults, unmigrated, onInterface []Line, err error) {
	source := sources.Addresses
	if source == nil {
		return nil, nil, nil, nil
	}
	found, err := source.ListAddressFaults(ctx)
	if err != nil {
		return nil, nil, nil, err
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
		return nil, nil, nil, err
	}
	for _, service := range services {
		unmigrated = append(unmigrated, Line{
			Kind:   KindAddressUnmigrated,
			Object: Object{Type: ObjectService, ID: service.ServiceID, Name: service.ServiceName},
			Since:  service.Since,
			Screen: serviceScreen + service.ServiceID,
		})
	}
	reserved, err := source.ListAddressesOnHost(ctx, sources.InterfaceHost)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, address := range reserved {
		onInterface = append(onInterface, Line{
			Kind:   KindAddressOnInterface,
			Object: Object{Type: ObjectAddress, ID: address.AddressID, Name: address.Host + address.Path},
			Since:  address.Since,
			Screen: serviceScreen + address.ServiceID + serviceAddressesPart,
		})
	}
	return faults, unmigrated, onInterface, nil
}

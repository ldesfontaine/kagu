package exposure

import (
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/proxymodel"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// VerdictListening : ce que Kagu sait d'un port, jamais plus. Il écoute ; qu'il soit
// joignable de dehors dépend d'un pare-feu que Kagu ne voit pas (R-E2-2).
const VerdictListening = "listening"

// Kind dit par quoi un port est expliqué. Un port qu'aucun fait n'explique est
// « non expliqué » : ce n'est pas un jugement, c'est l'absence de réponse.
type Kind string

const (
	// ByService : un service déclaré publie ce port.
	ByService Kind = "service"
	// ByDocker : un conteneur le publie, que personne n'a déclaré.
	ByDocker Kind = "docker"
	// ByProduct : le port est celui de Kagu sur cette machine.
	ByProduct Kind = "product"
	// ByExpected : l'opérateur l'a marqué « attendu » (R-E2-1).
	ByExpected Kind = "expected"
	// Unexplained : rien ne l'explique.
	Unexplained Kind = "unexplained"
)

// Explanation : l'explication d'un port, calculée à la lecture.
type Explanation struct {
	Kind        Kind
	ServiceID   string
	ServiceName string
	// Note : celle de l'opérateur, pour un port attendu.
	Note string
}

// Port est un port à l'écoute, avec son explication.
type Port struct {
	hostconn.Held
	Explanation Explanation
}

// Facts sont ce dont l'explication d'une machine se déduit.
type Facts struct {
	// Services : les services déclarés sur la machine.
	Services []directory.Service
	// Containers : ses conteneurs, archivés compris.
	Containers []container.Container
	// IsServerMachine : la machine fait tourner le serveur Kagu.
	IsServerMachine bool
	// Interface : le port et la portée d'écoute de l'interface de Kagu ;
	// port 0, inconnu.
	Interface Interface
	// Expected : les ports que l'opérateur a marqués attendus sur la machine.
	Expected []Expected
}

// Interface est l'écoute de l'interface de Kagu : port et portée.
type Interface struct {
	Port  int
	Reach hostconn.Reach
}

// Explain rend l'explication d'un port, dans l'ordre : un service déclaré le
// publie, Docker le publie, c'est un port de Kagu, l'opérateur l'a marqué
// attendu ; sinon, non expliqué.
func Explain(listener hostconn.Listener, facts Facts) Explanation {
	if service, found := publishingService(listener, facts); found {
		return Explanation{Kind: ByService, ServiceID: service.ID, ServiceName: service.Name}
	}
	if publishedByDocker(listener, facts.Containers) {
		return Explanation{Kind: ByDocker}
	}
	if isProductPort(listener, facts) {
		return Explanation{Kind: ByProduct}
	}
	if mark, found := markedExpected(listener, facts.Expected); found {
		return Explanation{Kind: ByExpected, Note: mark.Note}
	}
	return Explanation{Kind: Unexplained}
}

// publishingService cherche le service déclaré qui publie le port : par les
// ports qu'il déclare, ou par ceux que ses conteneurs publient aujourd'hui.
func publishingService(listener hostconn.Listener, facts Facts) (directory.Service, bool) {
	for _, service := range facts.Services {
		if declaresListener(service.Definition().DeclaredHostPortsOver(), listener) {
			return service, true
		}
		for _, item := range facts.Containers {
			if item.DeclaredServiceID == service.ID && publishes(item, listener) {
				return service, true
			}
		}
	}
	return directory.Service{}, false
}

// declaresListener : un port publié sur la boucle locale seule n'explique pas
// le même port écouté plus loin (portée publiée couvre portée écoutée) (ARB-218 : l'explication porte sur le fait entier).
func declaresListener(declared []directory.HostPort, listener hostconn.Listener) bool {
	return slices.ContainsFunc(declared, func(port directory.HostPort) bool {
		published := hostconn.ReachAny
		if port.Loopback {
			published = hostconn.ReachLoopback
		}
		return port.Port == listener.Port && port.Protocol == string(listener.Over()) && published.Covers(listener.Reach)
	})
}

func markedExpected(listener hostconn.Listener, marks []Expected) (Expected, bool) {
	index := slices.IndexFunc(marks, func(mark Expected) bool {
		return mark.Port == listener.Port && mark.Protocol == listener.Over()
	})
	if index < 0 {
		return Expected{}, false
	}
	return marks[index], true
}

func publishedByDocker(listener hostconn.Listener, containers []container.Container) bool {
	return slices.ContainsFunc(containers, func(item container.Container) bool {
		return publishes(item, listener)
	})
}

func publishes(item container.Container, listener hostconn.Listener) bool {
	if item.IsArchived() {
		return false
	}
	return slices.ContainsFunc(item.Ports, func(port container.Port) bool {
		published, readable := publishedReach(port)
		return readable && port.HostPort == listener.Port && port.Protocol == string(listener.Over()) && published.Covers(listener.Reach)
	})
}

// publishedReach rend la portée où le conteneur publie le port ; une adresse
// illisible n'explique rien.
func publishedReach(port container.Port) (hostconn.Reach, bool) {
	if port.IsPublic() {
		return hostconn.ReachAny, true
	}
	address, err := netip.ParseAddr(port.IP)
	if err != nil {
		return "", false
	}
	return hostconn.ReachOf(address), true
}

// isProductPort : l'interface sur la machine du serveur (port et portée),
// 80 et 443 sur la machine du proxy que Kagu installe.
func isProductPort(listener hostconn.Listener, facts Facts) bool {
	if listener.Over() != hostconn.ProtocolTCP {
		return false
	}
	if facts.IsServerMachine && facts.Interface.Port != 0 && listener.Port == facts.Interface.Port && listener.Reach == facts.Interface.Reach {
		return true
	}
	hasProxy := slices.ContainsFunc(facts.Services, func(service directory.Service) bool {
		return service.Definition().ProvidesTheProxy()
	})
	return hasProxy && slices.Contains(proxymodel.Ports, listener.Port)
}

// Ce que le composant attend des autres ; la base les fournit.
type (
	Store interface {
		MachineListening(ctx context.Context, machineID string) ([]hostconn.Held, error)
		ListeningObserved(ctx context.Context, machineID string) (bool, error)
		Marks
	}
	Services interface {
		ListDeclaredServices(ctx context.Context, filter directory.Filter) ([]directory.Service, error)
	}
	Containers interface {
		ListContainers(ctx context.Context, machineID string) ([]container.Container, error)
	}
)

// Service lit l'exposition d'une machine, et porte ce que l'opérateur en dit :
// les ports attendus et les clés reconnues (marks.go).
type Service struct {
	store      Store
	services   Services
	containers Containers
	keys       Keys
	listener   Interface
	alerter    Alerter
	auditor    *audit.Recorder
	now        func() time.Time
}

// New : listener est l'écoute de l'interface de Kagu (port 0 : on ne la sait
// pas).
func New(store Store, services Services, containers Containers, keys Keys, listener Interface) *Service {
	return &Service{store: store, services: services, containers: containers, keys: keys, listener: listener, now: time.Now}
}

// PortsObserved dit si le dernier rapport de la machine portait ses ports. Faux,
// la liste de Machine est celle d'un relevé plus ancien, ou vide : l'écran dit
// « non observé » (E2 §6), pas « rien n'écoute ».
func (s *Service) PortsObserved(ctx context.Context, machineID string) (bool, error) {
	return s.store.ListeningObserved(ctx, machineID)
}

// Machine rend les ports à l'écoute de la machine, chacun avec son
// explication du jour. Sans relevé, la liste est vide.
func (s *Service) Machine(ctx context.Context, machineID string) ([]Port, error) {
	held, err := s.store.MachineListening(ctx, machineID)
	if err != nil {
		return nil, err
	}
	services, err := s.services.ListDeclaredServices(ctx, directory.Filter{MachineID: machineID})
	if err != nil {
		return nil, err
	}
	containers, err := s.containers.ListContainers(ctx, machineID)
	if err != nil {
		return nil, err
	}
	expected, err := s.store.ExpectedPorts(ctx, machineID)
	if err != nil {
		return nil, err
	}
	facts := Facts{Services: services, Containers: containers, IsServerMachine: machineID == machine.LocalID, Interface: s.listener, Expected: expected}
	ports := make([]Port, 0, len(held))
	for _, port := range held {
		ports = append(ports, Port{Held: port, Explanation: Explain(port.Listener, facts)})
	}
	return ports, nil
}

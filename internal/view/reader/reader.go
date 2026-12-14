package reader

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/domain/catalog"
	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/domain/proxmox"
	"github.com/ldesfontaine/kagu/internal/domain/settings"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/firewall"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/role"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/hostinfo"
	"github.com/ldesfontaine/kagu/internal/kit/module"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Reader est ce que le serveur, la page de statut et le fichier de
// l'annuaire lisent de la base sans passer par un composant : une liste,
// un objet, un compte. Rien ici ne vérifie ni ne publie ; une lecture qui
// porte une règle (une fenêtre calculée, un filtre du composant) reste
// chez son composant. Les domaines qui lisent par ce Reader (statut,
// annuaire par le fichier) n'y rendent pas leurs propres types : Go
// refuserait le cycle d'imports.
type Reader interface {
	// MachineNames rend le nom de chaque machine, par identifiant.
	MachineNames(ctx context.Context) (map[string]string, error)

	// ListContainers rend les fiches d'une machine, archivées comprises ;
	// toutes les machines si machineID est vide.
	ListContainers(ctx context.Context, machineID string) ([]container.Container, error)
	GetContainer(ctx context.Context, id string) (container.Container, error)
	ListEngines(ctx context.Context) ([]container.Engine, error)
	// CountContainers compte les conteneurs vivants ; parmi ceux dont la
	// machine est observée depuis observedSince (machine.ObservedSince), ceux
	// qui demandent attention (container.NeedsAttention, écrit en SQL) ; et
	// ceux dont la machine ne l'est pas (état inconnu).
	CountContainers(ctx context.Context, observedSince time.Time) (total, attention, unknown int, err error)
	// CountContainerUpdates compte les conteneurs vivants qui ont une mise à
	// jour et dont l'unité veut la voir (politique « watch »).
	CountContainerUpdates(ctx context.Context) (int, error)

	// ListProbes rend les sondes d'une machine, toutes si machineID est vide.
	ListProbes(ctx context.Context, machineID string) ([]probe.Probe, error)
	GetProbe(ctx context.Context, id string) (probe.Probe, error)
	// CountProbes compte les sondes et celles à traiter : hors ligne.
	CountProbes(ctx context.Context) (total, attention int, err error)
	ListProbeResults(ctx context.Context, probeID string, limit int) ([]probe.Result, error)
	// ListProbeDays rend les jours d'une sonde depuis l'instant donné, ou
	// de toutes si probeID est vide.
	ListProbeDays(ctx context.Context, probeID string, from time.Time) ([]probe.Day, error)

	ListHeartbeats(ctx context.Context) ([]heartbeat.Heartbeat, error)
	GetHeartbeat(ctx context.Context, id string) (heartbeat.Heartbeat, error)
	// CountHeartbeats compte les moniteurs et ceux à traiter : en retard
	// ou en échec.
	CountHeartbeats(ctx context.Context) (total, attention int, err error)
	ListPings(ctx context.Context, heartbeatID string, limit int) ([]heartbeat.Ping, error)
	ListRuns(ctx context.Context, heartbeatID string, limit int) ([]heartbeat.Run, error)

	// ListCatalogModels rend la dernière version de chaque modèle du catalogue,
	// par nom ; GetCatalogModel celle d'un nom (catalog.ErrNotFound).
	ListCatalogModels(ctx context.Context) ([]catalog.Model, error)
	GetCatalogModel(ctx context.Context, name string) (catalog.Model, error)
	// GetCatalogIcon rend l'icône de la dernière version d'un modèle et son
	// type exact ; catalog.ErrNotFound sans modèle ou sans icône.
	GetCatalogIcon(ctx context.Context, name string) (image []byte, imageType string, err error)
	// CountExternalDestinations compte les destinations de sauvegarde.
	CountExternalDestinations(ctx context.Context) (int, error)

	ListDeclaredServices(ctx context.Context, filter directory.Filter) ([]directory.Service, error)
	GetDeclaredService(ctx context.Context, id string) (directory.Service, error)
	// ServicesWithOpenRun rend les services dont le verrou est pris (R-D1-6) :
	// la lecture de « en cours », une fois par écran.
	ServicesWithOpenRun(ctx context.Context) (map[string]bool, error)
	// DeployedServiceIDs rend les services gérés ou libres : depuis la 062,
	// c'est leur mode qui dit « déployé » (R-C1-2).
	DeployedServiceIDs(ctx context.Context) (map[string]bool, error)
	// ListServiceLinks rend les sondes et les composants de statut qui
	// visent le service.
	ListServiceLinks(ctx context.Context, serviceID string) (directory.Links, error)
	// ListAddresses rend les adresses d'un service, chacune avec son dernier
	// relevé.
	ListAddresses(ctx context.Context, serviceID string) ([]directory.Address, error)
	// ListAddressFaults et ListUnmigratedAddresses nourrissent la liste « à
	// traiter » (attention.Addresses).
	ListAddressFaults(ctx context.Context) ([]directory.AddressFault, error)
	ListUnmigratedAddresses(ctx context.Context) ([]directory.UnmigratedAddress, error)
	ListAddressesOnHost(ctx context.Context, host string) ([]directory.AddressOnInterface, error)
	ListProjects(ctx context.Context) ([]directory.Project, error)
	GetProject(ctx context.Context, id string) (directory.Project, error)
	// ListPlacementChoices rend les choix d'après la migration qui restent à
	// faire (R-C1-8), par nom de service.
	ListPlacementChoices(ctx context.Context) ([]directory.PlacementChoice, error)
	// ListIgnoredKeys rend les clés ignorées d'une machine, de toutes si
	// machineID est vide.
	ListIgnoredKeys(ctx context.Context, machineID string) ([]directory.IgnoredKey, error)

	ListAlerts(ctx context.Context, filter alert.Filter) ([]alert.Alert, error)
	GetAlert(ctx context.Context, id int64) (alert.Alert, error)
	CountAlerts(ctx context.Context) (alert.Counts, error)
	ListDeliveries(ctx context.Context, alertID int64) ([]alert.Delivery, error)
	ListChannels(ctx context.Context) ([]alert.Channel, error)
	GetChannel(ctx context.Context, id int64) (alert.Channel, error)
	ListMutes(ctx context.Context) ([]alert.Mute, error)

	// LoadSettings rend des réglages vides tant que rien n'est réglé.
	LoadSettings(ctx context.Context) (settings.Settings, error)

	// ListAuditEvents rend une page du journal, du plus récent au plus ancien.
	ListAuditEvents(ctx context.Context, query audit.Query) ([]audit.Event, error)

	// CountAuditForwarding dit combien de canaux reçoivent le journal et
	// combien de ses livraisons sont en échec.
	CountAuditForwarding(ctx context.Context) (channels int, failing int, err error)

	// ListActionRuns rend les ordres envoyés aux agents, d'une machine ou de
	// toutes, du plus récent au plus ancien, avec leur sortie.
	ListActionRuns(ctx context.Context, query action.Query) ([]action.Run, error)
	// GetActionRun rend un ordre et sa sortie ; sql.ErrNoRows, enveloppé,
	// s'il n'existe plus.
	GetActionRun(ctx context.Context, id string) (action.Run, error)

	// ListLogCaptures rend les extraits de journal pris quand un service a
	// échoué, du plus récent au plus ancien.
	ListLogCaptures(ctx context.Context, serviceID string) ([]agentwire.LogCapture, error)
	// ListServiceReleases rend les versions d'un service, du rang le plus
	// haut au plus bas.
	ListServiceReleases(ctx context.Context, serviceID string) ([]deploy.Release, error)

	// GetProxmoxView rend l'hôte Proxmox d'une machine avec ses VM et ses
	// stockages, jamais son secret ; proxmox.ErrNotFound sans hôte.
	GetProxmoxView(ctx context.Context, machineID string) (proxmox.View, error)
	// ListFirewalls rend chaque pare-feu déclaré avec le compte de son
	// relevé, jamais son secret.
	ListFirewalls(ctx context.Context) ([]firewall.Summary, error)
	// GetFirewallView rend un pare-feu avec son dernier relevé, jamais son
	// secret ; firewall.ErrNotFound s'il n'existe pas.
	GetFirewallView(ctx context.Context, id string) (firewall.View, error)
	// ProxmoxSummaries rend, par machine, ce qu'elle porte ou ce qu'elle est
	// pour Proxmox ; une machine que rien ne lie n'y figure pas.
	ProxmoxSummaries(ctx context.Context) (map[string]proxmox.Summary, error)

	// MachineRoles rend, par machine, les rôles que son agent y a reconnus ;
	// une machine sans rôle n'y figure pas.
	MachineRoles(ctx context.Context) (map[string][]role.Role, error)
	// MachineStorage rend les disques physiques et les pools que l'agent de la
	// machine a rapportés ; vides tant qu'il n'a rien dit.
	MachineStorage(ctx context.Context, machineID string) (hostinfo.Storage, error)
	// MachineModules rend, par machine, les modules qu'elle porte : ceux de
	// son rôle et ceux que l'agent observe.
	MachineModules(ctx context.Context) (map[string][]module.ID, error)
	// InstallationModules dit, pour chaque module de l'installation, s'il est
	// configuré : au moins un objet du module existe.
	InstallationModules(ctx context.Context) ([]module.State, error)
}

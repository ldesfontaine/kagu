package directory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/link"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/deletion"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/wait"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que l'annuaire attend de la base ; le paquet store le fournit. Chaque
// écriture est une transaction, et rend l'erreur précise du refus.
type Store interface {
	InsertDeclaredService(ctx context.Context, service Service) error
	// InsertDeclaredServiceInNewEnvironment écrit l'environnement, puis le
	// service qui y est rangé, dans une seule transaction : un refus du
	// service ne laisse pas l'environnement.
	InsertDeclaredServiceInNewEnvironment(ctx context.Context, service Service, environment Environment) error
	// InsertDeclaredServiceInNewProject écrit le projet et son principal, puis
	// le service qui y est rangé, dans une seule transaction.
	InsertDeclaredServiceInNewProject(ctx context.Context, service Service, project Project) error
	// UpdateDeclaredService réécrit la définition entière : unités,
	// fournitures et environnement. Une unité qui garde son identifiant reste la
	// même ; celles qui manquent sont supprimées.
	UpdateDeclaredService(ctx context.Context, service Service) error
	// ReplaceMachine passe les services de lost, et leurs sauvegardes
	// externes, sur by, en une transaction ; ErrReplaceByTaken si by en a
	// déjà. Rend le nombre de services passés.
	ReplaceMachine(ctx context.Context, lostID, byID string, at time.Time) (int, error)
	GetDeclaredService(ctx context.Context, id string) (Service, error)
	// ManageDeclaredService fige le dossier et le projet Compose d'un service
	// rangé et le passe en « managed » ; ErrManagedUnplaced s'il n'est pas
	// rangé, ErrFolderTaken si le dossier est pris sur sa machine.
	ManageDeclaredService(ctx context.Context, id, folder, composeProject string, at time.Time) error
	// AdoptDeclaredService écrit « Confirmer » dans une transaction : le
	// rangement, les dossiers relevés des unités, la prise en main ;
	// ErrAdoptNotObserved si le service n'est plus observé.
	AdoptDeclaredService(ctx context.Context, adopt Adopt) error
	// UnadoptDeclaredService rend la main : ErrUnadoptStarted après le
	// premier démarrage, ErrUnadoptNotAdopted sans avant à rendre.
	UnadoptDeclaredService(ctx context.Context, id string, at time.Time) error
	// SetDeclaredServiceLife pose la vie d'un service géré ou libre ; faux
	// pour un service observé ou absent, ou déjà dans cette vie.
	SetDeclaredServiceLife(ctx context.Context, id string, life Life) (bool, error)
	// HoldDeclaredServiceProxySubnet garde la /28 du réseau du service avec
	// le proxy ; une plage déjà gardée ne change pas.
	HoldDeclaredServiceProxySubnet(ctx context.Context, id, subnet string) error
	ListDeclaredServices(ctx context.Context, filter Filter) ([]Service, error)
	// DeleteDeclaredService relit le plan du service et le supprime dans la
	// même transaction : si des sondes ou des composants le visent encore,
	// rien n'est supprimé et l'erreur est un *deletion.RefusedError.
	DeleteDeclaredService(ctx context.Context, id string) error
	DeclaredServiceDeletionPlan(ctx context.Context, id string) (deletion.Plan, error)
	// PurgeDeclaredService efface un service retiré, ses membres de page de
	// statut et le lien de ses sondes, dans une transaction ; ErrNotFound s'il
	// n'est plus retiré.
	PurgeDeclaredService(ctx context.Context, id string) (lastRelease int, err error)
	DeclaredServicePurgePlan(ctx context.Context, id string) (deletion.Plan, error)
	// GetUnit rend une unité, ErrUnitNotFound si elle n'existe plus.
	GetUnit(ctx context.Context, id string) (Unit, error)
	// SetUnitUpdatePolicy écrit la politique de l'unité et rien d'autre ;
	// ErrUnitNotFound si elle n'existe plus.
	SetUnitUpdatePolicy(ctx context.Context, unitID string, policy container.UpdatePolicy) error
	// SetUnitImage écrit la version et l'empreinte de l'unité, date son
	// service, et rien d'autre ; ErrUnitNotFound si elle n'existe plus.
	SetUnitImage(ctx context.Context, image container.UnitImage, at time.Time) error
	InsertProject(ctx context.Context, project Project) error
	UpdateProject(ctx context.Context, project Project) error
	GetProject(ctx context.Context, id string) (Project, error)
	ListProjects(ctx context.Context) ([]Project, error)
	// DeleteProject relit le plan du projet et le retire dans la même
	// transaction ; un plan retenu est un *deletion.RefusedError.
	DeleteProject(ctx context.Context, id string) error
	ProjectDeletionPlan(ctx context.Context, id string) (deletion.Plan, error)
	// InsertEnvironment écrit un environnement neuf dans son projet :
	// ErrProjectNotFound s'il n'existe plus, ErrEnvironmentNameTaken si le
	// nom y est déjà.
	InsertEnvironment(ctx context.Context, environment Environment) error
	// DeleteEnvironment relit le plan de l'environnement et le retire, avec
	// ses déclarations, dans la même transaction ; un plan retenu est un
	// *deletion.RefusedError. ErrEnvironmentNotFound s'il n'existe plus. Il
	// rend les machines des déclarations parties.
	DeleteEnvironment(ctx context.Context, id string) (machineIDs []string, err error)
	EnvironmentDeletionPlan(ctx context.Context, id string) (deletion.Plan, error)
	// MoveDeclaredService écrit le déplacement : refus lus avant d'écrire,
	// comme pour une déclaration (environnement, R-C1-2, R-C1-3).
	MoveDeclaredService(ctx context.Context, move Move) error
	// SetEnvironmentBackup coche ou décoche la sauvegarde d'un environnement
	// (R-E3-18), et rend l'environnement avant le geste ; ErrEnvironmentNotFound
	// s'il n'existe pas.
	SetEnvironmentBackup(ctx context.Context, id string, backup bool) (EnvironmentBackup, error)
	// ListIgnoredKeys rend les clés ignorées d'une machine, de toutes si
	// machineID est vide, par machine, genre et valeur.
	ListIgnoredKeys(ctx context.Context, machineID string) ([]IgnoredKey, error)
	// InsertIgnoredKey est sans effet si la clé y est déjà ; une machine
	// inconnue est refusée par machine.ErrUnknown.
	InsertIgnoredKey(ctx context.Context, key IgnoredKey) error
	DeleteIgnoredKey(ctx context.Context, key IgnoredKey) error
	// ListAddresses rend les adresses d'un service, de tous si serviceID est
	// vide, chacune avec son dernier relevé.
	ListAddresses(ctx context.Context, serviceID string) ([]Address, error)
	// InsertAddress écrit l'adresse et prend son hôte dans address_hosts, dans
	// la même transaction : ErrAddressHostTaken si un autre service tient
	// l'hôte, ErrAddressTaken si l'hôte et le chemin existent déjà.
	InsertAddress(ctx context.Context, address Address) error
	// DeleteAddress retire l'adresse ; son hôte se libère avec la dernière
	// adresse de son service sur cet hôte.
	DeleteAddress(ctx context.Context, address Address) error
	// UpdateAddressProtection écrit le SSO, la case « Ne pas indexer » et
	// l'utilisateur de l'adresse ; ErrAddressNotFound si elle n'existe plus.
	UpdateAddressProtection(ctx context.Context, address Address) error
	// AddressHostHolder rend le service qui tient l'hôte (forme canonique) ;
	// vide si personne.
	AddressHostHolder(ctx context.Context, host string) (string, error)
	// ListUnmigratedAddresses rend les services dont la public_url n'est
	// reprise par aucune de leurs adresses.
	ListUnmigratedAddresses(ctx context.Context) ([]UnmigratedAddress, error)
	// ClearPublicURL efface la public_url d'un service et date le service ;
	// ErrNotFound s'il n'existe plus.
	ClearPublicURL(ctx context.Context, id string, at time.Time) error
	// SaveAddressVerdict garde le relevé d'une adresse et écrase le précédent.
	SaveAddressVerdict(ctx context.Context, addressID string, verdict Verdict) error
	// MachineReach rend l'adresse par laquelle la machine se présente à serve
	// (vide tant qu'elle n'en a pas donné), son domaine de base et son nom
	// public ; machine.ErrNotFound pour une machine inconnue.
	MachineReach(ctx context.Context, machineID string) (MachineReach, error)
	// MachineNames rend le nom de chaque machine, par identifiant.
	MachineNames(ctx context.Context) (map[string]string, error)
	// ListProbes rend les sondes d'une machine, de toutes si machineID est
	// vide ; ListLinks, les liens dont une extrémité est sur la machine, tous
	// si machineID est vide.
	ListProbes(ctx context.Context, machineID string) ([]probe.Probe, error)
	ListLinks(ctx context.Context, machineID string) ([]link.Link, error)
	// CopyEnvironment écrit la copie d'un environnement en une transaction :
	// rien n'est écrit si un des services, une adresse, une sonde ou un lien
	// est refusé (R-C2-7).
	CopyEnvironment(ctx context.Context, copy EnvironmentCopy) error
}

// Containers est ce que l'annuaire lit des conteneurs observés : les
// vivants d'une machine (de toutes si machineID est vide), et une fiche par
// son identifiant, archivée comprise.
type Containers interface {
	List(ctx context.Context, machineID string) ([]container.Container, error)
	Get(ctx context.Context, id string) (container.Container, error)
}

// ImageChecks est ce que l'annuaire lit des constats sur les images, dont
// l'empreinte tirée localement.
type ImageChecks interface {
	Checks(ctx context.Context, machineID string) (map[string]update.Check, error)
}

// Rematcher refait le rattachement des conteneurs d'une machine : il se
// lance après chaque écriture de l'annuaire. nil est toléré.
type Rematcher interface {
	Rematch(ctx context.Context, machineID string) error
}

// Assigner redit à une machine les images qu'elle ne doit plus interroger :
// c'est la politique des unités qui les désigne. nil est toléré.
type Assigner interface {
	Assign(ctx context.Context, machineID string)
}

// Watcher reçoit chaque changement visible : le direct s'y branche. nil
// est toléré.
type Watcher interface {
	DirectoryChanged()
}

type Directory struct {
	store      Store
	watcher    Watcher
	containers Containers
	checks     ImageChecks
	units      Units
	rematcher  Rematcher
	assigner   Assigner
	linker     Linker
	observer   Observer
	judge      AddressJudge
	// interfaceHost : l'hôte canonique de l'interface, réservé (SetInterfaceURL).
	interfaceHost string
	// spawn lance le verdict d'après un déploiement (SetSpawner) ; pause attend
	// entre deux tours de WatchAddresses. Les tests posent les leurs.
	spawn func(work func(ctx context.Context))
	pause func(ctx context.Context, delay time.Duration) bool
	// resolver résout l'hôte du registre d'une image nouvelle (R-D1-16).
	resolver Resolver
	auditor  *audit.Recorder
	logger   *slog.Logger
	now      func() time.Time
	// installing range les installations du catalogue l'une après l'autre :
	// le jugement et l'écriture tiennent ensemble, sans quoi deux gestes
	// simultanés déclarent deux proxys sur une machine (R-D5-1, ARB-91).
	installing sync.Mutex
	// editing range les éditions : la lecture d'avant, le jugement
	// (R-D4-7 compris) et l'écriture tiennent ensemble, sans quoi deux
	// modifications parties de la même empreinte passeraient toutes deux.
	editing sync.Mutex
	// copying range les copies d'environnement : le plan refait et l'écriture
	// tiennent ensemble, sans quoi deux copies du même nom passeraient le
	// plan (l'index unique reste le filet, R-C2-7).
	copying sync.Mutex
}

func New(store Store, logger *slog.Logger) *Directory {
	return &Directory{store: store, logger: logger, now: time.Now, pause: wait.For, resolver: net.DefaultResolver}
}

func (d *Directory) SetResolver(resolver Resolver) {
	d.resolver = resolver
}

func (d *Directory) SetClock(now func() time.Time) {
	d.now = now
}

func (d *Directory) SetWatcher(watcher Watcher) {
	d.watcher = watcher
}

// SetObserved branche ce que la machine montre : sans lui, l'écart voit
// chaque service déclaré comme absent.
func (d *Directory) SetObserved(containers Containers, checks ImageChecks) {
	d.containers = containers
	d.checks = checks
}

func (d *Directory) SetRematcher(rematcher Rematcher) {
	d.rematcher = rematcher
}

func (d *Directory) SetAssigner(assigner Assigner) {
	d.assigner = assigner
}

func (d *Directory) changed() {
	if d.watcher != nil {
		d.watcher.DirectoryChanged()
	}
}

// CreateService déclare un service. Il naît de l'opérateur et sans rien à
// vérifier ; les identifiants, ceux des unités comprises, sont tirés ici :
// un identifiant d'unité donné par l'appelant n'a pas de sens avant que le
// service existe, il est ignoré.
func (d *Directory) CreateService(ctx context.Context, definition ServiceDefinition) (Service, error) {
	return d.createService(ctx, definition, placement{})
}

// InstallService déclare le service d'un modèle du catalogue (catalog.install),
// sans rien déployer. admit juge le modèle sur ce que la base tient, sous le
// verrou des installations : son refus n'écrit rien. L'audit garde le modèle
// d'où il vient, en plus de la création.
func (d *Directory) InstallService(ctx context.Context, definition ServiceDefinition, model string, admit func(ctx context.Context) error) (Service, error) {
	d.installing.Lock()
	defer d.installing.Unlock()
	if err := admit(ctx); err != nil {
		return Service{}, err
	}
	created, err := d.CreateService(ctx, definition)
	if err != nil {
		return Service{}, err
	}
	event := serviceEvent(audit.ServiceInstall, created)
	event.Details["model"] = model
	d.auditor.Record(ctx, event)
	return created, nil
}

// NewEnvironment est l'environnement qu'une déclaration crée dans un projet
// qui existe, s'il n'y est pas encore.
type NewEnvironment struct {
	ProjectID string
	Name      string
}

// CreateServiceInNewEnvironment déclare le service dans l'environnement
// nommé du projet ; absent, il est créé dans la même transaction que la
// déclaration (R-C1-1). La définition ne nomme alors aucun environnement.
func (d *Directory) CreateServiceInNewEnvironment(ctx context.Context, definition ServiceDefinition, target NewEnvironment) (Service, error) {
	if definition.EnvironmentID != "" {
		return Service{}, ErrEnvironmentInvalid
	}
	target.Name = strings.TrimSpace(target.Name)
	if err := CheckEnvironmentName(target.Name); err != nil {
		return Service{}, err
	}
	project, err := d.store.GetProject(ctx, target.ProjectID)
	if err != nil {
		return Service{}, err
	}
	for _, existing := range project.Environments {
		if existing.Name == target.Name {
			definition.EnvironmentID = existing.ID
			return d.createService(ctx, definition, placement{})
		}
	}
	id, err := NewID(EnvironmentPrefix)
	if err != nil {
		return Service{}, fmt.Errorf("generate environment id: %w", err)
	}
	now := d.now()
	definition.EnvironmentID = id
	environment := Environment{ID: id, ProjectID: project.ID, Name: target.Name, CreatedAt: now, UpdatedAt: now}
	return d.createService(ctx, definition, placement{environment: &environment})
}

// CreateServiceInNewProject déclare le service dans le principal d'un projet
// créé du même geste, dans la même transaction (R-C1-1). La définition ne
// nomme alors aucun environnement.
func (d *Directory) CreateServiceInNewProject(ctx context.Context, definition ServiceDefinition, target ProjectDefinition) (Service, error) {
	if definition.EnvironmentID != "" {
		return Service{}, ErrEnvironmentInvalid
	}
	project, err := d.newProject(target)
	if err != nil {
		return Service{}, err
	}
	main, _ := project.Main()
	definition.EnvironmentID = main.ID
	created, err := d.createService(ctx, definition, placement{project: &project})
	if err != nil {
		return Service{}, err
	}
	d.auditor.Record(ctx, projectEvent(audit.ProjectCreate, project))
	return created, nil
}

// placement est ce que la déclaration crée avec le service : un environnement
// ou un projet, jamais les deux.
type placement struct {
	environment *Environment
	project     *Project
}

// createService écrit la déclaration, avec l'environnement qu'elle crée s'il y
// en a un.
func (d *Directory) createService(ctx context.Context, definition ServiceDefinition, created placement) (Service, error) {
	definition = definition.Complete()
	if err := CheckDeclaration(definition, ""); err != nil {
		return Service{}, err
	}
	id, err := NewID(ServicePrefix)
	if err != nil {
		return Service{}, fmt.Errorf("generate service id: %w", err)
	}
	units, err := freshUnits(id, definition)
	if err != nil {
		return Service{}, err
	}
	now := d.now()
	declared := serviceOf(id, definition, units)
	declared.DeclaredBy = ByOperator
	declared.CreatedAt = now
	declared.UpdatedAt = now
	switch {
	case created.environment != nil:
		err = d.store.InsertDeclaredServiceInNewEnvironment(ctx, declared, *created.environment)
	case created.project != nil:
		err = d.store.InsertDeclaredServiceInNewProject(ctx, declared, *created.project)
	default:
		err = d.store.InsertDeclaredService(ctx, declared)
	}
	if err != nil {
		return Service{}, err
	}
	d.logger.Info("declared service created", "service_id", id, "name", declared.Name, "machine_id", declared.MachineID)
	d.auditor.Record(ctx, declarationEvent(audit.ServiceCreate, declared, ServiceDefinition{}))
	d.settle(ctx, declared.MachineID)
	d.changed()
	return d.store.GetDeclaredService(ctx, id)
}

// UpdateService remplace la définition, sur place : l'identifiant, la
// provenance, la machine et la date de création restent : une définition qui
// nomme une autre machine est refusée (R-OBJ-12). Une unité absente de la
// définition est supprimée.
func (d *Directory) UpdateService(ctx context.Context, id string, definition ServiceDefinition) (Service, error) {
	d.editing.Lock()
	defer d.editing.Unlock()
	before, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	updated, err := editedService(before, definition, d.now())
	if err != nil {
		return Service{}, err
	}
	if err := d.store.UpdateDeclaredService(ctx, updated); err != nil {
		return Service{}, err
	}
	d.noteUpdated(ctx, updated, before.Definition())
	return d.store.GetDeclaredService(ctx, id)
}

// editedService juge la définition qui remplace celle de before et rend le
// service à écrire : l'identifiant, la provenance et la date de création
// restent.
func editedService(before Service, definition ServiceDefinition, at time.Time) (Service, error) {
	definition = definition.Complete()
	if definition.MachineID != before.MachineID {
		return Service{}, ErrMachineFixed
	}
	if err := definition.CheckFilesRead(before); err != nil {
		return Service{}, err
	}
	if err := CheckDeclaration(definition, before.Name); err != nil {
		return Service{}, err
	}
	units, err := keptUnits(before.ID, definition, before.Units)
	if err != nil {
		return Service{}, err
	}
	updated := serviceOf(before.ID, definition, units)
	// L'adresse publique n'est plus écrite : la valeur d'avant la 065 reste.
	updated.PublicURL = before.PublicURL
	updated.DeclaredBy = before.DeclaredBy
	updated.FirstStartDone = before.FirstStartDone
	// La /28 est au service, pas à la version : un retour la garde.
	updated.ProxySubnet = before.ProxySubnet
	updated.CreatedAt = before.CreatedAt
	updated.UpdatedAt = at
	return updated, nil
}

// noteUpdated dit une édition écrite : journal, audit (la différence avec
// before), rapprochement de sa machine.
func (d *Directory) noteUpdated(ctx context.Context, updated Service, before ServiceDefinition) {
	d.logger.Info("declared service updated", "service_id", updated.ID, "name", updated.Name, "machine_id", updated.MachineID)
	d.auditor.Record(ctx, declarationEvent(audit.ServiceUpdate, updated, before))
	d.settle(ctx, updated.MachineID)
	d.changed()
}

// RestoredService juge la remise de current à l'instantané d'une version
// (R-D2-4), comme l'édition, et rend le service à écrire. Une unité de
// l'instantané retirée depuis revient comme une unité nouvelle : son
// identifiant n'existe plus. Le magasin l'écrit dans la transaction qui clôt
// la version ratée.
func RestoredService(current Service, snapshot ServiceDefinition, at time.Time) (Service, error) {
	// Une version d'avant « Remplacer par cette machine » nomme l'ancienne :
	// revenir à elle ne déplace pas le service.
	snapshot.MachineID = current.MachineID
	snapshot.Units = slices.Clone(snapshot.Units)
	for index, unit := range snapshot.Units {
		if !slices.ContainsFunc(current.Units, func(kept Unit) bool { return kept.ID == unit.ID }) {
			snapshot.Units[index].ID = ""
		}
	}
	return editedService(current, snapshot, at)
}

// AnnounceRestored dit la remise déjà écrite par le magasin (RestoredService)
// comme une édition : journal, audit service.update sous l'acteur du
// contexte, rapprochement. before est la déclaration remplacée.
func (d *Directory) AnnounceRestored(ctx context.Context, id string, before ServiceDefinition) error {
	restored, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return err
	}
	d.noteUpdated(ctx, restored, before)
	return nil
}

// AnnounceRestoreRefused dit la remise que l'annuaire a refusée (key est la clé
// du refus) quand le run runID a clos sa version : la déclaration est restée
// telle quelle. Journal Error et audit, sous l'acteur du contexte.
func (d *Directory) AnnounceRestoreRefused(ctx context.Context, id, key, runID string) error {
	service, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return err
	}
	d.logger.Error("restore of the active declaration refused", "service_id", id, "run_id", runID, "key", key)
	d.auditor.Record(ctx, audit.Event{
		Action: audit.ServiceRestoreRefused, ObjectID: service.ID, ObjectName: service.Name,
		Details: audit.Details{"key": key, "service_id": service.ID, "run_id": runID},
	})
	return nil
}

// CheckDeclaration juge une déclaration complétée comme la création et
// l'édition la jugent : le nom saisi (before est celui d'avant, vide à la
// création), puis la définition. Rien n'est lu en base : l'environnement et
// les noms pris se jugent à l'écriture.
func CheckDeclaration(definition ServiceDefinition, before string) error {
	if err := CheckServiceName(definition.Name, before); err != nil {
		return err
	}
	return definition.Validate()
}

// Declarant dit qui déclare, pour juger le registre d'une image nouvelle
// (R-D1-16). Le zéro est le jeton : qui ne se dit pas ne confirme rien.
type Declarant int

const (
	// DeclaredByToken : un jeton d'API, qui ne confirme jamais.
	DeclaredByToken Declarant = iota
	// DeclaredByPerson : une personne connectée qui n'a pas confirmé.
	DeclaredByPerson
	// ConfirmedByPerson : une personne qui a répondu oui à la question « Ce
	// registre est sur votre machine ou votre réseau ? ».
	ConfirmedByPerson
)

// registryHost est ce que le serveur sait de l'hôte d'un registre.
type registryHost int

const (
	registryPublic registryHost = iota
	// registryLocal : la machine ou son réseau (egress.Forbidden ou
	// egress.Private), écrit ou résolu.
	registryLocal
	// registryUnresolved : un nom que le DNS du serveur ne résout pas.
	registryUnresolved
)

// CheckRegistries juge, au moment de déclarer, l'hôte du registre de chaque
// image nouvelle de after (R-D1-16). Un jeton est refusé pour un registre
// local comme pour un nom non résolu, sous la même clé : une clé à part lui
// dirait quels noms le serveur résout. Une personne voit la question pour un
// registre local tant qu'elle n'a pas confirmé ; un nom non résolu s'écrit
// sans question, le serveur ne résout pas comme la machine qui tire.
func (d *Directory) CheckRegistries(ctx context.Context, before, after ServiceDefinition, declarant Declarant) error {
	for _, host := range NewRegistries(before, after) {
		if refusesRegistry(declarant, d.judgeRegistryHost(ctx, host)) {
			return ErrRegistryLocal
		}
	}
	return nil
}

func refusesRegistry(declarant Declarant, host registryHost) bool {
	switch host {
	case registryLocal:
		return declarant != ConfirmedByPerson
	case registryUnresolved:
		return declarant == DeclaredByToken
	}
	return false
}

// NewRegistries rend, sans doublon, le registre de chaque image nouvelle de
// after : une unité ajoutée, ou une unité gardée dont le registre change, les
// unités appariées par identifiant comme Classify les apparie. Une image qui
// reste ne se rejuge pas : sa version se change par jeton au niveau 1. Une
// image qui ne se lit pas n'a pas de registre : la validation la refusera.
func NewRegistries(before, after ServiceDefinition) []string {
	declared := make(map[string]string, len(before.Units))
	for _, unit := range before.Units {
		if ref, err := registry.Parse(unit.Image); err == nil {
			declared[unit.ID] = ref.Registry
		}
	}
	var registries []string
	for _, unit := range after.Units {
		ref, err := registry.Parse(unit.Image)
		if unit.Image == "" || err != nil || slices.Contains(registries, ref.Registry) {
			continue
		}
		if previous, kept := declared[unit.ID]; unit.ID == "" || !kept || previous != ref.Registry {
			registries = append(registries, ref.Registry)
		}
	}
	return registries
}

// judgeRegistryHost juge l'hôte écrit d'un registre, avec ou sans port :
// « localhost » et une adresse locale sans résoudre (egress.PrivateHost), un
// nom par ce qu'il résout ; une seule adresse locale suffit.
func (d *Directory) judgeRegistryHost(ctx context.Context, host string) registryHost {
	if egress.PrivateHost(host) {
		return registryLocal
	}
	ips := resolve(ctx, d.resolver, egress.HostName(host))
	switch {
	case len(ips) == 0:
		return registryUnresolved
	case localAddress(ips) != nil:
		return registryLocal
	}
	return registryPublic
}

// RegistryIsLocal dit si l'hôte d'un registre est sur la machine ou son
// réseau : le même juge que CheckRegistries, pour qui veut le dire sans
// refuser (le plan d'un fichier, R-D1-16).
func (d *Directory) RegistryIsLocal(ctx context.Context, host string) bool {
	return d.judgeRegistryHost(ctx, host) == registryLocal
}

// settle rattache de nouveau les conteneurs des machines dites, une fois
// l'écriture validée, puis leur redit les images à ne pas interroger : la
// règle lit l'annuaire, elle ne peut pas le faire pendant la transaction, et
// la politique d'un conteneur est celle de l'unité où il vient d'arriver ou
// dont il vient de partir. Un échec n'annule pas l'écriture, que l'opérateur
// a faite ; le rapport suivant de la machine rattrapera.
func (d *Directory) settle(ctx context.Context, machineIDs ...string) {
	for index, machineID := range machineIDs {
		if index > 0 && machineID == machineIDs[0] {
			continue
		}
		if d.rematcher != nil {
			if err := d.rematcher.Rematch(ctx, machineID); err != nil {
				d.logger.Warn("rematch containers", "machine", machineID, "error", err)
			}
		}
		if d.assigner != nil {
			d.assigner.Assign(ctx, machineID)
		}
	}
}

// MatchUnits applique la règle de rapprochement aux conteneurs d'une
// machine : c'est ce que le suivi des services appelle à chaque rapport.
func (d *Directory) MatchUnits(ctx context.Context, machineID string, containers []container.Container) (map[string]container.UnitMatch, error) {
	declared, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: machineID})
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	for _, service := range declared {
		for _, unit := range service.Units {
			owners[unit.ID] = service.ID
		}
	}
	matches := Match(declared, containers)
	for id, match := range matches {
		match.ServiceID = owners[match.UnitID]
		matches[id] = match
	}
	return matches, nil
}

func serviceOf(id string, definition ServiceDefinition, units []Unit) Service {
	return Service{
		ID:             id,
		MachineID:      definition.MachineID,
		Name:           definition.Name,
		Title:          definition.Title,
		Nature:         definition.Nature,
		Category:       definition.Category,
		Origin:         definition.Origin,
		ComposeProject: definition.ComposeProject,
		Provides:       slices.Clone(definition.Provides),
		Units:          units,
		Variables:      declaredRows(definition.Variables),
		EnvironmentID:  definition.EnvironmentID,
		FirstStart:     cloneUnitCommand(definition.FirstStart),
	}
}

// freshUnits donne un identifiant neuf à chaque unité, y compris à celle
// qui en porte un : à la création il n'y a encore rien à garder, chaque
// unité est nouvelle.
func freshUnits(serviceID string, definition ServiceDefinition) ([]Unit, error) {
	units := make([]Unit, 0, len(definition.Units))
	for _, unit := range definition.Units {
		if err := CheckUnitName(unit.Name, ""); err != nil {
			return nil, err
		}
		id, err := NewID(UnitPrefix)
		if err != nil {
			return nil, fmt.Errorf("generate unit id: %w", err)
		}
		units = append(units, unitOf(id, serviceID, unit, nil, true))
	}
	return units, checkDataDirs(units)
}

// keptUnits garde l'identifiant d'une unité qui en porte un ; les nouvelles
// restent sans identifiant, le magasin leur en tire un en écrivant. Un
// identifiant qui n'est pas celui d'une unité du service, ou donné deux
// fois, est refusé : l'appelant ne choisit pas les identifiants.
func keptUnits(serviceID string, definition ServiceDefinition, existing []Unit) ([]Unit, error) {
	units := make([]Unit, 0, len(definition.Units))
	seen := make(map[string]bool, len(definition.Units))
	for _, unit := range definition.Units {
		var kept Unit
		if unit.ID != "" {
			index := slices.IndexFunc(existing, func(candidate Unit) bool { return candidate.ID == unit.ID })
			if index < 0 || seen[unit.ID] {
				return nil, ErrUnitInvalid
			}
			seen[unit.ID] = true
			kept = existing[index]
		}
		if err := CheckUnitName(unit.Name, kept.Name); err != nil {
			return nil, err
		}
		units = append(units, unitOf(unit.ID, serviceID, unit, kept.DataMounts, unit.ID == ""))
	}
	return units, checkDataDirs(units)
}

// frozenDataMounts pose le Dir de chaque dossier d'une unité (R-VIE-7) : un
// dossier déjà là (même nom) garde le sien. ./data/<unité> ne va qu'au
// premier dossier d'une unité nouvelle ; tout autre prend <unité>.<nom>,
// même quand ./data/<unité> est libre : un dossier retiré y laisse ses
// données, un nouveau ne les remonte pas. Le Dir d'une définition n'est
// jamais lu : retirer ou changer un dossier ne déplace aucun autre.
func frozenDataMounts(unitName string, wanted, kept []DataMount, isNewUnit bool) []DataMount {
	mounts := make([]DataMount, 0, len(wanted))
	for index, mount := range wanted {
		found := slices.IndexFunc(kept, func(candidate DataMount) bool { return candidate.Name == mount.Name })
		switch {
		case found >= 0:
			mount.Dir = kept[found].Dir
		case isNewUnit && index == 0:
			mount.Dir = unitName
		default:
			mount.Dir = unitName + "." + mount.Name
		}
		mounts = append(mounts, mount)
	}
	return mounts
}

// FreshDataDirs rend les dossiers, sous data/, qu'une déclaration neuve crée :
// ceux que frozenDataMounts figerait, dans l'ordre des unités puis de leurs
// dossiers.
func (d ServiceDefinition) FreshDataDirs() []string {
	var dirs []string
	for _, unit := range d.Units {
		for _, mount := range frozenDataMounts(unit.Name, unit.DataMounts, nil, true) {
			dirs = append(dirs, "data/"+mount.Dir)
		}
	}
	return dirs
}

// checkDataDirs juge les dossiers figés d'un service (R-D1-4) : chacun un
// nom sous data/, qui ne tombe ni sur un autre dossier du service, ni sur
// le dossier qu'aurait une autre unité. Le juge est celui du rendu.
func checkDataDirs(units []Unit) error {
	names := make([]string, 0, len(units))
	for _, unit := range units {
		names = append(names, unit.Name)
	}
	var taken []string
	for _, unit := range units {
		for _, mount := range unit.DataMounts {
			if !agentwire.IsDataDirName(mount.Dir) {
				return ErrDataMountInvalid
			}
			if !agentwire.IsDataDirFree(mount.Dir, unit.Name, names, taken) {
				return ErrDataDirClash
			}
			taken = append(taken, mount.Dir)
		}
	}
	return nil
}

// unitOf rend l'unité d'une définition ; elle ne partage rien avec elle.
// kept sont les dossiers de l'unité gardée, aucun pour une nouvelle.
func unitOf(id, serviceID string, definition UnitDefinition, kept []DataMount, isNewUnit bool) Unit {
	return Unit{
		ID:              id,
		ServiceID:       serviceID,
		Name:            definition.Name,
		Kind:            definition.Kind,
		Image:           definition.Image,
		Version:         definition.Version,
		Digest:          definition.Digest,
		ContainerName:   definition.ContainerName,
		SystemdUnit:     definition.SystemdUnit,
		Ports:           slices.Clone(definition.Ports),
		DataMounts:      frozenDataMounts(definition.Name, definition.DataMounts, kept, isNewUnit),
		Command:         slices.Clone(definition.Command),
		Entrypoint:      slices.Clone(definition.Entrypoint),
		MemoryLimitMB:   definition.MemoryLimitMB,
		Env:             maps.Clone(definition.Env),
		EnvHelp:         maps.Clone(definition.EnvHelp),
		Expose:          slices.Clone(definition.Expose),
		DependsOn:       slices.Clone(definition.DependsOn),
		Health:          definition.Health.Clone(),
		JoinProxy:       definition.JoinProxy,
		Files:           filesOf(definition.Files),
		ConfDir:         definition.ConfDir,
		UpdatePolicy:    definition.UpdatePolicy,
		PreDeploy:       cloneCommands(definition.PreDeploy),
		MigratesOnStart: definition.MigratesOnStart,
	}
}

// filesOf rend les fichiers d'une définition complétée, chacun avec sa
// taille, les noms qu'il cite et sa place.
func filesOf(definitions []FileDefinition) []File {
	var files []File
	for position, file := range definitions {
		files = append(files, File{
			Name: file.Name, Path: file.Path, Content: file.Content, SHA256: file.SHA256,
			Size: len(file.Content), Refs: agentwire.FileRefs(file.Content), Position: position,
		})
	}
	return files
}

// DeleteServicePlan dit ce que DeleteService ferait : les sondes et les
// composants qui le retiennent, les unités qui partent, son rangement et les
// conteneurs qui se détachent. Pour un service retiré, c'est le plan de la
// purge (PurgeService) : rien ne la retient. Rien n'est écrit.
func (d *Directory) DeleteServicePlan(ctx context.Context, id string) (deletion.Plan, error) {
	found, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return deletion.Plan{}, err
	}
	if found.IsRemoved() {
		plan, err := d.store.DeclaredServicePurgePlan(ctx, id)
		if err == nil && found.SeatsTheProxy() {
			plan.Remove(deletion.KindProxySeat, 1)
		}
		return plan, err
	}
	return d.store.DeclaredServiceDeletionPlan(ctx, id)
}

// PurgeService efface la déclaration d'un service retiré, une fois son
// dossier effacé sur la machine (R-D1-8) : ses membres de page de statut
// partent, ses sondes restent sans lien. La ligne d'audit garde son nom et sa
// machine ; les lignes d'avant restent.
func (d *Directory) PurgeService(ctx context.Context, id string) error {
	found, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return err
	}
	lastRelease, err := d.store.PurgeDeclaredService(ctx, id)
	if err != nil {
		return err
	}
	d.logger.Info("declared service purged", "service_id", id, "name", found.Name, "folder", found.Folder)
	event := serviceEvent(audit.ServicePurge, found)
	event.Details["folder"] = found.Folder
	if lastRelease > 0 {
		event.Details["last_release"] = strconv.Itoa(lastRelease)
	}
	d.auditor.Record(ctx, event)
	d.settle(ctx, found.MachineID)
	d.changed()
	return nil
}

// DeleteService retire le service. Des sondes ou des composants de statut
// qui le visent encore le retiennent : le refus porte le plan, et rien n'est
// supprimé en silence.
func (d *Directory) DeleteService(ctx context.Context, id string) error {
	found, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return err
	}
	if err := d.store.DeleteDeclaredService(ctx, id); err != nil {
		var refused *deletion.RefusedError
		if errors.As(err, &refused) {
			d.logger.Info("declared service deletion refused", "service_id", id, "blockers", len(refused.Plan.Blockers))
		}
		return err
	}
	d.logger.Info("declared service deleted", "service_id", id, "name", found.Name)
	d.auditor.Record(ctx, serviceEvent(audit.ServiceDelete, found))
	d.settle(ctx, found.MachineID)
	d.changed()
	return nil
}

// SetUnitUpdatePolicy règle ce que l'opérateur veut des mises à jour d'une
// unité : tous ses conteneurs la suivent, ceux qui seront recréés aussi. Elle
// ne tire ni ne redémarre rien. La machine est prévenue des images qu'elle ne
// doit plus interroger.
func (d *Directory) SetUnitUpdatePolicy(ctx context.Context, unitID string, policy container.UpdatePolicy) (Service, error) {
	if !container.IsUpdatePolicy(policy) {
		return Service{}, ErrUpdatePolicyInvalid
	}
	unit, err := d.store.GetUnit(ctx, unitID)
	if err != nil {
		return Service{}, err
	}
	if unit.Kind == UnitBinary && policy != container.PolicyWatch {
		return Service{}, ErrUpdatePolicyInvalid
	}
	if err := d.store.SetUnitUpdatePolicy(ctx, unitID, policy); err != nil {
		return Service{}, err
	}
	owner, err := d.store.GetDeclaredService(ctx, unit.ServiceID)
	if err != nil {
		return Service{}, err
	}
	d.logger.Info("unit update policy set", "service_id", owner.ID, "unit_id", unitID, "policy", policy)
	d.auditor.Record(ctx, unitPolicyEvent(unit, owner, policy))
	if d.assigner != nil {
		d.assigner.Assign(ctx, owner.MachineID)
	}
	d.changed()
	return owner, nil
}

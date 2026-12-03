package directory

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// AdoptableRoots : les dossiers de la machine dont une source montée se copie
// dans le dossier du service (S-8, ARB-77 P15) : une liste de ce qui est
// permis, jamais de ce qui ne l'est pas. Les volumes nommés se copient aussi.
// Lucas règle cette liste ; une source ailleurs (/var/www, /root) laisse le
// service non géré, avec sa raison.
var AdoptableRoots = []string{"/opt", "/srv", "/home", "/mnt", "/data"}

// dockerSockets : les chemins où la socket de Docker se monte d'ordinaire ;
// la monter donne la machine au conteneur.
var dockerSockets = []string{"/var/run/docker.sock", "/run/docker.sock"}

// Une clé par cause (R-MODE-5, D1 §3 « clé par clé », ARB-77 P7) : ce qui ne
// se prend pas en main reste non géré. Le montage ou le chemin fautif se lit
// à côté, dans la proposition.
var (
	ErrAdoptPrivileged   = refusal.Conflict("directory.adopt_privileged", "a container runs privileged: it cannot be taken in hand")
	ErrAdoptCapAdd       = refusal.Conflict("directory.adopt_cap_add", "a container adds Linux capabilities: it cannot be taken in hand")
	ErrAdoptDevices      = refusal.Conflict("directory.adopt_devices", "a container is given host devices: it cannot be taken in hand")
	ErrAdoptDockerSocket = refusal.Conflict("directory.adopt_docker_socket", "a container mounts the Docker socket: it cannot be taken in hand")
	ErrAdoptHostNetwork  = refusal.Conflict("directory.adopt_host_network", "a container uses the host network: it cannot be taken in hand")
	ErrAdoptMountOutside = refusal.Conflict("directory.adopt_mount_outside", "a container mounts a host path outside what is copied")
	ErrAdoptMountShared  = refusal.Conflict("directory.adopt_mount_shared", "a container mounts a path another service mounts too")
	ErrAdoptMountFile    = refusal.Conflict("directory.adopt_mount_file", "a container mounts a single file: only a folder is copied")
	ErrAdoptDollar       = refusal.Conflict("directory.adopt_dollar", "a path read from the machine carries a $")
	ErrAdoptBuiltHere    = refusal.Conflict("directory.adopt_built_here", "an image was built on the machine: no registry serves it")
	ErrAdoptPathUnsafe   = refusal.Conflict("directory.adopt_path_unsafe", "a path read from the machine is not a plain clean path: it does not enter a command")
	ErrAdoptTooManyDirs  = refusal.Conflict("directory.adopt_too_many_mounts", "a container mounts more folders than a unit carries")
	ErrAdoptNotCompose   = refusal.Conflict("directory.adopt_not_compose", "only a service of compose origin is taken in hand")
	ErrAdoptNotObserved  = refusal.Conflict("directory.adopt_not_observed", "the service is already managed or free")
	ErrAdoptNoContainer  = refusal.Conflict("directory.adopt_no_container", "no container of the service is seen on the machine: nothing to read or copy")
	ErrUnadoptStarted    = refusal.Conflict("directory.unadopt_started", "the service has started in its folder: it is managed for good")
	ErrUnadoptStarting   = refusal.Conflict("directory.unadopt_starting", "the service is starting in its folder: wait for the end of the order")
	ErrUnadoptNotAdopted = refusal.Conflict("directory.unadopt_not_adopted", "the service was not taken in hand from a running Compose project")
)

// Adoption est ce que la page « Prendre en main » lit d'un service observé
// (D1 §3) : la déclaration proposée, ses dossiers de données, les refus clé
// par clé, et, une fois le service rangé, les commandes des trois temps. Les
// noms du .env n'y sont pas : ils se lisent à la demande (deploy).
type Adoption struct {
	Service    Service
	Definition ServiceDefinition
	Mounts     []AdoptedMount
	Refusals   []AdoptRefusal
	// ComposeDir : le dossier Compose d'avant ; ContainerID : le conteneur
	// dont l'agent lit le .env (docker.env_names). Vides sans conteneur.
	ComposeDir  string
	ContainerID string
	Commands    AdoptCommands
}

// AdoptedMount est un dossier de données proposé : l'unité, son nom, son
// chemin dans le conteneur, sa place sous data/ (R-D1-4), et ce d'où il se
// copie (la source relevée ; Volume pour un volume nommé).
type AdoptedMount struct {
	Unit   string
	Name   string
	Path   string
	Dir    string
	Source string
	Volume bool
}

// AdoptRefusal : une clé, et ce qui la cause (un montage, un chemin, un
// conteneur), en donnée. Err est la sentinelle dont « Confirmer » refuse.
type AdoptRefusal struct {
	Key     string
	Subject string
	Err     error `json:"-"`
}

// AdoptCommands sont les commandes à copier, en root, des trois temps : arrêter
// l'ancien, copier chaque dossier, poser le .env. Vides tant que le service
// n'a pas de dossier. Chaque chemin y est passé par shape.CleanDataPath.
type AdoptCommands struct {
	Stop   string
	Copies []string
	Env    string
}

// Keys rend les clés des refus, une fois chacune, dans l'ordre.
func (a Adoption) Keys() []string {
	var keys []string
	for _, refused := range a.Refusals {
		if !slices.Contains(keys, refused.Key) {
			keys = append(keys, refused.Key)
		}
	}
	return keys
}

// Adoption rend la proposition de prise en main d'un service ; root est la
// racine de l'agent de sa machine (les commandes en dépendent).
func (d *Directory) Adoption(ctx context.Context, id, root string) (Adoption, error) {
	service, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Adoption{}, err
	}
	onMachine, err := d.store.ListDeclaredServices(ctx, Filter{MachineID: service.MachineID})
	if err != nil {
		return Adoption{}, fmt.Errorf("list machine services: %w", err)
	}
	var containers []container.Container
	if d.containers != nil {
		if containers, err = d.containers.List(ctx, service.MachineID); err != nil {
			return Adoption{}, fmt.Errorf("list containers: %w", err)
		}
	}
	return ProposeAdoption(service, containers, onMachine, root), nil
}

// AdoptService fait « Confirmer » (R-D1-9, R-D1-1, ARB-18) : la proposition
// relue, le service rangé (to) et pris en main d'un seul geste, ses dossiers
// de données posés depuis le relevé. Le premier refus de la proposition
// refuse le geste, rien n'est écrit. Le dossier se prépare ensuite par
// l'ordre (deploy.Prepare).
func (d *Directory) AdoptService(ctx context.Context, id string, to Destination, root string) (Service, error) {
	adoption, err := d.Adoption(ctx, id, root)
	if err != nil {
		return Service{}, err
	}
	if adoption.Service.Mode != ModeObserved {
		return Service{}, ErrAdoptNotObserved
	}
	if len(adoption.Refusals) > 0 {
		return Service{}, adoption.Refusals[0].Err
	}
	adopt, err := d.adoptionWrite(ctx, adoption, to)
	if err != nil {
		return Service{}, err
	}
	if err := d.store.AdoptDeclaredService(ctx, adopt); err != nil {
		return Service{}, err
	}
	adopted, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	d.logger.Info("declared service adopted", "service_id", id, "folder", adopted.Folder)
	if adopt.Move.NewProject != nil {
		d.auditor.Record(ctx, projectEvent(audit.ProjectCreate, *adopt.Move.NewProject))
	}
	if adopt.Move.EnvironmentID != adoption.Service.EnvironmentID {
		d.auditor.Record(ctx, moveEvent(adoption.Service, adopt.Move.EnvironmentID))
	}
	d.auditor.Record(ctx, manageEvent(adopted, ManagedByAdoption))
	d.settle(ctx, adopted.MachineID)
	d.changed()
	return adopted, nil
}

// adoptionWrite prépare ce que le store écrit : le rangement, le dossier du
// service dans sa destination, les dossiers de données de chaque unité.
func (d *Directory) adoptionWrite(ctx context.Context, adoption Adoption, to Destination) (Adopt, error) {
	service := adoption.Service
	move := Move{ServiceID: service.ID, EnvironmentID: to.EnvironmentID, UpdatedAt: d.now()}
	projectName, environmentName := "", MainEnvironmentName
	switch {
	case to.ProjectName != "" && to.EnvironmentID != "":
		return Adopt{}, ErrMoveInvalid
	case to.ProjectName != "":
		project, err := d.newProject(ProjectDefinition{Name: to.ProjectName})
		if err != nil {
			return Adopt{}, err
		}
		main, _ := project.Main()
		move.NewProject, move.EnvironmentID, projectName = &project, main.ID, project.Name
	case to.EnvironmentID != "":
		var err error
		if projectName, environmentName, err = d.environmentNames(ctx, to.EnvironmentID); err != nil {
			return Adopt{}, err
		}
	default:
		return Adopt{}, ErrManagedUnplaced
	}
	folder := agentwire.ServiceFolder(projectName, service.Name, environmentName)
	if !agentwire.IsServiceFolder(folder) {
		return Adopt{}, ErrNameInvalid
	}
	mounts := map[string][]DataMount{}
	for _, unit := range adoption.Definition.Units {
		if len(unit.DataMounts) > 0 {
			mounts[unit.ID] = unit.DataMounts
		}
	}
	return Adopt{
		Move: move, DataMounts: mounts,
		Manage: Manage{
			ServiceID: service.ID, Folder: folder, ComposeProject: agentwire.ComposeProjectOf(folder),
			FormerComposeDir: adoption.ComposeDir, At: d.now(),
		},
	}, nil
}

// environmentNames rend le nom du projet et celui de l'environnement d'un
// environnement qui existe ; ErrEnvironmentInvalid sinon.
func (d *Directory) environmentNames(ctx context.Context, environmentID string) (string, string, error) {
	projects, err := d.store.ListProjects(ctx)
	if err != nil {
		return "", "", fmt.Errorf("list projects: %w", err)
	}
	for _, project := range projects {
		for _, environment := range project.Environments {
			if environment.ID == environmentID {
				return project.Name, environment.Name, nil
			}
		}
	}
	return "", "", ErrEnvironmentInvalid
}

// UnadoptService fait « Rendre la main » (R-D1-1) : tant que le service n'a
// pas démarré dans son dossier, il redevient observé, son projet Compose
// d'avant rendu ; rien ne bouge sur la machine, le dossier préparé reste.
func (d *Directory) UnadoptService(ctx context.Context, id string) (Service, error) {
	before, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	if err := d.store.UnadoptDeclaredService(ctx, id, d.now()); err != nil {
		return Service{}, err
	}
	after, err := d.store.GetDeclaredService(ctx, id)
	if err != nil {
		return Service{}, err
	}
	d.logger.Info("declared service unadopted", "service_id", id, "folder", before.Folder)
	d.auditor.Record(ctx, unadoptEvent(before, after))
	d.settle(ctx, after.MachineID)
	d.changed()
	return after, nil
}

// Adopt est ce que le store écrit de « Confirmer », dans une transaction :
// le rangement, les dossiers de données par identifiant d'unité, la prise en
// main.
type Adopt struct {
	Move       Move
	DataMounts map[string][]DataMount
	Manage     Manage
}

// ProposeAdoption lit, sans rien écrire, ce que la prise en main d'un service
// ferait : ses conteneurs (ceux rattachés à lui parmi ceux de sa machine),
// leurs montages, ce qui la ferme. onMachine sont les services déclarés de sa
// machine (projet Compose partagé) ; root la racine de l'agent.
func ProposeAdoption(service Service, containers []container.Container, onMachine []Service, root string) Adoption {
	adoption := Adoption{Service: service, Definition: service.Definition()}
	var own, others []container.Container
	for _, item := range containers {
		switch {
		case item.IsArchived():
		case item.DeclaredServiceID == service.ID:
			own = append(own, item)
		default:
			others = append(others, item)
		}
	}
	refuse := func(err error, subject string) {
		key, _ := refusal.KeyOf(err)
		adoption.Refusals = append(adoption.Refusals, AdoptRefusal{Key: key, Subject: subject, Err: err})
	}
	switch {
	case service.Origin != OriginCompose:
		refuse(ErrAdoptNotCompose, service.Name)
	case service.Mode != ModeObserved && !IsAdopted(service):
		refuse(ErrAdoptNotObserved, service.Name)
	case len(own) == 0:
		refuse(ErrAdoptNoContainer, service.Name)
	}
	if shared := ServicesSharingProject(service, onMachine); len(shared) > 0 {
		refuse(ErrProjectShared, strings.Join(shared, ", "))
	}
	if len(own) == 0 {
		return adoption
	}
	adoption.ContainerID, adoption.ComposeDir = own[0].ContainerID, own[0].ComposeDir
	for _, item := range own {
		judgeAdoptedContainer(item, refuse)
	}
	judgePath(adoption.ComposeDir, refuse)
	adoption.Mounts = proposeMounts(&adoption.Definition, own, others, refuse)
	adoption.Commands = adoptCommands(adoption, root)
	return adoption
}

// IsAdopted : pris en main depuis un service observé, pas encore démarré ;
// la fiche y garde le chemin vers « Prendre en main » (Rendre la main, les
// trois temps).
func IsAdopted(service Service) bool {
	return service.Mode == ModeManaged && service.Life == LifeDeclared && service.FormerComposeProject != ""
}

// judgeAdoptedContainer refuse ce qu'un conteneur ouvre sur la machine.
func judgeAdoptedContainer(item container.Container, refuse func(error, string)) {
	if item.Privileged {
		refuse(ErrAdoptPrivileged, item.Name)
	}
	if len(item.CapAdd) > 0 {
		refuse(ErrAdoptCapAdd, strings.Join(item.CapAdd, ", "))
	}
	if len(item.Devices) > 0 {
		refuse(ErrAdoptDevices, strings.Join(item.Devices, ", "))
	}
	if item.NetworkMode == "host" {
		refuse(ErrAdoptHostNetwork, item.Name)
	}
	if item.ImageBuiltHere {
		refuse(ErrAdoptBuiltHere, item.Image)
	}
}

// judgePath refuse un chemin relevé qui entrerait dans une commande sans être
// un chemin simple et propre (S-8, S-9, ARB-77 P8). Un « $ » a sa clé à lui :
// Compose l'aurait interpolé.
func judgePath(candidate string, refuse func(error, string)) bool {
	switch {
	case strings.Contains(candidate, "$"):
		refuse(ErrAdoptDollar, candidate)
	case !shape.CleanDataPath(candidate):
		refuse(ErrAdoptPathUnsafe, candidate)
	default:
		return true
	}
	return false
}

// proposeMounts juge chaque montage des conteneurs du service et propose un
// dossier de données pour chacun : un volume nommé, ou une source sous une
// racine admise. Les dossiers se posent sur la déclaration proposée (le
// premier d'une unité à data/<unité>, les autres à côté, R-D1-4).
func proposeMounts(definition *ServiceDefinition, own, others []container.Container, refuse func(error, string)) []AdoptedMount {
	var proposed []AdoptedMount
	for _, item := range own {
		index := slices.IndexFunc(definition.Units, func(unit UnitDefinition) bool { return unit.ID == item.UnitID })
		if index < 0 {
			continue
		}
		unit := &definition.Units[index]
		var wanted []DataMount
		var sources []container.Mount
		for _, mount := range item.Mounts {
			if !isCopiable(mount, others, refuse) {
				continue
			}
			name := mountName(mount, wanted)
			wanted = append(wanted, DataMount{Name: name, Path: mount.Destination})
			sources = append(sources, mount)
		}
		if len(wanted) > agentwire.MaxDataMounts {
			refuse(ErrAdoptTooManyDirs, item.Name)
			continue
		}
		// Le service n'a encore aucun dossier sur la machine : rien n'est
		// laissé sous data/<unité>, le premier y va (R-VIE-7 ne joue pas).
		unit.DataMounts = frozenDataMounts(unit.Name, wanted, unit.DataMounts, true)
		for position, mount := range unit.DataMounts {
			proposed = append(proposed, AdoptedMount{
				Unit: unit.Name, Name: mount.Name, Path: mount.Path, Dir: mount.Dir,
				Source: sources[position].Source, Volume: sources[position].Type == container.MountVolume,
			})
		}
	}
	return proposed
}

// isCopiable juge un montage dans l'ordre de ses causes : la socket de
// Docker, un $, une source hors de ce qui se copie, un chemin qui n'entre pas
// dans une commande, un fichier monté seul, un montage partagé avec un autre
// conteneur.
func isCopiable(mount container.Mount, others []container.Container, refuse func(error, string)) bool {
	subject := mount.Source + " -> " + mount.Destination
	switch {
	case slices.Contains(dockerSockets, mount.Source):
		refuse(ErrAdoptDockerSocket, subject)
	case strings.Contains(mount.Source, "$") || strings.Contains(mount.Destination, "$"):
		refuse(ErrAdoptDollar, subject)
	case mount.Type == container.MountBind && !isUnderAdoptableRoot(mount.Source):
		refuse(ErrAdoptMountOutside, subject)
	case !shape.CleanDataPath(mount.Source) || !agentwire.IsComposeDataPath(mount.Destination):
		refuse(ErrAdoptPathUnsafe, subject)
	case mount.Nature == container.MountFile:
		refuse(ErrAdoptMountFile, subject)
	case isMountedByOthers(mount.Source, others):
		refuse(ErrAdoptMountShared, subject)
	default:
		return true
	}
	return false
}

func isUnderAdoptableRoot(source string) bool {
	for _, root := range AdoptableRoots {
		if strings.HasPrefix(source, root+"/") {
			return true
		}
	}
	return false
}

// isMountedByOthers : un conteneur qui n'est pas du service monte la même
// source, un dossier au-dessus ou un dossier dessous.
func isMountedByOthers(source string, others []container.Container) bool {
	for _, item := range others {
		for _, mount := range item.Mounts {
			if mount.Source == source || strings.HasPrefix(mount.Source, source+"/") || strings.HasPrefix(source, mount.Source+"/") {
				return true
			}
		}
	}
	return false
}

// mountName nomme un dossier proposé : le volume par son nom, un dossier de
// l'hôte par son dernier segment, sous la forme d'un nom de dossier
// (shape.Shorten) ; un nom déjà pris dans l'unité prend un suffixe.
func mountName(mount container.Mount, taken []DataMount) string {
	base := mount.Name
	if mount.Type == container.MountBind {
		base = path.Base(mount.Source)
	}
	name := shape.Shorten(base, maxMountNameLength)
	if name == "" {
		name = DataPathMount
	}
	isTaken := func(candidate string) bool {
		return slices.ContainsFunc(taken, func(mount DataMount) bool { return mount.Name == candidate })
	}
	for suffix := 2; isTaken(name); suffix++ {
		name = shape.Suffixed(shape.Shorten(base, maxMountNameLength), strconv.Itoa(suffix), maxMountNameLength)
	}
	return name
}

// maxMountNameLength : la longueur d'un nom de dossier (shape.FolderName).
const maxMountNameLength = 63

// adoptCommands écrit les commandes des trois temps, une fois le service
// rangé et pris en main : son dossier est connu. Un chemin qui n'a pas passé
// shape.CleanDataPath n'y entre jamais : la proposition est alors refusée et
// les commandes restent vides. L'arrêt vise le projet Compose relevé, pas le
// dossier : un projet lancé avec -p ou -f s'y arrête aussi ; un projet qui
// manque ou n'a pas la forme d'un nom de projet laisse l'arrêt vide.
func adoptCommands(adoption Adoption, root string) AdoptCommands {
	service := adoption.Service
	if !service.HasFolder() || len(adoption.Refusals) > 0 || !shape.CleanDataPath(root) || !shape.CleanDataPath(adoption.ComposeDir) {
		return AdoptCommands{}
	}
	target := path.Join(root, service.Folder)
	commands := AdoptCommands{
		Env: "sudo install -m 600 -o " + brand.AgentAccount + " " + path.Join(adoption.ComposeDir, ".env") + " " + path.Join(target, ".env"),
	}
	if agentwire.IsComposeProject(service.FormerComposeProject) {
		commands.Stop = "docker compose -p " + service.FormerComposeProject + " down"
	}
	for _, mount := range adoption.Mounts {
		if !shape.CleanDataPath(mount.Source) || !agentwire.IsDataDirName(mount.Dir) {
			return AdoptCommands{}
		}
		commands.Copies = append(commands.Copies, "sudo cp -a "+mount.Source+"/. "+path.Join(target, agentwire.DataDirPath(mount.Dir))+"/")
	}
	return commands
}

// ErrProjectShared : un autre service déclaré de la machine a le même projet
// Compose ; le fichier écrit pour l'un retirerait les unités de l'autre. La
// clé reste celle du déploiement, qui le refuse aussi (ARB-77, P9).
var ErrProjectShared = refusal.Invalid("deploy.project_shared", "another declared service uses this compose project: its folder cannot be written for this service alone")

// ServicesSharingProject rend les noms des autres services Compose déclarés
// de la machine (onMachine) qui ont le même projet Compose que service
// (R-OBJ-7) : le plan du déploiement le montre, son envoi et la prise en main
// le refusent.
func ServicesSharingProject(service Service, onMachine []Service) []string {
	var names []string
	for _, other := range onMachine {
		if other.ID != service.ID && other.Origin == OriginCompose && other.ComposeProject == service.ComposeProject {
			names = append(names, other.Name)
		}
	}
	return names
}

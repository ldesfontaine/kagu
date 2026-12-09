package directory

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Proposal est ce que « Accepter » écrit, et que « Modifier avant d'accepter »
// pré-remplit dans l'assistant : une déclaration nouvelle. Rien n'est écrit
// tant que l'opérateur n'a pas accepté.
type Proposal struct {
	Definition ServiceDefinition
}

// Propose lit un conteneur non déclaré et en tire une définition que
// l'opérateur n'a plus qu'à relire : un service Compose est un service
// (le proxy, le SSO et l'IPS d'un même projet sont trois propositions), un
// conteneur seul est un service. Des répliques d'un service Compose ne font
// qu'une unité. Le projet Compose reste le groupe d'exécution, jamais un
// service de plus.
//
// Un conteneur qui porte des labels n'a pas de proposition : il n'est non
// déclaré que parce que ses labels ne visent aucune unité de sa machine, et
// l'unité qu'on lui créerait ne le rattacherait pas (ErrContainerLabelled).
func Propose(item container.Container, declared []Service) (Proposal, error) {
	if item.UnitID != "" {
		return Proposal{}, ErrContainerDeclared
	}
	if !item.Labels.IsEmpty() {
		return Proposal{}, ErrContainerLabelled
	}
	if item.Group == "" || item.ComposeService == "" {
		return proposeContainer(item, declared), nil
	}
	return proposeComposeService(item, declared), nil
}

// ProposeAll propose une définition par service Compose ou par conteneur seul
// non déclaré que l'opérateur n'ignore pas, sans rien écrire : export
// -propose l'écrit dans le fichier ; une découverte, si elle vient un jour,
// partira d'ici.
//
// Le représentant d'un groupe est son premier conteneur sans label ; un
// groupe où tous en portent est sauté. Chaque nouvelle définition entre dans
// une copie des services déclarés, pour que deux groupes ne reçoivent jamais
// le même nom sur une machine. Le résultat suit l'ordre des groupes de
// l'écart : le même état donne les mêmes propositions.
func ProposeAll(declared []Service, containers []container.Container, ignored []IgnoredKey) []Proposal {
	living := make([]container.Container, 0, len(containers))
	for _, item := range containers {
		if !item.IsArchived() {
			living = append(living, item)
		}
	}
	known := slices.Clone(declared)
	var proposals []Proposal
	for _, group := range undeclaredOf(declared, living, ignored) {
		if group.Ignored || !group.Adoptable {
			continue
		}
		representative := group.Containers[slices.IndexFunc(group.Containers, func(item container.Container) bool { return item.Labels.IsEmpty() })]
		proposal, err := Propose(representative, known)
		if err != nil {
			// Les refus ne peuvent pas arriver ici : le représentant n'a ni
			// unité ni label.
			continue
		}
		known = append(known, Service{
			MachineID: proposal.Definition.MachineID, Name: proposal.Definition.Name,
			Origin: proposal.Definition.Origin, ComposeProject: proposal.Definition.ComposeProject,
		})
		proposals = append(proposals, proposal)
	}
	return proposals
}

// Definition redonne un service déclaré sous la forme que l'édition remplace
// entière : le fichier de l'annuaire s'en sert pour comparer ce qu'il demande
// à ce qui est déclaré.
func (service Service) Definition() ServiceDefinition {
	units := make([]UnitDefinition, 0, len(service.Units))
	for _, unit := range service.Units {
		units = append(units, UnitDefinition{
			ID: unit.ID, Name: unit.Name, Kind: unit.Kind, Image: unit.Image, Version: unit.Version, Digest: unit.Digest,
			ContainerName: unit.ContainerName, SystemdUnit: unit.SystemdUnit, Ports: slices.Clone(unit.Ports),
			DataMounts: slices.Clone(unit.DataMounts), Command: slices.Clone(unit.Command),
			Entrypoint: slices.Clone(unit.Entrypoint), MemoryLimitMB: unit.MemoryLimitMB,
			Env: maps.Clone(unit.Env), EnvHelp: maps.Clone(unit.EnvHelp), Expose: slices.Clone(unit.Expose),
			DependsOn: slices.Clone(unit.DependsOn), Health: unit.Health.Clone(), JoinProxy: unit.JoinProxy,
			Files: FileDefinitionsOf(unit.Files), ConfDir: unit.ConfDir, UpdatePolicy: unit.UpdatePolicy,
			PreDeploy: cloneCommands(unit.PreDeploy), MigratesOnStart: unit.MigratesOnStart,
		})
	}
	return ServiceDefinition{
		MachineID:      service.MachineID,
		Name:           service.Name,
		Title:          service.Title,
		Nature:         service.Nature,
		Category:       service.Category,
		Origin:         service.Origin,
		ComposeProject: service.ComposeProject,
		Provides:       slices.Clone(service.Provides),
		Units:          units,
		EnvironmentID:  service.EnvironmentID,
		Variables:      DeclaredVariables(service.Variables),
		FirstStart:     cloneUnitCommand(service.FirstStart),
	}
}

func proposeComposeService(item container.Container, declared []Service) Proposal {
	unit := unitProposal(item)
	unit.Name = item.ComposeService
	return Proposal{Definition: ServiceDefinition{
		MachineID:      item.MachineID,
		Name:           composeServiceName(item, declared),
		Nature:         NatureApplication,
		Origin:         OriginCompose,
		ComposeProject: item.Group,
		Units:          []UnitDefinition{unit},
	}}
}

// composeServiceName nomme le service comme son service Compose ; si la
// machine a déjà un service de ce nom (un « db » d'un autre projet), le nom
// du projet le précède.
func composeServiceName(item container.Container, declared []Service) string {
	plain := slug(item.ComposeService)
	if !isNameTaken(plain, item.MachineID, declared) {
		return plain
	}
	return freeName(slug(item.Group+"-"+item.ComposeService), item.MachineID, declared)
}

func isNameTaken(name, machineID string, declared []Service) bool {
	return slices.ContainsFunc(declared, func(existing Service) bool {
		return existing.MachineID == machineID && existing.Name == name
	})
}

func proposeContainer(item container.Container, declared []Service) Proposal {
	unit := unitProposal(item)
	unit.Name = unitNameOf(item.Name)
	unit.ContainerName = item.Name
	return Proposal{Definition: ServiceDefinition{
		MachineID: item.MachineID,
		Name:      freeName(slug(item.Name), item.MachineID, declared),
		Nature:    NatureApplication,
		Origin:    OriginContainer,
		Units:     []UnitDefinition{unit},
	}}
}

// unitProposal tire d'un conteneur ce que la déclaration d'une unité saurait
// dire de lui : l'image sans tag ni empreinte, la version, les ports. Ni
// « latest » ni une empreinte lue après coup : la déclaration ne dit que ce
// que l'image écrit.
func unitProposal(item container.Container) UnitDefinition {
	unit := UnitDefinition{Kind: UnitContainer, Image: item.Image, Ports: portsOf(item.Ports)}
	reference, err := registry.Parse(item.Image)
	if err != nil {
		// L'opérateur corrigera l'image dans le formulaire.
		return unit
	}
	unit.Image = reference.Familiar()
	unit.Digest = reference.Digest
	if reference.Tag != "" && !strings.EqualFold(reference.Tag, registry.DefaultTag) {
		unit.Version = reference.Tag
	}
	return unit
}

// portsOf écrit les ports publiés comme une unité les déclare. Docker publie
// chaque port en IPv4 et en IPv6 : une seule ligne pour les deux.
func portsOf(published []container.Port) []string {
	ports := []string{}
	for _, port := range published {
		if port.ContainerPort < 1 {
			continue
		}
		text := fmt.Sprintf("%d", port.ContainerPort)
		if port.HostPort > 0 {
			text = fmt.Sprintf("%d:%d", port.HostPort, port.ContainerPort)
		}
		// Publié sur la boucle locale seule, il le reste : proposé nu, le
		// premier déploiement l'ouvrirait sur toutes les interfaces.
		if port.HostPort > 0 && port.IP+":" == shape.LoopbackPort {
			text = shape.LoopbackPort + text
		}
		if port.Protocol == "udp" {
			text += "/udp"
		}
		if !slices.Contains(ports, text) && len(ports) < MaxPorts {
			ports = append(ports, text)
		}
	}
	return ports
}

var outsideUnitName = regexp.MustCompile(`[^a-z0-9_-]`)

// slug rend la forme courte d'un nom de service proposé (R-C1-13) ; ce qui
// ne laisse rien devient « service ».
func slug(text string) string {
	name := shape.Shorten(text, shape.MaxServiceName)
	if name == "" {
		return "service"
	}
	return name
}

// unitNameOf tire du nom du conteneur celui d'une unité nouvelle : en
// minuscules, sans point (D1 §5), ce qu'un nom d'unité refuse remplacé ; le
// vide devient « unit ».
func unitNameOf(containerName string) string {
	name := outsideUnitName.ReplaceAllString(strings.ToLower(containerName), "-")
	name = strings.TrimLeft(name, "-_")
	if len(name) > 63 {
		name = name[:63]
	}
	if name == "" {
		return "unit"
	}
	return name
}

// freeName cherche un nom que les services déclarés de la machine
// n'utilisent pas encore, pour que la proposition ne soit pas refusée à
// l'enregistrement : un service proposé n'est rangé nulle part, son nom ne
// heurte aucun service de sa machine (R-C1-3). Le suffixe reste dans la
// longueur d'un nom court.
func freeName(base, machineID string, declared []Service) string {
	taken := map[string]bool{}
	for _, existing := range declared {
		if existing.MachineID == machineID {
			taken[existing.Name] = true
		}
	}
	name := base
	for suffix := 2; taken[name]; suffix++ {
		name = shape.Suffixed(base, strconv.Itoa(suffix), shape.MaxServiceName)
	}
	return name
}

// FileDefinitionsOf redonne les fichiers lus d'une unité sous leur forme
// déclarée, contenu compris : l'édition et le fichier de l'annuaire les
// relisent ainsi.
func FileDefinitionsOf(files []File) []FileDefinition {
	var definitions []FileDefinition
	for _, file := range files {
		definitions = append(definitions, FileDefinition{Name: file.Name, Path: file.Path, Content: file.Content, SHA256: file.SHA256})
	}
	return definitions
}

// KeepingFilesOf rend la déclaration où chaque unité gardée (même
// identifiant) qui ne dit rien de ses fichiers (Files nil, la clé absente du
// corps) reprend les fichiers et le conf_dir qu'elle a dans before. Une
// liste présente, vide comprise, remplace : un conf_dir seul remplace le
// dossier et garde les fichiers. Un conf_dir vide avec Files nil n'est pas
// dit : pour le retirer, la liste des fichiers s'envoie.
func (d ServiceDefinition) KeepingFilesOf(before Service) ServiceDefinition {
	units := slices.Clone(d.Units)
	for index, unit := range units {
		for _, kept := range before.Units {
			if unit.ID == "" || unit.ID != kept.ID {
				continue
			}
			if unit.Files == nil {
				units[index].Files = FileDefinitionsOf(kept.Files)
				if unit.ConfDir == "" {
					units[index].ConfDir = kept.ConfDir
				}
			}
		}
	}
	d.Units = units
	return d
}

// KeepingApplyFieldsOf rend la déclaration où chaque unité gardée garde ses
// fichiers (KeepingFilesOf), ses commandes d'avant et migrates_on_start, et
// le service sa commande de premier démarrage. L'écran et l'API ne portent
// pas les trois derniers, posés par apply seul : une déclaration reçue par
// eux ne les efface pas.
func (d ServiceDefinition) KeepingApplyFieldsOf(before Service) ServiceDefinition {
	d = d.KeepingFilesOf(before)
	units := slices.Clone(d.Units)
	for index, unit := range units {
		for _, kept := range before.Units {
			if unit.ID != "" && unit.ID == kept.ID {
				units[index].PreDeploy, units[index].MigratesOnStart = cloneCommands(kept.PreDeploy), kept.MigratesOnStart
			}
		}
	}
	d.Units = units
	d.FirstStart = cloneUnitCommand(before.FirstStart)
	return d
}

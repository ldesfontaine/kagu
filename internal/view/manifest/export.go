package manifest

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
)

// ExportOptions règle ce que l'export ajoute à l'annuaire tel qu'il est.
type ExportOptions struct {
	// Propose ajoute à la fin du fichier ce que les conteneurs non déclarés
	// laissent deviner, pour que l'opérateur le relise avant d'appliquer.
	// Sans lui, l'export est l'annuaire et rien d'autre.
	Propose bool
	// WithoutThirdPartyText n'écrit ni le contenu des fichiers déclarés
	// (seulement leur nom et leur chemin) ni env, env_help, command,
	// entrypoint, pre_deploy, first_start : des textes qu'un modèle importé ou
	// un jeton qui déclare ont pu écrire, et qui ne sortent pas à un jeton
	// sans leur forme marquée (R-GESTE-7, R-D6-13).
	WithoutThirdPartyText bool
}

// Export écrit tout l'annuaire dans le format que la lecture comprend :
// projets, services déclarés et leurs unités, sondes, tâches, clés
// ignorées. Les identifiants y sont toujours, jamais un secret : le mot de passe
// d'une cible de sonde est masqué pour tout export (R-D5-19). Avec
// Propose, il y ajoute des propositions (voir addProposals).
func (m *Manifest) Export(ctx context.Context, annotations Annotations, options ExportOptions) ([]byte, error) {
	file, err := m.Read(ctx)
	if err != nil {
		return nil, err
	}
	redactProbeTargets(file.Probes)
	if options.Propose {
		if file, err = m.addProposals(ctx, file); err != nil {
			return nil, err
		}
	}
	data, err := encode(file, annotations, options)
	if err != nil {
		return nil, err
	}
	// Le fichier doit pouvoir être relu : au-delà de la borne de la lecture,
	// l'export échoue plutôt que d'écrire un fichier que Parse refusera.
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("%w: %d bytes, limit %d", ErrExportTooLarge, len(data), MaxFileBytes)
	}
	m.logger.Debug("directory exported", "bytes", len(data), "services", len(file.Services), "probes", len(file.Probes), "heartbeats", len(file.Heartbeats))
	return data, nil
}

// addProposals ajoute au fichier ce que l'annuaire propose d'adopter. Chaque
// proposition devient une entrée sans identifiant, à la fin de la liste, triée par machine puis par nom : le
// fichier appliqué la crée par (machine, nom), comme tout service nouveau.
// Les commentaires disent que cela vient des conteneurs, pas de l'opérateur.
func (m *Manifest) addProposals(ctx context.Context, file File) (File, error) {
	proposals, err := m.deps.Directory.Proposals(ctx)
	if err != nil {
		return File{}, fmt.Errorf("read proposals: %w", err)
	}
	names, err := m.deps.Reader.MachineNames(ctx)
	if err != nil {
		return File{}, fmt.Errorf("read machine names: %w", err)
	}
	var added []Service
	for _, proposal := range proposals {
		// Une machine retirée entre les deux lectures n'a plus de nom à écrire.
		if machine, found := names[proposal.Definition.MachineID]; found {
			added = append(added, proposedService(proposal.Definition, machine))
		}
	}
	slices.SortFunc(added, func(a, b Service) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Name, b.Name))
	})
	file.Services = append(file.Services, added...)
	return file, nil
}

func proposedService(definition directory.ServiceDefinition, machine string) Service {
	service := Service{
		Machine:        machine,
		Name:           definition.Name,
		Title:          definition.Title,
		Nature:         definition.Nature,
		Origin:         definition.Origin,
		ComposeProject: definition.ComposeProject,
		FirstStart:     definition.FirstStart,
		Proposed:       true,
	}
	for _, unit := range definition.Units {
		service.Units = append(service.Units, proposedUnit(unit))
	}
	return service
}

// proposedUnit écrit « updates: watch » comme pour toute unité conteneur :
// la proposition ne laisse pas le défaut à deviner.
func proposedUnit(definition directory.UnitDefinition) Unit {
	unit := Unit{
		Name:            definition.Name,
		Image:           definition.Image,
		Version:         definition.Version,
		Digest:          definition.Digest,
		ContainerName:   definition.ContainerName,
		SystemdUnit:     definition.SystemdUnit,
		Ports:           definition.Ports,
		DataMounts:      slices.Clone(definition.DataMounts),
		Command:         definition.Command,
		Entrypoint:      definition.Entrypoint,
		MemoryLimitMB:   definition.MemoryLimitMB,
		Updates:         definition.UpdatePolicy,
		Env:             definition.Env,
		EnvHelp:         definition.EnvHelp,
		Expose:          definition.Expose,
		DependsOn:       definition.DependsOn,
		Health:          definition.Health.Clone(),
		Files:           definition.Files,
		ConfDir:         definition.ConfDir,
		PreDeploy:       definition.PreDeploy,
		MigratesOnStart: definition.MigratesOnStart,
	}
	if unit.Updates == "" {
		unit.Updates = container.PolicyWatch
	}
	return unit
}

// Read lit l'annuaire courant dans le vocabulaire du fichier, trié : deux
// lectures de la même base rendent la même chose, dans le même ordre.
func (m *Manifest) Read(ctx context.Context) (File, error) {
	names, err := m.deps.Reader.MachineNames(ctx)
	if err != nil {
		return File{}, fmt.Errorf("read machine names: %w", err)
	}
	projects, err := m.deps.Reader.ListProjects(ctx)
	if err != nil {
		return File{}, fmt.Errorf("read projects: %w", err)
	}
	services, err := m.deps.Reader.ListDeclaredServices(ctx, directory.Filter{})
	if err != nil {
		return File{}, fmt.Errorf("read services: %w", err)
	}
	probes, err := m.deps.Reader.ListProbes(ctx, "")
	if err != nil {
		return File{}, fmt.Errorf("read probes: %w", err)
	}
	heartbeats, err := m.deps.Reader.ListHeartbeats(ctx)
	if err != nil {
		return File{}, fmt.Errorf("read heartbeats: %w", err)
	}
	ignored, err := m.deps.Reader.ListIgnoredKeys(ctx, "")
	if err != nil {
		return File{}, fmt.Errorf("read ignored keys: %w", err)
	}
	addresses, err := m.addressesOf(ctx)
	if err != nil {
		return File{}, err
	}
	placed, unplaced := projectsOf(projects, services, addresses)
	return File{
		Version:    Version,
		Machines:   machinesOf(names),
		Projects:   placed,
		Services:   unplaced,
		Probes:     probesOf(probes, serviceReferences(services, projects)),
		Heartbeats: heartbeatsOf(heartbeats),
		Ignored:    ignoredOf(ignored, names),
	}, nil
}

func machinesOf(names map[string]string) []Machine {
	machines := make([]Machine, 0, len(names))
	for _, name := range names {
		machines = append(machines, Machine{Name: name})
	}
	slices.SortFunc(machines, func(a, b Machine) int { return cmp.Compare(a.Name, b.Name) })
	return machines
}

// projectsOf range chaque service sous son environnement, les
// environnements de chaque projet dans l'ordre de l'annuaire (le principal
// d'abord) ; il rend aussi les non rangés. Un service dont l'environnement a
// disparu entre les deux lectures est écrit non rangé.
func projectsOf(projects []directory.Project, services []directory.Service, addresses map[string][]Address) ([]Project, []Service) {
	byEnvironment := map[string][]Service{}
	known := map[string]bool{}
	for _, project := range projects {
		for _, environment := range project.Environments {
			known[environment.ID] = true
		}
	}
	unplaced := []Service{}
	for _, item := range services {
		if known[item.EnvironmentID] {
			byEnvironment[item.EnvironmentID] = append(byEnvironment[item.EnvironmentID], serviceOf(item, addresses[item.ID]))
			continue
		}
		unplaced = append(unplaced, serviceOf(item, addresses[item.ID]))
	}
	listed := make([]Project, 0, len(projects))
	for _, item := range projects {
		project := Project{ID: item.ID, Name: item.Name, Title: item.Title, Environments: []Environment{}}
		for _, environment := range item.Environments {
			placed := byEnvironment[environment.ID]
			slices.SortFunc(placed, func(a, b Service) int {
				return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.ID, b.ID))
			})
			project.Environments = append(project.Environments, Environment{ID: environment.ID, Name: environment.Name, Services: placed})
		}
		listed = append(listed, project)
	}
	slices.SortFunc(listed, func(a, b Project) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(unplaced, func(a, b Service) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return listed, unplaced
}

// serviceReferences donne la référence de chaque service, par identifiant :
// celle qu'une sonde écrit (referenceTexts).
func serviceReferences(services []directory.Service, projects []directory.Project) map[string]string {
	places := map[string]place{}
	for _, project := range projects {
		for _, environment := range project.Environments {
			places[environment.ID] = place{project: project.Name, environment: environment.Name}
		}
	}
	names := make([]serviceName, 0, len(services))
	for _, item := range services {
		names = append(names, serviceName{place: places[item.EnvironmentID], machine: item.MachineName, name: item.Name})
	}
	references := make(map[string]string, len(services))
	for index, text := range referenceTexts(names) {
		references[services[index].ID] = text
	}
	return references
}

// addressesOf lit les adresses de tous les services, sous la forme du
// fichier : triées, l'hôte puis le chemin (l'ordre de la lecture).
func (m *Manifest) addressesOf(ctx context.Context) (map[string][]Address, error) {
	found, err := m.deps.Reader.ListAddresses(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("read addresses: %w", err)
	}
	listed := map[string][]Address{}
	for _, address := range found {
		listed[address.ServiceID] = append(listed[address.ServiceID], Address{Host: address.Host, Path: address.Path})
	}
	return listed, nil
}

func serviceOf(item directory.Service, addresses []Address) Service {
	service := Service{
		ID:             item.ID,
		Machine:        item.MachineName,
		Name:           item.Name,
		Title:          item.Title,
		Nature:         item.Nature,
		Category:       item.Category,
		Origin:         item.Origin,
		ComposeProject: item.ComposeProject,
		PublicURL:      item.PublicURL,
		Variables:      directory.DeclaredVariables(item.Variables),
		Addresses:      addresses,
		FirstStart:     item.FirstStart,
	}
	// Dans l'ordre de Capabilities() : celui des fournitures dans l'interface.
	for _, capability := range directory.Capabilities() {
		if slices.Contains(item.Provides, capability) {
			service.Provides = append(service.Provides, capability)
		}
	}
	// Dans l'ordre de position : celui de l'annuaire.
	for _, unit := range item.Units {
		service.Units = append(service.Units, unitOf(unit))
	}
	return service
}

func unitOf(item directory.Unit) Unit {
	unit := Unit{
		Name:            item.Name,
		Image:           item.Image,
		Version:         item.Version,
		Digest:          item.Digest,
		ContainerName:   item.ContainerName,
		SystemdUnit:     item.SystemdUnit,
		Ports:           item.Ports,
		DataMounts:      slices.Clone(item.DataMounts),
		Env:             item.Env,
		EnvHelp:         item.EnvHelp,
		Expose:          item.Expose,
		DependsOn:       item.DependsOn,
		Health:          item.Health.Clone(),
		Command:         item.Command,
		Entrypoint:      item.Entrypoint,
		MemoryLimitMB:   item.MemoryLimitMB,
		Files:           directory.FileDefinitionsOf(item.Files),
		ConfDir:         item.ConfDir,
		PreDeploy:       item.PreDeploy,
		MigratesOnStart: item.MigratesOnStart,
	}
	// Un binaire n'a que « watch » : il ne l'écrit pas.
	if item.Kind == directory.UnitContainer {
		unit.Updates = item.UpdatePolicy
	}
	return unit
}

func probesOf(probes []probe.Probe, references map[string]string) []Probe {
	listed := make([]Probe, 0, len(probes))
	for _, item := range probes {
		listed = append(listed, probeOf(item, references))
	}
	slices.SortFunc(listed, func(a, b Probe) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return listed
}

func redactProbeTargets(probes []Probe) {
	for index := range probes {
		probes[index].Target = probe.RedactTarget(probes[index].Target)
	}
}

// probeOf écrit le service visé par sa référence. Un service déclaré entre
// les deux lectures n'en a pas encore : « machine/nom », que la relecture
// refusera s'il ne désigne rien, plutôt que de perdre le lien sans bruit.
func probeOf(item probe.Probe, references map[string]string) Probe {
	listed := Probe{
		ID:                item.ID,
		Name:              item.Name,
		Runner:            item.MachineName,
		Kind:              item.Kind,
		Target:            item.Target,
		Interval:          item.Interval,
		Timeout:           item.Timeout,
		FailureThreshold:  item.FailureThreshold,
		RecoveryThreshold: item.RecoveryThreshold,
		Method:            item.Method,
		ExpectedStatus:    item.ExpectedStatus,
		ExpectedBody:      item.ExpectedBody,
		FollowRedirects:   item.FollowRedirects,
		TLS:               item.TLS,
	}
	if item.ServiceID != "" {
		listed.Service = references[item.ServiceID]
	}
	if item.ServiceID != "" && listed.Service == "" {
		listed.Service = serviceRef(item.ServiceMachineName, item.ServiceName)
	}
	return listed
}

// heartbeatsOf ne copie jamais le jeton de la tâche : seul le marqueur
// s'écrit, et l'objet du domaine n'a pas d'autre champ à lire.
func heartbeatsOf(heartbeats []heartbeat.Heartbeat) []Heartbeat {
	listed := make([]Heartbeat, 0, len(heartbeats))
	for _, item := range heartbeats {
		listed = append(listed, Heartbeat{ID: item.ID, Name: item.Name, Machine: item.MachineName, Every: item.Interval, Grace: item.Grace})
	}
	slices.SortFunc(listed, func(a, b Heartbeat) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	return listed
}

func ignoredOf(keys []directory.IgnoredKey, names map[string]string) []IgnoredKey {
	listed := make([]IgnoredKey, 0, len(keys))
	for _, item := range keys {
		// Une machine retirée entre les deux lectures n'a plus de nom à écrire.
		if name, found := names[item.MachineID]; found {
			listed = append(listed, IgnoredKey{Machine: name, Kind: item.Kind, Value: item.Value})
		}
	}
	slices.SortFunc(listed, func(a, b IgnoredKey) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Value, b.Value))
	})
	return listed
}

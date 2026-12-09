package manifest

import (
	"maps"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// serviceRef écrit « machine/nom » : la référence d'un non rangé, et le nom
// par lequel une entrée de version 1 retrouve son service.
func serviceRef(machine, name string) string {
	return serviceName{machine: machine, name: name}.key()
}

// fileService est une entrée de service et la place où le fichier la range :
// celle de son environnement en version 2 ; vide à la racine, où le service
// est non rangé, ou rangé par ses projets en version 1.
type fileService struct {
	Service
	place place
}

// fileServices met à plat les services du fichier, dans l'ordre où il les
// écrit : ceux des environnements, puis ceux de la racine.
func fileServices(file File) []fileService {
	var services []fileService
	for _, project := range file.Projects {
		for _, environment := range project.Environments {
			for _, service := range environment.Services {
				services = append(services, fileService{Service: service, place: place{project: project.Name, environment: environment.Name}})
			}
		}
	}
	for _, service := range file.Services {
		services = append(services, fileService{Service: service})
	}
	return services
}

// sameMachineName est un porteur du nom d'un service sur sa machine : son
// environnement (vide : non rangé), et s'il s'écrit.
type sameMachineName struct {
	holder        keyHolder
	environmentID string
	writes        bool
}

func (b *builder) planServices() {
	entries := fileServices(b.file)
	refs := make([]entryRef, 0, len(entries))
	for _, entry := range entries {
		refs = append(refs, entryRef{id: entry.ID, name: b.entryName(entry), line: entry.Line})
	}
	objects := make([]objectRef, 0, len(b.current.Services))
	for _, service := range b.current.Services {
		objects = append(objects, objectRef{id: service.ID, name: b.objectName(service)})
	}
	b.nameServices(b.current.Services)
	matched := b.match(refs, objects, true)
	environments := b.targetServicesOf(entries, matched)

	b.holdAddresses()
	holders := keyHolders{}
	b.machineNames = map[string][]sameMachineName{}
	for index, entry := range entries {
		found := matched.existing[index]
		if found == refusedEntry {
			continue
		}
		b.planService(entry, found, environments[index], holders)
	}
	b.keepOrPruneServices(matched, holders)
	holders.report(b, serviceKeyError)
	b.refuseUnplacedBesidePlaced()
	b.serviceSteps = b.orderKeyed(b.serviceUpdates, b.serviceCreates, b.prunedServiceKeys)
}

// targetServicesOf pose l'état visé avant de juger les entrées : les sondes
// citent les services par leur place d'après. Il rend l'environnement de
// chaque entrée, et marque refusée celle qui n'en a pas.
func (b *builder) targetServicesOf(entries []fileService, matched matching) []string {
	environments := make([]string, len(entries))
	for index, entry := range entries {
		found := matched.existing[index]
		if found == refusedEntry {
			continue
		}
		environmentID, placed := b.environmentOf(entry, found)
		if !placed {
			matched.existing[index] = refusedEntry
			continue
		}
		environments[index] = environmentID
		name := b.targetName(entry, environmentID)
		id := pendingPrefix + name.key()
		if found != createEntry {
			id = b.current.Services[found].ID
		}
		b.addTarget(name, id)
	}
	for index, service := range b.current.Services {
		if !matched.claimed[index] && !b.prune {
			b.addTarget(b.currentName(service), service.ID)
		}
	}
	for index, text := range referenceTexts(b.targetServices) {
		b.names.services[b.serviceTargets[b.targetServices[index].key()]] = text
	}
	return environments
}

// entryName est le nom par lequel une entrée sans id retrouve son service :
// sa clé en version 2, « machine/nom » en version 1, qui ne range pas par
// la place. objectName le donne au service de la base.
func (b *builder) entryName(entry fileService) string {
	if b.file.Version == VersionOne {
		return serviceRef(entry.Machine, entry.Name)
	}
	return serviceName{place: entry.place, machine: entry.Machine, name: entry.Name}.key()
}

func (b *builder) objectName(service directory.Service) string {
	if b.file.Version == VersionOne {
		return serviceRef(service.MachineName, service.Name)
	}
	return b.currentName(service).key()
}

// currentName nomme un service de la base à sa place, sous le nom que le
// fichier donne à son projet.
func (b *builder) currentName(service directory.Service) serviceName {
	return serviceName{place: b.names.place(service.EnvironmentID), machine: service.MachineName, name: service.Name}
}

// targetName nomme l'entrée à la place qu'elle aura.
func (b *builder) targetName(entry fileService, environmentID string) serviceName {
	return serviceName{place: b.names.place(environmentID), machine: entry.Machine, name: entry.Name}
}

// nameServices donne à chaque service de la base sa référence : celle que
// montre une suppression. L'état visé la remplace pour ce qui reste.
func (b *builder) nameServices(services []directory.Service) {
	names := make([]serviceName, 0, len(services))
	for _, service := range services {
		names = append(names, b.currentName(service))
	}
	for index, text := range referenceTexts(names) {
		b.names.services[services[index].ID] = text
	}
}

// addTarget met un service dans l'état visé. Deux services de même clé, c'est
// un nom pris deux fois, que le plan refuse par ailleurs : le premier reste.
func (b *builder) addTarget(name serviceName, id string) {
	if _, taken := b.serviceTargets[name.key()]; taken {
		return
	}
	b.serviceTargets[name.key()] = id
	b.targetServices = append(b.targetServices, name)
}

// environmentOf dit où l'entrée range son service : l'environnement qui la
// porte en version 2, que la lecture des projets a mis dans l'état visé.
// Faux quand il n'y est pas : son projet ou lui est refusé, ce qui est déjà
// dit.
func (b *builder) environmentOf(entry fileService, found int) (string, bool) {
	if !entry.place.unplaced() {
		id, known := b.environmentTargets[entry.place.String()]
		return id, known
	}
	return b.environmentFromProjects(entry, found)
}

// environmentFromProjects lit les projets d'un service en version 1 (C1
// §5) : s'il est déjà dans un environnement de l'un d'eux, il y reste, comme
// là où la migration l'a laissé ; sinon aucun nom ne le range, un seul le
// range dans le principal de ce projet, et plusieurs sont refusés.
func (b *builder) environmentFromProjects(entry fileService, found int) (string, bool) {
	path := serviceRef(entry.Machine, entry.Name)
	projects := make([]string, 0, len(entry.Projects))
	for _, name := range entry.Projects {
		name = strings.TrimSpace(name)
		if _, known := b.mainTargets[name]; !known {
			b.refuse(KeyProjectUnknown, entry.Line, path, name)
			return "", false
		}
		projects = append(projects, name)
	}
	if found != createEntry {
		service := b.current.Services[found]
		current := service.EnvironmentID
		if current != "" && slices.Contains(projects, b.names.place(current).project) {
			return current, true
		}
		if b.leftByMigration(service, projects) {
			b.settled = append(b.settled, Ref{Kind: KindService, ID: service.ID, Name: b.names.service(service.ID)})
			return current, true
		}
	}
	if len(projects) == 0 {
		return "", true
	}
	if len(projects) == 1 {
		return b.mainTargets[projects[0]], true
	}
	b.refuse(KeyServiceProjectsMany, entry.Line, path, strings.Join(projects, ", "))
	return "", false
}

// leftByMigration dit qu'un fichier de version 1 décrit le service comme la
// migration des environnements l'a trouvé : ses projets sont ceux qu'elle a
// notés au choix (pas 5) ; ou, d'aucun projet, il est dans un projet que le
// fichier ne nomme pas, celui qu'elle lui a donné (pas 3). « Déployé » ne le
// dit plus : depuis la 062 c'est le mode, et le pas 3 rangeait aussi les
// services déployés que la 062 laisse observés. Le
// fichier, d'avant, ne contredit pas ce qu'elle a tranché. La migration note
// les anciens projets rangés par nom.
func (b *builder) leftByMigration(service directory.Service, projects []string) bool {
	choice, noted := b.current.Choices[service.ID]
	if noted && slices.Equal(choice.FormerProjects, slices.Sorted(slices.Values(projects))) {
		return true
	}
	return len(projects) == 0 && service.EnvironmentID != "" &&
		b.keptOutsideFile(service.EnvironmentID)
}

// keptOutsideFile dit que le projet de l'environnement est gardé sans que le
// fichier le nomme.
func (b *builder) keptOutsideFile(environmentID string) bool {
	project := b.names.place(environmentID).project
	return slices.ContainsFunc(b.unmanaged, func(ref Ref) bool {
		return ref.Kind == KindProject && ref.Name == project
	})
}

// serviceKeyError dit quelle règle d'unicité la clé enfreint.
func serviceKeyError(key string) error {
	switch {
	case strings.HasPrefix(key, "compose:"):
		return directory.ErrComposeServiceTaken
	case strings.HasPrefix(key, "unit:"):
		return directory.ErrMatchKeyTaken
	}
	return directory.ErrNameTaken
}

// serviceKeys dit les clés d'unicité d'un service : son nom, par
// environnement et par machine pour un rangé, par machine pour un non rangé
// (R-C1-3) ; son service Compose et les clés d'observation de ses unités,
// chacune par machine.
func serviceKeys(machineID string, definition directory.ServiceDefinition) []string {
	name := "name:" + machineID + "/" + definition.Name
	if definition.EnvironmentID != "" {
		name = "name:" + definition.EnvironmentID + "|" + machineID + "/" + definition.Name
	}
	keys := []string{name}
	for _, unit := range definition.Units {
		if definition.Origin == directory.OriginCompose && definition.ComposeProject != "" {
			keys = append(keys, "compose:"+machineID+"/"+definition.ComposeProject+"/"+unit.Name)
		}
		if unit.ContainerName != "" {
			keys = append(keys, "unit:"+machineID+"/container:"+unit.ContainerName)
		}
		if unit.SystemdUnit != "" {
			keys = append(keys, "unit:"+machineID+"/systemd:"+unit.SystemdUnit)
		}
	}
	return keys
}

// heldKeys et wantedKeys disent, pour l'ordre d'écriture, ce qu'un service
// tient et ce qu'il veut libre : ses clés d'unicité, et la règle de R-C1-3
// qu'aucun index ne tient. Un rangé tient son nom sur sa machine contre les
// non rangés et veut libre celui d'un non rangé ; un non rangé, l'inverse.
func heldKeys(machineID string, definition directory.ServiceDefinition) []string {
	keys := serviceKeys(machineID, definition)
	if definition.EnvironmentID == "" {
		return keys
	}
	return append(keys, "placed:"+machineID+"/"+definition.Name)
}

func wantedKeys(machineID string, definition directory.ServiceDefinition) []string {
	keys := serviceKeys(machineID, definition)
	if definition.EnvironmentID == "" {
		return append(keys, "placed:"+machineID+"/"+definition.Name)
	}
	return append(keys, "name:"+machineID+"/"+definition.Name)
}

// wantedService traduit l'entrée du fichier en définition du domaine, rangée
// dans environmentID, réel ou en attente. ok est faux quand la machine
// n'existe pas : le refus est noté, et l'entrée n'est pas jugée plus loin.
func (b *builder) wantedService(entry fileService, environmentID, label string) (definition directory.ServiceDefinition, ok bool) {
	ok = true
	machineID := ""
	if entry.Machine != "" {
		machineID, ok = b.machineID(entry.Machine, entry.Line, label)
	}
	definition = definitionOf(entry.Service, machineID, environmentID)
	return definition, ok
}

// definitionOf traduit l'entrée du fichier en définition du domaine, complète,
// sur la machine et dans l'environnement donnés.
func definitionOf(entry Service, machineID, environmentID string) directory.ServiceDefinition {
	units := make([]directory.UnitDefinition, 0, len(entry.Units))
	for _, unit := range entry.Units {
		units = append(units, directory.UnitDefinition{
			Name: unit.Name, Image: unit.Image, Version: unit.Version, Digest: unit.Digest,
			ContainerName: unit.ContainerName, SystemdUnit: unit.SystemdUnit, Ports: slices.Clone(unit.Ports),
			DataMounts: slices.Clone(unit.DataMounts), Command: slices.Clone(unit.Command),
			Entrypoint: slices.Clone(unit.Entrypoint), MemoryLimitMB: unit.MemoryLimitMB, UpdatePolicy: unit.Updates,
			Env: maps.Clone(unit.Env), EnvHelp: maps.Clone(unit.EnvHelp), Expose: slices.Clone(unit.Expose), DependsOn: slices.Clone(unit.DependsOn), Health: unit.Health.Clone(),
			Files: slices.Clone(unit.Files), ConfDir: unit.ConfDir,
			PreDeploy: slices.Clone(unit.PreDeploy), MigratesOnStart: unit.MigratesOnStart,
		})
	}
	return directory.ServiceDefinition{
		MachineID: machineID, Name: entry.Name, Title: entry.Title, Nature: entry.Nature, Category: entry.Category, Origin: entry.Origin,
		ComposeProject: entry.ComposeProject, FirstStart: entry.FirstStart,
		Provides: slices.Clone(entry.Provides), Units: units, EnvironmentID: environmentID,
		Variables: slices.Clone(entry.Variables),
	}.Complete()
}

func (b *builder) planService(entry fileService, found int, environmentID string, holders keyHolders) {
	if found == createEntry {
		pending := pendingPrefix + b.targetName(entry, environmentID).key()
		label := b.names.service(pending)
		if !b.checkPublicURL(entry, "", label) {
			return
		}
		if wanted, resolved := b.wantedService(entry, environmentID, label); resolved {
			b.createService(entry, wanted, label, pending, holders)
		}
		return
	}
	existing := b.current.Services[found]
	label := b.names.service(existing.ID)
	if !b.checkPublicURL(entry, existing.PublicURL, label) {
		return
	}
	wanted, resolved := b.wantedService(entry, environmentID, label)
	if !resolved {
		return
	}
	addresses, addressesJudged := b.planAddresses(entry, existing.ID, label)
	if !addressesJudged {
		return
	}
	before := existing.Definition().Complete()
	// Le fichier ne porte pas la source : un nom gardé garde la sienne.
	wanted.Variables = directory.KeepingSourcesOf(before.Variables, wanted.Variables)
	diff := diffService(before, wanted, b.names)
	holder := keyHolder{label: label, line: entry.Line, fromFile: true}
	if len(diff.Fields) == 0 && !addresses.changes() {
		b.claimService(holders, wanted, holder, false)
		b.unchanged++
		return
	}
	b.claimService(holders, wanted, holder, true)
	// R-C1-2 : la base le refuserait à l'écriture ; le plan le dit avant.
	if wanted.EnvironmentID == "" && b.current.Deployed[existing.ID] {
		b.refuse(KeyManagedUnplaced, entry.Line, label, label)
		return
	}
	// R-OBJ-12 (Q-T09-12-1) : l'édition le refuserait ; le plan le dit avant
	// toute écriture. « Remplacer par cette machine » seul déplace un service.
	if wanted.MachineID != existing.MachineID {
		b.refuseError(directory.ErrMachineFixed, entry.Line, label)
		return
	}
	// Une unité existante garde son nom (celui d'avant T06-10 peut être pointé) :
	// le fichier n'écrit pas d'identifiant, on reporte celui du service.
	checked := wanted
	checked.Units = withKnownUnitIDs(wanted.Units, existing.Units)
	if err := checkedService(checked, before.Name); err != nil {
		b.refuseError(err, entry.Line, label)
		return
	}
	fields := diff.Fields
	if addresses.changes() {
		fields = append(fields, addresses.field())
	}
	change := Change{
		Action: ActionUpdate, Kind: KindService, ID: existing.ID, Name: label,
		Fields: fields, Notes: uniqueNotes(diff.Notes),
	}
	b.serviceUpdates = append(b.serviceUpdates, keyedStep{
		step: step{
			change: change,
			service: serviceStep{
				MachineID: wanted.MachineID, Wanted: wanted, Before: before,
				DefinitionChanged: len(diff.Fields) > 0, Addresses: addresses,
			},
		},
		label: label, line: entry.Line,
		holds: heldKeys(existing.MachineID, before), wants: wantedKeys(wanted.MachineID, wanted),
	})
}

// claimService prend les clés d'unicité du service dans l'état visé, et note
// son nom sur sa machine pour refuseUnplacedBesidePlaced. writes dit que le
// plan l'écrit : seul ce qui s'écrit est jugé, comme dans la base.
func (b *builder) claimService(holders keyHolders, definition directory.ServiceDefinition, holder keyHolder, writes bool) {
	holders.claimAll(serviceKeys(definition.MachineID, definition), holder)
	name := definition.MachineID + "/" + definition.Name
	b.machineNames[name] = append(b.machineNames[name], sameMachineName{
		holder: holder, environmentID: definition.EnvironmentID, writes: writes,
	})
}

// refuseUnplacedBesidePlaced tient la règle de R-C1-3 qu'aucun index ne
// tient : un non rangé ne porte pas le nom d'un service rangé de sa machine.
// Le refus va à l'entrée qui s'écrirait à côté d'un service de l'autre sorte.
func (b *builder) refuseUnplacedBesidePlaced() {
	names := make([]string, 0, len(b.machineNames))
	for name := range b.machineNames {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		holders := b.machineNames[name]
		for _, written := range holders {
			if !written.writes {
				continue
			}
			for _, other := range holders {
				if directory.UnplacedBesidePlaced(written.environmentID, other.environmentID) {
					b.refuseError(directory.ErrNameTaken, written.holder.line, written.holder.label)
					break
				}
			}
		}
	}
}

// checkedService juge la définition comme l'annuaire la jugera : le nom saisi
// d'abord (R-C1-13), seulement s'il change.
func checkedService(wanted directory.ServiceDefinition, beforeName string) error {
	if err := directory.CheckServiceName(wanted.Name, beforeName); err != nil {
		return err
	}
	return wanted.Validate()
}

func (b *builder) createService(entry fileService, wanted directory.ServiceDefinition, label, pending string, holders keyHolders) {
	b.claimService(holders, wanted, keyHolder{label: label, line: entry.Line, fromFile: true}, true)
	if err := checkedService(wanted, ""); err != nil {
		b.refuseError(err, entry.Line, label)
		return
	}
	addresses, addressesJudged := b.planAddresses(entry, pending, label)
	if !addressesJudged {
		return
	}
	fields := afterOnly(diffService(directory.ServiceDefinition{}, wanted, b.names).Fields)
	if addresses.changes() {
		fields = append(fields, addresses.field())
	}
	change := Change{Action: ActionCreate, Kind: KindService, Name: label, Fields: fields}
	b.serviceCreates = append(b.serviceCreates, keyedStep{
		step: step{
			change: change,
			service: serviceStep{
				MachineID: wanted.MachineID, Wanted: wanted, Pending: pending,
				DefinitionChanged: true, Addresses: addresses,
			},
		},
		label: label, line: entry.Line, wants: wantedKeys(wanted.MachineID, wanted),
	})
}

// projectLinksOf : un service rangé a un lien de projet, un non rangé aucun.
func projectLinksOf(service directory.Service) int {
	if service.EnvironmentID == "" {
		return 0
	}
	return 1
}

// uniqueNotes ne dit chaque note qu'une fois : trois unités ajoutées ne font
// qu'un « unité ajoutée ».
func uniqueNotes(notes []Note) []Note {
	var unique []Note
	for _, note := range notes {
		if !slices.Contains(unique, note) {
			unique = append(unique, note)
		}
	}
	return unique
}

// keepOrPruneServices traite les services que le fichier ne nomme pas.
func (b *builder) keepOrPruneServices(matched matching, holders keyHolders) {
	for index, service := range b.current.Services {
		if matched.claimed[index] {
			continue
		}
		ref := b.names.service(service.ID)
		if !b.prune {
			b.unmanaged = append(b.unmanaged, Ref{Kind: KindService, ID: service.ID, Name: ref})
			b.claimService(holders, service.Definition(), keyHolder{label: ref}, false)
			continue
		}
		for _, key := range heldKeys(service.MachineID, service.Definition()) {
			b.prunedServiceKeys[key] = true
		}
		change := Change{
			Action: ActionDelete, Kind: KindService, ID: service.ID, Name: ref,
			Carries: countedCarries(
				Carry{What: CarryUnits, Count: len(service.Units)},
				Carry{What: CarryProjectLinks, Count: projectLinksOf(service)}),
		}
		b.serviceDeletes = append(b.serviceDeletes, step{change: change, service: serviceStep{Before: service.Definition().Complete()}})
	}
}

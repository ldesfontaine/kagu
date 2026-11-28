package manifest

import (
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

func (b *builder) planProjects() {
	entries := make([]entryRef, 0, len(b.file.Projects))
	for _, entry := range b.file.Projects {
		entries = append(entries, entryRef{id: entry.ID, name: entry.Name, line: entry.Line})
	}
	objects := make([]objectRef, 0, len(b.current.Projects))
	for _, project := range b.current.Projects {
		objects = append(objects, objectRef{id: project.ID, name: project.Name})
		b.nameEnvironments(project, project.Name)
	}
	matched := b.match(entries, objects, true)

	holders := keyHolders{}
	for index, entry := range b.file.Projects {
		found := matched.existing[index]
		if found == refusedEntry {
			continue
		}
		wanted := directory.ProjectDefinition{Name: entry.Name, Title: entry.Title}.Complete()
		if found == createEntry {
			b.planNewProject(entry, wanted, holders)
			continue
		}
		existing := b.current.Projects[found]
		b.nameEnvironments(existing, wanted.Name)
		b.targetEnvironments(existing, wanted.Name)
		b.checkEnvironments(entry, existing)
		b.updateProject(entry, existing, wanted, holders)
	}
	b.keepOrPruneProjects(matched, holders)
	holders.report(b, func(string) error { return directory.ErrProjectNameTaken })
	b.projectSteps = b.orderKeyed(b.projectUpdates, b.projectCreates, b.prunedProjectKeys)
}

// nameEnvironments nomme chaque environnement du projet par sa place, sous
// le nom du projet que le fichier lui donne quand il le renomme.
func (b *builder) nameEnvironments(project directory.Project, name string) {
	for _, environment := range project.Environments {
		b.names.environments[environment.ID] = place{project: name, environment: environment.Name}
	}
}

// targetEnvironments met les environnements du projet dans l'état visé : un
// service y entre par sa place, ou, en version 1, par le nom du projet pour
// le principal.
func (b *builder) targetEnvironments(project directory.Project, name string) {
	for _, environment := range project.Environments {
		b.environmentTargets[place{project: name, environment: environment.Name}.String()] = environment.ID
		if environment.Main {
			b.mainTargets[name] = environment.ID
		}
	}
}

// checkEnvironments refuse un environnement que le fichier ajouterait ou
// renommerait : aucun geste ne le fait encore. Ceux qu'il ne cite pas
// restent, comme leurs services.
func (b *builder) checkEnvironments(entry Project, existing directory.Project) {
	entries := make([]entryRef, 0, len(entry.Environments))
	for _, environment := range entry.Environments {
		entries = append(entries, entryRef{id: environment.ID, name: environment.Name, line: environment.Line})
	}
	objects := make([]objectRef, 0, len(existing.Environments))
	for _, environment := range existing.Environments {
		objects = append(objects, objectRef{id: environment.ID, name: environment.Name})
	}
	matched := b.match(entries, objects, true)
	for index, environment := range entry.Environments {
		found := matched.existing[index]
		if found == refusedEntry {
			continue
		}
		if found == createEntry || existing.Environments[found].Name != environment.Name {
			b.refuseEnvironment(entry, environment)
		}
	}
}

func (b *builder) refuseEnvironment(project Project, environment Environment) {
	path := place{project: project.Name, environment: environment.Name}.String()
	b.refuse(KeyEnvironmentFixed, environment.Line, path, environment.Name)
}

// planNewProject crée le projet avec son principal, le premier environnement
// du fichier (R-C1-1) ; un projet neuf n'en a pas d'autre. Un service qui y
// entre le cite par un identifiant en attente, le nom du projet.
func (b *builder) planNewProject(entry Project, wanted directory.ProjectDefinition, holders keyHolders) {
	entries := make([]entryRef, 0, len(entry.Environments))
	for _, environment := range entry.Environments {
		entries = append(entries, entryRef{id: environment.ID, name: environment.Name, line: environment.Line})
	}
	matched := b.match(entries, nil, true)
	if len(entry.Environments) > 0 {
		wanted.Environment = entry.Environments[0].Name
	}
	wanted = wanted.Complete()
	for index, environment := range entry.Environments {
		if index > 0 && matched.existing[index] == createEntry {
			b.refuseEnvironment(entry, environment)
		}
	}
	pending := pendingPrefix + wanted.Name
	main := place{project: wanted.Name, environment: wanted.Environment}
	b.environmentTargets[main.String()] = pending
	b.mainTargets[wanted.Name] = pending
	b.names.environments[pending] = main
	b.createProject(entry, wanted, holders)
}

func (b *builder) createProject(entry Project, wanted directory.ProjectDefinition, holders keyHolders) {
	if err := checkedNewProject(wanted); err != nil {
		b.refuseError(err, entry.Line, entry.Name)
		return
	}
	key := "project:" + wanted.Name
	holders.claim(key, keyHolder{label: wanted.Name, line: entry.Line, fromFile: true})
	fields := diffProject(directory.ProjectDefinition{}, wanted)
	change := Change{Action: ActionCreate, Kind: KindProject, Name: wanted.Name, Fields: afterOnly(fields)}
	b.projectCreates = append(b.projectCreates, keyedStep{
		step:  step{change: change, project: projectStep{Definition: wanted}},
		label: wanted.Name, line: entry.Line, wants: []string{key},
	})
}

func (b *builder) updateProject(entry Project, existing directory.Project, wanted directory.ProjectDefinition, holders keyHolders) {
	before := directory.ProjectDefinition{Name: existing.Name, Title: existing.Title}.Complete()
	key := "project:" + wanted.Name
	holders.claim(key, keyHolder{label: wanted.Name, line: entry.Line, fromFile: true})
	fields := diffProject(before, wanted)
	if len(fields) == 0 {
		b.unchanged++
		return
	}
	if err := checkedProject(wanted, existing.Name); err != nil {
		b.refuseError(err, entry.Line, entry.Name)
		return
	}
	change := Change{Action: ActionUpdate, Kind: KindProject, ID: existing.ID, Name: wanted.Name, Fields: fields}
	b.projectUpdates = append(b.projectUpdates, keyedStep{
		step:  step{change: change, project: projectStep{Definition: wanted, Before: before}},
		label: wanted.Name, line: entry.Line,
		holds: []string{"project:" + existing.Name}, wants: []string{key},
	})
}

// checkedProject juge la définition comme l'annuaire la jugera : le nom saisi
// d'abord (R-C1-13), seulement s'il change.
func checkedProject(wanted directory.ProjectDefinition, beforeName string) error {
	if err := directory.CheckProjectName(wanted.Name, beforeName); err != nil {
		return err
	}
	return wanted.Validate()
}

// checkedNewProject juge aussi le nom du principal, comme CreateProject.
func checkedNewProject(wanted directory.ProjectDefinition) error {
	if err := checkedProject(wanted, ""); err != nil {
		return err
	}
	return directory.CheckEnvironmentName(wanted.Environment)
}

// keepOrPruneProjects traite les projets que le fichier ne nomme pas : gardés
// (et leur nom reste pris), ou supprimés avec --prune.
func (b *builder) keepOrPruneProjects(matched matching, holders keyHolders) {
	for index, project := range b.current.Projects {
		if matched.claimed[index] {
			continue
		}
		key := "project:" + project.Name
		if !b.prune {
			b.unmanaged = append(b.unmanaged, Ref{Kind: KindProject, ID: project.ID, Name: project.Name})
			b.targetEnvironments(project, project.Name)
			holders.claim(key, keyHolder{label: project.Name})
			continue
		}
		b.prunedProjectKeys[key] = true
		change := Change{
			Action: ActionDelete, Kind: KindProject, ID: project.ID, Name: project.Name,
			Carries: countedCarries(Carry{What: CarryProjectLinks, Count: len(project.ServiceIDs())}),
		}
		before := directory.ProjectDefinition{Name: project.Name, Title: project.Title}.Complete()
		b.projectDeletes = append(b.projectDeletes, step{change: change, project: projectStep{Before: before}})
	}
}

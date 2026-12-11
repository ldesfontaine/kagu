package directory

import "slices"

// FileChangeKind dit ce qu'une déclaration fait d'un fichier.
type FileChangeKind string

const (
	FileAdded   FileChangeKind = "added"
	FileChanged FileChangeKind = "changed"
	FileRemoved FileChangeKind = "removed"
)

// FileChange est un fichier déclaré que la différence de deux déclarations
// ajoute, change ou retire, avec ses deux contenus entiers : Classify n'en
// dit que l'empreinte, la personne qui confirme lit le texte.
type FileChange struct {
	Unit   string
	Name   string
	Path   string
	Kind   FileChangeKind
	Before string
	After  string
}

// FileChanges liste les fichiers que after ajoute, change ou retire contre
// before, dans l'ordre des unités puis des fichiers. Les unités s'apparient
// comme Classify le fait, par identifiant ; une unité ajoutée ajoute ses
// fichiers, une unité retirée retire les siens. Un fichier est le même par son
// nom ; il change par son chemin ou son empreinte.
func FileChanges(before, after ServiceDefinition) []FileChange {
	before, after = before.Complete(), after.Complete()
	var changes []FileChange
	for _, unit := range after.Units {
		var previous UnitDefinition
		if index := slices.IndexFunc(before.Units, func(candidate UnitDefinition) bool { return unit.ID != "" && candidate.ID == unit.ID }); index >= 0 {
			previous = before.Units[index]
		}
		changes = append(changes, unitFileChanges(unit.Name, previous.Files, unit.Files)...)
	}
	for _, unit := range before.Units {
		if !slices.ContainsFunc(after.Units, func(candidate UnitDefinition) bool { return candidate.ID == unit.ID }) {
			changes = append(changes, unitFileChanges(unit.Name, unit.Files, nil)...)
		}
	}
	return changes
}

func unitFileChanges(unit string, before, after []FileDefinition) []FileChange {
	var changes []FileChange
	for _, file := range after {
		index := slices.IndexFunc(before, func(candidate FileDefinition) bool { return candidate.Name == file.Name })
		switch {
		case index < 0:
			changes = append(changes, FileChange{Unit: unit, Name: file.Name, Path: file.Path, Kind: FileAdded, After: file.Content})
		case before[index].SHA256 != file.SHA256 || before[index].Path != file.Path:
			changes = append(changes, FileChange{Unit: unit, Name: file.Name, Path: file.Path, Kind: FileChanged, Before: before[index].Content, After: file.Content})
		}
	}
	for _, file := range before {
		if !slices.ContainsFunc(after, func(candidate FileDefinition) bool { return candidate.Name == file.Name }) {
			changes = append(changes, FileChange{Unit: unit, Name: file.Name, Path: file.Path, Kind: FileRemoved, Before: file.Content})
		}
	}
	return changes
}

// CheckFilesRead juge R-D4-7 : chaque fichier que la déclaration dit avoir lu
// (ReadSHA256) porte l'empreinte que before garde encore, une empreinte vide
// pour un fichier que before n'a pas. Sinon, directory.file_changed ; rien
// n'est écrit. Un fichier sans ReadSHA256 n'est pas jugé.
func (d ServiceDefinition) CheckFilesRead(before Service) error {
	for _, unit := range d.Units {
		var kept []File
		if index := slices.IndexFunc(before.Units, func(candidate Unit) bool { return unit.ID != "" && candidate.ID == unit.ID }); index >= 0 {
			kept = before.Units[index].Files
		}
		for _, file := range unit.Files {
			if file.ReadSHA256 == nil {
				continue
			}
			current := ""
			if index := slices.IndexFunc(kept, func(candidate File) bool { return candidate.Name == file.Name }); index >= 0 {
				current = kept[index].SHA256
			}
			if current != *file.ReadSHA256 {
				return ErrFileChanged
			}
		}
	}
	return nil
}

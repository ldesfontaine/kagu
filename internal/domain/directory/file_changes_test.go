package directory

import (
	"slices"
	"testing"
)

func unitWithFiles(id, name string, files ...FileDefinition) UnitDefinition {
	return UnitDefinition{ID: id, Name: name, Image: "nginx", Version: "1", Files: files}
}

func TestFileChanges_AddedChangedRemovedPerUnit(t *testing.T) {
	kept := FileDefinition{Name: "kept.conf", Path: "/etc/kept.conf", Content: "k\n"}
	before := ServiceDefinition{Units: []UnitDefinition{
		unitWithFiles("u1", "web", kept,
			FileDefinition{Name: "edit.conf", Path: "/etc/edit.conf", Content: "old\n"},
			FileDefinition{Name: "gone.conf", Path: "/etc/gone.conf", Content: "g\n"},
			FileDefinition{Name: "move.conf", Path: "/etc/a.conf", Content: "m\n"}),
		unitWithFiles("u2", "old", FileDefinition{Name: "orphan.conf", Path: "/etc/o.conf", Content: "o\n"}),
	}}
	after := ServiceDefinition{Units: []UnitDefinition{
		unitWithFiles("u1", "web", kept,
			FileDefinition{Name: "edit.conf", Path: "/etc/edit.conf", Content: "new\n"},
			FileDefinition{Name: "move.conf", Path: "/etc/b.conf", Content: "m\n"},
			FileDefinition{Name: "fresh.conf", Path: "/etc/fresh.conf", Content: "f\n"}),
		unitWithFiles("", "extra", FileDefinition{Name: "own.conf", Path: "/etc/own.conf", Content: "w\n"}),
	}}
	got := FileChanges(before, after)
	want := []FileChange{
		{Unit: "web", Name: "edit.conf", Path: "/etc/edit.conf", Kind: FileChanged, Before: "old\n", After: "new\n"},
		{Unit: "web", Name: "move.conf", Path: "/etc/b.conf", Kind: FileChanged, Before: "m\n", After: "m\n"},
		{Unit: "web", Name: "fresh.conf", Path: "/etc/fresh.conf", Kind: FileAdded, After: "f\n"},
		{Unit: "web", Name: "gone.conf", Path: "/etc/gone.conf", Kind: FileRemoved, Before: "g\n"},
		{Unit: "extra", Name: "own.conf", Path: "/etc/own.conf", Kind: FileAdded, After: "w\n"},
		{Unit: "old", Name: "orphan.conf", Path: "/etc/o.conf", Kind: FileRemoved, Before: "o\n"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", got, want)
	}
}

func TestFileChanges_NothingWhenTheFilesAreTheSame(t *testing.T) {
	same := ServiceDefinition{Units: []UnitDefinition{unitWithFiles("u1", "web", FileDefinition{Name: "a.conf", Path: "/etc/a.conf", Content: "a\n"})}}
	if got := FileChanges(same, same); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// Une clé files absente (Files nil) garde ; présente, vide comprise, remplace ;
// un conf_dir seul remplace le dossier et garde les fichiers.
func TestKeepingFilesOf_AbsentKeepsPresentReplaces(t *testing.T) {
	held := FileDefinition{Name: "a.conf", Content: "a\n", SHA256: "x"}
	before := Service{Units: []Unit{{ID: "u1", ConfDir: "/etc/app", Files: []File{{Name: "a.conf", Content: "a\n", SHA256: "x"}}}}}
	keep := func(unit UnitDefinition) UnitDefinition {
		return ServiceDefinition{Units: []UnitDefinition{unit}}.KeepingFilesOf(before).Units[0]
	}

	if got := keep(UnitDefinition{ID: "u1"}); !slices.Equal(got.Files, []FileDefinition{held}) || got.ConfDir != "/etc/app" {
		t.Errorf("absent: %+v", got)
	}
	if got := keep(UnitDefinition{ID: "u1", Files: []FileDefinition{}}); len(got.Files) != 0 || got.ConfDir != "" {
		t.Errorf("empty list: %+v", got)
	}
	if got := keep(UnitDefinition{ID: "u1", ConfDir: "/etc/other"}); !slices.Equal(got.Files, []FileDefinition{held}) || got.ConfDir != "/etc/other" {
		t.Errorf("conf_dir alone: %+v", got)
	}
	if got := keep(UnitDefinition{Name: "new"}); got.Files != nil || got.ConfDir != "" {
		t.Errorf("a new unit: %+v", got)
	}
}

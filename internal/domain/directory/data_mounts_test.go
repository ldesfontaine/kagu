package directory_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Les clés des refus des dossiers, de la commande et de la mémoire ;
// data_dir_clash est celle du dossier (R-D1-4).
const (
	keyDataDirClash       = "directory.data_dir_clash"
	keyDataMountInvalid   = "directory.data_mount_invalid"
	keyDataPathInvalid    = "directory.data_path_invalid"
	keyUnitNameInvalid    = "directory.unit_name_invalid"
	keyCommandInvalid     = "directory.command_invalid"
	keyMemoryLimitInvalid = "directory.memory_limit_invalid"
)

func refusalKey(err error) string {
	key, _ := refusal.KeyOf(err)
	return key
}

func dirsOf(t *testing.T, unit directory.Unit) []string {
	t.Helper()
	dirs := []string{}
	for _, mount := range dataMountsOf(t, unit) {
		dirs = append(dirs, mount.Dir)
	}
	return dirs
}

// unitNamed rend l'unité de ce nom d'un service lu.
func unitNamed(t *testing.T, service directory.Service, name string) directory.Unit {
	t.Helper()
	for _, unit := range service.Units {
		if unit.Name == name {
			return unit
		}
	}
	t.Fatalf("no unit %q in %s", name, service.Name)
	return directory.Unit{}
}

// R-D1-4 : le premier dossier d'une unité est ./data/<unité>, un second
// ./data/<unité>.<nom>, à côté. Un dossier qui tomberait sur une autre
// unité du service (une unité d'avant dont le nom a un point) est refusé
// avec directory.data_dir_clash, et rien ne s'écrit. Le Dir qu'une
// définition prétend n'est jamais repris : l'annuaire le pose.
func TestR_D1_4_ASecondFolderSitsBesideNeverInside(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	withDataMounts(t, &definition.Units[0], directory.DataMount{Name: "data", Path: "/var/www/html"})
	created := mustCreate(t, b, definition)
	if dirs := dirsOf(t, unitNamed(t, created, "app")); !slices.Equal(dirs, []string{"app"}) {
		t.Fatalf("one folder: %v", dirs)
	}

	// Un second dossier, dont la définition prétend le Dir d'une autre
	// unité : il se pose à côté du premier, sous son propre nom.
	second := created.Definition()
	withDataMounts(t, &second.Units[0], directory.DataMount{Name: "data", Path: "/var/www/html", Dir: "app"}, directory.DataMount{Name: "cache", Path: "/cache", Dir: "db"})
	updated, err := b.directory.UpdateService(ctx, created.ID, second)
	if err != nil {
		t.Fatal(err)
	}
	if dirs := dirsOf(t, unitNamed(t, updated, "app")); !slices.Equal(dirs, []string{"app", "app.cache"}) {
		t.Fatalf("two folders: %v", dirs)
	}

	// Une unité d'avant T06-10 nommée « app.cache » : le second dossier
	// d'app tomberait dessus. Elle s'écrit par le magasin, que la règle du
	// nom sans point ne garde pas.
	legacy := mustCreate(t, b, func() directory.ServiceDefinition {
		other := composeDefinition(remoteID)
		other.Name, other.ComposeProject = "cloud", "cloud"
		other.Units[1].Name = "cache"
		withDataMounts(t, &other.Units[0], directory.DataMount{Name: "data", Path: "/var/www/html"})
		return other
	}())
	stored, err := b.db.GetDeclaredService(ctx, legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Units[1].Name = "app.cache"
	if err := b.db.UpdateDeclaredService(ctx, stored); err != nil {
		t.Fatal(err)
	}
	before, err := b.db.GetDeclaredService(ctx, legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	clash := before.Definition()
	withDataMounts(t, &clash.Units[0], directory.DataMount{Name: "data", Path: "/var/www/html"}, directory.DataMount{Name: "cache", Path: "/cache"})
	if _, err := b.directory.UpdateService(ctx, legacy.ID, clash); refusalKey(err) != keyDataDirClash {
		t.Fatalf("a folder on another unit: %v", err)
	}
	after, err := b.db.GetDeclaredService(ctx, legacy.ID)
	if err != nil {
		t.Fatal(err)
	}
	if dirs := dirsOf(t, unitNamed(t, after, "app")); !slices.Equal(dirs, []string{"app"}) {
		t.Fatalf("a refused declaration wrote its folders: %v", dirs)
	}
	// L'unité d'avant garde son nom à point (une unité existante garde le
	// sien) : la redéclarer telle quelle passe.
	if _, err := b.directory.UpdateService(ctx, legacy.ID, before.Definition()); err != nil {
		t.Fatalf("an existing unit with a dot no longer saves: %v", err)
	}
}

// R-VIE-7 : chaque dossier garde le Dir posé à son ajout. Retirer un
// dossier ne déplace pas les suivants, changer son chemin ne le renomme
// pas, et le dossier d'une unité qui a perdu son premier ne devient pas
// ./data/<unité>.
func TestR_VIE_7_ADirIsFrozenWhenAdded(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	withDataMounts(t, &definition.Units[0],
		directory.DataMount{Name: "data", Path: "/var/www/html"},
		directory.DataMount{Name: "cache", Path: "/cache"},
		directory.DataMount{Name: "logs", Path: "/logs"})
	created := mustCreate(t, b, definition)
	if dirs := dirsOf(t, unitNamed(t, created, "app")); !slices.Equal(dirs, []string{"app", "app.cache", "app.logs"}) {
		t.Fatalf("three folders: %v", dirs)
	}
	steps := []struct {
		name   string
		mounts []directory.DataMount
		want   []string
	}{
		{"le dossier du milieu retiré", []directory.DataMount{{Name: "data", Path: "/var/www/html"}, {Name: "logs", Path: "/logs"}}, []string{"app", "app.logs"}},
		{"un chemin changé", []directory.DataMount{{Name: "data", Path: "/srv/html"}, {Name: "logs", Path: "/var/log/app"}}, []string{"app", "app.logs"}},
		{"le premier retiré", []directory.DataMount{{Name: "logs", Path: "/var/log/app"}}, []string{"app.logs"}},
	}
	for _, step := range steps {
		read, err := b.db.GetDeclaredService(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		next := read.Definition()
		withDataMounts(t, &next.Units[0], step.mounts...)
		updated, err := b.directory.UpdateService(ctx, created.ID, next)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if dirs := dirsOf(t, unitNamed(t, updated, "app")); !slices.Equal(dirs, step.want) {
			t.Fatalf("%s: %v, want %v", step.name, dirs, step.want)
		}
	}

	// ./data/<unité> ne va qu'au premier dossier d'une unité nouvelle : un
	// dossier ajouté après le retrait du premier ne remonte pas ses données,
	// restées sur le disque.
	cases := []struct {
		name  string
		first []directory.DataMount
		steps [][]directory.DataMount
		want  []string
	}{
		{"data et cache, data retiré, uploads ajouté",
			[]directory.DataMount{{Name: "data", Path: "/var/www/html"}, {Name: "cache", Path: "/cache"}},
			[][]directory.DataMount{{{Name: "cache", Path: "/cache"}}, {{Name: "cache", Path: "/cache"}, {Name: "uploads", Path: "/uploads"}}},
			[]string{"app.cache", "app.uploads"}},
		{"un seul dossier retiré puis remplacé",
			[]directory.DataMount{{Name: "data", Path: "/var/www/html"}},
			[][]directory.DataMount{nil, {{Name: "uploads", Path: "/var/www/html"}}},
			[]string{"app.uploads"}},
	}
	for _, c := range cases {
		definition := composeDefinition(remoteID)
		definition.Name, definition.ComposeProject = "site-"+strconv.Itoa(len(c.want)), "site"+strconv.Itoa(len(c.want))
		withDataMounts(t, &definition.Units[0], c.first...)
		created := mustCreate(t, b, definition)
		var updated directory.Service
		for _, mounts := range c.steps {
			read, err := b.db.GetDeclaredService(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			next := read.Definition()
			withDataMounts(t, &next.Units[0], mounts...)
			if updated, err = b.directory.UpdateService(ctx, created.ID, next); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		if dirs := dirsOf(t, unitNamed(t, updated, "app")); !slices.Equal(dirs, c.want) {
			t.Errorf("%s: %v, want %v", c.name, dirs, c.want)
		}
	}
}

// D1 §5 : 8 dossiers par unité ; un nom ^[a-z0-9][a-z0-9_-]{0,62}$, unique
// dans l'unité ; un chemin absolu propre, jamais « / » ; rien pour un
// binaire.
func TestValidate_DataMountsHoldTheirBounds(t *testing.T) {
	mounts := func(count int) []directory.DataMount {
		list := make([]directory.DataMount, 0, count)
		for index := range count {
			list = append(list, directory.DataMount{Name: "m" + string(rune('a'+index)), Path: "/m" + string(rune('a'+index))})
		}
		return list
	}
	cases := []struct {
		name   string
		mounts []directory.DataMount
		want   string
	}{
		{"8 dossiers", mounts(8), ""},
		{"9 dossiers", mounts(9), keyDataMountInvalid},
		{"nom en majuscules", []directory.DataMount{{Name: "Cache", Path: "/cache"}}, keyDataMountInvalid},
		{"nom à point", []directory.DataMount{{Name: "a.b", Path: "/cache"}}, keyDataMountInvalid},
		{"nom qui remonte", []directory.DataMount{{Name: "../x", Path: "/cache"}}, keyDataMountInvalid},
		{"nom avec barre", []directory.DataMount{{Name: "a/b", Path: "/cache"}}, keyDataMountInvalid},
		{"nom vide", []directory.DataMount{{Name: "", Path: "/cache"}}, keyDataMountInvalid},
		{"nom de 64", []directory.DataMount{{Name: strings.Repeat("a", 64), Path: "/cache"}}, keyDataMountInvalid},
		{"nom en double", []directory.DataMount{{Name: "data", Path: "/a"}, {Name: "data", Path: "/b"}}, keyDataMountInvalid},
		{"chemin relatif", []directory.DataMount{{Name: "data", Path: "var/lib"}}, keyDataPathInvalid},
		{"chemin « / »", []directory.DataMount{{Name: "data", Path: "/"}}, keyDataPathInvalid},
		{"chemin qui remonte", []directory.DataMount{{Name: "data", Path: "/var/../etc"}}, keyDataPathInvalid},
		{"chemin en option", []directory.DataMount{{Name: "data", Path: "/data:ro"}}, keyDataPathInvalid},
	}
	for _, c := range cases {
		definition := composeDefinition(remoteID)
		withDataMounts(t, &definition.Units[0], c.mounts...)
		if got := refusalKey(definition.Complete().Validate()); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	binary := directory.ServiceDefinition{
		MachineID: remoteID, Name: "backup", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Units: []directory.UnitDefinition{{Name: "restic", Version: "0.17.1", SystemdUnit: "restic.service"}},
	}
	withDataMounts(t, &binary.Units[0], directory.DataMount{Name: "data", Path: "/data"})
	if got := refusalKey(binary.Complete().Validate()); got != keyDataPathInvalid {
		t.Errorf("a binary with a folder: %q", got)
	}
}

// D1 §5 : une unité nouvelle a un nom de dossier, sans point ni majuscule
// (^[a-z0-9][a-z0-9_-]{0,62}$) ; une unité existante garde le sien
// (R-VIE-7 : son ./data/<unité> ne bouge pas).
func TestValidate_ANewUnitNameHasNoDot(t *testing.T) {
	cases := []struct {
		name string
		id   string
		unit string
		want string
	}{
		{"nouvelle, sans point", "", "app-cache", ""},
		{"nouvelle, à point", "", "app.cache", keyUnitNameInvalid},
		{"nouvelle, en majuscules", "", "App", keyUnitNameInvalid},
		{"existante, à point", "unt_0000000000000001", "app.cache", ""},
		{"existante, en majuscules", "unt_0000000000000001", "App", ""},
	}
	for _, c := range cases {
		definition := composeDefinition(remoteID)
		definition.Units[1].ID, definition.Units[1].Name = c.id, c.unit
		if got := refusalKey(definition.Complete().Validate()); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// D1 §5 : command et entrypoint, 16 arguments de 256 octets, sans retour à
// la ligne ; mem_limit de 16 Mio à 1 Tio (la machine se juge à part,
// TestCheckMemoryLimit_UpToTheMachineMemory). Rien pour un binaire.
func TestValidate_CommandEntrypointAndMemoryHoldTheirBounds(t *testing.T) {
	cases := []struct {
		name       string
		command    []string
		entrypoint []string
		memory     int
		want       string
	}{
		{"rien", nil, nil, 0, ""},
		{"commande", []string{"node", "server.js"}, nil, 0, ""},
		{"16 arguments", slices.Repeat([]string{"a"}, 16), nil, 0, ""},
		{"17 arguments", slices.Repeat([]string{"a"}, 17), nil, 0, keyCommandInvalid},
		{"256 octets", []string{strings.Repeat("a", 256)}, nil, 0, ""},
		{"257 octets", []string{strings.Repeat("a", 257)}, nil, 0, keyCommandInvalid},
		{"retour à la ligne", []string{"a\nb"}, nil, 0, keyCommandInvalid},
		{"argument vide", []string{""}, nil, 0, keyCommandInvalid},
		{"interpolation", []string{"echo", "$HOME"}, nil, 0, keyCommandInvalid},
		{"entrypoint", nil, []string{"/sbin/tini", "--"}, 0, ""},
		{"entrypoint de 17", nil, slices.Repeat([]string{"a"}, 17), 0, keyCommandInvalid},
		{"entrypoint à retour", nil, []string{"a\rb"}, 0, keyCommandInvalid},
		{"16 Mio", nil, nil, 16, ""},
		{"1 Tio", nil, nil, 1 << 20, ""},
		{"15 Mio", nil, nil, 15, keyMemoryLimitInvalid},
		{"négative", nil, nil, -1, keyMemoryLimitInvalid},
		{"plus d'1 Tio", nil, nil, 1<<20 + 1, keyMemoryLimitInvalid},
	}
	for _, c := range cases {
		definition := composeDefinition(remoteID)
		withCommandFields(t, &definition.Units[0], c.command, c.entrypoint, c.memory)
		if got := refusalKey(definition.Complete().Validate()); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	binary := directory.ServiceDefinition{
		MachineID: remoteID, Name: "backup", Nature: directory.NatureInfra, Origin: directory.OriginBinary,
		Units: []directory.UnitDefinition{{Name: "restic", Version: "0.17.1", SystemdUnit: "restic.service"}},
	}
	withCommandFields(t, &binary.Units[0], []string{"serve"}, nil, 0)
	if got := refusalKey(binary.Complete().Validate()); got != keyCommandInvalid {
		t.Errorf("a binary with a command: %q", got)
	}
}

// La limite de mémoire ne dépasse pas la mémoire de la machine : le serveur
// la connaît par le dernier relevé (sampler.Reading.MemTotal).
func TestCheckMemoryLimit_UpToTheMachineMemory(t *testing.T) {
	const twoGiB = 2 << 30
	cases := []struct {
		megabytes int
		ok        bool
	}{
		{16, true},
		{2048, true},
		{2049, false},
		{15, false},
	}
	for _, c := range cases {
		err := checkMemoryLimit(t, c.megabytes, twoGiB)
		if c.ok != (err == nil) {
			t.Errorf("%d MiB on 2 GiB: %v", c.megabytes, err)
		}
		if err != nil && refusalKey(err) != keyMemoryLimitInvalid {
			t.Errorf("%d MiB: key %q", c.megabytes, refusalKey(err))
		}
	}
}

// withDataMounts pose les dossiers de données d'une définition d'unité.
func withDataMounts(t *testing.T, unit *directory.UnitDefinition, mounts ...directory.DataMount) {
	t.Helper()
	unit.DataMounts = mounts
}

// dataMountsOf rend les dossiers d'une unité lue, avec leur Dir figé.
func dataMountsOf(t *testing.T, unit directory.Unit) []directory.DataMount {
	t.Helper()
	return unit.DataMounts
}

// withCommandFields pose command, entrypoint et la limite de mémoire (Mio,
// 0 : aucune) d'une définition d'unité.
func withCommandFields(t *testing.T, unit *directory.UnitDefinition, command, entrypoint []string, memoryLimitMB int) {
	t.Helper()
	unit.Command, unit.Entrypoint, unit.MemoryLimitMB = command, entrypoint, memoryLimitMB
}

func checkMemoryLimit(t *testing.T, megabytes int, machineBytes int64) error {
	t.Helper()
	return directory.CheckMemoryLimit(megabytes, machineBytes)
}

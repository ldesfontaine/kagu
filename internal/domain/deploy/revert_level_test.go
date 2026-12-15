package deploy_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// Le niveau d'un retour par jeton se juge sur ce qu'il exécute (R-D2-13,
// R-GESTE-5). La comparaison lit l'instantané de la version visée et celui
// de la version **active**, et les classe par la différence de
// service.declare (directory.Classify), jamais une seconde.

// whatRunsRelease est une version telle que le test la pose : son rang, son
// état (les mots de deploy.ReleaseState), la déclaration figée. Snapshot,
// quand il n'est pas nil, remplace l'instantané encodé de Declared (un
// instantané illisible).
type whatRunsRelease struct {
	Number   int
	State    string
	Declared directory.ServiceDefinition
	Snapshot []byte
}

// whatRunsChanges compare la version visée (number) à la version active
// (deploy.RevertDefinitions), par directory.Classify.
func whatRunsChanges(t *testing.T, posed []whatRunsRelease, number int) (safe, redefines []directory.Field, err error) {
	t.Helper()
	releases := make([]deploy.Release, 0, len(posed))
	for _, release := range posed {
		snapshot := json.RawMessage(release.Snapshot)
		if snapshot == nil {
			if snapshot, err = json.Marshal(release.Declared); err != nil {
				t.Fatal(err)
			}
		}
		releases = append(releases, deploy.Release{
			ServiceID: "svc", Number: release.Number, State: deploy.ReleaseState(release.State), Snapshot: snapshot,
		})
	}
	running, target, err := deploy.RevertDefinitions(releases, number)
	if err != nil {
		return nil, nil, err
	}
	safe, redefines = directory.Classify(running, target)
	return safe, redefines, nil
}

// whatRunsWithField pose sur l'unité app un champ qui change ce qu'elle
// exécute sans être une image : une commande, un point d'entrée, un fichier
// déclaré.
func whatRunsWithField(t *testing.T, field string, declared directory.ServiceDefinition) directory.ServiceDefinition {
	t.Helper()
	declared.Units = slices.Clone(declared.Units)
	app := &declared.Units[0]
	switch field {
	case "command":
		app.Command = []string{"sh", "-c", "id"}
	case "entrypoint":
		app.Entrypoint = []string{"/bin/sh"}
	case "files":
		app.Files = []directory.FileDefinition{{Name: "php.ini", Path: "/usr/local/etc/php/php.ini", SHA256: "sha256:" + string(slices.Repeat([]byte("c"), 64))}}
	default:
		t.Fatalf("unknown field %s", field)
	}
	return declared
}

// whatRunsDeclared : nextcloud (app) et sa base (db), unités nommées par
// leur identifiant, comme l'annuaire les apparie.
func whatRunsDeclared(appImage, appVersion string) directory.ServiceDefinition {
	return directory.ServiceDefinition{
		MachineID: "remote", Name: "nextcloud", Nature: directory.NatureApplication, Origin: directory.OriginCompose,
		ComposeProject: "nextcloud", EnvironmentID: "env-cloud",
		Units: []directory.UnitDefinition{
			{ID: "u-app", Name: "app", Image: appImage, Version: appVersion, Ports: []string{"8080:80"}, DataMounts: []directory.DataMount{{Name: directory.DataPathMount, Path: "/var/www/html", Dir: "app"}}},
			{ID: "u-db", Name: "db", Image: "postgres", Version: "16.4"},
		},
	}
}

// whatRunsLevel1 dit si un retour classé ainsi resterait au niveau 1 : aucune
// différence de la seconde sorte, et aucune erreur (le doute ferme).
func whatRunsLevel1(redefines []directory.Field, err error) bool {
	return err == nil && len(redefines) == 0
}

func whatRunsNames(fields []directory.Field) []string {
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, field.Name)
	}
	return names
}

// R-D2-13, piège du ticket : après un retour automatique, la dernière version
// est en échec, c'est l'active qui tourne. Le retour se compare à l'active,
// jamais à la dernière ni à la déclaration d'aujourd'hui (qui peut être celle
// de la version en échec). Chaque cas se joue dans les deux ordres de la
// liste : la comparaison ne dépend pas de l'ordre de lecture.
func TestR_D2_13_ARevertIsComparedToTheActiveRelease(t *testing.T) {
	cases := []struct {
		name     string
		releases []whatRunsRelease
		level1   bool
	}{
		{
			// Comparé à la 3 (même dépôt que la 1), il passerait au niveau 1 :
			// c'est le trou que le piège décrit.
			name: "the last failed on the target's repository, the active runs another",
			releases: []whatRunsRelease{
				{Number: 3, State: "failed", Declared: whatRunsDeclared("nextcloud", "30.0.0")},
				{Number: 2, State: "active", Declared: whatRunsDeclared("ghcr.io/x/cloud", "1")},
				{Number: 1, State: "superseded", Declared: whatRunsDeclared("nextcloud", "29.0.4")},
			},
			level1: false,
		},
		{
			name: "the last failed on another repository, the active runs the target's",
			releases: []whatRunsRelease{
				{Number: 3, State: "failed", Declared: whatRunsDeclared("ghcr.io/x/cloud", "1")},
				{Number: 2, State: "active", Declared: whatRunsDeclared("nextcloud", "29.0.5")},
				{Number: 1, State: "superseded", Declared: whatRunsDeclared("nextcloud", "29.0.4")},
			},
			level1: true,
		},
	}
	for _, tc := range cases {
		for _, order := range []string{"newest first", "oldest first"} {
			t.Run(tc.name+", "+order, func(t *testing.T) {
				releases := slices.Clone(tc.releases)
				if order == "oldest first" {
					slices.Reverse(releases)
				}
				_, redefines, err := whatRunsChanges(t, releases, 1)
				if got := whatRunsLevel1(redefines, err); got != tc.level1 {
					t.Fatalf("level 1 = %v, want %v (redefines %v, err %v)", got, tc.level1, whatRunsNames(redefines), err)
				}
			})
		}
	}
}

// R-D2-13 : seules la version et l'empreinte d'une image déjà déclarée (et
// l'écriture du même dépôt) laissent le retour au niveau 1. Un autre dépôt,
// une commande, pre_deploy, first_start, un fichier, un dossier, une unité :
// niveau 2, et la différence nomme le champ.
func TestR_D2_13_OnlyImageVersionsAndDigestsStayAtLevel1(t *testing.T) {
	active := whatRunsDeclared("nextcloud", "29.0.5")
	active.Units[0].Digest = "sha256:" + string(slices.Repeat([]byte("b"), 64))
	targetOf := func(change func(*directory.ServiceDefinition)) directory.ServiceDefinition {
		target := whatRunsDeclared("nextcloud", "29.0.5")
		target.Units[0].Digest = active.Units[0].Digest
		change(&target)
		return target
	}
	judge := func(t *testing.T, target directory.ServiceDefinition) (safe, redefines []directory.Field, err error) {
		t.Helper()
		return whatRunsChanges(t, []whatRunsRelease{
			{Number: 2, State: "active", Declared: active},
			{Number: 1, State: "superseded", Declared: target},
		}, 1)
	}

	safe := map[string]func(*directory.ServiceDefinition){
		"another version": func(d *directory.ServiceDefinition) { d.Units[0].Version = "29.0.4" },
		"another digest": func(d *directory.ServiceDefinition) {
			d.Units[0].Digest = "sha256:" + string(slices.Repeat([]byte("a"), 64))
		},
		"both units' versions":  func(d *directory.ServiceDefinition) { d.Units[0].Version, d.Units[1].Version = "29.0.4", "16.3" },
		"same repository, long": func(d *directory.ServiceDefinition) { d.Units[0].Image = "docker.io/library/nextcloud" },
		"version, digest, long": func(d *directory.ServiceDefinition) {
			d.Units[0].Image, d.Units[0].Version, d.Units[0].Digest = "docker.io/library/nextcloud", "28.0.9", ""
		},
		"exactly the active one": func(*directory.ServiceDefinition) {},
	}
	for name, change := range safe {
		t.Run("level 1: "+name, func(t *testing.T) {
			_, redefines, err := judge(t, targetOf(change))
			if !whatRunsLevel1(redefines, err) {
				t.Fatalf("redefines %v, err %v, want level 1", whatRunsNames(redefines), err)
			}
		})
	}

	redefining := []struct {
		name   string
		field  string
		change func(*directory.ServiceDefinition)
	}{
		{"another repository", "units[app].image", func(d *directory.ServiceDefinition) { d.Units[0].Image = "ghcr.io/x/cloud" }},
		{"another registry", "units[app].image", func(d *directory.ServiceDefinition) { d.Units[0].Image = "ghcr.io/library/nextcloud" }},
		{"another repository, same tag", "units[app].image", func(d *directory.ServiceDefinition) { d.Units[0].Image = "nextcloud-fork" }},
		{"a data folder", "units[app].data_mounts", func(d *directory.ServiceDefinition) {
			d.Units[0].DataMounts = []directory.DataMount{{Name: directory.DataPathMount, Path: "/srv", Dir: "app"}}
		}},
		{"a published port", "units[app].ports", func(d *directory.ServiceDefinition) { d.Units[0].Ports = []string{"0.0.0.0:22:22"} }},
		{"a container name", "units[app].container_name", func(d *directory.ServiceDefinition) { d.Units[0].ContainerName = "other" }},
		{"a unit that comes back", "units[cache].image", func(d *directory.ServiceDefinition) {
			d.Units = append(d.Units, directory.UnitDefinition{ID: "u-cache", Name: "cache", Image: "redis", Version: "7"})
		}},
		{"a unit that goes away", "units[db].image", func(d *directory.ServiceDefinition) { d.Units = d.Units[:1] }},
		{"units in another order", "units", func(d *directory.ServiceDefinition) { d.Units[0], d.Units[1] = d.Units[1], d.Units[0] }},
		{"a version with another repository", "units[app].image", func(d *directory.ServiceDefinition) {
			d.Units[0].Image, d.Units[0].Version = "ghcr.io/x/cloud", "29.0.4"
		}},
	}
	for _, tc := range redefining {
		t.Run("level 2: "+tc.name, func(t *testing.T) {
			_, redefines, err := judge(t, targetOf(tc.change))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(whatRunsNames(redefines), tc.field) {
				t.Fatalf("redefines %v, want %s", whatRunsNames(redefines), tc.field)
			}
		})
	}

	// Une commande, un point d'entrée, un fichier : chacun change ce que le
	// service exécute. pre_deploy et first_start viendront avec T06-20 :
	// Classify juge chaque champ (TestClassify_EveryFieldIsJudged).
	for _, field := range []string{"command", "entrypoint", "files"} {
		t.Run("level 2: "+field, func(t *testing.T) {
			_, redefines, err := judge(t, whatRunsWithField(t, field, targetOf(func(*directory.ServiceDefinition) {})))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(whatRunsNames(redefines), "units[app]."+field) {
				t.Fatalf("redefines %v: a revert that brings %s back stays at level 1", whatRunsNames(redefines), field)
			}
		})
	}
}

// R-D2-13 et piège du ticket : la différence est celle de service.declare,
// appliquée aux deux instantanés, jamais une seconde. Pour un retour qui ne
// diffère que par ses unités, elle rend exactement ce que Classify rend
// (avant : l'active ; après : la visée), dans le même ordre.
func TestR_D2_13_TheDifferenceIsTheOneOfServiceDeclare(t *testing.T) {
	active := whatRunsDeclared("ghcr.io/x/cloud", "1")
	target := whatRunsDeclared("nextcloud", "29.0.4")
	target.Units = append(target.Units, directory.UnitDefinition{ID: "u-cache", Name: "cache", Image: "redis", Version: "7"})

	safe, redefines, err := whatRunsChanges(t, []whatRunsRelease{
		{Number: 2, State: "active", Declared: active},
		{Number: 1, State: "superseded", Declared: target},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	wantSafe, wantRedefines := directory.Classify(active, target)
	if !slices.Equal(safe, wantSafe) || !slices.Equal(redefines, wantRedefines) {
		t.Fatalf("safe %v, redefines %v\nwant safe %v, redefines %v", safe, redefines, wantSafe, wantRedefines)
	}
}

// Négatifs de sécurité : le doute ferme. Sans version active (rien ne
// tourne), une version visée inconnue, un instantané illisible : jamais le
// niveau 1.
func TestR_D2_13_ARevertThatCannotBeComparedNeverStaysAtLevel1(t *testing.T) {
	same := whatRunsDeclared("nextcloud", "29.0.4")
	cases := map[string]struct {
		releases []whatRunsRelease
		number   int
	}{
		"no active release": {releases: []whatRunsRelease{
			{Number: 2, State: "failed", Declared: same},
			{Number: 1, State: "superseded", Declared: same},
		}, number: 1},
		"an unknown target": {releases: []whatRunsRelease{
			{Number: 2, State: "active", Declared: same},
			{Number: 1, State: "superseded", Declared: same},
		}, number: 7},
		"an unreadable target snapshot": {releases: []whatRunsRelease{
			{Number: 2, State: "active", Declared: same},
			{Number: 1, State: "superseded", Snapshot: []byte(`{"units": "not a list"}`)},
		}, number: 1},
		"an unreadable active snapshot": {releases: []whatRunsRelease{
			{Number: 2, State: "active", Snapshot: []byte(`not json`)},
			{Number: 1, State: "superseded", Declared: same},
		}, number: 1},
		"an empty target snapshot": {releases: []whatRunsRelease{
			{Number: 2, State: "active", Declared: same},
			{Number: 1, State: "superseded", Snapshot: []byte(`{}`)},
		}, number: 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, redefines, err := whatRunsChanges(t, tc.releases, tc.number)
			if whatRunsLevel1(redefines, err) {
				t.Fatalf("a revert that cannot be compared stays at level 1 (redefines %v)", whatRunsNames(redefines))
			}
		})
	}
}

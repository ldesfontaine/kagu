package directory_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// filesRefusalKey : la clé d'un refus de l'annuaire. Les clés des fichiers
// sont à fixer (PREP-T06-31.md, P3) : les tests n'exigent que leur famille.
func filesRefusalKey(err error) string {
	key, _ := refusal.KeyOf(err)
	return key
}

func isFileRefusal(err error) bool {
	key := filesRefusalKey(err)
	return strings.HasPrefix(key, "directory.file") || strings.HasPrefix(key, "directory.conf_dir")
}

func manyDeclaredFiles(count, size int) []directory.FileDefinition {
	files := make([]directory.FileDefinition, 0, count)
	for index := range count {
		files = append(files, directory.FileDefinition{Name: "f" + strconv.Itoa(index) + ".conf", Path: "/etc/app/f" + strconv.Itoa(index) + ".conf", Content: strings.Repeat("a", size)})
	}
	return files
}

// R-D4-3 : texte UTF-8 sans caractère nul ; 64 Kio par fichier ; 16 fichiers
// et 256 Kio par service. Chaque dépassement est refusé à l'enregistrement,
// avec une clé de l'annuaire, et rien ne s'écrit. Le test qui ferme T06-31
// côté annuaire.
func TestR_D4_3_FileBoundsAreRefused(t *testing.T) {
	type files struct {
		app, db []directory.FileDefinition
		confDir string
	}
	nginx := directory.FileDefinition{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "events {}\n"}
	accepted := map[string]files{
		"one file":                   {app: []directory.FileDefinition{nginx}},
		"an empty file":              {app: []directory.FileDefinition{{Name: "empty.conf", Path: "/etc/empty.conf"}}},
		"64 KiB exactly":             {app: []directory.FileDefinition{{Name: "big.conf", Path: "/etc/big.conf", Content: strings.Repeat("a", 64<<10)}}},
		"16 files over two units":    {app: manyDeclaredFiles(8, 10), db: manyDeclaredFiles(8, 10)},
		"256 KiB over two units":     {app: manyDeclaredFiles(2, 64<<10), db: manyDeclaredFiles(2, 64<<10)},
		"the same name in two units": {app: []directory.FileDefinition{nginx}, db: []directory.FileDefinition{nginx}},
		"a folder with conf_dir":     {app: []directory.FileDefinition{{Name: "routes/a.yml", Content: "a: 1\n"}}, confDir: "/etc/traefik"},
		"a dollar is text":           {app: []directory.FileDefinition{{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "proxy_set_header Host $host;\n"}}},
		"utf-8 beyond ascii":         {app: []directory.FileDefinition{{Name: "fr.conf", Path: "/etc/fr.conf", Content: "« réglé »\n"}}},
	}
	for name, c := range accepted {
		t.Run("accepted/"+name, func(t *testing.T) {
			definition := composeDefinition(remoteID)
			withDeclaredFiles(&definition.Units[0], c.confDir, c.app...)
			if len(c.db) > 0 {
				withDeclaredFiles(&definition.Units[1], "", c.db...)
			}
			if err := definition.Complete().Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}

	refused := map[string]files{
		"64 KiB and one byte":         {app: []directory.FileDefinition{{Name: "big.conf", Path: "/etc/big.conf", Content: strings.Repeat("a", 64<<10+1)}}},
		"65 KiB":                      {app: []directory.FileDefinition{{Name: "big.conf", Path: "/etc/big.conf", Content: strings.Repeat("a", 65<<10)}}},
		"a seventeenth file":          {app: manyDeclaredFiles(9, 10), db: manyDeclaredFiles(8, 10)},
		"256 KiB and one byte":        {app: append(manyDeclaredFiles(2, 64<<10), directory.FileDefinition{Name: "z.conf", Path: "/etc/z.conf", Content: "a"}), db: manyDeclaredFiles(2, 64<<10)},
		"a nul character":             {app: []directory.FileDefinition{{Name: "a.conf", Path: "/etc/a.conf", Content: "a\x00b"}}},
		"not utf-8":                   {app: []directory.FileDefinition{{Name: "a.conf", Path: "/etc/a.conf", Content: "a\xffb"}}},
		"an empty name":               {app: []directory.FileDefinition{{Path: "/etc/a.conf", Content: "a"}}},
		"a hidden name":               {app: []directory.FileDefinition{{Name: ".htpasswd", Path: "/etc/a", Content: "a"}}},
		"the agent's list":            {app: []directory.FileDefinition{{Name: "." + brand.ID + "-files", Content: "a"}}, confDir: "/etc/x"},
		"a name with dot dot":         {app: []directory.FileDefinition{{Name: "a..conf", Path: "/etc/a", Content: "a"}}},
		"a name that climbs":          {app: []directory.FileDefinition{{Name: "../a.conf", Content: "a"}}, confDir: "/etc/x"},
		"a folder without conf_dir":   {app: []directory.FileDefinition{{Name: "routes/a.yml", Path: "/etc/a.yml", Content: "a"}}},
		"two folder levels":           {app: []directory.FileDefinition{{Name: "routes/a/b.yml", Content: "a"}}, confDir: "/etc/x"},
		"a name of 64 characters":     {app: []directory.FileDefinition{{Name: strings.Repeat("a", 64), Path: "/etc/a", Content: "a"}}},
		"no path without conf_dir":    {app: []directory.FileDefinition{{Name: "a.conf", Content: "a"}}},
		"a path with conf_dir":        {app: []directory.FileDefinition{{Name: "a.conf", Path: "/etc/x/a.conf", Content: "a"}}, confDir: "/etc/x"},
		"a relative path":             {app: []directory.FileDefinition{{Name: "a.conf", Path: "etc/a.conf", Content: "a"}}},
		"the root":                    {app: []directory.FileDefinition{{Name: "a.conf", Path: "/", Content: "a"}}},
		"a path that climbs":          {app: []directory.FileDefinition{{Name: "a.conf", Path: "/etc/../a.conf", Content: "a"}}},
		"a path with a colon":         {app: []directory.FileDefinition{{Name: "a.conf", Path: "/etc/a.conf:rw", Content: "a"}}},
		"conf_dir on the root":        {app: []directory.FileDefinition{{Name: "a.conf", Content: "a"}}, confDir: "/"},
		"conf_dir relative":           {app: []directory.FileDefinition{{Name: "a.conf", Content: "a"}}, confDir: "etc/x"},
		"two files with one name":     {app: []directory.FileDefinition{nginx, {Name: "nginx.conf", Path: "/etc/other", Content: "a"}}},
		"two files on one path":       {app: []directory.FileDefinition{nginx, {Name: "other.conf", Path: nginx.Path, Content: "a"}}},
		"a file and a folder of it":   {app: []directory.FileDefinition{{Name: "routes", Content: "a"}, {Name: "routes/a.yml", Content: "a"}}, confDir: "/etc/x"},
		"a file on its data mount":    {app: []directory.FileDefinition{{Name: "a.conf", Path: "/var/www/html", Content: "a"}}},
		"a file under its data mount": {app: []directory.FileDefinition{{Name: "a.conf", Path: "/var/www/html/config.php", Content: "a"}}},
	}
	for name, c := range refused {
		t.Run("refused/"+name, func(t *testing.T) {
			definition := composeDefinition(remoteID)
			definition.Units[0].DataMounts = []directory.DataMount{{Name: "data", Path: "/var/www/html"}}
			withDeclaredFiles(&definition.Units[0], c.confDir, c.app...)
			if len(c.db) > 0 {
				withDeclaredFiles(&definition.Units[1], "", c.db...)
			}
			b := newBench(t)
			if err := definition.Complete().Validate(); !isFileRefusal(err) {
				t.Fatalf("validate: %v (key %q)", err, filesRefusalKey(err))
			}
			if _, err := b.directory.CreateService(context.Background(), definition); !isFileRefusal(err) {
				t.Fatalf("create: %v", err)
			}
			if services, err := b.db.ListDeclaredServices(context.Background(), directory.Filter{}); err != nil || len(services) != 0 {
				t.Fatalf("a refused service was written: %d %v", len(services), err)
			}
		})
	}
}

// D7 : un service qui n'est pas déployé par Kagu (conteneur seul, binaire)
// n'a pas de fichier déclaré : rien ne le monterait.
func TestR_D4_3_OnlyAComposeServiceHasFiles(t *testing.T) {
	definition := containerDefinition(remoteID, "whoami", "whoami")
	withDeclaredFiles(&definition.Units[0], "", directory.FileDefinition{Name: "a.conf", Path: "/etc/a.conf", Content: "a"})
	if err := definition.Complete().Validate(); !isFileRefusal(err) {
		t.Fatalf("a container service with a file: %v", err)
	}
}

// R-D4-1 : un fichier déclaré a une unité, un nom, un chemin dans le
// conteneur et un contenu ; l'annuaire le garde avec son empreinte, sa
// taille, les noms qu'il cite et sa place. Un remplacement par la
// définition relue le garde tel quel (l'écran et l'API repartent d'elle).
func TestR_D4_1_AFileIsKeptWithItsUnitAndPlace(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	files := []directory.FileDefinition{
		{Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "events {}\n"},
		{Name: "smtp.conf", Path: "/etc/app/smtp.conf", Content: "password = {{kagu:SMTP_PASSWORD}}\nuser = {{kagu:smtp_user}}\nhost = $host\nnot = {{ kagu:X }}\n"},
	}
	withDeclaredFiles(&definition.Units[0], "", files...)
	// Les noms cités sont des variables secrètes déclarées (R-D4-5).
	withCitedSecrets(&definition, citedSecret{Name: "SMTP_PASSWORD", Birth: directory.BirthTyped}, citedSecret{Name: "smtp_user", Birth: directory.BirthTyped})
	created := mustCreate(t, b, definition)

	read, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	confDir, got := declaredFilesOf(read.Units[0])
	if confDir != "" || len(got) != len(files) {
		t.Fatalf("conf_dir %q, files %+v", confDir, got)
	}
	for index, file := range files {
		want := directory.File{Name: file.Name, Path: file.Path, SHA256: testkit.SHA256Hex([]byte(file.Content)), Size: len(file.Content), Position: index}
		if got[index].Name != want.Name || got[index].Path != want.Path || got[index].SHA256 != want.SHA256 || got[index].Size != want.Size || got[index].Position != want.Position {
			t.Errorf("file %d: %+v, want %+v", index, got[index], want)
		}
	}
	// Les noms cités (P8) : {{kagu:NOM}} au motif d'une variable, rien
	// d'autre ; ni $host, ni une forme approchée.
	if !slices.Equal(got[1].Refs, []string{"SMTP_PASSWORD", "smtp_user"}) || len(got[0].Refs) != 0 {
		t.Errorf("refs %v and %v", got[0].Refs, got[1].Refs)
	}
	if _, other := declaredFilesOf(read.Units[1]); len(other) != 0 {
		t.Errorf("db has files %+v", other)
	}

	if _, err := b.directory.UpdateService(ctx, created.ID, read.Definition()); err != nil {
		t.Fatal(err)
	}
	again, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := declaredFilesOf(again.Units[0]); len(kept) != len(files) || kept[1].SHA256 != got[1].SHA256 {
		t.Fatalf("a replacement by the read definition changed the files: %+v", kept)
	}
}

// R-D4-1 : conf_dir et des noms à un étage de dossier se gardent ; un fichier
// retiré de la définition part, un autre reste.
func TestR_D4_1_AConfDirAndItsFilesAreKept(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	definition := composeDefinition(remoteID)
	withDeclaredFiles(&definition.Units[0], "/etc/traefik",
		directory.FileDefinition{Name: "traefik.yml", Content: "entryPoints: {}\n"},
		directory.FileDefinition{Name: "routes/interface.yml", Content: "http: {}\n"})
	created := mustCreate(t, b, definition)
	confDir, got := declaredFilesOf(created.Units[0])
	if confDir != "/etc/traefik" || len(got) != 2 || got[1].Name != "routes/interface.yml" || got[1].Path != "" {
		t.Fatalf("conf_dir %q, files %+v", confDir, got)
	}
	replaced := created.Definition()
	withDeclaredFiles(&replaced.Units[0], "/etc/traefik", directory.FileDefinition{Name: "traefik.yml", Content: "entryPoints: {}\n"})
	updated, err := b.directory.UpdateService(ctx, created.ID, replaced)
	if err != nil {
		t.Fatal(err)
	}
	if _, kept := declaredFilesOf(updated.Units[0]); len(kept) != 1 || kept[0].Name != "traefik.yml" {
		t.Fatalf("files after the removal: %+v", kept)
	}
}

// withDeclaredFiles pose les fichiers d'une définition d'unité et son
// conf_dir.
func withDeclaredFiles(unit *directory.UnitDefinition, confDir string, files ...directory.FileDefinition) {
	unit.Files, unit.ConfDir = files, confDir
}

// declaredFilesOf rend le conf_dir et les fichiers d'une unité lue, dans
// l'ordre de position.
func declaredFilesOf(unit directory.Unit) (string, []directory.File) {
	return unit.ConfDir, unit.Files
}

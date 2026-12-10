package manifest_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/view/manifest"
)

// wikiService : le service compose du banc, et la ligne de son unité app
// après laquelle un champ s'ajoute.
const (
	wikiService  = "svc_00000000000000b1"
	wikiAppLine  = "                ports: [\"8080:3000/tcp\", \"80\"]\n"
	wikiAppIndex = "                "
)

// withWikiAppLines ajoute des lignes à l'unité app de wiki.
func withWikiAppLines(t *testing.T, b *bench, exported string, lines ...string) (string, manifest.Plan) {
	t.Helper()
	added := ""
	for _, line := range lines {
		added += wikiAppIndex + line + "\n"
	}
	text := replaceOnce(t, exported, wikiAppLine, wikiAppLine+added)
	return text, b.plan(t, text, false)
}

// wikiAppFiles lit dans l'annuaire le conf_dir et les fichiers de l'unité
// app de wiki.
func wikiAppFiles(t *testing.T, b *bench) (string, []directory.File) {
	t.Helper()
	for _, unit := range b.serviceByID(t, wikiService).Units {
		if unit.Name == "app" {
			return unit.ConfDir, unit.Files
		}
	}
	t.Fatal("wiki has no app unit")
	return "", nil
}

// flowFile écrit un fichier en une ligne YAML, le contenu entre guillemets.
func flowFile(name, path, content string) string {
	entry := "{name: " + name
	if path != "" {
		entry += ", path: " + path
	}
	return entry + ", content: " + strconv.Quote(content) + "}"
}

// R-D4-1 : un fichier déclaré vit dans l'annuaire, l'export et apply. Posé
// par apply, il se relit dans l'annuaire, l'export le redit, le relire ne
// change rien, un contenu changé est un changement, un fichier d'apply qui
// ne le cite plus le retire.
func TestR_D4_1_ADeclaredFileLivesInDirectoryExportAndApply(t *testing.T) {
	b, exported := seeded(t)
	content := "events {}\nhttp { server { listen 80; } }\n"
	text, plan := withWikiAppLines(t, b, exported, "files: ["+flowFile("nginx.conf", "/etc/nginx/nginx.conf", content)+"]")
	if !plan.Applicable() {
		t.Fatalf("problems %v", problemKeys(plan))
	}
	if applied, _ := b.apply(t, text, false); applied.State != manifest.ApplyApplied {
		t.Fatalf("apply: %+v", applied)
	}
	confDir, files := wikiAppFiles(t, b)
	if confDir != "" || len(files) != 1 || files[0].Name != "nginx.conf" || files[0].Path != "/etc/nginx/nginx.conf" || files[0].SHA256 != testkit.SHA256Hex([]byte(content)) {
		t.Fatalf("conf_dir %q, files %+v", confDir, files)
	}

	again := string(b.export(t))
	for _, want := range []string{"files:", "name: nginx.conf", "path: /etc/nginx/nginx.conf", "listen 80;"} {
		if !strings.Contains(again, want) {
			t.Fatalf("the export lacks %q:\n%s", want, again)
		}
	}
	if plan := b.plan(t, again, false); len(plan.Changes) > 0 {
		t.Fatalf("the export does not read back as a no-op: %v", changeLabels(plan))
	}
	changed := replaceOnce(t, again, "listen 80;", "listen 8080;")
	if plan := b.plan(t, changed, false); len(plan.Changes) != 1 {
		t.Fatalf("a changed content is one change: %v", changeLabels(plan))
	}

	b.apply(t, exported, false)
	if _, files := wikiAppFiles(t, b); len(files) != 0 {
		t.Fatalf("a file of apply without files keeps %+v", files)
	}
}

// R-D4-1 : conf_dir et des noms à un étage de dossier passent par l'export
// et apply de même.
func TestR_D4_1_AConfDirLivesInExportAndApply(t *testing.T) {
	b, exported := seeded(t)
	text, plan := withWikiAppLines(t, b, exported, "conf_dir: /etc/traefik",
		"files: ["+flowFile("traefik.yml", "", "entryPoints: {}\n")+", "+flowFile("routes/interface.yml", "", "http: {}\n")+"]")
	if !plan.Applicable() {
		t.Fatalf("problems %v", problemKeys(plan))
	}
	b.apply(t, text, false)
	confDir, files := wikiAppFiles(t, b)
	if confDir != "/etc/traefik" || len(files) != 2 || files[1].Name != "routes/interface.yml" {
		t.Fatalf("conf_dir %q, files %+v", confDir, files)
	}
	again := string(b.export(t))
	if !strings.Contains(again, "conf_dir: /etc/traefik") {
		t.Fatalf("the export lacks conf_dir:\n%s", again)
	}
	if plan := b.plan(t, again, false); len(plan.Changes) > 0 {
		t.Fatalf("the export does not read back as a no-op: %v", changeLabels(plan))
	}
}

// R-D4-3 par apply : un fichier hors bornes est refusé au plan, avec la clé
// de l'annuaire, et rien ne s'écrit.
func TestR_D4_3_TheApplyRefusesAFileOutOfBounds(t *testing.T) {
	seventeen := make([]string, 0, 17)
	for index := range 17 {
		seventeen = append(seventeen, flowFile("f"+strconv.Itoa(index)+".conf", "/etc/f"+strconv.Itoa(index), "a"))
	}
	for name, field := range map[string]string{
		"65 KiB":             "files: [" + flowFile("big.conf", "/etc/big.conf", strings.Repeat("a", 65<<10)) + "]",
		"a seventeenth file": "files: [" + strings.Join(seventeen, ", ") + "]",
		"a nul character":    "files: [" + flowFile("a.conf", "/etc/a.conf", "a\x00b") + "]",
		"a name that climbs": "files: [" + flowFile("../a.conf", "/etc/a.conf", "a") + "]",
	} {
		t.Run(name, func(t *testing.T) {
			b, exported := seeded(t)
			text, plan := withWikiAppLines(t, b, exported, field)
			if plan.Applicable() || !slices.ContainsFunc(problemKeys(plan), func(key string) bool {
				return strings.HasPrefix(key, "directory.file") || strings.HasPrefix(key, "manifest.")
			}) {
				t.Fatalf("problems %v, changes %v", problemKeys(plan), changeLabels(plan))
			}
			if _, _, err := b.tryApply(text, false); err != manifest.ErrNotApplicable {
				t.Fatalf("apply of a refused plan: %v", err)
			}
		})
	}
}

func fileSecretWarnings(plan manifest.Plan) []manifest.Warning {
	var found []manifest.Warning
	for _, warning := range plan.Warnings {
		if warning.Key == manifest.KeyWarnFileSecret {
			found = append(found, warning)
		}
	}
	return found
}

// R-C1-11 (ARB-19) : un fichier déclaré qui cite {{kagu:…}}, ajouté ou
// changé, fait passer manifest.warn_file_secret en tête du plan, sur le
// service qui le porte. Le même fichier rejoué sans changement ne crie pas.
// Le signal nomme le fichier, jamais son contenu.
func TestR_C1_11_AFileThatCitesASecretRaisesItsSignal(t *testing.T) {
	b, _ := seeded(t)
	// Un fichier ne cite qu'une variable secrète déclarée (R-D4-5).
	b.withVariables(t)
	exported := string(b.export(t))
	content := "password: '{{kagu:DB_PASSWORD}}'\nhost: db\n"
	text, plan := withWikiAppLines(t, b, exported, "files: ["+flowFile("config.yml", "/app/config.yml", content)+"]")
	found := fileSecretWarnings(plan)
	if len(found) != 1 || string(found[0].Kind)+"/"+found[0].Name != "service/docs/production/wiki" {
		t.Fatalf("added: %+v (all: %v)", found, warningLines(plan))
	}
	if !strings.Contains(found[0].Value, "config.yml") || strings.Contains(found[0].Value, "host: db") {
		t.Fatalf("the signal's value %q", found[0].Value)
	}
	if first := plan.Warnings[0]; first.Key == "" {
		t.Fatal("no signal at the head of the plan")
	}

	b.apply(t, text, false)
	again := string(b.export(t))
	if got := fileSecretWarnings(b.plan(t, again, false)); len(got) != 0 {
		t.Fatalf("an unchanged file raises %+v", got)
	}
	changed := replaceOnce(t, again, "host: db", "host: other")
	if got := fileSecretWarnings(b.plan(t, changed, false)); len(got) != 1 {
		t.Fatalf("changed: %+v", got)
	}
}

// Seul {{kagu:NOM}} cite un secret (D4 §5) : $host, ${VAR}, une forme
// approchée ne sonnent pas.
func TestR_C1_11_OnlyAKaguReferenceRaisesTheFileSignal(t *testing.T) {
	for _, content := range []string{
		"proxy_set_header Host $host;\n",
		"password: ${DB_PASSWORD}\n",
		"password: {{ kagu:DB_PASSWORD }}\n",
		"password: {{kagu:}}\n",
		"password: {{kagu:1BAD}}\n",
		"password: {{secret:DB_PASSWORD}}\n",
	} {
		t.Run(content, func(t *testing.T) {
			b, exported := seeded(t)
			_, plan := withWikiAppLines(t, b, exported, "files: ["+flowFile("config.yml", "/app/config.yml", content)+"]")
			if got := fileSecretWarnings(plan); len(got) != 0 {
				t.Fatalf("%q raises %+v", content, got)
			}
		})
	}
}

// Le signal des fichiers passe après celui des commandes (T06-10) et avant
// celui des adresses, dans l'ordre de C1 (W-M8).
func TestR_C1_11_TheFileSecretSignalComesAfterTheCommand(t *testing.T) {
	keys := manifest.WarningKeys()
	file := slices.Index(keys, manifest.KeyWarnFileSecret)
	if file < 0 || file != slices.Index(keys, manifest.KeyWarnCommand)+1 {
		t.Fatalf("order %v", keys)
	}
	// Le signal des adresses naît avec D5 : il viendra après.
	if address := slices.Index(keys, "manifest.warn_address"); address >= 0 && file > address {
		t.Fatalf("order %v", keys)
	}
}

// R-D4-1 : l'export redonne chaque contenu octet pour octet, et relu, ne
// change rien. Un contenu de plusieurs lignes s'écrit en bloc littéral ;
// sinon l'encodeur choisit la forme qui le garde.
func TestR_D4_1_AnExportedContentReadsBackByteForByte(t *testing.T) {
	for name, content := range map[string]string{
		"no final newline":   "worker_processes 1;\nevents {}",
		"leading spaces":     "  indented: true\n    deeper: 1\n",
		"empty":              "",
		"one line":           "true",
		"tabs":               "server {\n\tlisten 80;\n}\n",
		"line separator":     "a\u2028b\n",
		"one separated line": "a\u2028b",
		"next line":          "a\u0085b\nc\n",
		"paragraph":          "a\u2029b",
		"carriage returns":   "a\r\nb\r\n",
		"trailing spaces":    "key: value  \nnext\n",
		"blank lines kept":   "\n\nfirst\n\n\n",
		"a quote and a hash": "# comment\nname: \"x\" # y\n",
	} {
		t.Run(name, func(t *testing.T) {
			b, exported := seeded(t)
			text, plan := withWikiAppLines(t, b, exported, "files: ["+flowFile("app.conf", "/etc/app.conf", content)+"]")
			if !plan.Applicable() {
				t.Fatalf("problems %v", problemKeys(plan))
			}
			b.apply(t, text, false)
			if _, files := wikiAppFiles(t, b); len(files) != 1 || files[0].Content != content {
				t.Fatalf("kept %+v", files)
			}

			again := b.export(t)
			read, problems := manifest.Parse(again)
			if len(problems) > 0 {
				t.Fatalf("problems %+v:\n%s", problems, again)
			}
			if got := readWikiAppFiles(t, read); len(got) != 1 || got[0].Content != content {
				t.Fatalf("read back %+v:\n%s", got, again)
			}
			if plan := b.plan(t, string(again), false); len(plan.Changes) > 0 {
				t.Fatalf("the export does not read back as a no-op: %v", changeLabels(plan))
			}
		})
	}
}

// Un contenu de plusieurs lignes, sans piège, se lit dans l'export tel
// qu'il s'écrit : en bloc littéral.
func TestR_D4_1_AMultilineContentIsExportedAsALiteralBlock(t *testing.T) {
	b, exported := seeded(t)
	text, _ := withWikiAppLines(t, b, exported, "files: ["+flowFile("nginx.conf", "/etc/nginx/nginx.conf", "events {}\nhttp {}\n")+"]")
	b.apply(t, text, false)
	want := "content: |\n" + wikiAppIndex + "      events {}\n" + wikiAppIndex + "      http {}\n"
	if again := string(b.export(t)); !strings.Contains(again, want) {
		t.Fatalf("the export lacks %q:\n%s", want, again)
	}
}

func readWikiAppFiles(t *testing.T, file manifest.File) []directory.FileDefinition {
	t.Helper()
	services := file.Services
	for _, project := range file.Projects {
		for _, environment := range project.Environments {
			services = append(services, environment.Services...)
		}
	}
	for _, service := range services {
		if service.Name != "wiki" {
			continue
		}
		for _, unit := range service.Units {
			if unit.Name == "app" {
				return unit.Files
			}
		}
	}
	t.Fatal("wiki has no app unit")
	return nil
}

// U+2028 n'est pas une fin de ligne pour tout lecteur YAML : l'export
// l'écrit échappé, entre guillemets doubles, jamais dans un bloc.
func TestR_D4_1_ALineSeparatorIsExportedEscaped(t *testing.T) {
	b, exported := seeded(t)
	text, _ := withWikiAppLines(t, b, exported, "files: ["+flowFile("app.conf", "/etc/app.conf", "a\u2028b\n")+"]")
	b.apply(t, text, false)
	if again := string(b.export(t)); !strings.Contains(again, `content: "a\Lb\n"`) {
		t.Fatalf("the export does not escape U+2028:\n%s", again)
	}
}

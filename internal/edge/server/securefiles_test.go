package server

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sampleTree is a made-up tree: only example data, never the real list.
var sampleTree = map[string]string{
	"app/vault/seal.go":         "package vault\n",
	"app/vault/seal_test.go":    "package vault\n",
	"app/view/page.go":          "package view\n",
	"front/auth/login.tsx":      "export {}\n",
	"front/auth/login.test.tsx": "export {}\n",
	"front/util/format.ts":      "export {}\n",
	"front/util/format.test.ts": "export {}\n",
	"docs/notes.md":             "notes\n",
}

const sampleList = `# example list
app/vault/.*\.go
front/auth/.*\.tsx
front/util/format\.ts
gone/nothing\.go
`

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{
		"-c", "user.name=test", "-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false",
	}, args...)...)
	command.Dir = dir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func writeSample(t *testing.T, dir, path, content string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeRepo builds the sample tree on branch "base", then switches to a work
// branch where change edits the tree before it is committed.
func fakeRepo(t *testing.T, change func(dir string)) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "base")
	for path, content := range sampleTree {
		writeSample(t, dir, path, content)
	}
	writeSample(t, dir, "list.txt", sampleList)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	gitIn(t, dir, "checkout", "-q", "-b", "work")
	change(dir)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "work", "--allow-empty")
	return dir
}

// runArbiter plays the script in the fake repo; it returns stdout and the exit code.
func runArbiter(t *testing.T, dir, listPath string) (string, int) {
	t.Helper()
	script, err := filepath.Abs(filepath.Join(moduleRoot(), "scripts", "securite-fichiers.py"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("python3", "-I", script, "--base", "base", "--list", listPath)
	command.Dir = dir
	output, err := command.Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(output), 0
	case errors.As(err, &exit):
		return string(output), exit.ExitCode()
	default:
		t.Fatal(err)
		return "", -1
	}
}

func TestR_SECULISTE_3_TheArbiterReadsTheDiffAndAnswersByExitCode(t *testing.T) {
	cases := []struct {
		name     string
		change   func(dir string)
		exit     int
		contains []string
		absent   []string
	}{
		{
			name:     "a listed file is touched",
			change:   func(dir string) { writeSample(t, dir, "app/vault/seal.go", "package vault // x\n") },
			exit:     3,
			contains: []string{"app/vault/seal.go  <-  app/vault/.*\\.go", "arbitre : oui"},
		},
		{
			name:     "the test of a listed file counts as that file",
			change:   func(dir string) { writeSample(t, dir, "front/util/format.test.ts", "export {} // x\n") },
			exit:     3,
			contains: []string{"front/util/format.test.ts  <-  front/util/format\\.ts", "arbitre : oui"},
		},
		{
			name:     "a Go test counts as the file it tests",
			change:   func(dir string) { writeSample(t, dir, "app/vault/seal_test.go", "package vault // x\n") },
			exit:     3,
			contains: []string{"app/vault/seal_test.go  <-  app/vault/.*\\.go"},
		},
		{
			name:     "a tsx test counts as the file it tests",
			change:   func(dir string) { writeSample(t, dir, "front/auth/login.test.tsx", "export {} // x\n") },
			exit:     3,
			contains: []string{"front/auth/login.test.tsx"},
		},
		{
			name: "a listed file moved away is still caught under its old name",
			change: func(dir string) {
				if err := os.MkdirAll(filepath.Join(dir, "elsewhere"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(dir, "app/vault/seal.go"), filepath.Join(dir, "elsewhere/seal.go")); err != nil {
					t.Fatal(err)
				}
			},
			exit:     3,
			contains: []string{"app/vault/seal.go  <-"},
		},
		{
			name: "only unlisted files are touched",
			change: func(dir string) {
				writeSample(t, dir, "app/view/page.go", "package view // x\n")
				writeSample(t, dir, "docs/notes.md", "notes x\n")
			},
			exit:     0,
			contains: []string{"arbitre : non"},
			absent:   []string{"<-", "arbitre : oui"},
		},
		{
			name:     "a file only partly matching the pattern is not caught",
			change:   func(dir string) { writeSample(t, dir, "front/util/format.tsx", "export {}\n") },
			exit:     0,
			contains: []string{"arbitre : non"},
		},
		{
			name:     "nothing changed",
			change:   func(dir string) {},
			exit:     0,
			contains: []string{"arbitre : non"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeRepo(t, c.change)
			output, exit := runArbiter(t, dir, "list.txt")
			if exit != c.exit {
				t.Fatalf("exit %d, want %d\n%s", exit, c.exit, output)
			}
			for _, want := range c.contains {
				if !strings.Contains(output, want) {
					t.Errorf("output lacks %q:\n%s", want, output)
				}
			}
			for _, unwanted := range c.absent {
				if strings.Contains(output, unwanted) {
					t.Errorf("output has %q:\n%s", unwanted, output)
				}
			}
		})
	}
}

func TestR_SECULISTE_3_ADeadLineIsReported(t *testing.T) {
	dir := fakeRepo(t, func(dir string) { writeSample(t, dir, "docs/notes.md", "notes x\n") })
	output, exit := runArbiter(t, dir, "list.txt")
	if exit != 0 {
		t.Fatalf("exit %d, want 0\n%s", exit, output)
	}
	if !strings.Contains(output, "ligne morte : list.txt:5 gone/nothing\\.go") {
		t.Errorf("dead line not reported:\n%s", output)
	}
	// Les trois autres lignes attrapent un fichier : une seule est morte.
	if strings.Count(output, "ligne morte") != 1 {
		t.Errorf("want exactly one dead line:\n%s", output)
	}
}

func TestR_SECULISTE_3_AnUnreadableListFailsClosedWithoutAnswer(t *testing.T) {
	dir := fakeRepo(t, func(dir string) { writeSample(t, dir, "app/vault/seal.go", "package vault // x\n") })
	writeSample(t, dir, "broken.txt", "app/(unclosed\n")

	for _, list := range []string{"broken.txt", "missing.txt"} {
		output, exit := runArbiter(t, dir, list)
		if exit != 2 {
			t.Errorf("%s: exit %d, want 2\n%s", list, exit, output)
		}
		if strings.Contains(output, "arbitre :") {
			t.Errorf("%s: an answer was given:\n%s", list, output)
		}
	}
}

// contentList is a made-up list with one content rule, like the migrations'.
const contentList = `migrations/.*\.sql :: \b(agents|agents_[a-z]+)\b
ghost/.*\.sql :: \bagents\b
`

func TestR_SECULISTE_5_AContentRuleCatchesOnlyTheFilesThatNameTheTable(t *testing.T) {
	setup := func(dir string) {
		writeSample(t, dir, "migrations/001_first.sql", "CREATE TABLE agents (id INTEGER);\n")
		writeSample(t, dir, "migrations/002_second.sql", "CREATE TABLE service_units (id INTEGER);\n")
		writeSample(t, dir, "migrations/003_third.sql", "ALTER TABLE agents_new ADD x;\n")
		writeSample(t, dir, "list.txt", contentList)
	}
	cases := []struct {
		name     string
		change   func(dir string)
		exit     int
		contains []string
		absent   []string
	}{
		{
			name: "a migration that names the table is caught",
			change: func(dir string) {
				setup(dir)
				writeSample(t, dir, "migrations/001_first.sql", "CREATE TABLE agents (id INTEGER, x TEXT);\n")
			},
			exit:     3,
			contains: []string{"migrations/001_first.sql  <-  migrations/.*\\.sql :: ", "arbitre : oui"},
		},
		{
			name: "a migration that names only another table is not caught",
			change: func(dir string) {
				setup(dir)
				writeSample(t, dir, "migrations/002_second.sql", "CREATE TABLE service_units (id INTEGER, x TEXT);\n")
			},
			exit:     0,
			contains: []string{"arbitre : non"},
			absent:   []string{"002_second"},
		},
		{
			name: "the same change touching both is caught for the first only",
			change: func(dir string) {
				setup(dir)
				writeSample(t, dir, "migrations/002_second.sql", "service_units x\n")
				writeSample(t, dir, "migrations/003_third.sql", "ALTER TABLE agents_new ADD y;\n")
			},
			exit:     3,
			contains: []string{"migrations/003_third.sql  <-"},
			absent:   []string{"002_second"},
		},
		{
			name: "a deleted migration is read in the base version",
			change: func(dir string) {
				setup(dir)
				if err := os.Remove(filepath.Join(dir, "migrations/001_first.sql")); err != nil {
					t.Fatal(err)
				}
			},
			exit:     3,
			contains: []string{"migrations/001_first.sql  <-"},
		},
		{
			name: "a migration that drops the watched term is caught through the base version",
			change: func(dir string) {
				setup(dir)
				writeSample(t, dir, "migrations/001_first.sql", "CREATE TABLE x;\n")
			},
			exit:     3,
			contains: []string{"migrations/001_first.sql  <-", "arbitre : oui"},
		},
		{
			name: "a deleted migration that never named the table is not caught",
			change: func(dir string) {
				setup(dir)
				if err := os.Remove(filepath.Join(dir, "migrations/002_second.sql")); err != nil {
					t.Fatal(err)
				}
			},
			exit:     0,
			contains: []string{"arbitre : non"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			// The base commit must hold the migrations and the list: build it by hand.
			gitIn(t, dir, "init", "-q", "-b", "base")
			setup(dir)
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-q", "-m", "base")
			gitIn(t, dir, "checkout", "-q", "-b", "work")
			c.change(dir)
			gitIn(t, dir, "add", "-A")
			gitIn(t, dir, "commit", "-q", "-m", "work", "--allow-empty")
			output, exit := runArbiter(t, dir, "list.txt")
			if exit != c.exit {
				t.Fatalf("exit %d, want %d\n%s", exit, c.exit, output)
			}
			for _, want := range c.contains {
				if !strings.Contains(output, want) {
					t.Errorf("output lacks %q:\n%s", want, output)
				}
			}
			for _, unwanted := range c.absent {
				if strings.Contains(output, unwanted) {
					t.Errorf("output has %q:\n%s", unwanted, output)
				}
			}
		})
	}
}

func TestR_SECULISTE_5_AContentLineWhosePathCatchesNothingIsDead(t *testing.T) {
	dir := fakeRepo(t, func(dir string) {
		writeSample(t, dir, "migrations/001_first.sql", "agents\n")
		writeSample(t, dir, "list.txt", contentList)
	})
	output, exit := runArbiter(t, dir, "list.txt")
	if exit != 3 {
		t.Fatalf("exit %d, want 3\n%s", exit, output)
	}
	if !strings.Contains(output, "ligne morte : list.txt:2 ghost/.*\\.sql :: ") {
		t.Errorf("dead content line not reported:\n%s", output)
	}
	if strings.Count(output, "ligne morte") != 1 {
		t.Errorf("want exactly one dead line:\n%s", output)
	}
}

func TestR_SECULISTE_5_AnInvalidContentPatternFailsClosedWithoutAnswer(t *testing.T) {
	dir := fakeRepo(t, func(dir string) { writeSample(t, dir, "app/vault/seal.go", "package vault // x\n") })
	writeSample(t, dir, "broken.txt", "app/vault/.*\\.go :: (unclosed\n")
	output, exit := runArbiter(t, dir, "broken.txt")
	if exit != 2 || strings.Contains(output, "arbitre :") {
		t.Errorf("exit %d, want 2 without answer:\n%s", exit, output)
	}
}

// realList is the arbiter's list, kept outside the repository (docs/projet/12-methode.md).
const realList = "/home/orca/etudes/securite-fichiers.txt"

// Les fichiers de jetons nommés avec un suffixe (api_token_reach_test.go…)
// sont tous attrapés : le motif du serveur couvre la famille, pas une liste.
func TestR_SECULISTE_3_TheRealListCatchesEveryTokenFileOfTheServer(t *testing.T) {
	if _, err := os.Stat(realList); err != nil {
		t.Skipf("list not on this machine: %v", err)
	}
	const serverDir = "internal/edge/server/"
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var tokenFiles []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "api_token") || strings.HasPrefix(name, "api_actions") || strings.HasPrefix(name, "api_verb_requests") {
			tokenFiles = append(tokenFiles, serverDir+name)
		}
	}
	for _, named := range []string{
		"api_token_environments_test.go", "api_token_reach_test.go",
		"api_token_revert_test.go", "api_tokens_contract_test.go",
	} {
		if !contains(tokenFiles, serverDir+named) {
			t.Fatalf("%s is not in the directory", named)
		}
	}
	for _, file := range tokenFiles {
		dir := fakeRepo(t, func(dir string) { writeSample(t, dir, file, "package server // x\n") })
		output, exit := runArbiter(t, dir, realList)
		if exit != 3 || !strings.Contains(output, file+"  <-") {
			t.Errorf("%s not caught (exit %d):\n%s", file, exit, output)
		}
	}
}

func TestR_SECULISTE_3_TheRealListDoesNotCatchANeighbourOfTheTokenFiles(t *testing.T) {
	if _, err := os.Stat(realList); err != nil {
		t.Skipf("list not on this machine: %v", err)
	}
	dir := fakeRepo(t, func(dir string) {
		writeSample(t, dir, "internal/edge/server/api_audit.go", "package server // x\n")
		writeSample(t, dir, "internal/edge/server/api_catalog_test.go", "package server // x\n")
	})
	output, _ := runArbiter(t, dir, realList)
	for _, neighbour := range []string{"api_audit.go  <-", "api_catalog_test.go  <-"} {
		if strings.Contains(output, neighbour) {
			t.Errorf("%s caught:\n%s", neighbour, output)
		}
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Les gardes de T07-01 (B-10, critère 9 d'E2) : le même geste, une seule
// maison. Elles lisent le source, comme les TestOneDefinition_* d'à côté.

const (
	hostconnDir   = "internal/fact/hostconn/"
	proxyModelDir = "internal/domain/proxymodel/"
)

// Les tables de ports de /proc/net : tcp, tcp6, udp, udp6. /proc/net/dev (les
// débits, internal/kit/sampler/proc.go) n'est pas une table de ports : il
// reste où il est. Le motif est écrit en deux morceaux pour que ce fichier ne
// se cite pas lui-même.
var portTables = regexp.MustCompile(`proc/` + `net/(tcp|tcp6|udp|udp6)\b`)

// portReaders relève ce qui lit les ports à l'écoute à la main : un chemin de
// table de /proc/net, le champ ProcNet de hostconn.Source, ou une commande
// qui les liste (`ss`, `netstat`, `lsof`) : « setup lit hostconn, qui dit le
// compte, jamais ss -ltnp » (Q-T07-11-1).
func portReaders(fileSet *token.FileSet, file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.BasicLit:
			if typed.Kind == token.STRING && portTables.MatchString(typed.Value) {
				found = append(found, fileSet.Position(typed.Pos()).String()+": a port table of /proc")
			}
		case *ast.SelectorExpr:
			if typed.Sel.Name == "ProcNet" {
				found = append(found, fileSet.Position(typed.Pos()).String()+": hostconn.Source.ProcNet")
			}
		case *ast.CallExpr:
			if name := calledName(typed); name == "Command" || name == "CommandContext" {
				for _, arg := range typed.Args {
					if literal, ok := arg.(*ast.BasicLit); ok && literal.Kind == token.STRING {
						switch strings.Trim(literal.Value, "`\"") {
						case "ss", "netstat", "lsof":
							found = append(found, fileSet.Position(typed.Pos()).String()+": a command that lists the ports")
						}
					}
				}
			}
		}
		return true
	})
	return found
}

// Critère 9 d'E2, rempli à T07-01 : seul `hostconn` lit les tables de ports
// de /proc/net ; l'agent (internal/edge/agent/connections.go) l'appelle, et
// `setup` aussi. Ni un second lecteur, ni `ss -ltnp`. Les fichiers de test
// comptent : un banc qui fabrique sa propre table s'écrit par hostconn.
func TestOneDefinition_PortsAreReadByHostconnOnly(t *testing.T) {
	forEachGoFile(t, moduleRoot(), true, func(path string, fileSet *token.FileSet, file *ast.File) {
		relative := filepath.ToSlash(strings.TrimPrefix(path, moduleRoot()+string(filepath.Separator)))
		if strings.HasPrefix(relative, hostconnDir) {
			return
		}
		for _, found := range portReaders(fileSet, file) {
			t.Errorf("%s: seul %s lit les ports à l'écoute", found, hostconnDir)
		}
	})
}

// Le témoin : la garde voit chaque forme du défaut, et ne voit pas
// /proc/net/dev.
func TestOneDefinition_PortsAreReadByHostconnOnly_SeesEachFault(t *testing.T) {
	read := func(body string) []string {
		fileSet := token.NewFileSet()
		file, err := parser.ParseFile(fileSet, "second_reader.go", "package p\nimport (\"os\"; \"os/exec\")\nfunc f() { "+body+" }\n", 0)
		if err != nil {
			t.Fatal(err)
		}
		return portReaders(fileSet, file)
	}
	proc := "/proc/" + "net/"
	faults := map[string]string{
		"tcp":     `os.ReadFile("` + proc + `tcp")`,
		"tcp6":    `os.Open("` + proc + `tcp6")`,
		"udp":     `os.Open("` + proc + `udp")`,
		"udp6":    "os.Open(`" + proc + "udp6`)",
		"ss":      `exec.Command("ss", "-ltnp")`,
		"netstat": `exec.CommandContext(nil, "netstat", "-ltn")`,
		"procnet": `_ = source.ProcNet`,
	}
	for name, body := range faults {
		if len(read(body)) != 1 {
			t.Errorf("%s: the guard does not see %q", name, body)
		}
	}
	if found := read(`os.ReadFile("` + proc + `dev")`); len(found) != 0 {
		t.Errorf("the throughput table is not a port table: %v", found)
	}
}

// R-D5-14 : le modèle du proxy est défini une fois, avec sa version et son
// empreinte, dans le dossier du modèle ; D6 le liste sans le redéfinir. Aucun
// autre fichier du source ne porte une référence d'image Traefik épinglée.
// (Les noms « traefik » de la catégorie web et de la proposition d'image ne
// sont pas des références.)
var pinnedTraefik = regexp.MustCompile(`(?i)traefik[:@](v?[0-9]|sha256)`)

func TestR_D5_14_TheProxyModelIsDefinedOnce(t *testing.T) {
	root := moduleRoot()
	for _, top := range []string{"internal", "cmd", "scripts", "migrations"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			relative := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
			if strings.HasPrefix(relative, proxyModelDir) || strings.HasSuffix(relative, "_test.go") || strings.Contains(relative, "/testdata/") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if found := pinnedTraefik.Find(raw); found != nil {
				t.Errorf("%s: a pinned Traefik image outside %s (%q): the proxy model is defined once", relative, proxyModelDir, found)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

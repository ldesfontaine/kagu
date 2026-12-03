package directory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Second piège du ticket : écrire un moteur de verdict. Les fichiers du
// verdict (address*.go) ne composent rien eux-mêmes : la ligne Certificat est
// tlsinspect.Inspect, la ligne Réponse probe.Checker.Check. Garde posée avant
// le code, sur le patron de TestOneDefinition_* (internal/edge/server).
func TestR_ADR_4_TheVerdictWritesNoEngineOfItsOwn(t *testing.T) {
	files, err := filepath.Glob("address*.go")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			sources = append(sources, file)
		}
	}
	if len(sources) == 0 {
		t.Fatal("PREP T07-04 : aucun address*.go dans internal/domain/directory (le verdict d'adresse)")
	}
	forbidden := []string{"tls.Client(", "tls.Dial(", "net.Dial", "net.Dialer", "&http.Transport{", "http.Client{", "InsecureSkipVerify", "egress.Dial("}
	required := []string{"tlsinspect.Inspect", ".Check("}
	var joined strings.Builder
	for _, file := range sources {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		joined.Write(source)
		for _, pattern := range forbidden {
			if strings.Contains(string(source), pattern) {
				t.Errorf("%s contient %q : le verdict réutilise tlsinspect.Inspect et probe.Checker.Check, il ne réécrit pas un moteur", file, pattern)
			}
		}
	}
	for _, pattern := range required {
		if !strings.Contains(joined.String(), pattern) {
			t.Errorf("aucun address*.go n'appelle %q : la ligne du verdict n'a pas son moteur", pattern)
		}
	}
}

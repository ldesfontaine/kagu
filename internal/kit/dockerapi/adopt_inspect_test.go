package dockerapi

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// T06-14 : la prise en main lit, de l'inspection, la source de chaque
// montage et ce qui motive un refus (CapAdd, Devices) ; le conteneur relu se
// réécrit en JSON pour que le test compile sans les champs. L'environnement,
// lui, ne se lit toujours pas par Inspect : environment.go ne change pas.
func TestInspect_ReadsMountSourcesAndHostPrivileges(t *testing.T) {
	raw, err := os.ReadFile("testdata/inspect_adopt.json")
	if err != nil {
		t.Fatal(err)
	}
	var inspected Container
	if err := json.Unmarshal(raw, &inspected); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(inspected)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	var missing []string
	for _, want := range []string{
		`"Source":"/opt/wiki/data"`,
		`"Source":"/var/lib/docker/volumes/wiki_db/_data"`,
		`"CapAdd":["NET_ADMIN"]`,
		`"PathOnHost":"/dev/fuse"`,
	} {
		if !strings.Contains(text, want) {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		t.Errorf("the inspected container lacks %v:\n%s", missing, text)
	}
	// Garde : ni nom ni valeur de l'environnement ne passe par Container.
	for _, leaked := range []string{"temoin-inspect-7Qx2", "DB_PASSWORD"} {
		if strings.Contains(text, leaked) {
			t.Errorf("Container carries %q from the environment:\n%s", leaked, text)
		}
	}
}

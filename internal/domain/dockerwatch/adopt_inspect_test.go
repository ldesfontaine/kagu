package dockerwatch

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
)

// inspectedForAdoption lit le conteneur inspecté que partagent les tests de
// dockerapi et de ce paquet : un montage de dossier, un volume nommé, un
// cap_add, un périphérique, et un secret dans l'environnement.
func inspectedForAdoption(t *testing.T) dockerapi.Container {
	t.Helper()
	raw, err := os.ReadFile("../../kit/dockerapi/testdata/inspect_adopt.json")
	if err != nil {
		t.Fatal(err)
	}
	var inspected dockerapi.Container
	if err := json.Unmarshal(raw, &inspected); err != nil {
		t.Fatal(err)
	}
	return inspected
}

// observedMount est la forme proposée d'un montage dans le relevé
// (ARB-77, P2) : le type, le nom d'un volume, la source sur la
// machine et le chemin dans le conteneur.
type observedMount struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

// R-MODE-5 : l'agent rapporte chaque montage, sa source et son chemin, et ce
// qui ferme la prise en main (cap_add, devices). Le conteneur observé se lit
// en JSON, la forme qui part au serveur ; le test compile sans les champs.
func TestR_MODE_5_TheInventoryCarriesEachMountAndThePrivileges(t *testing.T) {
	observed := toContainer(inspectedForAdoption(t))
	encoded, err := json.Marshal(observed)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Mounts  []observedMount `json:"mounts"`
		CapAdd  []string        `json:"cap_add"`
		Devices []string        `json:"devices"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	want := []observedMount{
		{Type: "bind", Source: "/opt/wiki/data", Destination: "/var/www/html/data"},
		{Type: "volume", Name: "wiki_db", Source: "/var/lib/docker/volumes/wiki_db/_data", Destination: "/var/lib/mysql"},
	}
	if !slices.Equal(wire.Mounts, want) {
		t.Errorf("mounts %+v, want %+v\n%s", wire.Mounts, want, encoded)
	}
	if !slices.Equal(wire.CapAdd, []string{"NET_ADMIN"}) {
		t.Errorf("cap_add %v", wire.CapAdd)
	}
	if !slices.Equal(wire.Devices, []string{"/dev/fuse"}) {
		t.Errorf("devices %v", wire.Devices)
	}
	// Ce qui ne change pas : la valeur de l'environnement ne quitte jamais la
	// machine, ni son nom (environment.go).
	for _, leaked := range []string{"temoin-inspect-7Qx2", "DB_PASSWORD"} {
		if strings.Contains(string(encoded), leaked) {
			t.Errorf("the observed container carries %q:\n%s", leaked, encoded)
		}
	}
}

// Garde : l'inventaire des volumes (sauvegarde restic.docker) ne compte
// toujours que les volumes nommés ; un dossier de l'hôte n'en est pas un.
func TestMountedVolumes_StillOnlyTheNamedVolumes(t *testing.T) {
	if got := mountedVolumes(inspectedForAdoption(t)); !slices.Equal(got, []string{"wiki_db"}) {
		t.Errorf("mounted volumes %v", got)
	}
}

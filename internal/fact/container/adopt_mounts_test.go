package container

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// T06-14 : le relevé d'un conteneur gagne ses montages (source et chemin),
// cap_add et devices (P2). Les noms du .env ne sont jamais relevés (ARB-77,
// P1 et P3) : un agent qui en glisserait est ignoré. Le rapport est écrit en
// JSON, la forme qu'envoie l'agent.

const adoptWitness = "temoin-env-9Kp"

// adoptReport rend un rapport à un conteneur : ce qu'un agent sain enverrait,
// plus ce qu'un agent hostile ou cassé glisserait à côté.
func adoptReport(t *testing.T, now time.Time) Report {
	t.Helper()
	observed := Observed{
		ContainerID: strings.Repeat("a", 64), Name: "app", Group: "wiki", ComposeService: "app", ComposeDir: "/opt/wiki",
		Image: "ghcr.io/requarks/wiki:2.5", State: StateRunning, CreatedAt: now.Add(-time.Hour),
	}
	encoded, err := json.Marshal(observed)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	fields["mounts"] = []map[string]string{
		{"type": "bind", "source": "/opt/wiki/data", "destination": "/var/www/html/data"},
		{"type": "volume", "name": "wiki_db", "source": "/var/lib/docker/volumes/wiki_db/_data", "destination": "/var/lib/mysql"},
		{"type": "bind", "source": "/opt/wiki/config.yml", "destination": "/app/config.yml", "nature": "file"},
		// Hors bornes : écartés un par un, le conteneur reste.
		{"type": "bind", "source": "relative/data", "destination": "/data"},
		{"type": "bind", "source": "/opt/wiki/x\ninjected", "destination": "/x"},
		{"type": "bind", "source": "/opt/wiki/y", "destination": ""},
		{"type": "bind", "source": "/" + strings.Repeat("p", MaxPathLength), "destination": "/long"},
		{"type": "bind", "source": "/opt/wiki/z", "destination": "/z", "nature": "fifo"},
		{"type": "volume", "name": "wiki_z", "source": "/var/lib/docker/volumes/wiki_z/_data", "destination": "/z", "nature": "file"},
	}
	fields["cap_add"] = []string{"NET_ADMIN"}
	fields["devices"] = []string{"/dev/fuse"}
	// Un agent hostile ou d'une autre version glisse des noms, dont un qui
	// porte sa valeur : le relevé ne les connaît pas.
	fields["env_names"] = []string{"APP_URL", "DB_PASSWORD=" + adoptWitness}
	rawContainer, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	raw := `{"engine":{"present":true},"complete":true,"inventory":[` + string(rawContainer) + `]}`
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

// R-MODE-5 : le serveur garde du relevé chaque montage dans ses bornes ; un
// montage hors bornes est écarté seul, et les noms du .env ne passent jamais
// par le relevé.
func TestValidate_KeepsTheMountsAndEnvNamesWithinTheirBounds(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	kept, _, err := validate(adoptReport(t, now), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept.Inventory) != 1 {
		t.Fatalf("one faulty mount must not cost the container: %+v", kept.Inventory)
	}
	encoded, err := json.Marshal(kept.Inventory[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), adoptWitness) {
		t.Fatalf("a value slipped into a name reaches the server:\n%s", encoded)
	}
	var wire struct {
		Mounts []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
			Nature      string `json:"nature"`
		} `json:"mounts"`
		CapAdd  []string `json:"cap_add"`
		Devices []string `json:"devices"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, mount := range wire.Mounts {
		sources = append(sources, strings.TrimSpace(mount.Source+" -> "+mount.Destination+" "+mount.Nature))
	}
	wantSources := []string{
		"/opt/wiki/data -> /var/www/html/data", "/var/lib/docker/volumes/wiki_db/_data -> /var/lib/mysql",
		"/opt/wiki/config.yml -> /app/config.yml file",
	}
	if !slices.Equal(sources, wantSources) {
		t.Errorf("mounts kept %v, want %v", sources, wantSources)
	}
	if !slices.Equal(wire.CapAdd, []string{"NET_ADMIN"}) || !slices.Equal(wire.Devices, []string{"/dev/fuse"}) {
		t.Errorf("cap_add %v devices %v", wire.CapAdd, wire.Devices)
	}
	if strings.Contains(string(encoded), "env_names") || strings.Contains(string(encoded), "APP_URL") {
		t.Errorf("env names reach the inventory:\n%s", encoded)
	}
}

package deploy_test

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Le doré d'agentwire que le serveur doit rendre de wiki() : les valeurs de
// testdata/compose/mounts/two.json.
var twoMountsGolden = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "mounts", "two.yml")

// wiki : un service d'avant dont l'unité app a reçu un second dossier.
func wiki(t *testing.T) directory.Service {
	t.Helper()
	service := directory.Service{
		ID: "svc_1", MachineID: "m1", Name: "wiki", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "wiki",
		Mode: directory.ModeManaged, Life: directory.LifeRunning, Folder: "wiki",
		Units: []directory.Unit{
			{ID: appUnitID, ServiceID: "svc_1", Name: "app", Kind: directory.UnitContainer, Image: "ghcr.io/example/wiki", Version: "2.4.1", Ports: []string{"8080:3000/tcp"}},
			{ID: dbUnitID, ServiceID: "svc_1", Name: "db", Kind: directory.UnitContainer, Image: "postgres", Version: "16.4"},
		},
	}
	service.Units[0].DataMounts = []directory.DataMount{{Name: "data", Path: "/app/uploads", Dir: "app"}, {Name: "cache", Path: "/cache", Dir: "app.cache"}}
	service.Units[1].DataMounts = []directory.DataMount{{Name: "data", Path: "/var/lib/postgresql/data", Dir: "db"}}
	return service
}

// R-VIE-7, côté serveur : le serveur rend le doré que l'agent écrit, et
// les dossiers de l'ordre sont les Dir de l'annuaire, dans l'ordre.
func TestR_VIE_7_TheServerRendersTheFrozenDirs(t *testing.T) {
	service := wiki(t)
	golden, err := os.ReadFile(twoMountsGolden)
	if err != nil {
		t.Fatal(err)
	}
	compose, dataDirs, err := deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	if string(compose) != string(golden) {
		t.Fatalf("the server renders other bytes than %s:\n%s", twoMountsGolden, compose)
	}
	if !slices.Equal(dataDirs, []string{"app", "app.cache", "db"}) {
		t.Fatalf("data dirs %v", dataDirs)
	}
	// Le Dir est lu, jamais recalculé : un dossier dont le nom ne suit plus
	// la règle d'aujourd'hui (posé avant un renommage) garde sa place.
	service.Units[0].Name = "web"
	compose, _, err = deploy.Render(service, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "./data/app:/app/uploads") || strings.Contains(string(compose), "./data/web") {
		t.Fatalf("a renamed unit moved its folders:\n%s", compose)
	}
}

// Une valeur que l'annuaire aurait dû refuser et que le rendu refuse
// revient avec la clé de l'annuaire : la fiche la traduit.
func TestRender_RefusesWithTheDirectoryKey(t *testing.T) {
	cases := []struct {
		name   string
		change func(*directory.Service)
		want   string
	}{
		{"deux unités sur un dossier", func(s *directory.Service) {
			s.Units[1].DataMounts = []directory.DataMount{{Name: "data", Path: "/var/lib/postgresql/data", Dir: "app.cache"}}
		}, "directory.data_dir_clash"},
		{"commande à retour", func(s *directory.Service) { s.Units[0].Command = []string{"a\nb"} }, "directory.command_invalid"},
		{"entrypoint à « $ »", func(s *directory.Service) { s.Units[0].Entrypoint = []string{"$HOME"} }, "directory.command_invalid"},
		{"mémoire trop petite", func(s *directory.Service) { s.Units[0].MemoryLimitMB = 8 }, "directory.memory_limit_invalid"},
	}
	for _, c := range cases {
		service := wiki(t)
		c.change(&service)
		_, _, err := deploy.Render(service, "")
		if key, _ := refusal.KeyOf(err); key != c.want {
			t.Errorf("%s: %v (key %q), want %q", c.name, err, key, c.want)
		}
	}
}

// D1 §5 : la limite de mémoire ne dépasse pas la mémoire de la machine, au
// dernier relevé ; le plan la refuse avant tout envoi. Sans relevé, seule la
// borne d'1 Tio tient.
func TestPlan_AMemoryLimitAboveTheMachineIsRefused(t *testing.T) {
	ctx := context.Background()
	const twoGiB = 2 << 30
	cases := []struct {
		name      string
		megabytes int
		memTotal  int64
		want      string
	}{
		{"dans la machine", 2048, twoGiB, ""},
		{"au-delà de la machine", 2049, twoGiB, "directory.memory_limit_invalid"},
		{"machine sans relevé", 2049, 0, ""},
	}
	for _, c := range cases {
		service := nextcloud()
		service.Units[0].MemoryLimitMB = c.megabytes
		b := deploy.New(fakeServices{service: service, memTotal: c.memTotal}, nil, fakeMachines{status: activeMachine("observe,docker.deploy")}, fakeRuns{}, nil, nil, &fakeSender{}, slog.New(slog.DiscardHandler))
		_, err := b.Plan(ctx, serviceID)
		if key, _ := refusal.KeyOf(err); key != c.want || (c.want == "" && err != nil) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

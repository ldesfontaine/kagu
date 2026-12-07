package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les dorés des dossiers de données sont ceux d'agentwire
// (testdata/compose/mounts) : l'agent écrit les octets que le serveur rend.
var mountsGoldenDir = filepath.Join("..", "..", "wire", "agentwire", "testdata", "compose", "mounts")

// mountsOrder : ce qu'un ordre porte d'un cas, à côté de son fichier. Les
// unités du .json ne servent pas ici : l'agent les relit dans le fichier.
type mountsOrder struct {
	Project   string   `json:"project"`
	ServiceID string   `json:"service_id"`
	DataDirs  []string `json:"data_dirs"`
}

// readMountsGolden rend l'ordre et le fichier d'un cas, écrit par -update
// dans agentwire.
func readMountsGolden(t *testing.T, name string) (mountsOrder, string) {
	t.Helper()
	compose, err := os.ReadFile(filepath.Join(mountsGoldenDir, name+".yml")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(mountsGoldenDir, name+".json")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	var order mountsOrder
	if err := json.Unmarshal(content, &order); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return order, string(compose)
}

// judgedMountsJob passe l'ordre d'un cas par le juge de l'agent, comme un
// ordre signé : un service d'avant R-D1-7, son dossier à un étage est son
// projet.
func judgedMountsJob(t *testing.T, b *dockerBench, order mountsOrder, compose string, update bool) dockerJob {
	t.Helper()
	params := agentwire.DockerParams{ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: compose, DataDirs: order.DataDirs}
	kind := agentwire.KindDockerDeploy
	if update {
		kind = agentwire.KindDockerUpdate
	}
	judged, err := decodeOrder(longOrder(1, kind, params))
	if err != nil {
		t.Fatal(err)
	}
	job, refused := readDockerOrder(judged, b.root, update)
	if refused != nil {
		t.Fatalf("refused %+v", refused)
	}
	return job
}

// R-VIE-7, côté agent : une unité déployée avec un dossier en reçoit un
// second. Le témoin posé dans ./data/app y est toujours, au même endroit ;
// le second dossier est ./data/app.cache, à côté, jamais dedans.
func TestR_VIE_7_FirstDataFolderNeverMoves(t *testing.T) {
	b := newDockerBench(t)
	oneOrder, one := readMountsGolden(t, "one")
	twoOrder, two := readMountsGolden(t, "two")
	ctx := context.Background()

	if _, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, oneOrder, one, false)); err != nil {
		t.Fatal(err)
	}
	witness := b.path(oneOrder.Project, "data", "app", "temoin")
	if err := os.WriteFile(witness, []byte("données de l'application"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, twoOrder, two, true)); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(witness); err != nil || string(content) != "données de l'application" {
		t.Fatalf("the witness of ./data/app moved: %q %v", content, err)
	}
	if written, err := os.ReadFile(b.path(twoOrder.Project, "compose.yml")); err != nil || string(written) != two {
		t.Fatalf("compose.yml is not the golden: %v", err)
	}
	if info, err := os.Lstat(b.path(twoOrder.Project, "data", "app.cache")); err != nil || !info.IsDir() {
		t.Fatalf("./data/app.cache is not a folder beside ./data/app: %v", err)
	}
	entries, err := os.ReadDir(b.path(twoOrder.Project, "data", "app"))
	if err != nil {
		t.Fatal(err)
	}
	if names := entryNames(entries); !slices.Equal(names, []string{"temoin"}) {
		t.Fatalf("./data/app holds %v: the second folder went inside", names)
	}
	data, err := os.ReadDir(b.path(twoOrder.Project, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if names := entryNames(data); !slices.Equal(names, []string{"app", "app.cache", "db"}) {
		t.Fatalf("data/ holds %v", names)
	}
}

func entryNames(entries []os.DirEntry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// R-VIE-7 : retirer le premier dossier de la déclaration ne déplace pas le
// suivant. ./data/app reste sur le disque, intouché ; ./data/app.cache garde
// son nom, il ne devient pas ./data/app.
func TestR_VIE_7_RemovingTheFirstFolderMovesNoOther(t *testing.T) {
	b := newDockerBench(t)
	twoOrder, two := readMountsGolden(t, "two")
	removedOrder, removed := readMountsGolden(t, "first-removed")
	ctx := context.Background()
	if _, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, twoOrder, two, false)); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"app", "app.cache"} {
		if err := os.WriteFile(b.path(twoOrder.Project, "data", dir, "temoin"), []byte(dir), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, removedOrder, removed, true)); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"app", "app.cache"} {
		if content, err := os.ReadFile(b.path(twoOrder.Project, "data", dir, "temoin")); err != nil || string(content) != dir {
			t.Errorf("the witness of ./data/%s: %q %v", dir, content, err)
		}
	}
	if !strings.Contains(removed, "./data/app.cache:/cache") || strings.Contains(removed, "./data/app:") {
		t.Fatalf("the golden moved the folder:\n%s", removed)
	}
}

// Un ordre signé qui place le second dossier dans le premier, ou qui annonce
// d'autres dossiers que ceux du fichier, est refusé bad_order : rien ne
// s'écrit.
func TestR_D1_4_ASignedOrderCannotPutAFolderInside(t *testing.T) {
	order, two := readMountsGolden(t, "two")
	inside := strings.Replace(two, "./data/app.cache:/cache", "./data/app/cache:/cache", 1)
	if inside == two {
		t.Fatal("the variant changes nothing")
	}
	cases := map[string]agentwire.DockerParams{
		"dossier dedans":         {ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: inside, DataDirs: []string{"app", "app/cache", "db"}},
		"dossier annoncé dedans": {ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: two, DataDirs: []string{"app", "app/cache", "db"}},
		"dossier oublié":         {ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: two, DataDirs: []string{"app", "db"}},
		"dossier de plus":        {ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: two, DataDirs: []string{"app", "app.cache", "app.logs", "db"}},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			judged, err := decodeOrder(longOrder(1, agentwire.KindDockerDeploy, params))
			if err != nil {
				return
			}
			if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("refused %+v", refused)
			}
		})
	}
}

// Un ordre signé dont un dossier porte le nom d'une autre unité sans dossier
// (celle-ci y mettrait son premier) est refusé bad_order : R-D1-4, la même
// définition qu'au rendu (agentwire.IsDataDirFree).
func TestR_D1_4_ASignedOrderCannotTakeTheNameOfAnotherUnit(t *testing.T) {
	order, two := readMountsGolden(t, "two")
	clash := strings.Replace(two, "./data/app.cache:/cache", "./data/db:/cache", 1)
	clash = strings.Replace(clash, "    volumes:\n      - ./data/db:/var/lib/postgresql/data\n", "", 1)
	if clash == two || strings.Contains(clash, "/var/lib/postgresql/data") {
		t.Fatalf("the variant is not the one wanted:\n%s", clash)
	}
	params := agentwire.DockerParams{ServiceID: order.ServiceID, Project: order.Project, Folder: order.Project, Compose: clash, DataDirs: []string{"app", "db"}}
	if err := agentwire.CheckCompose(params.Compose, params.Project, params.ServiceID, params.DataDirs, nil); err == nil {
		t.Fatal("CheckCompose accepted a folder on the name of another unit")
	}
	judged, err := decodeOrder(longOrder(1, agentwire.KindDockerDeploy, params))
	if err != nil {
		t.Fatal(err)
	}
	if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
		t.Fatalf("refused %+v", refused)
	}
}

// Un lien symbolique à la place du second dossier refuse la montée avant
// toute écriture (judgeDataDirs) : rien ne passe par le lien.
func TestR_D1_4_ALinkInPlaceOfTheSecondFolderIsRefused(t *testing.T) {
	b := newDockerBench(t)
	oneOrder, one := readMountsGolden(t, "one")
	twoOrder, two := readMountsGolden(t, "two")
	ctx := context.Background()
	if _, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, oneOrder, one, false)); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, b.path(oneOrder.Project, "data", "app.cache")); err != nil {
		t.Fatal(err)
	}
	_, _, err := b.tools.deployService(ctx, judgedMountsJob(t, b, twoOrder, two, true))
	if deployReasonOf(t, err) != agentwire.ReasonPathOutsideRight {
		t.Fatalf("got %v", err)
	}
	if written, _ := os.ReadFile(b.path(oneOrder.Project, "compose.yml")); string(written) != one {
		t.Fatal("a refused update wrote the compose file")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("something was written through the link: %v", entries)
	}
}

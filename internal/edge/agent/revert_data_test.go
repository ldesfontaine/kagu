package agent

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-VIE-2, côté machine : l'ordre d'un retour est un
// docker.update sans .env, dont chaque image est épinglée à une empreinte.
// L'agent l'accepte, remplace le compose.yml, et ne touche ni au fichier
// témoin de data/, ni à l'.env d'aujourd'hui. Garde : verte avant le ticket,
// elle doit le rester. Le filet (Rollback) n'est pas posé ici : il passe par
// la fenêtre de santé, que ce banc sans Docker ne tient pas ; il ne touche
// pas non plus à data/.
func TestR_VIE_2_AnUpdatePinnedToDigestsKeepsDataAndEnv(t *testing.T) {
	b := newDockerBench(t)
	first := b.job(false)
	first.env, first.hasEnv = "DB_PASSWORD=aujourdhui\n", true // gitleaks:allow
	first.params.EnvSent = true
	if _, _, err := b.tools.deployService(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	witness := b.path("nextcloud", "data", "app", "témoin.txt")
	if err := os.WriteFile(witness, []byte("écrit après la version 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	pinned, _, err := agentwire.RenderCompose("nextcloud", "svc_1", []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.4@sha256:" + strings.Repeat("a", 64), Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4@sha256:" + strings.Repeat("d", 64)},
	})
	if err != nil {
		t.Fatalf("a pinned compose does not render: %v", err)
	}
	revert := b.job(true)
	revert.params.Compose = string(pinned)
	if _, _, err := b.tools.deployService(context.Background(), revert); err != nil {
		t.Fatalf("the revert order is refused: %v", err)
	}

	if content, _ := os.ReadFile(b.path("nextcloud", "compose.yml")); !strings.Contains(string(content), "@sha256:"+strings.Repeat("a", 64)) {
		t.Errorf("compose.yml not pinned:\n%s", content)
	}
	if content, err := os.ReadFile(witness); err != nil || string(content) != "écrit après la version 1\n" {
		t.Errorf("the witness of data/ changed: %q, %v", content, err)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", ".env")); string(content) != "DB_PASSWORD=aujourdhui\n" {
		t.Errorf("the .env changed: %q", content)
	}
}

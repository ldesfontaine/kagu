package agentwire

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Les quatre cas de poc/integration/poc2_noms_test.go (D1 R-D1-7, C1
// R-C1-13), sur les fonctions du dépôt.

func TestKaguPOC_DossierNEstPlusLeProjet(t *testing.T) {
	folder := ServiceFolder("jiffy", "wordpress", "production")
	if IsComposeProject(folder) {
		t.Fatalf("%q, a two-level folder, passes for a compose project", folder)
	}
	if !IsServiceFolder(folder) {
		t.Fatalf("%q refused as a folder", folder)
	}
	if project := ComposeProjectOf(folder); project != "jiffy_wordpress-production" || !IsComposeProject(project) {
		t.Fatalf("compose project of %q = %q", folder, project)
	}
}

func TestKaguPOC_TiretDansLEnvironnement(t *testing.T) {
	// Sans la règle, « wp-pre » en « prod » et « wp » en « pre-prod » auraient
	// le même dossier.
	if ServiceFolder("jiffy", "wp-pre", "prod") != ServiceFolder("jiffy", "wp", "pre-prod") {
		t.Fatal("expected the same folder")
	}
	if !IsServiceFolder("jiffy/wp-pre-prod") {
		t.Fatal("jiffy/wp-pre-prod is « wp-pre » in « prod »: admitted")
	}
	for _, folder := range []string{"jiffy/wp-pre_prod", "jiffy/wp", "jiffy/-prod", "jiffy/wp-", "Jiffy/wp-prod", "jiffy/wp-prod/x"} {
		if IsServiceFolder(folder) {
			t.Errorf("%q admitted", folder)
		}
	}
}

func TestKaguPOC_Longueur(t *testing.T) {
	long := strings.Repeat("a", 30)
	if IsComposeProject(ComposeProjectOf(ServiceFolder(long, long, long))) || IsServiceFolder(ServiceFolder(long, long, long)) {
		t.Fatal("three names of 30 characters admitted")
	}
	bound := ServiceFolder(strings.Repeat("p", 24), strings.Repeat("s", 21), strings.Repeat("e", 16))
	if project := ComposeProjectOf(bound); len(project) != 63 || !IsComposeProject(project) || !IsServiceFolder(bound) {
		t.Fatalf("24 + 21 + 16 + 2 should make 63 and pass: %d", len(project))
	}
}

// Un lien symbolique posé à la place du dossier d'un projet : os.Root le suit
// tant qu'il reste sous la racine. D'où le Lstat par étage de l'agent
// (serviceDir, internal/edge/agent).
func TestKaguPOC_LienALaPlaceDuProjet(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "acme"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("acme", filepath.Join(root, "jiffy")); err != nil {
		t.Fatal(err)
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	folder := ServiceFolder("jiffy", "wordpress", "production")
	if err := base.Mkdir(folder, 0o700); err != nil {
		t.Fatalf("os.Root refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "acme", "wordpress-production")); err != nil {
		t.Fatal("os.Root did not follow the link: the folder is not under acme/")
	}
	info, err := base.Lstat("jiffy")
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("Lstat does not see « jiffy » as a link")
	}
}

func TestR_D1_7_FolderIsProjectSlashServiceDashEnvironment(t *testing.T) {
	cases := []struct{ project, service, environment, folder, compose string }{
		{"acme", "wordpress", "production", "acme/wordpress-production", "acme_wordpress-production"},
		{"client-b", "wordpress", "production", "client-b/wordpress-production", "client-b_wordpress-production"},
		{"nextcloud", "nextcloud", "production", "nextcloud/nextcloud-production", "nextcloud_nextcloud-production"},
		{"acme", "wordpress", "preprod", "acme/wordpress-preprod", "acme_wordpress-preprod"},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		folder := ServiceFolder(c.project, c.service, c.environment)
		if folder != c.folder || ComposeProjectOf(folder) != c.compose {
			t.Errorf("%s/%s/%s: folder %q, compose project %q", c.project, c.service, c.environment, folder, ComposeProjectOf(folder))
		}
		if !IsServiceFolder(folder) || !IsComposeProject(ComposeProjectOf(folder)) {
			t.Errorf("%q refused", folder)
		}
		if seen[folder] {
			t.Errorf("%q twice", folder)
		}
		seen[folder] = true
	}
	// Un service déployé avant garde son dossier à un étage : son projet
	// Compose, qui se déduit de lui-même (R-OBJ-7).
	if !IsServiceFolder("blog-prod") || ComposeProjectOf("blog-prod") != "blog-prod" {
		t.Error("a one-level folder is refused, or is not its own compose project")
	}
	for _, folder := range []string{"", "/", "acme/", "/acme", "../acme", "acme/../x-prod", "acme/./x-prod", ".", "..", "acme//x-prod", "acme/x-prod/"} {
		if IsServiceFolder(folder) {
			t.Errorf("%q admitted", folder)
		}
	}
}

package agent

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Arrêter, relancer, retirer, purger (D1 § « Ordres »).
var lifecycleKinds = []agentwire.Kind{agentwire.KindDockerStop, agentwire.KindDockerStart, agentwire.KindDockerRemove, agentwire.KindDockerPurge}

// lifecycleParams sont les paramètres que le serveur signe pour ces genres
// (R-D1-7) : le service, son projet Compose, son dossier ; le type réel du
// registre s'écrit dans cet ordre.
type lifecycleParams struct {
	ServiceID string `json:"service_id"`
	Project   string `json:"project"`
	Folder    string `json:"folder"`
}

func nestedLifecycleParams() lifecycleParams {
	return lifecycleParams{ServiceID: "svc_1", Project: nestedProject, Folder: nestedFolder}
}

// lifecycleFlow est le flux des ordres de dockerFlow, avec un Docker de test
// qui note chaque appel (une ligne par appel, les arguments séparés par une
// espace) et ne lance rien. script décide de la suite ; vide, tout réussit.
type lifecycleFlow struct {
	*dockerFlow
	program string
}

func newLifecycleFlow(t *testing.T, script string, rights ...string) *lifecycleFlow {
	t.Helper()
	f := newDockerFlow(t, rights...)
	program := fakeDocker(t, `dir=$(dirname "$0")
printf '%s ' "$@" >> "$dir/calls"
printf '\n' >> "$dir/calls"
if [ "$1 $2" = "compose version" ]; then echo 2.29.7; exit 0; fi
`+script+`
exit 0
`)
	// Le worker ne lit les outils qu'à l'ordre suivant : la réception le précède.
	f.runner.docker.compose = execCompose{path: program, environment: composeEnvironment("", "")}
	return &lifecycleFlow{dockerFlow: f, program: program}
}

// calls rend les appels faits à Docker, dans l'ordre.
func (f *lifecycleFlow) calls(t *testing.T) []string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(filepath.Dir(f.program), "calls"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(content)), "\n")
}

// composeCalls rend les appels de Compose qui portent ce sous-geste
// (« down », « stop », « start »).
func (f *lifecycleFlow) composeCalls(t *testing.T, verb string) []string {
	t.Helper()
	var found []string
	for _, call := range f.calls(t) {
		words := strings.Fields(call)
		if len(words) > 0 && words[0] == "compose" && slices.Contains(words, verb) {
			found = append(found, call)
		}
	}
	return found
}

// placeService pose sous la racine ce qu'un déploiement aurait laissé : le
// témoin, le dossier du service en 0700, son compose, son .env, un dossier de
// données et un dossier de configuration avec un fichier chacun.
func (f *lifecycleFlow) placeService(t *testing.T, folder string) {
	t.Helper()
	dir := f.path(strings.Split(folder, "/")...)
	for _, sub := range []string{"data/app", "conf/app"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(f.root, brand.WorkspaceMarker):   "",
		filepath.Join(dir, composeFileName):            composeFor(agentwire.ComposeProjectOf(folder)),
		filepath.Join(dir, envFileName):                "MOT=valeur\n",
		filepath.Join(dir, "data", "app", "db.sqlite"): "données",
		filepath.Join(dir, "conf", "app", "app.ini"):   "réglage",
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// last envoie l'ordre signé et rend son résultat final.
func (f *lifecycleFlow) last(t *testing.T, seq int64, kind agentwire.Kind, params any) agentwire.ActionResult {
	t.Helper()
	body := longOrder(seq, kind, params)
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	return results[len(results)-1]
}

func mustExist(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func mustBeGone(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still there: %v", name, err)
	}
}

// R-VIE-6, R-D1-8 : retirer lance « compose down » sans -v et garde data/,
// conf/ et .env ; purger efface ensuite le dossier entier du service, et lui
// seul : le dossier du projet, un autre service du projet et le témoin de la
// racine restent.
func TestR_VIE_6_RemoveKeepsDataPurgeErasesIt(t *testing.T) {
	f := newLifecycleFlow(t, "", "docker.deploy", "docker.update")
	f.placeService(t, nestedFolder)
	f.placeService(t, "jiffy/wiki-production")
	service := f.path("jiffy", "nextcloud-production")

	removed := f.last(t, 1, agentwire.KindDockerRemove, nestedLifecycleParams())
	if removed.State != agentwire.ActionSucceeded {
		t.Fatalf("remove: %+v", removed)
	}
	downs := f.composeCalls(t, "down")
	if len(downs) != 1 {
		t.Fatalf("compose down calls %q", f.calls(t))
	}
	words := strings.Fields(downs[0])
	for _, wiping := range []string{"-v", "--volumes", "--rmi"} {
		if slices.Contains(words, wiping) {
			t.Errorf("remove wipes with %s: %q", wiping, downs[0])
		}
	}
	// Le projet est fixé par -p : un COMPOSE_PROJECT_NAME de l'.env ne fait pas
	// viser un autre projet.
	if !strings.Contains(downs[0], "-p "+nestedProject+" ") {
		t.Errorf("down without its project: %q", downs[0])
	}
	for _, kept := range []string{envFileName, "data/app/db.sqlite", "conf/app/app.ini"} {
		mustExist(t, filepath.Join(service, kept))
	}

	purged := f.last(t, 2, agentwire.KindDockerPurge, nestedLifecycleParams())
	if purged.State != agentwire.ActionSucceeded {
		t.Fatalf("purge: %+v", purged)
	}
	mustBeGone(t, service)
	mustExist(t, f.path("jiffy"))
	mustExist(t, f.path("jiffy", "wiki-production", "data", "app", "db.sqlite"))
	mustExist(t, f.path(brand.WorkspaceMarker))
	for _, call := range f.calls(t) {
		if words := strings.Fields(call); slices.Contains(words, "-v") || slices.Contains(words, "--volumes") {
			t.Errorf("a Docker call wipes volumes: %q", call)
		}
	}
}

// Arrêter et relancer passent par « compose stop » et « compose start », sur
// le projet de l'ordre ; le dossier ne bouge pas.
func TestR_VIE_6_StopAndStartKeepTheFolder(t *testing.T) {
	f := newLifecycleFlow(t, "", "docker.deploy", "docker.update")
	f.placeService(t, nestedFolder)
	service := f.path("jiffy", "nextcloud-production")
	for seq, gesture := range []struct {
		kind agentwire.Kind
		verb string
	}{{agentwire.KindDockerStop, "stop"}, {agentwire.KindDockerStart, "start"}} {
		result := f.last(t, int64(seq+1), gesture.kind, nestedLifecycleParams())
		if result.State != agentwire.ActionSucceeded {
			t.Fatalf("%s: %+v", gesture.kind, result)
		}
		calls := f.composeCalls(t, gesture.verb)
		if len(calls) != 1 || !strings.Contains(calls[0], "-p "+nestedProject+" ") {
			t.Errorf("%s: compose calls %q", gesture.kind, f.calls(t))
		}
	}
	if downs := f.composeCalls(t, "down"); len(downs) != 0 {
		t.Errorf("stop or start removed the containers: %q", downs)
	}
	for _, kept := range []string{composeFileName, envFileName, "data/app/db.sqlite", "conf/app/app.ini"} {
		mustExist(t, filepath.Join(service, kept))
	}
}

// Sécurité : un dossier qui n'est pas celui d'un service, ou un projet qui ne
// se déduit pas du dossier, est refusé bad_order avant tout appel ; rien
// n'est touché sous la racine. Un « -p » d'un autre projet arrêterait ou
// retirerait ses conteneurs.
func TestServiceOrders_RefuseAFolderOrAProjectThatIsNotTheService(t *testing.T) {
	bad := []lifecycleParams{
		{ServiceID: "svc_1", Project: "x", Folder: "../x"},
		{ServiceID: "svc_1", Project: "etc", Folder: "/etc"},
		{ServiceID: "svc_1", Project: ".", Folder: "."},
		{ServiceID: "svc_1", Project: "", Folder: ""},
		{ServiceID: "svc_1", Project: nestedProject, Folder: "jiffy/../../x"},
		{ServiceID: "svc_1", Project: nestedProject, Folder: nestedFolder + "/data"},
		{ServiceID: "svc_1", Project: "jiffy_wiki-production", Folder: nestedFolder},
		{ServiceID: "svc_1", Project: "-f", Folder: nestedFolder},
	}
	for _, kind := range lifecycleKinds {
		t.Run(string(kind), func(t *testing.T) {
			f := newLifecycleFlow(t, "", "docker.deploy", "docker.update")
			f.placeService(t, nestedFolder)
			for index, params := range bad {
				result := f.last(t, int64(index+1), kind, params)
				if result.State != agentwire.ActionFailed || result.Reason != agentwire.ReasonBadOrder {
					t.Errorf("%+v: %+v", params, result)
				}
			}
			if calls := f.calls(t); len(calls) != 0 {
				t.Errorf("a bad order reached Docker: %q", calls)
			}
			mustExist(t, f.path("jiffy", "nextcloud-production", "data", "app", "db.sqlite"))
		})
	}
}

// Sécurité : chaque étage du dossier se juge sans suivre de lien (serviceDir,
// R-D1-7). Un lien à la place du service ou du projet est refusé
// path_outside_right ; ce qu'il vise, hors de la racine, reste entier.
func TestServiceOrders_FollowNoLinkOutOfTheRoot(t *testing.T) {
	for _, stage := range []string{"service", "project"} {
		for _, kind := range lifecycleKinds {
			t.Run(stage+" "+string(kind), func(t *testing.T) {
				f := newLifecycleFlow(t, "", "docker.deploy", "docker.update")
				f.placeService(t, "jiffy/wiki-production")
				outside := filepath.Join(filepath.Dir(f.root), "outside")
				precious := filepath.Join(outside, "nextcloud-production", "data", "precious")
				if err := os.MkdirAll(filepath.Dir(precious), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(precious, []byte("à garder"), 0o600); err != nil {
					t.Fatal(err)
				}
				link, target := f.path("jiffy", "nextcloud-production"), filepath.Join(outside, "nextcloud-production")
				if stage == "project" {
					if err := os.RemoveAll(f.path("jiffy")); err != nil {
						t.Fatal(err)
					}
					link, target = f.path("jiffy"), outside
				}
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				result := f.last(t, 1, kind, nestedLifecycleParams())
				if result.State == agentwire.ActionSucceeded || result.Reason != agentwire.ReasonPathOutsideRight {
					t.Errorf("%+v", result)
				}
				mustExist(t, precious)
				if calls := f.calls(t); len(calls) != 0 {
					t.Errorf("a refused order reached Docker: %q", calls)
				}
			})
		}
	}
}

// Les droits se jugent comme pour tout ordre : sans docker.update, aucun des
// quatre ne passe, rien n'est touché.
func TestServiceOrders_NeedDockerUpdate(t *testing.T) {
	for _, kind := range lifecycleKinds {
		t.Run(string(kind), func(t *testing.T) {
			f := newLifecycleFlow(t, "", "docker.deploy")
			f.placeService(t, nestedFolder)
			result := f.last(t, 1, kind, nestedLifecycleParams())
			if result.State != agentwire.ActionRefused || result.Reason != agentwire.RightMissing("docker.update") {
				t.Errorf("%+v", result)
			}
			mustExist(t, f.path("jiffy", "nextcloud-production", "data", "app", "db.sqlite"))
		})
	}
}

// D1 §11 : ce qu'un conteneur root a écrit et que le compte de l'agent ne
// peut pas retirer part par un conteneur jetable. Sans lui (ici, Docker
// refuse de le lancer), la purge ne se dit pas réussie : le serveur garde la
// déclaration en « retiré », avec la raison (R-D1-8).
func TestR_D1_8_APurgeThatCannotEraseEverythingFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root efface tout : le reste d'un conteneur root ne se simule pas")
	}
	f := newLifecycleFlow(t, `case " $* " in *" run "*|*" pull "*|*" create "*) echo refused >&2; exit 1;; esac`, "docker.deploy", "docker.update")
	f.placeService(t, nestedFolder)
	locked := f.path("jiffy", "nextcloud-production", "data", "app")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	result := f.last(t, 1, agentwire.KindDockerPurge, nestedLifecycleParams())
	// Une partie du dossier a pu partir : c'est un échec, pas un refus.
	if result.State != agentwire.ActionFailed || result.Reason == "" {
		t.Fatalf("a partial purge is reported as %+v", result)
	}
	mustExist(t, filepath.Join(locked, "db.sqlite"))
}

// D1 §11 : l'image du conteneur jetable est fixée par empreinte dans le
// binaire ; un tag seul se déplacerait sous le pied de l'agent.
func TestR_D1_8_PurgeImageIsPinnedByDigest(t *testing.T) {
	repository, digest, pinned := strings.Cut(purgeImage, "@")
	if !pinned || repository == "" || !shape.Digest(digest) {
		t.Fatalf("purge image %q is not <image>@sha256:<empreinte>", purgeImage)
	}
}

// Un dossier absent : rien à arrêter, relancer ni retirer (refusé, rien
// n'est appelé) ; rien à purger, la purge réussit et la déclaration peut
// partir. Elle ne demande à Docker que le réseau du service avec le proxy,
// qui peut rester d'une purge d'avant (R-D5-15) : il n'est pas là, rien ne
// part.
func TestServiceOrders_AMissingFolder(t *testing.T) {
	for _, kind := range lifecycleKinds {
		t.Run(string(kind), func(t *testing.T) {
			f := newLifecycleFlow(t, "", "docker.deploy", "docker.update")
			f.placeService(t, "jiffy/wiki-production")
			result := f.last(t, 1, kind, nestedLifecycleParams())
			want := agentwire.ActionResult{State: agentwire.ActionRefused, Reason: agentwire.ReasonServiceDirMissing}
			if kind == agentwire.KindDockerPurge {
				want = agentwire.ActionResult{State: agentwire.ActionSucceeded}
			}
			if result.State != want.State || result.Reason != want.Reason {
				t.Errorf("%+v, want %s %q", result, want.State, want.Reason)
			}
			calls := f.calls(t)
			if kind == agentwire.KindDockerPurge {
				calls = slices.DeleteFunc(calls, func(call string) bool {
					return strings.TrimSpace(call) == "network ls --quiet --filter name=^kagu-proxy-svc_1$ --filter label=kagu.proxy-network=svc_1"
				})
			}
			if len(calls) != 0 {
				t.Errorf("a missing folder reached Docker: %q", calls)
			}
			mustExist(t, f.path("jiffy", "wiki-production", "data", "app", "db.sqlite"))
		})
	}
}

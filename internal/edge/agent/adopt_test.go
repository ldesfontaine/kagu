package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La valeur témoin de R-MODE-5 : elle ne sort jamais de la machine.
const adoptWitness = "temoin-adopt-Zq81vX"

// adoptEnv est le .env d'un service lancé à la main : une valeur témoin, une
// valeur sur deux lignes dont la seconde ressemble à une affectation, un
// commentaire, un export. Seuls quatre noms sont vrais.
const adoptEnv = "# l'adresse publique\n" +
	"APP_URL=https://wiki.example.org\n" +
	"DB_PASSWORD=" + adoptWitness + "\n" +
	"MULTI=\"premiere\nFAUX_NOM=" + adoptWitness + "\"\n" +
	"export STRIPE_SECRET_KEY='" + adoptWitness + "' # c\n"

// composeDirWith pose un dossier de Compose observé avec ce .env.
func composeDirWith(t *testing.T, env string) string {
	t.Helper()
	dir := cleanTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// R-MODE-5 : la prise en main lit les noms du .env posé à côté du Compose,
// jamais leurs valeurs. La lecture est celle de dotenv (celle d'envSecrets,
// C-13) : la seconde ligne d'une valeur guillemetée n'est pas un nom.
func TestR_MODE_5_AdoptionReadsMountsAndEnvNamesNeverValues(t *testing.T) {
	names := composeEnvNames(composeDirWith(t, adoptEnv))
	want := []string{"APP_URL", "DB_PASSWORD", "MULTI", "STRIPE_SECRET_KEY"}
	if !slices.Equal(names, want) {
		t.Errorf("names %q, want %q", names, want)
	}
	for _, name := range names {
		if strings.Contains(name, adoptWitness) || strings.ContainsAny(name, "=\n \"'") {
			t.Errorf("a name carries a value or a line: %q", name)
		}
	}
	// Ce qui part au serveur, écrit comme le relevé l'écrit : aucune trace
	// de la valeur.
	encoded, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(adoptWitness)) || bytes.Contains(encoded, []byte("FAUX_NOM")) {
		t.Errorf("the report carries the value: %s", encoded)
	}
}

// Sécurité : le dossier vient d'un label que celui qui a lancé le conteneur
// écrit. La lecture ne suit pas de lien, ne lit qu'un fichier ordinaire de
// taille raisonnable sans bloquer, dans un chemin absolu propre ; un .env que
// dotenv refuse ne donne aucun nom (pas de lecture prudente qui laisserait
// passer une ligne de valeur). Chaque cas a son témoin positif à côté.
func TestComposeEnvNames_ReadsOnlyARegularFileInACleanAbsoluteDir(t *testing.T) {
	t.Run("témoin : un .env ordinaire donne ses noms", func(t *testing.T) {
		if got := composeEnvNames(composeDirWith(t, "A=1\nB=2\n")); !slices.Equal(got, []string{"A", "B"}) {
			t.Fatalf("names %q", got)
		}
	})
	t.Run("un lien à la place du .env", func(t *testing.T) {
		target := composeDirWith(t, "LU_PAR_LE_LIEN=1\n")
		dir := cleanTempDir(t)
		if err := os.Symlink(filepath.Join(target, ".env"), filepath.Join(dir, ".env")); err != nil {
			t.Fatal(err)
		}
		if got := composeEnvNames(dir); got != nil {
			t.Errorf("a link is followed: %q", got)
		}
	})
	t.Run("un tube nommé ne bloque pas", func(t *testing.T) {
		dir := cleanTempDir(t)
		if err := syscall.Mkfifo(filepath.Join(dir, ".env"), 0o600); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		done := make(chan []string, 1)
		go func() { done <- composeEnvNames(dir) }()
		select {
		case got := <-done:
			if got != nil {
				t.Errorf("a pipe gives names: %q", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("reading a named pipe blocks the inventory")
		}
	})
	t.Run("un dossier à la place du .env", func(t *testing.T) {
		dir := cleanTempDir(t)
		if err := os.Mkdir(filepath.Join(dir, ".env"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := composeEnvNames(dir); got != nil {
			t.Errorf("a directory gives names: %q", got)
		}
	})
	t.Run("un .env trop grand", func(t *testing.T) {
		huge := strings.Repeat("A=1\n", maxEnvReadBytes/4+1)
		if got := composeEnvNames(composeDirWith(t, huge)); got != nil {
			t.Errorf("an oversized .env is read: %d names", len(got))
		}
	})
	t.Run("un .env que dotenv refuse", func(t *testing.T) {
		refused := "BON=1\nMAL=\"jamais fermee\nAUTRE=" + adoptWitness + "\n"
		if got := composeEnvNames(composeDirWith(t, refused)); got != nil {
			t.Errorf("a refused .env gives names: %q", got)
		}
	})
	for _, dir := range []string{"", ".", "opt/wiki", "/opt/../etc", "/opt/wiki/", "/opt/wiki\n"} {
		t.Run("dossier "+strings.ReplaceAll(dir, "\n", `\n`), func(t *testing.T) {
			if got := composeEnvNames(dir); got != nil {
				t.Errorf("composeEnvNames(%q) = %q", dir, got)
			}
		})
	}
}

// prepareParams rend les paramètres de docker.deploy d'un service rangé,
// avec prepare vrai pour « Confirmer » (ARB-77, P4) ; start : « Démarrer »,
// l'ordre ordinaire.
func prepareParams(t *testing.T, start bool) json.RawMessage {
	t.Helper()
	encoded, err := json.Marshal(agentwire.DockerParams{
		ServiceID: "svc_1", Project: nestedProject, Folder: nestedFolder, Compose: composeFor(nestedProject), DataDirs: []string{"app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if start {
		return encoded
	}
	return append(bytes.TrimSuffix(encoded, []byte("}")), []byte(`,"prepare":true}`)...)
}

// deployJobOf décode l'ordre comme le juge, puis comme l'exécuteur de
// docker.deploy.
func deployJobOf(t *testing.T, b *dockerBench, params json.RawMessage) dockerJob {
	t.Helper()
	judged, err := decodeOrder(agentwire.OrderBody{RunID: "run1", Kind: agentwire.KindDockerDeploy, Params: params})
	if err != nil {
		t.Fatalf("the order does not decode: %v\n%s", err, params)
	}
	job, refused := readDockerOrder(judged, b.root, false)
	if refused != nil {
		t.Fatalf("the order is refused: %+v", refused)
	}
	return job
}

// prepared fait « Confirmer » : docker.deploy avec prepare vrai.
func prepared(t *testing.T, b *dockerBench) {
	t.Helper()
	if _, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, false))); err != nil {
		t.Fatalf("prepare: %v", err)
	}
}

// R-MODE-5, D1 §3 étape 2 : « Confirmer » prépare le dossier (le dossier en
// 0700, compose.yml, data/<dossier>) et ne lance rien : l'ancien service
// tourne toujours, il tient ses ports.
func TestR_MODE_5_PrepareWritesTheFolderAndStartsNothing(t *testing.T) {
	b := newDockerBench(t)
	prepared(t, b)

	if len(b.compose.upDirs) != 0 {
		t.Fatalf("compose up ran while preparing: %v", b.compose.upDirs)
	}
	folder := b.path(filepath.FromSlash(nestedFolder))
	if got := mode(t, folder); got != 0o700 {
		t.Errorf("service folder mode %v", got)
	}
	if content, err := os.ReadFile(filepath.Join(folder, "compose.yml")); err != nil || string(content) != composeFor(nestedProject) {
		t.Errorf("compose.yml %q %v", content, err)
	}
	if info, err := os.Lstat(filepath.Join(folder, "data", "app")); err != nil || !info.IsDir() {
		t.Errorf("data/app is not prepared: %v", err)
	}
	// Aucune valeur ne passe par l'ordre : le .env se pose à la main.
	if _, err := os.Lstat(filepath.Join(folder, ".env")); !os.IsNotExist(err) {
		t.Errorf("a .env was written while preparing: %v", err)
	}
	if info, err := os.Lstat(filepath.Join(folder, brand.PreparedMarker)); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the prepared witness is missing: %v", err)
	}
}

// Préparer n'est qu'un premier déploiement sans secret : sur docker.update,
// ou avec un .env, l'ordre est mal formé.
func TestR_MODE_5_PrepareIsOnlyAFirstDeployWithoutSecret(t *testing.T) {
	b := newDockerBench(t)
	judged, err := decodeOrder(agentwire.OrderBody{RunID: "run1", Kind: agentwire.KindDockerUpdate, Params: prepareParams(t, false)})
	if err != nil {
		t.Fatal(err)
	}
	if _, refused := readDockerOrder(judged, b.root, true); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
		t.Errorf("prepare on docker.update: %+v", refused)
	}
	var changing agentwire.DockerParams
	if err := json.Unmarshal(prepareParams(t, false), &changing); err != nil {
		t.Fatal(err)
	}
	changing.EnvChange = &agentwire.EnvChange{Set: []string{"A"}}
	withEnv, _ := json.Marshal(changing)
	judged, err = decodeOrder(agentwire.OrderBody{RunID: "run2", Kind: agentwire.KindDockerDeploy, Params: withEnv})
	if err != nil {
		t.Fatal(err)
	}
	judged.Secret = agentwire.DockerSecret{Set: map[string]string{"A": "1"}}
	if _, refused := readDockerOrder(judged, b.root, false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
		t.Errorf("prepare with a .env: %+v", refused)
	}
	// Rien ne démarre sur un dossier préparé : ni commande d'avant, ni
	// premier démarrage (R-D2-6, R-D2-15).
	withCommand := bytes.Replace(prepareParams(t, false), []byte(`"prepare":true`),
		[]byte(`"prepare":true,"pre_deploy":[{"unit":"app","command":["migrate"]}]`), 1)
	judged, err = decodeOrder(agentwire.OrderBody{RunID: "run3", Kind: agentwire.KindDockerDeploy, Params: withCommand})
	if err != nil {
		t.Fatal(err)
	}
	if _, refused := readDockerOrder(judged, b.root, false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
		t.Errorf("prepare with a command: %+v", refused)
	}
}

// Sécurité : le témoin d'un dossier préparé est un fichier ordinaire ; un
// lien posé à sa place n'ouvre pas le dossier à « Démarrer ».
func TestR_MODE_5_ALinkedWitnessDoesNotOpenTheFolder(t *testing.T) {
	b := newDockerBench(t)
	prepared(t, b)
	folder := b.path(filepath.FromSlash(nestedFolder))
	witness := filepath.Join(folder, brand.PreparedMarker)
	if err := os.Remove(witness); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(folder, "compose.yml"), witness); err != nil {
		t.Fatal(err)
	}
	_, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, true)))
	if reason := deployReasonOf(t, err); reason != agentwire.ReasonServiceDirExists {
		t.Errorf("reason %q, want %q", reason, agentwire.ReasonServiceDirExists)
	}
	if len(b.compose.upDirs) != 0 {
		t.Errorf("compose up ran: %v", b.compose.upDirs)
	}
}

// Sécurité (ARB-83) : un dossier préparé pour un service, puis rendu, garde
// son témoin ; un autre service qui obtient le même dossier ne s'y déploie pas.
func TestR_MODE_5_APreparedFolderOfAnotherServiceIsRefused(t *testing.T) {
	b := newDockerBench(t)
	prepared(t, b)
	folder := b.path(filepath.FromSlash(nestedFolder))
	if content, err := os.ReadFile(filepath.Join(folder, brand.PreparedMarker)); err != nil || string(content) != "svc_1" {
		t.Fatalf("the witness holds %q (%v), want the service id", content, err)
	}
	compose, _, err := agentwire.RenderCompose(nestedProject, "svc_2", []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.4", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := json.Marshal(agentwire.DockerParams{
		ServiceID: "svc_2", Project: nestedProject, Folder: nestedFolder, Compose: string(compose), DataDirs: []string{"app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, other))
	if err == nil {
		t.Fatal("another service was deployed into a folder prepared for svc_1")
	}
	if reason := deployReasonOf(t, err); reason != agentwire.ReasonServiceDirExists {
		t.Errorf("reason %q, want %q", reason, agentwire.ReasonServiceDirExists)
	}
	if len(b.compose.upDirs) != 0 {
		t.Errorf("compose up ran: %v", b.compose.upDirs)
	}
	// Un témoin vide (d'avant ce correctif) n'ouvre rien non plus.
	if err := os.WriteFile(filepath.Join(folder, brand.PreparedMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, true))); err == nil {
		t.Fatal("an empty witness opened the folder")
	}
}

// R-MODE-5, D1 §3 étape 3 : « Démarrer » lance Compose dans le dossier
// préparé, avec les données copiées et le .env posé à la main, sans les
// toucher (ARB-77, P5 : Démarrer est le docker.deploy ordinaire).
func TestR_MODE_5_StartRunsUpInThePreparedFolderAndKeepsTheCopiedData(t *testing.T) {
	b := newDockerBench(t)
	prepared(t, b)
	folder := b.path(filepath.FromSlash(nestedFolder))
	// Les deux commandes à copier de l'opérateur : cp -a des données, install
	// du .env.
	if err := os.WriteFile(filepath.Join(folder, "data", "app", "copie.txt"), []byte("donnees copiees"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, ".env"), []byte("DB_PASSWORD="+adoptWitness+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, true))); err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(b.compose.upDirs) != 1 || b.compose.upDirs[0] != folder || b.compose.projects[0] != nestedProject {
		t.Errorf("compose up ran in %v as %v", b.compose.upDirs, b.compose.projects)
	}
	if content, err := os.ReadFile(filepath.Join(folder, "data", "app", "copie.txt")); err != nil || string(content) != "donnees copiees" {
		t.Errorf("the copied data is gone: %q %v", content, err)
	}
	if content, err := os.ReadFile(filepath.Join(folder, ".env")); err != nil || !strings.Contains(string(content), adoptWitness) {
		t.Errorf("the .env set by hand is gone: %v", err)
	}
	// Le dossier est désormais celui du service : le témoin est retiré.
	if _, err := os.Lstat(filepath.Join(folder, brand.PreparedMarker)); !os.IsNotExist(err) {
		t.Errorf("the prepared witness stays after start: %v", err)
	}
}

// Sécurité : entre « Confirmer » et « Démarrer », root copie dans le dossier.
// Un lien posé à la place d'un dossier de données refuse « Démarrer » avant
// toute écriture : Compose ne monte pas la cible.
func TestR_MODE_5_StartRefusesALinkPlacedInThePreparedFolder(t *testing.T) {
	b := newDockerBench(t)
	prepared(t, b)
	folder := b.path(filepath.FromSlash(nestedFolder))
	outside := cleanTempDir(t)
	if err := os.RemoveAll(filepath.Join(folder, "data", "app")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(folder, "data", "app")); err != nil {
		t.Fatal(err)
	}

	_, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, true)))
	if err == nil {
		t.Fatal("start followed a link in the prepared folder")
	}
	if reason := deployReasonOf(t, err); reason != agentwire.ReasonPathOutsideRight {
		t.Errorf("reason %q, want %q", reason, agentwire.ReasonPathOutsideRight)
	}
	if len(b.compose.upDirs) != 0 {
		t.Errorf("compose up ran: %v", b.compose.upDirs)
	}
}

// Garde : un dossier qui n'a pas été préparé par l'agent (posé à la main,
// ou resté d'ailleurs) refuse toujours le premier déploiement. Seul un
// dossier préparé s'ouvre à « Démarrer ».
func TestR_MODE_5_AFolderNotPreparedByTheAgentStillRefusesDeploy(t *testing.T) {
	b := newDockerBench(t)
	if err := os.MkdirAll(b.path(filepath.FromSlash(nestedFolder)), 0o700); err != nil {
		t.Fatal(err)
	}
	// La racine est à l'agent (son témoin) : seul le dossier du service gêne.
	if err := os.WriteFile(b.path(brand.WorkspaceMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := b.tools.deployAndJudge(context.Background(), deployJobOf(t, b, prepareParams(t, true)))
	if err == nil {
		t.Fatal("a folder made by hand was deployed into")
	}
	if reason := deployReasonOf(t, err); reason != agentwire.ReasonServiceDirExists {
		t.Errorf("reason %q, want %q", reason, agentwire.ReasonServiceDirExists)
	}
	if len(b.compose.upDirs) != 0 {
		t.Errorf("compose up ran: %v", b.compose.upDirs)
	}
}

// ARB-77 P1 : docker.env_names ne porte que l'identifiant du conteneur ;
// l'agent relit le dossier dans le label de Compose, chez Docker, et le juge.
// Un label qui ferait une commande, ou un conteneur sans Compose, ne lit
// rien et le dit (env_unread).
func TestR_MODE_5_EnvNamesFollowTheLabelReadByTheAgent(t *testing.T) {
	composeDir := composeDirWith(t, adoptEnv)
	id := strings.Repeat("c", 64)
	withLabel := func(dir string) dockerTools {
		labels := map[string]string{}
		if dir != "" {
			labels[dockerapi.LabelComposeWorkingDir] = dir
		}
		found := dockerapi.Container{ID: id, Config: dockerapi.ContainerConfig{Labels: labels}}
		return dockerTools{engine: &imageEngine{containers: func() []dockerapi.Container { return []dockerapi.Container{found} }}}
	}
	names, err := withLabel(composeDir).envNamesOfContainer(context.Background(), id)
	if err != nil || !slices.Equal(names, []string{"APP_URL", "DB_PASSWORD", "MULTI", "STRIPE_SECRET_KEY"}) {
		t.Fatalf("names %q %v", names, err)
	}
	for _, dir := range []string{"", composeDir + "; touch /tmp/x", composeDir + "/../" + filepath.Base(composeDir)} {
		names, err := withLabel(dir).envNamesOfContainer(context.Background(), id)
		if names != nil || deployReasonOf(t, err) != agentwire.ReasonEnvUnread {
			t.Errorf("label %q: names %q, err %v", dir, names, err)
		}
	}
	if _, err := withLabel(composeDir).envNamesOfContainer(context.Background(), strings.Repeat("d", 64)); deployReasonOf(t, err) != agentwire.ReasonEnvUnread {
		t.Errorf("unknown container: %v", err)
	}
}

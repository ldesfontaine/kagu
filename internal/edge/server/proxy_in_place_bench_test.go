package server

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/proxyroute"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
)

// Le banc de la route collée : « la route en forme fichier, collée telle quelle
// dans un Traefik en place, fait répondre le service ». Il ne tourne que si
// l'image de Traefik et celle du service de réponse sont données, chacune par
// son empreinte (KAGU_BANC_TRAEFIK_IMAGE, KAGU_BANC_WHOAMI_IMAGE :
// nom@sha256:…, v3.5.3 éprouvée) et que podman est là. `make test` les pose
// (épinglées dans le Makefile). Sans CI le banc saute s'il manque quelque
// chose ; avec CI il échoue.
//
// Deux limites, dites ici pour que personne ne les contourne :
//   - seule la forme « fichier » est jouée ; les étiquettes, Caddy et nginx ne
//     le sont pas ;
//   - le certificat est celui par défaut de Traefik (le résolveur vise une
//     adresse qui ne répond pas), pas celui de Let's Encrypt.
//
// Le verdict vert après collage n'est pas joué ici : il relève de E07-21 et
// E07-02 (le verdict ne se connecte jamais à la boucle locale, R-D5-11).
const (
	benchTraefikImage = "KAGU_BANC_TRAEFIK_IMAGE"
	benchWhoamiImage  = "KAGU_BANC_WHOAMI_IMAGE"
)

// traefikAnswer : ce que le Traefik du banc répond à une requête qui porte ce Host.
type traefikAnswer struct {
	Code   int
	Body   string
	Header http.Header
}

// traefikLogin : les identifiants d'une requête du banc ; vide, aucun.
type traefikLogin struct {
	User     string
	Password string
}

// traefikStatic : la configuration statique de la fiche D5 §5 ; le résolveur
// letsencrypt vise une adresse qui ne répond pas, pour que le banc n'appelle
// personne : Traefik sert alors son certificat par défaut. Le dossier des
// routes est celui du modèle du proxy (proxyroute.RoutesDirInProxy), où
// la route d'un service nomme son fichier d'utilisateurs.
const traefikStatic = `entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
providers:
  file:
    directory: ` + proxyroute.RoutesDirInProxy + `
    watch: true
certificatesResolvers:
  letsencrypt:
    acme:
      email: banc@example.org
      storage: /tmp/acme.json
      caServer: https://127.0.0.1:1/directory
      tlsChallenge: {}
`

// podman lance une commande podman du banc et rend sa sortie.
func podman(t *testing.T, arguments ...string) string {
	t.Helper()
	out, err := exec.Command("podman", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("podman %s : %v\n%s", strings.Join(arguments, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// benchGap dit ce qui manque au banc, vide si rien. Sans CI le banc saute sur
// ce manque ; avec CI il échoue (comme le banc MinIO).
func benchGap(traefikImage, whoamiImage string, podmanFound bool) string {
	switch {
	case traefikImage == "":
		return benchTraefikImage + " absent : make test le passe"
	case whoamiImage == "":
		return benchWhoamiImage + " absent : make test le passe"
	case !podmanFound:
		return "podman absent : le coureur doit le fournir"
	}
	return ""
}

// benchGate arrête le test quand le banc ne peut pas tourner : un échec sous
// CI, un saut sinon (testkit.SkipOutsideCI).
func benchGate(t testing.TB, traefikImage, whoamiImage string, podmanFound bool) {
	t.Helper()
	if reason := benchGap(traefikImage, whoamiImage, podmanFound); reason != "" {
		testkit.SkipOutsideCI(t, "banc Traefik : "+reason, "banc Traefik : "+reason)
	}
}

// traefikBench lance Traefik avec la configuration statique de la fiche D5 §5
// (entrées web et websecure, résolveur nommé letsencrypt, fournisseur file sur un
// dossier de routes), le service de réponse sur le même réseau sous le nom
// wiki-app et le port 8080, et dépose `route` telle quelle dans le dossier des
// routes. Il rend une fonction qui interroge l'entrée avec un Host donné.
func traefikBench(t *testing.T, route string) func(host string) traefikAnswer {
	t.Helper()
	routes, ask := startTraefikBench(t)
	if route != "" {
		if err := os.WriteFile(filepath.Join(routes, "wiki.yml"), []byte(route), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := 0
	if route != "" {
		want = http.StatusOK
	}
	return func(host string) traefikAnswer { return ask(host, want, traefikLogin{}) }
}

// startTraefikBench lance le banc avec un dossier de routes vide, et rend ce
// dossier, que Traefik relit à chaud, et la fonction qui l'interroge ; want,
// s'il n'est pas nul, est le code à attendre (la route prise, ou partie) ;
// login, s'il n'est pas vide, part en authentification HTTP simple.
func startTraefikBench(t *testing.T) (string, func(host string, want int, login traefikLogin) traefikAnswer) {
	t.Helper()
	traefikImage, whoamiImage := os.Getenv(benchTraefikImage), os.Getenv(benchWhoamiImage)
	_, podmanErr := exec.LookPath("podman")
	benchGate(t, traefikImage, whoamiImage, podmanErr == nil)
	for _, image := range []string{traefikImage, whoamiImage} {
		if !strings.Contains(image, "@sha256:") {
			t.Fatalf("banc Traefik : image %q sans empreinte (nom@sha256:…)", image)
		}
	}
	t.Logf("images : traefik=%s whoami=%s", traefikImage, whoamiImage)
	directory := t.TempDir()
	routes := filepath.Join(directory, "routes")
	if err := os.Mkdir(routes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "traefik.yml"), []byte(traefikStatic), 0o644); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	network, proxy, wiki := "banc-net-"+suffix, "banc-traefik-"+suffix, "banc-wiki-"+suffix
	podman(t, "network", "create", network)
	t.Cleanup(func() {
		_ = exec.Command("podman", "rm", "-f", proxy, wiki).Run()
		_ = exec.Command("podman", "network", "rm", network).Run()
	})
	podman(t, "run", "-d", "--name", wiki, "--network", network, "--network-alias", "wiki-app", whoamiImage, "--port", "8080")
	podman(t, "run", "-d", "--name", proxy, "--network", network, "-p", "127.0.0.1::443",
		"-v", filepath.Join(directory, "traefik.yml")+":/etc/traefik/traefik.yml:ro,z",
		"-v", routes+":"+proxyroute.RoutesDirInProxy+":ro,z", traefikImage)
	address := podman(t, "port", proxy, "443/tcp")
	hostPort := address[strings.LastIndex(address, ":")+1:]

	client := &http.Client{
		Timeout: 3 * time.Second,
		// Le certificat du banc est celui par défaut de Traefik : le banc lit la
		// réponse, il ne juge pas le certificat.
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec
	}
	return routes, func(host string, want int, login traefikLogin) traefikAnswer {
		var answer traefikAnswer
		// Le fournisseur file relit le dossier : on attend que Traefik réponde, et,
		// quand une route est posée, qu'il l'ait prise.
		waittest.Until(t, "Traefik répond pour "+host, func() bool {
			var err error
			answer, err = askTraefik(client, hostPort, host, login)
			return err == nil && (want == 0 || answer.Code == want)
		})
		return answer
	}
}

// askTraefik interroge l'entrée avec ce Host ; host peut porter un chemin
// (docs.example.org/guide), demandé tel quel.
func askTraefik(client *http.Client, hostPort, host string, login traefikLogin) (traefikAnswer, error) {
	host, path, _ := strings.Cut(host, "/")
	request, err := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+hostPort+"/"+path, nil)
	if err != nil {
		return traefikAnswer{}, err
	}
	request.Host = host
	if login.User != "" {
		request.SetBasicAuth(login.User, login.Password)
	}
	response, err := client.Do(request)
	if err != nil {
		return traefikAnswer{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	return traefikAnswer{Code: response.StatusCode, Body: string(body), Header: response.Header}, err
}

func TestR_ADR_6_ThePastedRouteIsServedByTraefik(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "wiki.example.org", "/", 8080)
	file, found := bench.onlyRoute(t).text("file")
	if !found {
		t.Fatal("pas de forme « fichier »")
	}

	// Avant le collage : Traefik ne connaît pas le nom, il répond 404.
	t.Logf("route collée :\n%s", file)
	before := traefikBench(t, "")
	answerBefore := before("wiki.example.org")
	t.Logf("avant : %d", answerBefore.Code)
	if answerBefore.Code != http.StatusNotFound {
		t.Fatalf("avant la route : %d, 404 attendu", answerBefore.Code)
	}
	// Collée telle quelle, sans une retouche : le nom répond.
	after := traefikBench(t, file)
	answer := after("wiki.example.org")
	if answer.Code != http.StatusOK {
		t.Fatalf("après la route collée : %d %q, 200 attendu", answer.Code, answer.Body)
	}
	t.Logf("après : %d", answer.Code)
	if !strings.Contains(answer.Body, "Hostname") {
		t.Errorf("la réponse n'est pas celle du service : %q", answer.Body)
	}
}

func TestR_ADR_6_TheBenchGapIsNamedWhenSomethingIsMissing(t *testing.T) {
	const traefik, whoami = "t@sha256:a", "w@sha256:b"
	cases := []struct {
		name            string
		traefik, whoami string
		podman          bool
		want            string
	}{
		{"complete", traefik, whoami, true, ""},
		{"no traefik image", "", whoami, true, benchTraefikImage + " absent : make test le passe"},
		{"no whoami image", traefik, "", true, benchWhoamiImage + " absent : make test le passe"},
		{"no podman", traefik, whoami, false, "podman absent : le coureur doit le fournir"},
	}
	for _, c := range cases {
		if got := benchGap(c.traefik, c.whoami, c.podman); got != c.want {
			t.Errorf("%s : benchGap = %q, attendu %q", c.name, got, c.want)
		}
	}
}

// gateTB note le sort que benchGate donne au test.
type gateTB struct {
	testing.TB
	failed, skipped bool
}

func (g *gateTB) Helper()      {}
func (g *gateTB) Fatal(...any) { g.failed = true }
func (g *gateTB) Skip(...any)  { g.skipped = true }

func TestR_ADR_6_TheBenchGapFailsInCISkipsElsewhere(t *testing.T) {
	cases := []struct {
		name, ci             string
		wantFailed, wantSkip bool
	}{
		{"CI set", "true", true, false},
		{"CI empty", "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CI", c.ci)
			fake := &gateTB{}
			benchGate(fake, "", "whoami", true)
			if fake.failed != c.wantFailed || fake.skipped != c.wantSkip {
				t.Errorf("failed=%v skipped=%v, attendu %v et %v", fake.failed, fake.skipped, c.wantFailed, c.wantSkip)
			}
		})
	}
}

func TestR_ADR_6_TheBenchRunsWhenNothingIsMissing(t *testing.T) {
	t.Setenv("CI", "true")
	fake := &gateTB{}
	benchGate(fake, "traefik", "whoami", true)
	if fake.failed || fake.skipped {
		t.Errorf("failed=%v skipped=%v, attendu ni l'un ni l'autre", fake.failed, fake.skipped)
	}
}

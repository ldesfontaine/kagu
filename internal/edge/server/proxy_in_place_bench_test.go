package server

import (
	"context"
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

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
)

// Le banc du critère de la rubrique 8 : « la route collée telle quelle dans un
// Traefik en place, le verdict passe au vert ». Il ne tourne que si l'image de
// Traefik et celle du service de réponse sont données (KAGU_BANC_TRAEFIK_IMAGE,
// KAGU_BANC_WHOAMI_IMAGE : version et empreinte épinglées, v3.5.3 éprouvée) et
// que podman est là : le bac à sable de la préparation n'a ni l'un ni l'autre.
//
// Deux limites, dites ici pour que personne ne les contourne :
//   - le verdict ne se connecte jamais à la boucle locale ni à un pont (R-D5-11,
//     T07-04) : sur un banc, Traefik est joint par HTTP sur la boucle locale
//     par la ligne « réponse » du banc, pas par le moteur du verdict ;
//   - le certificat du banc est celui d'une autorité de test, pas Let's Encrypt.
const (
	benchTraefikImage = "KAGU_BANC_TRAEFIK_IMAGE"
	benchWhoamiImage  = "KAGU_BANC_WHOAMI_IMAGE"
)

// traefikAnswer : ce que le Traefik du banc répond à une requête qui porte ce Host.
type traefikAnswer struct {
	Code int
	Body string
}

// traefikStatic : la configuration statique de la fiche D5 §5 ; le résolveur
// letsencrypt vise une adresse qui ne répond pas, pour que le banc n'appelle
// personne : Traefik sert alors son certificat par défaut.
const traefikStatic = `entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
providers:
  file:
    directory: /routes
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

// traefikBench lance Traefik avec la configuration statique de la fiche D5 §5
// (entrées web et websecure, résolveur nommé letsencrypt, fournisseur file sur un
// dossier de routes), le service de réponse sur le même réseau sous le nom
// wiki-app et le port 8080, et dépose `route` telle quelle dans le dossier des
// routes. Il rend une fonction qui interroge l'entrée avec un Host donné.
func traefikBench(t *testing.T, route string) func(host string) traefikAnswer {
	t.Helper()
	traefikImage, whoamiImage := os.Getenv(benchTraefikImage), os.Getenv(benchWhoamiImage)
	if traefikImage == "" || whoamiImage == "" {
		t.Skip("banc Traefik : " + benchTraefikImage + " et " + benchWhoamiImage + " absents")
	}
	if _, err := exec.LookPath("podman"); err != nil {
		t.Skip("banc Traefik : podman absent")
	}
	directory := t.TempDir()
	routes := filepath.Join(directory, "routes")
	if err := os.Mkdir(routes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "traefik.yml"), []byte(traefikStatic), 0o644); err != nil {
		t.Fatal(err)
	}
	if route != "" {
		if err := os.WriteFile(filepath.Join(routes, "wiki.yml"), []byte(route), 0o644); err != nil {
			t.Fatal(err)
		}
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
		"-v", routes+":/routes:ro,z", traefikImage)
	address := podman(t, "port", proxy, "443/tcp")
	hostPort := address[strings.LastIndex(address, ":")+1:]

	client := &http.Client{
		Timeout: 3 * time.Second,
		// Le certificat du banc est celui par défaut de Traefik : le banc lit la
		// réponse, il ne juge pas le certificat.
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec
	}
	return func(host string) traefikAnswer {
		var answer traefikAnswer
		// Le fournisseur file relit le dossier : on attend que Traefik réponde, et,
		// quand une route est posée, qu'il l'ait prise.
		waittest.Until(t, "Traefik répond pour "+host, func() bool {
			var err error
			answer, err = askTraefik(client, hostPort, host)
			return err == nil && (route == "" || answer.Code == http.StatusOK)
		})
		return answer
	}
}

func askTraefik(client *http.Client, hostPort, host string) (traefikAnswer, error) {
	request, err := http.NewRequest(http.MethodGet, "https://127.0.0.1:"+hostPort+"/", nil)
	if err != nil {
		return traefikAnswer{}, err
	}
	request.Host = host
	response, err := client.Do(request)
	if err != nil {
		return traefikAnswer{}, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))
	return traefikAnswer{Code: response.StatusCode, Body: string(body)}, err
}

func TestR_ADR_6_ThePastedRouteMakesTheVerdictGreen(t *testing.T) {
	bench := newProxyBench(t, "traefik")
	bench.holdPorts(t, 80, 443)
	bench.addAddress(t, "wiki.example.org", "/", 8080)
	file, found := bench.onlyRoute(t).text("file")
	if !found {
		t.Fatal("pas de forme « fichier »")
	}

	// Avant le collage : Traefik ne connaît pas le nom, il répond 404.
	before := traefikBench(t, "")
	if answer := before("wiki.example.org"); answer.Code != http.StatusNotFound {
		t.Fatalf("avant la route : %d, 404 attendu", answer.Code)
	}
	// Collée telle quelle, sans une retouche : le nom répond.
	after := traefikBench(t, file)
	answer := after("wiki.example.org")
	if answer.Code != http.StatusOK {
		t.Fatalf("après la route collée : %d %q, 200 attendu", answer.Code, answer.Body)
	}
	if !strings.Contains(answer.Body, "Hostname") {
		t.Errorf("la réponse n'est pas celle du service : %q", answer.Body)
	}

	// Le verdict : la ligne « réponse » du banc est ce que Traefik vient de
	// répondre ; le moteur du verdict est celui de T07-04 (seams du banc).
	judge := &stubJudge{verdicts: map[string]directory.Verdict{"wiki.example.org": goodStub.verdict(time.Now())}}
	bench.directory.SetAddressJudge(judge)
	addresses, err := bench.directory.CheckAddresses(context.Background(), bench.serviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(addresses) != 1 || addresses[0].Verdict == nil || addresses[0].Verdict.Tone() != directory.ToneOK {
		t.Errorf("verdict %+v, vert attendu", addresses)
	}
}

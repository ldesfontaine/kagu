package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T07-11 : setup --domain fait déclarer et déployer le proxy de la machine
// Kagu par la socket de contrôle, avec la route fixe vers serve.

// recordingDeployer note les services envoyés au déploiement et les prend en
// main, comme l'envoi le fait avant de partir.
type recordingDeployer struct {
	Deployer
	directory *directory.Directory
	mu        sync.Mutex
	deployed  []string
}

func (d *recordingDeployer) Deploy(ctx context.Context, serviceID string, _ map[string]string, _ string, _ bool) (action.Run, error) {
	d.mu.Lock()
	d.deployed = append(d.deployed, serviceID)
	d.mu.Unlock()
	_, err := d.directory.ManageService(ctx, serviceID, directory.ManagedByDeploy)
	return action.Run{}, err
}

// localListening : ce que l'agent de la machine Kagu dit de ses ports.
type localListening struct {
	listeners []hostconn.Listener
}

func (l localListening) Listening(machineID string) ([]hostconn.Listener, bool) {
	return l.listeners, machineID == machine.LocalID
}

const interfaceURL = "https://admin.example.org"

func newLocalProxyServer(t *testing.T, listeners ...hostconn.Listener) (*testServer, *recordingDeployer) {
	t.Helper()
	deployer := &recordingDeployer{}
	server := newTestServer(t, func(opts *Options) {
		opts.PublicURL = interfaceURL
		opts.Listening = localListening{listeners: listeners}
		deployer.Deployer = opts.Deploy
		opts.Deploy = deployer
	})
	deployer.directory = server.directory
	return server, deployer
}

func (ts *testServer) localServices(t *testing.T) []directory.Service {
	t.Helper()
	services, err := ts.reader.ListDeclaredServices(context.Background(), directory.Filter{MachineID: machine.LocalID})
	if err != nil {
		t.Fatal(err)
	}
	return services
}

// fixedRouteFileOf rend la route fixe que porte l'unité du proxy.
func fixedRouteFileOf(t *testing.T, proxy directory.Service) string {
	t.Helper()
	for _, unit := range proxy.Units {
		for _, file := range unit.Files {
			if unit.Name == agentwire.ProxySeatUnit && file.Name == agentwire.FixedRouteFile {
				return file.Content
			}
		}
	}
	t.Fatalf("no %s in the proxy %+v", agentwire.FixedRouteFile, proxy.Units)
	return ""
}

// R-ADR-5 : l'interface passe par le proxy de la machine, comme une adresse
// parmi d'autres : le proxy est le modèle, déclaré dans le socle (créé sur
// une installation neuve), et la route fixe vers serve est un de ses
// fichiers déclarés, rendue depuis public_url. Relancé, rien ne se refait.
func TestR_ADR_5_TheInterfaceGoesThroughTheProxyByItsFixedRoute(t *testing.T) {
	ts, deployer := newLocalProxyServer(t)
	for range 2 {
		if got := callControl(ts, http.MethodPost, "/control/admin/local-proxy", `{}`, rootUID); got.Code != http.StatusCreated {
			t.Fatalf("local-proxy: %d %s", got.Code, got.Body.String())
		}
	}
	services := ts.localServices(t)
	if len(services) != 1 || !services[0].SeatsTheProxy() {
		t.Fatalf("services of the Kagu machine %+v", services)
	}
	proxy := services[0]
	want, err := agentwire.RenderFixedRoute([]string{"admin.example.org"}, 80, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := fixedRouteFileOf(t, proxy); got != want {
		t.Fatalf("fixed route:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(want, "http://host.docker.internal:80") {
		t.Fatalf("the route does not reach serve by host-gateway:\n%s", want)
	}
	if !slices.Equal(deployer.deployed, []string{proxy.ID}) {
		t.Fatalf("deployed %v, once expected", deployer.deployed)
	}
	got := callControl(ts, http.MethodGet, "/control/admin/local-proxy", ``, rootUID)
	var read localProxyResponse
	decodeAPI(t, got, &read)
	if read.ServiceID != proxy.ID || read.Folder == "" {
		t.Fatalf("read %+v", read)
	}
}

// R-D5-13 : des ports pris sur la machine Kagu, rien n'est déclaré ni
// déployé ; sans proxy déclaré, la lecture répond 404.
func TestR_D5_13_TakenPortsDeclareNoProxyOnTheKaguMachine(t *testing.T) {
	ts, deployer := newLocalProxyServer(t, hostconn.Listener{Port: 443, Reach: hostconn.ReachAny})
	requireRefusal(t, callControl(ts, http.MethodPost, "/control/admin/local-proxy", `{}`, rootUID), http.StatusConflict, "catalog.proxy_ports_taken")
	if services := ts.localServices(t); len(services) != 0 || len(deployer.deployed) != 0 {
		t.Fatalf("services %+v, deployed %v", services, deployer.deployed)
	}
	if got := callControl(ts, http.MethodGet, "/control/admin/local-proxy", ``, rootUID); got.Code != http.StatusNotFound {
		t.Fatalf("read: %d", got.Code)
	}
}

// R-D5-9 : en SSO, la route fixe cite la variable de l'.env du proxy, et
// laisse passer, sans le SSO, les chemins qui ont leur propre preuve et ce
// que charge la page de statut (second piège de T07-11) ; une adresse de SSO
// qui sortirait de sa ligne est refusée, rien n'est déclaré. Que le secret
// n'entre ni dans la route ni dans la base, setup le prouve avec sa valeur
// (cmd/kagu, TestR_D5_9_TheSSOSecretGoesOnlyToTheProxyEnv).
func TestR_D5_9_TheSSORouteCitesTheSecretAndOpensTheStatusPage(t *testing.T) {
	ts, _ := newLocalProxyServer(t)
	requireRefusal(t, callControl(ts, http.MethodPost, "/control/admin/local-proxy", `{"forward_auth":"http://authelia:9091/\"\nx: y"}`, rootUID), http.StatusUnprocessableEntity, "setup.forward_auth_invalid")
	if services := ts.localServices(t); len(services) != 0 {
		t.Fatalf("a refused SSO declared %+v", services)
	}
	const forwardAuth = "http://authelia:9091/api/authz/forward-auth"
	if got := callControl(ts, http.MethodPost, "/control/admin/local-proxy", `{"forward_auth":"`+forwardAuth+`"}`, rootUID); got.Code != http.StatusCreated {
		t.Fatalf("local-proxy: %d %s", got.Code, got.Body.String())
	}
	want, err := agentwire.RenderFixedRoute([]string{"admin.example.org"}, 80, &agentwire.FixedRouteSSO{
		ForwardAuth: forwardAuth,
		OpenPaths:   []string{"/agent/", "/ping/", "/statut", "/releases/", "/assets/", "/theme.js", "/favicon.svg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	route := fixedRouteFileOf(t, ts.localServices(t)[0])
	if route != want {
		t.Fatalf("the SSO route:\n%s\nwant:\n%s", route, want)
	}
	if !strings.Contains(route, agentwire.FileRef(agentwire.ForwardSecretKey)) || !strings.Contains(route, "forwardAuth") {
		t.Fatalf("the SSO route carries neither the secret reference nor the forwardAuth:\n%s", route)
	}
}

// R-D5-7 : la ligne « Nom » de l'interface se lit seule ; sans public_url,
// rien n'est à juger.
func TestControlInterfaceVerdict_ReadsTheNameAlone(t *testing.T) {
	ts, _ := newLocalProxyServer(t)
	got := callControl(ts, http.MethodGet, "/control/admin/interface-verdict?name_only=true", ``, rootUID)
	var verdict verdictJSON
	decodeAPI(t, got, &verdict)
	if verdict.Certificate.Tone != string(directory.ToneIdle) || verdict.Answer.Tone != string(directory.ToneIdle) {
		t.Fatalf("verdict %+v", verdict)
	}
	bare := newTestServer(t)
	requireRefusal(t, callControl(bare, http.MethodGet, "/control/admin/interface-verdict", ``, rootUID), http.StatusConflict, "directory.interface_host_missing")
}

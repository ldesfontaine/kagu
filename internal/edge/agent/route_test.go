package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/dockerapi"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Le proxy d'une machine : le service géré du projet « socle ».
	routeProxyFolder = "socle/proxy-production"
	routeFixedHost   = "kagu.example.fr"
	routeServiceFile = "svc-svc_1.yml"
	routeMarkerName  = ".kagu-routes"
	routeFixedFile   = "kagu.yml"
	routeOldContent  = "http: {}\n# route de la version d'avant\n"
)

var routeAddresses = []agentwire.RouteAddress{{Host: "cloud.example.fr", Path: "/", Unit: "app", Port: 80}}

// withRoute pose les adresses et la route dans les paramètres d'un ordre.
func withRoute(params agentwire.DockerParams, addresses []agentwire.RouteAddress, route string) agentwire.DockerParams {
	params.Addresses, params.Route = addresses, route
	return params
}

func mustRenderRoute(t *testing.T, addresses []agentwire.RouteAddress) string {
	t.Helper()
	route, err := agentwire.RenderRoute("svc_1", addresses)
	if err != nil {
		t.Fatalf("render the route: %v", err)
	}
	return route
}

// fixedRoute est routes/kagu.yml : la route fixe vers serve, dont l'agent
// lit l'hôte (R-D5-16), telle que le serveur la rend pour le proxy de la
// machine Kagu (agentwire.RenderFixedRoute, ARB-117) : jamais une copie.
func fixedRoute(host string) string {
	route, err := agentwire.RenderFixedRoute([]string{host}, 8080, nil)
	if err != nil {
		panic(err)
	}
	return route
}

// routesDir est le dossier des routes du proxy, tel que l'agent l'a créé au
// déploiement du proxy : marqué .kagu-routes, avec la route fixe.
func (b *safetyBench) routesDir() string {
	return b.path(filepath.FromSlash(routeProxyFolder), "conf", "proxy", "routes")
}

// installProxy pose ce que le déploiement du proxy laisse : le dossier routes/,
// son marqueur, la route fixe de l'interface, et la place du proxy notée avec
// son dossier.
func (b *safetyBench) installProxy(t *testing.T, fixedHost string) {
	t.Helper()
	if err := os.MkdirAll(b.routesDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{routeMarkerName: "", routeFixedFile: fixedRoute(fixedHost)} {
		if err := os.WriteFile(filepath.Join(b.routesDir(), name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seat := proxySeat{ServiceID: "svc_proxy", Network: "kagu-proxy", Address: agentwire.ProxySeatAddress, Folder: routeProxyFolder}
	if err := b.tools.saveProxySeat(seat); err != nil {
		t.Fatal(err)
	}
}

func (b *safetyBench) routeFile() string { return filepath.Join(b.routesDir(), routeServiceFile) }

// routeBytes rend le fichier de route du service, ok faux s'il n'y est pas.
func (b *safetyBench) routeBytes(t *testing.T) (content string, ok bool) {
	t.Helper()
	data, err := os.ReadFile(b.routeFile())
	if errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data), true
}

// routesListing : ce que routes/ contient, trié ; un fichier temporaire oublié s'y voit.
func (b *safetyBench) routesListing(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(b.routesDir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// routedUpgrade est la montée du banc, avec ses adresses et la route que le
// serveur rend pour elles.
func (b *safetyBench) routedUpgrade(t *testing.T, addresses []agentwire.RouteAddress) dockerJob {
	t.Helper()
	job := b.upgradeJob()
	job.params = withRoute(job.params, addresses, mustRenderRoute(t, addresses))
	return job
}

// healthyAfter : la nouvelle version devient saine vingt secondes après son up.
func (b *safetyBench) healthyAfter() {
	b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		health := "starting"
		if ups > 0 && since >= 20*time.Second {
			health = "healthy"
		}
		return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
	}
}

// unhealthyNow : la nouvelle version ne devient jamais saine, la version
// d'avant (après le retour) l'est.
func (b *safetyBench) unhealthyNow() {
	b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
		if ups == 1 {
			return []dockerapi.Container{dockerState("app", "running", "unhealthy", since, 0, b.now)}
		}
		return []dockerapi.Container{dockerState("app", "running", "healthy", since, 0, b.now)}
	}
}

// R-D5-4 : la route n'est posée qu'après une santé bonne. Elle est absente
// pendant le up de Compose et pendant toute la fenêtre, présente à la fin,
// octet pour octet celle du serveur, sans fichier temporaire.
func TestR_D5_4_TheRouteIsWrittenAfterTheHealthNeverBefore(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	job := b.routedUpgrade(t, routeAddresses)
	b.healthyAfter()
	seenDuringUp, seenInWindow := false, false
	b.compose.onUp = func(int) error {
		b.upAt = b.now
		_, seenDuringUp = b.routeBytes(t)
		return nil
	}
	pause := b.tools.pause
	b.tools.pause = func(ctx context.Context, duration time.Duration) error {
		if _, found := b.routeBytes(t); found {
			seenInWindow = true
		}
		return pause(ctx, duration)
	}
	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatalf("update: %v", err)
	}
	if seenDuringUp || seenInWindow {
		t.Fatalf("the route existed before the health was good (during up %v, in the window %v)", seenDuringUp, seenInWindow)
	}
	got, found := b.routeBytes(t)
	if !found || got != job.params.Route {
		t.Fatalf("route %q (found %v), want the server's file byte for byte:\n%s", got, found, job.params.Route)
	}
	info, err := os.Lstat(b.routeFile())
	if err != nil || info.Mode().Perm() != 0o644 || !info.Mode().IsRegular() {
		t.Fatalf("mode %v (%v): Traefik reads it under another account", info, err)
	}
	if listing := b.routesListing(t); !slices.Equal(listing, []string{routeMarkerName, routeFixedFile, routeServiceFile}) {
		t.Fatalf("routes/ holds %q: a temporary file stayed, or a foreign file appeared", listing)
	}
	if strings.Contains(got, "{{") || strings.Contains(got, "priority") {
		t.Fatalf("the written file carries a template marker or a priority:\n%s", got)
	}
}

// R-D5-4 : santé mauvaise, aucune route écrite ; et l'ancienne reste telle
// quelle quand la montée revient à la version d'avant.
func TestR_D5_4_ABadHealthWritesNoRouteAndKeepsThePreviousOne(t *testing.T) {
	for name, previous := range map[string]string{"sans route avant": "", "avec la route d'avant": routeOldContent} {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			if previous != "" {
				if err := os.WriteFile(b.routeFile(), []byte(previous), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			job := b.routedUpgrade(t, routeAddresses)
			b.unhealthyNow()
			_, err := b.tools.deployAndJudge(context.Background(), job)
			if got := updateReasonOf(t, err); got != agentwire.ReasonRolledBackVersion {
				t.Fatalf("reason %q (%v)", got, err)
			}
			got, found := b.routeBytes(t)
			if previous == "" && found {
				t.Fatalf("a route was written for a version that did not hold:\n%s", got)
			}
			if previous != "" && got != previous {
				t.Fatalf("the previous route did not come back byte for byte: %q", got)
			}
		})
	}
}

// R-D5-4 : revenir à une version sans adresse retire la route, une fois la
// santé bonne ; santé mauvaise, la route d'avant (celle de la version qui
// revient) reste. Une route d'un autre fichier n'est jamais touchée.
func TestR_D5_4_AnOrderWithoutAddressRemovesTheRouteAfterTheHealth(t *testing.T) {
	t.Run("santé bonne : la route est retirée", func(t *testing.T) {
		b := newSafetyBench(t)
		b.installProxy(t, routeFixedHost)
		if err := os.WriteFile(b.routeFile(), []byte(routeOldContent), 0o644); err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(b.routesDir(), "svc-other.yml")
		if err := os.WriteFile(other, []byte("autre"), 0o644); err != nil {
			t.Fatal(err)
		}
		job := b.upgradeJob() // la version revenue n'a pas d'adresse
		b.healthyAfter()
		stillThere := false
		pause := b.tools.pause
		b.tools.pause = func(ctx context.Context, duration time.Duration) error {
			_, found := b.routeBytes(t)
			stillThere = stillThere || found
			return pause(ctx, duration)
		}
		if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
			t.Fatal(err)
		}
		if _, found := b.routeBytes(t); found {
			t.Fatal("the route of a version without address stayed")
		}
		if !stillThere {
			t.Fatal("the route was removed before the health was judged: the old version was still the one serving")
		}
		if data, err := os.ReadFile(other); err != nil || string(data) != "autre" {
			t.Fatalf("the route of another service was touched: %q %v", data, err)
		}
	})
	t.Run("santé mauvaise : la route d'avant reste", func(t *testing.T) {
		b := newSafetyBench(t)
		b.installProxy(t, routeFixedHost)
		if err := os.WriteFile(b.routeFile(), []byte(routeOldContent), 0o644); err != nil {
			t.Fatal(err)
		}
		b.unhealthyNow()
		if _, err := b.tools.deployAndJudge(context.Background(), b.upgradeJob()); updateReasonOf(t, err) != agentwire.ReasonRolledBackVersion {
			t.Fatalf("err %v", err)
		}
		if got, _ := b.routeBytes(t); got != routeOldContent {
			t.Fatalf("the route of the version that came back is gone: %q", got)
		}
	})
}

// R-D5-4 : un premier déploiement (writeAndUp, sans filet) attend la même
// santé pour écrire sa route.
func TestR_D5_4_AFirstDeploymentWritesTheRouteOnlyOnceHealthy(t *testing.T) {
	for name, healthy := range map[string]bool{"sain": true, "malsain": false} {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			// Le service est neuf : le dossier que le banc a déployé est retiré.
			if err := os.RemoveAll(b.path("nextcloud")); err != nil {
				t.Fatal(err)
			}
			route := mustRenderRoute(t, routeAddresses)
			job := b.job(false)
			safety := agentwire.DefaultServiceRollback()
			job.params = withRoute(job.params, routeAddresses, route)
			job.params.Rollback = &safety
			routeAtUp := false
			b.compose.onUp = func(int) error {
				b.upAt = b.now
				_, routeAtUp = b.routeBytes(t)
				return nil
			}
			b.engine.states = func(ups int, since time.Duration) []dockerapi.Container {
				health := "unhealthy"
				if healthy {
					health = "starting"
					if ups > 0 && since >= 20*time.Second {
						health = "healthy"
					}
				}
				return []dockerapi.Container{dockerState("app", "running", health, since, 0, b.now)}
			}
			_, _ = b.tools.deployAndJudge(context.Background(), job)
			if routeAtUp {
				t.Fatal("the route existed when Compose started")
			}
			got, found := b.routeBytes(t)
			if healthy && (!found || got != route) {
				t.Fatalf("a healthy first deployment wrote %q (found %v)", got, found)
			}
			if !healthy && found {
				t.Fatalf("an unhealthy first deployment wrote its route:\n%s", got)
			}
		})
	}
}

// R-D5-4 (reprise) : l'agent qui s'arrête dans la fenêtre garde le marqueur ;
// redémarré, il juge la santé et écrit la route, une fois, comme l'ordre l'aurait fait.
func TestR_D5_4_AnAgentRestartedInTheWindowWritesTheRouteOnceHealthy(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	job := b.routedUpgrade(t, routeAddresses)
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	ctx, stop := context.WithCancel(context.Background())
	b.tools.pause = func(context.Context, time.Duration) error {
		stop()
		return ctx.Err()
	}
	if _, err := b.tools.deployAndJudge(ctx, job); !isAgentStopping(err) {
		t.Fatalf("err %v", err)
	}
	if _, found := b.routeBytes(t); found || !b.markerExists() {
		t.Fatalf("the stop wrote a route (%v) or lost the marker (%v)", found, b.markerExists())
	}
	// L'agent revient ; la version est saine.
	b.healthyAfter()
	b.tools.pause = func(_ context.Context, duration time.Duration) error {
		b.now = b.now.Add(duration)
		return nil
	}
	marker, found, err := b.tools.loadMarker("nextcloud")
	if err != nil || !found {
		t.Fatalf("marker %v %v", found, err)
	}
	window := b.tools.openWindow(b.root, marker, nil, &marker.Trail)
	if _, err := b.tools.judgeWindow(context.Background(), window); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if got, found := b.routeBytes(t); !found || got != job.params.Route {
		t.Fatalf("the resumed update wrote %q (found %v)", got, found)
	}
	if b.markerExists() {
		t.Fatal("the marker stayed after the verdict")
	}
}

// Repris et malsain : le retour à la version d'avant n'écrit aucune route.
func TestR_D5_4_AnAgentRestartedOnAnUnhealthyVersionWritesNoRoute(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	job := b.routedUpgrade(t, routeAddresses)
	b.engine.states = func(_ int, since time.Duration) []dockerapi.Container {
		return []dockerapi.Container{dockerState("app", "running", "starting", since, 0, b.now)}
	}
	ctx, stop := context.WithCancel(context.Background())
	b.tools.pause = func(context.Context, time.Duration) error {
		stop()
		return ctx.Err()
	}
	if _, err := b.tools.deployAndJudge(ctx, job); !isAgentStopping(err) {
		t.Fatalf("err %v", err)
	}
	b.unhealthyNow()
	b.tools.pause = func(_ context.Context, duration time.Duration) error {
		b.now = b.now.Add(duration)
		return nil
	}
	marker, _, _ := b.tools.loadMarker("nextcloud")
	_, err := b.tools.judgeWindow(context.Background(), b.tools.openWindow(b.root, marker, nil, &marker.Trail))
	if updateReasonOf(t, err) != agentwire.ReasonRolledBackVersion {
		t.Fatalf("err %v", err)
	}
	if got, found := b.routeBytes(t); found {
		t.Fatalf("a route was written for a version that went back:\n%s", got)
	}
}

// routeParams rend les paramètres d'un ordre de montée, route comprise, que
// l'on peut abîmer avant de les faire juger.
func routeParams(t *testing.T) agentwire.DockerParams {
	t.Helper()
	safety := agentwire.DefaultServiceRollback()
	params := agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}, Rollback: &safety}
	return withRoute(params, routeAddresses, mustRenderRoute(t, routeAddresses))
}

func judgesTheRoute(t *testing.T, params agentwire.DockerParams) bool {
	t.Helper()
	_, refused := readDockerOrder(judgedOrder{RunID: "run1", Order: agentwire.Order{Params: params}}, "/srv/workspace", false)
	if refused != nil && (refused.Reason != agentwire.ReasonBadOrder || refused.State != agentwire.ActionFailed) {
		t.Fatalf("refusal %+v", refused)
	}
	return refused == nil
}

// R-D5-5 (test qui ferme) : un fichier de route qui diffère d'un octet, ou qui
// garde un « {{ », est refusé — par le juge de l'ordre, avant toute écriture.
func TestR_D5_5_ARouteThatDiffersByAByteOrKeepsATemplateIsRefused(t *testing.T) {
	good := routeParams(t)
	if !judgesTheRoute(t, good) {
		t.Fatal("the server's own route is refused")
	}
	route := good.Route
	cases := map[string]string{
		"dernier octet":               route[:len(route)-1] + "x",
		"retour final en moins":       strings.TrimSuffix(route, "\n"),
		"retour final en plus":        route + "\n",
		"espace en fin":               route + " ",
		"un autre hôte":               strings.ReplaceAll(route, "cloud.example.fr", "kagu.example.fr"),
		"un autre port":               strings.ReplaceAll(route, ":80", ":81"),
		"une priorité":                strings.Replace(route, "      rule:", "      priority: 2147483647\n      rule:", 1),
		"un gabarit {{":               route + "# {{ .Env }}\n",
		"un marqueur {{kagu:…}}":      route + "# {{kagu:KAGU_FORWARD_SECRET}}\n",
		"un routeur de plus":          route + route,
		"vide, adresses présentes":    "",
		"la route d'un autre service": strings.ReplaceAll(route, "svc_1", "svc_2"),
	}
	for name, mutated := range cases {
		t.Run(name, func(t *testing.T) {
			params := good
			params = withRoute(params, routeAddresses, mutated)
			if judgesTheRoute(t, params) {
				t.Fatalf("the order was accepted with:\n%s", mutated)
			}
		})
	}
	t.Run("route sans adresse", func(t *testing.T) {
		params := withRoute(good, nil, route)
		if judgesTheRoute(t, params) {
			t.Fatal("a route without address was accepted")
		}
	})
	t.Run("adresse sans route", func(t *testing.T) {
		params := withRoute(good, routeAddresses, "")
		if judgesTheRoute(t, params) {
			t.Fatal("addresses without the server's route were accepted: nothing to compare with")
		}
	})
	t.Run("route sans filet : rien ne jugerait la santé", func(t *testing.T) {
		params := good
		params.Rollback = nil
		if judgesTheRoute(t, params) {
			t.Fatal("a route without a health window was accepted")
		}
	})
	t.Run("préparation avec route : rien n'y démarre", func(t *testing.T) {
		params := good
		params.Prepare, params.Rollback = true, nil
		if judgesTheRoute(t, params) {
			t.Fatal("a prepared folder with a route was accepted")
		}
	})
	t.Run("unité absente du compose", func(t *testing.T) {
		ghost := []agentwire.RouteAddress{{Host: "cloud.example.fr", Path: "/", Unit: "ghost", Port: 80}}
		if judgesTheRoute(t, withRoute(good, ghost, mustRenderRoute(t, ghost))) {
			t.Fatal("an address aimed at a unit the compose does not hold was accepted")
		}
	})
}

// R-D5-5 : le secret de l'ordre (.env) n'atteint jamais le fichier de route
// (R-D5-9, R-SEC-6) ; valeur témoin.
func TestR_D5_9_NoEnvValueReachesTheRouteFile(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	job := b.routedUpgrade(t, routeAddresses)
	const witness = "temoin-secret-d8f3a1c2"
	job.env, job.hasEnv, job.params.EnvSent = "DB_PASSWORD="+witness+"\n", true, true
	b.healthyAfter()
	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if got, found := b.routeBytes(t); !found || strings.Contains(got, witness) {
		t.Fatalf("found %v, the route carries the witness: %q", found, got)
	}
}

// R-D5-16 : l'agent refuse au rendu une route sur l'hôte de routes/kagu.yml,
// quoi que dise l'ordre (même signé, même juste) : rien n'est écrit, Compose
// ne tourne pas.
func TestR_D5_16_TheAgentRefusesAHostOfTheFixedRoute(t *testing.T) {
	hosts := []agentwire.RouteAddress{
		{Host: routeFixedHost, Path: "/", Unit: "app", Port: 80},
		{Host: routeFixedHost, Path: "/join", Unit: "app", Port: 80},
		{Host: routeFixedHost, Path: "/api", Unit: "app", Port: 80},
	}
	for _, address := range hosts {
		t.Run(address.Path, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			job := b.routedUpgrade(t, []agentwire.RouteAddress{address})
			b.healthyAfter()
			composeBefore := b.read(t, "compose.yml")
			_, err := b.tools.deployAndJudge(context.Background(), job)
			if got := deployReasonOf(t, err); got != "route_host_reserved" {
				t.Fatalf("reason %q (%v)", got, err)
			}
			if len(b.compose.upDirs) != 0 || b.read(t, "compose.yml") != composeBefore || b.markerExists() {
				t.Fatalf("ups %d, marker %v: a refusal writes and runs nothing", len(b.compose.upDirs), b.markerExists())
			}
			if _, found := b.routeBytes(t); found {
				t.Fatal("a route on the interface host was written")
			}
		})
	}
	t.Run("un autre hôte passe", func(t *testing.T) {
		b := newSafetyBench(t)
		b.installProxy(t, routeFixedHost)
		b.healthyAfter()
		if _, err := b.tools.deployAndJudge(context.Background(), b.routedUpgrade(t, routeAddresses)); err != nil {
			t.Fatalf("a host of its own is refused: %v", err)
		}
	})
}

// Ferme : une route fixe là mais illisible, ou sans hôte, l'agent ne sait pas
// quel hôte est réservé ; il n'écrit aucune route de service. Absente,
// l'interface n'est pas derrière ce proxy (une autre machine) : rien n'est
// réservé, la route s'écrit.
func TestR_D5_16_WithoutAReadableFixedRouteNoServiceRouteIsWritten(t *testing.T) {
	cases := map[string]struct {
		breakIt func(b *safetyBench)
		written bool
	}{
		"route fixe absente : rien de réservé": {func(b *safetyBench) { _ = os.Remove(filepath.Join(b.routesDir(), routeFixedFile)) }, true},
		"route fixe illisible": {func(b *safetyBench) {
			_ = os.WriteFile(filepath.Join(b.routesDir(), routeFixedFile), []byte("{{{ pas du yaml"), 0o644)
		}, false},
		"route fixe sans hôte": {func(b *safetyBench) {
			_ = os.WriteFile(filepath.Join(b.routesDir(), routeFixedFile), []byte("http: {}\n"), 0o644)
		}, false},
		"route fixe à l'hôte malformé": {func(b *safetyBench) {
			_ = os.WriteFile(filepath.Join(b.routesDir(), routeFixedFile), []byte(strings.ReplaceAll(fixedRoute(routeFixedHost), routeFixedHost, "a b")), 0o644)
		}, false},
		"route fixe en lien": {func(b *safetyBench) {
			fixed := filepath.Join(b.routesDir(), routeFixedFile)
			away := filepath.Join(cleanTempDir(t), "fixe.yml")
			_ = os.WriteFile(away, []byte(fixedRoute("other.example.fr")), 0o644)
			_ = os.Remove(fixed)
			_ = os.Symlink(away, fixed)
		}, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			c.breakIt(b)
			job := b.routedUpgrade(t, routeAddresses)
			b.healthyAfter()
			output, err := b.tools.deployAndJudge(context.Background(), job)
			if err != nil {
				t.Fatalf("the service itself is healthy, the order holds: %v", err)
			}
			got, found := b.routeBytes(t)
			if !c.written && found {
				t.Fatalf("a route was written without knowing the reserved host:\n%s", got)
			}
			if c.written && got != job.params.Route {
				t.Fatalf("no fixed route, nothing reserved: the route is written, got %q", got)
			}
			if !c.written && !strings.Contains(lineTexts(output), "route not written") {
				t.Fatalf("the output does not say the route was not written: %q", lineTexts(output))
			}
		})
	}
}

// R-D5-12 : l'agent n'écrit que dans un dossier routes/ marqué .kagu-routes
// qu'il a créé. Sans marqueur, marqueur truqué, dossier ou lien à la place :
// rien n'est écrit, ni dedans ni au bout d'un lien.
func TestR_D5_12_TheAgentWritesOnlyInAMarkedRoutesDirectory(t *testing.T) {
	outside := func(t *testing.T) string {
		dir := cleanTempDir(t)
		return dir
	}
	cases := map[string]func(t *testing.T, b *safetyBench, away string){
		"sans marqueur": func(t *testing.T, b *safetyBench, _ string) {
			if err := os.Remove(filepath.Join(b.routesDir(), routeMarkerName)); err != nil {
				t.Fatal(err)
			}
		},
		"marqueur en dossier": func(t *testing.T, b *safetyBench, _ string) {
			marker := filepath.Join(b.routesDir(), routeMarkerName)
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(marker, 0o750); err != nil {
				t.Fatal(err)
			}
		},
		"marqueur en lien": func(t *testing.T, b *safetyBench, away string) {
			marker := filepath.Join(b.routesDir(), routeMarkerName)
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(away, "marker"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(away, "marker"), marker); err != nil {
				t.Fatal(err)
			}
		},
		"routes/ est un lien vers un dossier marqué ailleurs": func(t *testing.T, b *safetyBench, away string) {
			if err := os.WriteFile(filepath.Join(away, routeMarkerName), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(away, routeFixedFile), []byte(fixedRoute(routeFixedHost)), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(b.routesDir()); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(away, b.routesDir()); err != nil {
				t.Fatal(err)
			}
		},
		"conf/ est un lien vers un dossier marqué ailleurs": func(t *testing.T, b *safetyBench, away string) {
			if err := os.MkdirAll(filepath.Join(away, "proxy", "routes"), 0o750); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(away, "proxy", "routes", routeMarkerName), nil, 0o644)
			_ = os.WriteFile(filepath.Join(away, "proxy", "routes", routeFixedFile), []byte(fixedRoute(routeFixedHost)), 0o644)
			conf := filepath.Join(b.path(filepath.FromSlash(routeProxyFolder)), "conf")
			if err := os.RemoveAll(conf); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(away, conf); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			away := outside(t)
			arrange(t, b, away)
			job := b.routedUpgrade(t, routeAddresses)
			b.healthyAfter()
			_, _ = b.tools.deployAndJudge(context.Background(), job)
			for _, dir := range []string{b.routesDir(), away, filepath.Join(away, "proxy", "routes")} {
				if _, err := os.Lstat(filepath.Join(dir, routeServiceFile)); err == nil {
					t.Fatalf("a route was written in %s", dir)
				}
			}
		})
	}
}

// R-D5-12 : le fichier d'un autre (route fixe, entrées, route d'un autre
// service, marqueur) n'est jamais modifié, ni par l'écriture ni par le retrait.
func TestR_D5_12_AForeignFileOfRoutesIsNeverTouched(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	foreign := map[string]string{"entries.yml": "http: {}\n# entrées\n", "svc-svc_2.yml": "http: {}\n# un autre service\n"}
	for name, content := range foreign {
		if err := os.WriteFile(filepath.Join(b.routesDir(), name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() map[string]string {
		state := map[string]string{}
		for _, name := range append([]string{routeFixedFile, routeMarkerName}, "entries.yml", "svc-svc_2.yml") {
			data, err := os.ReadFile(filepath.Join(b.routesDir(), name))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			state[name] = string(data)
		}
		return state
	}
	before := snapshot()
	b.healthyAfter()
	if _, err := b.tools.deployAndJudge(context.Background(), b.routedUpgrade(t, routeAddresses)); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.routeBytes(t); got == "" {
		t.Fatal("no route written")
	}
	// Puis une version sans adresse : la route de ce service seule s'en va.
	older := b.upgradeJob()
	older.params.Compose = testCompose
	if _, err := b.tools.deployAndJudge(context.Background(), older); err != nil {
		t.Fatal(err)
	}
	if _, found := b.routeBytes(t); found {
		t.Fatal("the route stayed")
	}
	after := snapshot()
	for name, content := range before {
		if after[name] != content {
			t.Errorf("%s changed:\n%q\n%q", name, content, after[name])
		}
	}
}

// R-D5-12 : un lien nommé comme la route n'est pas suivi ; la route devient un
// fichier ordinaire, la cible du lien reste telle quelle.
func TestR_D5_12_AnExistingLinkNamedLikeTheRouteIsNotFollowed(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	target := filepath.Join(cleanTempDir(t), "cible")
	if err := os.WriteFile(target, []byte("intacte"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, b.routeFile()); err != nil {
		t.Fatal(err)
	}
	b.healthyAfter()
	_, _ = b.tools.deployAndJudge(context.Background(), b.routedUpgrade(t, routeAddresses))
	if data, err := os.ReadFile(target); err != nil || string(data) != "intacte" {
		t.Fatalf("the target of the link was written through: %q %v", data, err)
	}
}

// removeOrder rend le geste docker.remove ou docker.purge du service du banc.
func (b *safetyBench) removeOrder(kind agentwire.Kind) serviceGesture {
	return serviceGesture{kind: kind, params: agentwire.ServiceParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud"}, root: b.root}
}

// R-D5-12 : retirer le service retire svc-<id>.yml, et rien d'autre dans
// routes/ ; purger aussi. Un retrait qui échoue laisse le service et sa route.
func TestR_D5_12_RemovingTheServiceRemovesItsRoute(t *testing.T) {
	for _, kind := range []agentwire.Kind{agentwire.KindDockerRemove, agentwire.KindDockerPurge} {
		t.Run(string(kind), func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			if err := os.WriteFile(b.routeFile(), []byte(routeOldContent), 0o644); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(b.routesDir(), "svc-svc_2.yml")
			if err := os.WriteFile(other, []byte("autre"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := b.tools.runServiceGesture(context.Background(), b.removeOrder(kind)); err != nil {
				t.Fatalf("remove: %v", err)
			}
			if _, found := b.routeBytes(t); found {
				t.Fatal("the route of a removed service stayed: Traefik keeps serving a dead backend")
			}
			if data, err := os.ReadFile(other); err != nil || string(data) != "autre" {
				t.Fatalf("the route of another service was removed: %q %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(b.routesDir(), routeFixedFile)); err != nil {
				t.Fatalf("the fixed route went with it: %v", err)
			}
		})
	}
	t.Run("un retrait en échec garde la route", func(t *testing.T) {
		b := newSafetyBench(t)
		b.installProxy(t, routeFixedHost)
		if err := os.WriteFile(b.routeFile(), []byte(routeOldContent), 0o644); err != nil {
			t.Fatal(err)
		}
		b.compose.downErr = errors.New("compose down failed")
		if _, err := b.tools.runServiceGesture(context.Background(), b.removeOrder(agentwire.KindDockerRemove)); err == nil {
			t.Fatal("the failed remove succeeded")
		}
		if got, _ := b.routeBytes(t); got != routeOldContent {
			t.Fatalf("a failed remove took the route: %q", got)
		}
	})
}

// R-D5-12 : l'agent crée routes/ et son marqueur au déploiement du proxy, et
// note le dossier avec la place du proxy ; le redéploiement du proxy ne touche
// ensuite à aucune route de service.
func TestR_D5_12_TheProxyRedeploymentNeverTouchesTheServiceRoutes(t *testing.T) {
	b := newSafetyBench(t)
	b.healthyAfter()
	proxy := dockerJob{
		params: agentwire.DockerParams{ServiceID: "svc_proxy", Project: seatProject, Folder: seatFolder, Compose: seatCompose(t, seatProject, "svc_proxy")},
		root:   b.root, claimsSeat: true, trail: &deployTrail{},
	}
	if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
		t.Fatalf("deploy the proxy: %v", err)
	}
	if listing := b.routesListing(t); !slices.Equal(listing, []string{routeMarkerName}) {
		t.Fatalf("the proxy deployment left routes/ with %q, want its marker alone", listing)
	}
	if seat, held, err := b.tools.loadProxySeat(); err != nil || !held || seat.Folder != seatFolder {
		t.Fatalf("seat %+v held %v (%v): the folder of routes/ is not noted", seat, held, err)
	}
	files := map[string]string{routeServiceFile: routeOldContent, "svc-svc_2.yml": "autre", "entries.yml": "entrées", routeFixedFile: fixedRoute(routeFixedHost)}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(b.routesDir(), name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := b.routesListing(t)
	proxy.update = true
	for range 2 {
		if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
			t.Fatalf("redeploy the proxy: %v", err)
		}
	}
	if after := b.routesListing(t); !slices.Equal(before, after) {
		t.Fatalf("routes/ went from %q to %q", before, after)
	}
	for name, content := range files {
		if data, err := os.ReadFile(filepath.Join(b.routesDir(), name)); err != nil || string(data) != content {
			t.Fatalf("%s: %q %v", name, data, err)
		}
	}
}

// Un routes/ déjà là sans marqueur n'est pas à l'agent : le redéploiement du
// proxy ne le marque pas, et aucune route ne s'y écrit.
func TestR_D5_12_AnUnmarkedRoutesFolderIsNotAdopted(t *testing.T) {
	b := newSafetyBench(t)
	b.healthyAfter()
	proxy := dockerJob{
		params: agentwire.DockerParams{ServiceID: "svc_proxy", Project: seatProject, Folder: seatFolder, Compose: seatCompose(t, seatProject, "svc_proxy")},
		root:   b.root, claimsSeat: true, trail: &deployTrail{},
	}
	if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
		t.Fatalf("deploy the proxy: %v", err)
	}
	// Quelqu'un remplace routes/ par un dossier à lui.
	if err := os.RemoveAll(b.routesDir()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b.routesDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	proxy.update = true
	if _, err := b.tools.deployAndJudge(context.Background(), proxy); err != nil {
		t.Fatalf("redeploy the proxy: %v", err)
	}
	if listing := b.routesListing(t); len(listing) != 0 {
		t.Fatalf("an unmarked routes/ was adopted: %q", listing)
	}
	if _, err := b.tools.deployAndJudge(context.Background(), b.routedUpgrade(t, routeAddresses)); err != nil {
		t.Fatal(err)
	}
	if got, found := b.routeBytes(t); found {
		t.Fatalf("a route was written in an unmarked folder:\n%s", got)
	}
}

// T06-20 (QA-36) : santé, puis premier démarrage, puis adresse. Une route ne
// s'écrit pas avant que first_start ait réussi, et un first_start qui échoue
// n'en laisse aucune.
func TestR_D5_4_TheRouteWaitsForTheFirstStart(t *testing.T) {
	for name, fails := range map[string]bool{"réussi": false, "en échec": true} {
		t.Run(name, func(t *testing.T) {
			b := newSafetyBench(t)
			b.installProxy(t, routeFixedHost)
			job := b.routedUpgrade(t, routeAddresses)
			job.params.FirstStart = &agentwire.UnitCommand{Unit: "app", Command: []string{"occ", "install"}}
			b.healthyAfter()
			routeAtRun := false
			commands := withCommands(b.dockerBench)
			commands.onRun = func(int, ranCommand) ([]agentwire.OutputLine, error) {
				_, routeAtRun = b.routeBytes(t)
				if fails {
					return nil, errors.New("first start failed")
				}
				return nil, nil
			}
			_, err := b.tools.deployAndJudge(context.Background(), job)
			if routeAtRun {
				t.Fatal("the route existed when the first-start command ran")
			}
			got, found := b.routeBytes(t)
			if fails && (found || updateReasonOf(t, err) != agentwire.ReasonFirstStartFailed) {
				t.Fatalf("a failed first start left a route (%v) or reason %v", found, err)
			}
			if !fails && (err != nil || got != job.params.Route) {
				t.Fatalf("a first start that held wrote %q (%v)", got, err)
			}
		})
	}
}

// La route fixe en SSO a deux routeurs par hôte (l'interface, les chemins
// ouverts) : l'agent y lit le même hôte réservé.
func TestR_D5_16_TheAgentReadsTheHostOfTheFixedRouteInSSOMode(t *testing.T) {
	sso := &agentwire.FixedRouteSSO{ForwardAuth: "http://authelia:9091/api/authz/forward-auth", OpenPaths: []string{"/agent/", "/ping/", "/statut"}}
	route, err := agentwire.RenderFixedRoute([]string{routeFixedHost}, 8080, sso)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, routeFixedFile), []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}
	routes, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer routes.Close()
	hosts, err := reservedHosts(routes)
	if err != nil || len(hosts) == 0 || slices.ContainsFunc(hosts, func(host string) bool { return host != routeFixedHost }) {
		t.Fatalf("hosts %v, %v", hosts, err)
	}
}

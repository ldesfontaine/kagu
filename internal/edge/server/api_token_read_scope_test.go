package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// scopeBench est le banc de la portée des lectures (W-M10) : le projet blog
// (production, staging) de environmentBench, et dans chaque environnement un
// conteneur, une alerte et un ordre rattachés au service web.
type scopeBench struct {
	environmentBench
	// Les conteneurs de web, par environnement.
	productionContainer, stagingContainer string
}

func newScopeBench(t *testing.T) scopeBench {
	t.Helper()
	bench := scopeBench{environmentBench: newEnvironmentBench(t)}
	ctx := context.Background()
	inventory := func(id string, nameOf string) container.Observed {
		return container.Observed{
			ContainerID: strings.Repeat(id, 64), Name: nameOf, Group: "blog", Image: "ghost:5.0", ImageID: "sha256:" + strings.Repeat("1", 64),
			State: container.StateRunning, CreatedAt: testNow.Add(-48 * time.Hour),
		}
	}
	production, staging := inventory("a", "web-"+bench.production), inventory("b", "web-"+bench.staging)
	report := container.Report{Engine: &container.EngineReport{Present: true, Version: "29.8.0", APIVersion: "1.56"}, Complete: true, Inventory: []container.Observed{production, staging}}
	if err := bench.containers.Record(ctx, machine.LocalID, report); err != nil {
		t.Fatal(err)
	}
	bench.productionContainer, bench.stagingContainer = container.ID(machine.LocalID, production.ContainerID), container.ID(machine.LocalID, staging.ContainerID)
	for _, scoped := range []struct{ service, container, name string }{
		{bench.web, bench.productionContainer, "web-" + bench.production},
		{bench.stagingWeb, bench.stagingContainer, "web-" + bench.staging},
	} {
		bench.alerts.Open(ctx, alert.Fact{
			Kind: alert.KindServiceUnhealthy, Severity: alert.SeverityAttention, Object: alert.Object{Kind: alert.ObjectContainer, ID: scoped.container, Name: scoped.name},
			MachineID: machine.LocalID, ServiceID: scoped.service,
		})
	}
	// Un fait du serveur : ni machine ni service, aucun jeton limité ne le voit.
	bench.alerts.Open(ctx, alert.Fact{Kind: alert.KindClockUnsynced, Severity: alert.SeverityAttention, Object: alert.Object{Kind: alert.ObjectServer, ID: "server", Name: "server"}})
	local, err := bench.machines.Get(ctx, machine.LocalID)
	if err != nil {
		t.Fatal(err)
	}
	for index, service := range []string{bench.web, bench.stagingWeb} {
		run := action.Run{
			ID: "e1e1e1e1e1e1e1e" + string(rune('1'+index)), Kind: agentwire.KindAgentPing, MachineID: machine.LocalID, MachineName: local.Name, AgentID: local.Agent.ID, ServiceID: service,
			State: action.StateSent, NotAfter: testNow.Add(action.OrderLifetime), RequestedAt: testNow, RequestedBy: "operator:" + testSessionID, RequestedByLabel: testUsername,
		}
		if _, err := bench.db.InsertRun(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	return bench
}

// get lit une route avec un jeton et rend le corps, 200 exigé.
func (b scopeBench) get(t *testing.T, path, bearer string) string {
	t.Helper()
	got := callBearer(b.Server, path, bearer)
	if got.Code != http.StatusOK {
		t.Fatalf("GET %s : %d %s", path, got.Code, got.Body.String())
	}
	return got.Body.String()
}

// W-M10, R-A4-17 : un jeton limité à blog/staging ne voit aucun objet de
// blog/production dans l'audit, les alertes, les ordres, les comptes, les
// conteneurs ni les services ; un jeton sans limite voit les deux, et une
// ligne d'audit sans objet de portée ne lui revient qu'à lui.
func TestR_A4_17_AStagingTokenSeesNoObjectOfProductionInAnyList(t *testing.T) {
	bench := newScopeBench(t)
	staging := bench.issue(t, "staging", environmentReach(bench.staging))
	everything := bench.issue(t, "tout", apitoken.Reach{})

	production := []string{bench.web, bench.wiki, bench.docs, bench.production, "web-" + bench.production, bench.productionContainer}
	for _, path := range []string{"/api/audit", "/api/alerts", "/api/actions", "/api/containers", "/api/directory/services"} {
		limited, unlimited := bench.get(t, path, staging), bench.get(t, path, everything)
		for _, id := range production {
			if strings.Contains(limited, id) {
				t.Errorf("GET %s : le jeton de staging lit %q de production : %s", path, id, limited)
			}
		}
		// Témoin : sans limite, la production est là, et le staging reste visible du jeton limité.
		if !strings.Contains(unlimited, production[0]) && !strings.Contains(unlimited, "web-"+bench.production) && !strings.Contains(unlimited, bench.productionContainer) {
			t.Errorf("GET %s : le jeton sans limite ne lit pas la production : %s", path, unlimited)
		}
		if !strings.Contains(limited, bench.stagingWeb) && !strings.Contains(limited, "web-"+bench.staging) && !strings.Contains(limited, bench.stagingContainer) {
			t.Errorf("GET %s : le jeton de staging ne lit pas son propre staging : %s", path, limited)
		}
	}

	t.Run("counts", func(t *testing.T) {
		var limited, unlimited struct {
			Containers struct {
				Total int `json:"total"`
			} `json:"containers"`
			Alerts struct {
				Open int `json:"open"`
			} `json:"alerts"`
			Projects int `json:"projects"`
		}
		if err := json.Unmarshal([]byte(bench.get(t, "/api/counts", staging)), &limited); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(bench.get(t, "/api/counts", everything)), &unlimited); err != nil {
			t.Fatal(err)
		}
		if unlimited.Containers.Total != 2 || limited.Containers.Total != 1 {
			t.Errorf("conteneurs : %d sans limite, %d pour staging, 2 et 1 attendus", unlimited.Containers.Total, limited.Containers.Total)
		}
		if unlimited.Alerts.Open != 3 || limited.Alerts.Open != 1 {
			t.Errorf("alertes ouvertes : %d sans limite, %d pour staging, 3 et 1 attendus", unlimited.Alerts.Open, limited.Alerts.Open)
		}
		if limited.Projects != 0 {
			t.Errorf("projets : %d, blog n'a qu'un de ses deux environnements dans la portée", limited.Projects)
		}
		if body := bench.get(t, "/api/counts", staging); strings.Contains(body, "certificates") || strings.Contains(body, "updates") {
			t.Errorf("un compte que la portée ne sait pas faire est rendu à un jeton limité : %s", body)
		}
	})

	t.Run("audit rows without an object of scope", func(t *testing.T) {
		var limited, unlimited auditResponse
		decodeBody(t, bench.get(t, "/api/audit?limit=200", staging), &limited)
		decodeBody(t, bench.get(t, "/api/audit?limit=200", everything), &unlimited)
		if !slices.ContainsFunc(unlimited.Events, func(event auditEventJSON) bool { return event.ObjectKind == string(audit.ObjectAPIToken) }) {
			t.Fatal("le banc n'a écrit aucune ligne sans objet de portée (la création d'un jeton)")
		}
		for _, event := range limited.Events {
			if !slices.Contains([]string{string(audit.ObjectService), string(audit.ObjectEnvironment), string(audit.ObjectMachine)}, event.ObjectKind) {
				t.Errorf("une ligne d'audit sans objet de portée est rendue à un jeton limité : %+v", event)
			}
		}
	})

	t.Run("one object", func(t *testing.T) {
		for path, want := range map[string]int{
			"/api/containers/" + bench.productionContainer:              http.StatusForbidden,
			"/api/containers/" + bench.stagingContainer:                 http.StatusOK,
			"/api/directory/services/" + bench.web + "/releases":        http.StatusForbidden,
			"/api/directory/services/" + bench.stagingWeb + "/releases": http.StatusOK,
			"/api/services/" + bench.web + "/diagnosis":                 http.StatusForbidden,
			"/api/services/" + bench.stagingWeb + "/diagnosis":          http.StatusOK,
			"/api/environments/" + bench.production:                     http.StatusForbidden,
			"/api/environments/" + bench.staging:                        http.StatusOK,
			"/api/directory/projects/" + bench.projectID:                http.StatusForbidden,
			"/api/directory/services/inconnu/variables":                 http.StatusForbidden,
			"/api/directory/gaps":                                       http.StatusForbidden,
			"/api/manifest/export":                                      http.StatusForbidden,
		} {
			if got := callBearer(bench.Server, path, staging); got.Code != want {
				t.Errorf("GET %s : %d %s, %d attendu", path, got.Code, got.Body.String(), want)
			} else if want == http.StatusForbidden && errorCode(t, got) != codeAPITokenOutOfScope {
				t.Errorf("GET %s : refus %q, out_of_scope attendu", path, errorCode(t, got))
			}
		}
		if got := callBearer(bench.Server, "/api/directory/gaps", everything); got.Code != http.StatusOK {
			t.Errorf("sans limite, les écarts se lisent : %d %s", got.Code, got.Body.String())
		}
	})

	t.Run("a token limited to machines", func(t *testing.T) {
		none := bench.issue(t, "aucune machine", apitoken.Reach{OnlyMachines: true})
		one := bench.issue(t, "locale", apitoken.Reach{OnlyMachines: true, Machines: []string{machine.LocalID}})
		for _, path := range []string{"/api/containers", "/api/directory/services", "/api/actions", "/api/alerts"} {
			if body := bench.get(t, path, none); strings.Contains(body, bench.web) || strings.Contains(body, bench.productionContainer) || strings.Contains(body, "web-"+bench.production) {
				t.Errorf("GET %s : un jeton sans machine lit un objet : %s", path, body)
			}
			if body := bench.get(t, path, one); !strings.Contains(body, bench.web) && !strings.Contains(body, bench.productionContainer) && !strings.Contains(body, "web-"+bench.production) {
				t.Errorf("GET %s : un jeton de la machine locale ne lit pas ses objets : %s", path, body)
			}
		}
	})
}

func decodeBody(t *testing.T, body string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatalf("%v : %s", err, body)
	}
}

// R-A4-17 : un jeton limité ne lit pas une lecture dont le serveur ne sait pas
// juger les objets (Unscoped), et chaque lecture qui l'est le dit au registre.
func TestR_A4_17_AnUnscopedReadingIsClosedToALimitedToken(t *testing.T) {
	bench := newScopeBench(t)
	staging := bench.issue(t, "staging", environmentReach(bench.staging))
	everything := bench.issue(t, "tout", apitoken.Reach{})
	closedToLimited := 0
	for _, reading := range verb.Default.Readings() {
		if !reading.Token || !reading.Unscoped || strings.Contains(reading.Route, "{") || strings.HasPrefix(reading.Route, "POST") {
			continue
		}
		closedToLimited++
		path := strings.TrimPrefix(reading.Route, "GET ")
		if got := callBearer(bench.Server, path, staging); got.Code != http.StatusForbidden || errorCode(t, got) != codeAPITokenOutOfScope {
			t.Errorf("%s : %d %s, 403 out_of_scope attendu pour un jeton limité", reading.Route, got.Code, got.Body.String())
		}
		if got := callBearer(bench.Server, path, everything); got.Code == http.StatusForbidden {
			t.Errorf("%s : un jeton sans limite la lit : %d %s", reading.Route, got.Code, got.Body.String())
		}
	}
	if closedToLimited == 0 {
		t.Fatal("aucune lecture sans portée au registre : la garde ne teste rien")
	}
}

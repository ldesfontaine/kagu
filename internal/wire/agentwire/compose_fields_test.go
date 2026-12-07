package agentwire

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
)

// newUnitFields : les quatre champs de T06-08, posés sur une unité par
// withNewFields.
type newUnitFields struct {
	Env       map[string]string
	Expose    []string
	DependsOn []string
	Health    *ComposeHealth
}

func withNewFields(unit ComposeUnit, fields newUnitFields) ComposeUnit {
	unit.Env, unit.Expose, unit.DependsOn, unit.Health = fields.Env, fields.Expose, fields.DependsOn, fields.Health
	return unit
}

// appWithDatabase : le critère « un service app + base se déploie : la base
// démarre, l'application attend qu'elle soit saine ». db a un contrôle de
// santé, cache n'en a pas.
func appWithDatabase(t *testing.T) []ComposeUnit {
	t.Helper()
	app := withNewFields(ComposeUnit{Name: "app", Image: "ghost:5.96.0", Ports: []string{"8080:2368"}, DataMounts: todayMount("app", "/var/lib/ghost/content")}, newUnitFields{
		Env: map[string]string{
			"url": "https://blog.example.org", "database__client": "mysql",
			"APP_PORT": "2368", "DB_HOST": "db", "EMPTY": "",
		},
		Expose:    []string{"9000", "9001/udp"},
		DependsOn: []string{"db", "cache"},
	})
	db := withNewFields(ComposeUnit{Name: "db", Image: "mysql:8.4.2"}, newUnitFields{
		Health: &ComposeHealth{Test: []string{"mysqladmin", "ping", "-h", "localhost"}, IntervalSeconds: 10, TimeoutSeconds: 5, Retries: 5, StartPeriodSeconds: 30},
	})
	return []ComposeUnit{app, db, {Name: "cache", Image: "redis:7.4"}}
}

func renderedServices(t *testing.T, compose []byte) map[string]map[string]any {
	t.Helper()
	var read struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(compose, &read); err != nil {
		t.Fatal(err)
	}
	return read.Services
}

// Les quatre champs se rendent par l'encodeur, dans la forme de la fiche :
// environment trié et toujours en texte, expose en texte, depends_on en
// forme longue avec sa condition, healthcheck en forme CMD.
func TestRenderCompose_RendersTheFourFields(t *testing.T) {
	compose, _, err := RenderCompose("blog", "svc_1", appWithDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	goldentest.Compare(t, filepath.Join(composeGoldenDir, "fields", "app-db.yml"), string(compose))
	if strings.ContainsRune(string(compose), '$') {
		t.Fatalf("a $ in the rendered file:\n%s", compose)
	}
	services := renderedServices(t, compose)
	app := services["app"]

	environment, _ := app["environment"].(map[string]any)
	for key, want := range map[string]string{"url": "https://blog.example.org", "database__client": "mysql", "APP_PORT": "2368", "DB_HOST": "db", "EMPTY": ""} {
		// Une valeur reste du texte : « 2368 » ou « yes » nus changeraient de type.
		if got, isText := environment[key].(string); !isText || got != want {
			t.Errorf("environment %s = %#v, want %q", key, environment[key], want)
		}
	}
	if order := keyOrder(t, compose, "    environment:\n", []string{"APP_PORT", "DB_HOST", "EMPTY", "database__client", "url"}); !slices.IsSorted(order) {
		t.Errorf("environment is not sorted: %v\n%s", order, compose)
	}
	if expose, _ := app["expose"].([]any); fmt.Sprint(expose) != "[9000 9001/udp]" || !strings.Contains(string(compose), `- "9000"`) {
		t.Errorf("expose %#v\n%s", app["expose"], compose)
	}
	conditions := map[string]string{}
	dependsOn, _ := app["depends_on"].(map[string]any)
	for name, raw := range dependsOn {
		entry, _ := raw.(map[string]any)
		conditions[name], _ = entry["condition"].(string)
	}
	if conditions["db"] != "service_healthy" || conditions["cache"] != "service_started" || len(conditions) != 2 {
		t.Errorf("depends_on %v: db has a health check, cache has none", conditions)
	}

	health, _ := services["db"]["healthcheck"].(map[string]any)
	if test := fmt.Sprint(health["test"]); test != "[CMD mysqladmin ping -h localhost]" {
		t.Errorf("healthcheck test %s", test)
	}
	for key, want := range map[string]time.Duration{"interval": 10 * time.Second, "timeout": 5 * time.Second, "start_period": 30 * time.Second} {
		text, _ := health[key].(string)
		if got, err := time.ParseDuration(text); err != nil || got != want {
			t.Errorf("healthcheck %s = %#v, want %s", key, health[key], want)
		}
	}
	if health["retries"] != 5 {
		t.Errorf("healthcheck retries %#v", health["retries"])
	}
	for _, unit := range []string{"cache"} {
		for _, key := range []string{"environment", "expose", "depends_on", "healthcheck"} {
			if _, found := services[unit][key]; found {
				t.Errorf("%s renders %s without declaring it", unit, key)
			}
		}
	}
	if err := CheckCompose(string(compose), "blog", "svc_1", []string{"app"}, nil); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
}

// keyOrder rend les clés du bloc qui suit header, dans l'ordre du texte.
func keyOrder(t *testing.T, compose []byte, header string, keys []string) []string {
	t.Helper()
	_, block, found := strings.Cut(string(compose), header)
	if !found {
		t.Fatalf("no %q in\n%s", header, compose)
	}
	type position struct {
		key   string
		index int
	}
	var positions []position
	for _, key := range keys {
		positions = append(positions, position{key, strings.Index(block, "      "+key+":")})
	}
	slices.SortFunc(positions, func(a, b position) int { return a.index - b.index })
	order := make([]string, 0, len(positions))
	for _, item := range positions {
		order = append(order, item.key)
	}
	return order
}

// Chaque borne de la fiche (D1 §5) : en dedans, rendu ; au-delà, le refus du
// champ, jamais une écriture.
func TestRenderCompose_TheFourFieldsHoldTheirBounds(t *testing.T) {
	manyKeys := func(count int) map[string]string {
		env := make(map[string]string, count)
		for index := range count {
			env[fmt.Sprintf("K%02d", index)] = "v"
		}
		return env
	}
	health := func(change func(*ComposeHealth)) *ComposeHealth {
		h := &ComposeHealth{Test: []string{"true"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3, StartPeriodSeconds: 0}
		change(h)
		return h
	}
	cases := []struct {
		name   string
		fields newUnitFields
		want   error
	}{
		{"env : clé de 64 caractères", newUnitFields{Env: map[string]string{"A" + strings.Repeat("b", 63): "x"}}, nil},
		{"env : minuscules", newUnitFields{Env: map[string]string{"database__connection__password": "x"}}, nil},
		{"env : 64 clés", newUnitFields{Env: manyKeys(64)}, nil},
		{"env : valeur de 256 octets", newUnitFields{Env: map[string]string{"A": strings.Repeat("é", 128)}}, nil},
		{"env : clé de 65 caractères", newUnitFields{Env: map[string]string{"A" + strings.Repeat("b", 64): "x"}}, ErrComposeEnv},
		{"env : 65 clés", newUnitFields{Env: manyKeys(65)}, ErrComposeEnv},
		{"env : clé qui commence par un chiffre", newUnitFields{Env: map[string]string{"1A": "x"}}, ErrComposeEnv},
		{"env : clé à tiret", newUnitFields{Env: map[string]string{"A-B": "x"}}, ErrComposeEnv},
		{"env : clé vide", newUnitFields{Env: map[string]string{"": "x"}}, ErrComposeEnv},
		{"env : clé qui ajoute une ligne", newUnitFields{Env: map[string]string{"A\nprivileged": "true"}}, ErrComposeEnv},
		{"env : valeur de 257 octets", newUnitFields{Env: map[string]string{"A": strings.Repeat("x", 257)}}, ErrComposeEnv},
		{"env : retour à la ligne", newUnitFields{Env: map[string]string{"A": "x\nprivileged: true"}}, ErrComposeEnv},
		{"env : retour chariot", newUnitFields{Env: map[string]string{"A": "x\ry"}}, ErrComposeEnv},
		{"env : octet nul", newUnitFields{Env: map[string]string{"A": "x\x00y"}}, ErrComposeEnv},
		// Le serveur a remplacé ${address} et ${proxy_subnet} avant le rendu :
		// RenderCompose ne voit, et n'écrit, aucun « $ ».
		{"env : ${address} non remplacé", newUnitFields{Env: map[string]string{"URL": "https://${address}"}}, ErrComposeEnv},
		{"env : ${proxy_subnet} non remplacé", newUnitFields{Env: map[string]string{"TRUSTED": "${proxy_subnet}"}}, ErrComposeEnv},
		{"env : $ échappé", newUnitFields{Env: map[string]string{"A": "$$x"}}, ErrComposeEnv},
		{"env : $ seul", newUnitFields{Env: map[string]string{"A": "x$y"}}, ErrComposeEnv},

		{"expose : port", newUnitFields{Expose: []string{"9000"}}, nil},
		{"expose : port et protocole", newUnitFields{Expose: []string{"53/udp", "80/tcp"}}, nil},
		{"expose : avec hôte", newUnitFields{Expose: []string{"8080:80"}}, ErrComposeExpose},
		{"expose : zéro", newUnitFields{Expose: []string{"0"}}, ErrComposeExpose},
		{"expose : trop grand", newUnitFields{Expose: []string{"65536"}}, ErrComposeExpose},
		{"expose : sctp", newUnitFields{Expose: []string{"80/sctp"}}, ErrComposeExpose},
		{"expose : plage", newUnitFields{Expose: []string{"8000-8009"}}, ErrComposeExpose},
		{"expose : $", newUnitFields{Expose: []string{"${PORT}"}}, ErrComposeExpose},
		{"expose : 65 ports", newUnitFields{Expose: manyPorts(65)}, ErrComposeExpose},

		{"depends_on : une autre unité", newUnitFields{DependsOn: []string{"db"}}, nil},
		{"depends_on : soi-même", newUnitFields{DependsOn: []string{"app"}}, ErrComposeDependsOn},
		{"depends_on : une unité absente", newUnitFields{DependsOn: []string{"redis"}}, ErrComposeDependsOn},
		{"depends_on : deux fois", newUnitFields{DependsOn: []string{"db", "db"}}, ErrComposeDependsOn},
		{"depends_on : vide", newUnitFields{DependsOn: []string{""}}, ErrComposeDependsOn},
		{"depends_on : hors forme", newUnitFields{DependsOn: []string{"db\n    privileged: true"}}, ErrComposeDependsOn},

		{"health : bornes basses", newUnitFields{Health: health(func(h *ComposeHealth) {
			h.IntervalSeconds, h.TimeoutSeconds, h.Retries, h.StartPeriodSeconds = 5, 1, 1, 0
		})}, nil},
		{"health : bornes hautes", newUnitFields{Health: health(func(h *ComposeHealth) {
			h.IntervalSeconds, h.TimeoutSeconds, h.Retries, h.StartPeriodSeconds = 300, 60, 20, 600
		})}, nil},
		{"health : intervalle 4 s", newUnitFields{Health: health(func(h *ComposeHealth) { h.IntervalSeconds = 4 })}, ErrComposeHealth},
		{"health : intervalle 301 s", newUnitFields{Health: health(func(h *ComposeHealth) { h.IntervalSeconds = 301 })}, ErrComposeHealth},
		{"health : délai 0 s", newUnitFields{Health: health(func(h *ComposeHealth) { h.TimeoutSeconds = 0 })}, ErrComposeHealth},
		{"health : délai 61 s", newUnitFields{Health: health(func(h *ComposeHealth) { h.TimeoutSeconds = 61 })}, ErrComposeHealth},
		{"health : 0 essai", newUnitFields{Health: health(func(h *ComposeHealth) { h.Retries = 0 })}, ErrComposeHealth},
		{"health : 21 essais", newUnitFields{Health: health(func(h *ComposeHealth) { h.Retries = 21 })}, ErrComposeHealth},
		{"health : démarrage négatif", newUnitFields{Health: health(func(h *ComposeHealth) { h.StartPeriodSeconds = -1 })}, ErrComposeHealth},
		{"health : démarrage 601 s", newUnitFields{Health: health(func(h *ComposeHealth) { h.StartPeriodSeconds = 601 })}, ErrComposeHealth},
		{"health : sans test", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = nil })}, ErrComposeHealth},
		{"health : CMD-SHELL", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"CMD-SHELL", "curl -f http://localhost || exit 1"} })}, ErrComposeHealth},
		{"health : CMD répété", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"CMD", "true"} })}, ErrComposeHealth},
		{"health : NONE", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"NONE"} })}, ErrComposeHealth},
		{"health : argument vide", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"curl", ""} })}, ErrComposeHealth},
		{"health : retour à la ligne", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"curl\nprivileged: true"} })}, ErrComposeHealth},
		{"health : $", newUnitFields{Health: health(func(h *ComposeHealth) { h.Test = []string{"curl", "http://localhost:${PORT}"} })}, ErrComposeHealth},
	}
	for _, c := range cases {
		units := []ComposeUnit{withNewFields(ComposeUnit{Name: "app", Image: "nginx:1.27.1"}, c.fields), {Name: "db", Image: "postgres:16.4"}}
		compose, _, err := RenderCompose("blog", "svc_1", units)
		if !errors.Is(err, c.want) || (c.want != nil && compose != nil) {
			t.Errorf("%s: %v, want %v\n%s", c.name, err, c.want, compose)
		}
	}
}

func manyPorts(count int) []string {
	ports := make([]string, 0, count)
	for index := range count {
		ports = append(ports, fmt.Sprint(9000+index))
	}
	return ports
}

// L'agent relit les quatre champs et rend à nouveau : ce que le serveur ne
// rendrait pas de ces valeurs est refusé, même signé (R-D1-2).
func TestR_D1_2_TheAgentRereadsTheFourFields(t *testing.T) {
	rendered, dataDirs, err := RenderCompose("blog", "svc_1", appWithDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	compose := string(rendered)
	if err := CheckCompose(compose, "blog", "svc_1", dataDirs, nil); err != nil {
		t.Fatalf("the rendered file is refused: %v", err)
	}
	variants := map[string][2]string{
		"condition sans contrôle de santé": {"condition: service_started", "condition: service_healthy"},
		"condition abaissée":               {"condition: service_healthy", "condition: service_started"},
		"condition terminée":               {"condition: service_healthy", "condition: service_completed_successfully"},
		"CMD devenu CMD-SHELL":             {"- CMD\n", "- CMD-SHELL\n"},
		"contrôle désactivé":               {"    healthcheck:\n", "    healthcheck:\n      disable: true\n"},
		"intervalle hors borne":            {"interval: 10s", "interval: 1s"},
		"valeur nue":                       {`APP_PORT: "2368"`, "APP_PORT: 2368"},
		"environnement en désordre":        {"      APP_PORT: \"2368\"\n      DB_HOST: \"db\"\n", "      DB_HOST: \"db\"\n      APP_PORT: \"2368\"\n"},
		"environnement en liste":           {"    environment:\n      APP_PORT: \"2368\"\n", "    environment:\n      - APP_PORT=2368\n"},
		"expose avec hôte":                 {`- "9000"`, `- "8080:9000"`},
		"dépendance hors du service":       {"      db:\n        condition:", "      evil:\n        condition:"},
		"dépendance qui redémarre":         {"        condition: service_healthy\n", "        condition: service_healthy\n        restart: true\n"},
	}
	for name, change := range variants {
		if !strings.Contains(compose, change[0]) {
			t.Errorf("%s: %q is not in the rendered file (adapter la variante au rendu)\n%s", name, change[0], compose)
			continue
		}
		variant := strings.Replace(compose, change[0], change[1], 1)
		if err := CheckCompose(variant, "blog", "svc_1", dataDirs, nil); !errors.Is(err, ErrComposeNotOurs) {
			t.Errorf("%s: accepted (%v)\n%s", name, err, variant)
		}
	}
}

// R-D1-3, côté agent : le fichier que le serveur rend avec ${address}
// remplacé (le doré du serveur) est accepté tel quel ; le même fichier avec
// le marqueur laissé est refusé. L'agent ne remplace rien.
func TestR_D1_3_TheAgentAcceptsTheRenderedAddressAndRefusesTheMarker(t *testing.T) {
	golden, err := os.ReadFile(filepath.Join(composeGoldenDir, "fields", "address.yml")) // #nosec G304 -- un fichier de testdata.
	if err != nil {
		t.Fatal(err)
	}
	const project, serviceID = "nextcloud", "svc_00000000000000b1"
	dataDirs := []string{"app"}
	if err := CheckCompose(string(golden), project, serviceID, dataDirs, nil); err != nil {
		t.Fatalf("the agent refuses the rendered file: %v", err)
	}
	left := strings.Replace(string(golden), "https://cloud.example.org/ou/cloud.example.org", "https://${address}/ou/${address}", 1)
	if left == string(golden) {
		t.Fatal("the golden file no longer carries the address")
	}
	if err := CheckCompose(left, project, serviceID, dataDirs, nil); err == nil {
		t.Fatal("the agent accepted a marker left in the file")
	}
}

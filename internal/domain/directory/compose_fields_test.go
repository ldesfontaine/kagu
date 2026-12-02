package directory

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// composeFields : les quatre champs de T06-08, posés sur une unité par
// withComposeFields.
type composeFields struct {
	Env       map[string]string
	Expose    []string
	DependsOn []string
	Health    *agentwire.ComposeHealth
}

func withComposeFields(unit UnitDefinition, fields composeFields) UnitDefinition {
	unit.Env, unit.Expose, unit.DependsOn, unit.Health = fields.Env, fields.Expose, fields.DependsOn, fields.Health
	return unit
}

// Une clé de refus par champ, comme directory.ports_invalid.
const (
	keyEnvInvalid       = "directory.env_invalid"
	keyExposeInvalid    = "directory.expose_invalid"
	keyDependsOnInvalid = "directory.depends_on_invalid"
	keyHealthInvalid    = "directory.health_invalid"
)

// D1 §5 : chaque champ et sa borne, jugés à la déclaration. La forme est
// celle que le rendu rejuge (agentwire) : l'annuaire refuse d'abord, avec la
// clé que la fiche traduit.
func TestValidate_TheFourFieldsHoldTheirBounds(t *testing.T) {
	manyKeys := func(count int) map[string]string {
		env := make(map[string]string, count)
		for index := range count {
			env[fmt.Sprintf("K%02d", index)] = "v"
		}
		return env
	}
	health := func(change func(*agentwire.ComposeHealth)) *agentwire.ComposeHealth {
		h := &agentwire.ComposeHealth{Test: []string{"pg_isready"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3}
		change(h)
		return h
	}
	cases := []struct {
		name   string
		fields composeFields
		want   string
	}{
		{"env : ${address}", composeFields{Env: map[string]string{"APP_URL": "https://${address}/"}}, ""},
		{"env : ${proxy_subnet}", composeFields{Env: map[string]string{"TRUSTED_PROXIES": "${proxy_subnet}"}}, ""},
		{"env : les deux", composeFields{Env: map[string]string{"A": "${address} ${proxy_subnet}"}}, ""},
		{"env : minuscules", composeFields{Env: map[string]string{"database__connection__password": "x"}}, ""},
		{"env : 64 clés", composeFields{Env: manyKeys(64)}, ""},
		{"env : 65 clés", composeFields{Env: manyKeys(65)}, keyEnvInvalid},
		{"env : clé hors motif", composeFields{Env: map[string]string{"1A": "x"}}, keyEnvInvalid},
		{"env : clé de 65 caractères", composeFields{Env: map[string]string{"A" + strings.Repeat("b", 64): "x"}}, keyEnvInvalid},
		{"env : valeur de 257 octets", composeFields{Env: map[string]string{"A": strings.Repeat("x", 257)}}, keyEnvInvalid},
		{"env : retour à la ligne", composeFields{Env: map[string]string{"A": "x\ny"}}, keyEnvInvalid},
		{"env : autre variable", composeFields{Env: map[string]string{"A": "${DB_PASSWORD}"}}, keyEnvInvalid},
		{"env : $ nu", composeFields{Env: map[string]string{"A": "$address"}}, keyEnvInvalid},
		{"env : $ échappé", composeFields{Env: map[string]string{"A": "$$"}}, keyEnvInvalid},
		{"env : casse", composeFields{Env: map[string]string{"A": "${ADDRESS}"}}, keyEnvInvalid},
		{"env : défaut de Compose", composeFields{Env: map[string]string{"A": "${address:-x}"}}, keyEnvInvalid},
		{"env : accolade non fermée", composeFields{Env: map[string]string{"A": "${address"}}, keyEnvInvalid},
		{"expose : port", composeFields{Expose: []string{"9000", "53/udp"}}, ""},
		{"expose : avec hôte", composeFields{Expose: []string{"8080:80"}}, keyExposeInvalid},
		{"expose : hors borne", composeFields{Expose: []string{"65536"}}, keyExposeInvalid},
		{"depends_on : une unité du service", composeFields{DependsOn: []string{"db"}}, ""},
		{"depends_on : soi-même", composeFields{DependsOn: []string{"app"}}, keyDependsOnInvalid},
		{"depends_on : une unité absente", composeFields{DependsOn: []string{"redis"}}, keyDependsOnInvalid},
		{"depends_on : deux fois", composeFields{DependsOn: []string{"db", "db"}}, keyDependsOnInvalid},
		{"health : bornes", composeFields{Health: health(func(h *agentwire.ComposeHealth) {
			h.IntervalSeconds, h.TimeoutSeconds, h.Retries, h.StartPeriodSeconds = 300, 60, 20, 600
		})}, ""},
		{"health : intervalle 4 s", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.IntervalSeconds = 4 })}, keyHealthInvalid},
		{"health : délai 61 s", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.TimeoutSeconds = 61 })}, keyHealthInvalid},
		{"health : 21 essais", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.Retries = 21 })}, keyHealthInvalid},
		{"health : démarrage 601 s", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.StartPeriodSeconds = 601 })}, keyHealthInvalid},
		{"health : sans test", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.Test = nil })}, keyHealthInvalid},
		{"health : CMD-SHELL", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.Test = []string{"CMD-SHELL", "pg_isready || exit 1"} })}, keyHealthInvalid},
		{"health : $", composeFields{Health: health(func(h *agentwire.ComposeHealth) { h.Test = []string{"curl", "http://${address}/"} })}, keyHealthInvalid},
	}
	for _, c := range cases {
		definition := composeDefinition()
		definition.Units[0] = withComposeFields(definition.Units[0], c.fields)
		err := definition.Complete().Validate()
		key, _ := refusal.KeyOf(err)
		if (c.want == "" && err != nil) || key != c.want {
			t.Errorf("%s: %v (key %q), want %q", c.name, err, key, c.want)
		}
	}
}

// Definition rend une copie : la changer, contrôle de santé compris, ne
// change pas le service lu.
func TestDefinition_SharesNoComposeFieldWithTheService(t *testing.T) {
	service := Service{Units: []Unit{
		{Name: "db", Health: &agentwire.ComposeHealth{Test: []string{"pg_isready"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3}},
		{Name: "app"},
	}}
	definition := service.Definition()
	definition.Units[0].Health.Test[0] = "true"
	definition.Units[0].Health.Retries = 20
	if health := service.Units[0].Health; health.Test[0] != "pg_isready" || health.Retries != 3 {
		t.Fatalf("the service changed with its definition: %+v", health)
	}
	if definition.Units[1].Health != nil {
		t.Fatalf("a unit without health check gets one: %+v", definition.Units[1].Health)
	}
}

// unitOf rend une unité qui ne partage rien avec sa définition, dans un
// sens comme dans l'autre.
func TestUnitOf_SharesNoFieldWithTheDefinition(t *testing.T) {
	definitionOf := func() UnitDefinition {
		return UnitDefinition{
			Name: "app", Ports: []string{"8080:80"}, Env: map[string]string{"A": "a"},
			Expose: []string{"9000"}, DependsOn: []string{"db"},
			Health: &agentwire.ComposeHealth{Test: []string{"curl"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3},
		}
	}
	change := func(ports, expose, dependsOn []string, env map[string]string, health *agentwire.ComposeHealth) {
		ports[0], expose[0], dependsOn[0], env["A"], health.Test[0], health.Retries = "x", "x", "x", "x", "x", 20
	}
	same := func(unit Unit) bool {
		return reflect.DeepEqual(unit, unitOf("", "", definitionOf(), nil, true))
	}

	t.Run("définition modifiée, service intact", func(t *testing.T) {
		definition := definitionOf()
		unit := unitOf("", "", definition, nil, true)
		change(definition.Ports, definition.Expose, definition.DependsOn, definition.Env, definition.Health)
		if !same(unit) {
			t.Fatalf("the unit changed with its definition: %+v %+v", unit, unit.Health)
		}
	})
	t.Run("service modifié, définition intacte", func(t *testing.T) {
		definition := definitionOf()
		unit := unitOf("", "", definition, nil, true)
		change(unit.Ports, unit.Expose, unit.DependsOn, unit.Env, unit.Health)
		if !reflect.DeepEqual(definition, definitionOf()) {
			t.Fatalf("the definition changed with its unit: %+v %+v", definition, definition.Health)
		}
	})
}

// Definition, dans l'autre sens : changer le service lu ne change pas la
// définition rendue.
func TestDefinition_DoesNotFollowTheService(t *testing.T) {
	service := Service{Provides: []Capability{CapabilityProxy}, Units: []Unit{{
		Name: "app", Ports: []string{"8080:80"}, Env: map[string]string{"A": "a"}, Expose: []string{"9000"}, DependsOn: []string{"db"},
		Health: &agentwire.ComposeHealth{Test: []string{"curl"}, IntervalSeconds: 30, TimeoutSeconds: 5, Retries: 3},
	}}}
	definition := service.Definition()
	unit := service.Units[0]
	unit.Ports[0], unit.Expose[0], unit.DependsOn[0], unit.Env["A"], unit.Health.Test[0] = "x", "x", "x", "x", "x"
	service.Provides[0] = CapabilitySSO
	got := definition.Units[0]
	if got.Ports[0] != "8080:80" || got.Expose[0] != "9000" || got.DependsOn[0] != "db" || got.Env["A"] != "a" ||
		got.Health.Test[0] != "curl" || definition.Provides[0] != CapabilityProxy {
		t.Fatalf("the definition changed with its service: %+v %+v", got, got.Health)
	}
}

// serviceOf recopie les fournitures : la définition changée après coup ne
// change pas le service.
func TestServiceOf_SharesNoProvidesWithTheDefinition(t *testing.T) {
	definition := ServiceDefinition{Provides: []Capability{CapabilityProxy}}
	service := serviceOf("", definition, nil)
	definition.Provides[0] = CapabilitySSO
	if service.Provides[0] != CapabilityProxy {
		t.Fatalf("the service changed with its definition: %v", service.Provides)
	}
}

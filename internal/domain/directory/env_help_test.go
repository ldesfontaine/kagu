package directory_test

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// withPastedSettings pose, sur l'unité nommée, les réglages d'un .env collé
// (env) et leurs aides (env_help).
func withPastedSettings(t *testing.T, definition directory.ServiceDefinition, unitName string, env, help map[string]string) directory.ServiceDefinition {
	t.Helper()
	units := make([]directory.UnitDefinition, len(definition.Units))
	copy(units, definition.Units)
	for index := range units {
		if units[index].Name == unitName {
			units[index].Env = maps.Clone(env)
			units[index].EnvHelp = maps.Clone(help)
			definition.Units = units
			return definition
		}
	}
	t.Fatalf("no unit %q", unitName)
	return definition
}

// pastedHelpOf relit env_help de l'unité nommée d'un service lu.
func pastedHelpOf(t *testing.T, service directory.Service, unitName string) map[string]string {
	t.Helper()
	for _, unit := range service.Units {
		if unit.Name == unitName {
			return unit.EnvHelp
		}
	}
	t.Fatalf("no unit %q", unitName)
	return nil
}

// L'exemple de D3 §3 : deux réglages, une aide tirée du commentaire du
// dessus.
func pastedSettings() map[string]string {
	return map[string]string{"APP_URL": "https://monsite.exemple.fr", "MAIL_FROM": "site@exemple.fr"}
}

func pastedHelp() map[string]string {
	return map[string]string{"APP_URL": "Adresse publique du site"}
}

// R-D3-12 : l'aide d'un réglage vit à côté de sa valeur
// (service_units.env_help, 04 §83) ; elle se relit telle qu'écrite, et une
// déclaration qui ne la porte plus l'efface.
func TestR_D3_12_TheHelpOfASettingIsKeptBesideItsValue(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	definition := withPastedSettings(t, composeDefinition(remoteID), "app", pastedSettings(), pastedHelp())
	created := mustCreate(t, b, definition)
	read, err := b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := pastedHelpOf(t, read, "app"); !maps.Equal(got, pastedHelp()) {
		t.Fatalf("help read %q, want %q", got, pastedHelp())
	}
	if got := pastedHelpOf(t, read, "db"); len(got) != 0 {
		t.Fatalf("the other unit has no help: %q", got)
	}

	replaced := withPastedSettings(t, read.Definition(), "app", pastedSettings(), nil)
	if _, err := b.directory.UpdateService(ctx, created.ID, replaced); err != nil {
		t.Fatal(err)
	}
	read, err = b.db.GetDeclaredService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := pastedHelpOf(t, read, "app"); len(got) != 0 {
		t.Fatalf("a declaration without help keeps %q", got)
	}
}

// Une aide est une phrase d'opérateur, rendue à un jeton : 200 caractères au
// plus (R-D3-12, comme service_variables.help), sur une ligne, sans
// caractère de contrôle, et seulement pour un nom de env de la même unité.
// Refus directory.env_help_invalid (clé proposée, P6).
func TestR_D3_12_AHelpHoldsItsBounds(t *testing.T) {
	accepted := map[string]map[string]string{
		"200 caractères accentués": {"APP_URL": strings.Repeat("é", 200)},
		"aucune aide":              {},
	}
	refused := map[string]map[string]string{
		"201 caractères":           {"APP_URL": strings.Repeat("é", 201)},
		"un nom absent de env":     {"STRIPE_SECRET_KEY": "Clé de Stripe"},
		"un retour à la ligne":     {"APP_URL": "Adresse\nDB_PASSWORD=fuite"},
		"un caractère de contrôle": {"APP_URL": "Adresse \x1b[31m"},
		"un retour chariot":        {"APP_URL": "Adresse\r"},
		"une aide vide":            {"APP_URL": ""},
		"un nom hors motif":        {"A.B": "point"},
		"le nom d'une autre unité": {"POSTGRES_USER": "Compte"},
	}
	for name, help := range accepted {
		definition := withPastedSettings(t, composeDefinition(remoteID), "app", pastedSettings(), help)
		if err := definition.Complete().Validate(); err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
	}
	for name, help := range refused {
		definition := withPastedSettings(t, composeDefinition(remoteID), "app", pastedSettings(), help)
		definition = withPastedSettings(t, definition, "db", map[string]string{"POSTGRES_USER": "app"}, nil)
		err := definition.Complete().Validate()
		if key, _ := refusal.KeyOf(err); key != "directory.env_help_invalid" {
			t.Errorf("%s: %v, want directory.env_help_invalid", name, err)
		}
	}
}

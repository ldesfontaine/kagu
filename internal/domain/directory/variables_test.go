package directory

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Les clés des refus. variable_name_clash est celle du ticket et de D3
// R-D3-6 ; variables_invalid est une proposition (PREP-T06-24.md, P3), sur
// le modèle de directory.env_invalid (T06-08).
const (
	keyVariableNameClash = "directory.variable_name_clash"
	keyVariablesInvalid  = "directory.variables_invalid"
)

// declarationWith rend la déclaration Compose du banc, l'env donné posé sur
// chaque unité nommée, et les variables secrètes données.
func declarationWith(env map[string]map[string]string, variables ...Variable) ServiceDefinition {
	definition := composeDefinition()
	for index, unit := range definition.Units {
		if pairs, ok := env[unit.Name]; ok {
			definition.Units[index].Env = pairs
		}
	}
	definition.Variables = variables
	return definition
}

func typedVariable(name string) Variable {
	return Variable{Name: name, Required: true, Birth: BirthTyped}
}

func generatedVariable(name string, aliases ...string) Variable {
	return Variable{Name: name, Required: true, Birth: BirthGenerated, Generator: GeneratorPassword, Length: 32, Aliases: aliases}
}

// keyOfValidation rend la clé du refus de la déclaration complétée, vide si
// elle passe.
func keyOfValidation(definition ServiceDefinition) (string, error) {
	err := definition.Complete().Validate()
	key, _ := refusal.KeyOf(err)
	return key, err
}

// R-D3-6 : une valeur non secrète vit dans env d'une unité, une valeur
// secrète dans le .env ; un même nom aux deux endroits est refusé à la
// déclaration (Compose ferait gagner la première en silence). Le nom d'un
// alias s'écrit aussi dans le .env (R-D3-3) : il compte comme un nom secret.
func TestR_D3_6_ANameInEnvAndInSecretsIsRefused(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]map[string]string
		variables []Variable
		want      string
	}{
		{"même nom, même unité", map[string]map[string]string{"app": {"SMTP_PASSWORD": "x"}},
			[]Variable{typedVariable("SMTP_PASSWORD")}, keyVariableNameClash},
		{"même nom, une autre unité", map[string]map[string]string{"db": {"SMTP_PASSWORD": "x"}},
			[]Variable{typedVariable("SMTP_PASSWORD")}, keyVariableNameClash},
		{"un alias dans env", map[string]map[string]string{"db": {"POSTGRES_PASSWORD": "x"}},
			[]Variable{generatedVariable("DB_PASSWORD", "POSTGRES_PASSWORD")}, keyVariableNameClash},
		{"minuscules de Ghost", map[string]map[string]string{"app": {"database__connection__password": "x"}},
			[]Variable{typedVariable("database__connection__password")}, keyVariableNameClash},
		{"deux noms différents", map[string]map[string]string{"app": {"APP_URL": "https://${address}/"}},
			[]Variable{typedVariable("DB_PASSWORD")}, ""},
		// Compose distingue la casse : deux noms, deux variables.
		{"casse différente", map[string]map[string]string{"app": {"smtp_password": "x"}},
			[]Variable{typedVariable("SMTP_PASSWORD")}, ""},
		{"le même réglage sur deux unités", map[string]map[string]string{"app": {"TZ": "Europe/Paris"}, "db": {"TZ": "Europe/Paris"}},
			[]Variable{typedVariable("DB_PASSWORD")}, ""},
	}
	for _, c := range cases {
		key, err := keyOfValidation(declarationWith(c.env, c.variables...))
		if key != c.want {
			t.Errorf("%s: %v (key %q), want %q", c.name, err, key, c.want)
		}
	}
}

// D3 §5 : le motif du nom est celui de env (D1, une seule définition), 64
// variables par service, une naissance et un générateur connus, une longueur
// de 16 à 128, 4 alias au plus, une aide d'une phrase. Aucun champ ne peut
// porter une valeur : la déclaration n'en a pas.
func TestValidate_VariablesHoldTheirBounds(t *testing.T) {
	manyVariables := func(count int) []Variable {
		variables := make([]Variable, 0, count)
		for index := range count {
			variables = append(variables, typedVariable(fmt.Sprintf("SECRET_%02d", index)))
		}
		return variables
	}
	change := func(variable Variable, edit func(*Variable)) []Variable {
		edit(&variable)
		return []Variable{variable}
	}
	generated := generatedVariable("DB_PASSWORD")
	cases := []struct {
		name      string
		variables []Variable
		want      string
	}{
		{"saisie", []Variable{typedVariable("SMTP_PASSWORD")}, ""},
		{"facultative", change(typedVariable("SMTP_PASSWORD"), func(v *Variable) { v.Required = false }), ""},
		{"minuscules de Ghost", []Variable{typedVariable("database__connection__password")}, ""},
		{"souligné en tête", []Variable{typedVariable("_KEY")}, ""},
		{"64 caractères", []Variable{typedVariable("A" + strings.Repeat("b", 63))}, ""},
		{"tirée", []Variable{generated}, ""},
		{"tirée, bornes", []Variable{
			change(generated, func(v *Variable) { v.Name, v.Length, v.Generator = "A", 16, "hex" })[0],
			change(generated, func(v *Variable) { v.Name, v.Length, v.Generator = "B", 128, "base64url" })[0],
		}, ""},
		{"4 alias", []Variable{generatedVariable("DB_PASSWORD", "A", "B", "C", "D")}, ""},
		{"64 variables", manyVariables(64), ""},

		{"nom vide", []Variable{typedVariable("")}, keyVariablesInvalid},
		{"chiffre en tête", []Variable{typedVariable("1A")}, keyVariablesInvalid},
		{"tiret", []Variable{typedVariable("SMTP-PASSWORD")}, keyVariablesInvalid},
		{"point", []Variable{typedVariable("smtp.password")}, keyVariablesInvalid},
		{"une valeur dans le nom", []Variable{typedVariable("SMTP_PASSWORD=s3cret")}, keyVariablesInvalid},
		{"espace", []Variable{typedVariable("SMTP PASSWORD")}, keyVariablesInvalid},
		{"caractère de contrôle", []Variable{typedVariable("SMTP\x1b")}, keyVariablesInvalid},
		{"hors ASCII", []Variable{typedVariable("MOT_DE_PASSÉ")}, keyVariablesInvalid},
		{"65 caractères", []Variable{typedVariable("A" + strings.Repeat("b", 64))}, keyVariablesInvalid},
		{"65 variables", manyVariables(65), keyVariablesInvalid},
		{"deux fois", []Variable{typedVariable("SMTP_PASSWORD"), typedVariable("SMTP_PASSWORD")}, keyVariablesInvalid},
		{"naissance inconnue", change(typedVariable("A"), func(v *Variable) { v.Birth = "random" }), keyVariablesInvalid},
		{"tirée sans générateur", change(generated, func(v *Variable) { v.Generator = "" }), keyVariablesInvalid},
		{"générateur inconnu", change(generated, func(v *Variable) { v.Generator = "uuid" }), keyVariablesInvalid},
		{"tirée de 15", change(generated, func(v *Variable) { v.Length = 15 }), keyVariablesInvalid},
		{"tirée de 129", change(generated, func(v *Variable) { v.Length = 129 }), keyVariablesInvalid},
		{"5 alias", []Variable{generatedVariable("DB_PASSWORD", "A", "B", "C", "D", "E")}, keyVariablesInvalid},
		{"alias hors motif", []Variable{generatedVariable("DB_PASSWORD", "POSTGRES-PASSWORD")}, keyVariablesInvalid},
		{"alias de soi-même", []Variable{generatedVariable("DB_PASSWORD", "DB_PASSWORD")}, keyVariablesInvalid},
		// Deux valeurs sous un seul nom : le .env n'en garderait qu'une.
		{"alias d'une autre variable", []Variable{generatedVariable("DB_PASSWORD", "SMTP_PASSWORD"), typedVariable("SMTP_PASSWORD")}, keyVariablesInvalid},
		{"aide de deux lignes", change(typedVariable("A"), func(v *Variable) { v.Help = "Le mot de passe.\nDe la base." }), keyVariablesInvalid},
		{"source inconnue", change(typedVariable("A"), func(v *Variable) { v.Source = "agent" }), keyVariablesInvalid},
		{"aide trop longue", change(typedVariable("A"), func(v *Variable) { v.Help = strings.Repeat("é", 201) }), keyVariablesInvalid},
	}
	for _, c := range cases {
		key, err := keyOfValidation(declarationWith(nil, c.variables...))
		if key != c.want {
			t.Errorf("%s: %v (key %q), want %q", c.name, err, key, c.want)
		}
	}
}

// D3 §3 : l'état d'une variable ne se lit que dans le relevé de l'agent.
func TestServiceVariable_StateComesFromTheReport(t *testing.T) {
	typed, generated := typedVariable("SMTP_PASSWORD"), generatedVariable("DB_PASSWORD")
	cases := []struct {
		name string
		row  ServiceVariable
		want VariableState
	}{
		{"saisie jamais vue", ServiceVariable{Variable: typed, Declared: true}, VariableMissing},
		{"saisie vue absente", ServiceVariable{Variable: typed, Declared: true, Seen: true}, VariableMissing},
		{"saisie vue présente", ServiceVariable{Variable: typed, Declared: true, Seen: true, Present: true}, VariableSet},
		{"tirée absente", ServiceVariable{Variable: generated, Declared: true, Seen: true}, VariableGeneratedAtDeploy},
		{"tirée présente", ServiceVariable{Variable: generated, Declared: true, Seen: true, Present: true}, VariableSet},
		{"vue non déclarée", ServiceVariable{Variable: Variable{Name: "LEGACY"}, Seen: true, Present: true}, VariableUndeclared},
	}
	for _, c := range cases {
		if got := c.row.State(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	optional := ServiceVariable{Variable: typed, Declared: true}
	optional.Required = false
	if optional.IsMissingRequired() {
		t.Error("an optional variable counts as missing")
	}
}

// D3 §5 : le relevé garde les déclarées, n'ajoute que des noms au motif, ni
// alias ni doublon, et ne dépasse jamais MaxVariables lignes.
func TestRowsAfterReport_KeepsTheDeclaredWithinTheBound(t *testing.T) {
	declared := []ServiceVariable{
		{Variable: generatedVariable("DB_PASSWORD", "POSTGRES_PASSWORD"), Declared: true},
		{Variable: typedVariable("SMTP_PASSWORD"), Declared: true},
	}
	seen := []string{"DB_PASSWORD", "POSTGRES_PASSWORD", "LEGACY", "LEGACY", "A=valeur", "B valeur"}
	for index := range 100 {
		seen = append(seen, fmt.Sprintf("SEEN_%03d", index))
	}
	at := time.Unix(1_700_000_000, 0)
	rows := RowsAfterReport(declared, seen, at)
	if len(rows) != MaxVariables {
		t.Fatalf("%d rows, want %d", len(rows), MaxVariables)
	}
	if !rows[0].Present || rows[1].Present || !rows[1].Seen || !rows[1].SeenAt.Equal(at) {
		t.Errorf("declared rows %+v %+v", rows[0], rows[1])
	}
	names := map[string]int{}
	for _, row := range rows {
		names[row.Name]++
		if strings.ContainsAny(row.Name, "= ") {
			t.Errorf("a name carries a value: %q", row.Name)
		}
	}
	if names["POSTGRES_PASSWORD"] != 0 || names["LEGACY"] != 1 {
		t.Errorf("an alias or a duplicate entered: %v", names)
	}

	// Une variable retirée encore vue reste, non déclarée ; une retirée
	// jamais vue part ; une gardée garde ce que l'agent en a vu.
	after := RowsAfterDeclaration(rows, []ServiceVariable{{Variable: typedVariable("SMTP_PASSWORD"), Declared: true}})
	byName := map[string]ServiceVariable{}
	for _, row := range after {
		byName[row.Name] = row
	}
	if row := byName["DB_PASSWORD"]; row.Declared || !row.Present {
		t.Errorf("removed and seen: %+v", row)
	}
	if row := byName["SMTP_PASSWORD"]; !row.Declared || !row.Seen || row.Present {
		t.Errorf("kept: %+v", row)
	}
}

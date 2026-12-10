package agentwire

import (
	"strings"
	"testing"
)

func TestCheckEnvChange(t *testing.T) {
	drawn := func(name string) []GeneratedVariable {
		return []GeneratedVariable{{Name: name, Generator: GeneratorPassword, Length: 32}}
	}
	secret := func(pairs ...string) *DockerSecret {
		values := map[string]string{}
		for index := 0; index < len(pairs); index += 2 {
			values[pairs[index]] = pairs[index+1]
		}
		return &DockerSecret{Set: values}
	}
	cases := []struct {
		name   string
		change *EnvChange
		secret *DockerSecret
		ok     bool
	}{
		{"ni changement ni secret", nil, nil, true},
		{"les clés justes", &EnvChange{Set: []string{"A", "B"}}, secret("A", "1", "B", "2"), true},
		{"un secret sans changement", nil, secret("A", "1"), false},
		{"un changement sans secret", &EnvChange{Set: []string{"A"}}, nil, false},
		{"un changement vide", &EnvChange{Set: []string{}}, secret(), false},
		{"une clé de plus", &EnvChange{Set: []string{"A"}}, secret("A", "1", "B", "2"), false},
		{"une clé de moins", &EnvChange{Set: []string{"A", "B"}}, secret("A", "1"), false},
		{"une autre clé", &EnvChange{Set: []string{"A"}}, secret("B", "1"), false},
		{"un nom en double", &EnvChange{Set: []string{"A", "A"}}, secret("A", "1", "B", "2"), false},
		{"un nom hors motif", &EnvChange{Set: []string{"1A"}}, secret("1A", "1"), false},
		{"une valeur avec guillemet simple", &EnvChange{Set: []string{"A"}}, secret("A", "l'a"), false},
		{"une valeur vide", &EnvChange{Set: []string{"A"}}, secret("A", ""), true},
		{"un tirage seul, sans secret", &EnvChange{Generate: drawn("A")}, nil, true},
		{"un tirage et une valeur posée", &EnvChange{Set: []string{"B"}, Generate: drawn("A")}, secret("B", "1"), true},
		{"la valeur posée vise le nom tiré", &EnvChange{Set: []string{"A"}, Generate: drawn("A")}, secret("A", "1"), true},
		{"un tirage seul avec un secret", &EnvChange{Generate: drawn("A")}, secret("A", "1"), false},
		{"un tirage et un secret d'une autre clé", &EnvChange{Set: []string{"B"}, Generate: drawn("A")}, secret("B", "1", "A", "2"), false},
		{"un tirage présent et vide", &EnvChange{Set: []string{"B"}, Generate: []GeneratedVariable{}}, secret("B", "1"), false},
		{"un tirage sans nom ni alias valide", &EnvChange{Generate: drawn("1A")}, nil, false},
		{"un tireur inconnu", &EnvChange{Generate: []GeneratedVariable{{Name: "A", Generator: "uuid", Length: 32}}}, nil, false},
		{"une longueur trop courte", &EnvChange{Generate: []GeneratedVariable{{Name: "A", Generator: GeneratorHex, Length: MinGeneratedLength - 1}}}, nil, false},
		{"une longueur trop longue", &EnvChange{Generate: []GeneratedVariable{{Name: "A", Generator: GeneratorHex, Length: MaxGeneratedLength + 1}}}, nil, false},
		{"quatre alias", &EnvChange{Generate: []GeneratedVariable{{Name: "A", Aliases: []string{"B", "C", "D", "E"}, Generator: GeneratorHex, Length: 32}}}, nil, true},
		{"cinq alias", &EnvChange{Generate: []GeneratedVariable{{Name: "A", Aliases: []string{"B", "C", "D", "E", "F"}, Generator: GeneratorHex, Length: 32}}}, nil, false},
		{"un nom tiré deux fois", &EnvChange{Generate: append(drawn("A"), drawn("A")...)}, nil, false},
		{"un alias qui est un autre nom tiré", &EnvChange{Generate: []GeneratedVariable{
			{Name: "A", Aliases: []string{"B"}, Generator: GeneratorHex, Length: 32}, {Name: "B", Generator: GeneratorHex, Length: 32}}}, nil, false},
	}
	for _, c := range cases {
		if got := CheckEnvChange(c.change, c.secret); got != c.ok {
			t.Errorf("%s: %v, want %v", c.name, got, c.ok)
		}
	}
}

func TestIsSettableValue(t *testing.T) {
	cases := map[string]bool{
		"un espace # $HOME \"doubles\" \\":           false,
		`finit par deux antislashs\\`:                true,
		`finit par un antislash\`:                    false,
		strings.Repeat("v", MaxSettableValueBytes):   true,
		strings.Repeat("v", MaxSettableValueBytes+1): false,
		"a\nb":         false,
		"a\rb":         false,
		"l'apostrophe": false,
		"a\x00b":       false,
		"\xff":         false,
	}
	for value, want := range cases {
		if got := IsSettableValue(value); got != want {
			t.Errorf("%.20q: %v, want %v", value, got, want)
		}
	}
}

func TestDockerSecret_ASetIsReadOnlyInItsCanonicalForm(t *testing.T) {
	for name, raw := range map[string]string{
		"un nom répété":     `{"set":{"A":"1","A":"2"}}`,
		"hors de l'ordre":   `{"set":{"B":"1","A":"2"}}`,
		"l'ancien .env":     `{"env":"A=1"}`,
		"un champ de plus":  `{"set":{"A":"1"},"env":"A=1"}`,
		"un espace de trop": `{"set": {"A":"1"}}`,
	} {
		var secret DockerSecret
		if err := StrictDecode([]byte(raw), &secret); err == nil {
			t.Errorf("%s: read as %+v", name, secret)
		}
	}
	var secret DockerSecret
	if err := StrictDecode([]byte(`{"set":{"A":"1","B":"2"}}`), &secret); err != nil || len(secret.Set) != 2 {
		t.Fatalf("the canonical form is refused: %v", err)
	}
}

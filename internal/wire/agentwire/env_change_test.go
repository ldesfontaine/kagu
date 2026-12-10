package agentwire

import (
	"strings"
	"testing"
)

func TestCheckEnvChange(t *testing.T) {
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

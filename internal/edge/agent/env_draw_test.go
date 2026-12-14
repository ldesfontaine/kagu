package agent

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que drawMissing écrit pour la base de l'exemple de D3 (DB_PASSWORD et son
// alias POSTGRES_PASSWORD), selon ce que l'.env et l'ordre disent déjà.
func TestDrawMissing_FillsOnlyWhatIsMissingUnderOneValue(t *testing.T) {
	generate := []agentwire.GeneratedVariable{databasePassword}
	cases := []struct {
		name  string
		env   map[string]string
		set   map[string]string
		lines map[string]string // "tiré" : une valeur tirée, la même sous les deux noms
	}{
		{name: "rien nulle part", lines: map[string]string{"DB_PASSWORD": "tiré", "POSTGRES_PASSWORD": "tiré"}},
		{name: "le nom et l'alias sont là", env: map[string]string{"DB_PASSWORD": "a", "POSTGRES_PASSWORD": "a"}, lines: map[string]string{}},
		{name: "l'alias manque : la valeur présente est recopiée", env: map[string]string{"DB_PASSWORD": "a"}, lines: map[string]string{"POSTGRES_PASSWORD": "a"}},
		{name: "le nom manque : la valeur de l'alias est recopiée", env: map[string]string{"POSTGRES_PASSWORD": "a"}, lines: map[string]string{"DB_PASSWORD": "a"}},
		{name: "la valeur posée va aussi sous l'alias", set: map[string]string{"DB_PASSWORD": "saisie"}, lines: map[string]string{"POSTGRES_PASSWORD": "saisie"}},
		{name: "l'ordre pose les deux", set: map[string]string{"DB_PASSWORD": "x", "POSTGRES_PASSWORD": "y"}, lines: map[string]string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lines, _, orphan, err := drawMissing(c.env, c.set, generate, false)
			if err != nil || orphan != "" || len(lines) != len(c.lines) {
				t.Fatalf("lines %v, orphan %q, %v", lines, orphan, err)
			}
			var drawn string
			for name, want := range c.lines {
				if want == "tiré" {
					drawn = lines[name]
					if len(drawn) != databasePassword.Length {
						t.Fatalf("%s = %q, want a drawn value", name, drawn)
					}
					continue
				}
				if lines[name] != want {
					t.Errorf("%s = %q, want %q", name, lines[name], want)
				}
			}
			if drawn != "" && lines["DB_PASSWORD"] != lines["POSTGRES_PASSWORD"] {
				t.Errorf("two names, two values: %v", lines)
			}
		})
	}
}

// Un alias ajouté à un secret posé se recopie, data/ plein ou non.
func TestR_D3_5_AnAddedAliasIsCopiedFromThePresentNameOverData(t *testing.T) {
	generate := []agentwire.GeneratedVariable{databasePassword}
	for _, full := range []bool{false, true} {
		lines, _, orphan, err := drawMissing(map[string]string{"DB_PASSWORD": "a"}, nil, generate, full)
		if err != nil || orphan != "" || len(lines) != 1 || lines["POSTGRES_PASSWORD"] != "a" {
			t.Fatalf("dataFull %v: lines %v, orphan %q, %v", full, lines, orphan, err)
		}
	}
}

// Sur data/ plein, rien ne se tire ni ne se remplace : le nom du secret est
// rendu, aucune ligne.
func TestDrawMissing_RefusesOverFilledData(t *testing.T) {
	generate := []agentwire.GeneratedVariable{{Name: "A_ONE", Generator: "hex", Length: 16}, databasePassword}
	both := map[string]string{"DB_PASSWORD": "a", "POSTGRES_PASSWORD": "a", "A_ONE": "b"}
	cases := map[string]struct {
		env, set map[string]string
		orphan   string
	}{
		"un nom manque":                                   {env: map[string]string{"A_ONE": "b"}, orphan: "DB_PASSWORD"},
		"un nom présent est remplacé":                     {env: both, set: map[string]string{"A_ONE": "c"}, orphan: "A_ONE"},
		"l'alias présent est remplacé":                    {env: both, set: map[string]string{"POSTGRES_PASSWORD": "c"}, orphan: "DB_PASSWORD"},
		"un nom manquant que l'ordre pose, son alias non": {env: map[string]string{"A_ONE": "b"}, set: map[string]string{"DB_PASSWORD": "c"}, orphan: "DB_PASSWORD"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lines, _, orphan, err := drawMissing(c.env, c.set, generate, true)
			if err != nil || orphan != c.orphan || lines != nil {
				t.Fatalf("lines %v, orphan %q, %v", lines, orphan, err)
			}
		})
	}
	t.Run("tout est là, rien ne change", func(t *testing.T) {
		lines, _, orphan, err := drawMissing(both, nil, generate, true)
		if err != nil || orphan != "" || len(lines) != 0 {
			t.Fatalf("lines %v, orphan %q, %v", lines, orphan, err)
		}
	})
	t.Run("saisir la valeur que la base attend, nom et alias", func(t *testing.T) {
		set := map[string]string{"DB_PASSWORD": "c", "POSTGRES_PASSWORD": "c"}
		lines, _, orphan, err := drawMissing(map[string]string{"A_ONE": "b"}, set, generate, true)
		if err != nil || orphan != "" || len(lines) != 0 {
			t.Fatalf("lines %v, orphan %q, %v", lines, orphan, err)
		}
	})
}

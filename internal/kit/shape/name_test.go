package shape

import (
	"strings"
	"testing"
)

func TestShortNames_JudgeTheThreeForms(t *testing.T) {
	cases := []struct {
		name  string
		check func(string) error
		text  string
		ok    bool
	}{
		{"projet", ProjectName, "client-a", true},
		{"projet de 24", ProjectName, strings.Repeat("p", 24), true},
		{"projet de 25", ProjectName, strings.Repeat("p", 25), false},
		{"projet avec _", ProjectName, "client_a", false},
		{"projet en majuscules", ProjectName, "Client", false},
		{"projet qui finit par -", ProjectName, "client-", false},
		{"projet vide", ProjectName, "", false},
		{"service de 21", ServiceName, strings.Repeat("s", 21), true},
		{"service de 22", ServiceName, strings.Repeat("s", 22), false},
		{"environnement", EnvironmentName, "preprod", true},
		{"environnement de 16", EnvironmentName, strings.Repeat("e", 16), true},
		{"environnement de 17", EnvironmentName, strings.Repeat("e", 17), false},
		{"environnement avec -", EnvironmentName, "pre-prod", false},
		{"environnement vide", EnvironmentName, "", false},
	}
	for _, c := range cases {
		if err := c.check(c.text); (err == nil) != c.ok {
			t.Errorf("%s (%q) : %v", c.name, c.text, err)
		}
	}
}

func TestShorten_GivesAShortNameOrNothing(t *testing.T) {
	cases := map[string]string{
		"my_very_long_service_name_x": "my-very-long-service-nam",
		"Blog":                        "blog",
		"_front_":                     "front",
		"a_________________________b": "a",
		"éàç":                         "",
	}
	for text, want := range cases {
		got := Shorten(text, MaxProjectName)
		if got != want || (got != "" && ProjectName(got) != nil) {
			t.Errorf("Shorten(%q) = %q, attendu %q", text, got, want)
		}
	}
}

func TestSuffixed_CutsTheNameNeverTheSuffix(t *testing.T) {
	if got := Suffixed("wiki", "vps-1", MaxProjectName); got != "wiki-vps-1" {
		t.Errorf("court : %q", got)
	}
	// Une machine au nom long ne vide pas le nom (relecture T05-10).
	if got := Suffixed("web", "backup-server-paris-0001", MaxProjectName); got != "w-backup-server-paris-00" || ProjectName(got) != nil {
		t.Errorf("suffixe long : %q", got)
	}
	got := Suffixed("my-very-long-service-nam", "vps-1", MaxProjectName)
	if got != "my-very-long-servi-vps-1" || ProjectName(got) != nil {
		t.Errorf("long : %q", got)
	}
}

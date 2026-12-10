package agentwire

import (
	"slices"
	"strings"
	"testing"
)

// T06-33 (PREP-T06-33.md) : un fichier déclaré cite un secret par
// {{kagu:NOM}}, NOM au motif des variables (D3 §5). Rien d'autre n'est
// interprété. La lecture et le remplissage ont une définition, ici, que
// l'annuaire (refs, file_ref_unknown), le serveur (contrôle avant envoi) et
// l'agent (remplissage) appellent.

// Un mot de passe de test, pas un secret.
const refWitness = "TEMOIN-7f3a9c2e51-t0633" // gitleaks:allow

// longestVariableName : 64 caractères, le plus long qu'admet le motif.
var longestVariableName = "A" + strings.Repeat("B", 63)

// R-D4-5, D4 §5 : seul {{kagu:NOM}} est une référence. $host, ${VAR},
// {{ .Values }} et toute variante de la forme restent du texte.
func TestR_D4_5_OnlyAKaguReferenceIsRead(t *testing.T) {
	cases := map[string]struct {
		content string
		want    []string
	}{
		"none":                       {content: "server { listen 80; }\n"},
		"one":                        {content: "password {{kagu:SMTP_PASSWORD}}\n", want: []string{"SMTP_PASSWORD"}},
		"cited twice, listed once":   {content: "a={{kagu:SMTP_PASSWORD}}\nb={{kagu:SMTP_PASSWORD}}\n", want: []string{"SMTP_PASSWORD"}},
		"two names":                  {content: "{{kagu:DB_PASSWORD}}:{{kagu:SMTP_PASSWORD}}", want: []string{"DB_PASSWORD", "SMTP_PASSWORD"}},
		"lowercase name (Ghost)":     {content: "url: {{kagu:url}}\n", want: []string{"url"}},
		"leading underscore":         {content: "{{kagu:_TOKEN}}", want: []string{"_TOKEN"}},
		"64 characters":              {content: "{{kagu:" + longestVariableName + "}}", want: []string{longestVariableName}},
		"glued to text":              {content: "x{{kagu:A}}y", want: []string{"A"}},
		"inside braces":              {content: "{{{kagu:A}}}", want: []string{"A"}},
		"case is kept":               {content: "{{kagu:a}}{{kagu:A}}", want: []string{"A", "a"}},
		"nginx variable":             {content: "proxy_set_header Host $host;\n"},
		"shell variable":             {content: "${SMTP_PASSWORD} $SMTP_PASSWORD\n"},
		"go or helm template":        {content: "{{ .Values.password }} {{.SMTP_PASSWORD}}\n"},
		"space after the braces":     {content: "{{ kagu:SMTP_PASSWORD }}"},
		"space after the colon":      {content: "{{kagu: SMTP_PASSWORD}}"},
		"space before the end":       {content: "{{kagu:SMTP_PASSWORD }}"},
		"uppercase prefix":           {content: "{{KAGU:SMTP_PASSWORD}}"},
		"single braces":              {content: "{kagu:SMTP_PASSWORD}"},
		"no closing":                 {content: "{{kagu:SMTP_PASSWORD}\n}"},
		"no colon":                   {content: "{{kagu SMTP_PASSWORD}}"},
		"another prefix":             {content: "{{env:SMTP_PASSWORD}} {{secret:SMTP_PASSWORD}}"},
		"empty name":                 {content: "{{kagu:}}"},
		"name starting with a digit": {content: "{{kagu:1PASSWORD}}"},
		"65 characters":              {content: "{{kagu:" + longestVariableName + "C}}"},
		"dash in the name":           {content: "{{kagu:SMTP-PASSWORD}}"},
		"dot in the name":            {content: "{{kagu:smtp.password}}"},
		"a line break inside":        {content: "{{kagu:SMTP\n_PASSWORD}}"},
		"python format":              {content: "%(SMTP_PASSWORD)s"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := FileRefs(c.content)
			sorted := slices.Clone(got)
			slices.Sort(sorted)
			if len(slices.Compact(slices.Clone(sorted))) != len(got) {
				t.Fatalf("a name is listed twice: %q", got)
			}
			if !slices.Equal(sorted, c.want) {
				t.Fatalf("references of %q: %q, want %q", c.content, got, c.want)
			}
		})
	}
}

// R-D4-5 : l'agent met la valeur du .env à la place de chaque référence, en
// un passage : une valeur qui contient {{kagu:…}} ou $host est écrite telle
// quelle, jamais relue. Le reste du contenu ne bouge pas d'un octet.
func TestR_D4_5_AReferenceIsFilledOnceFromTheValues(t *testing.T) {
	values := map[string]string{
		"SMTP_PASSWORD": refWitness,
		"DB_PASSWORD":   "base-0001",
		"LOOPS":         "{{kagu:SMTP_PASSWORD}}",
		"DOLLAR":        "$host ${HOME}",
		"EMPTY":         "",
		"MULTILINE":     "ligne 1\nligne 2",
	}
	cases := map[string]struct{ content, want string }{
		"no reference":        {"server { listen 80; }\n", "server { listen 80; }\n"},
		"one":                 {"password {{kagu:SMTP_PASSWORD}}\n", "password " + refWitness + "\n"},
		"twice":               {"{{kagu:SMTP_PASSWORD}}{{kagu:SMTP_PASSWORD}}", refWitness + refWitness},
		"two names":           {"{{kagu:DB_PASSWORD}}/{{kagu:SMTP_PASSWORD}}", "base-0001/" + refWitness},
		"next to $host":       {"Host $host; pass {{kagu:DB_PASSWORD}};", "Host $host; pass base-0001;"},
		"inside braces":       {"{{{kagu:DB_PASSWORD}}}", "{base-0001}"},
		"a value is not read": {"{{kagu:LOOPS}}", "{{kagu:SMTP_PASSWORD}}"},
		"a dollar value":      {"{{kagu:DOLLAR}}", "$host ${HOME}"},
		"an empty value":      {"[{{kagu:EMPTY}}]", "[]"},
		"a multiline value":   {"{{kagu:MULTILINE}}", "ligne 1\nligne 2"},
		"not a reference":     {"{{ kagu:SMTP_PASSWORD }} ${SMTP_PASSWORD}", "{{ kagu:SMTP_PASSWORD }} ${SMTP_PASSWORD}"},
		"utf-8 around":        {"« {{kagu:DB_PASSWORD}} »", "« base-0001 »"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			filled, missing := FillFileRefs(c.content, values)
			if missing != "" || filled != c.want {
				t.Fatalf("filled %q (missing %q), want %q", filled, missing, c.want)
			}
		})
	}
}

// R-D4-5, D4 §6 : un nom cité qui n'est pas dans les valeurs n'est jamais
// rempli par du vide ; le remplissage le nomme et ne rend rien.
func TestR_D4_5_AMissingNameIsNamedAndNothingIsFilled(t *testing.T) {
	values := map[string]string{"SMTP_PASSWORD": refWitness}
	cases := map[string]struct {
		content string
		missing []string
	}{
		"absent":                     {"{{kagu:ABSENT}}", []string{"ABSENT"}},
		"case differs":               {"{{kagu:smtp_password}}", []string{"smtp_password"}},
		"after a present one":        {"{{kagu:SMTP_PASSWORD}} {{kagu:ABSENT}}", []string{"ABSENT"}},
		"two absent, either is said": {"{{kagu:FIRST}} {{kagu:SECOND}}", []string{"FIRST", "SECOND"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			filled, missing := FillFileRefs(c.content, values)
			if !slices.Contains(c.missing, missing) {
				t.Fatalf("missing %q, want one of %q", missing, c.missing)
			}
			if filled != "" {
				t.Fatalf("a content is returned with a missing name: %q", filled)
			}
		})
	}
}

// D4 §5, ticket : l'agent refuse variable_missing ; la raison est de la liste
// fermée de l'agent, déclarée ici. Le genre variable_missing de la liste « à
// traiter » (T06-24) est une autre liste, déclarée dans view/attention.
func TestVariableMissing_IsAReasonOfTheAgentList(t *testing.T) {
	const reason = "variable_missing"
	if !slices.Contains(RefusalReasons(), reason) {
		t.Fatalf("%s is not in RefusalReasons", reason)
	}
	if !IsReportedReason(reason) {
		t.Fatalf("%s is not a reported reason", reason)
	}
}

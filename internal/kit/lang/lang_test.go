package lang

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

func TestLoad_EveryLanguageHasTheSameKeys(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	reference := catalogs[Default].Keys()
	if len(reference) == 0 {
		t.Fatal("default language has no key")
	}
	for _, code := range Codes() {
		keys := catalogs[code].Keys()
		if !slices.Equal(keys, reference) {
			t.Errorf("%s: keys differ from %s\n%s", code, Default, diff(reference, keys))
		}
	}
}

func TestLoad_FormatStringsUseTheSameVerbs(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	reference := catalogs[Default]
	for _, key := range reference.Keys() {
		want := strings.Count(reference.Get(key), "%")
		for _, code := range Codes() {
			if got := strings.Count(catalogs[code].Get(key), "%"); got != want {
				t.Errorf("%s: %s has %d %% verbs, %s has %d", code, key, got, Default, want)
			}
		}
	}
}

// L'aide d'un champ tient sur une ligne (21-direction-artistique.md) : le
// détail va dans une info-bulle (« _tip »). Sans cette borne, une aide
// grossit jusqu'au pavé que personne ne lit.
const maxHelpRunes = 160

func TestLoad_FieldHelpStaysOnOneLine(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		for _, key := range catalogs[code].Keys() {
			if !strings.HasSuffix(key, "_help") {
				continue
			}
			if n := utf8.RuneCountInString(catalogs[code].Get(key)); n > maxHelpRunes {
				t.Errorf("%s: %s compte %d caractères (au plus %d) : gardez une ligne, le détail va dans %s", code, key, n, maxHelpRunes, strings.TrimSuffix(key, "_help")+"_tip")
			}
		}
	}
}

// Les catalogues sont des formats Go lus aussi par le navigateur : un « % »
// se double, sans quoi fmt.Sprintf y voit un verbe (« % u ») et le front l'ignore.
func TestLoad_EveryPercentIsAVerbOrEscaped(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range catalog.Keys() {
			value := catalog.Get(key)
			for i := 0; i < len(value); i++ {
				if value[i] != '%' {
					continue
				}
				if i+1 >= len(value) || !strings.ContainsRune("sd%", rune(value[i+1])) {
					t.Errorf("%s: %s has a lone %% in %q", code, key, value)
					break
				}
				i++
			}
		}
	}
}

func TestGet_MissingKey_IsVisibleNotSilent(t *testing.T) {
	catalog := Catalog{code: French, strings: map[string]string{}}
	if got := catalog.Get("nav.nowhere"); got != "[nav.nowhere]" {
		t.Fatalf("got %q", got)
	}
}

func TestParse_RejectsEmptyAndNonStringValues(t *testing.T) {
	if _, err := parse([]byte("a = \"\"\n")); err == nil {
		t.Error("empty value accepted")
	}
	if _, err := parse([]byte("a = 3\n")); err == nil {
		t.Error("number accepted")
	}
	flat, err := parse([]byte("[nav]\nmachines = \"Machines\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if flat["nav.machines"] != "Machines" {
		t.Fatalf("got %v", flat)
	}
}

func TestFor_UnknownCode_FallsBackToDefault(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := catalogs.For("xx").Code(); got != Default {
		t.Fatalf("got %s", got)
	}
}

func diff(want, got []string) string {
	var lines []string
	for _, key := range want {
		if !slices.Contains(got, key) {
			lines = append(lines, "  missing "+key)
		}
	}
	for _, key := range got {
		if !slices.Contains(want, key) {
			lines = append(lines, "  extra   "+key)
		}
	}
	return strings.Join(lines, "\n")
}

// La carte de l'agent IA, sous Paramètres, ne promet pas « jamais un secret » :
// les journaux de conteneur sont bruts.
func TestLoad_AIAgentCardAdmitsRawLogs(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for code, catalog := range catalogs {
		for _, key := range []string{"ai_agent.intro", "ai_agent.never"} {
			text := strings.ToLower(catalog.Get(key))
			if strings.Contains(text, "jamais un secret") || strings.Contains(text, "never a secret") {
				t.Errorf("%s %s: promises no secret: %s", code, key, text)
			}
		}
		if intro := catalog.Get("ai_agent.intro"); !strings.Contains(strings.ToLower(intro), map[Code]string{"fr": "journaux", "en": "logs"}[code]) {
			t.Errorf("%s ai_agent.intro does not mention container logs: %s", code, intro)
		}
	}
}

// Le nom du produit, l'ancien comme le nouveau, s'écrit dans brand, pas dans
// les catalogues : une valeur brute le nomme par un marqueur. Les clés, elles, gardent leur nom.
func TestFiles_NameOnlyThroughPlaceholders(t *testing.T) {
	for _, code := range Codes() {
		content, err := files.ReadFile(string(code) + ".toml")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := parse(content)
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range raw {
			lower := strings.ToLower(value)
			if strings.Contains(lower, "kagu") || strings.Contains(lower, strings.ToLower(brand.ProductName)) {
				t.Errorf("%s: %s names the product instead of a placeholder: %q", code, key, value)
			}
		}
	}
}

func TestLoad_ExpandsPlaceholders(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		if got := catalog.Get("app.name"); got != brand.ProductName {
			t.Errorf("%s: app.name = %q, want %q", code, got, brand.ProductName)
		}
		for _, key := range []string{"auth.forward_unauthorized"} {
			if got := catalog.Get(key); !strings.Contains(got, "sudo "+brand.Command+" admin auth-mode") {
				t.Errorf("%s: %s = %q, want the command %q", code, key, got, "sudo "+brand.Command+" admin auth-mode")
			}
		}
		// La ligne que l'agent cite quand le jeton manque est celle de l'installation.
		if got := catalog.Get("agent.token_missing"); !strings.Contains(got, "runuser -u "+brand.AgentAccount+" -- "+brand.AgentCurrentPath+" agent") {
			t.Errorf("%s: agent.token_missing = %q, want the install line", code, got)
		}
		if got := catalog.Get("channel.secret_help"); !strings.Contains(got, brand.WebhookSignatureHeader) {
			t.Errorf("%s: channel.secret_help = %q, want the header %q", code, got, brand.WebhookSignatureHeader)
		}
	}
}

func TestLoad_NoPlaceholderLeft(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for code, catalog := range catalogs {
		for _, key := range catalog.Keys() {
			if value := catalog.Get(key); strings.ContainsAny(value, "{}") {
				t.Errorf("%s: %s keeps a brace: %q", code, key, value)
			}
		}
	}
}

func TestExpand_RejectsUnknownPlaceholder(t *testing.T) {
	for _, value := range []string{"{produt} est là", "ouvert {", "fermé }"} {
		if _, err := expand(value, nil); err == nil {
			t.Errorf("expand(%q) accepted a stray brace", value)
		}
	}
	got, err := expand("{product} : {command}", nil)
	if err != nil || got != brand.ProductName+" : "+brand.Command {
		t.Errorf("expand known = %q, %v", got, err)
	}
	got, err = expand("{label_prefix}service", nil)
	if err != nil || got != brand.LabelPrefix+"service" {
		t.Errorf("expand label prefix = %q, %v", got, err)
	}
}

// Tâches planifiées surveille les tâches cron de la personne ; les sauvegardes
// de la plateforme se surveillent seules et ne s'y donnent pas en exemple (06 §4.15).
func TestR_G1_11_JobsHelpNeverPresentsABackupAsAJob(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range Codes() {
		catalog := catalogs[code]
		for _, key := range []string{"module.jobs_text", "jobs.empty_text", "cron.intro", "cron.example"} {
			text := strings.ToLower(catalog.Get(key))
			if text == "" || strings.Contains(text, "missing") {
				t.Errorf("%s: %s is missing", code, key)
			}
			if strings.Contains(text, "sauvegarde") || strings.Contains(text, "backup") {
				t.Errorf("%s: %s presents a backup: %q", code, key, text)
			}
		}
	}
}

// Pronoms et possessifs du tutoiement, mots entiers.
var informalFrench = regexp.MustCompile(`(?i)(^|[^\p{L}'’])(ton|ta|tes|tu|toi|te)($|[^\p{L}])|(^|[^\p{L}])t['’]`)

// Impératif suivi d'un pronom (« renouvelle-le ») : au vouvoiement, le verbe
// finit en -ez, sauf « faites » et « dites ».
var imperativeWithPronoun = regexp.MustCompile(`(\p{L}+)-(le|la|les|lui|en|y|moi)($|[^\p{L}])`)

// Impératif nu après « : », « ; », « , » ou « ou », ou derrière « Ne » en tête
// de phrase (« Ne continue pas »). Liste fermée, et seule la place distingue
// l'impératif : en tête de texte, le verbe décrit (« Retire un lien… »).
var informalImperative = regexp.MustCompile(`(?i)([:;,] | ou |(^|[.!?] )ne )(vérifie|corrige|regarde|renouvelle|donne|pose|ajoute|choisis|ouvre|colle|copie|lance|relance|retire|attends|mets|prends|fais|lis|continue)($|[^\p{L}])`)

func politeImperative(verb string) bool {
	return strings.HasSuffix(verb, "ez") || verb == "faites" || verb == "dites"
}

// Ces mots ne sont pas des pronoms : « ton » est la teinte d'une couleur,
// « tu » le participe de « se taire ».
var notAPronoun = map[string]string{
	"visual.states.unknown_tone": "ton = teinte",
	"visual.tone.title":          "ton = teinte",
	"alert.delivery_muted":       "tu = participe de taire",
}

// Ces textes décrivent ce que fait l'agent ou le verbe, à la 3e personne.
var notAnImperative = map[string]string{
	"machine.agent_update_confirm":                "l'agent télécharge…, vérifie sa signature",
	"machine.agent_migration_text":                "le bloc télécharge…, vérifie sa somme",
	"api_token.verb_machine_public_name_set_text": "le verbe pose, change ou retire",
	"api_token.verb_link_remove_text":             "le verbe ne retire jamais un lien tiré",
}

// Le catalogue français vouvoie partout : aucune forme du tutoiement ne revient.
func TestR_FIX_ARB104_PERSONNE_FrenchCatalogAddressesOnlyInThePolite(t *testing.T) {
	catalogs, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	catalog := catalogs["fr"]
	for _, key := range catalog.Keys() {
		text := catalog.Get(key)
		_, exempt := notAPronoun[key]
		if match := informalFrench.FindString(text); match != "" && !exempt {
			t.Errorf("fr: %s uses the informal person (%q)", key, match)
		}
		_, describes := notAnImperative[key]
		if match := informalImperative.FindString(text); match != "" && !describes {
			t.Errorf("fr: %s uses the informal imperative (%q)", key, match)
		}
		for _, groups := range imperativeWithPronoun.FindAllStringSubmatch(text, -1) {
			if !politeImperative(strings.ToLower(groups[1])) {
				t.Errorf("fr: %s uses the informal imperative (%q)", key, groups[0])
			}
		}
	}
}

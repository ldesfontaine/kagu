package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-25 (PREP-T06-25.md) : l'ordre ne porte plus le .env entier mais un
// changement. Les paramètres disent les noms (env_change.set), le secret les
// valeurs ({"set": {...}}) ; l'agent lit le .env de la machine, fusionne,
// écrit NOM='valeur' en 0600, d'un coup, et garde les lignes qu'il ne connaît
// pas (R-D3-2, R-SEC-5).

// changeWitness est une valeur témoin : elle n'est qu'ici et dans le .env.
const changeWitness = "TEMOIN-t0625-la-valeur-ne-vit-que-dans-le-env" // gitleaks:allow

// paramsWithChange rend les paramètres de docker.deploy|update avec
// env_change.set ; set nil : aucun changement.
func paramsWithChange(params agentwire.DockerParams, set []string) json.RawMessage {
	if set != nil {
		params.EnvChange = &agentwire.EnvChange{Set: set}
	}
	encoded, _ := json.Marshal(params)
	return encoded
}

// setSecret rend le secret de l'ordre : {"set": {"NOM": "valeur"}}.
func setSecret(values map[string]string) json.RawMessage {
	encoded, _ := json.Marshal(agentwire.DockerSecret{Set: values})
	return encoded
}

// setEnv fait poser ces variables par le job : les noms dans les paramètres, les
// valeurs dans le secret (ce que readDockerOrder en tire).
func setEnv(job *dockerJob, values map[string]string) {
	job.set = values
	job.params.EnvChange = &agentwire.EnvChange{Set: namesOf(values)}
}

func deployParams() agentwire.DockerParams {
	return agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}}
}

// changeOrder rend un ordre dont env_change.set est set et dont le secret
// porte values (aucun secret si values est nil) : les deux se choisissent à
// part pour que les tests les fassent diverger.
func changeOrder(seq int64, kind agentwire.Kind, set []string, values map[string]string) agentwire.OrderBody {
	body := longOrder(seq, kind, nil)
	body.Params = paramsWithChange(deployParams(), set)
	if values != nil {
		body.Secret = setSecret(values)
	}
	return body
}

func namesOf(values map[string]string) []string {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// changeJob juge l'ordre comme l'exécuteur de docker.deploy|update : un
// ordre refusé fait échouer le test.
func changeJob(t *testing.T, b *dockerBench, update bool, values map[string]string) dockerJob {
	t.Helper()
	kind := agentwire.KindDockerDeploy
	if update {
		kind = agentwire.KindDockerUpdate
	}
	judged, err := decodeOrder(changeOrder(1, kind, namesOf(values), values))
	if err != nil {
		t.Fatalf("the order does not decode: %v", err)
	}
	job, refused := readDockerOrder(judged, b.root, update)
	if refused != nil {
		t.Fatalf("the order is refused: %+v", refused)
	}
	return job
}

// deployedWithEnv déploie le service sans .env, puis pose à la main celui
// que la machine garderait d'avant (adoption, ligne écrite par l'opérateur).
func deployedWithEnv(t *testing.T, env string) *dockerBench {
	t.Helper()
	b := newDockerBench(t)
	job := b.job(false)
	job.params.DataDirs = []string{"app"}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.path("nextcloud", ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

// readEnvAsCompose lit le .env de la machine avec la bibliothèque de Compose.
func readEnvAsCompose(t *testing.T, name string) map[string]string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	values, err := dotenv.UnmarshalBytesWithLookup(content, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Compose would refuse the merged .env: %v\n%s", err, content)
	}
	return values
}

// R-SEC-2 : les clés du secret sont exactement env_change.set. Une clé de
// plus ou de moins, un secret sans changement, un changement sans secret,
// l'ancien secret {"env": ...} : bad_order, et rien n'est écrit (la racine
// n'existe pas). Le témoin : les clés justes passent et la valeur est dans
// le .env.
func TestR_SEC_2_TheSecretKeysAreExactlyEnvChangeSet(t *testing.T) {
	t.Run("témoin : les clés justes", func(t *testing.T) {
		f := newDockerFlow(t, "docker.deploy")
		body := changeOrder(1, agentwire.KindDockerDeploy, []string{"SMTP_PASSWORD"}, map[string]string{"SMTP_PASSWORD": changeWitness})
		f.runner.receive(f.signed(t, body))
		results := f.until(t, body.RunID)
		if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
			t.Fatalf("results %+v", results)
		}
		if values := readEnvAsCompose(t, f.path("nextcloud", ".env")); values["SMTP_PASSWORD"] != changeWitness {
			t.Fatalf(".env %q", values)
		}
	})

	cases := []struct {
		name   string
		set    []string
		values map[string]string
		// secret remplace le secret de values quand il n'est pas vide.
		secret string
	}{
		{"une clé de plus dans le secret", []string{"A"}, map[string]string{"A": changeWitness, "B": changeWitness}, ""},
		{"une clé de moins dans le secret", []string{"A", "B"}, map[string]string{"A": changeWitness}, ""},
		{"une autre clé, au même compte", []string{"A"}, map[string]string{"B": changeWitness}, ""},
		{"un changement sans secret", []string{"A"}, nil, ""},
		{"un secret sans changement", nil, map[string]string{"A": changeWitness}, ""},
		{"un secret vide pour un nom", []string{"A"}, map[string]string{}, ""},
		{"un nom en double dans le changement", []string{"A", "A"}, map[string]string{"A": changeWitness}, ""},
		{"l'ancien secret, le .env entier", []string{"A"}, nil, `{"env":"A=` + changeWitness + `\n"}`},
		{"le .env entier à côté de set", []string{"A"}, nil, `{"env":"A=1\n","set":{"A":"` + changeWitness + `"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newDockerFlow(t, "docker.deploy")
			body := changeOrder(1, agentwire.KindDockerDeploy, c.set, c.values)
			if c.secret != "" {
				body.Secret = json.RawMessage(c.secret)
			}
			f.runner.receive(f.signed(t, body))
			results := f.until(t, body.RunID)
			last := results[len(results)-1]
			// Refusé par le juge (refused) ou par l'exécuteur (failed) : bad_order.
			if last.State == agentwire.ActionSucceeded || last.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("results %+v, want bad_order", results)
			}
			if _, err := os.Lstat(f.root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a refused order wrote under the root: %v", err)
			}
			reported, _ := json.Marshal(results)
			if strings.Contains(string(reported), changeWitness) || strings.Contains(f.logs.String(), changeWitness) {
				t.Fatalf("the value leaked from a refused order:\n%s\n%s", reported, f.logs.String())
			}
		})
	}
}

// L'agent rejuge chaque nom et chaque valeur, même signés : le serveur les
// refuse à la saisie (domain/deploy), un serveur compromis ne fait pas écrire
// une ligne que Compose lirait autrement. Nom au motif de D3 §5 ; valeur de
// 4 Kio au plus, sans retour à la ligne, sans ' ni caractère nul (D3 §5).
func TestR_SEC_2_TheAgentRejudgesEachNameAndValue(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
	}{
		{"nom qui commence par un chiffre", map[string]string{"1A": "valeur"}},
		{"nom avec un égal", map[string]string{"A=B": "valeur"}},
		{"nom avec un espace", map[string]string{"A B": "valeur"}},
		{"nom vide", map[string]string{"": "valeur"}},
		{"nom de 65 caractères", map[string]string{"A" + strings.Repeat("B", 64): "valeur"}},
		{"nom hors ASCII", map[string]string{"MOT_DE_PASSÉ": "valeur"}},
		{"valeur avec retour à la ligne", map[string]string{"A": "ligne\nB=injectée"}},
		{"valeur avec retour chariot", map[string]string{"A": "ligne\rB=injectée"}},
		{"valeur avec guillemet simple", map[string]string{"A": "l'apostrophe"}},
		{"valeur qui ferme le guillemet", map[string]string{"A": "x'\nB='y"}},
		{"valeur à caractère nul", map[string]string{"A": "a\x00b"}},
		{"valeur de 4 Kio et un octet", map[string]string{"A": strings.Repeat("v", 4<<10+1)}},
		{"valeur qui n'est pas de l'UTF-8", map[string]string{"A": "\xff\xfe"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			judged, err := decodeOrder(changeOrder(1, agentwire.KindDockerDeploy, namesOf(c.values), c.values))
			if err != nil {
				return // refusé par le juge, bad_order : l'exécuteur ne le voit pas
			}
			if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused == nil || refused.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("refused %+v, want bad_order", refused)
			}
		})
	}

	// Le témoin : la plus grande valeur admise, avec ce que Compose lirait
	// autrement sans guillemets simples, passe.
	edge := map[string]string{"a_minuscule": strings.Repeat("v", 4<<10-len(" #$\"\\")) + " #$\"\\"}
	judged, err := decodeOrder(changeOrder(1, agentwire.KindDockerDeploy, namesOf(edge), edge))
	if err != nil {
		t.Fatalf("a valid change does not decode: %v", err)
	}
	if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused != nil {
		t.Fatalf("a valid change is refused: %+v", refused)
	}
}

// R-D3-2 et R-SEC-5 : la fusion garde ce qu'elle ne connaît pas. Une ligne
// d'un nom absent du changement garde sa valeur, un commentaire reste, un
// nom changé n'a plus qu'une valeur (l'ancienne est partie du fichier), un
// nom neuf s'ajoute. Écrit en 0600, sans reste d'écriture à côté.
func TestR_D3_2_TheMergeKeepsTheLinesItDoesNotKnow(t *testing.T) {
	const before = "# posé à la main\n" +
		"GARDEE=valeur gardée # un commentaire\n" +
		"SMTP_PASSWORD=ancienne-valeur-du-mot-de-passe\n" +
		"export AUTRE=\"x y\"\n" +
		"RETIREE_DE_LA_DECLARATION='toujours là'\n"
	b := deployedWithEnv(t, before)
	values := map[string]string{
		"SMTP_PASSWORD": changeWitness,
		"NOUVELLE":      `un espace # pas un commentaire $HOME ${X} "guillemets" \n`,
	}
	if _, _, err := b.tools.deployService(context.Background(), changeJob(t, b, true, values)); err != nil {
		t.Fatal(err)
	}

	envPath := b.path("nextcloud", ".env")
	got := readEnvAsCompose(t, envPath)
	want := map[string]string{
		"GARDEE":                    "valeur gardée",
		"SMTP_PASSWORD":             changeWitness,
		"AUTRE":                     "x y",
		"RETIREE_DE_LA_DECLARATION": "toujours là",
		"NOUVELLE":                  values["NOUVELLE"],
	}
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
	if len(got) != len(want) {
		t.Errorf(".env holds %d names, want %d: %q", len(got), len(want), got)
	}
	content, _ := os.ReadFile(envPath)
	text := string(content)
	if strings.Contains(text, "ancienne-valeur-du-mot-de-passe") {
		t.Errorf("the replaced value is still in the file:\n%s", text)
	}
	if !strings.Contains(text, "# posé à la main\n") {
		t.Errorf("a comment line was dropped:\n%s", text)
	}
	for name := range values {
		if !strings.Contains(text, name+"='"+values[name]+"'\n") {
			t.Errorf("%s is not written NOM='valeur':\n%s", name, text)
		}
	}
	if got := mode(t, envPath); got != 0o600 {
		t.Errorf(".env mode %v", got)
	}
	entries, _ := os.ReadDir(b.path("nextcloud"))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != ".env compose.yml data" {
		t.Errorf("the folder holds %v", names)
	}
}

// Un premier déploiement n'a pas de .env : la fusion l'écrit, en 0600, avec
// les seules lignes du changement.
func TestR_D3_2_AFirstDeployWritesTheEnvFromTheChange(t *testing.T) {
	b := newDockerBench(t)
	if _, _, err := b.tools.deployService(context.Background(), changeJob(t, b, false, map[string]string{"SMTP_PASSWORD": changeWitness})); err != nil {
		t.Fatal(err)
	}
	envPath := b.path("nextcloud", ".env")
	if got := readEnvAsCompose(t, envPath); len(got) != 1 || got["SMTP_PASSWORD"] != changeWitness {
		t.Fatalf(".env %q", got)
	}
	if got := mode(t, envPath); got != 0o600 {
		t.Fatalf(".env mode %v", got)
	}
}

// R-SEC-5 : sans changement, le .env de la machine reste tel quel, octet
// pour octet (aucun ordre ne retire une valeur).
func TestR_SEC_5_AnOrderWithoutChangeLeavesTheEnvByteForByte(t *testing.T) {
	const before = "# à la main\nA=1 # c\nB='deux'\n"
	b := deployedWithEnv(t, before)
	judged, err := decodeOrder(changeOrder(1, agentwire.KindDockerUpdate, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	job, refused := readDockerOrder(judged, b.root, true)
	if refused != nil {
		t.Fatalf("refused %+v", refused)
	}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if content, _ := os.ReadFile(b.path("nextcloud", ".env")); string(content) != before {
		t.Fatalf(".env changed: %q", content)
	}
}

// Un .env que la bibliothèque de Compose refuse ne se fusionne pas : l'ordre
// n'aboutit pas, le fichier reste tel quel (la raison est un point ouvert,
// P7). Un .env qui est un lien vers l'extérieur du dossier n'est ni lu ni
// suivi.
func TestR_D3_2_AnEnvThatCannotBeReadIsNeitherMergedNorFollowed(t *testing.T) {
	t.Run("refusé par dotenv", func(t *testing.T) {
		const broken = "A='a'b'\n"
		b := deployedWithEnv(t, broken)
		_, _, err := b.tools.deployService(context.Background(), changeJob(t, b, true, map[string]string{"SMTP_PASSWORD": changeWitness}))
		if err == nil {
			t.Fatal("a .env Compose refuses was merged")
		}
		if content, _ := os.ReadFile(b.path("nextcloud", ".env")); string(content) != broken {
			t.Fatalf(".env changed: %q", content)
		}
	})

	t.Run("lien vers l'extérieur", func(t *testing.T) {
		b := deployedWithEnv(t, "")
		outside := filepath.Join(cleanTempDir(t), "ailleurs")
		if err := os.WriteFile(outside, []byte("HORS=du-dossier\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		envPath := b.path("nextcloud", ".env")
		if err := os.Remove(envPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, envPath); err != nil {
			t.Fatal(err)
		}
		_, _, err := b.tools.deployService(context.Background(), changeJob(t, b, true, map[string]string{"SMTP_PASSWORD": changeWitness}))
		if err == nil {
			t.Fatal("a link in place of the .env was followed")
		}
		if content, _ := os.ReadFile(outside); string(content) != "HORS=du-dossier\n" {
			t.Fatalf("the file outside the folder changed: %q", content)
		}
	})
}

// R-D3-9 : la valeur posée est masquée dans la sortie de Compose, comme
// celles que le .env gardait.
func TestR_D3_2_TheSetValueIsMaskedInTheComposeOutput(t *testing.T) {
	const kept = "valeur-gardee-de-la-machine" // gitleaks:allow
	b := deployedWithEnv(t, "GARDEE="+kept+"\n")
	b.compose.lines = []agentwire.OutputLine{{Stream: "stderr", Line: "erreur : " + changeWitness + " et " + kept}}
	output, _, err := b.tools.deployService(context.Background(), changeJob(t, b, true, map[string]string{"SMTP_PASSWORD": changeWitness}))
	if err != nil {
		t.Fatal(err)
	}
	text := lineTexts(output)
	if strings.Contains(text, changeWitness) || strings.Contains(text, kept) {
		t.Fatalf("a value reached the output:\n%s", text)
	}
	if !strings.Contains(text, redactedText) {
		t.Fatalf("nothing was masked:\n%s", text)
	}
}

// R-D3-2 : la valeur ne quitte pas la machine. Ni le résultat rapporté, ni le
// journal de l'agent ne la portent ; le .env, si.
func TestR_D3_2_TheWitnessLeavesNoTraceButTheEnv(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	body := changeOrder(1, agentwire.KindDockerDeploy, []string{"SMTP_PASSWORD"}, map[string]string{"SMTP_PASSWORD": changeWitness})
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}
	reported, _ := json.Marshal(results)
	if strings.Contains(string(reported), changeWitness) || strings.Contains(f.logs.String(), changeWitness) {
		t.Fatalf("the value left the .env:\n%s\n%s", reported, f.logs.String())
	}
	if identity, _ := f.stateDir.ReadFile(identityFile); strings.Contains(string(identity), changeWitness) {
		t.Fatal("the value reached the identity file")
	}
	if content, _ := os.ReadFile(f.path("nextcloud", ".env")); !strings.Contains(string(content), changeWitness) {
		t.Fatalf("the value is not in the .env: %q", content)
	}
}

// Le contrat du format, sans le code du ticket : NOM='valeur' se lit, par la
// bibliothèque de Compose, à l'octet près pour une valeur avec espace, #, $,
// " et antislash ; une ' ne s'y écrit pas, d'où son refus à la saisie
// (12-tickets §6, « les règles du .env de Compose 2.24 »). Un retour à la
// ligne, lui, s'y lit : son refus vient de D3 §11, pas du format (E5).
func TestEnvLine_SingleQuotesKeepEveryCharacterForCompose(t *testing.T) {
	noEnvironment := func(string) (string, bool) { return "défini", true }
	for _, value := range []string{
		"un espace",
		"avant # après",
		"$HOME ${X} $$",
		`"guillemets doubles"`,
		`anti\slash \n`,
		"\ttabulation",
		"é€ hors ASCII",
	} {
		parsed, err := dotenv.UnmarshalBytesWithLookup([]byte("A='"+value+"'\n"), noEnvironment)
		if err != nil || parsed["A"] != value {
			t.Errorf("%q read as %q (%v)", value, parsed["A"], err)
		}
	}
	for _, value := range []string{"l'apostrophe", "fin'"} {
		parsed, err := dotenv.UnmarshalBytesWithLookup([]byte("A='"+value+"'\n"), noEnvironment)
		if err == nil && parsed["A"] == value {
			t.Errorf("%q would be writable between single quotes: the refusal is not needed", value)
		}
	}
}

// Le test qui tranche « les règles du .env de Compose 2.24 » (12-tickets §6)
// sur le vrai Compose : docker compose config lit le .env fusionné par
// env_file et rend les valeurs attendues. Banc Docker : sauté sans docker.
func TestEnvChange_ComposeConfigReadsTheMergedValues(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("banc Docker : docker absent de cette machine")
	}
	if err := exec.Command(docker, "compose", "version").Run(); err != nil {
		t.Skip("banc Docker : docker compose absent de cette machine")
	}
	b := deployedWithEnv(t, "GARDEE=valeur gardée # un commentaire\n")
	values := map[string]string{
		"ESPACE":     "un espace",
		"DIESE":      "avant # après",
		"DOLLAR":     "$HOME ${X} $$",
		"GUILLEMETS": `"doubles"`,
		"ANTISLASH":  `a\nb`,
	}
	if _, _, err := b.tools.deployService(context.Background(), changeJob(t, b, true, values)); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(docker, "compose", "--project-directory", b.path("nextcloud"), "-f", b.path("nextcloud", "compose.yml"), "config", "--format", "json")
	// L'environnement de l'agent, pas celui du test : une variable du shell
	// passerait devant le .env.
	command.Env = composeEnvironment(os.Getenv("HOME"), "")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("docker compose config: %v", err)
	}
	var config struct {
		Services map[string]struct {
			Environment map[string]*string `json:"environment"`
		} `json:"services"`
	}
	if err := json.Unmarshal(output, &config); err != nil {
		t.Fatal(err)
	}
	values["GARDEE"] = "valeur gardée"
	for name, want := range values {
		got := config.Services["app"].Environment[name]
		if got == nil || *got != want {
			t.Errorf("%s: Compose reads %v, want %q", name, got, want)
		}
	}
}

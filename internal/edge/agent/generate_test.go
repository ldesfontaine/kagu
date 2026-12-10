package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-26 (PREP-T06-26.md) : un secret « tiré sur la machine ». L'ordre dit,
// dans env_change.generate, les noms à tirer, leurs alias, le tireur et la
// longueur ; l'agent tire par crypto/rand ce qui manque au .env et l'écrit
// sous le nom et ses alias, dans la fusion de T06-25. Il refuse avant toute
// écriture (secret_would_orphan_data) de tirer ce qui manque, ou de remplacer
// un nom tiré présent, quand un dossier de data/ du service n'est pas vide.

const reasonSecretWouldOrphanData = agentwire.ReasonSecretWouldOrphanData

// drawnSetWitness est une valeur saisie témoin, pour les ordres qui mêlent
// set et generate.
const drawnSetWitness = "TEMOIN-t0626-une-valeur-saisie-par-dessus-un-tire" // gitleaks:allow

// La base de l'exemple de D3 : DB_PASSWORD, lu par la base sous
// POSTGRES_PASSWORD.
var databasePassword = agentwire.GeneratedVariable{Name: "DB_PASSWORD", Aliases: []string{"POSTGRES_PASSWORD"}, Generator: "password", Length: 32}

// appAndBaseCompose : une application et sa base, chacune avec son dossier de
// données, toutes deux lisant le même .env (env_file de RenderCompose).
var appAndBaseCompose = func() string {
	compose, _, err := agentwire.RenderCompose("nextcloud", "svc_1", []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.4", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4", DataMounts: []agentwire.ComposeMount{{Dir: "db", Path: "/var/lib/postgresql/data"}}},
	})
	if err != nil {
		panic(err)
	}
	return string(compose)
}()

// paramsWithGenerate rend les paramètres de docker.deploy|update avec
// env_change.set et env_change.generate, dans l'ordre canonique des champs.
// Un generate présent et vide (« [] ») doit atteindre l'agent, ce que
// omitempty n'écrirait pas : il s'écrit à la place d'un témoin.
func paramsWithGenerate(params agentwire.DockerParams, set []string, generate []agentwire.GeneratedVariable) json.RawMessage {
	if set == nil && generate == nil {
		encoded, _ := json.Marshal(params)
		return encoded
	}
	written := generate
	if generate != nil && len(generate) == 0 {
		written = []agentwire.GeneratedVariable{{Name: "TEMOIN", Generator: "hex", Length: 16}}
	}
	params.EnvChange = &agentwire.EnvChange{Set: set, Generate: written}
	encoded, _ := json.Marshal(params)
	if written != nil && len(generate) == 0 {
		witness, _ := json.Marshal(written)
		encoded = bytes.Replace(encoded, witness, []byte("[]"), 1)
	}
	return encoded
}

func appAndBaseParams() agentwire.DockerParams {
	return agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: appAndBaseCompose, DataDirs: []string{"app", "db"}}
}

// drawOrder rend un ordre docker.deploy|update à env_change ; values est le
// secret (nil : aucun).
func drawOrder(seq int64, kind agentwire.Kind, set []string, generate []agentwire.GeneratedVariable, values map[string]string) agentwire.OrderBody {
	body := longOrder(seq, kind, nil)
	body.Params = paramsWithGenerate(appAndBaseParams(), set, generate)
	if values != nil {
		body.Secret = setSecret(values)
	}
	return body
}

// deployedAppAndBase déploie l'application et sa base, sans .env, par les
// outils (sans passer par le juge) : le dossier et data/app, data/db existent.
func deployedAppAndBase(t *testing.T, b *dockerBench) {
	t.Helper()
	job := dockerJob{params: appAndBaseParams(), root: b.root, trail: &deployTrail{}}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
}

// fillDatabase pose ce qu'une base initialisée laisse dans son dossier.
func fillDatabase(t *testing.T, b *dockerBench) {
	t.Helper()
	if err := os.WriteFile(b.path("nextcloud", "data", "db", "PG_VERSION"), []byte("16\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeMachineEnv(t *testing.T, b *dockerBench, content string) {
	t.Helper()
	if err := os.WriteFile(b.path("nextcloud", ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// envValuesOnDisk lit le .env de la machine comme Compose le lit.
func envValuesOnDisk(t *testing.T, name string) map[string]string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	values, err := dotenv.UnmarshalBytesWithLookup(content, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("Compose would refuse the .env: %v\n%s", err, content)
	}
	return values
}

// treeOf relève un dossier, octet pour octet : chemin relatif → mode et
// contenu (ou cible d'un lien).
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(root, path)
		var content []byte
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			content = []byte(target)
		case info.Mode().IsRegular():
			if content, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		tree[relative] = fmt.Sprintf("%v %q", info.Mode(), content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func assertSameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	for path, was := range before {
		if now, ok := after[path]; !ok || now != was {
			t.Errorf("%s changed: %s → %s", path, was, now)
		}
	}
	for path, now := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("%s appeared: %s", path, now)
		}
	}
}

// generatorAlphabets : ce que chaque tireur écrit (D3 §5 ; password : lettres
// et chiffres).
var generatorAlphabets = map[string]*regexp.Regexp{
	"password":  regexp.MustCompile(`^[A-Za-z0-9]+$`),
	"hex":       regexp.MustCompile(`^[0-9a-f]+$`),
	"base64url": regexp.MustCompile(`^[A-Za-z0-9_-]+$`),
}

// R-D3-3 : un service app + base se déploie sans aucune saisie. L'ordre ne
// porte ni secret ni valeur ; l'agent tire DB_PASSWORD et l'écrit aussi sous
// POSTGRES_PASSWORD : même valeur sous deux noms, de la longueur et de
// l'alphabet demandés, dans le .env en 0600 que l'application et la base
// lisent toutes deux.
func TestR_D3_3_AGeneratedSecretIsDrawnOnTheMachineUnderItsNameAndAliases(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	body := drawOrder(1, agentwire.KindDockerDeploy, nil, []agentwire.GeneratedVariable{databasePassword}, nil)
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}

	envPath := f.path("nextcloud", ".env")
	values := envValuesOnDisk(t, envPath)
	drawn := values["DB_PASSWORD"]
	if len(drawn) != 32 || !generatorAlphabets["password"].MatchString(drawn) {
		t.Fatalf("DB_PASSWORD = %q, want 32 letters and digits", drawn)
	}
	if values["POSTGRES_PASSWORD"] != drawn {
		t.Fatalf("the alias does not hold the same value: %q", values)
	}
	if len(values) != 2 {
		t.Fatalf(".env holds %v, want the name and its alias", slices.Sorted(maps.Keys(values)))
	}
	if got := mode(t, envPath); got != 0o600 {
		t.Fatalf(".env mode %v", got)
	}
	// L'application et la base lisent le même .env.
	compose, _ := os.ReadFile(f.path("nextcloud", composeFileName))
	if strings.Count(string(compose), "path: .env") != 2 {
		t.Fatalf("app and base do not both read the .env:\n%s", compose)
	}
}

// R-D3-3 : chaque tireur rend sa forme, à la longueur demandée, et deux noms
// tirés dans le même ordre ont deux valeurs.
func TestR_D3_3_EachGeneratorDrawsItsShapeAtTheAskedLength(t *testing.T) {
	b := newDockerBench(t)
	generate := []agentwire.GeneratedVariable{
		{Name: "A_PASSWORD", Generator: "password", Length: 16},
		{Name: "B_HEX", Generator: "hex", Length: 17},
		{Name: "C_TOKEN", Generator: "base64url", Length: 128},
		{Name: "D_PASSWORD", Generator: "password", Length: 16},
	}
	judged, err := decodeOrder(drawOrder(1, agentwire.KindDockerDeploy, nil, generate, nil))
	if err != nil {
		t.Fatalf("the order does not decode: %v", err)
	}
	job, refused := readDockerOrder(judged, b.root, false)
	if refused != nil {
		t.Fatalf("the order is refused: %+v", refused)
	}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	values := envValuesOnDisk(t, b.path("nextcloud", ".env"))
	for _, variable := range generate {
		value := values[variable.Name]
		if len(value) != variable.Length || !generatorAlphabets[variable.Generator].MatchString(value) {
			t.Errorf("%s (%s, %d) = %q", variable.Name, variable.Generator, variable.Length, value)
		}
	}
	if values["A_PASSWORD"] == values["D_PASSWORD"] {
		t.Error("two names drawn in one order hold the same value")
	}
}

// R-D3-3, « jamais plus » : un nom tiré déjà présent ne se tire pas une
// seconde fois. Le .env reste octet pour octet, data/ plein ou non.
func TestR_D3_3_APresentGeneratedSecretIsNeverDrawnAgain(t *testing.T) {
	for name, full := range map[string]bool{"data/ vide": false, "data/db plein": true} {
		t.Run(name, func(t *testing.T) {
			f := newDockerFlow(t, "docker.update")
			deployedAppAndBase(t, f.dockerBench)
			if full {
				fillDatabase(t, f.dockerBench)
			}
			const before = "# à la main\nDB_PASSWORD='tire-une-fois-garde-toujours'\nPOSTGRES_PASSWORD='tire-une-fois-garde-toujours'\n"
			writeMachineEnv(t, f.dockerBench, before)
			body := drawOrder(1, agentwire.KindDockerUpdate, nil, []agentwire.GeneratedVariable{databasePassword}, nil)
			f.runner.receive(f.signed(t, body))
			results := f.until(t, body.RunID)
			if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
				t.Fatalf("results %+v", results)
			}
			if content, _ := os.ReadFile(f.path("nextcloud", ".env")); string(content) != before {
				t.Fatalf(".env changed:\n%s", content)
			}
		})
	}
}

// R-D3-3 et T06-25 : un nom tiré et une valeur saisie partent dans le même
// ordre ; les deux sont dans le .env, les lignes d'avant restent.
func TestR_D3_3_TheDrawGoesInTheSameMergeAsTheSetValues(t *testing.T) {
	b := newDockerBench(t)
	deployedAppAndBase(t, b)
	writeMachineEnv(t, b, "# à la main\nGARDEE=valeur gardée\n")
	values := map[string]string{"SMTP_PASSWORD": drawnSetWitness}
	judged, err := decodeOrder(drawOrder(1, agentwire.KindDockerUpdate, []string{"SMTP_PASSWORD"}, []agentwire.GeneratedVariable{databasePassword}, values))
	if err != nil {
		t.Fatalf("the order does not decode: %v", err)
	}
	job, refused := readDockerOrder(judged, b.root, true)
	if refused != nil {
		t.Fatalf("the order is refused: %+v", refused)
	}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	got := envValuesOnDisk(t, b.path("nextcloud", ".env"))
	if got["GARDEE"] != "valeur gardée" || got["SMTP_PASSWORD"] != drawnSetWitness || len(got["DB_PASSWORD"]) != 32 || got["POSTGRES_PASSWORD"] != got["DB_PASSWORD"] {
		t.Fatalf(".env %q", got)
	}
	entries, _ := os.ReadDir(b.path("nextcloud"))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if strings.Join(names, " ") != ".env compose.yml data" {
		t.Fatalf("the folder holds %v", names)
	}
}

// R-D3-5 : quand un dossier de data/ du service n'est pas vide, l'agent ne
// tire pas un nom qui manque et ne remplace pas un nom tiré présent. Refus
// secret_would_orphan_data, « refusé » (rien n'a changé), le nom dans le
// résultat ; le dossier du service reste octet pour octet (compose.yml
// compris : le refus tombe avant toute écriture), Compose ne tourne pas, et
// la valeur saisie ne sort pas.
func TestR_D3_5_NoSecretIsDrawnOrReplacedOverData(t *testing.T) {
	cases := []struct {
		name   string
		env    string // "" : pas de .env
		set    []string
		values map[string]string
	}{
		{name: ".env effacé"},
		{name: ".env sans la ligne", env: "AUTRE=1\n"},
		{name: "le nom présent, son alias aussi, set vise le nom", env: "DB_PASSWORD='ancienne-valeur'\nPOSTGRES_PASSWORD='ancienne-valeur'\n",
			set: []string{"DB_PASSWORD"}, values: map[string]string{"DB_PASSWORD": drawnSetWitness}},
		{name: "set vise l'alias d'un nom tiré présent", env: "DB_PASSWORD='ancienne-valeur'\nPOSTGRES_PASSWORD='ancienne-valeur'\n",
			set: []string{"POSTGRES_PASSWORD"}, values: map[string]string{"POSTGRES_PASSWORD": drawnSetWitness}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newDockerFlow(t, "docker.update")
			deployedAppAndBase(t, f.dockerBench)
			fillDatabase(t, f.dockerBench)
			if c.env != "" {
				writeMachineEnv(t, f.dockerBench, c.env)
			}
			// Un compose.yml d'avant, reconnaissable : le réécrire serait une écriture.
			if err := os.WriteFile(f.path("nextcloud", composeFileName), []byte("# le compose d'avant\n"), composeFileMode); err != nil {
				t.Fatal(err)
			}
			before := treeOf(t, f.path("nextcloud"))
			ups := len(f.compose.upDirs)

			body := drawOrder(1, agentwire.KindDockerUpdate, c.set, []agentwire.GeneratedVariable{databasePassword}, c.values)
			f.runner.receive(f.signed(t, body))
			results := f.until(t, body.RunID)
			last := results[len(results)-1]
			if last.State != agentwire.ActionRefused || last.Reason != reasonSecretWouldOrphanData {
				t.Fatalf("results %+v, want refused %s", results, reasonSecretWouldOrphanData)
			}
			reported, _ := json.Marshal(results)
			if !strings.Contains(string(reported), "DB_PASSWORD") {
				t.Errorf("the refusal does not name the secret: %s", reported)
			}
			if strings.Contains(string(reported), drawnSetWitness) || strings.Contains(f.logs.String(), drawnSetWitness) {
				t.Errorf("the set value left the machine:\n%s\n%s", reported, f.logs.String())
			}
			assertSameTree(t, before, treeOf(t, f.path("nextcloud")))
			if len(f.compose.upDirs) != ups {
				t.Errorf("compose ran after the refusal: %v", f.compose.upDirs)
			}
		})
	}
}

// R-D3-5, l'autre côté : un dossier de données qui existe mais est vide
// n'empêche pas le tirage (un .env perdu avant le premier démarrage de la
// base).
func TestR_D3_5_AnEmptyDataDirLetsTheSecretBeDrawn(t *testing.T) {
	f := newDockerFlow(t, "docker.update")
	deployedAppAndBase(t, f.dockerBench)
	body := drawOrder(1, agentwire.KindDockerUpdate, nil, []agentwire.GeneratedVariable{databasePassword}, nil)
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}
	if values := envValuesOnDisk(t, f.path("nextcloud", ".env")); len(values["DB_PASSWORD"]) != 32 {
		t.Fatalf(".env %q", values)
	}
}

// R-D3-5 : un .env que l'agent ne sait pas lire n'est pas un .env « où le nom
// manque ». Ni un fichier que dotenv refuse, ni un fichier plus gros que la
// lecture bornée, ni un lien : rien n'est tiré, le fichier reste, l'ordre
// n'aboutit pas (la raison est un point ouvert, P8). Le piège : envOf rend
// "" pour tous ceux-là.
func TestR_D3_5_AnEnvThatCannotBeReadIsNotAMissingName(t *testing.T) {
	cases := map[string]func(t *testing.T, b *dockerBench) string{
		"refusé par dotenv": func(t *testing.T, b *dockerBench) string {
			writeMachineEnv(t, b, "DB_PASSWORD='a'b'\n")
			return b.path("nextcloud", ".env")
		},
		"plus gros que la lecture bornée": func(t *testing.T, b *dockerBench) string {
			writeMachineEnv(t, b, "DB_PASSWORD='garde'\nPOSTGRES_PASSWORD='garde'\n# "+strings.Repeat("x", maxEnvReadBytes)+"\n")
			return b.path("nextcloud", ".env")
		},
		"un lien vers l'extérieur": func(t *testing.T, b *dockerBench) string {
			outside := filepath.Join(cleanTempDir(t), "ailleurs")
			if err := os.WriteFile(outside, []byte("DB_PASSWORD='garde'\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, b.path("nextcloud", ".env")); err != nil {
				t.Fatal(err)
			}
			return outside
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			deployedAppAndBase(t, b)
			fillDatabase(t, b)
			watched := prepare(t, b)
			before, _ := os.ReadFile(watched)
			tree := treeOf(t, b.path("nextcloud"))

			judged, err := decodeOrder(drawOrder(1, agentwire.KindDockerUpdate, nil, []agentwire.GeneratedVariable{databasePassword}, nil))
			if err != nil {
				t.Fatalf("the order does not decode: %v", err)
			}
			job, refused := readDockerOrder(judged, b.root, true)
			if refused != nil {
				t.Fatalf("the order is refused before reading the .env: %+v", refused)
			}
			if _, _, err := b.tools.deployService(context.Background(), job); err == nil {
				t.Fatal("an unreadable .env was taken for a missing name")
			}
			if after, _ := os.ReadFile(watched); string(after) != string(before) {
				t.Fatalf("the .env changed: %q", after)
			}
			assertSameTree(t, tree, treeOf(t, b.path("nextcloud")))
		})
	}
}

// R-SEC-5 : aucun ordre ne retire une valeur. Un nom du .env absent de
// generate et de set garde sa ligne ; un commentaire reste ; le tirage ne
// fait qu'ajouter.
func TestR_SEC_5_NoOrderRemovesAValue(t *testing.T) {
	const before = "# posé à la main\n" +
		"GARDEE=valeur gardée # un commentaire\n" +
		"ANCIEN_TIRE='retire-de-la-declaration'\n" +
		"export AUTRE=\"x y\"\n"
	b := newDockerBench(t)
	deployedAppAndBase(t, b)
	writeMachineEnv(t, b, before)
	judged, err := decodeOrder(drawOrder(1, agentwire.KindDockerUpdate, nil, []agentwire.GeneratedVariable{databasePassword}, nil))
	if err != nil {
		t.Fatalf("the order does not decode: %v", err)
	}
	job, refused := readDockerOrder(judged, b.root, true)
	if refused != nil {
		t.Fatalf("the order is refused: %+v", refused)
	}
	if _, _, err := b.tools.deployService(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(b.path("nextcloud", ".env"))
	for _, line := range strings.SplitAfter(before, "\n") {
		if !strings.Contains(string(content), line) {
			t.Errorf("the line %q was dropped:\n%s", line, content)
		}
	}
	values := envValuesOnDisk(t, b.path("nextcloud", ".env"))
	if values["ANCIEN_TIRE"] != "retire-de-la-declaration" || values["GARDEE"] != "valeur gardée" || values["AUTRE"] != "x y" {
		t.Errorf(".env %q", values)
	}
}

// R-SEC-3 : la valeur tirée ne quitte pas la machine. Compose la cite (en
// clair, en URL, en base64) : la sortie la masque, puisque le masque lit le
// .env écrit. Ni le résultat ni le journal de l'agent ni son identité ne la
// portent ; le .env, si.
func TestR_SEC_3_AGeneratedValueNeverLeavesTheMachine(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	var drawn string
	f.compose.onUp = func(int) error {
		drawn = envValuesOnDisk(t, f.path("nextcloud", ".env"))["DB_PASSWORD"]
		f.compose.lines = []agentwire.OutputLine{
			{Stream: "stderr", Line: "db  | FATAL: password authentication failed: " + drawn},
			{Stream: "stderr", Line: "app | dsn=postgres://u:" + url.QueryEscape(drawn) + "@db"},
			{Stream: "stderr", Line: "app | " + base64.StdEncoding.EncodeToString([]byte(drawn))},
		}
		return nil
	}
	body := drawOrder(1, agentwire.KindDockerDeploy, nil, []agentwire.GeneratedVariable{databasePassword}, nil)
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}
	if len(drawn) != 32 {
		t.Fatalf("nothing was drawn before up: %q", drawn)
	}
	reported, _ := json.Marshal(results)
	for _, form := range []string{drawn, url.QueryEscape(drawn), base64.StdEncoding.EncodeToString([]byte(drawn))} {
		if strings.Contains(string(reported), form) || strings.Contains(f.logs.String(), form) {
			t.Fatalf("the drawn value left the machine (%q):\n%s\n%s", form, reported, f.logs.String())
		}
	}
	if !strings.Contains(string(reported), redactedText) {
		t.Fatalf("the output was not masked: %s", reported)
	}
	if identity, _ := f.stateDir.ReadFile(identityFile); strings.Contains(string(identity), drawn) {
		t.Fatal("the drawn value reached the identity file")
	}
	if params := string(body.Params); strings.Contains(params, drawn) {
		t.Fatal("the drawn value is in the order")
	}
}

// Bornes de env_change.generate (D3 §5), rejugées par l'agent sur un ordre
// signé : chaque cas est bad_order, rien sous la racine, rien dans le
// journal. Les cas passent aujourd'hui pour une mauvaise raison (tout
// env_change est refusé) : ils ne prouvent quelque chose qu'une fois le
// témoin vert.
func TestDrawOrder_TheAgentRejudgesTheBoundsOfGenerate(t *testing.T) {
	t.Run("témoin : les bornes hautes et basses", func(t *testing.T) {
		generate := []agentwire.GeneratedVariable{
			{Name: "A", Aliases: []string{"A1", "A2", "A3", "A4"}, Generator: "password", Length: 16},
			{Name: "b_minuscule", Generator: "hex", Length: 128},
			{Name: "C", Generator: "base64url", Length: 64},
		}
		judged, err := decodeOrder(drawOrder(1, agentwire.KindDockerDeploy, nil, generate, nil))
		if err != nil {
			t.Fatalf("a valid generate does not decode: %v", err)
		}
		if _, refused := readDockerOrder(judged, "/srv/workspace", false); refused != nil {
			t.Fatalf("a valid generate is refused: %+v", refused)
		}
	})

	cases := []struct {
		name     string
		set      []string
		generate []agentwire.GeneratedVariable
		values   map[string]string
	}{
		{name: "cinq alias", generate: []agentwire.GeneratedVariable{{Name: "A", Aliases: []string{"B", "C", "D", "E", "F"}, Generator: "password", Length: 32}}},
		{name: "un tireur inconnu", generate: []agentwire.GeneratedVariable{{Name: "A", Generator: "uuid", Length: 32}}},
		{name: "un tireur vide", generate: []agentwire.GeneratedVariable{{Name: "A", Length: 32}}},
		{name: "longueur 15", generate: []agentwire.GeneratedVariable{{Name: "A", Generator: "password", Length: 15}}},
		{name: "longueur 129", generate: []agentwire.GeneratedVariable{{Name: "A", Generator: "password", Length: 129}}},
		{name: "longueur négative", generate: []agentwire.GeneratedVariable{{Name: "A", Generator: "hex", Length: -32}}},
		{name: "un nom hors motif", generate: []agentwire.GeneratedVariable{{Name: "1A", Generator: "password", Length: 32}}},
		{name: "un nom avec un égal", generate: []agentwire.GeneratedVariable{{Name: "A=B", Generator: "password", Length: 32}}},
		{name: "un nom vide", generate: []agentwire.GeneratedVariable{{Name: "", Generator: "password", Length: 32}}},
		{name: "un alias hors motif", generate: []agentwire.GeneratedVariable{{Name: "A", Aliases: []string{"B C"}, Generator: "password", Length: 32}}},
		{name: "un alias qui est le nom", generate: []agentwire.GeneratedVariable{{Name: "A", Aliases: []string{"A"}, Generator: "password", Length: 32}}},
		{name: "un alias en double", generate: []agentwire.GeneratedVariable{{Name: "A", Aliases: []string{"B", "B"}, Generator: "password", Length: 32}}},
		{name: "un nom tiré deux fois", generate: []agentwire.GeneratedVariable{{Name: "A", Generator: "password", Length: 32}, {Name: "A", Generator: "hex", Length: 32}}},
		{name: "un alias qui est un autre nom tiré", generate: []agentwire.GeneratedVariable{
			{Name: "A", Aliases: []string{"B"}, Generator: "password", Length: 32}, {Name: "B", Generator: "hex", Length: 32}}},
		{name: "un alias partagé par deux noms", generate: []agentwire.GeneratedVariable{
			{Name: "A", Aliases: []string{"C"}, Generator: "password", Length: 32}, {Name: "B", Aliases: []string{"C"}, Generator: "hex", Length: 32}}},
		{name: "un generate vide", generate: []agentwire.GeneratedVariable{}},
		{name: "le secret porte la valeur d'un nom à tirer", generate: []agentwire.GeneratedVariable{databasePassword},
			values: map[string]string{"DB_PASSWORD": drawnSetWitness}},
		{name: "le secret porte la valeur d'un alias", set: []string{"SMTP_PASSWORD"}, generate: []agentwire.GeneratedVariable{databasePassword},
			values: map[string]string{"SMTP_PASSWORD": drawnSetWitness, "POSTGRES_PASSWORD": drawnSetWitness}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newDockerFlow(t, "docker.deploy")
			body := drawOrder(1, agentwire.KindDockerDeploy, c.set, c.generate, c.values)
			f.runner.receive(f.signed(t, body))
			results := f.until(t, body.RunID)
			last := results[len(results)-1]
			if last.State == agentwire.ActionSucceeded || last.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("results %+v, want bad_order", results)
			}
			if _, err := os.Lstat(f.root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a refused order wrote under the root: %v", err)
			}
			reported, _ := json.Marshal(results)
			if strings.Contains(string(reported), drawnSetWitness) || strings.Contains(f.logs.String(), drawnSetWitness) {
				t.Fatalf("the value leaked from a refused order:\n%s\n%s", reported, f.logs.String())
			}
		})
	}
}

// La raison est de la liste fermée, comptée parmi les refus d'avant
// l'écriture (« refusé », rien n'a changé), et dite dans chaque catalogue.
func TestSecretWouldOrphanData_IsAReasonRefusedBeforeWriting(t *testing.T) {
	if !slices.Contains(agentwire.RefusalReasons(), reasonSecretWouldOrphanData) {
		t.Errorf("%s is not in agentwire.RefusalReasons", reasonSecretWouldOrphanData)
	}
	if !isRefusedBeforeWriting(reasonSecretWouldOrphanData) {
		t.Errorf("%s is not refused before writing", reasonSecretWouldOrphanData)
	}
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range lang.Codes() {
		if !slices.Contains(catalogs.For(code).Keys(), "action.reason_"+reasonSecretWouldOrphanData) {
			t.Errorf("%s: no action.reason_%s", code, reasonSecretWouldOrphanData)
		}
	}
}

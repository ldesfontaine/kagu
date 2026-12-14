package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// T06-33 (PREP-T06-33.md) : un fichier déclaré cite un secret par
// {{kagu:NOM}}. L'agent, après la fusion du .env (T06-25, T06-26), vérifie
// que chaque NOM cité y est, sinon refuse variable_missing avant toute
// écriture ; puis il écrit le fichier rempli. La valeur est celle que
// Compose lit (dotenv). Le rapport porte l'empreinte du contenu déclaré.
// Rien d'autre que {{kagu:NOM}} n'est interprété.

// reasonVariableMissing : agentwire.ReasonVariableMissing après le code (le
// littéral évite un pont de plus).
const reasonVariableMissing = "variable_missing"

// Des mots de passe de test, pas des secrets.
const (
	smtpWitness    = "TEMOIN-7f3a9c2e51-t0633"   // gitleaks:allow
	smtpOldWitness = "TEMOIN-ancien-0633-a1b2c3" // gitleaks:allow
)

// msmtprc : un fichier qui cite le mot de passe SMTP, à côté d'une
// variable nginx qui reste du texte.
var msmtprc = refFile{
	Unit: "app", Name: "msmtprc", Path: "/etc/msmtprc",
	Content: "account default\npassword {{kagu:SMTP_PASSWORD}}\n# proxy_set_header Host $host;\n",
	Refs:    []string{"SMTP_PASSWORD"},
}

func msmtprcFilledWith(value string) string {
	return strings.Replace(msmtprc.Content, "{{kagu:SMTP_PASSWORD}}", value, 1)
}

// deployedWithEnv déploie le service du banc sans fichier, par les outils,
// puis pose le .env de la machine tel quel (un déploiement d'avant l'a
// écrit).
func deployedRefService(t *testing.T, b *dockerBench, env string) {
	t.Helper()
	if _, _, err := b.tools.deployService(context.Background(), b.job(false)); err != nil {
		t.Fatal(err)
	}
	if env == "" {
		return
	}
	if err := os.WriteFile(b.path("nextcloud", ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
}

// deployRefs joue un ordre et rend ce que le serveur lirait.
func deployRefs(t *testing.T, b *dockerBench, job dockerJob) agentwire.ActionResult {
	t.Helper()
	output, err := b.tools.deployAndJudge(context.Background(), job)
	return dockerResultOf("run_1", output, *job.trail, err)
}

// refFile : un fichier déclaré d'une unité, tel que l'ordre le porte, avec
// son chemin dans le conteneur pour le rendu.
type refFile struct {
	Unit    string
	Name    string
	Path    string
	Content string
	Refs    []string
}

func (file refFile) orderFile() agentwire.OrderFile {
	return agentwire.OrderFile{Unit: file.Unit, Name: file.Name, SHA256: testkit.SHA256Hex([]byte(file.Content)), Content: []byte(file.Content), Refs: file.Refs}
}

// refParams rend les paramètres du service « nextcloud » du banc (unités app
// et db, data/app) avec ces fichiers : le compose est celui que le serveur
// rendrait, l'ordre porte les fichiers tels quels (refs compris, même faux).
func refParams(t *testing.T, files []refFile, set map[string]string) agentwire.DockerParams {
	t.Helper()
	units := []agentwire.ComposeUnit{
		{Name: "app", Image: "nextcloud:29.0.4", Ports: []string{"8080:80"}, DataMounts: []agentwire.ComposeMount{{Dir: "app", Path: "/var/www/html"}}},
		{Name: "db", Image: "postgres:16.4"},
	}
	var ordered []agentwire.OrderFile
	for _, file := range files {
		for index := range units {
			if units[index].Name == file.Unit {
				units[index].Files = append(units[index].Files, agentwire.ComposeFile{Name: file.Name, Path: file.Path, SHA256: testkit.SHA256Hex([]byte(file.Content))})
			}
		}
		ordered = append(ordered, file.orderFile())
	}
	compose, dataDirs, err := agentwire.RenderCompose("nextcloud", "svc_1", units)
	if err != nil {
		t.Fatal(err)
	}
	params := agentwire.DockerParams{ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: string(compose), DataDirs: dataDirs, Files: ordered}
	if set != nil {
		params.EnvChange = &agentwire.EnvChange{Set: slices.Sorted(maps.Keys(set))}
	}
	return params
}

// refJob rend le job d'un docker.deploy (update faux) ou docker.update du
// service du banc, avec ces fichiers, dont les refs sont celles du contenu ;
// set est env_change.set (nil : l'ordre ne change pas le .env).
func refJob(t *testing.T, b *dockerBench, update bool, files []refFile, set map[string]string) dockerJob {
	t.Helper()
	truthful := slices.Clone(files)
	for index := range truthful {
		truthful[index].Refs = agentwire.FileRefs(truthful[index].Content)
	}
	return dockerJob{params: refParams(t, truthful, set), update: update, root: b.root, set: set, trail: &deployTrail{}}
}

// refOrderParams rend les paramètres signés d'un docker.update qui porte ces
// fichiers, tels quels (refs compris, même faux) : le juge des ordres les
// relit (readDockerOrder).
func refOrderParams(t *testing.T, files []refFile) json.RawMessage {
	t.Helper()
	return confParamsJSON(t, refParams(t, files, nil))
}

// reportedRefDigests rend l'empreinte que le rapport donne de chaque fichier
// déclaré, par « <unité>/<nom> ».
func reportedRefDigests(t *testing.T, result agentwire.ActionResult) map[string]string {
	t.Helper()
	if result.Deploy == nil {
		t.Fatalf("the result has no deploy section: %+v", result)
	}
	return result.Deploy.Files
}

// resultSays dit si le résultat nomme ce texte : raison, sortie ou journal.
func resultSays(result agentwire.ActionResult, text string) bool {
	encoded, _ := json.Marshal(result)
	return bytes.Contains(encoded, []byte(text))
}

// witnessForms : la valeur témoin et ses formes que le masque connaît.
func witnessForms(value string) []string {
	return []string{value, base64.StdEncoding.EncodeToString([]byte(value)), base64.URLEncoding.EncodeToString([]byte(value))}
}

// R-D4-5 : l'agent met la valeur du .env à la place de {{kagu:NOM}}, à
// l'écriture ; le reste du fichier ne bouge pas. La valeur est celle que
// Compose lit, après la fusion de l'ordre. Le test qui ferme le ticket côté
// agent.
func TestR_D4_5_TheAgentFillsTheFileFromTheMergedEnv(t *testing.T) {
	cases := map[string]struct {
		machineEnv string
		set        map[string]string
		want       string
	}{
		"the value kept on the machine":    {machineEnv: "SMTP_PASSWORD=" + smtpWitness + "\n", want: smtpWitness},
		"the value the order sets":         {set: map[string]string{"SMTP_PASSWORD": smtpWitness}, want: smtpWitness},
		"the order wins over the machine":  {machineEnv: "SMTP_PASSWORD=" + smtpOldWitness + "\n", set: map[string]string{"SMTP_PASSWORD": smtpWitness}, want: smtpWitness},
		"quotes are read as Compose does":  {machineEnv: "SMTP_PASSWORD='a b # c'\n", want: "a b # c"},
		"a comment is cut as Compose does": {machineEnv: "SMTP_PASSWORD=" + smtpWitness + " # note\n", want: smtpWitness},
		"interpolation as Compose does":    {machineEnv: "BASE=" + smtpWitness + "\nSMTP_PASSWORD=${BASE}-x\n", want: smtpWitness + "-x"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			var logs bytes.Buffer
			b.tools.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			deployedRefService(t, b, c.machineEnv)
			result := deployRefs(t, b, refJob(t, b, true, []refFile{msmtprc}, c.set))
			if result.State != agentwire.ActionSucceeded {
				t.Fatalf("result %+v", result)
			}
			if got := readRefFile(t, b.path("nextcloud", "conf", "app", "msmtprc")); got != msmtprcFilledWith(c.want) {
				t.Fatalf("the written file holds %q, want %q", got, msmtprcFilledWith(c.want))
			}
			if len(b.compose.upDirs) != 2 {
				t.Fatalf("compose ran %d times", len(b.compose.upDirs))
			}
			// Le fichier rempli ne quitte pas la machine : ni le résultat, ni
			// le journal de l'agent ne portent la valeur.
			for _, form := range witnessForms(c.want) {
				if resultSays(result, form) || strings.Contains(logs.String(), form) {
					t.Fatalf("the value leaves the machine (%q): %+v\n%s", form, result, logs.String())
				}
			}
		})
	}
}

// D4 §5, §6 : un NOM cité absent du .env fusionné est refusé
// variable_missing, avec le nom, avant toute écriture : le dossier reste
// octet pour octet, Compose ne tourne pas, le résultat est « refusé ».
func TestR_D4_5_AMissingNameIsRefusedBeforeAnyWrite(t *testing.T) {
	other := refFile{Unit: "db", Name: "init.sql", Path: "/docker-entrypoint-initdb.d/init.sql", Content: "-- {{kagu:DB_PASSWORD}}\n", Refs: []string{"DB_PASSWORD"}}
	plain := refFile{Unit: "app", Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: "events {}\n"}
	cases := map[string]struct {
		machineEnv string
		set        map[string]string
		files      []refFile
		missing    string
	}{
		"no .env on the machine":          {files: []refFile{msmtprc}, missing: "SMTP_PASSWORD"},
		"another name only":               {machineEnv: "DB_PASSWORD=" + smtpWitness + "\n", files: []refFile{msmtprc}, missing: "SMTP_PASSWORD"},
		"the case differs":                {machineEnv: "smtp_password=" + smtpWitness + "\n", files: []refFile{msmtprc}, missing: "SMTP_PASSWORD"},
		"only in a comment":               {machineEnv: "# SMTP_PASSWORD=" + smtpWitness + "\n", files: []refFile{msmtprc}, missing: "SMTP_PASSWORD"},
		"the order sets another name":     {set: map[string]string{"DB_PASSWORD": smtpWitness}, files: []refFile{msmtprc}, missing: "SMTP_PASSWORD"},
		"the second file of another unit": {machineEnv: "SMTP_PASSWORD=" + smtpWitness + "\n", files: []refFile{plain, msmtprc, other}, missing: "DB_PASSWORD"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			deployedRefService(t, b, c.machineEnv)
			before := treeOf(t, b.root)
			result := deployRefs(t, b, refJob(t, b, true, c.files, c.set))
			if result.State != agentwire.ActionRefused || !strings.HasPrefix(result.Reason, reasonVariableMissing) {
				t.Fatalf("result %+v, want refused %s", result, reasonVariableMissing)
			}
			if !resultSays(result, c.missing) {
				t.Fatalf("the refusal does not name %s: %+v", c.missing, result)
			}
			assertSameTree(t, before, treeOf(t, b.root))
			if len(b.compose.upDirs) != 1 {
				t.Fatalf("compose ran after the refusal: %v", b.compose.upDirs)
			}
			if resultSays(result, smtpWitness) {
				t.Fatalf("a value of the .env is in the result: %+v", result)
			}
		})
	}

	t.Run("a first deployment leaves no folder", func(t *testing.T) {
		b := newDockerBench(t)
		result := deployRefs(t, b, refJob(t, b, false, []refFile{msmtprc}, nil))
		if result.State != agentwire.ActionRefused || !strings.HasPrefix(result.Reason, reasonVariableMissing) {
			t.Fatalf("result %+v", result)
		}
		if _, err := os.Lstat(b.path("nextcloud")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the service folder exists after the refusal: %v", err)
		}
		if len(b.compose.upDirs) != 0 {
			t.Fatalf("compose ran: %v", b.compose.upDirs)
		}
	})
}

// Le piège de T06-26 : envOf rend "" pour un .env illisible. Pour une
// référence, un .env qu'on ne lit pas n'est jamais un .env où la valeur est
// vide : rien n'est rempli de vide, rien n'est écrit, Compose ne tourne pas.
func TestR_D4_5_AnUnreadableEnvNeverFillsAnEmptyValue(t *testing.T) {
	outside := filepath.Join(cleanTempDir(t), "ailleurs.env")
	if err := os.WriteFile(outside, []byte("SMTP_PASSWORD="+smtpWitness+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(t *testing.T, b *dockerBench){
		"dotenv refuses it": func(t *testing.T, b *dockerBench) {
			writeRefEnv(t, b, "SMTP_PASSWORD=\""+smtpWitness+"\n")
		},
		"larger than the agent reads": func(t *testing.T, b *dockerBench) {
			writeRefEnv(t, b, "SMTP_PASSWORD="+smtpWitness+"\n"+strings.Repeat("# remplissage\n", maxEnvReadBytes/14+1))
		},
		"a link out of the folder": func(t *testing.T, b *dockerBench) {
			if err := os.Symlink(outside, b.path("nextcloud", ".env")); err != nil {
				t.Fatal(err)
			}
		},
		"a folder in its place": func(t *testing.T, b *dockerBench) {
			if err := os.Mkdir(b.path("nextcloud", ".env"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			b := newDockerBench(t)
			deployedRefService(t, b, "")
			spoil(t, b)
			before := treeOf(t, b.root)
			result := deployRefs(t, b, refJob(t, b, true, []refFile{msmtprc}, nil))
			if result.State == agentwire.ActionSucceeded {
				t.Fatalf("an unreadable .env let the file be written: %+v", result)
			}
			assertSameTree(t, before, treeOf(t, b.root))
			if len(b.compose.upDirs) != 1 {
				t.Fatalf("compose ran: %v", b.compose.upDirs)
			}
			if resultSays(result, smtpWitness) {
				t.Fatalf("a value is in the result: %+v", result)
			}
		})
	}
}

// Le piège du ticket : rien d'autre que {{kagu:NOM}} n'est interprété. Un
// fichier sans référence, ou dont les formes voisines ne sont pas des
// références, s'écrit octet pour octet, même si le .env a ces noms.
func TestR_D4_5_OnlyAKaguReferenceIsFilledOnTheMachine(t *testing.T) {
	content := strings.Join([]string{
		"proxy_set_header Host $host;",
		"set $SMTP_PASSWORD ${SMTP_PASSWORD};",
		"{{ .Values.SMTP_PASSWORD }} {{.SMTP_PASSWORD}}",
		"{{ kagu:SMTP_PASSWORD }} {{kagu: SMTP_PASSWORD}} {{KAGU:SMTP_PASSWORD}}",
		"{kagu:SMTP_PASSWORD} {{kagu:SMTP_PASSWORD} %(SMTP_PASSWORD)s",
		"",
	}, "\n")
	nginx := refFile{Unit: "app", Name: "nginx.conf", Path: "/etc/nginx/nginx.conf", Content: content, Refs: []string{}}
	b := newDockerBench(t)
	deployedRefService(t, b, "SMTP_PASSWORD="+smtpWitness+"\nhost=une-machine\nHOME=/root\n")
	result := deployRefs(t, b, refJob(t, b, true, []refFile{nginx}, nil))
	if result.State != agentwire.ActionSucceeded {
		t.Fatalf("result %+v", result)
	}
	if got := readRefFile(t, b.path("nextcloud", "conf", "app", "nginx.conf")); got != content {
		t.Fatalf("the file was interpreted:\n%s\nwant\n%s", got, content)
	}
}

// R-D4-5 : une valeur qui ressemble à une référence ou à une variable est
// écrite telle quelle, jamais relue : le remplissage se fait en un passage.
func TestR_D4_5_AFilledValueIsNeverReadAgain(t *testing.T) {
	b := newDockerBench(t)
	deployedRefService(t, b, "SMTP_PASSWORD='{{kagu:DB_PASSWORD}} $host'\nDB_PASSWORD="+smtpWitness+"\n")
	result := deployRefs(t, b, refJob(t, b, true, []refFile{msmtprc}, nil))
	if result.State != agentwire.ActionSucceeded {
		t.Fatalf("result %+v", result)
	}
	got := readRefFile(t, b.path("nextcloud", "conf", "app", "msmtprc"))
	if got != msmtprcFilledWith("{{kagu:DB_PASSWORD}} $host") || strings.Contains(got, smtpWitness) {
		t.Fatalf("the file holds %q", got)
	}
}

// D4 §5, piège du ticket : le rapport porte l'empreinte du contenu déclaré,
// jamais celle du fichier rempli : elle dirait quelque chose du secret.
func TestR_D4_5_TheReportCarriesTheDeclaredDigestNeverTheFilledOne(t *testing.T) {
	b := newDockerBench(t)
	deployedRefService(t, b, "SMTP_PASSWORD="+smtpWitness+"\n")
	result := deployRefs(t, b, refJob(t, b, true, []refFile{msmtprc}, nil))
	if result.State != agentwire.ActionSucceeded {
		t.Fatalf("result %+v", result)
	}
	declared := testkit.SHA256Hex([]byte(msmtprc.Content))
	filled := testkit.SHA256Hex([]byte(msmtprcFilledWith(smtpWitness)))
	digests := reportedRefDigests(t, result)
	if got := digests["app/msmtprc"]; got != declared {
		t.Fatalf("reported digest %q, want the declared %q (%v)", got, declared, digests)
	}
	if resultSays(result, filled) {
		t.Fatal("the digest of the filled file is in the result")
	}
}

// D4 §5 : refs est la liste des noms que le contenu cite (agentwire, une
// définition). Un ordre dont refs ne dit pas ce que le contenu cite est mal
// formé (P7 : l'agent relit le contenu, il ne se fie pas à refs).
func TestR_D4_5_TheRefsOfAnOrderAreThoseOfItsContent(t *testing.T) {
	cases := map[string][]string{
		"refs empty, the content cites": {},
		"refs name another variable":    {"DB_PASSWORD"},
		"refs name one more":            {"SMTP_PASSWORD", "DB_PASSWORD"},
		"refs out of the name shape":    {"SMTP-PASSWORD"},
		"refs cite twice the same name": {"SMTP_PASSWORD", "SMTP_PASSWORD"},
		"refs in another case":          {"smtp_password"},
	}
	for name, refs := range cases {
		t.Run(name, func(t *testing.T) {
			forged := msmtprc
			forged.Refs = refs
			refused := readConfRefOrder(t, refOrderParams(t, []refFile{forged}))
			if refused == nil || refused.Reason != agentwire.ReasonBadOrder {
				t.Fatalf("refused %+v, want %s", refused, agentwire.ReasonBadOrder)
			}
		})
	}
	t.Run("the true refs are accepted", func(t *testing.T) {
		if refused := readConfRefOrder(t, refOrderParams(t, []refFile{msmtprc})); refused != nil {
			t.Fatalf("refused %+v", refused)
		}
	})
}

// variable_missing se juge avant toute écriture : le serveur le lit
// « refusé », rien n'a changé (D4 §6).
func TestVariableMissing_IsARefusalBeforeWriting(t *testing.T) {
	if !isRefusedBeforeWriting(reasonVariableMissing) {
		t.Fatalf("%s is not refused before writing", reasonVariableMissing)
	}
	result := dockerResultOf("run_1", nil, deployTrail{}, failWith(reasonVariableMissing, errors.New("SMTP_PASSWORD is not in the .env")))
	if result.State != agentwire.ActionRefused {
		t.Fatalf("result %+v", result)
	}
}

func readRefFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name) // #nosec G304 -- un fichier du banc.
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func writeRefEnv(t *testing.T, b *dockerBench, content string) {
	t.Helper()
	if err := os.WriteFile(b.path("nextcloud", ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readConfRefOrder juge des paramètres comme l'agent les reçoit, signés,
// pour un docker.update.
func readConfRefOrder(t *testing.T, params json.RawMessage) *agentwire.ActionResult {
	t.Helper()
	_, refused := readDockerOrder(judgedOf(t, agentwire.OrderBody{RunID: "run_1", Kind: agentwire.KindDockerUpdate, Params: params}), "/srv/workspace", true)
	return refused
}

// R-D4-3 s'applique aussi au fichier rempli : l'armement du retour le garde
// sous la même borne. Un fichier qui la dépasse une fois rempli est refusé
// avant toute écriture ; à la borne exacte, il s'écrit et la montée suivante
// peut l'armer.
func TestR_D4_3_AFilledFileOutOfBoundsIsRefusedBeforeAnyWrite(t *testing.T) {
	const valueSize = 4096
	value := strings.Repeat("v", valueSize)
	env := "SMTP_PASSWORD=" + value + "\n"
	sized := func(filledSize int) refFile {
		reference := "{{kagu:SMTP_PASSWORD}}"
		padding := strings.Repeat("#", filledSize-valueSize)
		return refFile{Unit: "app", Name: "msmtprc", Path: "/etc/msmtprc", Content: reference + padding}
	}

	t.Run("one byte over is refused", func(t *testing.T) {
		b := newDockerBench(t)
		deployedRefService(t, b, env)
		before := treeOf(t, b.root)
		file := sized(agentwire.MaxConfFileBytes + 1)
		result := deployRefs(t, b, refJob(t, b, true, []refFile{file}, nil))
		if result.State != agentwire.ActionRefused || result.Reason != agentwire.ReasonFileFilledTooLarge {
			t.Fatalf("result %+v, want refused %s", result, agentwire.ReasonFileFilledTooLarge)
		}
		if !resultSays(result, "app/msmtprc") {
			t.Fatalf("the refusal does not name the file: %+v", result)
		}
		assertSameTree(t, before, treeOf(t, b.root))
		if len(b.compose.upDirs) != 1 {
			t.Fatalf("compose ran after the refusal: %v", b.compose.upDirs)
		}
		if resultSays(result, value) {
			t.Fatal("the value is in the result")
		}
	})

	t.Run("the exact bound is written and the next upgrade arms", func(t *testing.T) {
		b := newSafetyBench(t)
		writeRefEnv(t, b.dockerBench, env)
		file := sized(agentwire.MaxConfFileBytes)
		result := deployRefs(t, b.dockerBench, refJob(t, b.dockerBench, true, []refFile{file}, nil))
		if result.State != agentwire.ActionSucceeded {
			t.Fatalf("result %+v", result)
		}
		service := b.path("nextcloud")
		if _, err := b.tools.armRollback(mustOpen(t, service), b.upgradeJob()); err != nil {
			t.Fatalf("the next upgrade cannot arm: %v", err)
		}
		kept := readRefFile(t, filepath.Join(service, "conf.previous", "app", "msmtprc"))
		if kept != value+strings.Repeat("#", agentwire.MaxConfFileBytes-valueSize) {
			t.Fatalf("conf.previous holds %d bytes, not the filled file", len(kept))
		}
	})
}

// R-B1-1 (test qui ferme FIX-T0711-SSO-LEVER) : le proxy de Kagu déployé en
// SSO reçoit la route fixe que le serveur rend ; l'agent y remplit le secret
// de l'.env que setup a écrit, et la route écrite le porte, sans marqueur
// (Traefik ne charge pas un fichier qui garde un « {{ »).
func TestR_B1_1_SSOWithTheManagedProxyFillsTheSecretInTheWrittenRoute(t *testing.T) {
	const forwardSecret = "temoin-sso-9d41c7e0b2-fixt0711" // gitleaks:allow
	route, err := agentwire.RenderFixedRoute([]string{"kagu.example.org"}, 8080, &agentwire.FixedRouteSSO{
		ForwardAuth: "http://authelia:9091/api/authz/forward-auth", OpenPaths: []string{"/agent/", "/ping/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixed := refFile{Unit: agentwire.ProxySeatUnit, Name: agentwire.FixedRouteFile, Path: "/etc/traefik/dynamic/kagu.yml", Content: route}
	fixed.Refs = agentwire.FileRefs(route)
	if !slices.Equal(fixed.Refs, []string{agentwire.ForwardSecretKey}) {
		t.Fatalf("the route cites %v", fixed.Refs)
	}
	deployProxy := func(t *testing.T, env string) (*dockerBench, agentwire.ActionResult) {
		b := newDockerBench(t)
		deployedRefService(t, b, env)
		params := refParams(t, nil, nil)
		params.Files = []agentwire.OrderFile{fixed.orderFile()}
		job := dockerJob{params: params, update: true, root: b.root, trail: &deployTrail{}}
		return b, deployRefs(t, b, job)
	}
	written := func(b *dockerBench) string {
		return readRefFile(t, b.path("nextcloud", "conf", agentwire.ProxySeatUnit, agentwire.FixedRouteFile))
	}

	t.Run("the secret of the .env is in the written route", func(t *testing.T) {
		b, result := deployProxy(t, agentwire.ForwardSecretKey+"="+forwardSecret+"\n")
		if result.State != agentwire.ActionSucceeded {
			t.Fatalf("result %+v", result)
		}
		got := written(b)
		if !strings.Contains(got, forwardSecret) || strings.Contains(got, "{{") {
			t.Fatalf("the written route:\n%s", got)
		}
		for _, form := range witnessForms(forwardSecret) {
			if resultSays(result, form) {
				t.Fatalf("the result carries the secret (%q): %+v", form, result)
			}
		}
	})

	t.Run("without the secret in the .env nothing is written", func(t *testing.T) {
		b, result := deployProxy(t, "")
		if result.State == agentwire.ActionSucceeded || !resultSays(result, reasonVariableMissing) {
			t.Fatalf("result %+v", result)
		}
		if _, err := os.Stat(b.path("nextcloud", "conf", agentwire.ProxySeatUnit, agentwire.FixedRouteFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("a route was written: %v", err)
		}
	})
}

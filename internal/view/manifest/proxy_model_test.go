package manifest

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// Les tests de R-D5-14 : le modèle du proxy est écrit une fois, livré avec le
// binaire, et se lit par le lecteur d'`apply` (D1), sans champ inconnu.

// exactVersion : trois nombres, pas « latest », pas « 3 » ni « v3 ».
var exactVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

var pinnedDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func parseProxyModel(t *testing.T) File {
	t.Helper()
	file, problems := Parse(readProxyModel(t))
	if len(problems) > 0 {
		t.Fatalf("the apply reader refuses the proxy model: %+v", problems)
	}
	return file
}

// theProxy rend l'unique service du modèle, où qu'il soit rangé dans le
// fichier : sous un environnement ou à plat.
func theProxy(t *testing.T, file File) Service {
	t.Helper()
	var found []Service
	found = append(found, file.Services...)
	for _, project := range file.Projects {
		for _, environment := range project.Environments {
			found = append(found, environment.Services...)
		}
	}
	if len(found) != 1 {
		t.Fatalf("the model declares %d services, want the proxy alone", len(found))
	}
	return found[0]
}

// R-D5-14 : le modèle se lit par le lecteur d'apply ; il dit ce que D5 écrit
// (`name: proxy`, `nature: infra`, `provides: [proxy, tls]`, `category: web`),
// une unité Traefik épinglée par version ET empreinte, ports 80 et 443.
func TestR_D5_14_TheProxyModelIsReadByTheApplyReader(t *testing.T) {
	proxy := theProxy(t, parseProxyModel(t))
	if proxy.Name != "proxy" || proxy.Nature != directory.NatureInfra || proxy.Origin != directory.OriginCompose {
		t.Errorf("service %q, nature %q, origin %q: want proxy, infra, compose", proxy.Name, proxy.Nature, proxy.Origin)
	}
	if len(proxy.Provides) != 2 || proxy.Provides[0] != directory.CapabilityProxy || proxy.Provides[1] != directory.CapabilityTLS {
		t.Errorf("provides %v, want [proxy tls]", proxy.Provides)
	}
	if proxy.Category != directory.CategoryWeb {
		t.Errorf("category %q, want web", proxy.Category)
	}
	if len(proxy.Units) != 1 {
		t.Fatalf("%d units, want the one of Traefik", len(proxy.Units))
	}
	unit := proxy.Units[0]
	if category, known := directory.CategoryOfImage(unit.Image); !known || category != directory.CategoryWeb || !strings.HasSuffix(unit.Image, "traefik") {
		t.Errorf("image %q: want Traefik, which the directory knows as web", unit.Image)
	}
	if !exactVersion.MatchString(unit.Version) {
		t.Errorf("version %q, want an exact one", unit.Version)
	}
	if !pinnedDigest.MatchString(unit.Digest) {
		t.Errorf("digest %q, want sha256:<64 hex>: pinned by version and digest", unit.Digest)
	}
	if strings.Join(unit.Ports, ",") != "80:80,443:443" && strings.Join(unit.Ports, ",") != "80:80/tcp,443:443/tcp" {
		t.Errorf("ports %v, want 80 and 443 published (P8 : forme exacte)", unit.Ports)
	}
}

// R-D5-14 : « sans champ inconnu ». Le lecteur refuse tout champ qu'il ne
// connaît pas : un modèle qui en porterait un ne se lit pas. Le témoin montre
// que la garde voit : le même fichier avec un champ de plus est refusé.
func TestR_D5_14_AnUnknownFieldInTheModelIsRefused(t *testing.T) {
	raw := readProxyModel(t)
	if _, problems := Parse(raw); len(problems) > 0 {
		t.Fatalf("the witness needs a model that reads: %+v", problems)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	units := findKey(document.Content[0], "units")
	if units == nil || len(units.Content) == 0 {
		t.Fatal("no unit in the model")
	}
	units.Content[0].Content = append(units.Content[0].Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "privileged"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
	var altered bytes.Buffer
	if err := yaml.NewEncoder(&altered).Encode(&document); err != nil {
		t.Fatal(err)
	}
	if _, problems := Parse(altered.Bytes()); len(problems) == 0 {
		t.Error("the reader accepted an unknown field on the proxy unit")
	}
}

// findKey cherche une clé, en profondeur, dans un arbre YAML.
func findKey(node *yaml.Node, key string) *yaml.Node {
	switch node.Kind {
	case yaml.MappingNode:
		for index := 0; index+1 < len(node.Content); index += 2 {
			if node.Content[index].Value == key {
				return node.Content[index+1]
			}
			if found := findKey(node.Content[index+1], key); found != nil {
				return found
			}
		}
	case yaml.SequenceNode, yaml.DocumentNode:
		for _, child := range node.Content {
			if found := findKey(child, key); found != nil {
				return found
			}
		}
	}
	return nil
}

// R-D5-1 (sécurité) : le proxy n'écoute la socket Docker en aucun cas ; il
// lit ses routes dans un dossier. Ni le modèle ni la configuration statique
// ne nomment la socket, ni le fournisseur `docker`, ni un montage de `/var/run`.
func TestR_D5_1_TheProxyNeverListensToTheDockerSocket(t *testing.T) {
	for name, raw := range map[string][]byte{proxyModelFile: readProxyModel(t), proxyStaticFile: readProxyStaticConfig(t)} {
		text := strings.ToLower(string(raw))
		for _, forbidden := range []string{"docker.sock", "/var/run", "/run/docker", "unix://"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s mentions %q", name, forbidden)
			}
		}
	}
	var static map[string]any
	if err := yaml.Unmarshal(readProxyStaticConfig(t), &static); err != nil {
		t.Fatal(err)
	}
	providers, _ := static["providers"].(map[string]any)
	if _, docker := providers["docker"]; docker {
		t.Error("providers.docker is configured: the proxy would read the Docker socket")
	}
	if _, swarm := providers["swarm"]; swarm {
		t.Error("providers.swarm is configured")
	}
	file, _ := providers["file"].(map[string]any)
	if file["directory"] != "/etc/traefik/routes" {
		t.Errorf("providers.file.directory = %v, want the folder /etc/traefik/routes (a file alone breaks at each rename)", file["directory"])
	}
	if file["watch"] == false {
		t.Error("providers.file.watch is off: a new route would need a reload")
	}
}

// R-D5-14 : `traefik.yml`, le fichier statique du modèle (D5 §5).
func TestR_D5_14_TheStaticConfigIsTheOneOfTheFiche(t *testing.T) {
	var static map[string]any
	if err := yaml.Unmarshal(readProxyStaticConfig(t), &static); err != nil {
		t.Fatal(err)
	}
	entryPoints, _ := static["entryPoints"].(map[string]any)
	web, _ := entryPoints["web"].(map[string]any)
	secure, _ := entryPoints["websecure"].(map[string]any)
	if web["address"] != ":80" || secure["address"] != ":443" {
		t.Errorf("entry points web %v, websecure %v: want :80 and :443", web["address"], secure["address"])
	}
	if !strings.Contains(string(readProxyStaticConfig(t)), "readTimeout: 1h") {
		t.Error("websecure has no readTimeout: 1h (the long flows of the agent)")
	}
	resolvers, _ := static["certificatesResolvers"].(map[string]any)
	letsencrypt, _ := resolvers["letsencrypt"].(map[string]any)
	acme, _ := letsencrypt["acme"].(map[string]any)
	if acme == nil || acme["httpChallenge"] == nil || acme["storage"] == nil {
		t.Errorf("certificatesResolvers.letsencrypt.acme = %v, want HTTP-01 and a storage", acme)
	}
	// Le jeton de /join/ passerait dans un journal d'accès (B1).
	if _, accessLog := static["accessLog"]; accessLog {
		t.Error("an access log is configured: the /join/ token would be written in it")
	}
	// Pas de tableau de bord ouvert, pas d'API non sécurisée.
	if api, _ := static["api"].(map[string]any); api["insecure"] == true {
		t.Error("api.insecure is on")
	}
	// R-D5-24 est de l'étape 14 : rien à poser aujourd'hui.
	if strings.Contains(string(readProxyStaticConfig(t)), "proxyProtocol") {
		t.Error("proxyProtocol before step 14 (R-D5-24)")
	}
}

// R-D5-14 (arrivée) : le modèle monte `conf/proxy/` entier en `conf_dir` et
// porte `traefik.yml` en fichier déclaré (D4). Les clés viennent de T06-31 :
// d'ici là, le test cherche leur nom dans l'arbre sans les interpréter.
func TestR_D5_14_TheModelMountsItsConfFolderWholeWithTheStaticFile(t *testing.T) {
	var document yaml.Node
	if err := yaml.Unmarshal(readProxyModel(t), &document); err != nil {
		t.Fatal(err)
	}
	root := document.Content[0]
	confDir := findKey(root, "conf_dir")
	if confDir == nil || confDir.Value != "/etc/traefik" {
		t.Errorf("conf_dir = %v, want /etc/traefik", confDir)
	}
	files := findKey(root, "files")
	if files == nil || files.Kind != yaml.SequenceNode || len(files.Content) != 1 {
		t.Fatalf("files = %v, want the single declared file traefik.yml", files)
	}
	if name := findKey(files.Content[0], "name"); name == nil || name.Value != "traefik.yml" {
		t.Errorf("declared file %v, want traefik.yml", name)
	}
	if content := findKey(files.Content[0], "content"); content == nil || strings.TrimSpace(content.Value) != strings.TrimSpace(string(readProxyStaticConfig(t))) {
		t.Error("the declared content is not the static file shipped beside the model: one definition, two copies drift")
	}
}

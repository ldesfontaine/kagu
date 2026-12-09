package proxyroute

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// T07-10, R-ADR-6 : un proxy déjà en place reçoit la route dans sa langue.
// Un doré par forme (fichier, labels, nginx, Caddy), écrit à la main d'après le
// gabarit vérifié sur Traefik v3.5.3 (docs/installation/traefik-kagu.yml) et la
// fiche D5 §11 (P32). Aucune ligne de prose dans le texte : les phrases vont
// au catalogue, le texte se colle tel quel.

func golden(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

var wiki = Route{Name: "wiki", Host: "wiki.example.org", Path: "/", Container: "wiki-app", Port: 8080}

var goldens = map[Form]string{
	TraefikFile:   "traefik_file.golden.yml",
	TraefikLabels: "traefik_labels.golden.yml",
	Nginx:         "nginx.golden.conf",
	Caddy:         "caddy.golden.caddyfile",
}

func TestR_ADR_6_EachFormIsRenderedAsItsGolden(t *testing.T) {
	for as, file := range goldens {
		t.Run(string(as), func(t *testing.T) {
			got, err := Render(wiki, as)
			if err != nil {
				t.Fatal(err)
			}
			if want := golden(t, file); got != want {
				t.Errorf("la forme %s :\n%s\nattendu :\n%s", as, got, want)
			}
		})
	}
}

// Un chemin ne se perd dans aucune forme, et la route d'un service ne porte
// jamais `priority` : seule la route fixe de l'interface en a une (D5 §5).
func TestR_ADR_6_APathIsCarriedByEveryFormAndNoRouteCarriesAPriority(t *testing.T) {
	blog := wiki
	blog.Path = "/blog"
	wants := map[Form]string{
		TraefikFile:   "Host(`wiki.example.org`) && PathPrefix(`/blog`)",
		TraefikLabels: "Host(`wiki.example.org`) && PathPrefix(`/blog`)",
		Nginx:         "location /blog {",
		Caddy:         "reverse_proxy /blog* 127.0.0.1:8080",
	}
	for as, want := range wants {
		got, err := Render(blog, as)
		if err != nil {
			t.Fatalf("%s : %v", as, err)
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s ne porte pas %q :\n%s", as, want, got)
		}
		if strings.Contains(strings.ToLower(got), "priority") {
			t.Errorf("%s porte une priorité : %s", as, got)
		}
	}
}

// Les deux formes de Traefik disent la même route : même hôte, même cible, même
// entrée, même résolveur (une logique, une définition).
func TestR_ADR_6_TheTwoTraefikFormsSayTheSameRoute(t *testing.T) {
	file, err := Render(wiki, TraefikFile)
	if err != nil {
		t.Fatal(err)
	}
	labels, err := Render(wiki, TraefikLabels)
	if err != nil {
		t.Fatal(err)
	}
	for _, shared := range []string{"Host(`wiki.example.org`)", "websecure", "letsencrypt", "8080"} {
		if !strings.Contains(file, shared) || !strings.Contains(labels, shared) {
			t.Errorf("%q manque à une des deux formes :\n%s\n%s", shared, file, labels)
		}
	}
}

// Une adresse que le texte ne pourrait pas porter sans sortir de sa ligne, de
// son bloc ou de son gabarit n'est jamais rendue : ni refus silencieux, ni
// texte partiel. Négatif de sécurité : l'hôte, le chemin, le nom et la cible
// viennent d'une personne ou d'une demande de jeton.
func TestR_ADR_6_AnInputThatEscapesItsTextIsRefusedInEveryForm(t *testing.T) {
	hostile := map[string]func(*Route){
		"un retour à la ligne dans l'hôte": func(c *Route) { c.Host = "wiki.example.org\nlabels:" },
		"un accent grave dans l'hôte":      func(c *Route) { c.Host = "a`) || Host(`b" },
		"un gabarit Go dans l'hôte":        func(c *Route) { c.Host = "{{.Env}}.example.org" },
		"un point-virgule dans l'hôte":     func(c *Route) { c.Host = "a.example.org;" },
		"une accolade dans l'hôte":         func(c *Route) { c.Host = "a.example.org}" },
		"un guillemet dans l'hôte":         func(c *Route) { c.Host = `a".example.org` },
		"un espace dans l'hôte":            func(c *Route) { c.Host = "a b.example.org" },
		"un dollar dans l'hôte":            func(c *Route) { c.Host = "$host.example.org" },
		"un hôte vide":                     func(c *Route) { c.Host = "" },
		"un chemin avec un espace":         func(c *Route) { c.Path = "/a b" },
		"un chemin avec un guillemet":      func(c *Route) { c.Path = `/a"b` },
		"un chemin avec un accent grave":   func(c *Route) { c.Path = "/a`b" },
		"un chemin avec un retour":         func(c *Route) { c.Path = "/a\n/b" },
		"un chemin sans barre":             func(c *Route) { c.Path = "blog" },
		"un nom en majuscules":             func(c *Route) { c.Name = "Wiki" },
		"un nom avec un point":             func(c *Route) { c.Name = "a.b" },
		"un nom avec un @ (fournisseur)":   func(c *Route) { c.Name = "wiki@docker" },
		"un conteneur avec une barre":      func(c *Route) { c.Container = "wiki/app" },
		"un conteneur avec un deux-points": func(c *Route) { c.Container = "wiki:80" },
		"un port nul":                      func(c *Route) { c.Port = 0 },
		"un port trop grand":               func(c *Route) { c.Port = 65536 },
		"un port négatif":                  func(c *Route) { c.Port = -1 },
	}
	for label, mutate := range hostile {
		for as := range goldens {
			input := wiki
			mutate(&input)
			got, err := Render(input, as)
			if err == nil || got != "" {
				t.Errorf("%s, forme %s : rendu %q (erreur %v), un refus sans texte attendu", label, as, got, err)
			}
		}
	}
}

// Traefik lit ses fichiers dynamiques comme des gabarits Go : aucun `{{` ne
// reste dans une forme rendue, même d'une entrée valide (D5 §5).
func TestR_ADR_6_NoRenderedFormHoldsATemplateOpening(t *testing.T) {
	for as := range goldens {
		got, err := Render(wiki, as)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, "{{") {
			t.Errorf("%s : %s", as, got)
		}
	}
}

// Garde (verte dès aujourd'hui) : le doré « fichier » a la forme du gabarit
// que le dépôt a vérifié sur Traefik v3.5.3 : les mêmes clés, au même niveau.
// Les clés que le gabarit ne porte pas (middlewares, priority) n'y sont pas.
func TestR_ADR_6_TheFileGoldenHasTheShapeOfTheVerifiedTemplate(t *testing.T) {
	template, err := os.ReadFile("../../../docs/installation/traefik-kagu.yml")
	if err != nil {
		t.Fatal(err)
	}
	have := keyPaths(t, golden(t, "traefik_file.golden.yml"))
	want := keyPaths(t, string(template))
	for path := range have {
		if !want[path] {
			t.Errorf("le doré porte %s, que le gabarit vérifié ne porte pas", path)
		}
	}
	for _, required := range []string{
		"http.routers.*.rule", "http.routers.*.entryPoints", "http.routers.*.service", "http.routers.*.tls.certResolver",
		"http.services.*.loadBalancer.servers", "http.services.*.loadBalancer.passHostHeader",
	} {
		if !have[required] {
			t.Errorf("le doré n'a pas %s", required)
		}
	}
}

// keyPaths aplatit un document YAML en chemins de clés ; le nom d'un routeur ou
// d'un service devient « * ».
func keyPaths(t *testing.T, text string) map[string]bool {
	t.Helper()
	var document map[string]any
	if err := yaml.Unmarshal([]byte(text), &document); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	var walk func(prefix string, node any, depth int)
	walk = func(prefix string, node any, depth int) {
		mapping, isMapping := node.(map[string]any)
		if !isMapping {
			paths[prefix] = true
			return
		}
		for key, child := range mapping {
			if depth == 2 && (strings.HasPrefix(prefix, "http.routers") || strings.HasPrefix(prefix, "http.services")) {
				key = "*"
			}
			next := key
			if prefix != "" {
				next = prefix + "." + key
			}
			paths[next] = true
			walk(next, child, depth+1)
		}
	}
	walk("", document, 0)
	return paths
}

// Garde : le doré « labels » est un fragment compose qui se colle sous un
// service, une étiquette par ligne, chacune sous traefik.http.routers.<nom> ou
// traefik.http.services.<nom> (ou traefik.enable) ; le nom est celui du fichier.
func TestR_ADR_6_TheLabelsGoldenIsAComposeFragmentOfOneRouter(t *testing.T) {
	var document struct {
		Labels []string `yaml:"labels"`
	}
	if err := yaml.Unmarshal([]byte(golden(t, "traefik_labels.golden.yml")), &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Labels) == 0 {
		t.Fatal("aucune étiquette")
	}
	for _, label := range document.Labels {
		key, _, found := strings.Cut(label, "=")
		if !found {
			t.Errorf("%q n'est pas clé=valeur", label)
		}
		if key != "traefik.enable" && !strings.HasPrefix(key, "traefik.http.routers.wiki.") && !strings.HasPrefix(key, "traefik.http.services.wiki.") {
			t.Errorf("%q sort du routeur wiki", label)
		}
	}
}

// Garde (une logique, une définition) : le texte d'une route de proxy ne
// s'écrit qu'ici. Un second rendu (T07-07, l'agent, l'écran) reprend ce paquet.
func TestOneDefinition_ARouteTextIsWrittenInTheRouteFamilyOnly(t *testing.T) {
	markers := []string{"traefik.http.routers", "traefik.http.services", "reverse_proxy ", "proxy_pass ", "loadBalancer:"}
	root := "../../.."
	for _, scanned := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, scanned), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if strings.Contains(filepath.ToSlash(path), "internal/fact/proxyroute/") {
				return nil
			}
			text, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for _, marker := range markers {
				if strings.Contains(string(text), marker) {
					t.Errorf("%s écrit « %s » : la forme d'une route se rend dans internal/fact/proxyroute", path, marker)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Le fichier d'un service routé par Kagu (T07-07) porte plusieurs routeurs :
// le fichier d'une route seule est le doré, deux routes du même nom
// s'écraseraient et sont refusées, comme un fichier sans route.
func TestR_D5_5_TheRoutesFileOfSeveralRoutesKeepsEachRouterApart(t *testing.T) {
	one, err := RoutesFileOf([]Route{wiki})
	if err != nil || one != golden(t, goldens[TraefikFile]) {
		t.Fatalf("one route: %v\n%s", err, one)
	}
	docs := wiki
	docs.Name, docs.Host, docs.Path = "docs", "docs.example.org", "/guide"
	two, err := RoutesFileOf([]Route{wiki, docs})
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		HTTP struct {
			Routers  map[string]any `yaml:"routers"`
			Services map[string]any `yaml:"services"`
		} `yaml:"http"`
	}
	if err := yaml.Unmarshal([]byte(two), &file); err != nil || len(file.HTTP.Routers) != 2 || len(file.HTTP.Services) != 2 {
		t.Fatalf("two routes: %v\n%s", err, two)
	}
	for name, routes := range map[string][]Route{"aucune": nil, "même nom": {wiki, wiki}} {
		if text, err := RoutesFileOf(routes); err == nil {
			t.Errorf("%s: rendered\n%s", name, text)
		}
	}
}

// Un chemin que le proxy et le service liraient autrement n'est jamais écrit :
// segment vide, « . », « .. ».
func TestR_D5_5_APathWithAnEmptyOrDotSegmentIsUnsafe(t *testing.T) {
	for _, path := range []string{"//a", "/a//b", "/./a", "/a/..", "/a/../b", "/" + strings.Repeat("a", 200)} {
		route := wiki
		route.Path = path
		if text, err := Render(route, TraefikFile); err == nil {
			t.Errorf("path %q rendered\n%s", path, text)
		}
	}
	for _, path := range []string{"/", "/a", "/a/", "/a/b.c", "/a-b/_c~"} {
		route := wiki
		route.Path = path
		if _, err := Render(route, TraefikFile); err != nil {
			t.Errorf("path %q refused: %v", path, err)
		}
	}
}

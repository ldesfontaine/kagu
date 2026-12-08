package proxyroute

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Form est la langue d'une route : celle d'un proxy, ou une des deux de Traefik.
type Form string

const (
	TraefikFile   Form = "traefik_file"
	TraefikLabels Form = "traefik_labels"
	Nginx         Form = "nginx"
	Caddy         Form = "caddy"
)

// Route est l'adresse typée d'où toutes les formes se rendent. Container et Port
// visent le service par son réseau (Traefik) ; nginx et Caddy visent le port
// que le service publie sur 127.0.0.1 (LoopbackTarget).
type Route struct {
	// Name nomme le routeur et le service Traefik.
	Name string
	Host string
	// Path vaut « / » pour tout l'hôte.
	Path      string
	Container string
	Port      int
}

// ErrUnsafe : l'entrée ne s'écrirait pas sans sortir de sa ligne, de son bloc
// ou de son gabarit ; rien n'est rendu.
var ErrUnsafe = errors.New("route input cannot be written safely")

// Valeurs du gabarit vérifié sur Traefik v3.5.3 (docs/installation/traefik-kagu.yml) ;
// une installation qui nomme son entrée ou son résolveur autrement les change.
const (
	entryPoint   = "websecure"
	certResolver = "letsencrypt"
)

const rootPath = "/"

const (
	maxHostLength = 253
	maxNameLength = 63
	maxPathLength = 200
)

// LoopbackTarget est la cible de nginx et de Caddy : le port que le service
// publie sur la boucle locale de la machine du proxy.
func LoopbackTarget(port int) string {
	return fmt.Sprintf("127.0.0.1:%d", port)
}

// NetworkTarget est la cible de Traefik : le conteneur sur un réseau qu'il
// partage avec le service.
func NetworkTarget(container string, port int) string {
	return fmt.Sprintf("%s:%d", container, port)
}

// Render rend la route dans la langue demandée. Une entrée refusée rend une
// erreur et aucun texte : rien n'est échappé, rien n'est rendu à moitié.
func Render(route Route, form Form) (string, error) {
	if err := route.validate(); err != nil {
		return "", err
	}
	switch form {
	case TraefikFile:
		return RoutesFileOf([]Route{route})
	case TraefikLabels:
		return route.traefikLabels(), nil
	case Nginx:
		return route.nginx(), nil
	case Caddy:
		return route.caddy(), nil
	}
	return "", fmt.Errorf("proxyroute: unknown form %q", form)
}

func (r Route) validate() error {
	switch {
	case r.Host == "" || len(r.Host) > maxHostLength || !onlyOf(r.Host, isHostByte) || shape.CanonicalHost(r.Host) != r.Host:
	case !isCleanPath(r.Path):
	case r.Name == "" || len(r.Name) > maxNameLength || !onlyOf(r.Name, isNameByte):
	case r.Container == "" || !onlyOf(r.Container, isContainerByte):
	case r.Port < 1 || r.Port > 65535:
	default:
		return nil
	}
	return ErrUnsafe
}

// isCleanPath : « / », ou des segments non vides séparés par une barre, une
// barre finale admise ; ni « . » ni « .. », que le proxy et le service ne
// liraient pas pareil.
func isCleanPath(text string) bool {
	if len(text) > maxPathLength || !strings.HasPrefix(text, rootPath) || !onlyOf(text, isPathByte) {
		return false
	}
	if text == rootPath {
		return true
	}
	for _, segment := range strings.Split(strings.TrimSuffix(text[1:], rootPath), rootPath) {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func onlyOf(text string, allowed func(byte) bool) bool {
	for index := 0; index < len(text); index++ {
		if !allowed(text[index]) {
			return false
		}
	}
	return true
}

func isLowerOrDigit(b byte) bool { return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' }

func isHostByte(b byte) bool      { return isLowerOrDigit(b) || b == '.' || b == '-' }
func isNameByte(b byte) bool      { return isLowerOrDigit(b) || b == '-' || b == '_' }
func isContainerByte(b byte) bool { return isLowerOrDigit(b) || b == '.' || b == '_' || b == '-' }
func isPathByte(b byte) bool {
	return isLowerOrDigit(b) || b >= 'A' && b <= 'Z' || strings.IndexByte("/._~-", b) >= 0
}

// traefikRule : l'hôte, et le préfixe du chemin quand il y en a un. Aucune
// priorité : Traefik la tire de la longueur de la règle (D5 §5).
func (r Route) traefikRule() string {
	rule := fmt.Sprintf("Host(`%s`)", r.Host)
	if r.Path != rootPath {
		rule += fmt.Sprintf(" && PathPrefix(`%s`)", r.Path)
	}
	return rule
}

// RoutesFileOf rend un fichier du fournisseur file de Traefik : un routeur
// et un service par route, dans l'ordre reçu. Deux routes du même nom
// s'écraseraient : refusé, comme une entrée refusée par Render.
func RoutesFileOf(routes []Route) (string, error) {
	var routers, services strings.Builder
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		if err := route.validate(); err != nil || seen[route.Name] {
			return "", ErrUnsafe
		}
		seen[route.Name] = true
		routers.WriteString(route.traefikRouter())
		services.WriteString(route.traefikService())
	}
	if len(routes) == 0 {
		return "", ErrUnsafe
	}
	return "http:\n  routers:\n" + routers.String() + "  services:\n" + services.String(), nil
}

func (r Route) traefikRouter() string {
	return fmt.Sprintf(`    %[1]s:
      rule: "%[2]s"
      entryPoints: ["%[3]s"]
      service: %[1]s
      tls:
        certResolver: %[4]s
`, r.Name, r.traefikRule(), entryPoint, certResolver)
}

func (r Route) traefikService() string {
	return fmt.Sprintf(`    %[1]s:
      loadBalancer:
        servers:
          - url: "http://%[2]s"
        passHostHeader: true
`, r.Name, NetworkTarget(r.Container, r.Port))
}

func (r Route) traefikLabels() string {
	return fmt.Sprintf(`labels:
  - "traefik.enable=true"
  - "traefik.http.routers.%[1]s.rule=%[2]s"
  - "traefik.http.routers.%[1]s.entrypoints=%[3]s"
  - "traefik.http.routers.%[1]s.tls.certresolver=%[4]s"
  - "traefik.http.services.%[1]s.loadbalancer.server.port=%[5]d"
`, r.Name, r.traefikRule(), entryPoint, certResolver, r.Port)
}

// nginx : « listen 80 » seul ; le certificat reste l'affaire de nginx (certbot
// --nginx ajoute le TLS). « Connection upgrade » est fixe : $connection_upgrade
// demande un bloc map hors de celui-ci.
func (r Route) nginx() string {
	return fmt.Sprintf(`server {
    listen 80;
    server_name %[1]s;

    location %[2]s {
        proxy_pass http://%[3]s;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
`, r.Host, r.Path, LoopbackTarget(r.Port))
}

func (r Route) caddy() string {
	matcher := ""
	if r.Path != rootPath {
		matcher = r.Path + "* "
	}
	return fmt.Sprintf("%s {\n\treverse_proxy %s%s\n}\n", r.Host, matcher, LoopbackTarget(r.Port))
}

// Les formes d'une route à coller, telles que la fiche les nomme.
const (
	FormNameFile   = "file"
	FormNameLabels = "labels"
	FormNameServer = "server"
	FormNameSite   = "site"
)

// Les clés de phrase d'une note de route ; l'écran les traduit.
const (
	NoteLoopback         = "address.route_note_loopback"
	NoteNetwork          = "address.route_note_network"
	NoteNamesTraefik     = "address.route_note_names_traefik"
	NoteCertificateNginx = "address.route_note_certificate_nginx"
	NoteCertificateCaddy = "address.route_note_certificate_caddy"
)

// ShownForm est une forme d'un produit : son nom montré à l'API et sa langue.
type ShownForm struct {
	Name string
	Form Form
}

// Product est la langue d'un proxy : ses formes dans l'ordre d'affichage, ce
// qu'il vise, et ses notes. TargetNote porte la cible en argument ; Notes
// suivent, sans argument.
type Product struct {
	Forms      []ShownForm
	Target     func(container string, port int) string
	TargetNote string
	Notes      []string
}

// ProductOf décrit un proxy reconnu (shape.Proxy*). Un produit inconnu n'a
// aucune forme : la cible de la boucle locale et son nom seuls.
func ProductOf(product string) Product {
	switch product {
	case shape.ProxyTraefik:
		return Product{
			Forms:      []ShownForm{{FormNameFile, TraefikFile}, {FormNameLabels, TraefikLabels}},
			Target:     NetworkTarget,
			TargetNote: NoteNetwork,
			Notes:      []string{NoteNamesTraefik},
		}
	case shape.ProxyNginx:
		return Product{
			Forms:      []ShownForm{{FormNameServer, Nginx}},
			Target:     loopbackOf,
			TargetNote: NoteLoopback,
			Notes:      []string{NoteCertificateNginx},
		}
	case shape.ProxyCaddy:
		return Product{
			Forms:      []ShownForm{{FormNameSite, Caddy}},
			Target:     loopbackOf,
			TargetNote: NoteLoopback,
			Notes:      []string{NoteCertificateCaddy},
		}
	}
	return Product{Target: loopbackOf, TargetNote: NoteLoopback}
}

// loopbackOf donne à LoopbackTarget la signature de Product.Target : la
// boucle locale ne dépend pas du conteneur.
func loopbackOf(_ string, port int) string {
	return LoopbackTarget(port)
}

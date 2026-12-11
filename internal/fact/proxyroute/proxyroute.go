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
	// Ce que l'adresse demande devant le service (D5 R-D5-20, R-D5-21) :
	// NoIndex pose X-Robots-Tag ; ForwardAuth, non nul, fait passer chaque
	// requête par le SSO ; BasicUser, non vide, demande un mot de passe
	// dont le proxy lit l'empreinte dans UsersFile. Aucun secret n'y entre
	// (R-D5-9) : le fichier d'utilisateurs est à part.
	NoIndex     bool
	ForwardAuth *ForwardAuth
	BasicUser   string
	UsersFile   string
}

// ForwardAuth est le point de vérification du SSO que le proxy appelle avant
// le service : un conteneur, son port, et le chemin du produit
// (ForwardAuthOf).
type ForwardAuth struct {
	Container string
	Port      int
	Path      string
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

// RobotsHeader et RobotsValue : l'en-tête qui demande aux moteurs de
// recherche de ne pas indexer une adresse (R-D5-20) ; le verdict le relit.
const (
	RobotsHeader = "X-Robots-Tag"
	RobotsValue  = "noindex, nofollow"
)

// Les suffixes des middlewares d'un routeur, dans l'ordre où ils
// s'appliquent : l'en-tête d'abord, pour qu'un 401 ou un renvoi vers le SSO
// le porte aussi.
const (
	noIndexSuffix     = "-noindex"
	forwardAuthSuffix = "-sso"
	basicAuthSuffix   = "-auth"
)

// authResponseHeaders : ce que le SSO rend au service ; forwardAuth remplace
// la valeur qu'enverrait le client (docs/installation.md, Authelia).
var authResponseHeaders = []string{"Remote-User", "Remote-Groups", "Remote-Email", "Remote-Name"}

// Les SSO dont Kagu sait écrire le forwardAuth (shape.SSO*) : le port et le
// chemin de vérification du produit, vérifiés à la main sur Authelia 4.38
// (docs/installation.md).
var forwardAuths = map[string]ForwardAuth{
	shape.SSOAuthelia: {Port: 9091, Path: "/api/authz/forward-auth"},
}

// ForwardAuthOf rend le point de vérification d'un SSO reconnu, joint par
// son conteneur ; faux pour un produit dont Kagu ne sait pas l'écrire.
func ForwardAuthOf(product, container string) (ForwardAuth, bool) {
	known, found := forwardAuths[product]
	if !found {
		return ForwardAuth{}, false
	}
	known.Container = container
	return known, true
}

// URL rend l'adresse que le proxy appelle.
func (f ForwardAuth) URL() string {
	return "http://" + NetworkTarget(f.Container, f.Port) + f.Path
}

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
	if form != Caddy && !route.readsUsersFile() {
		return "", ErrUnsafe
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
	case r.ForwardAuth != nil && !r.ForwardAuth.isSafe():
	case r.BasicUser != "" && !shape.Slug(r.BasicUser):
	case r.UsersFile != "" && (r.BasicUser == "" || !cleanPathOf(r.UsersFile, isUsersFileByte)):
	default:
		return nil
	}
	return ErrUnsafe
}

func (f ForwardAuth) isSafe() bool {
	return f.Container != "" && onlyOf(f.Container, isContainerByte) && f.Port >= 1 && f.Port <= 65535 && isCleanPath(f.Path)
}

// middlewares nomme les middlewares d'un routeur, dans leur ordre ; nil
// quand l'adresse ne demande rien.
func (r Route) middlewares() []string {
	var names []string
	if r.NoIndex {
		names = append(names, r.Name+noIndexSuffix)
	}
	if r.ForwardAuth != nil {
		names = append(names, r.Name+forwardAuthSuffix)
	}
	if r.BasicUser != "" {
		names = append(names, r.Name+basicAuthSuffix)
	}
	return names
}

// readsUsersFile : une forme qui lit l'empreinte dans un fichier (Traefik,
// nginx) n'a pas de mot de passe sans lui.
func (r Route) readsUsersFile() bool {
	return r.BasicUser == "" || r.UsersFile != ""
}

// isCleanPath : « / », ou des segments non vides séparés par une barre, une
// barre finale admise ; ni « . » ni « .. », que le proxy et le service ne
// liraient pas pareil.
func isCleanPath(text string) bool {
	return cleanPathOf(text, isPathByte)
}

// cleanPathOf est isCleanPath sur l'alphabet donné.
func cleanPathOf(text string, allowed func(byte) bool) bool {
	if len(text) > maxPathLength || !strings.HasPrefix(text, rootPath) || !onlyOf(text, allowed) {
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
func isUsersFileByte(b byte) bool { return isContainerByte(b) || b == '/' }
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
	var routers, middlewares, services strings.Builder
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		if err := route.validate(); err != nil || !route.readsUsersFile() || seen[route.Name] {
			return "", ErrUnsafe
		}
		seen[route.Name] = true
		routers.WriteString(route.traefikRouter())
		middlewares.WriteString(route.traefikMiddlewares())
		services.WriteString(route.traefikService())
	}
	if len(routes) == 0 {
		return "", ErrUnsafe
	}
	file := "http:\n  routers:\n" + routers.String()
	if middlewares.Len() > 0 {
		file += "  middlewares:\n" + middlewares.String()
	}
	return file + "  services:\n" + services.String(), nil
}

func (r Route) traefikRouter() string {
	used := ""
	if names := r.middlewares(); len(names) > 0 {
		used = fmt.Sprintf("      middlewares: [%s]\n", quotedList(names))
	}
	return fmt.Sprintf(`    %[1]s:
      rule: "%[2]s"
      entryPoints: ["%[3]s"]
      service: %[1]s
%[5]s      tls:
        certResolver: %[4]s
`, r.Name, r.traefikRule(), entryPoint, certResolver, used)
}

// traefikMiddlewares déclare les middlewares du routeur ; vide s'il n'en a
// pas. basicAuth retire l'en-tête des identifiants : le service ne reçoit
// jamais le mot de passe.
func (r Route) traefikMiddlewares() string {
	var declared strings.Builder
	if r.NoIndex {
		fmt.Fprintf(&declared, `    %s:
      headers:
        customResponseHeaders:
          %s: "%s"
`, r.Name+noIndexSuffix, RobotsHeader, RobotsValue)
	}
	if r.ForwardAuth != nil {
		fmt.Fprintf(&declared, `    %s:
      forwardAuth:
        address: "%s"
        authResponseHeaders: [%s]
`, r.Name+forwardAuthSuffix, r.ForwardAuth.URL(), quotedList(authResponseHeaders))
	}
	if r.BasicUser != "" {
		fmt.Fprintf(&declared, `    %s:
      basicAuth:
        usersFile: "%s"
        removeHeader: true
`, r.Name+basicAuthSuffix, r.UsersFile)
	}
	return declared.String()
}

// quotedList écrit une liste YAML sur une ligne : "a", "b".
func quotedList(items []string) string {
	quoted := make([]string, len(items))
	for index, item := range items {
		quoted[index] = `"` + item + `"`
	}
	return strings.Join(quoted, ", ")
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
	labels := fmt.Sprintf(`labels:
  - "traefik.enable=true"
  - "traefik.http.routers.%[1]s.rule=%[2]s"
  - "traefik.http.routers.%[1]s.entrypoints=%[3]s"
  - "traefik.http.routers.%[1]s.tls.certresolver=%[4]s"
  - "traefik.http.services.%[1]s.loadbalancer.server.port=%[5]d"
`, r.Name, r.traefikRule(), entryPoint, certResolver, r.Port)
	names := r.middlewares()
	if len(names) == 0 {
		return labels
	}
	labels += fmt.Sprintf("  - \"traefik.http.routers.%s.middlewares=%s\"\n", r.Name, strings.Join(names, ","))
	if r.NoIndex {
		labels += fmt.Sprintf("  - \"traefik.http.middlewares.%s.headers.customresponseheaders.%s=%s\"\n", r.Name+noIndexSuffix, RobotsHeader, RobotsValue)
	}
	if r.ForwardAuth != nil {
		labels += fmt.Sprintf("  - \"traefik.http.middlewares.%[1]s.forwardauth.address=%[2]s\"\n  - \"traefik.http.middlewares.%[1]s.forwardauth.authresponseheaders=%[3]s\"\n",
			r.Name+forwardAuthSuffix, r.ForwardAuth.URL(), strings.Join(authResponseHeaders, ","))
	}
	if r.BasicUser != "" {
		labels += fmt.Sprintf("  - \"traefik.http.middlewares.%[1]s.basicauth.usersfile=%[2]s\"\n  - \"traefik.http.middlewares.%[1]s.basicauth.removeheader=true\"\n",
			r.Name+basicAuthSuffix, r.UsersFile)
	}
	return labels
}

// nginx : « listen 80 » seul ; le certificat reste l'affaire de nginx (certbot
// --nginx ajoute le TLS). « Connection upgrade » est fixe : $connection_upgrade
// demande un bloc map hors de celui-ci. Le SSO ne s'y écrit pas : la fiche le
// dit par une note.
func (r Route) nginx() string {
	var guards strings.Builder
	if r.NoIndex {
		fmt.Fprintf(&guards, "        add_header %s \"%s\" always;\n", RobotsHeader, RobotsValue)
	}
	if r.BasicUser != "" {
		fmt.Fprintf(&guards, "        auth_basic \"%s\";\n        auth_basic_user_file %s;\n", r.Host, r.UsersFile)
	}
	return fmt.Sprintf(`server {
    listen 80;
    server_name %[1]s;

    location %[2]s {
%[4]s        proxy_pass http://%[3]s;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
`, r.Host, r.Path, LoopbackTarget(r.Port), guards.String())
}

// caddy : basic_auth porte l'empreinte elle-même, que Kagu ne connaît pas ;
// elle vient d'une variable d'environnement de Caddy (CaddyHashVariable).
func (r Route) caddy() string {
	matcher := ""
	if r.Path != rootPath {
		matcher = r.Path + "* "
	}
	var guards strings.Builder
	if r.NoIndex {
		fmt.Fprintf(&guards, "\theader %s \"%s\"\n", RobotsHeader, RobotsValue)
	}
	if r.BasicUser != "" {
		fmt.Fprintf(&guards, "\tbasic_auth %s{\n\t\t%s {$%s}\n\t}\n", matcher, r.BasicUser, CaddyHashVariable(r.Name))
	}
	return fmt.Sprintf("%s {\n%s\treverse_proxy %s%s\n}\n", r.Host, guards.String(), matcher, LoopbackTarget(r.Port))
}

// CaddyHashVariable nomme la variable d'environnement qui porte l'empreinte
// du mot de passe d'un routeur, pour Caddy : son nom en capitales.
func CaddyHashVariable(name string) string {
	return strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(name)) + "_PASSWORD_HASH"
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
	// NotePasswordFile porte l'utilisateur et le fichier à créer avec
	// htpasswd -B ; NotePasswordCaddy, l'utilisateur et la variable de
	// l'empreinte ; NoteSSOByHand dit que le SSO se règle à la main.
	NotePasswordFile  = "address.route_note_password_file"
	NotePasswordCaddy = "address.route_note_password_caddy"
	NoteSSOByHand     = "address.route_note_sso_by_hand"
)

// ShownForm est une forme d'un produit : son nom montré à l'API et sa langue.
type ShownForm struct {
	Name string
	Form Form
}

// Product est la langue d'un proxy : ses formes dans l'ordre d'affichage, ce
// qu'il vise, et ses notes. TargetNote porte la cible en argument ; Notes
// suivent, sans argument. UsersDir est le dossier où la personne crée le
// fichier d'utilisateurs (vide : le produit n'en lit pas, PasswordNote le
// dit) ; WritesSSO, que ses formes portent le forwardAuth.
type Product struct {
	Forms        []ShownForm
	Target       func(container string, port int) string
	TargetNote   string
	Notes        []string
	UsersDir     string
	PasswordNote string
	WritesSSO    bool
}

// UsersFileOf nomme le fichier d'utilisateurs d'un routeur dans le proxy en
// place ; vide pour un produit qui n'en lit pas.
func (p Product) UsersFileOf(name string) string {
	if p.UsersDir == "" {
		return ""
	}
	return p.UsersDir + rootPath + name + UsersFileSuffix
}

// RoutesDirInProxy : le dossier des routes vu du proxy (providers.file.directory
// du modèle du proxy), où il lit aussi le fichier d'utilisateurs d'un service.
const RoutesDirInProxy = "/etc/traefik/routes"

// UsersFileSuffix termine le nom d'un fichier d'utilisateurs. Le
// fournisseur file de Traefik ne lit que ses .yml et .toml : un tel fichier
// posé dans le dossier des routes n'est jamais pris pour une route.
const UsersFileSuffix = ".htpasswd"

// ProductOf décrit un proxy reconnu (shape.Proxy*). Un produit inconnu n'a
// aucune forme : la cible de la boucle locale et son nom seuls.
func ProductOf(product string) Product {
	switch product {
	case shape.ProxyTraefik:
		return Product{
			Forms:        []ShownForm{{FormNameFile, TraefikFile}, {FormNameLabels, TraefikLabels}},
			Target:       NetworkTarget,
			TargetNote:   NoteNetwork,
			Notes:        []string{NoteNamesTraefik},
			UsersDir:     "/etc/traefik",
			PasswordNote: NotePasswordFile,
			WritesSSO:    true,
		}
	case shape.ProxyNginx:
		return Product{
			Forms:        []ShownForm{{FormNameServer, Nginx}},
			Target:       loopbackOf,
			TargetNote:   NoteLoopback,
			Notes:        []string{NoteCertificateNginx},
			UsersDir:     "/etc/nginx",
			PasswordNote: NotePasswordFile,
		}
	case shape.ProxyCaddy:
		return Product{
			Forms:        []ShownForm{{FormNameSite, Caddy}},
			Target:       loopbackOf,
			TargetNote:   NoteLoopback,
			Notes:        []string{NoteCertificateCaddy},
			PasswordNote: NotePasswordCaddy,
		}
	}
	return Product{Target: loopbackOf, TargetNote: NoteLoopback}
}

// loopbackOf donne à LoopbackTarget la signature de Product.Target : la
// boucle locale ne dépend pas du conteneur.
func loopbackOf(_ string, port int) string {
	return LoopbackTarget(port)
}

package proxyroute

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// FixedRoute est la route fixe vers l'interface (R-ADR-5, R-D5-9) : un
// routeur par hôte, à la priorité maximale (R-D5-16), qui pose HSTS et COOP
// (R-D5-17). Avec un SSO, le routeur passe par son forwardAuth puis pose
// l'en-tête du secret ; les chemins ouverts ont leur propre routeur, sans
// l'un ni l'autre. Les deux règles sont complémentaires : aucune requête
// n'en satisfait deux, chaque routeur garde la priorité maximale.
type FixedRoute struct {
	// Name nomme les routeurs, les intergiciels et le service.
	Name  string
	Hosts []string
	// Target est serve vu du proxy : http://hôte:port.
	Target string
	SSO    *FixedSSO
}

// FixedSSO : ce que la route fixe pose en mode SSO. SecretValue est la
// référence que l'agent remplit depuis l'.env du proxy, jamais le secret
// (R-D5-9).
type FixedSSO struct {
	ForwardAuth  string
	SecretHeader string
	SecretValue  string
	OpenPaths    []string
}

// FixedPriority : la priorité de la route fixe, la plus haute d'un entier de
// 32 bits ; aucune route de service n'en porte (R-D5-16). Tout routeur de
// la route fixe la porte : en SSO, leurs règles ne se recouvrent pas, et
// Traefik n'a jamais à choisir entre deux priorités égales.
const FixedPriority = math.MaxInt32

// Ce que la route fixe pose sur chaque réponse (R-D5-17) : HSTS un an.
const hstsSeconds = 31536000

// Les en-têtes que le SSO écrit et que serve lit : forwardAuth remplace ceux
// que le client enverrait.
var ssoResponseHeaders = []string{"Remote-User", "Remote-Groups", "Remote-Email", "Remote-Name"}

// Les suffixes des noms que la route fixe tire de Name.
const (
	headersSuffix = "-headers"
	ssoSuffix     = "-sso"
	secretSuffix  = "-secret"
	openSuffix    = "-open"
)

// FixedRoutesFileOf rend la route fixe en fichier du fournisseur file de
// Traefik. Une entrée refusée ne rend rien.
func FixedRoutesFileOf(route FixedRoute) (string, error) {
	if err := route.validate(); err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("http:\n  routers:\n")
	for _, host := range route.Hosts {
		if route.SSO == nil {
			text.WriteString(route.router(route.routerName(host), hostRule(host), route.middlewares()))
			continue
		}
		text.WriteString(route.router(route.routerName(host), route.interfaceRule(host), route.middlewares()))
		text.WriteString(route.router(route.routerName(host)+openSuffix, route.openRule(host), []string{route.Name + headersSuffix}))
	}
	text.WriteString("  middlewares:\n")
	text.WriteString(fmt.Sprintf(`    %s:
      headers:
        stsSeconds: %d
        customResponseHeaders:
          Cross-Origin-Opener-Policy: "same-origin"
`, route.Name+headersSuffix, hstsSeconds))
	if route.SSO != nil {
		text.WriteString(fmt.Sprintf(`    %s:
      forwardAuth:
        address: "%s"
        authResponseHeaders: ["%s"]
    %s:
      headers:
        customRequestHeaders:
          %s: "%s"
`, route.Name+ssoSuffix, route.SSO.ForwardAuth, strings.Join(ssoResponseHeaders, `", "`),
			route.Name+secretSuffix, route.SSO.SecretHeader, route.SSO.SecretValue))
	}
	text.WriteString(fmt.Sprintf(`  services:
    %s:
      loadBalancer:
        servers:
          - url: "%s"
        passHostHeader: true
`, route.Name, route.Target))
	return text.String(), nil
}

// routerName : le nom, puis l'hôte, ses points en soulignés. Il ne finit
// jamais par -<chiffres>, la forme d'un routeur de service (<id>-<rang>) : un
// hôte finit par une lettre de son domaine.
func (r FixedRoute) routerName(host string) string {
	return r.Name + "-" + strings.ReplaceAll(host, ".", "_")
}

// middlewares : le SSO d'abord, qui ne doit pas voir le secret, puis le
// secret, puis les en-têtes de la réponse.
func (r FixedRoute) middlewares() []string {
	if r.SSO == nil {
		return []string{r.Name + headersSuffix}
	}
	return []string{r.Name + ssoSuffix, r.Name + secretSuffix, r.Name + headersSuffix}
}

func (r FixedRoute) router(name, rule string, middlewares []string) string {
	return fmt.Sprintf(`    %[1]s:
      rule: "%[2]s"
      priority: %[3]d
      entryPoints: ["%[4]s"]
      middlewares: ["%[5]s"]
      service: %[6]s
      tls:
        certResolver: %[7]s
`, name, rule, FixedPriority, entryPoint, strings.Join(middlewares, `", "`), r.Name, certResolver)
}

func hostRule(host string) string {
	return fmt.Sprintf("Host(`%s`)", host)
}

// openRule : l'hôte et un des chemins ouverts ; interfaceRule, sa négation
// exacte : l'hôte et aucun d'eux. La négation porte sur chaque chemin, la
// forme que Traefik documente.
func (r FixedRoute) openRule(host string) string {
	return hostRule(host) + " && (" + strings.Join(r.pathRules(""), " || ") + ")"
}

func (r FixedRoute) interfaceRule(host string) string {
	return strings.Join(append([]string{hostRule(host)}, r.pathRules("!")...), " && ")
}

func (r FixedRoute) pathRules(negation string) []string {
	paths := make([]string, 0, len(r.SSO.OpenPaths))
	for _, path := range r.SSO.OpenPaths {
		paths = append(paths, fmt.Sprintf("%sPathPrefix(`%s`)", negation, path))
	}
	return paths
}

func (r FixedRoute) validate() error {
	switch {
	case !isFixedName(r.Name) || len(r.Hosts) == 0 || !isServeTarget(r.Target):
		return ErrUnsafe
	case r.SSO != nil && !r.SSO.valid():
		return ErrUnsafe
	}
	for _, host := range r.Hosts {
		hostOnly := Route{Name: r.Name, Host: host, Path: rootPath, Container: r.Name, Port: 1}
		if hostOnly.validate() != nil || !isFixedName(r.routerName(host)+openSuffix) || !isFixedName(r.routerName(host)) {
			return ErrUnsafe
		}
	}
	return nil
}

func (s FixedSSO) valid() bool {
	if !isWebAddress(s.ForwardAuth) || s.SecretHeader == "" || !onlyOf(s.SecretHeader, isHeaderByte) ||
		!isReference(s.SecretValue) || len(s.OpenPaths) == 0 {
		return false
	}
	for _, path := range s.OpenPaths {
		if !isCleanPath(path) || path == rootPath {
			return false
		}
	}
	return true
}

// isFixedName : un nom de routeur qui ne finit pas par -<chiffres>.
func isFixedName(name string) bool {
	if name == "" || len(name) > maxNameLength || !onlyOf(name, isNameByte) {
		return false
	}
	if index := strings.LastIndex(name, "-"); index >= 0 {
		if _, err := strconv.Atoi(name[index+1:]); err == nil {
			return false
		}
	}
	return true
}

// isServeTarget : http://<hôte>:<port>, sans rien d'autre.
func isServeTarget(target string) bool {
	host, port, found := strings.Cut(strings.TrimPrefix(target, "http://"), ":")
	number, err := strconv.Atoi(port)
	return found && strings.HasPrefix(target, "http://") && host != "" && onlyOf(host, isHostByte) &&
		err == nil && number >= 1 && number <= 65535 && strconv.Itoa(number) == port
}

// isWebAddress : une adresse http(s) que la route écrit telle quelle : un
// hôte, un port, un chemin propre, ni identifiants, ni requête, ni fragment.
func isWebAddress(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" || parsed.Hostname() == "" {
		return false
	}
	host := parsed.Hostname()
	if !onlyOf(host, isHostByte) || len(host) > maxHostLength {
		return false
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
			return false
		}
	}
	return parsed.Path == "" || isCleanPath(parsed.Path)
}

func isHeaderByte(b byte) bool { return isLowerOrDigit(b) || b >= 'A' && b <= 'Z' || b == '-' }

// isReference : {{<produit>:NOM}}, la seule place d'une accolade dans une
// route ; un secret en clair n'en a pas la forme.
func isReference(text string) bool {
	inner, closed := strings.CutSuffix(strings.TrimPrefix(text, "{{"), "}}")
	product, name, cut := strings.Cut(inner, ":")
	return strings.HasPrefix(text, "{{") && closed && cut && product != "" && name != "" &&
		onlyOf(product, isLowerOrDigit) && onlyOf(name, isVariableByte)
}

func isVariableByte(b byte) bool { return b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' }

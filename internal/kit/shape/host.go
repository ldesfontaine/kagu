package shape

import (
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// MaxHostLength : la borne d'un nom DNS entier (RFC 1123).
const MaxHostLength = 253

var hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// IsDomainName dit si le texte est un nom de domaine RFC 1123 : des labels de
// 63 caractères au plus (lettres ASCII, chiffres, tirets, ni début ni fin en
// tiret) séparés par des points, 253 octets au plus. Sans point final.
func IsDomainName(name string) bool {
	if name == "" || len(name) > MaxHostLength {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

// CanonicalHost est la forme d'un hôte, la seule : on compare toujours
// celle-là. Port et crochets d'IPv6 retirés, minuscules, un point final
// retiré. Rend "" pour ce qui n'est pas un hôte (zone IPv6, identifiants,
// chemin, label hors RFC 1123) : l'appelant refuse, il ne compare pas des
// restes. Une adresse IP s'écrit sans crochets.
//
// ASCII seul : un nom accentué n'a pas de forme ici, il s'écrit en xn--. Y
// brancher idna plus tard ne touche aucun appelant.
func CanonicalHost(hostPort string) string {
	host := hostPort
	if h, port, err := net.SplitHostPort(hostPort); err == nil {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return ""
		}
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return ""
		}
		return ip.String()
	}
	host = strings.TrimSuffix(host, ".")
	if !IsDomainName(host) {
		return ""
	}
	return host
}

// IsBelow dit si host est un nom sous domain, par labels entiers : mysslip.io
// n'est pas sous sslip.io, et le domaine n'est pas sous lui-même. Les deux
// sont déjà sous la forme de CanonicalHost ; un domaine vide n'a rien dessous.
func IsBelow(host, domain string) bool {
	return domain != "" && strings.HasSuffix(host, "."+domain)
}

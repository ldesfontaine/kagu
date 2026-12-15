package egress

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

// ErrForbiddenAddress : la destination résout vers une adresse que Kagu
// ne doit pas joindre.
var ErrForbiddenAddress = errors.New("forbidden egress address")

// ErrPrivateAddress : la destination résout seulement vers le réseau local
// et l'appelant n'a pas le droit d'y composer (DialWith). Distinct de
// ErrForbiddenAddress : celle-là ne s'ouvre jamais, celle-ci s'ouvre par un droit.
var ErrPrivateAddress = errors.New("private egress address")

// Forbidden dit ce qu'on ne joint jamais : le lien-local, qui contient
// l'adresse de métadonnées des hébergeurs (169.254.169.254), laquelle livre
// les identifiants de l'instance à qui sait la demander. La boucle locale
// et les adresses privées restent ouvertes au serveur : prévenir un ntfy
// sur le LAN est l'usage voulu. Pour les sondes de l'agent, elles dépendent
// du droit probe.lan (DialWith, Private).
// Deux hébergeurs servent leurs métadonnées hors du lien-local, et sont
// nommés un par un : AWS en IPv6 sur fd00:ec2::254, Alibaba Cloud sur
// 100.100.100.200 ; Google Cloud, pour ses VM IPv6 seules, sur fd20:ce::254
// (« IPv6 address (only for IPv6-only VMs) », documentation « About VM
// metadata », cloud.google.com/compute/docs/metadata/overview). Le reste de
// leurs plages reste ouvert. Une IPv4 cachée dans une forme NAT64 ou 6to4 se
// juge comme cette IPv4 (embeddedIPv4).
func Forbidden(ip net.IP) bool {
	if v4 := embeddedIPv4(ip); v4 != nil {
		ip = v4
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	return ip.Equal(net.ParseIP(awsMetadataIPv6)) || ip.Equal(net.ParseIP(alibabaMetadata)) || ip.Equal(net.ParseIP(googleMetadataIPv6))
}

const (
	awsMetadataIPv6    = "fd00:ec2::254"
	googleMetadataIPv6 = "fd20:ce::254"
	alibabaMetadata    = "100.100.100.200"
)

// Private dit ce qui est « le réseau local » pour une sonde : ce que seul le
// droit probe.lan ouvre. Le lien-local n'en fait pas partie, il reste
// interdit (Forbidden).
func Private(ip net.IP) bool {
	// Les formes IPv4 écrites en IPv6 (::ffff:10.0.0.1) se jugent comme
	// l'IPv4 : sinon elles passeraient pour une IPv6 publique.
	if v4 := embeddedIPv4(ip); v4 != nil {
		ip = v4
	} else if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	// IsPrivate : RFC 1918 et fc00::/7. IsUnspecified : 0.0.0.0 et ::, que
	// Linux compose vers la boucle locale.
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() {
		return true
	}
	return sharedAddressSpace.Contains(ip) || siteLocalIPv6.Contains(ip)
}

// PrivateHost dit si un hôte écrit, avec ou sans port, est le réseau local
// sans le résoudre : « localhost », la boucle locale partout, ou une adresse
// que Private retient. Un nom n'est pas jugé ici : la composition le juge
// (DialWith).
func PrivateHost(host string) bool {
	name := HostName(host)
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && Private(ip)
}

// LoopbackHost dit si un hôte écrit, avec ou sans port, est la boucle
// locale : « localhost » ou une adresse de boucle.
func LoopbackHost(host string) bool {
	name := HostName(host)
	if strings.EqualFold(name, "localhost") {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

// HostName rend un hôte écrit sans son port : « registry.lan:5000 » donne
// « registry.lan », « [::1]:5000 » donne « ::1 ». Un hôte sans port reste tel
// quel, sauf les crochets d'une adresse IPv6 : « [::1] » donne « ::1 ».
func HostName(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

// HasPort dit si un hôte écrit porte un port : « registry.lan:5000 » et
// « [::1]:5000 » oui ; « registry.lan », « [::1] » et « ::1 » non.
func HasPort(host string) bool {
	_, _, err := net.SplitHostPort(host)
	return err == nil
}

var (
	// 100.64.0.0/10 (RFC 6598, Tailscale et les opérateurs) : ni IsPrivate
	// ni IsLoopback ne le couvrent.
	sharedAddressSpace = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	// fec0::/10, l'ancien « site-local » IPv6 : déprécié, mais un noyau
	// l'achemine encore s'il est configuré, et c'est du réseau local.
	siteLocalIPv6 = &net.IPNet{IP: net.ParseIP("fec0::"), Mask: net.CIDRMask(10, 128)}
)

var (
	nat64WellKnown = &net.IPNet{IP: net.ParseIP("64:ff9b::"), Mask: net.CIDRMask(96, 128)}
	nat64Local     = &net.IPNet{IP: net.ParseIP("64:ff9b:1::"), Mask: net.CIDRMask(48, 128)}
	sixToFour      = &net.IPNet{IP: net.ParseIP("2002::"), Mask: net.CIDRMask(16, 128)}
)

// embeddedIPv4 rend l'IPv4 cachée dans une adresse NAT64 (64:ff9b::/96, RFC 6052 ;
// 64:ff9b:1::/48, RFC 8215) ou 6to4 (2002::/16, RFC 3056), nil pour toute
// autre adresse. Une passerelle joint cette IPv4 : c'est elle qu'on juge.
func embeddedIPv4(ip net.IP) net.IP {
	if ip.To4() != nil || len(ip) != net.IPv6len {
		return nil
	}
	switch {
	case nat64WellKnown.Contains(ip):
		return net.IPv4(ip[12], ip[13], ip[14], ip[15])
	case nat64Local.Contains(ip):
		// Préfixe /48 : l'octet 8 est réservé, l'IPv4 le contourne.
		return net.IPv4(ip[6], ip[7], ip[9], ip[10])
	case sixToFour.Contains(ip):
		return net.IPv4(ip[2], ip[3], ip[4], ip[5])
	}
	return nil
}

// Observer est posé par un test qui compte les sorties du serveur : il est
// appelé à chaque composition, avant de résoudre l'adresse (R-A4-20). Nul en
// production.
var Observer atomic.Pointer[func(address string)]

// Dial compose en gardant le réseau local ouvert : c'est ce que fait le
// serveur (alertes, e-mail, registres). Voir DialWith.
func Dial(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
	return DialWith(ctx, network, address, timeout, true)
}

// DialWith résout le nom lui-même, écarte ce qu'on ne doit pas joindre, puis
// compose vers l'adresse retenue. Composer sur l'adresse déjà résolue ferme
// la porte à un nom qui répondrait autre chose au deuxième appel ; et posé
// sur le Transport d'un client HTTP, il est rappelé à chaque saut, donc à
// chaque redirection. Sans allowPrivate, une adresse du réseau local est
// sautée comme le lien-local, mais l'échec le dit (ErrPrivateAddress).
func DialWith(ctx context.Context, network, address string, timeout time.Duration, allowPrivate bool) (net.Conn, error) {
	if observe := Observer.Load(); observe != nil {
		(*observe)(address)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: timeout}
	var last error = ErrForbiddenAddress
	for _, candidate := range resolved {
		if Forbidden(candidate.IP) {
			continue
		}
		if !allowPrivate && Private(candidate.IP) {
			// Une adresse interdite plus loin dans la liste ne doit pas
			// masquer ce refus-ci : last ne bouge que s'il était encore le défaut.
			if errors.Is(last, ErrForbiddenAddress) {
				last = ErrPrivateAddress
			}
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

package machine

import "github.com/ldesfontaine/kagu/internal/kit/shape"

// IsHostname dit si le texte est un nom d'hôte RFC 1123 : la forme est celle
// de shape.IsDomainName.
func IsHostname(host string) bool {
	return shape.IsDomainName(host)
}

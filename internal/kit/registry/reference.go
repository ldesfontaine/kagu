package registry

import (
	"errors"
	"net"
	"regexp"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// ErrBadReference : une image que Docker lui-même ne saurait pas nommer.
var ErrBadReference = errors.New("bad image reference")

const (
	// Docker Hub : « docker.io » et « index.docker.io » sont des alias
	// que l'API v2 ne sert pas ; c'est celui-ci qui répond.
	DockerHub = "registry-1.docker.io"
	// Les images officielles du Hub vivent sous ce préfixe que la ligne de
	// commande cache.
	dockerLibrary = "library/"
	DefaultTag    = "latest"
)

var (
	repositoryPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)
	// Un nom DNS : des étiquettes de 63 caractères au plus, sans tiret à
	// chaque bout. Une IPv4 y passe (que des chiffres et des points).
	registryNamePattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
)

const maxRegistryNameLength = 253

// Reference est une image telle que le registre la nomme : l'hôte à
// joindre, le dépôt complet et le tag. Digest est posé quand l'image est
// désignée par son empreinte : un tel service ne se met pas à jour tout
// seul, il n'y a rien à comparer.
type Reference struct {
	Registry   string
	Repository string
	Tag        string
	Digest     string
}

// Parse lit ce que Docker écrit dans « Image » : « alpine:3.20 »,
// « ghcr.io/org/app:v1 », « localhost:5000/app », « nginx@sha256:… ».
func Parse(image string) (Reference, error) {
	name, digest, hasDigest := strings.Cut(image, "@")
	if hasDigest && !shape.Digest(digest) {
		return Reference{}, ErrBadReference
	}
	name, tag, hasTag := splitTag(name)
	if hasTag && tag == "" {
		return Reference{}, ErrBadReference
	}
	registry, repository := splitRegistry(name)
	if registry == DockerHub && !strings.Contains(repository, "/") {
		repository = dockerLibrary + repository
	}
	if !repositoryPattern.MatchString(repository) || !isRegistryHost(registry) {
		return Reference{}, ErrBadReference
	}
	if tag == "" && !hasDigest {
		tag = DefaultTag
	}
	if tag != "" && !shape.Tag(tag) {
		return Reference{}, ErrBadReference
	}
	return Reference{Registry: registry, Repository: repository, Tag: tag, Digest: digest}, nil
}

// splitTag sépare le tag : ce qui suit le dernier « : », sauf si une
// barre oblique le suit encore, auquel cas c'est le port du registre.
func splitTag(name string) (string, string, bool) {
	index := strings.LastIndex(name, ":")
	if index < 0 || strings.Contains(name[index+1:], "/") {
		return name, "", false
	}
	return name[:index], name[index+1:], true
}

// splitRegistry lit l'hôte devant la première barre oblique s'il en a
// l'air (un point, un port, ou « localhost ») ; sinon c'est Docker Hub.
func splitRegistry(name string) (string, string) {
	host, rest, found := strings.Cut(name, "/")
	if !found || !(strings.ContainsAny(host, ".:") || host == "localhost") {
		return DockerHub, name
	}
	if host == "docker.io" || host == "index.docker.io" {
		return DockerHub, rest
	}
	return host, rest
}

// isRegistryHost : un hôte de registre se lit comme Docker le lit : un nom,
// une IP, un port. Rien d'autre n'y entre : un « $ » ou une accolade seraient
// interpolés par Compose s'ils arrivaient jusqu'au fichier.
func isRegistryHost(host string) bool {
	name, port, ok := splitPort(host)
	if !ok || (port != "" && !isPort(port)) {
		return false
	}
	if strings.HasPrefix(name, "[") {
		ip := strings.TrimSuffix(strings.TrimPrefix(name, "["), "]")
		return strings.HasSuffix(name, "]") && strings.Contains(ip, ":") && net.ParseIP(ip) != nil
	}
	return name == "localhost" || (len(name) <= maxRegistryNameLength && registryNamePattern.MatchString(name))
}

// splitPort sépare le port facultatif : ce qui suit le dernier « : » hors
// crochets. Faux si un « : » final n'est suivi de rien.
func splitPort(host string) (string, string, bool) {
	rest := host
	if strings.HasPrefix(host, "[") {
		end := strings.Index(host, "]")
		if end < 0 {
			return "", "", false
		}
		rest = host[end+1:]
		if rest == "" {
			return host, "", true
		}
		if !strings.HasPrefix(rest, ":") {
			return "", "", false
		}
		return host[:end+1], rest[1:], rest != ":"
	}
	index := strings.LastIndex(host, ":")
	if index < 0 {
		return host, "", true
	}
	return host[:index], host[index+1:], index+1 < len(host)
}

// isPort : un à cinq chiffres, de 1 à 65535, sans signe.
func isPort(port string) bool {
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	value := 0
	for _, digit := range port {
		if digit < '0' || digit > '9' {
			return false
		}
		value = value*10 + int(digit-'0')
	}
	return value >= 1 && value <= 65535
}

// Familiar rend le nom tel que Docker l'écrit dans RepoDigests : sans
// l'hôte ni « library/ » pour le Hub, avec l'hôte ailleurs.
func (r Reference) Familiar() string {
	if r.Registry != DockerHub {
		return r.Registry + "/" + r.Repository
	}
	return strings.TrimPrefix(r.Repository, dockerLibrary)
}

// ShortName rend le nom court de l'image : le dernier segment du dépôt,
// sans registre, « library/ » ni étiquette (« postgres » pour
// « ghcr.io/lib/postgres:16.4 »). La table des images et l'écran le lisent.
func (r Reference) ShortName() string {
	return r.Repository[strings.LastIndex(r.Repository, "/")+1:]
}

// String rend l'image avec son tag, comme on la tire.
func (r Reference) String() string {
	if r.Tag == "" {
		return r.Familiar() + "@" + r.Digest
	}
	return r.Familiar() + ":" + r.Tag
}

// WithTag rend la même image sur un autre tag.
func (r Reference) WithTag(tag string) Reference {
	return Reference{Registry: r.Registry, Repository: r.Repository, Tag: tag}
}

package shape

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// Les noms courts (R-C1-13) : ils font le dossier
// <projet>/<service>-<environnement>, le projet Compose et l'adresse
// proposée, un label DNS. Sans tiret dans l'environnement, le dernier tiret
// sépare toujours le service de l'environnement.
const (
	MaxProjectName     = 24
	MaxServiceName     = 21
	MaxEnvironmentName = 16
)

var (
	ErrNameNotShort        = errors.New("name is not a short name: lowercase letters, digits and dashes, starting and ending with a letter or a digit")
	ErrNameTooLong         = errors.New("name is too long")
	ErrEnvironmentNotShort = errors.New("environment name is not lowercase letters and digits only")
)

var (
	shortName       = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	environmentName = regexp.MustCompile(`^[a-z0-9]+$`)
	outsideShort    = regexp.MustCompile(`[^a-z0-9-]`)
)

// ProjectName juge le nom d'un projet saisi : un nom court de 24 caractères
// au plus.
func ProjectName(name string) error {
	return shortNameOf(name, MaxProjectName)
}

// ServiceName juge le nom d'un service saisi : un nom court de 21
// caractères au plus.
func ServiceName(name string) error {
	return shortNameOf(name, MaxServiceName)
}

// EnvironmentName juge le nom d'un environnement : minuscules et chiffres,
// 16 au plus, sans tiret.
func EnvironmentName(name string) error {
	if !environmentName.MatchString(name) {
		return ErrEnvironmentNotShort
	}
	if len(name) > MaxEnvironmentName {
		return ErrNameTooLong
	}
	return nil
}

func shortNameOf(name string, maxLength int) error {
	if !shortName.MatchString(name) {
		return ErrNameNotShort
	}
	if len(name) > maxLength {
		return ErrNameTooLong
	}
	return nil
}

// Shorten rend la forme courte d'un nom proposé : minuscules, tout ce qui
// n'est ni lettre, ni chiffre, ni tiret devient un tiret (« _ » compris),
// coupé à maxLength, sans tiret aux bords. Vide si rien n'en reste :
// l'appelant choisit alors son nom.
func Shorten(text string, maxLength int) string {
	name := outsideShort.ReplaceAllString(strings.ToLower(text), "-")
	name = strings.Trim(name, "-")
	if len(name) > maxLength {
		name = strings.TrimRight(name[:maxLength], "-")
	}
	return name
}

// Suffixed ajoute « -<suffix> » à un nom court sans dépasser maxLength : le
// nom se coupe d'abord ; un suffixe trop long se coupe aussi, pour qu'il
// reste au moins un caractère du nom (jamais un nom qui commence par « - »).
func Suffixed(name, suffix string, maxLength int) string {
	if len(suffix) > maxLength-2 {
		suffix = strings.Trim(suffix[:max(maxLength-2, 0)], "-")
	}
	tail := "-" + suffix
	room := max(maxLength-len(tail), 1)
	if len(name) > room {
		name = strings.TrimRight(name[:room], "-")
	}
	return name + tail
}

// Les formes que l'annuaire, l'agent et les faits se partagent. Chacune
// rend un booléen : l'appelant refuse avec sa propre clé.
var (
	unitName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	folderName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	slugName     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	tagName      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestText   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	hex64Text    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	dataPathText = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,254}$`)
	serviceUnit  = regexp.MustCompile(`^[A-Za-z0-9:_.@-]{1,250}\.service$`)
	printable    = regexp.MustCompile(`^[\x21-\x7e]+$`)
	portText     = regexp.MustCompile(`^(?:([0-9]{1,5}):)?([0-9]{1,5})(?:/(?:tcp|udp))?$`)
)

// UnitName : le nom d'une unité, qui sert aussi de dossier sous data/. Le
// point reste admis : un service en place garde son ./data/<unité> (R-VIE-7).
func UnitName(name string) bool { return unitName.MatchString(name) }

// FolderName : un nom qui sert de dossier (projet Compose, service), sans
// point ni majuscule. Ce n'est pas la forme d'un nom d'unité.
func FolderName(name string) bool { return folderName.MatchString(name) }

// Slug : un nom en minuscules, chiffres et tirets (destination, compte du
// dépôt).
func Slug(name string) bool { return slugName.MatchString(name) }

// Tag : le tag d'une image, ou la version d'une unité.
func Tag(text string) bool { return tagName.MatchString(text) }

// Digest : une empreinte d'image, « sha256: » puis 64 hexadécimaux.
func Digest(text string) bool { return digestText.MatchString(text) }

// Hex64 : 64 hexadécimaux en minuscules (empreinte, identifiant complet).
func Hex64(text string) bool { return hex64Text.MatchString(text) }

// DataPath : un chemin absolu fait de lettres, chiffres et « ._/- ». Il
// n'est pas forcément propre : l'appelant ajoute path.Clean s'il l'exige.
func DataPath(text string) bool { return dataPathText.MatchString(text) }

// SystemdUnit : le nom d'une unité de service systemd, sans échappement.
func SystemdUnit(name string) bool { return serviceUnit.MatchString(name) }

// PrintableASCII : au moins un caractère, tous visibles (ni espace ni
// contrôle) ; la forme d'un secret ou d'un identifiant d'accès.
func PrintableASCII(text string) bool { return printable.MatchString(text) }

// Port : la forme courte d'un port Compose, « [hôte:]conteneur[/tcp|udp] »,
// chaque nombre entre 1 et 65535.
func Port(text string) bool {
	match := portText.FindStringSubmatch(text)
	if match == nil {
		return false
	}
	for _, digits := range match[1:] {
		if digits == "" {
			continue
		}
		number, err := strconv.Atoi(digits)
		if err != nil || number < 1 || number > 65535 {
			return false
		}
	}
	return true
}

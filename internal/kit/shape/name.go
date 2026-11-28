package shape

import (
	"errors"
	"regexp"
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

package shape

import "regexp"

// Les formes de la politique Debian que l'entretien du système relit : un nom
// de paquet et une version, tels qu'apt les écrit. L'agent les vérifie en
// lisant, le serveur en recevant.
const (
	MaxDebianPackageName = 255
	MaxDebianVersion     = 64
)

var (
	debianPackageText = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+(:[a-z0-9-]+)?$`)
	debianVersionText = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+~:-]*$`)
)

// DebianPackage : le nom d'un paquet selon la politique Debian (deux signes
// au moins, minuscules, chiffres, « + », « - » et « . », un chiffre ou une
// lettre en tête, et au besoin « :arch » pour une architecture étrangère).
func DebianPackage(name string) bool {
	return len(name) <= MaxDebianPackageName && debianPackageText.MatchString(name)
}

// DebianVersion : une version de paquet ou de noyau (« 1:2.38.1-5+deb12u4 »,
// « 6.8.12-4-pve »), de MaxDebianVersion signes au plus.
func DebianVersion(text string) bool {
	return len(text) <= MaxDebianVersion && debianVersionText.MatchString(text)
}

package machine

import (
	"regexp"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// vzdump par la porte root (A5, geste « vzdump ») : la porte juge l'ordre,
// fixe les arguments de vzdump et le lance hors du bac à sable de la sienne
// (systemd-run). L'agent garde son unité durcie : ni sudo, ni produce.conf.
// Les textes et les chemins vivent ici, une seule fois.

// VzdumpBinary est vzdump, que la porte lance.
const VzdumpBinary = "/usr/bin/vzdump"

// SystemdRunBinary sort vzdump du bac à sable de la porte : il naît dans une
// unité transitoire, fille de systemd, pas de l'unité de la porte
// (RestrictAddressFamilies, R-A5-1).
const SystemdRunBinary = "/usr/bin/systemd-run"

// UnitDir est le dossier des unités que grant et setup posent.
const UnitDir = "/etc/systemd/system"

// VzdumpStreamCommand est le client que restic lance sous le compte de
// l'agent (« agent vzdump-stream <invité> », --stdin-from-command) : il
// demande vzdump à la porte et en recopie le flux sur sa sortie.
const VzdumpStreamCommand = "vzdump-stream"

// Les compressions de vzdump : zstd pour une archive envoyée au serveur,
// rien pour restic, qui compresse lui-même. La porte les tire du genre de
// l'ordre jugé, jamais d'un champ que l'agent lui passe.
const (
	VzdumpCompressZstd = "zstd"
	VzdumpCompressNone = "0"
)

// vzdumpGuest : un numéro d'invité, des chiffres seuls, jamais une option.
var vzdumpGuest = regexp.MustCompile(`^\d{1,9}$`)

// IsVzdumpGuest dit si c'est un numéro d'invité que vzdump peut recevoir.
func IsVzdumpGuest(target string) bool {
	return vzdumpGuest.MatchString(target)
}

// VzdumpArguments rend ce que la porte passe à vzdump, après son nom : les
// options sont fixées ici ; seul l'invité vient de l'ordre. Ni --script ni
// --hook ni --dumpdir ne passent : vzdump lance un crochet en root.
func VzdumpArguments(guest, compress string) []string {
	return []string{guest, "--mode", "snapshot", "--compress", compress, "--stdout", "--quiet", "1"}
}

// VzdumpLaunchArguments rend ce que la porte passe à systemd-run : le flux de
// vzdump sur la sortie du tube, la fin de l'unité attendue, rien de gardé.
func VzdumpLaunchArguments(guest, compress string) []string {
	return append([]string{"--pipe", "--wait", "--collect", "--quiet", VzdumpBinary}, VzdumpArguments(guest, compress)...)
}

// Les restes de la préparation d'avant la porte générale, que grant retire là
// où il les trouve : la règle sudo, le script de root, le drop-in qui levait
// NoNewPrivileges, et la porte vzdump provisoire par socket.
const (
	LegacySudoersFile   = "/etc/sudoers.d/" + brand.AgentAccount
	LegacyVzdumpScript  = "/usr/local/sbin/" + brand.ID + "-vzdump"
	LegacyProduceDropIn = UnitDropInDir + "/produce.conf"

	LegacyVzdumpSocketUnit  = brand.ID + "-vzdump.socket"
	LegacyVzdumpServiceUnit = brand.ID + "-vzdump@.service"
	// La socket que cette porte ouvre : tant qu'elle est là, le compte de
	// l'agent obtient vzdump de n'importe quelle VM.
	LegacyVzdumpSocket = "/run/" + brand.ID + "-vzdump.sock"
)

// LegacyProducePreparation rend les fichiers de la règle sudo, dans l'ordre où
// grant les retire : la règle d'abord, qui ouvrait root.
func LegacyProducePreparation() []string {
	return []string{LegacySudoersFile, LegacyVzdumpScript, LegacyProduceDropIn}
}

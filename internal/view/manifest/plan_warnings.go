package manifest

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les signaux du plan (R-C1-11) : ce qu'un fichier venu d'un tiers change à
// ce que les machines exécutent ou exposent. Ils passent en tête, avant le
// diff : trois cents lignes ne se lisent pas, quelques signaux si. Chaque
// texte prend l'objet puis la valeur : manifest.warn_<signal>.
const (
	// KeyWarnNewRegistry : un dépôt d'image qu'aucun service de l'annuaire
	// n'utilise aujourd'hui.
	KeyWarnNewRegistry = "manifest.warn_new_registry"
	// KeyWarnRegistryLocal : une image dont le registre est sur la machine ou
	// son réseau, que la déclaration refuse à un jeton (R-D1-16).
	KeyWarnRegistryLocal = "manifest.warn_registry_local"
	// KeyWarnCommand : ce qu'une unité exécute, ajouté ou changé : command,
	// entrypoint, le test de santé, une commande d'avant (pre_deploy) ou celle
	// de premier démarrage (first_start).
	KeyWarnCommand = "manifest.warn_command"
	// KeyWarnFileSecret : un fichier déclaré, ajouté ou changé, qui cite un
	// secret par {{kagu:NOM}} (D4).
	KeyWarnFileSecret = "manifest.warn_file_secret"
	// KeyWarnAddress : une adresse ajoutée hors du domaine de base de la
	// machine du service. Le nom de l'interface et l'hôte d'un autre service
	// sont des refus (R-ADR-8), pas des signaux.
	KeyWarnAddress = "manifest.warn_address"
	// KeyWarnProbePrivate : une sonde vers le réseau local ou la boucle
	// locale.
	KeyWarnProbePrivate = "manifest.warn_probe_private"
	// KeyWarnSocle : un service du projet « socle », qui tient la porte.
	KeyWarnSocle = "manifest.warn_socle"
	// KeyWarnEnvSecret : une variable d'`env`, ajoutée ou changée, dont le nom
	// sent le secret : l'instantané la rend au niveau 0, une valeur secrète
	// va dans le .env (D1:100).
	KeyWarnEnvSecret = "directory.env_looks_secret" // #nosec G101 -- une clé de catalogue, pas un secret.
)

// WarningKeys est l'ordre des signaux en tête du plan.
func WarningKeys() []string {
	return []string{KeyWarnNewRegistry, KeyWarnRegistryLocal, KeyWarnCommand, KeyWarnFileSecret, KeyWarnAddress, KeyWarnProbePrivate, KeyWarnSocle, KeyWarnEnvSecret}
}

// Warning est un signal : l'objet du plan qu'il touche, et la valeur qui le
// déclenche (un dépôt, un nom pris, une adresse visée). Jamais un secret.
type Warning struct {
	Key   string
	Kind  Kind
	Name  string
	Value string
}

// warnings lit les signaux dans les changements du plan, sur l'état que le
// plan a lu : seul ce que l'application écrirait se signale. Ils sont rangés
// par signal, puis dans l'ordre d'écriture.
func (b *builder) warnings(steps []step) []Warning {
	found := []Warning{}
	found = append(found, b.newRegistryWarnings(steps)...)
	found = append(found, b.registryLocalWarnings(steps)...)
	found = append(found, commandWarnings(steps)...)
	found = append(found, fileSecretWarnings(steps)...)
	found = append(found, b.addressWarnings(steps)...)
	found = append(found, probePrivateWarnings(steps)...)
	found = append(found, b.socleWarnings(steps)...)
	found = append(found, envSecretWarnings(steps)...)
	slices.SortStableFunc(found, func(a, c Warning) int {
		return cmp.Compare(slices.Index(WarningKeys(), a.Key), slices.Index(WarningKeys(), c.Key))
	})
	return found
}

// writtenServices rend les services que le plan crée ou modifie.
func writtenServices(steps []step) []step {
	var written []step
	for _, next := range steps {
		if next.change.Kind == KindService && next.change.Action != ActionDelete {
			written = append(written, next)
		}
	}
	return written
}

// repositoryOf nomme le dépôt d'une image, avec son registre :
// « ghcr.io/x/postgres » n'est pas « postgres » du Hub. Une image illisible
// se nomme par son texte, et ne ressemble donc à aucun dépôt connu.
func repositoryOf(image string) string {
	reference, err := registry.Parse(image)
	if err != nil {
		return image
	}
	return reference.Familiar()
}

// newRegistryWarnings signale chaque dépôt qu'aucun service de la base
// n'utilise : un dépôt cité deux fois par le fichier reste nouveau, c'est la
// base qui dit ce qui tourne déjà.
func (b *builder) newRegistryWarnings(steps []step) []Warning {
	known := map[string]bool{}
	for _, service := range b.current.Services {
		for _, unit := range service.Units {
			if unit.Image != "" {
				known[repositoryOf(unit.Image)] = true
			}
		}
	}
	var found []Warning
	for _, next := range writtenServices(steps) {
		var seen []string
		for _, unit := range next.service.Wanted.Units {
			repository := repositoryOf(unit.Image)
			if unit.Image == "" || known[repository] || slices.Contains(seen, repository) {
				continue
			}
			seen = append(seen, repository)
			found = append(found, warningOn(next.change, KeyWarnNewRegistry, repository))
		}
	}
	return found
}

// registryLocalWarnings signale chaque registre local d'une image que le plan
// écrit : les registres nouveaux et le juge sont ceux de la déclaration
// (directory.NewRegistries, Directory.RegistryIsLocal). Une image qui reste ne
// se rejuge pas.
func (b *builder) registryLocalWarnings(steps []step) []Warning {
	if b.current.RegistryIsLocal == nil {
		return nil
	}
	var found []Warning
	for _, next := range writtenServices(steps) {
		for _, host := range directory.NewRegistries(next.service.Before, next.service.Wanted) {
			if b.current.RegistryIsLocal(host) {
				found = append(found, warningOn(next.change, KeyWarnRegistryLocal, host))
			}
		}
	}
	return found
}

// commandWarnings signale ce qu'un service écrit exécute de neuf : chaque
// unité dont une commande apparaît ou change, puis la commande de premier
// démarrage. En retirer une n'exécute rien de neuf. La valeur est l'unité,
// puis la commande.
func commandWarnings(steps []step) []Warning {
	var found []Warning
	for _, next := range writtenServices(steps) {
		for _, unit := range next.service.Wanted.Units {
			kept := unitNamed(next.service.Before.Units, unit.Name)
			if command, changed := changedCommand(kept, unit); changed {
				found = append(found, warningOn(next.change, KeyWarnCommand, unit.Name+" : "+command))
			}
		}
		if first, changed := changedFirstStart(next.service.Before.FirstStart, next.service.Wanted.FirstStart); changed {
			found = append(found, warningOn(next.change, KeyWarnCommand, first.Unit+" : "+strings.Join(first.Command, " ")))
		}
	}
	return found
}

// unitNamed rend l'unité d'avant qui porte ce nom, vide si elle naît.
func unitNamed(units []directory.UnitDefinition, name string) directory.UnitDefinition {
	index := slices.IndexFunc(units, func(candidate directory.UnitDefinition) bool { return candidate.Name == name })
	if index < 0 {
		return directory.UnitDefinition{}
	}
	return units[index]
}

// changedCommand rend la première commande de after qui n'est pas celle de
// before : command, entrypoint, le test de santé, puis une commande d'avant
// que before n'avait pas. Une commande d'avant déplacée ou retirée n'exécute
// rien de neuf.
func changedCommand(before, after directory.UnitDefinition) (string, bool) {
	previous := commandsOf(before)
	for index, command := range commandsOf(after) {
		if len(command) > 0 && !slices.Equal(command, previous[index]) {
			return strings.Join(command, " "), true
		}
	}
	for _, command := range after.PreDeploy {
		if !slices.ContainsFunc(before.PreDeploy, func(candidate []string) bool { return slices.Equal(candidate, command) }) {
			return strings.Join(command, " "), true
		}
	}
	return "", false
}

func commandsOf(unit directory.UnitDefinition) [3][]string {
	var health []string
	if unit.Health != nil {
		health = unit.Health.Test
	}
	return [3][]string{unit.Command, unit.Entrypoint, health}
}

// changedFirstStart rend la commande de premier démarrage de after quand
// elle apparaît, ou change d'unité ou d'arguments.
func changedFirstStart(before, after *agentwire.UnitCommand) (*agentwire.UnitCommand, bool) {
	if after == nil {
		return nil, false
	}
	same := before != nil && before.Unit == after.Unit && slices.Equal(before.Command, after.Command)
	return after, !same
}

// fileSecretWarnings signale chaque fichier d'un service écrit, ajouté ou
// dont le contenu change, qui cite un secret ; rejoué tel quel, il ne dit
// rien de neuf. La valeur est « <unité>/<nom> », jamais le contenu.
func fileSecretWarnings(steps []step) []Warning {
	var found []Warning
	for _, next := range writtenServices(steps) {
		for _, unit := range next.service.Wanted.Units {
			kept := unitNamed(next.service.Before.Units, unit.Name)
			for _, file := range unit.Files {
				if len(agentwire.FileRefs(file.Content)) > 0 && !keepsContent(kept.Files, file) {
					found = append(found, warningOn(next.change, KeyWarnFileSecret, agentwire.FileKey(unit.Name, file.Name)))
				}
			}
		}
	}
	return found
}

// keepsContent dit si l'unité d'avant a déjà ce fichier, sous ce nom et avec
// ce contenu.
func keepsContent(before []directory.FileDefinition, file directory.FileDefinition) bool {
	return slices.ContainsFunc(before, func(candidate directory.FileDefinition) bool {
		return candidate.Name == file.Name && candidate.SHA256 == file.SHA256
	})
}

// envSecretWarnings signale chaque variable d'`env` d'un service écrit, ajoutée
// ou dont la valeur change, dont le nom sent le secret ; rejouée telle
// quelle, elle ne dit rien de neuf. La valeur est le nom, jamais la valeur de
// la variable. Le juge du nom est celui de la déclaration.
func envSecretWarnings(steps []step) []Warning {
	var found []Warning
	for _, next := range writtenServices(steps) {
		for _, unit := range next.service.Wanted.Units {
			kept := unitNamed(next.service.Before.Units, unit.Name)
			for _, name := range slices.Sorted(maps.Keys(unit.Env)) {
				previous, had := kept.Env[name]
				if directory.EnvNameLooksSecret(name) && (!had || previous != unit.Env[name]) {
					found = append(found, warningOn(next.change, KeyWarnEnvSecret, name))
				}
			}
		}
	}
	return found
}

// probePrivateWarnings signale une sonde créée, ou dont la cible change, vers
// le réseau local ou la boucle locale : ce que seul probe.lan ouvre à une
// sonde. Le juge est celui de la composition (egress.PrivateHost) ; un nom
// n'est pas résolu ici.
func probePrivateWarnings(steps []step) []Warning {
	var found []Warning
	for _, next := range steps {
		if next.change.Kind != KindProbe || next.change.Action == ActionDelete {
			continue
		}
		wanted, before := next.probe.Wanted, next.probe.Before
		if next.change.Action == ActionUpdate && wanted.Kind == before.Kind && wanted.Target == before.Target {
			continue
		}
		address, err := probe.ParseTarget(wanted.Kind, wanted.Target)
		if err != nil || !egress.PrivateHost(address.Host) {
			continue
		}
		found = append(found, warningOn(next.change, KeyWarnProbePrivate, address.String()))
	}
	return found
}

// socleWarnings signale tout service du projet « socle » que le plan crée,
// modifie ou supprime, ou qu'il y fait entrer ou en fait sortir. Le socle se
// lit dans la base, et par la place que le fichier donne : un projet renommé
// ne le cache pas. Le juge est celui de la porte (directory.door).
func (b *builder) socleWarnings(steps []step) []Warning {
	inSocle := func(environmentID string) bool {
		return directory.EnvironmentOfTheBase(b.current.Projects, environmentID) ||
			(environmentID != "" && directory.NamesTheBase(b.names.place(environmentID).project))
	}
	var found []Warning
	for _, next := range steps {
		if next.change.Kind != KindService {
			continue
		}
		if inSocle(next.service.Wanted.EnvironmentID) || inSocle(next.service.Before.EnvironmentID) {
			found = append(found, warningOn(next.change, KeyWarnSocle, directory.BaseProjectName))
		}
	}
	return found
}

func warningOn(change Change, key, value string) Warning {
	return Warning{Key: key, Kind: change.Kind, Name: change.Name, Value: value}
}

package manifest

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/egress"
	"github.com/ldesfontaine/kagu/internal/kit/registry"
)

// Les signaux du plan (R-C1-11) : ce qu'un fichier venu d'un tiers change à
// ce que les machines exécutent ou exposent. Ils passent en tête, avant le
// diff : trois cents lignes ne se lisent pas, quelques signaux si. Chaque
// texte prend l'objet puis la valeur : manifest.warn_<signal>. Les signaux
// des commandes (D1, D2) et des fichiers qui citent un secret (D4) naissent
// avec leurs champs.
const (
	// KeyWarnNewRegistry : un dépôt d'image qu'aucun service de l'annuaire
	// n'utilise aujourd'hui.
	KeyWarnNewRegistry = "manifest.warn_new_registry"
	// KeyWarnAddress : une adresse sur le nom de l'interface, ou sur le nom
	// d'un autre service (R-ADR-8).
	KeyWarnAddress = "manifest.warn_address"
	// KeyWarnProbePrivate : une sonde vers le réseau local ou la boucle
	// locale.
	KeyWarnProbePrivate = "manifest.warn_probe_private"
	// KeyWarnSocle : un service du projet « socle », qui tient la porte.
	KeyWarnSocle = "manifest.warn_socle"
)

// WarningKeys est l'ordre des signaux en tête du plan.
func WarningKeys() []string {
	return []string{KeyWarnNewRegistry, KeyWarnAddress, KeyWarnProbePrivate, KeyWarnSocle}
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
	found = append(found, b.addressWarnings(steps)...)
	found = append(found, probePrivateWarnings(steps)...)
	found = append(found, b.socleWarnings(steps)...)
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

// addressHost rend le nom d'une adresse, en minuscules ; vide si elle n'en a pas.
func addressHost(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// addressWarnings signale une adresse posée ou changée sur le nom de
// l'interface, ou sur le nom d'un autre service de l'état visé : tout un nom
// appartient à un seul service, quel que soit le chemin (R-ADR-8).
func (b *builder) addressWarnings(steps []step) []Warning {
	holders := b.addressHolders(steps)
	interfaceHost := addressHost(b.current.InterfaceURL)
	var found []Warning
	for _, next := range writtenServices(steps) {
		host := addressHost(next.service.Wanted.PublicURL)
		if host == "" || host == addressHost(next.service.Before.PublicURL) {
			continue
		}
		id := serviceIDOf(next)
		taken := slices.ContainsFunc(holders[host], func(other string) bool { return other != id })
		if host == interfaceHost || taken {
			found = append(found, warningOn(next.change, KeyWarnAddress, host))
		}
	}
	return found
}

// addressHolders rend, par nom, les services de l'état visé qui y posent
// une adresse : ceux de la base, que le plan remplace pour ce qu'il écrit et
// retire pour ce qu'il supprime, et ceux qu'il crée.
func (b *builder) addressHolders(steps []step) map[string][]string {
	wanted := map[string]string{}
	for _, next := range steps {
		if next.change.Kind == KindService {
			wanted[serviceIDOf(next)] = next.service.Wanted.PublicURL
		}
	}
	holders := map[string][]string{}
	for _, service := range b.current.Services {
		address, written := wanted[service.ID]
		if !written {
			address = service.PublicURL
		}
		host := addressHost(address)
		holders[host] = append(holders[host], service.ID)
	}
	for _, next := range writtenServices(steps) {
		if next.change.Action == ActionCreate {
			host := addressHost(next.service.Wanted.PublicURL)
			holders[host] = append(holders[host], next.service.Pending)
		}
	}
	return holders
}

// serviceIDOf est l'identifiant d'un service du plan : réel, ou en attente
// pour une création.
func serviceIDOf(next step) string {
	if next.change.Action == ActionCreate {
		return next.service.Pending
	}
	return next.change.ID
}

// probePrivateWarnings signale une sonde créée, ou dont la cible change, vers
// le réseau local ou la boucle locale : ce que seul probe.lan ouvre à une
// sonde. Le juge est celui de la composition (egress.Private) ; un nom n'est
// pas résolu ici, sauf « localhost », qui est la boucle locale partout.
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
		if err != nil || !privateHost(address.Host) {
			continue
		}
		found = append(found, warningOn(next.change, KeyWarnProbePrivate, address.String()))
	}
	return found
}

func privateHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && egress.Private(ip)
}

// socleWarnings signale tout service du projet « socle » que le plan crée,
// modifie ou supprime, ou qu'il y fait entrer ou en fait sortir. Le socle se
// lit par le nom du projet dans la base, et par la place que le fichier
// donne : un projet renommé ne le cache pas.
func (b *builder) socleWarnings(steps []step) []Warning {
	socle := map[string]bool{}
	for _, project := range b.current.Projects {
		if project.Name != directory.BaseProjectName {
			continue
		}
		for _, environment := range project.Environments {
			socle[environment.ID] = true
		}
	}
	inSocle := func(environmentID string) bool {
		return environmentID != "" && (socle[environmentID] || b.names.place(environmentID).project == directory.BaseProjectName)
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

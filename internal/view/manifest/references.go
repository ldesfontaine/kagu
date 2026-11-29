package manifest

import (
	"slices"
	"strings"
)

// place est l'environnement d'un service dans le vocabulaire du fichier :
// le nom de son projet et le sien. Vide, le service n'est rangé nulle part.
type place struct {
	project     string
	environment string
}

func (p place) unplaced() bool {
	return p.project == ""
}

// String écrit « projet/environnement », rien pour un non rangé.
func (p place) String() string {
	if p.unplaced() {
		return ""
	}
	return p.project + "/" + p.environment
}

// serviceName est un service dans le vocabulaire du fichier.
type serviceName struct {
	place   place
	machine string
	name    string
}

// key désigne le service sans jamais être ambiguë (R-C1-3) :
// « projet/environnement/nom@machine », ou « machine/nom » pour un non
// rangé, seul de son nom sur sa machine.
func (s serviceName) key() string {
	if s.place.unplaced() {
		return s.machine + "/" + s.name
	}
	return s.place.String() + "/" + s.name + "@" + s.machine
}

// referenceTexts écrit la référence de chaque service comme le fichier
// l'écrit (C1 §5), dans l'ordre de services : « projet/environnement/nom »,
// plus « @machine » quand plusieurs services de l'environnement portent ce
// nom ; « machine/nom » pour un non rangé.
func referenceTexts(services []serviceName) []string {
	sameName := map[string]int{}
	for _, service := range services {
		if !service.place.unplaced() {
			sameName[service.place.String()+"/"+service.name]++
		}
	}
	texts := make([]string, 0, len(services))
	for _, service := range services {
		short := service.place.String() + "/" + service.name
		if service.place.unplaced() || sameName[short] > 1 {
			texts = append(texts, service.key())
			continue
		}
		texts = append(texts, short)
	}
	return texts
}

// reference est une référence lue ; machine est vide quand « @machine »
// n'est pas écrit.
type reference struct {
	place   place
	name    string
	machine string
}

// parseReference lit « projet/environnement/nom », suivi ou non de
// « @machine », ou « machine/nom ».
func parseReference(text string) (reference, bool) {
	path, machine, withMachine := strings.Cut(text, "@")
	if withMachine && (machine == "" || strings.ContainsAny(machine, "@/")) {
		return reference{}, false
	}
	segments := strings.Split(path, "/")
	if slices.Contains(segments, "") {
		return reference{}, false
	}
	switch {
	case len(segments) == 3:
		return reference{place: place{project: segments[0], environment: segments[1]}, name: segments[2], machine: machine}, true
	case len(segments) == 2 && !withMachine:
		return reference{machine: segments[0], name: segments[1]}, true
	}
	return reference{}, false
}

// designates dit si la référence vise ce service. « machine/nom » vise un
// non rangé ; en version 1, où il n'y avait pas d'autre écriture, tout
// service de ce nom sur la machine (C1 §5).
func (r reference) designates(service serviceName, version int) bool {
	if service.name != r.name || (r.machine != "" && service.machine != r.machine) {
		return false
	}
	if r.place.unplaced() {
		return version == VersionOne || service.place.unplaced()
	}
	return service.place == r.place
}

// resolveReference est le seul juge d'une référence de service : il rend la
// clé (serviceName.key) du service visé dans l'état que le fichier demande.
// Une référence mal écrite, qui ne vise rien, ou qui vise plusieurs services,
// est refusée à la ligne de l'entrée.
func (b *builder) resolveReference(text string, line int, path string) (string, bool) {
	wanted, ok := parseReference(text)
	if !ok {
		b.refuse(KeyReferenceBroken, line, path, text)
		return "", false
	}
	var found []string
	for _, service := range b.targetServices {
		if wanted.designates(service, b.file.Version) {
			found = append(found, service.key())
		}
	}
	switch len(found) {
	case 0:
		b.refuse(KeyServiceUnknown, line, path, text)
		return "", false
	case 1:
		return found[0], true
	}
	b.refuse(KeyReferenceAmbiguous, line, path, text)
	return "", false
}

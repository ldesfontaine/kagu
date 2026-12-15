package server

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/view/diagnosis"
)

// responseTypes dit le type que chaque lecture ouverte aux jetons rend : la
// garde ci-dessous y suit chaque chemin de champ de tiers et de rattachement,
// pour qu'un chemin qui ne nomme rien ne passe pas pour une liste complète.
// Une lecture sans JSON (le YAML de l'export) n'y figure pas.
var responseTypes = map[string]reflect.Type{
	"session.read":             reflect.TypeFor[sessionResponse](),
	"counts.read":              reflect.TypeFor[countsResponse](),
	"machine.list":             reflect.TypeFor[machinesResponse](),
	"machine.read":             reflect.TypeFor[machineSheetJSON](),
	"machine.network.read":     reflect.TypeFor[networkResponse](),
	"machine.resources.read":   reflect.TypeFor[currentJSON](),
	"machine.proxmox.read":     reflect.TypeFor[proxmoxHostJSON](),
	"machine.exposure.read":    reflect.TypeFor[exposureResponse](),
	"machine.maintenance.read": reflect.TypeFor[maintenanceJSON](),
	"machine.diagnosis.read":   reflect.TypeFor[diagnosis.Document](),
	"service.diagnosis.read":   reflect.TypeFor[diagnosis.ServiceDocument](),
	"enrollment.progress.read": reflect.TypeFor[arrivalJSON](),
	"firewall.list":            reflect.TypeFor[firewallsResponse](),
	"firewall.read":            reflect.TypeFor[firewallDetailJSON](),
	"firewall.rules.read":      reflect.TypeFor[firewallRulesResponse](),
	"firewall.interfaces.read": reflect.TypeFor[firewallInterfacesResponse](),
	"firewall.leases.read":     reflect.TypeFor[firewallLeasesResponse](),
	"firewall.flows.read":      reflect.TypeFor[firewallFlowsResponse](),
	"container.list":           reflect.TypeFor[containersResponse](),
	"container.read":           reflect.TypeFor[containerResponse](),
	verb.LogsRead:              reflect.TypeFor[logsResponse](),
	"service.list":             reflect.TypeFor[declaredServicesResponse](),
	"directory.gaps.read":      reflect.TypeFor[gapsResponse](),
	"service.releases.list":    reflect.TypeFor[releasesJSON](),
	"service.release.read":     reflect.TypeFor[releaseJSON](),
	"service.variables.read":   reflect.TypeFor[serviceVariablesResponse](),
	"service.files.list":       reflect.TypeFor[serviceFilesResponse](),
	"service.file.read":        reflect.TypeFor[serviceFileJSON](),
	"job.list":                 reflect.TypeFor[jobsResponse](),
	"job.read":                 reflect.TypeFor[jobResponse](),
	"probe.list":               reflect.TypeFor[probesResponse](),
	"probe.read":               reflect.TypeFor[probeResponse](),
	"project.read":             reflect.TypeFor[shownProjectsResponse](),
	"environment.read":         reflect.TypeFor[environmentDetailJSON](),
	"directory.project.list":   reflect.TypeFor[projectsResponse](),
	"directory.project.read":   reflect.TypeFor[projectJSON](),
	"status.components.list":   reflect.TypeFor[componentsResponse](),
	"status.incidents.list":    reflect.TypeFor[incidentsResponse](),
	"alert.list":               reflect.TypeFor[alertsResponse](),
	"attention.list":           reflect.TypeFor[attentionResponse](),
	"alert.read":               reflect.TypeFor[alertResponse](),
	"alert.channels.list":      reflect.TypeFor[channelsResponse](),
	"audit.read":               reflect.TypeFor[auditResponse](),
	"actions.list":             reflect.TypeFor[actionsResponse](),
	"run.read":                 reflect.TypeFor[runStateJSON](),
	"agent.updates.read":       reflect.TypeFor[agentUpdatePlanJSON](),
	"backup.overview.read":     reflect.TypeFor[backupOverviewJSON](),
	"backup.runs.list":         reflect.TypeFor[backupRunsJSON](),
	"token.verbs.read":         reflect.TypeFor[tokenVerbsResponse](),
	"service.address.check":    reflect.TypeFor[addressesResponse](),
	"catalog.list":             reflect.TypeFor[catalogListJSON](),
	"catalog.model.read":       reflect.TypeFor[catalogDetailJSON](),
}

// typeAtPath suit un chemin de réponse (« runs[].output[].line ») dans un
// type : une clé JSON d'une structure (les structures anonymes s'aplatissent),
// « [] » pour les éléments d'une liste, une clé ou « * » pour ceux d'une
// table.
func typeAtPath(kind reflect.Type, segments []string) (reflect.Type, bool) {
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if len(segments) == 0 {
		return kind, true
	}
	segment, rest := segments[0], segments[1:]
	switch {
	case segment == "[]" && (kind.Kind() == reflect.Slice || kind.Kind() == reflect.Array):
		return typeAtPath(kind.Elem(), rest)
	case kind.Kind() == reflect.Map && segment != "[]":
		return typeAtPath(kind.Elem(), rest)
	case kind.Kind() == reflect.Struct:
		if field, found := jsonFieldNamed(kind, segment); found {
			return typeAtPath(field.Type, rest)
		}
	}
	return nil, false
}

func jsonFieldNamed(kind reflect.Type, name string) (reflect.StructField, bool) {
	for index := range kind.NumField() {
		field := kind.Field(index)
		tag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		switch {
		case tag == name:
			return field, true
		case field.Anonymous && tag == "":
			embedded := field.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				if inner, found := jsonFieldNamed(embedded, name); found {
					return inner, true
				}
			}
		}
	}
	return reflect.StructField{}, false
}

// isText dit si le type est un texte, ou une liste de textes. Un texte que le
// document marque lui-même (le dossier de diagnostic, R-G1-4) en est un : le
// chemin le nomme, et l'encodeur n'a plus rien à y marquer.
func isText(kind reflect.Type) bool {
	if kind.Kind() == reflect.Slice {
		kind = kind.Elem()
	}
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	return kind.Kind() == reflect.String || kind == reflect.TypeFor[untrusted.Text]()
}

// R-A4-15 : chaque chemin de champ de tiers d'une lecture ouverte aux jetons
// nomme un texte de la réponse, et chaque condition d'un champ nomme un texte
// voisin. Un chemin qui ne nomme rien laisserait le texte passer sans marque.
func TestR_A4_15_EveryDeclaredPathNamesATextOfItsResponse(t *testing.T) {
	for _, reading := range verb.Default.Readings() {
		if !reading.Token {
			continue
		}
		kind, typed := responseTypes[reading.ID]
		if !typed {
			if len(reading.ThirdParty) > 0 || len(reading.Rows) > 0 {
				t.Errorf("%s : la garde ne connaît pas son type de réponse", reading.ID)
			}
			continue
		}
		for _, field := range reading.ThirdParty {
			found, ok := typeAtPath(kind, pathSegments(field.Path))
			if !ok || !isText(found) {
				t.Errorf("%s : le chemin %q ne nomme aucun texte de %s", reading.ID, field.Path, kind)
			}
			if field.Where != "" {
				checkCondition(t, reading.ID, kind, field)
			}
		}
	}
}

// checkCondition vérifie que « clé=valeur » lit une chaîne nue : un mot que
// Kagu a écrit (état, genre, source), jamais un texte de tiers ni un texte
// déjà marqué (satisfies ne lit qu'une chaîne, et un texte de tiers qui
// décide s'il est marqué serait un oracle). Elle se lit sur l'objet qui porte
// le champ, ou sur la racine quand la clé commence par « / ».
func checkCondition(t *testing.T, id string, response reflect.Type, field verb.ThirdPartyField) {
	t.Helper()
	key, _, _ := strings.Cut(field.Where, "=")
	segments := pathSegments(field.Path)
	holder := segments[:len(segments)-1]
	if strings.HasSuffix(field.Path, "[]") {
		holder = segments[:len(segments)-2]
	}
	if rooted, isRooted := strings.CutPrefix(key, "/"); isRooted {
		key, holder = rooted, nil
	}
	owner, ok := typeAtPath(response, holder)
	if !ok {
		t.Errorf("%s : %q n'a pas d'objet porteur", id, field.Path)
		return
	}
	found, ok := typeAtPath(owner, []string{key})
	if !ok || found.Kind() != reflect.String {
		t.Errorf("%s : la condition %q de %q ne lit aucun texte voisin", id, field.Where, field.Path)
	}
}

// R-A4-17 : chaque chemin de rattachement d'une lecture nomme une liste de la
// réponse et des textes de ses lignes ; chaque sujet est une sorte que le juge
// de portée sait résoudre.
func TestR_A4_17_EveryRowsPathNamesAFieldOfItsResponse(t *testing.T) {
	subjects := []string{"machine", "service", "container", "probe", "heartbeat", "environment", "project"}
	for _, reading := range verb.Default.Readings() {
		if !reading.Token {
			continue
		}
		if reading.Subject != "" && !slices.Contains(subjects, reading.Subject) {
			t.Errorf("%s : le sujet %q n'est résolu par aucun juge", reading.ID, reading.Subject)
		}
		for _, rows := range reading.Rows {
			list, ok := typeAtPath(responseTypes[reading.ID], pathSegments(rows.Path))
			if rows.Path == "" {
				list, ok = responseTypes[reading.ID], true
				for list.Kind() == reflect.Pointer {
					list = list.Elem()
				}
			}
			if !ok {
				t.Errorf("%s : %q ne nomme aucune liste de la réponse", reading.ID, rows.Path)
				continue
			}
			for _, key := range []string{rows.Machine, rows.Service, rows.Environment, rows.Kind, rows.Object} {
				if key == "" {
					continue
				}
				if found, ok := typeAtPath(list, strings.Split(key, ".")); !ok || found.Kind() != reflect.String {
					t.Errorf("%s : %q ne nomme aucun texte des lignes de %q", reading.ID, key, rows.Path)
				}
			}
		}
	}
}

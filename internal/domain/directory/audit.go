package directory

import (
	"slices"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// SetAuditor branche le journal d'audit ; nil est toléré.
func (d *Directory) SetAuditor(auditor *audit.Recorder) {
	d.auditor = auditor
}

func serviceEvent(action audit.Action, written Service) audit.Event {
	return audit.Event{
		Action: action, ObjectID: written.ID, ObjectName: written.Name,
		Details: audit.Details{
			"machine_id": written.MachineID,
			"nature":     string(written.Nature),
			"origin":     string(written.Origin),
			"units":      strconv.Itoa(len(written.Units)),
		},
	}
}

// declarationEvent est serviceEvent d'une déclaration écrite, avec les champs
// qu'elle change (R-A4-13) : ce qui change ce que le service exécute d'abord,
// puis le reste. Une création les a tous.
func declarationEvent(action audit.Action, written Service, before ServiceDefinition) audit.Event {
	event := serviceEvent(action, written)
	safe, redefines := Classify(before, written.Definition())
	names := make([]string, 0, len(safe)+len(redefines))
	for _, field := range slices.Concat(redefines, safe) {
		names = append(names, field.Name)
	}
	event.Details["fields"] = strings.Join(names, ",")
	return event
}

// moveEvent : le service, l'environnement qu'il quitte et celui où il entre,
// vides pour « nulle part ».
func moveEvent(before Service, environmentID string) audit.Event {
	return audit.Event{
		Action: audit.ServiceMove, ObjectID: before.ID, ObjectName: before.Name,
		Details: audit.Details{
			"machine_id": before.MachineID, "from_environment_id": before.EnvironmentID, "to_environment_id": environmentID,
		},
	}
}

// manageEvent : la prise en main, ce qu'elle a figé et le geste qui l'a
// déclenchée (ManageTrigger).
func manageEvent(managed Service, trigger ManageTrigger) audit.Event {
	return audit.Event{
		Action: audit.ServiceManage, ObjectID: managed.ID, ObjectName: managed.Name,
		Details: audit.Details{
			"machine_id": managed.MachineID, "folder": managed.Folder, "compose_project": managed.ComposeProject,
			"trigger": string(trigger),
		},
	}
}

// unadoptEvent dit « Rendre la main » : le dossier qui ne sera pas le sien, le
// projet Compose rendu.
func unadoptEvent(before, after Service) audit.Event {
	return audit.Event{
		Action: audit.ServiceUnadopt, ObjectID: after.ID, ObjectName: after.Name,
		Details: audit.Details{
			"machine_id": after.MachineID, "folder": before.Folder, "compose_project": after.ComposeProject,
		},
	}
}

func projectEvent(action audit.Action, written Project) audit.Event {
	return audit.Event{
		Action: action, ObjectID: written.ID, ObjectName: written.Name,
		Details: audit.Details{
			"title": written.Title, "slug": written.Publication.Slug,
			"announcement": written.Publication.Announcement, "language": string(written.Publication.Language),
		},
	}
}

// unitPolicyEvent vise l'unité ; son service se lit dans les détails.
func unitPolicyEvent(unit Unit, owner Service, policy container.UpdatePolicy) audit.Event {
	return audit.Event{
		Action: audit.UnitUpdatePolicy, ObjectID: unit.ID, ObjectName: owner.Name + "/" + unit.Name,
		Details: audit.Details{"service_id": owner.ID, "policy": string(policy)},
	}
}

// ignoredKeyEvent : une clé n'a pas d'identifiant, elle est sa machine, sa
// sorte et sa valeur.
func ignoredKeyEvent(action audit.Action, key IgnoredKey) audit.Event {
	return audit.Event{
		Action: action, ObjectID: key.MachineID + "/" + string(key.Kind) + "/" + key.Value, ObjectName: key.Value,
		Details: audit.Details{"machine_id": key.MachineID, "kind": string(key.Kind)},
	}
}

// ImageVia dit par quel geste l'image d'une unité a changé ; l'audit le porte
// dans via.
type ImageVia string

const (
	ViaUpgrade       ImageVia = "upgrade"
	ViaServiceDeploy ImageVia = "service.deploy"
)

// unitVersionEvent : une version ou une empreinte changée est une mise à jour
// du service ; via dit le geste, l'unité, les deux versions et les deux
// empreintes sont dans les détails (une même version peut changer d'empreinte).
func unitVersionEvent(before Unit, owner Service, after Unit, via ImageVia) audit.Event {
	return audit.Event{
		Action: audit.ServiceUpdate, ObjectID: owner.ID, ObjectName: owner.Name,
		Details: audit.Details{
			"machine_id": owner.MachineID, "unit": before.Name,
			"version_before": before.Version, "version_after": after.Version,
			"digest_before": before.Digest, "digest_after": after.Digest, "via": string(via),
		},
	}
}

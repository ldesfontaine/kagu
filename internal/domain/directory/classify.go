package directory

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/registry"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Field est une différence entre deux déclarations d'un service : le champ,
// nommé comme dans le corps de l'API (« units[web].image »), et ses deux
// valeurs, vides quand le champ n'existe que d'un côté.
type Field struct {
	Name   string
	Before string
	After  string
}

// Classify range chaque différence entre deux déclarations d'un service
// (R-A4-13). La liste est blanche : seules sont sûres la version et
// l'empreinte d'une image dont le dépôt ne change pas, et l'écriture d'une
// image qui nomme le même dépôt (« nginx », « docker.io/library/nginx ») ;
// tout le reste change ce que le service exécute, une unité ajoutée, retirée
// ou déplacée comprise. Les variables secrètes sont sûres par leur nom et ce
// qu'on sait d'elles ; un alias ajouté ou changé redéfinit (R-D3-11, Lucas
// 6 déc., ARB-82). Les liens, sûrs eux aussi, n'ont pas encore de champ dans la déclaration. Une création se classe
// contre une déclaration vide : tout y est de la seconde sorte. Chaque champ
// de ServiceDefinition et d'UnitDefinition est comparé ici ; un champ
// ajouté sans l'être fait rougir TestClassify_EveryFieldIsJudged.
func Classify(before, after ServiceDefinition) (safe, redefines []Field) {
	before, after = before.Complete(), after.Complete()
	var sorted classification
	sorted.redefine("machine_id", before.MachineID, after.MachineID)
	sorted.redefine("name", before.Name, after.Name)
	sorted.redefine("title", before.Title, after.Title)
	sorted.redefine("nature", string(before.Nature), string(after.Nature))
	sorted.redefine("category", string(before.Category), string(after.Category))
	sorted.redefine("origin", string(before.Origin), string(after.Origin))
	sorted.redefine("compose_project", before.ComposeProject, after.ComposeProject)
	sorted.redefine("provides", providedNames(before.Provides), providedNames(after.Provides))
	sorted.redefine("environment_id", before.EnvironmentID, after.EnvironmentID)
	sorted.redefine("first_start", FirstStartSummary(before.FirstStart), FirstStartSummary(after.FirstStart))
	sorted.units(before.Units, after.Units)
	sorted.variables(before.Variables, after.Variables)
	return sorted.safe, sorted.redefines
}

// classification accumule les différences, dans l'ordre du corps de l'API.
type classification struct {
	safe      []Field
	redefines []Field
}

func (c *classification) redefine(name, before, after string) {
	if before != after {
		c.redefines = append(c.redefines, Field{Name: name, Before: before, After: after})
	}
}

func (c *classification) keep(name, before, after string) {
	if before != after {
		c.safe = append(c.safe, Field{Name: name, Before: before, After: after})
	}
}

// units apparie les unités par identifiant : c'est ce que l'édition garde
// (keptUnits). Une unité sans identifiant, ou d'un identifiant inconnu, est
// ajoutée.
func (c *classification) units(before, after []UnitDefinition) {
	beforeByID := make(map[string]UnitDefinition, len(before))
	for _, unit := range before {
		beforeByID[unit.ID] = unit
	}
	var keptBefore, keptAfter []string
	for _, unit := range after {
		previous, kept := beforeByID[unit.ID]
		if unit.ID == "" || !kept {
			c.wholeUnit(UnitDefinition{Name: unit.Name}, unit)
			continue
		}
		keptAfter = append(keptAfter, unit.ID)
		c.unit(previous, unit)
	}
	for _, unit := range before {
		if !slices.ContainsFunc(after, func(candidate UnitDefinition) bool { return candidate.ID == unit.ID }) {
			c.wholeUnit(unit, UnitDefinition{Name: unit.Name})
			continue
		}
		keptBefore = append(keptBefore, unit.ID)
	}
	// La position d'une unité est stockée : l'ordre compte.
	if !slices.Equal(keptBefore, keptAfter) {
		c.redefine("units", unitNames(keptBefore, before), unitNames(keptAfter, after))
	}
}

// unit classe une unité gardée. La version et l'empreinte ne sont sûres que
// pour une image dont le registre et le dépôt restent, jugés par
// registry.Parse : une unité binaire n'a pas d'image, une autre version de
// son binaire change ce qui s'exécute.
func (c *classification) unit(before, after UnitDefinition) {
	prefix := "units[" + after.Name + "]."
	c.redefine(prefix+"name", before.Name, after.Name)
	c.redefine(prefix+"kind", string(before.Kind), string(after.Kind))
	declared, err := registry.Parse(before.Image)
	sameImage := err == nil && before.Kind == UnitContainer && after.Kind == UnitContainer && sameRepository(after.Image, declared)
	if sameImage {
		c.keep(prefix+"image", before.Image, after.Image)
		c.keep(prefix+"version", before.Version, after.Version)
		c.keep(prefix+"digest", before.Digest, after.Digest)
	} else {
		c.redefine(prefix+"image", before.Image, after.Image)
		c.redefine(prefix+"version", before.Version, after.Version)
		c.redefine(prefix+"digest", before.Digest, after.Digest)
	}
	c.redefine(prefix+"container_name", before.ContainerName, after.ContainerName)
	c.redefine(prefix+"systemd_unit", before.SystemdUnit, after.SystemdUnit)
	c.redefine(prefix+"ports", strings.Join(before.Ports, ", "), strings.Join(after.Ports, ", "))
	c.redefine(prefix+"data_mounts", DataMountsSummary(before.DataMounts), DataMountsSummary(after.DataMounts))
	c.redefine(prefix+"command", strings.Join(before.Command, " "), strings.Join(after.Command, " "))
	c.redefine(prefix+"entrypoint", strings.Join(before.Entrypoint, " "), strings.Join(after.Entrypoint, " "))
	c.redefine(prefix+"memory_limit_mb", memorySummary(before.MemoryLimitMB), memorySummary(after.MemoryLimitMB))
	c.redefine(prefix+"env", EnvSummary(before.Env), EnvSummary(after.Env))
	c.keep(prefix+"env_help", HelpSummary(before.EnvHelp), HelpSummary(after.EnvHelp))
	c.redefine(prefix+"expose", strings.Join(before.Expose, ", "), strings.Join(after.Expose, ", "))
	c.redefine(prefix+"depends_on", strings.Join(before.DependsOn, ", "), strings.Join(after.DependsOn, ", "))
	c.redefine(prefix+"health", HealthSummary(before.Health), HealthSummary(after.Health))
	c.redefine(prefix+"join_proxy", strconv.FormatBool(before.JoinProxy), strconv.FormatBool(after.JoinProxy))
	c.redefine(prefix+"files", FilesSummary(before.Files), FilesSummary(after.Files))
	c.redefine(prefix+"conf_dir", before.ConfDir, after.ConfDir)
	c.redefine(prefix+"update_policy", string(before.UpdatePolicy), string(after.UpdatePolicy))
	c.redefine(prefix+"pre_deploy", CommandsSummary(before.PreDeploy), CommandsSummary(after.PreDeploy))
	c.redefine(prefix+"migrates_on_start", strconv.FormatBool(before.MigratesOnStart), strconv.FormatBool(after.MigratesOnStart))
}

// wholeUnit classe une unité ajoutée ou retirée contre une unité vide : une
// ligne rouge par champ, comme pour une unité gardée, et une ligne par clé
// d'environnement. Un résumé en une valeur cacherait ce que l'unité exécute
// (S-6).
func (c *classification) wholeUnit(before, after UnitDefinition) {
	beforeEnv, afterEnv := before.Env, after.Env
	before.Env, after.Env = nil, nil
	c.unit(before, after)
	prefix := "units[" + after.Name + "].env["
	for _, key := range slices.Sorted(maps.Keys(mergeKeys(beforeEnv, afterEnv))) {
		c.redefine(prefix+key+"]", beforeEnv[key], afterEnv[key])
	}
}

func mergeKeys(first, second map[string]string) map[string]string {
	keys := make(map[string]string, len(first)+len(second))
	maps.Copy(keys, first)
	maps.Copy(keys, second)
	return keys
}

// variables classe les variables secrètes : leurs noms et ce qu'on sait
// d'elles sont sûrs, un alias ajouté ou changé redéfinit, puisqu'il fait
// écrire la valeur sous un autre nom. Une variable retirée emporte ses alias
// sans rien redéfinir : retirer un nom est sûr (R-D3-11). Une variable qui
// devient tirée, ou qui naît tirée, redéfinit : le serveur écrira une valeur
// que personne n'a saisie ; un nom à saisir reste sûr (R-GESTE-5).
func (c *classification) variables(before, after []Variable) {
	c.keep("variables", VariablesSummary(before), VariablesSummary(after))
	beforeByName := make(map[string]Variable, len(before))
	for _, variable := range before {
		beforeByName[variable.Name] = variable
	}
	for _, variable := range after {
		previous, existed := beforeByName[variable.Name]
		c.redefine("variables["+variable.Name+"].aliases", aliasesOf(previous), aliasesOf(variable))
		if variable.Birth == BirthGenerated && (!existed || previous.Birth != BirthGenerated) {
			c.redefine("variables["+variable.Name+"].birth", string(previous.Birth), string(variable.Birth))
		}
	}
}

// EnvSummary dit les variables triées, « NOM=valeur ».
func EnvSummary(env map[string]string) string {
	pairs := make([]string, 0, len(env))
	for _, key := range slices.Sorted(maps.Keys(env)) {
		pairs = append(pairs, key+"="+env[key])
	}
	return strings.Join(pairs, ", ")
}

// HelpSummary dit les aides triées, « NOM: aide ».
func HelpSummary(help map[string]string) string {
	lines := make([]string, 0, len(help))
	for _, key := range slices.Sorted(maps.Keys(help)) {
		lines = append(lines, key+": "+help[key])
	}
	return strings.Join(lines, ", ")
}

// VariablesSummary dit les variables secrètes, chacune par son nom puis ce
// qu'on sait d'elle ; jamais une valeur, la déclaration n'en a pas.
func VariablesSummary(variables []Variable) string {
	described := make([]string, 0, len(variables))
	for _, variable := range variables {
		facts := []string{string(variable.Birth)}
		if variable.Birth == BirthGenerated {
			facts = append(facts, string(variable.Generator)+" "+strconv.Itoa(variable.Length))
		}
		if variable.Required {
			facts = append(facts, "required")
		}
		if variable.Source != SourceOperator {
			facts = append(facts, string(variable.Source))
		}
		if variable.Help != "" {
			facts = append(facts, strconv.Quote(variable.Help))
		}
		described = append(described, variable.Name+" ("+strings.Join(facts, ", ")+")")
	}
	return strings.Join(described, ", ")
}

// VariableAliasesSummary dit les alias des variables secrètes, « NOM: alias
// alias », pour celles qui en ont : VariablesSummary ne les dit pas.
func VariableAliasesSummary(variables []Variable) string {
	described := []string{}
	for _, variable := range variables {
		if len(variable.Aliases) > 0 {
			described = append(described, variable.Name+": "+aliasesOf(variable))
		}
	}
	return strings.Join(described, ", ")
}

func aliasesOf(variable Variable) string {
	return strings.Join(variable.Aliases, " ")
}

// DataMountsSummary dit les dossiers, « nom:chemin » ; le Dir, que
// l'annuaire pose, n'est pas ce que la déclaration demande. Le plan
// d'apply le dit de même.
func DataMountsSummary(mounts []DataMount) string {
	pairs := make([]string, 0, len(mounts))
	for _, mount := range mounts {
		pairs = append(pairs, mount.Name+":"+mount.Path)
	}
	return strings.Join(pairs, ", ")
}

// FilesSummary dit les fichiers déclarés d'une unité en une valeur : chacun
// par son nom, son chemin et l'empreinte de son contenu, jamais le contenu.
func FilesSummary(files []FileDefinition) string {
	entries := make([]string, 0, len(files))
	for _, file := range files {
		entries = append(entries, file.Name+":"+file.Path+"@"+file.SHA256)
	}
	return strings.Join(entries, ", ")
}

// memorySummary : vide pour aucune limite.
func memorySummary(megabytes int) string {
	if megabytes == 0 {
		return ""
	}
	return strconv.Itoa(megabytes)
}

// HealthSummary dit le contrôle de santé en une valeur : le test, puis
// intervalle, délai, essais et démarrage.
func HealthSummary(health *agentwire.ComposeHealth) string {
	if health == nil {
		return ""
	}
	return fmt.Sprintf("%s (%ds, %ds, %d, %ds)", strings.Join(health.Test, " "),
		health.IntervalSeconds, health.TimeoutSeconds, health.Retries, health.StartPeriodSeconds)
}

func unitNames(ids []string, units []UnitDefinition) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		index := slices.IndexFunc(units, func(unit UnitDefinition) bool { return unit.ID == id })
		names = append(names, units[index].Name)
	}
	return strings.Join(names, ", ")
}

// providedNames dit les fournitures triées : seul l'ensemble compte, et une
// valeur inconnue s'y voit aussi.
func providedNames(provided []Capability) string {
	names := make([]string, 0, len(provided))
	for _, capability := range provided {
		names = append(names, string(capability))
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ", ")
}

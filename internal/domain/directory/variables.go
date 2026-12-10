package directory

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/kit/secretdraw"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les variables secrètes d'un service (D3 §5) : le serveur en garde le nom
// et ce qu'on sait de lui, jamais la valeur (R-D3-1, R-SEC-1). Le nom suit le
// motif des clés d'env (agentwire.IsComposeEnvKey), une seule définition.

// Birth dit comment une variable naît : saisie par une personne, ou tirée
// par l'agent sur la machine (R-D3-3).
type Birth string

const (
	BirthTyped     Birth = "typed"
	BirthGenerated Birth = "generated"
)

// Generator : l'alphabet d'une variable tirée.
type Generator string

const (
	GeneratorPassword  Generator = agentwire.GeneratorPassword
	GeneratorHex       Generator = agentwire.GeneratorHex
	GeneratorBase64URL Generator = agentwire.GeneratorBase64URL
)

// VariableSource : qui a déclaré la variable, une personne ou un modèle (D6).
type VariableSource string

const (
	SourceOperator VariableSource = "operator"
	SourceModel    VariableSource = "model"
)

const (
	MaxVariables          = 64
	MaxVariableHelpLength = 200
)

// Variable est une variable secrète déclarée : un nom, sans valeur. Les
// noms JSON sont ceux du corps de l'API et de l'instantané d'une version.
type Variable struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
	Birth    Birth  `json:"birth"`
	// Generator et Length : seulement pour une variable tirée.
	Generator Generator `json:"generator"`
	Length    int       `json:"length"`
	// Aliases : les autres noms sous lesquels la même valeur s'écrit
	// (DB_PASSWORD et POSTGRES_PASSWORD).
	Aliases []string       `json:"aliases"`
	Source  VariableSource `json:"source"`
	Help    string         `json:"help"`
}

// ServiceVariable est une ligne de service_variables : une variable
// déclarée, ou un nom vu sur la machine et non déclaré (Declared faux), avec
// ce que l'agent a vu au dernier relevé. Seen faux : il n'a encore rien dit.
type ServiceVariable struct {
	Variable
	Declared bool
	Seen     bool
	Present  bool
	SeenAt   time.Time
}

// VariableState est l'état d'une variable que l'API rend et que l'écran
// traduit (« variables.<état> »).
type VariableState string

const (
	VariableSet               VariableState = "set"
	VariableMissing           VariableState = "missing"
	VariableGeneratedAtDeploy VariableState = "generated_at_deploy"
	VariableUndeclared        VariableState = "undeclared"
)

// AllVariableStates liste les états, pour les gardes des catalogues.
var AllVariableStates = []VariableState{VariableSet, VariableMissing, VariableGeneratedAtDeploy, VariableUndeclared}

// State dit l'état d'une variable. « Posée » ne se lit que dans le relevé
// de l'agent : le serveur n'a jamais vu le .env. Une variable tirée qui
// manque naîtra au prochain déploiement ; une saisie qui n'a pas encore été
// vue manque.
func (v ServiceVariable) State() VariableState {
	switch {
	case !v.Declared:
		return VariableUndeclared
	case v.Present:
		return VariableSet
	case v.Birth == BirthGenerated:
		return VariableGeneratedAtDeploy
	}
	return VariableMissing
}

// IsMissingRequired : une variable obligatoire qui manque et ne se tire pas
// (G1 R-G1-11, genre variable_missing).
func (v ServiceVariable) IsMissingRequired() bool {
	return v.Required && v.State() == VariableMissing
}

// DeclaredVariables rend les variables déclarées, sans ce que l'agent a vu.
func DeclaredVariables(rows []ServiceVariable) []Variable {
	declared := []Variable{}
	for _, row := range rows {
		if row.Declared {
			declared = append(declared, row.Variable.clone())
		}
	}
	return declared
}

// RowsAfterDeclaration rend les lignes d'un service après une déclaration :
// les déclarées, avec ce que l'agent avait vu d'un nom gardé ; une variable
// retirée encore vue sur la machine reste, non déclarée (sa valeur reste dans
// le .env, D3 §3) ; les noms vus non déclarés restent.
func RowsAfterDeclaration(previous []ServiceVariable, declared []ServiceVariable) []ServiceVariable {
	before := map[string]ServiceVariable{}
	for _, row := range previous {
		before[row.Name] = row
	}
	rows := make([]ServiceVariable, 0, len(declared)+len(previous))
	for _, row := range declared {
		row.Seen, row.Present, row.SeenAt = before[row.Name].Seen, before[row.Name].Present, before[row.Name].SeenAt
		rows = append(rows, row)
	}
	for _, row := range previous {
		if row.Declared && !row.Present {
			continue
		}
		rows = append(rows, undeclaredRow(row.Name, row.Present, row.SeenAt))
	}
	return bounded(rows)
}

// RowsAfterReport rend les lignes d'un service après le rapport d'un
// déploiement qui a vu ces noms dans le .env (D3 §5) : chaque déclarée
// posée ou non, les noms vus et non déclarés, et seulement eux.
func RowsAfterReport(previous []ServiceVariable, seen []string, at time.Time) []ServiceVariable {
	rows := make([]ServiceVariable, 0, len(previous)+len(seen))
	for _, row := range previous {
		if row.Declared {
			row.Seen, row.Present, row.SeenAt = true, slices.Contains(seen, row.Name), at
			rows = append(rows, row)
		}
	}
	for _, name := range seen {
		rows = append(rows, undeclaredRow(name, true, at))
	}
	return bounded(rows)
}

func undeclaredRow(name string, present bool, seenAt time.Time) ServiceVariable {
	return ServiceVariable{
		Variable: Variable{Name: name, Birth: BirthTyped, Aliases: []string{}, Source: SourceOperator},
		Seen:     true, Present: present, SeenAt: seenAt,
	}
}

// bounded garde les déclarées, puis les noms non déclarés au motif d'un nom,
// par nom, une fois, ni déclarés ni alias d'une déclarée, jusqu'à
// MaxVariables lignes : un .env de 128 noms n'évince jamais une déclarée.
func bounded(rows []ServiceVariable) []ServiceVariable {
	taken := map[string]bool{}
	var kept, undeclared []ServiceVariable
	for _, row := range rows {
		if row.Declared {
			taken[row.Name] = true
			for _, alias := range row.Aliases {
				taken[alias] = true
			}
			kept = append(kept, row)
		} else {
			undeclared = append(undeclared, row)
		}
	}
	slices.SortFunc(undeclared, func(a, b ServiceVariable) int { return strings.Compare(a.Name, b.Name) })
	for _, row := range undeclared {
		if len(kept) >= MaxVariables {
			break
		}
		if taken[row.Name] || !agentwire.IsComposeEnvKey(row.Name) {
			continue
		}
		taken[row.Name] = true
		kept = append(kept, row)
	}
	return kept
}

// declaredRows : les lignes qu'une déclaration écrit ; le store garde ce
// que l'agent a vu d'un nom gardé.
func declaredRows(variables []Variable) []ServiceVariable {
	rows := make([]ServiceVariable, 0, len(variables))
	for _, variable := range variables {
		rows = append(rows, ServiceVariable{Variable: variable.clone(), Declared: true})
	}
	return rows
}

// KeepingSourcesOf rend wanted dont les noms déjà déclarés gardent leur
// source : un fichier ne la porte pas, il ne doit pas la réécrire.
func KeepingSourcesOf(declared, wanted []Variable) []Variable {
	sources := map[string]VariableSource{}
	for _, variable := range declared {
		sources[variable.Name] = variable.Source
	}
	kept := slices.Clone(wanted)
	for position, variable := range kept {
		if source, found := sources[variable.Name]; found {
			kept[position].Source = source
		}
	}
	return kept
}

func (v Variable) complete() Variable {
	v.Name = strings.TrimSpace(v.Name)
	v.Help = strings.TrimSpace(v.Help)
	if v.Birth == "" {
		v.Birth = BirthTyped
	}
	if v.Source == "" {
		v.Source = SourceOperator
	}
	aliases := make([]string, 0, len(v.Aliases))
	for _, alias := range v.Aliases {
		aliases = append(aliases, strings.TrimSpace(alias))
	}
	v.Aliases = aliases
	return v
}

func (v Variable) clone() Variable {
	v.Aliases = slices.Clone(v.Aliases)
	if v.Aliases == nil {
		v.Aliases = []string{}
	}
	return v
}

// validateVariables juge les variables secrètes, puis la règle R-D3-6 : un
// nom qui s'écrit dans le .env (une variable ou son alias) n'est jamais une
// clé d'env d'une unité.
func (d ServiceDefinition) validateVariables() error {
	if len(d.Variables) > MaxVariables {
		return ErrVariablesInvalid
	}
	owners := map[string]bool{}
	for _, variable := range d.Variables {
		if !variable.isValid() {
			return ErrVariablesInvalid
		}
		for _, name := range append([]string{variable.Name}, variable.Aliases...) {
			// Deux valeurs sous un seul nom : le .env n'en garderait qu'une.
			if owners[name] {
				return ErrVariablesInvalid
			}
			owners[name] = true
		}
	}
	for _, unit := range d.Units {
		for key := range unit.Env {
			if owners[key] {
				return ErrVariableNameClash
			}
		}
	}
	return d.CheckFileRefs()
}

// CheckFileRefs juge les noms que les fichiers déclarés citent (D4 §5), à
// l'enregistrement et avant chaque envoi : chacun est une variable secrète
// déclarée du service, par son nom (un alias n'est pas déclaré). Une variable
// qu'un fichier cite ne se retire donc pas sans lui.
func (d ServiceDefinition) CheckFileRefs() error {
	declared := make([]string, 0, len(d.Variables))
	for _, variable := range d.Variables {
		declared = append(declared, variable.Name)
	}
	for _, unit := range d.Units {
		for _, file := range unit.Files {
			for _, name := range agentwire.FileRefs(file.Content) {
				if !slices.Contains(declared, name) {
					return ErrFileRefUnknown
				}
			}
		}
	}
	return nil
}

// isValidHelp : une aide tient sur une ligne, sans caractère de contrôle, dans
// MaxVariableHelpLength caractères. Celle d'une variable secrète et celle d'un
// réglage (env_help) se jugent par elle.
func isValidHelp(help string) bool {
	return utf8.RuneCountInString(help) <= MaxVariableHelpLength && !untrusted.HasControl(help)
}

func (v Variable) isValid() bool {
	if !agentwire.IsComposeEnvKey(v.Name) || len(v.Aliases) > agentwire.MaxGeneratedAliases {
		return false
	}
	for _, alias := range v.Aliases {
		if !agentwire.IsComposeEnvKey(alias) {
			return false
		}
	}
	if v.Source != SourceOperator && v.Source != SourceModel {
		return false
	}
	if !isValidHelp(v.Help) {
		return false
	}
	switch v.Birth {
	case BirthTyped:
		return v.Generator == "" && v.Length == 0
	case BirthGenerated:
		return secretdraw.IsGenerator(string(v.Generator)) && secretdraw.IsLength(v.Length)
	}
	return false
}

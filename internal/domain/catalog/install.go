package catalog

import (
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Les refus d'une installation du catalogue (catalog.install).
var (
	// ErrSecretRequired : un secret saisi dont le modèle a besoin manque ou
	// est vide (R-D6-14).
	ErrSecretRequired = refusal.Invalid("catalog.secret_required", "a typed secret the model needs is missing or empty")
	// ErrSecretUnknown : une valeur pour un nom que le modèle ne déclare pas à
	// saisir, ou pour un secret qui se tire sur la machine.
	ErrSecretUnknown = refusal.Invalid("catalog.secret_unknown", "a value is given for a name the model does not ask to be typed")
	// ErrSecretInvalid : une valeur qu'un .env ne peut pas porter.
	ErrSecretInvalid = refusal.Invalid("catalog.secret_invalid", "a typed secret holds a value the .env cannot carry")
	// ErrSecretByToken : un jeton ne porte aucun secret, et n'installe pas un
	// modèle qui en exige un (R-SEC-4).
	ErrSecretByToken = refusal.Invalid("catalog.token_secret_forbidden", "a token never carries a secret, and installs no model that asks for one")
	// ErrModelChanged : le modèle n'a plus l'empreinte que la personne ou la
	// demande a vue (D6 §6).
	ErrModelChanged = refusal.Conflict("catalog.model_changed", "the model changed since it was seen")
	// ErrInfraByToken : un outil d'infra ne s'installe que dans « socle », hors
	// de portée de tout jeton (R-D6-11, R-GESTE-6).
	ErrInfraByToken = refusal.Invalid("catalog.infra_closed_to_tokens", "an infrastructure model is installed in the base project, out of reach of any token")
)

// IsInfra : le modèle est un outil d'infra, rangé dans « socle » (R-D6-7).
func (m Model) IsInfra() bool {
	return directory.Nature(m.Nature) == directory.NatureInfra
}

// Ref dit d'où viendra le service installé : le nom, la version et
// l'empreinte de cette ligne.
func (m Model) Ref() directory.ModelRef {
	return directory.ModelRef{Name: m.Name, Version: m.Version, Digest: m.Digest}
}

// PlaceFor range le service d'un modèle : le projet qui porte son nom par
// défaut, l'environnement qu'on tape ou « production » ; un outil d'infra va
// au « socle », quels que soient les deux champs (R-D6-7).
func (m Model) PlaceFor(projects []directory.Project, projectName, environmentName string) directory.Placement {
	if m.IsInfra() {
		return directory.PlaceIn(projects, directory.BaseProjectName, "")
	}
	if strings.TrimSpace(projectName) == "" {
		projectName = m.Name
	}
	return directory.PlaceIn(projects, projectName, environmentName)
}

// Secrets sépare les variables d'un modèle : celles que la machine tire (leurs
// noms) et celles qu'on saisit.
type Secrets struct {
	Drawn []string
	Typed []directory.Variable
}

// SecretsOf lit les variables d'un modèle dans l'ordre où il les déclare.
func SecretsOf(variables []directory.Variable) Secrets {
	var secrets Secrets
	for _, variable := range variables {
		if variable.Birth == directory.BirthGenerated {
			secrets.Drawn = append(secrets.Drawn, variable.Name)
		} else {
			secrets.Typed = append(secrets.Typed, variable)
		}
	}
	return secrets
}

// AsksATypedSecret : le modèle exige un secret saisi (R-D6-14 a).
func (s Secrets) AsksATypedSecret() bool {
	return slices.ContainsFunc(s.Typed, func(variable directory.Variable) bool { return variable.Required })
}

// Judge juge ce que la personne a saisi : chaque nom est un secret du modèle à
// saisir, chaque valeur tient dans un .env, et chaque secret requis est là,
// non vide. Il ne garde rien : la valeur part au « Déployer », sous l'ordre.
func (s Secrets) Judge(given map[string]string) error {
	for name, value := range given {
		if !slices.ContainsFunc(s.Typed, func(variable directory.Variable) bool { return variable.Name == name }) {
			return ErrSecretUnknown
		}
		if !agentwire.IsSettableValue(value) {
			return ErrSecretInvalid
		}
	}
	for _, variable := range s.Typed {
		if variable.Required && strings.TrimSpace(given[variable.Name]) == "" {
			return ErrSecretRequired
		}
	}
	return nil
}

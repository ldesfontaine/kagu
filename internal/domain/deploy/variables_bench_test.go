package deploy_test

import (
	"context"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// sendVariables déploie (ou redéploie) en posant ces valeurs.
func sendVariables(ctx context.Context, s *deploy.Service, serviceID string, variables map[string]string, redeploy bool) (action.Run, error) {
	if redeploy {
		return s.Redeploy(ctx, serviceID, variables, "", false)
	}
	return s.Deploy(ctx, serviceID, variables, "", false)
}

// declaredVariable décrit une variable de la déclaration : obligatoire ou
// non, tirée ou saisie, et ce que l'agent en a vu au dernier relevé (nil :
// rien dit).
type declaredVariable struct {
	name      string
	required  bool
	generated bool
	present   *bool
}

// withVariables pose les variables déclarées sur le service.
func withVariables(service directory.Service, variables ...declaredVariable) (directory.Service, bool) {
	for _, variable := range variables {
		declared := directory.Variable{Name: variable.name, Required: variable.required, Birth: directory.BirthTyped}
		if variable.generated {
			declared.Birth, declared.Generator, declared.Length = directory.BirthGenerated, directory.GeneratorPassword, 32
		}
		service.Variables = append(service.Variables, directory.ServiceVariable{
			Variable: declared,
			Declared: true, Present: variable.present != nil && *variable.present,
		})
	}
	return service, true
}

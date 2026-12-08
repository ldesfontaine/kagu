package deploy_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// revertBench est le banc des versions (releaseBench), avec de quoi faire
// rapporter des empreintes et changer la déclaration entre deux versions.
type revertBench struct {
	*releaseBench
}

func newRevertBench(t *testing.T) *revertBench {
	t.Helper()
	return &revertBench{newReleaseBench(t, releaseOptions{})}
}

// revertDigest : une empreinte d'image bien formée, une lettre répétée.
func revertDigest(letter string) string {
	return "sha256:" + strings.Repeat(letter, 64)
}

// reportWithDigests fait parler l'agent : le résultat d'un run et
// l'empreinte tirée de chaque unité.
func (b *revertBench) reportWithDigests(t *testing.T, runID string, state agentwire.ActionState, reason string, digests agentwire.ImageDigests) {
	t.Helper()
	reportRun(t, b.actions, releaseMachineID, runID, state, reason, digests)
}

// deployedWith : le premier « Déployer », réussi, avec ces empreintes. Le
// service a sa version 1, active.
func (b *revertBench) deployedWith(t *testing.T, service directory.Service, digests agentwire.ImageDigests) action.Run {
	t.Helper()
	run, err := b.deployer.Deploy(operator(), service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.reportWithDigests(t, run.ID, agentwire.ActionSucceeded, "", digests)
	return run
}

// redeployedWith : un « Redéployer » dont l'agent rapporte ce résultat.
func (b *revertBench) redeployedWith(t *testing.T, service directory.Service, state agentwire.ActionState, reason string, digests agentwire.ImageDigests) action.Run {
	t.Helper()
	run, err := b.deployer.Redeploy(operator(), service.ID, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.reportWithDigests(t, run.ID, state, reason, digests)
	return run
}

// changeUnits change la déclaration sans la déployer : app passe en 30.0.1
// avec un port de plus, une unité cache arrive ; db reste. C'est ce que le
// retour doit défaire.
func (b *revertBench) changeUnits(t *testing.T, service directory.Service) {
	t.Helper()
	definition := b.declaration(t, service.ID).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Version = "30.0.1"
			definition.Units[index].Ports = append(definition.Units[index].Ports, "8443:443")
		}
	}
	definition.Units = append(definition.Units, directory.UnitDefinition{Name: "cache", Image: "redis", Version: "7.2"})
	b.update(t, service.ID, definition)
}

// removeUnit retire une unité de la déclaration, sans déployer.
func (b *revertBench) removeUnit(t *testing.T, service directory.Service, name string) {
	t.Helper()
	definition := b.declaration(t, service.ID).Definition()
	var kept []directory.UnitDefinition
	for _, unit := range definition.Units {
		if unit.Name != name {
			kept = append(kept, unit)
		}
	}
	definition.Units = kept
	b.update(t, service.ID, definition)
}

func (b *revertBench) update(t *testing.T, serviceID string, definition directory.ServiceDefinition) {
	t.Helper()
	if _, err := b.directory.UpdateService(operator(), serviceID, definition); err != nil {
		t.Fatal(err)
	}
}

// declaration relit le service dans la base.
func (b *revertBench) declaration(t *testing.T, serviceID string) directory.Service {
	t.Helper()
	found, err := b.db.GetDeclaredService(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// revertDefinition : la déclaration éditable, en JSON pour la comparer d'un
// bloc.
func revertDefinition(t *testing.T, service directory.Service) string {
	t.Helper()
	encoded, err := json.Marshal(service.Definition())
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// revertUnitsWithoutIDs : les unités de la déclaration, sans leur
// identifiant (une unité retirée puis rendue n'a plus le même), en JSON.
func revertUnitsWithoutIDs(t *testing.T, service directory.Service) string {
	t.Helper()
	units := service.Definition().Units
	for index := range units {
		units[index].ID = ""
	}
	encoded, err := json.Marshal(units)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// revert revient à la version de ce rang, comme l'opérateur.
func (b *revertBench) revert(t *testing.T, serviceID string, number int) (action.Run, error) {
	t.Helper()
	return b.deployer.Revert(operator(), serviceID, number)
}

// releases rend les versions du service, la plus récente d'abord.
func (b *revertBench) releases(t *testing.T, serviceID string) []deploy.Release {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	return releases
}

// serviceRuns rend les runs qui visent ce service, le plus récent d'abord.
func (b *revertBench) serviceRuns(t *testing.T, serviceID string) []action.Run {
	t.Helper()
	all, err := b.db.ListActionRuns(context.Background(), action.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var found []action.Run
	for _, run := range all {
		if run.ServiceID == serviceID {
			found = append(found, run)
		}
	}
	return found
}

// revertParamsOf lit ce que porte un ordre de déploiement.
func revertParamsOf(t *testing.T, run action.Run) agentwire.DockerParams {
	t.Helper()
	var params agentwire.DockerParams
	if err := json.Unmarshal(run.Params, &params); err != nil {
		t.Fatalf("params of %s: %v", run.ID, err)
	}
	return params
}

// lastOrderCarriesASecret dit si le dernier ordre parti vers l'agent porte
// un secret (le .env) dans son corps signé.
func (b *revertBench) lastOrderCarriesASecret(t *testing.T) bool {
	t.Helper()
	var last *agentwire.SignedOrder
	for _, command := range b.pusher.sent {
		if command.Order != nil {
			last = command.Order
		}
	}
	if last == nil {
		t.Fatal("no order was pushed")
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(last.Body, &body); err != nil {
		t.Fatalf("order body: %v", err)
	}
	secret, found := body["secret"]
	return found && len(secret) > 0 && string(secret) != "null"
}

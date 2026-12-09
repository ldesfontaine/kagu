package server

import (
	"context"
	"fmt"
	"net/http"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
)

// e2eRollbackScenePath est la route du seul serveur de parcours qui rend
// web-1 libre avant web/e2e/retour-de-version.spec.ts. Le parcours clique
// chaque bouton de la première fiche de service, agora depuis qu'elle ouvre
// « À traiter » : son « Arrêter » part vers web-1, dont l'agent ignore les
// ordres, et l'horloge figée ne le fait jamais expirer. Le service reste
// occupé, « Passer à » grisé.
const e2eRollbackScenePath = "/__e2e/rollback-scene"

// e2eWithRollbackScene rend le serveur du parcours, la route de la scène en
// tête : « settle » fait expirer chaque ordre encore ouvert de web-1, comme
// son not_after le ferait si l'heure avançait.
func e2eWithRollbackScene(ts *testServer, next http.Handler) http.Handler {
	return e2eSceneRoute(e2eRollbackScenePath, func(ctx context.Context, name string) error {
		if name != "settle" {
			return fmt.Errorf("unknown scene %q", name)
		}
		return e2eExpireOpenRuns(ctx, ts, e2eWebID)
	}, next)
}

func e2eExpireOpenRuns(ctx context.Context, ts *testServer, machineID string) error {
	runs, err := ts.db.ListActionRuns(ctx, action.Query{MachineID: machineID, Limit: 1000})
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.State != action.StateQueued && run.State != action.StateSent {
			continue
		}
		if err := ts.db.SetRunState(ctx, run.ID, action.StateExpired, "", testNow); err != nil {
			return err
		}
	}
	return nil
}

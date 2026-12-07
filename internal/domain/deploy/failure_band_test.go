package deploy_test

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// R-D2-11 : la bande d'un déploiement raté se juge au serveur, de la vie du
// service et de ses versions ; l'écran la lit.
func TestR_D2_11_TheServerSaysTheFailureBand(t *testing.T) {
	failed := deploy.Release{Number: 2, State: deploy.ReleaseFailed}
	active := deploy.Release{Number: 1, State: deploy.ReleaseActive}
	cases := []struct {
		name     string
		life     directory.Life
		releases []deploy.Release
		want     deploy.FailureBand
	}{
		{"revenu à la version d'avant", directory.LifeRolledBack, []deploy.Release{failed, active}, deploy.FailureBandRolledBack},
		{"premier déploiement en échec", directory.LifeFailed, []deploy.Release{{Number: 1, State: deploy.ReleaseFailed}}, deploy.FailureBandFirstFailed},
		{"le retour a échoué aussi", directory.LifeFailed, []deploy.Release{failed, active}, deploy.FailureBandFailed},
		{"rien n'a raté", directory.LifeRunning, []deploy.Release{{Number: 2, State: deploy.ReleaseActive}, {Number: 1, State: deploy.ReleaseSuperseded}}, deploy.FailureBandNone},
		{"refus avant écriture", directory.LifeFailed, []deploy.Release{{Number: 1, State: deploy.ReleaseRefused}}, deploy.FailureBandNone},
		{"redéployé depuis, et il tourne", directory.LifeRunning, []deploy.Release{failed, active}, deploy.FailureBandNone},
		{"aucune version", directory.LifeFailed, nil, deploy.FailureBandNone},
	}
	for _, c := range cases {
		if got := deploy.FailureBandOf(c.life, c.releases); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

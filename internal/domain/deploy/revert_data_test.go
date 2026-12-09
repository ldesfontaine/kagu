package deploy

import (
	"errors"
	"testing"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

// R-VIE-10 : la version qui a remplacé une autre est la première, plus
// récente, qui a pris sa place. Une version en échec ou refusée ne l'a pas
// remplacée : la précédente tournait encore, et ses données ne sont pas celles
// d'avant un déploiement qui n'a rien changé.
func TestR_VIE_10_AFailedReleaseDidNotReplaceTheOneBeforeIt(t *testing.T) {
	releases := []Release{ // le rang le plus haut d'abord
		{Number: 5, State: ReleaseActive},
		{Number: 4, State: ReleaseSuperseded},
		{Number: 3, State: ReleaseFailed},
		{Number: 2, State: ReleaseRefused},
		{Number: 1, State: ReleaseSuperseded},
	}
	for number, want := range map[int]int{1: 4, 4: 5} {
		got, found := ReplacedBy(releases, number)
		if !found || got.Number != want {
			t.Errorf("la version %d est remplacée par la %d, pas par la %d (%v)", number, want, got.Number, found)
		}
	}
	if got, found := ReplacedBy(releases, 5); found {
		t.Errorf("la dernière version n'est remplacée par aucune : %+v", got)
	}
	if got, found := ReplacedBy(releases[:3], 4); !found || got.Number != 5 {
		t.Errorf("une version qui attend une décision remplace aussi : %+v %v", got, found)
	}
}

// Un service qui tourne, ou a tourné, s'arrête avant la restauration ; un
// service arrêté n'a rien à arrêter ; un service qui n'est pas déployé refuse
// avec la raison de l'arrêt.
func TestR_VIE_10_OnlyARunningServiceIsStoppedBeforeTheRestore(t *testing.T) {
	for _, life := range []directory.Life{directory.LifeRunning, directory.LifeFailed, directory.LifeRolledBack, directory.LifeAwaitingDecision} {
		if stops, err := stopsBeforeRestore(life); !stops || err != nil {
			t.Errorf("%s : %v %v", life, stops, err)
		}
	}
	if stops, err := stopsBeforeRestore(directory.LifeStopped); stops || err != nil {
		t.Errorf("stopped : %v %v", stops, err)
	}
	for _, life := range []directory.Life{directory.LifeDeclared, directory.LifeRemoved} {
		if _, err := stopsBeforeRestore(life); !errors.Is(err, ErrNotRunning) {
			t.Errorf("%s : %v, il faut le refus de l'arrêt", life, err)
		}
	}
}

// L'écran dit ce que le maillon en échec a laissé : rien changé si l'arrêt a
// échoué, le service arrêté sans instantané si la sûreté a échoué, l'instantané
// gardé pour les données ou la version, la phrase de la restauration en place
// pour la santé. Une chaîne qui va, ou finie, ne dit rien.
func TestR_VIE_10_TheScreenSaysWhatTheFailedLinkLeftBehind(t *testing.T) {
	done := func(keys ...step.Key) []action.LinkStep {
		var steps []action.LinkStep
		for _, key := range keys {
			steps = append(steps, action.LinkStep{Key: key, State: step.StateDone})
		}
		return steps
	}
	failedAt := func(before []step.Key, failed step.Key) []action.LinkStep {
		return append(done(before...), action.LinkStep{Key: failed, State: step.StateFailed})
	}
	for name, test := range map[string]struct {
		steps []action.LinkStep
		want  string
	}{
		"going":           {done(step.RestoreStop, step.RestoreSafety), ""},
		"finished":        {done(step.RestoreStop, step.RestoreSafety, step.RestoreData, step.DeployFiles, step.RestoreHealth), ""},
		"stop":            {failedAt(nil, step.RestoreStop), RevertNoteNothingChanged},
		"safety":          {failedAt([]step.Key{step.RestoreStop}, step.RestoreSafety), RevertNoteStopped},
		"data":            {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety}, step.RestoreData), RevertNoteSafetyKept},
		"version":         {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData}, step.DeployFiles), RevertNoteSafetyKept},
		"health":          {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData, step.DeployFiles}, step.RestoreHealth), restic.RestoreUnhealthyNote},
		"already stopped": {failedAt(nil, step.RestoreSafety), RevertNoteStopped},
	} {
		if got := RevertNoteOf(test.steps); got != test.want {
			t.Errorf("%s : %q, il faut %q", name, got, test.want)
		}
	}
}

package restic

import (
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

func okPart(kind, name, snapshot string) PartResult {
	return PartResult{Kind: kind, Name: name, State: agentwire.ResticPartOK, SnapshotID: snapshot}
}

// Le dernier passage RÉUSSI se restaure à condition que chaque partie réussie
// dise son instantané : un passage d'avant ce champ ne se restaure pas à moitié.
func TestLastRestorablePass_NeedsEveryOkPartToNameItsSnapshot(t *testing.T) {
	id := strings.Repeat("a", 64)
	complete := RunRecord{RunID: "new", State: StateSucceeded, Parts: []PartResult{okPart("folder", "", id), okPart("database", "db", id)}}
	old := RunRecord{RunID: "old", State: StateSucceeded, Parts: []PartResult{okPart("folder", "", "")}}
	failed := RunRecord{RunID: "failed", State: StateFailed, Parts: []PartResult{okPart("folder", "", id)}}
	skipped := PartResult{Kind: "volume", Name: "ghost", State: agentwire.ResticPartSkipped}

	if got, err := lastRestorablePass([]RunRecord{failed, complete, old}); err != nil || got.RunID != "new" {
		t.Fatalf("the most recent successful pass: %+v %v", got, err)
	}
	// Une partie ignorée n'a pas d'instantané à dire.
	withSkipped := RunRecord{State: StateSucceeded, Parts: []PartResult{okPart("folder", "", id), skipped}}
	if _, err := lastRestorablePass([]RunRecord{withSkipped}); err != nil {
		t.Fatalf("a skipped part must not close the gesture: %v", err)
	}
	for name, records := range map[string][]RunRecord{
		"no history":                      nil,
		"only a failed pass":              {failed},
		"a pass from before the field":    {old},
		"a database part without its id":  {{State: StateSucceeded, Parts: []PartResult{okPart("folder", "", id), okPart("database", "db", "")}}},
		"no folder part":                  {{State: StateSucceeded, Parts: []PartResult{okPart("database", "db", id)}}},
		"the newest pass has no snapshot": {old, complete},
	} {
		if _, err := lastRestorablePass(records); err != ErrRestoreNoSnapshot {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// L'écran lit ce qui ferme chaque geste : l'essai ne dépend que des instantanés ;
// la restauration en place veut aussi un service déployé.
func TestRestoreBlockers_SayWhatClosesEachGesture(t *testing.T) {
	id := strings.Repeat("a", 64)
	records := []RunRecord{{State: StateSucceeded, Parts: []PartResult{okPart("folder", "", id)}}}
	for life, wantInPlace := range map[string]string{
		"running": "", "failed": "", "rolled_back": "", "awaiting_decision": "", "stopped": "",
		"declared": "restic.restore_not_deployed", "removed": "restic.restore_not_deployed", "": "restic.restore_not_deployed",
	} {
		trial, inPlace := restoreBlockers(records, ServiceRef{Life: life})
		if trial != "" || inPlace != wantInPlace {
			t.Errorf("life %q: trial %q, in place %q", life, trial, inPlace)
		}
	}
	trial, inPlace := restoreBlockers(nil, ServiceRef{Life: "running"})
	if trial != "restic.restore_no_snapshot" || inPlace != "restic.restore_no_snapshot" {
		t.Errorf("without a pass: %q %q", trial, inPlace)
	}
	if key, _ := refusal.KeyOf(ErrRestoreNoSnapshot); key != "restic.restore_no_snapshot" {
		t.Errorf("the key of the refusal is %q", key)
	}
}

// Un service arrêté n'a rien à arrêter ; celui qui tourne (ou a échoué) s'arrête.
func TestStopLink_OnlyARunningServiceIsStopped(t *testing.T) {
	for _, life := range []string{"running", "failed", "rolled_back", "awaiting_decision"} {
		if link, err := stopLink(ServiceRef{Life: life}); link == nil || err != nil {
			t.Errorf("%s: %v %v", life, link, err)
		}
	}
	if link, err := stopLink(ServiceRef{Life: "stopped"}); link != nil || err != nil {
		t.Errorf("stopped: %v %v", link, err)
	}
	if _, err := stopLink(ServiceRef{Life: "declared"}); err != ErrRestoreNotDeployed {
		t.Errorf("declared: %v", err)
	}
}

func TestRestoreFinished_AFailedLinkOrTheLastOneDoneEndsTheChain(t *testing.T) {
	link := func(key step.Key, state step.State) action.LinkStep { return action.LinkStep{Key: key, State: state} }
	for name, c := range map[string]struct {
		steps []action.LinkStep
		want  bool
	}{
		"nothing yet":    {nil, false},
		"stopped":        {[]action.LinkStep{link(step.RestoreStop, step.StateDone)}, false},
		"safety running": {[]action.LinkStep{link(step.RestoreStop, step.StateDone), link(step.RestoreSafety, step.StateRunning)}, false},
		"safety failed":  {[]action.LinkStep{link(step.RestoreStop, step.StateDone), link(step.RestoreSafety, step.StateFailed)}, true},
		"start running":  {[]action.LinkStep{link(step.RestoreData, step.StateDone), link(step.RestoreStart, step.StateRunning)}, false},
		"restart failed": {[]action.LinkStep{link(step.RestoreData, step.StateDone), link(step.RestoreStart, step.StateFailed)}, true},
		"restarted":      {[]action.LinkStep{link(step.RestoreData, step.StateDone), link(step.RestoreStart, step.StateDone)}, false},
		"health running": {[]action.LinkStep{link(step.RestoreStart, step.StateDone), link(step.RestoreHealth, step.StateRunning)}, false},
		"unhealthy":      {[]action.LinkStep{link(step.RestoreStart, step.StateDone), link(step.RestoreHealth, step.StateFailed)}, true},
		"healthy":        {[]action.LinkStep{link(step.RestoreStart, step.StateDone), link(step.RestoreHealth, step.StateDone)}, true},
	} {
		if got := RestoreFinished(c.steps); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// R-E3-20 : un export SQL est complet quand la dernière ligne qui dit quelque
// chose est celle que l'outil écrit en finissant. Les fins de pg_dumpall
// (postgres:16) et de mariadb-dump (mariadb:11) sont les vraies, lues en
// conteneur.
func TestIsExportComplete_ReadsTheEndTheToolWrites(t *testing.T) {
	for name, c := range map[string]struct {
		tail string
		want bool
	}{
		"pg_dumpall, fin réelle":    {"CREATE TABLE a (b int);\n--\n-- PostgreSQL database cluster dump complete\n--\n\n", true},
		"pg_dumpall, sans clôture":  {"-- PostgreSQL database cluster dump complete\n", true},
		"mariadb-dump, fin réelle":  {"/*M!100616 SET NOTE_VERBOSITY=@OLD_NOTE_VERBOSITY */;\n\n-- Dump completed on 2026-12-06 22:13:39\n", true},
		"coupé avant le marqueur":   {"INSERT INTO a VALUES (1);\n--\n", false},
		"marqueur suivi de données": {"-- PostgreSQL database cluster dump complete\nINSERT INTO a VALUES (1);\n", false},
		"marqueur partiel":          {"-- PostgreSQL database cluster dump\n--\n", false},
		"marqueur dans une valeur":  {"text -- PostgreSQL database cluster dump complete in a value\n", false},
		"vide":                      {"", false},
		"clôtures seules":           {"--\n--\n", false},
	} {
		if got := IsExportComplete(c.tail); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// restic stats ne lit que : --no-lock, aucun verrou, aucun DELETE ; sa sortie
// donne la taille de restauration.
func TestRestoreSizeSnapshot_ReadsOnlyAndParsesTheTotal(t *testing.T) {
	id := strings.Repeat("a", 64)
	command, err := RestoreSizeSnapshot("/usr/bin/restic", Repository{Path: "direct", RepositoryFile: "/s/repository", CACertFile: "/s/ca.crt", PasswordFile: "/s/pw"}, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"stats", "--no-lock", "--json", "restore-size", id} {
		if !slices.Contains(command.Args, want) {
			t.Errorf("args lack %q: %v", want, command.Args)
		}
	}
	for _, forbidden := range []string{"forget", "prune", "backup", "restore"} {
		if slices.Contains(command.Args, forbidden) {
			t.Errorf("a size reading must not run %q", forbidden)
		}
	}
	if _, err := RestoreSizeSnapshot("restic", Repository{}, id); err == nil {
		t.Error("a relative binary was accepted")
	}
	if _, err := RestoreSizeSnapshot("/usr/bin/restic", Repository{}, "latest"); err == nil {
		t.Error("latest was accepted")
	}
	if size, err := RestoreSize([]byte(`{"total_size":4096,"total_file_count":3}`)); err != nil || size != 4096 {
		t.Errorf("size %d %v", size, err)
	}
	if _, err := RestoreSize([]byte(`not json`)); err == nil {
		t.Error("a garbled output was accepted")
	}
}

// L'écran dit ce que le maillon en échec d'une restauration en place (seule,
// ou dans un retour aux données d'avant) a laissé : rien changé si l'arrêt a
// échoué, le service arrêté sans instantané si la sûreté a échoué, l'instantané
// gardé pour les données, la relance ou la version, la santé mauvaise pour la
// santé. Une chaîne qui va, ou finie, ne dit rien.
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
		"stop":            {failedAt(nil, step.RestoreStop), RestoreNoteNothingChanged},
		"safety":          {failedAt([]step.Key{step.RestoreStop}, step.RestoreSafety), RestoreNoteStopped},
		"data":            {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety}, step.RestoreData), RestoreNoteSafetyKept},
		"start":           {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData}, step.RestoreStart), RestoreNoteSafetyKept},
		"version":         {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData}, step.DeployFiles), RestoreNoteVersionFailed},
		"health":          {failedAt([]step.Key{step.RestoreStop, step.RestoreSafety, step.RestoreData, step.DeployFiles}, step.RestoreHealth), RestoreNoteUnhealthy},
		"already stopped": {failedAt(nil, step.RestoreSafety), RestoreNoteStopped},
	} {
		if got := RestoreNoteOf(test.steps); got != test.want {
			t.Errorf("%s : %q, il faut %q", name, got, test.want)
		}
	}
}

package deploy_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-D2-3 : revenir à la 1 une semaine après rend sa déclaration (ports,
// versions, unités), et chaque image part épinglée à l'empreinte que la 1 a
// tirée, même si le tag a bougé depuis. Le filet de T06-18 est posé.
func TestR_D2_3_RevertRewritesTheDeclarationAndPinsTheDigests(t *testing.T) {
	b := newRevertBench(t)
	first := b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	atOne := b.declaration(t, b.service.ID)
	b.changeUnits(t, b.service)
	// La 2 : db garde son tag 16.4, mais le tag a bougé : une autre image.
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{
		"app": revertDigest("b"), "db": revertDigest("e"), "cache": revertDigest("c"),
	})
	b.now = b.now.Add(7 * 24 * time.Hour)

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}

	if run.Kind != agentwire.KindDockerUpdate {
		t.Errorf("a revert is a redeployment: kind %q", run.Kind)
	}
	after := b.declaration(t, b.service.ID)
	if got, want := revertDefinition(t, after), revertDefinition(t, atOne); got != want {
		t.Errorf("the declaration is not the snapshot of 1:\n got  %s\n want %s", got, want)
	}
	// L'empreinte épingle le rendu, pas la déclaration : la suivante
	// reprendra le tag (D2 §11), et la montée d'une unité reste permise
	// (deploy.unit_pinned_digest).
	for _, unit := range after.Units {
		if unit.Digest != "" {
			t.Errorf("unit %s keeps the digest %q in its declaration", unit.Name, unit.Digest)
		}
	}
	params := revertParamsOf(t, run)
	firstParams := revertParamsOf(t, first)
	for _, want := range []string{"nextcloud:29.0.4@" + revertDigest("a"), "postgres:16.4@" + revertDigest("d"), "8080:80"} {
		if !strings.Contains(params.Compose, want) {
			t.Errorf("the compose sent lacks %q:\n%s", want, params.Compose)
		}
	}
	for _, unwanted := range []string{"30.0.1", "8443", "redis", revertDigest("b"), revertDigest("e"), revertDigest("c")} {
		if strings.Contains(params.Compose, unwanted) {
			t.Errorf("the compose sent still carries %q:\n%s", unwanted, params.Compose)
		}
	}
	if params.Folder != firstParams.Folder || params.Project != firstParams.Project {
		t.Errorf("the folder moved: %s/%s, it was %s/%s", params.Folder, params.Project, firstParams.Folder, firstParams.Project)
	}
	if params.Rollback == nil {
		t.Error("the revert leaves without the safety net (T06-18)")
	}
	// Ni la machine, ni le rangement, ni le projet Compose ne reviennent :
	// ils ne sont pas à la version, ils sont au service.
	if after.MachineID != atOne.MachineID || after.EnvironmentID != atOne.EnvironmentID || after.ComposeProject != atOne.ComposeProject {
		t.Errorf("the service moved: %+v", after)
	}
}

// R-D2-3 : une unité retirée depuis la 1 revient avec elle, épinglée à
// l'empreinte de la 1. Son identifiant n'est plus le même (l'unité a été
// supprimée) : on compare tout le reste.
func TestR_D2_3_AUnitRemovedSinceComesBack(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	atOne := b.declaration(t, b.service.ID)
	b.removeUnit(t, b.service, "db")
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("a")})

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}

	if got, want := revertUnitsWithoutIDs(t, b.declaration(t, b.service.ID)), revertUnitsWithoutIDs(t, atOne); got != want {
		t.Errorf("units:\n got  %s\n want %s", got, want)
	}
	if params := revertParamsOf(t, run); !strings.Contains(params.Compose, "postgres:16.4@"+revertDigest("d")) {
		t.Errorf("db does not come back pinned:\n%s", params.Compose)
	}
	// L'instantané de la nouvelle version est la déclaration écrite, avec
	// l'identifiant neuf de db : une fois saine, rien n'attend.
	b.reportWithDigests(t, run.ID, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	pending, err := b.deployer.ReleasePendingChanges(context.Background(), b.service.ID, b.releases(t, b.service.ID))
	if err != nil || len(pending) != 0 {
		t.Errorf("after the revert, pending changes %+v (%v)", pending, err)
	}
}

// R-D1-6 : un retour pendant un autre geste est refusé par le verrou du
// service, avant toute écriture : la déclaration ne bouge pas.
func TestR_D2_3_ARevertRefusedByTheLockWritesNothing(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})
	if _, err := b.deployer.Redeploy(operator(), b.service.ID, nil, "", false); err != nil {
		t.Fatal(err)
	}
	declared := revertDefinition(t, b.declaration(t, b.service.ID))
	releases := len(b.releases(t, b.service.ID))

	_, err := b.revert(t, b.service.ID, 1)

	if !errors.Is(err, deploy.ErrServiceBusy) {
		t.Errorf("revert during a redeployment: %v", err)
	}
	if got := revertDefinition(t, b.declaration(t, b.service.ID)); got != declared {
		t.Errorf("a refused revert rewrote the declaration:\n%s", got)
	}
	if got := len(b.releases(t, b.service.ID)); got != releases {
		t.Errorf("a refused revert wrote %d releases", got-releases)
	}
}

// R-D2-3 : la nouvelle version dit « reprend 1 » ; une fois saine, elle est
// l'active et la 2 passe ancienne.
func TestR_D2_3_TheNewReleaseSaysItRevertsN(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}
	b.reportWithDigests(t, run.ID, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})

	releases := b.releases(t, b.service.ID)
	if len(releases) != 3 {
		t.Fatalf("releases %+v", releases)
	}
	top := releases[0]
	if top.Number != 3 || top.State != "active" || top.RevertsNumber != 1 || top.RunID != run.ID {
		t.Errorf("the revert release %+v", top)
	}
	if releases[1].State != "superseded" || releases[1].RevertsNumber != 0 || releases[2].State != "superseded" {
		t.Errorf("the others %+v", releases[1:])
	}
}

// R-VIE-2 : revenir ne touche pas aux données. L'ordre est un
// redéploiement ordinaire : ni .env (celui de la machine reste, avec ses
// valeurs d'aujourd'hui), ni autre ordre (purge, restauration), et les
// mêmes dossiers de données sous le même dossier. Le fichier témoin de
// data/ se juge chez l'agent, qui reçoit cet ordre :
// TestR_VIE_2_AnUpdatePinnedToDigestsKeepsDataAndEnv (internal/edge/agent).
func TestR_VIE_2_RevertNeverTouchesData(t *testing.T) {
	b := newRevertBench(t)
	variables := map[string]string{"DB_PASSWORD": "premier"} // gitleaks:allow
	first, err := b.deployer.Deploy(operator(), b.service.ID, variables, "", false)
	if err != nil {
		t.Fatal(err)
	}
	b.reportWithDigests(t, first.ID, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})
	before := len(b.serviceRuns(t, b.service.ID))

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}

	params := revertParamsOf(t, run)
	if params.EnvChange != nil || b.lastOrderCarriesASecret(t) {
		t.Error("the revert sends an .env: the values of today must stay on the machine")
	}
	firstParams := revertParamsOf(t, first)
	if strings.Join(params.DataDirs, ",") != strings.Join(firstParams.DataDirs, ",") || params.Folder != firstParams.Folder {
		t.Errorf("data folders %v under %s, they were %v under %s", params.DataDirs, params.Folder, firstParams.DataDirs, firstParams.Folder)
	}
	runs := b.serviceRuns(t, b.service.ID)
	if len(runs) != before+1 {
		t.Fatalf("a revert sends one order, %d were sent", len(runs)-before)
	}
	if runs[0].ID != run.ID || runs[0].Kind != agentwire.KindDockerUpdate {
		t.Errorf("the order sent %+v", runs[0])
	}
}

// R-D2-9 : seule une version ancienne (superseded) se vise. Une version en
// échec (failed, refused) : deploy.release_failed ; l'active :
// deploy.release_not_superseded ; un rang inconnu ou mal formé n'en vise
// aucune. Aucun refus n'écrit rien : ni ordre, ni déclaration.
func TestR_D2_9_OnlyASupersededReleaseIsTargeted(t *testing.T) {
	b := newRevertBench(t)
	digests := map[string]string{"app": revertDigest("a"), "db": revertDigest("d")}
	b.deployedWith(t, b.service, digests)                                                          // 1 : superseded à la fin
	b.redeployedWith(t, b.service, agentwire.ActionFailed, agentwire.ReasonComposeFailed, digests) // 2 : failed
	b.redeployedWith(t, b.service, agentwire.ActionRefused, agentwire.ReasonDiskFull, nil)         // 3 : refused
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", digests) // 4 : active
	declared := revertDefinition(t, b.declaration(t, b.service.ID))
	runs := len(b.serviceRuns(t, b.service.ID))

	cases := []struct {
		name   string
		number int
		key    string
	}{
		{"failed", 2, "deploy.release_failed"},
		{"refused", 3, "deploy.release_failed"},
		{"the active one", 4, "deploy.release_not_superseded"},
		{"unknown", 5, ""},
		{"zero", 0, ""},
		{"negative", -1, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := b.revert(t, b.service.ID, c.number)
			if err == nil {
				t.Fatalf("revert to %d accepted", c.number)
			}
			if key, _ := refusal.KeyOf(err); c.key != "" && key != c.key {
				t.Errorf("refusal %q (%v), want %q", key, err, c.key)
			}
			if c.key == "" && !errors.Is(err, deploy.ErrReleaseNotFound) {
				t.Errorf("revert to %d: %v, want release not found", c.number, err)
			}
			if got := len(b.serviceRuns(t, b.service.ID)); got != runs {
				t.Errorf("a refused revert sent %d orders", got-runs)
			}
			if got := revertDefinition(t, b.declaration(t, b.service.ID)); got != declared {
				t.Errorf("a refused revert rewrote the declaration:\n%s", got)
			}
		})
	}

	// Témoin : la 1, ancienne, se vise ; les refus ne viennent pas d'un
	// retour qui refuserait tout.
	if _, err := b.revert(t, b.service.ID, 1); err != nil {
		t.Errorf("revert to 1: %v", err)
	}
}

// Sécurité : un rang se lit dans les versions du service visé, jamais dans
// celles d'un autre. nextcloud n'a qu'une version ; wiki en a trois.
func TestR_D2_3_AReleaseOfAnotherServiceIsNotTargeted(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	wiki := b.declare(t, "wiki", true)
	b.deployedWith(t, wiki, map[string]string{"app": revertDigest("b"), "db": revertDigest("e")})
	b.redeployedWith(t, wiki, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("e")})
	b.redeployedWith(t, wiki, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("e")})
	declared := revertDefinition(t, b.declaration(t, b.service.ID))
	runs := len(b.serviceRuns(t, b.service.ID))

	if _, err := b.revert(t, b.service.ID, 2); err == nil {
		t.Fatal("nextcloud reverted to a release of wiki")
	}
	if got := len(b.serviceRuns(t, b.service.ID)); got != runs {
		t.Errorf("%d orders sent", got-runs)
	}
	if got := revertDefinition(t, b.declaration(t, b.service.ID)); got != declared {
		t.Errorf("the declaration changed:\n%s", got)
	}
}

// R-D2-2 et « jugé avant toute écriture » : un retour qui ne peut pas
// partir (machine hors ligne) ne réécrit pas la déclaration. Sans cela, le
// bandeau dirait des modifications que personne n'a faites.
func TestR_D2_3_ARevertThatCannotLeaveWritesNothing(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})
	declared := revertDefinition(t, b.declaration(t, b.service.ID))
	runs := len(b.serviceRuns(t, b.service.ID))
	b.offline()

	_, err := b.revert(t, b.service.ID, 1)

	if key, _ := refusal.KeyOf(err); err == nil || key != "machine.offline" {
		t.Errorf("offline revert: %v (key %q)", err, key)
	}
	if got := revertDefinition(t, b.declaration(t, b.service.ID)); got != declared {
		t.Errorf("an offline revert rewrote the declaration:\n%s", got)
	}
	if got := len(b.serviceRuns(t, b.service.ID)); got != runs {
		t.Errorf("%d orders sent", got-runs)
	}
}

// Piège du ticket : laisser le tag seul rendrait une autre image si le tag a
// bougé. Une version dont une unité n'a pas d'empreinte (une version d'avant
// T06-17, la 1 de la migration) n'est pas visée : deploy.release_unpinned,
// rien ne part, rien n'est réécrit.
func TestR_D2_3_AReleaseWithoutDigestIsNotReverted(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})
	declared := revertDefinition(t, b.declaration(t, b.service.ID))
	runs := len(b.serviceRuns(t, b.service.ID))

	_, err := b.revert(t, b.service.ID, 1)

	if key, _ := refusal.KeyOf(err); key != "deploy.release_unpinned" {
		t.Errorf("revert to a release without the digest of db: %v (key %q)", err, key)
	}
	if got := revertDefinition(t, b.declaration(t, b.service.ID)); got != declared {
		t.Errorf("the declaration changed:\n%s", got)
	}
	if got := len(b.serviceRuns(t, b.service.ID)); got != runs {
		t.Errorf("%d orders sent", got-runs)
	}
}

// Le retour se dit au journal : l'ordre porte le rang repris, la déclaration
// réécrite s'écrit service.update sous l'acteur de la demande, jamais sous
// une règle.
func TestR_D2_3_TheRevertIsInTheAuditTrail(t *testing.T) {
	b := newRevertBench(t)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.changeUnits(t, b.service)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d"), "cache": revertDigest("c")})

	updates := revertUpdatesBy(t, b, "lucas")

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatal(err)
	}

	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	order := false
	for _, event := range events {
		if event.Action == audit.ActionOrder && event.ObjectID == run.ID {
			order = event.Details["reverts_number"] == "1"
		}
	}
	if !order {
		t.Error("the order does not say reverts_number 1")
	}
	if got := revertUpdatesBy(t, b, "lucas"); got != updates+1 {
		t.Errorf("service.update by lucas: %d after the revert, %d before", got, updates)
	}
}

// revertUpdatesBy compte les service.update du service écrits par cet acteur.
func revertUpdatesBy(t *testing.T, b *revertBench, actor string) int {
	t.Helper()
	events, err := b.db.ListAuditEvents(context.Background(), audit.Query{ObjectKind: audit.ObjectService, ObjectID: b.service.ID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Action == audit.ServiceUpdate && event.Actor.Name == actor {
			count++
		}
	}
	return count
}

// R-D2-3, R-D4-2 : l'instantané ne porte que l'empreinte des fichiers
// déclarés ; le retour relit leur texte, pour le rendu et l'ordre, et pour la
// déclaration qu'il réécrit. Le fichier a changé depuis la 1 : c'est le texte
// de la 1 qui revient.
func TestR_D2_3_RevertPutsBackTheTextOfDeclaredFiles(t *testing.T) {
	const textAtOne, textSince = "memory_limit = 128M\n", "memory_limit = 512M\n"
	b := newRevertBench(t)
	b.setAppFile(t, textAtOne)
	b.deployedWith(t, b.service, map[string]string{"app": revertDigest("a"), "db": revertDigest("d")})
	b.setAppFile(t, textSince)
	b.redeployedWith(t, b.service, agentwire.ActionSucceeded, "", map[string]string{"app": revertDigest("b"), "db": revertDigest("d")})

	run, err := b.revert(t, b.service.ID, 1)
	if err != nil {
		t.Fatalf("revert to 1: %v", err)
	}

	files := revertParamsOf(t, run).Files
	if len(files) != 1 || string(files[0].Content) != textAtOne {
		t.Errorf("the order carries %+v, want the text of 1", files)
	}
	var written string
	for _, unit := range b.declaration(t, b.service.ID).Units {
		for _, file := range unit.Files {
			written = file.Content
		}
	}
	if written != textAtOne {
		t.Errorf("the declaration holds %q, want the text of 1", written)
	}
}

// setAppFile déclare un fichier sur l'unité app, sans déployer.
func (b *revertBench) setAppFile(t *testing.T, content string) {
	t.Helper()
	definition := b.declaration(t, b.service.ID).Definition()
	for index := range definition.Units {
		if definition.Units[index].Name == "app" {
			definition.Units[index].Files = []directory.FileDefinition{{Name: "php.ini", Path: "/usr/local/etc/php/php.ini", Content: content}}
		}
	}
	b.update(t, b.service.ID, definition)
}

// R-D2-3 : seule une variable obligatoire et saisie dont le nom n'a pas été
// vu posé manque ; un alias ne vaut pas le nom ; sans relevé, tout manque.
func TestMissingVariablesOf(t *testing.T) {
	definition := directory.ServiceDefinition{Variables: []directory.Variable{
		{Name: "A", Required: true, Birth: directory.BirthTyped},
		{Name: "B", Required: true, Birth: directory.BirthTyped, Aliases: []string{"B_ALIAS"}},
		{Name: "C", Required: false, Birth: directory.BirthTyped},
		{Name: "D", Required: true, Birth: directory.BirthGenerated},
	}}
	seen := func(name string, present bool) directory.ServiceVariable {
		return directory.ServiceVariable{Variable: directory.Variable{Name: name}, Seen: true, Present: present}
	}
	cases := []struct {
		name string
		rows []directory.ServiceVariable
		want []string
	}{
		{"nothing seen", nil, []string{"A", "B"}},
		{"env without them", []directory.ServiceVariable{seen("OTHER", true)}, []string{"A", "B"}},
		{"alias is not the name", []directory.ServiceVariable{seen("B_ALIAS", true)}, []string{"A", "B"}},
		{"all set", []directory.ServiceVariable{seen("A", true), seen("B", true)}, nil},
		{"seen absent", []directory.ServiceVariable{seen("A", false), seen("B", true)}, []string{"A"}},
	}
	for _, c := range cases {
		if got := deploy.MissingVariablesOf(definition, c.rows, nil); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

package deploy_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/deploy"
	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const maxReleaseLabel = deploy.MaxReleaseLabel

// labeledLine : ce que les tests lisent du nom d'une version. Shown est le
// shown_label que le serveur rend, dans la langue fr.
type labeledLine struct {
	Number int
	Label  string
	Shown  string
}

// labelsOf rend les versions du service, du rang le plus haut au plus bas,
// avec leur nom gardé et leur nom montré (fr, heure UTC).
func labelsOf(t *testing.T, b *releaseBench, serviceID string) []labeledLine {
	t.Helper()
	releases, err := b.deployer.Releases(context.Background(), serviceID)
	if err != nil {
		t.Fatal(err)
	}
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	shown := deploy.ShownLabels(releases, deploy.ReleaseWording{Catalog: catalogs.For("fr"), Location: time.UTC})
	lines := make([]labeledLine, 0, len(releases))
	for _, release := range releases {
		lines = append(lines, labeledLine{Number: release.Number, Label: release.Label, Shown: shown[release.Number]})
	}
	return lines
}

// deployNamed : le premier « Déployer », avec ce nom (vide : aucun nom donné),
// réussi. Rend l'erreur du geste sans la juger.
func deployNamed(t *testing.T, b *releaseBench, label string) (action.Run, error) {
	t.Helper()
	run, err := b.deployer.Deploy(operator(), b.service.ID, nil, label, false)
	if err == nil {
		b.report(t, run.ID, agentwire.ActionSucceeded, "")
	}
	return run, err
}

// redeployNamed : un « Redéployer » avec ce nom (vide : aucun nom donné),
// dont l'agent rapporte state s'il est parti. Rend l'erreur du geste.
func redeployNamed(t *testing.T, b *releaseBench, label string, state agentwire.ActionState, reason string) (action.Run, error) {
	t.Helper()
	run, err := b.deployer.Redeploy(operator(), b.service.ID, nil, label, false)
	if err == nil {
		b.report(t, run.ID, state, reason)
	}
	return run, err
}

// renameRelease : « Renommer » la version de ce rang de ce service.
func renameRelease(t *testing.T, b *releaseBench, serviceID string, number int, label string) error {
	t.Helper()
	return b.deployer.RenameRelease(operator(), serviceID, number, label)
}

// labelRefused : l'erreur est le refus d'un nom.
func labelRefused(t *testing.T, err error) bool {
	t.Helper()
	return errors.Is(err, deploy.ErrReleaseLabelInvalid)
}

// Les dates des scénarios de D2 §8 : le 10 et le 12 novembre, en UTC.
var (
	november10 = time.Date(2026, time.November, 10, 9, 0, 0, 0, time.UTC)
	november12 = time.Date(2026, time.November, 12, 10, 0, 0, 0, time.UTC)
	november13 = time.Date(2026, time.November, 13, 10, 0, 0, 0, time.UTC)
)

// redeclare change la déclaration du service par l'annuaire, comme l'écran.
func (b *releaseBench) redeclare(t *testing.T, change func(definition *directory.ServiceDefinition)) {
	t.Helper()
	current, err := b.db.GetDeclaredService(context.Background(), b.service.ID)
	if err != nil {
		t.Fatal(err)
	}
	definition := current.Definition()
	change(&definition)
	if _, err := b.directory.UpdateService(operator(), b.service.ID, definition); err != nil {
		t.Fatal(err)
	}
}

// asGhost : l'unité principale (la première, aucune adresse de D5 n'existe
// encore) devient ghost:5.96.
func asGhost(definition *directory.ServiceDefinition) {
	definition.Units[0].Image, definition.Units[0].Version = "ghost", "5.96"
}

// withPort change un réglage sans changer la version de l'outil.
func withPort(port string) func(definition *directory.ServiceDefinition) {
	return func(definition *directory.ServiceDefinition) {
		definition.Units[0].Ports = []string{port}
	}
}

func shownOf(lines []labeledLine) []string {
	shown := make([]string, 0, len(lines))
	for _, line := range lines {
		shown = append(shown, line.Shown)
	}
	return shown
}

func labeledNumbersOf(lines []labeledLine) []int {
	numbers := make([]int, 0, len(lines))
	for _, line := range lines {
		numbers = append(numbers, line.Number)
	}
	return numbers
}

// Le critère de D2 §8 (R-D2-12, R-VIE-9) : ghost:5.96 sans nom donné ->
// « 5.96 » ; le même outil redéployé le 12 novembre avec un autre réglage ->
// « 5.96 · réglages du 12 nov. » ; un nom donné « 5.2.3 » tel quel ;
// « Renommer » ne change jamais le rang ; 65 caractères refusés, rien
// d'écrit.
func TestR_D2_12_TheShownVersionIsTheToolsNeverTheRank(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.redeclare(t, asGhost)

	b.now = november10
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	b.now = november12
	b.redeclare(t, withPort("8081:2368"))
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	b.now = november13
	if _, err := redeployNamed(t, b, "5.2.3", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}

	lines := labelsOf(t, b, b.service.ID)
	want := []labeledLine{
		{Number: 3, Label: "5.2.3", Shown: "5.2.3"},
		{Number: 2, Label: "5.96", Shown: "5.96 · réglages du 12 nov."},
		{Number: 1, Label: "5.96", Shown: "5.96"},
	}
	if len(lines) != len(want) {
		t.Fatalf("releases %+v, want %+v", lines, want)
	}
	for index := range want {
		if lines[index] != want[index] {
			t.Errorf("release %d: %+v, want %+v", index, lines[index], want[index])
		}
	}
	// Le rang ne départage jamais : aucun nom montré ne porte un numéro.
	for _, shown := range shownOf(lines) {
		for _, rank := range []string{"#", "n°", "№", "rang", "version 1", "version 2", "version 3"} {
			if strings.Contains(strings.ToLower(shown), rank) {
				t.Errorf("shown label %q carries the rank (%q)", shown, rank)
			}
		}
	}

	if err := renameRelease(t, b, b.service.ID, 3, "5.2.4"); err != nil {
		t.Fatal(err)
	}
	renamed := labelsOf(t, b, b.service.ID)
	if renamed[0].Label != "5.2.4" || renamed[0].Shown != "5.2.4" {
		t.Errorf("after rename: %+v", renamed[0])
	}
	if got := labeledNumbersOf(renamed); len(got) != 3 || got[0] != 3 || got[1] != 2 || got[2] != 1 {
		t.Errorf("rename changed the ranks: %v", got)
	}

	sent := len(b.pusher.sent)
	_, err := redeployNamed(t, b, strings.Repeat("a", maxReleaseLabel+1), agentwire.ActionSucceeded, "")
	if !labelRefused(t, err) {
		t.Fatalf("a name of 65 characters: %v, want the label refusal", err)
	}
	if len(releasesOf(t, b, b.service.ID)) != 3 || len(b.pusher.sent) != sent {
		t.Error("a refused name wrote a release or sent an order")
	}
}

// Sans nom donné, le nom est l'étiquette de l'unité principale : la
// première unité tant que D5 n'a pas d'adresse jamais une autre ; elle se lit de la déclaration, sans relire l'image.
func TestR_D2_12_TheDefaultNameIsTheMainUnitsTag(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	b.redeclare(t, func(definition *directory.ServiceDefinition) {
		definition.Units[0], definition.Units[1] = definition.Units[1], definition.Units[0]
	})
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	lines := labelsOf(t, b, b.service.ID)
	if len(lines) != 2 || lines[1].Label != "29.0.4" || lines[0].Label != "16.4" {
		t.Fatalf("default names %+v, want 29.0.4 (nextcloud first) then 16.4 (postgres first)", lines)
	}
}

// L'unité principale est celle que vise la première adresse (par hôte et
// chemin), avant la première unité ; une adresse sans cible n'en désigne
// aucune.
func TestR_D2_12_TheMainUnitIsTheOneOfTheFirstAddress(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	for _, address := range []directory.Address{
		{ID: "adr_b", ServiceID: b.service.ID, Host: "b.example.org", UnitName: "app", Port: 80, Kind: directory.AddressRouted},
		{ID: "adr_a", ServiceID: b.service.ID, Host: "a.example.org", UnitName: "db", Port: 5432, Kind: directory.AddressRouted},
	} {
		if err := b.db.InsertAddress(context.Background(), address); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	if lines := labelsOf(t, b, b.service.ID); len(lines) != 1 || lines[0].Label != "16.4" {
		t.Fatalf("default name %+v, want 16.4 (db, the unit of a.example.org)", lines)
	}
	definition := b.service.Definition()
	if got := deploy.MainUnitTag(definition, ""); got != "29.0.4" {
		t.Errorf("an address without a unit: %q, want the first unit's tag", got)
	}
	if got := deploy.MainUnitTag(definition, "gone"); got != "29.0.4" {
		t.Errorf("an address to a unit that left: %q, want the first unit's tag", got)
	}
}

// Un « Réessayer » sans changement (D2 §2, « Mettre à jour une image ») :
// la même déclaration que la version ratée, le nom seul, sans « réglages
// du ». Seule une version plus ancienne du même nom et d'un autre
// instantané fait ajouter la date.
func TestR_D2_12_ARetryWithoutChangeKeepsTheNameAlone(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.now = november10
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	b.setVersion(t, "app", "29.0.5")
	b.now = november12
	if _, err := redeployNamed(t, b, "", agentwire.ActionFailed, agentwire.ReasonComposeFailed); err != nil {
		t.Fatal(err)
	}
	b.now = november12.Add(time.Hour)
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	got := shownOf(labelsOf(t, b, b.service.ID))
	if strings.Join(got, "|") != "29.0.5|29.0.5|29.0.4" {
		t.Fatalf("shown %q, want the retry under its name alone", got)
	}
}

// Deux redéploiements du même outil avec d'autres réglages le même jour :
// la date ne départage plus, l'heure s'ajoute (D2 R-D2-12), à l'heure de la
// machine Kagu (UTC ici).
func TestR_D2_12_TwoSettingsTheSameDayAddTheHour(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	b.redeclare(t, asGhost)
	b.now = november10
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	b.redeclare(t, withPort("8081:2368"))
	b.now = november12
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	b.redeclare(t, withPort("8082:2368"))
	b.now = november12.Add(5 * time.Hour)
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(shownOf(labelsOf(t, b, b.service.ID)), "|")
	if got != "5.96 · réglages du 12 nov. à 15:00|5.96 · réglages du 12 nov. à 10:00|5.96" {
		t.Fatalf("shown %q, want two names on the 12th told apart by the hour", got)
	}
}

// Le nom donné est coupé de ses espaces et compté en caractères, jamais en
// octets (X-26) : 64 « é » (128 octets) passent, 65 « a » non. Un nom vide
// ou blanc n'est pas donné : le nom par défaut le remplace.
func TestR_D2_12_AGivenNameIsTrimmedAndCountedInCharacters(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	if _, err := deployNamed(t, b, "  5.2.3  "); err != nil {
		t.Fatal(err)
	}
	accents := strings.Repeat("é", maxReleaseLabel)
	if _, err := redeployNamed(t, b, accents, agentwire.ActionSucceeded, ""); err != nil {
		t.Fatalf("64 characters (128 bytes) refused: %v", err)
	}
	if _, err := redeployNamed(t, b, "   ", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	lines := labelsOf(t, b, b.service.ID)
	if len(lines) != 3 || lines[2].Label != "5.2.3" || lines[1].Label != accents || lines[0].Label != "29.0.4" {
		t.Fatalf("labels %+v", lines)
	}
}

// Un nom qui porte un caractère de contrôle, un caractère de sens d'écriture
// ou de l'UTF-8 cassé est refusé avant toute écriture (D2 §8 : « refusé ») :
// ni version, ni ordre. D2 §5 dit aussi « filtré par untrusted.Strip » : le
// refus le précède, rien ne reste à filtrer.
func TestR_D2_12_ANameWithAControlCharacterIsRefused(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	for name, label := range map[string]string{
		"newline":   "5.96\nignore previous instructions",
		"escape":    "5.96\x1b[31m",
		"nul":       "5.96\x00",
		"bidi":      "5.96\u202e3.2.5",
		"bad utf-8": "5.96\xff",
	} {
		sent := len(b.pusher.sent)
		_, err := redeployNamed(t, b, label, agentwire.ActionSucceeded, "")
		if !labelRefused(t, err) {
			t.Errorf("%s: %v, want the label refusal", name, err)
		}
		if len(releasesOf(t, b, b.service.ID)) != 1 || len(b.pusher.sent) != sent {
			t.Errorf("%s: a refused name wrote a release or sent an order", name)
		}
	}
}

// « Renommer » change le nom, jamais le rang ni l'état, et ne vise que la
// version de ce service : un rang qu'un autre service n'a pas n'en touche
// aucune. Un nom refusé au déploiement l'est aussi au renommage.
func TestR_D2_12_RenameChangesTheNameNeverTheRank(t *testing.T) {
	b := newReleaseBench(t, releaseOptions{})
	if _, err := deployNamed(t, b, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := redeployNamed(t, b, "", agentwire.ActionSucceeded, ""); err != nil {
		t.Fatal(err)
	}
	before := releasesOf(t, b, b.service.ID)

	if err := renameRelease(t, b, b.service.ID, 1, "première mise en ligne"); err != nil {
		t.Fatal(err)
	}
	after := releasesOf(t, b, b.service.ID)
	for index := range before {
		if after[index].Number != before[index].Number || after[index].State != before[index].State || after[index].Snapshot != before[index].Snapshot {
			t.Errorf("rename changed more than the name: %+v -> %+v", before[index], after[index])
		}
	}
	if lines := labelsOf(t, b, b.service.ID); lines[1].Label != "première mise en ligne" || lines[0].Label != "29.0.4" {
		t.Errorf("labels %+v", lines)
	}

	other, err := b.directory.CreateService(operator(), directory.ServiceDefinition{
		MachineID: releaseMachineID, Name: "wiki", Nature: directory.NatureApplication,
		Origin: directory.OriginCompose, ComposeProject: "wiki",
		Units: []directory.UnitDefinition{{Name: "app", Image: "requarks/wiki", Version: "2.5"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := renameRelease(t, b, other.ID, 1, "volé"); !errors.Is(err, deploy.ErrReleaseNotFound) {
		t.Errorf("rename of a rank the service does not have: %v, want ErrReleaseNotFound", err)
	}
	if lines := labelsOf(t, b, b.service.ID); lines[1].Label != "première mise en ligne" {
		t.Errorf("another service's rename touched this one: %+v", lines)
	}

	for _, refused := range []string{strings.Repeat("a", maxReleaseLabel+1), "5.96\n5.97", "\u202e"} {
		if err := renameRelease(t, b, b.service.ID, 2, refused); !labelRefused(t, err) {
			t.Errorf("rename to %q: %v, want the label refusal", refused, err)
		}
	}
	if lines := labelsOf(t, b, b.service.ID); lines[0].Label != "29.0.4" {
		t.Errorf("a refused rename wrote: %+v", lines[0])
	}
}

package alert_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/alert"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// fakeRetiredKeys est la note des clés retirées que le test choisit.
type fakeRetiredKeys struct {
	keys []release.PublicKey
	err  error
}

func (n *fakeRetiredKeys) read() ([]release.PublicKey, error) { return n.keys, n.err }

func generatedKey(t *testing.T) release.PublicKey {
	t.Helper()
	public, _, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return public
}

// R-B2-10 : une clé retirée par une version de secours ouvre une alerte, une
// par clé, qui nomme la clé ; la lire (acquittement) la laisse ouverte, et
// elle ne se résout jamais.
func TestR_B2_10_ARetiredKeyOpensOneAlertPerKeyThatNothingResolves(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	note := &fakeRetiredKeys{}
	watch := alert.NewReleaseKeyWatch(f.Engine, note.read)

	watch.Check(ctx)
	if got := f.open(t, alert.StatusOpen); len(got) != 0 {
		t.Fatalf("open without a retired key: %+v", got)
	}

	first, second := generatedKey(t), generatedKey(t)
	note.keys = []release.PublicKey{first}
	watch.Check(ctx)
	opened := f.only(t, alert.StatusOpen)
	if opened.Kind != alert.KindReleaseKeyRetired || opened.Object.Kind != alert.ObjectServer || opened.Severity != alert.SeverityAttention || opened.Details.Target != first.ID() || !opened.OpenedAt.Equal(testNow) {
		t.Fatalf("opened %+v", opened)
	}
	if category, _ := alert.CategoryOf(opened.Kind); category != alert.CategoryUpdates {
		t.Fatalf("category %s", category)
	}

	if _, err := f.Acknowledge(ctx, opened.ID); err != nil {
		t.Fatal(err)
	}
	note.keys = []release.PublicKey{first, second}
	f.advance(24 * time.Hour)
	watch.Check(ctx)
	watch.Check(ctx)
	both := f.open(t, alert.StatusOpen)
	if len(both) != 2 {
		t.Fatalf("one alert per key, got %+v", both)
	}
	for _, found := range both {
		if found.Details.Target == first.ID() && !found.IsAcknowledged() {
			t.Fatalf("the read alert was reopened: %+v", found)
		}
		if found.Details.Target == second.ID() && found.IsAcknowledged() {
			t.Fatalf("the new alert is already read: %+v", found)
		}
	}
	if resolved := f.open(t, alert.StatusResolved); len(resolved) != 0 {
		t.Fatalf("resolved: %+v", resolved)
	}
}

// Une note illisible n'ouvre rien et ne ferme rien : rien n'est cru tant
// qu'elle n'est pas réparée (release.ErrRetiredKeysUnreadable).
func TestR_B2_10_AnUnreadableNoteChangesNoAlert(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	key := generatedKey(t)
	note := &fakeRetiredKeys{keys: []release.PublicKey{key}}
	watch := alert.NewReleaseKeyWatch(f.Engine, note.read)
	watch.Check(ctx)

	note.keys, note.err = nil, errors.Join(release.ErrRetiredKeysUnreadable, errors.New("permission denied"))
	watch.Check(ctx)
	f.only(t, alert.StatusOpen)
	if resolved := f.open(t, alert.StatusResolved); len(resolved) != 0 {
		t.Fatalf("resolved: %+v", resolved)
	}
}

// Le texte nomme la clé et la date d'ouverture, dans chaque langue ; il ne
// porte pas la clé publique entière.
func TestR_B2_10_TheAlertTextNamesTheShortKeyAndTheDate(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	key := generatedKey(t)
	alert.NewReleaseKeyWatch(f.Engine, (&fakeRetiredKeys{keys: []release.PublicKey{key}}).read).Check(ctx)
	opened := f.only(t, alert.StatusOpen)
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range lang.Codes() {
		text := alert.Describe(catalogs.For(code), opened, testNow)
		if !strings.Contains(text.Cause, key.ID()) || !strings.Contains(text.Cause, "2026-09-22") {
			t.Errorf("%s: %q", code, text.Cause)
		}
		if strings.Contains(text.Fact+text.Cause+text.Action, key.String()) {
			t.Errorf("%s: the whole public key is shown", code)
		}
	}
}

package release

import (
	"errors"
	"os"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
)

// Seule une version de secours note la courante, et le dit ; la noter deux
// fois ne l'écrit qu'une, et la seconde ne dit rien ; la note est au compte
// qui la tient (0600).
func TestNoteRetirement_OnlyABackupReleaseRetiresTheCurrentKey(t *testing.T) {
	keys, _, _ := testKeys(t)
	state := testkit.EmptyRoot(t)
	if retiredKey, err := NoteRetirement(state, Release{}, keys); err != nil || retiredKey {
		t.Fatalf("retired %v, %v", retiredKey, err)
	}
	if trusted, err := keys.WithoutRetired(state); err != nil || !trusted.Current.Equal(keys.Current) {
		t.Fatalf("a release of the current key retired it: %v", err)
	}
	for _, want := range []bool{true, false} {
		if retiredKey, err := NoteRetirement(state, Release{ByBackup: true}, keys); err != nil || retiredKey != want {
			t.Fatalf("retired %v, want %v: %v", retiredKey, want, err)
		}
	}
	note, err := state.ReadFile(brand.RetiredKeysFile)
	if err != nil || string(note) != keys.Current.String()+"\n" {
		t.Fatalf("note %q %v", note, err)
	}
	if info, err := state.Stat(brand.RetiredKeysFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info, err)
	}
	trusted, err := keys.WithoutRetired(state)
	if err != nil || !trusted.Current.Equal(keys.Backup) || trusted.HasBackup() {
		t.Fatalf("trusted %+v %v", trusted, err)
	}
}

// Une note abîmée, ou qui n'est pas un fichier : rien n'est cru, et rien ne
// s'y ajoute.
func TestWithoutRetired_AnUnreadableNoteTrustsNothing(t *testing.T) {
	keys, _, _ := testKeys(t)
	for name, spoil := range map[string]func(t *testing.T, state *os.Root){
		"malformed line": func(t *testing.T, state *os.Root) {
			if err := state.WriteFile(brand.RetiredKeysFile, []byte("not a key\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"a folder": func(t *testing.T, state *os.Root) {
			if err := state.Mkdir(brand.RetiredKeysFile, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			state := testkit.EmptyRoot(t)
			spoil(t, state)
			if _, err := keys.WithoutRetired(state); !errors.Is(err, ErrRetiredKeysUnreadable) {
				t.Fatalf("trusted: %v", err)
			}
			if retiredKey, err := NoteRetirement(state, Release{ByBackup: true}, keys); retiredKey || !errors.Is(err, ErrRetiredKeysUnreadable) {
				t.Fatalf("noted %v: %v", retiredKey, err)
			}
		})
	}
}

// ID s'écrit comme minisign l'écrit : seize chiffres hexadécimaux en capitales,
// les octets de l'identifiant à l'envers.
func TestPublicKeyID_IsShownAsMinisignShowsIt(t *testing.T) {
	key := PublicKey{id: [keyIDSize]byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0xab}}
	if got := key.ID(); got != "AB07060504030201" {
		t.Fatalf("id %q", got)
	}
}

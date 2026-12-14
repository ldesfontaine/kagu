package release_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
)

func version(t *testing.T, text string) release.Version {
	t.Helper()
	parsed, err := release.ParseVersion(text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// Admit juge dans l'ordre : la version demandée, le plancher (sa raison compte
// plus que celle de descendre), puis la version en place ; la même version ne
// passe que si la règle le dit.
func TestAdmit_JudgesTheAskedVersionTheFloorThenTheVersionInPlace(t *testing.T) {
	signed := release.Release{Version: version(t, "v0.0.3")}
	inPlace := func(text string, same bool) release.Rule {
		return release.Rule{InPlace: version(t, text), HasInPlace: true, SameIsEnough: same}
	}
	for name, test := range map[string]struct {
		rule release.Rule
		want error
	}{
		"nothing asked of it":            {release.Rule{}, nil},
		"the version asked":              {release.Rule{Asked: "v0.0.3"}, nil},
		"another version asked":          {release.Rule{Asked: "v0.0.4"}, release.ErrVersionMismatch},
		"above the floor":                {release.Rule{Floor: version(t, "v0.0.3")}, nil},
		"under the floor":                {release.Rule{Floor: version(t, "v0.0.4")}, release.ErrBelowFloor},
		"newer than the one in place":    {inPlace("v0.0.2", false), nil},
		"lower than the one in place":    {inPlace("v0.0.4", true), release.ErrDowngrade},
		"the same, not enough":           {inPlace("v0.0.3", false), release.ErrDowngrade},
		"the same, enough":               {inPlace("v0.0.3", true), nil},
		"an unreadable version in place": {release.Rule{InPlace: version(t, "v9.9.9")}, nil},
	} {
		if err := signed.Admit(test.rule); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
	// Sous le plancher ET plus bas que la version en place : la raison du plancher.
	both := release.Rule{Floor: version(t, "v0.0.4"), InPlace: version(t, "v0.0.5"), HasInPlace: true}
	if err := signed.Admit(both); !errors.Is(err, release.ErrBelowFloor) {
		t.Errorf("floor and downgrade: %v", err)
	}
}

// ReadSignedFile ne rend un fichier que d'une version signée par une clé de
// confiance, admise par la règle, dont la somme est celle qu'elle liste.
func TestReadSignedFile_OnlyASignedListedAdmittedFileComesBack(t *testing.T) {
	public, private, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	_, stranger, err := release.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	keys := release.Keys{Current: public}
	name := release.BinaryName("amd64")
	read := func(folder string, rule release.Rule, wanted string) (release.SignedFile, error) {
		root, err := os.OpenRoot(folder)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		return release.ReadSignedFile(release.RootOpener(root), keys, rule, wanted, release.MaxBinarySize)
	}
	folder := releasetest.Write(t, private, "v0.0.2", releasetest.Binaries("v0.0.2", "amd64"))
	got, err := read(folder, release.Rule{Asked: "v0.0.2"}, name)
	if err != nil || string(got.Content) != "the amd64 binary of v0.0.2" || got.Version.String() != "v0.0.2" || len(got.SumsFile) == 0 || len(got.Signature) == 0 {
		t.Fatalf("a good version: %+v %v", got, err)
	}
	if _, err := read(folder, release.Rule{Asked: "v0.0.9"}, name); !errors.Is(err, release.ErrVersionMismatch) {
		t.Errorf("another version: %v", err)
	}
	if _, err := read(folder, release.Rule{}, release.BinaryName("arm64")); !errors.Is(err, release.ErrNotListed) {
		t.Errorf("a file the sums do not list: %v", err)
	}
	if _, err := read(releasetest.Write(t, stranger, "v0.0.2", releasetest.Binaries("v0.0.2", "amd64")), release.Rule{}, name); !errors.Is(err, release.ErrWrongKey) {
		t.Errorf("another key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(folder, name), []byte("another binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(folder, release.Rule{}, name); !errors.Is(err, release.ErrDigestMismatch) {
		t.Errorf("a binary that is not the signed one: %v", err)
	}
	if err := os.Remove(filepath.Join(folder, "SHA256SUMS.minisig")); err != nil {
		t.Fatal(err)
	}
	if _, err := read(folder, release.Rule{}, name); !errors.Is(err, release.ErrSignatureMissing) {
		t.Errorf("no signature: %v", err)
	}
}

// Le plancher se lit et ne fait que monter ; un plancher illisible n'est pas
// zéro.
func TestFloor_OnlyRises(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if floor, err := release.ReadFloor(dir); err != nil || floor != (release.Version{}) {
		t.Fatalf("no floor: %v %v", floor, err)
	}
	for _, step := range []struct{ raise, want string }{{"v0.0.3", "v0.0.3"}, {"v0.0.2", "v0.0.3"}, {"v0.1.0", "v0.1.0"}} {
		if err := release.RaiseFloor(dir, version(t, step.raise)); err != nil {
			t.Fatal(err)
		}
		if floor, err := release.ReadFloor(dir); err != nil || floor.String() != step.want {
			t.Fatalf("raise %s: floor %v %v, want %s", step.raise, floor, err, step.want)
		}
	}
	if err := dir.WriteFile("release-floor", []byte("soon\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := release.ReadFloor(dir); err == nil {
		t.Fatal("an unreadable floor is read as none")
	}
	if err := release.RaiseFloor(dir, version(t, "v9.0.0")); err == nil {
		t.Fatal("a floor was raised over one that does not read")
	}
}

// RetireKey ajoute à la note, à jamais, une fois par clé.
func TestRetireKey_AddsOnceAndKeepsTheOrder(t *testing.T) {
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	first, _, _ := release.GenerateKey()
	second, _, _ := release.GenerateKey()
	for _, step := range []struct {
		key   release.PublicKey
		added bool
	}{{first, true}, {first, false}, {second, true}} {
		if added, err := release.RetireKey(dir, step.key); err != nil || added != step.added {
			t.Fatalf("RetireKey = %v, %v, want %v", added, err, step.added)
		}
	}
	retired, err := release.RetiredKeys(dir)
	if err != nil || len(retired) != 2 || !retired[0].Equal(first) || !retired[1].Equal(second) {
		t.Fatalf("retired %v %v", retired, err)
	}
}

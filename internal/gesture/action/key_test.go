package action

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/ident"
	"github.com/ldesfontaine/kagu/internal/kit/testkit"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// La clé naît au premier démarrage, en 0600, et se relit la même ensuite.
func TestLoadOrCreateKey_CreatesOnceThenReloads(t *testing.T) {
	root := testkit.EmptyRoot(t)
	first, created, err := LoadOrCreateKey(root)
	if err != nil || !created {
		t.Fatalf("first start: created %v, %v", created, err)
	}
	info, err := root.Stat(brand.ServerKeyFile)
	if err != nil || info.Mode().Perm() != keyFileMode {
		t.Fatalf("mode %v %v", info.Mode().Perm(), err)
	}
	again, created, err := LoadOrCreateKey(root)
	if err != nil || created || again.Fingerprint() != first.Fingerprint() {
		t.Fatalf("second start: created %v, %q vs %q, %v", created, again.Fingerprint(), first.Fingerprint(), err)
	}
	if first.Fingerprint() != ident.KeyFingerprint(first.PublicKey()) {
		t.Fatal("the fingerprint is not the protocol's")
	}
}

// Les règles de secret.key : lisible par d'autres comptes ou abîmée, la clé
// est refusée, jamais remplacée.
func TestLoadKey_RefusesAnOpenOrDamagedFile(t *testing.T) {
	root := testkit.EmptyRoot(t)
	if _, err := LoadKey(root); !errors.Is(err, ErrNoKey) {
		t.Fatalf("missing: %v", err)
	}
	if err := CreateKey(root, GenerateKey()); err != nil {
		t.Fatal(err)
	}
	if err := CreateKey(root, GenerateKey()); !errors.Is(err, ErrKeyExists) {
		t.Fatalf("second create: %v", err)
	}
	if err := root.Chmod(brand.ServerKeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(root); !errors.Is(err, ErrKeyFileMode) {
		t.Fatalf("readable by others: %v", err)
	}
	for _, content := range []string{"", "ed25519-v1:\n", "ed25519-v2:AAAA\n", "ed25519-v1:@@@\n", "a\nb\n", strings.Repeat("x", maxKeyFileBytes+1)} {
		damaged := testkit.EmptyRoot(t)
		if err := damaged.WriteFile(brand.ServerKeyFile, []byte(content), keyFileMode); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadKey(damaged); !errors.Is(err, ErrKeyFileInvalid) {
			t.Errorf("%q: %v", content, err)
		}
	}
}

// La signature porte sur les octets qui voyagent, précédés de l'étiquette
// des ordres : un corps retouché, ou une signature faite pour autre chose,
// ne se vérifie pas.
func TestSign_SignsTheBytesThatTravel(t *testing.T) {
	key := GenerateKey()
	order := Order{RunID: "r1", MachineID: "m1", AgentID: "a1", Kind: agentwire.KindAgentPing, NotAfter: time.Unix(1700000000, 0), Seq: 7, Actor: "operator:lucas"}
	signed, err := key.Sign(order, "")
	if err != nil {
		t.Fatal(err)
	}
	if signed.Key != key.Fingerprint() || !ed25519.Verify(key.PublicKey(), agentwire.OrderSigningBytes(agentwire.OrderVersion, signed.Body), signed.Signature) {
		t.Fatal("a valid order does not verify")
	}
	if want := `{"v":2,"run_id":"r1","machine_id":"m1","agent_id":"a1","kind":"agent.ping","not_after":1700000000,"seq":7,"actor":"operator:lucas","level":0}`; string(signed.Body) != want {
		t.Fatalf("body %s", signed.Body)
	}
	tampered := append([]byte(nil), signed.Body...)
	tampered[len(tampered)-2] = '8'
	if ed25519.Verify(key.PublicKey(), agentwire.OrderSigningBytes(agentwire.OrderVersion, tampered), signed.Signature) {
		t.Fatal("a tampered body verifies")
	}
	if ed25519.Verify(key.PublicKey(), signed.Body, signed.Signature) {
		t.Fatal("the signature holds without its domain label")
	}
}

// L'enveloppe v1, pour agent.update vers un agent du protocole 2 : le corps
// d'avant, sans version ni acteur, signé sous l'étiquette v1 ; cette signature
// ne vaut pas sous l'étiquette v2, ni l'inverse.
func TestSign_TheLegacyEnvelopeIsSignedUnderItsOwnLabel(t *testing.T) {
	key := GenerateKey()
	order := Order{RunID: "r1", MachineID: "m1", AgentID: "a1", Kind: agentwire.KindAgentUpdate, NotAfter: time.Unix(1700000000, 0), Seq: 7, Actor: "operator:lucas", Version: agentwire.LegacyOrderVersion}
	legacy, err := key.Sign(order, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"run_id":"r1","machine_id":"m1","agent_id":"a1","kind":"agent.update","not_after":1700000000,"seq":7}`; string(legacy.Body) != want {
		t.Fatalf("legacy body %s", legacy.Body)
	}
	if !ed25519.Verify(key.PublicKey(), agentwire.OrderSigningBytes(agentwire.LegacyOrderVersion, legacy.Body), legacy.Signature) {
		t.Fatal("a v1 order does not verify under the v1 label")
	}
	if ed25519.Verify(key.PublicKey(), agentwire.OrderSigningBytes(agentwire.OrderVersion, legacy.Body), legacy.Signature) {
		t.Fatal("a v1 signature holds under the v2 label")
	}
	order.Version = agentwire.OrderVersion
	current, _ := key.Sign(order, "")
	if ed25519.Verify(key.PublicKey(), agentwire.OrderSigningBytes(agentwire.LegacyOrderVersion, current.Body), current.Signature) {
		t.Fatal("a v2 signature holds under the v1 label")
	}
}

// La rotation : la neuve signe, la précédente signe encore pour un agent
// resté sur elle ; le fichier porte les deux, puis la neuve seule. Une seule
// rotation à la fois.
func TestKey_RotationSignsWithTheKeyTheAgentPinned(t *testing.T) {
	root := testkit.EmptyRoot(t)
	old := GenerateKey()
	rotated, err := old.Rotated()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rotated.Rotated(); !errors.Is(err, ErrRotationPending) {
		t.Fatalf("a second rotation: %v", err)
	}
	if err := SaveKey(root, rotated); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadKey(root)
	if err != nil || loaded.Fingerprint() != rotated.Fingerprint() || loaded.PreviousFingerprint() != old.Fingerprint() {
		t.Fatalf("loaded %q/%q %v", loaded.Fingerprint(), loaded.PreviousFingerprint(), err)
	}
	order := Order{RunID: "r", Kind: agentwire.KindAgentPing, NotAfter: time.Unix(1, 0)}
	forOld, _ := loaded.Sign(order, old.Fingerprint())
	forNew, _ := loaded.Sign(order, loaded.Fingerprint())
	if forOld.Key != old.Fingerprint() || !ed25519.Verify(old.PublicKey(), agentwire.OrderSigningBytes(agentwire.OrderVersion, forOld.Body), forOld.Signature) {
		t.Fatal("an agent on the previous key does not get its signature")
	}
	if forNew.Key != loaded.Fingerprint() || !ed25519.Verify(loaded.PublicKey(), agentwire.OrderSigningBytes(agentwire.OrderVersion, forNew.Body), forNew.Signature) {
		t.Fatal("an agent on the new key does not get its signature")
	}
	finished, err := loaded.Finished()
	if err != nil || finished.PreviousFingerprint() != "" || finished.Fingerprint() != loaded.Fingerprint() {
		t.Fatalf("finished %v", err)
	}
	if _, err := finished.Finished(); !errors.Is(err, ErrNoRotation) {
		t.Fatalf("finishing twice: %v", err)
	}
	if signed, _ := finished.Sign(order, old.Fingerprint()); signed.Key != finished.Fingerprint() {
		t.Fatal("after the rotation, the previous key still signs")
	}
}

func TestRegistryRight_GuestOrdersNeedTheirOwnRight(t *testing.T) {
	want := map[agentwire.Kind]string{
		agentwire.KindProxmoxStart: "proxmox.power", agentwire.KindProxmoxShutdown: "proxmox.power",
		agentwire.KindProxmoxSnapshot: "proxmox.snapshot", agentwire.KindProxmoxSnapshotDelete: "proxmox.snapshot",
	}
	for kind, right := range want {
		if spec, ok := agentwire.SpecOf(kind); !ok || spec.Right != right {
			t.Errorf("%s: %q %v", kind, spec.Right, ok)
		}
	}
}

func TestRegistryRight_ResticOrdersNeedTheTargetOrTheSourceRight(t *testing.T) {
	want := map[agentwire.Kind]string{
		agentwire.KindResticTargetSetup: "restic.target", agentwire.KindResticUserAdd: "restic.target",
		agentwire.KindResticUserRemove: "restic.target",
		agentwire.KindResticProvision:  "restic.produce", agentwire.KindResticExternalProvision: "restic.database",
	}
	for kind, right := range want {
		if spec, ok := agentwire.SpecOf(kind); !ok || spec.Right != right {
			t.Errorf("%s: %q %v", kind, spec.Right, ok)
		}
	}
	// restic.backup : le droit se calcule sur la portée (ARB-69).
	for scope, right := range map[string]string{
		agentwire.ResticScopeService: "restic.produce", agentwire.ResticScopeVM: "restic.produce", agentwire.ResticScopeDatabase: "restic.database",
	} {
		if got := agentwire.RightOfBackupScope(scope); got != right {
			t.Errorf("restic.backup scope %s: %q, want %q", scope, got, right)
		}
	}
	for _, kind := range agentwire.OrderKinds() {
		if _, known := agentwire.SpecOf(kind); !known {
			t.Errorf("order %s has no right", kind)
		}
	}
	// Le relais n'est pas un ordre : il est hors du registre, la cible le
	// rejuge elle-même (restic.Allow).
	if _, known := agentwire.SpecOf(agentwire.KindResticRelay); known {
		t.Error("restic_relay is an observation, not an order")
	}
}

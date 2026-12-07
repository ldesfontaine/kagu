package recovery

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

// R-E3-4 : la clé de secours fait 256 bits en base64url, et deux tirages ne se
// ressemblent pas.
func TestR_E3_4_RecoveryKeyIs256BitsAndEachDrawIsNew(t *testing.T) {
	first, err := New()
	if err != nil {
		t.Fatal(err)
	}
	second, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if first.Shown() == second.Shown() {
		t.Fatal("deux tirages donnent la même clé de secours")
	}
	raw, err := base64.RawURLEncoding.DecodeString(first.Shown())
	if err != nil || len(raw) != 32 {
		t.Fatalf("la clé montrée fait %d octets (%v), il en faut 32", len(raw), err)
	}
}

// R-E3-4 : le mot de passe d'un dépôt est HKDF-SHA-256 de la clé, sans sel,
// sous l'étiquette « kagu/restic/<id machine> » ou « kagu/database ».
// Le test refait la dérivation seul : la restauration sur une machine neuve
// recalcule le même mot de passe, le code n'a pas le droit de choisir un autre
// sel ni une autre étiquette.
func TestR_E3_4_RepositoryPasswordsAreDerivedByHKDFFromTheRecoveryKey(t *testing.T) {
	key, err := New()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(key.Shown())
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{MachineLabel("m-0123456789abcdef"), MachineLabel("m-fedcba9876543210"), DatabaseLabel}
	if labels[0] != "kagu/restic/m-0123456789abcdef" || labels[2] != "kagu/database" {
		t.Fatalf("étiquettes %v : elles sont figées par le dossier", labels)
	}
	seen := map[string]bool{}
	for _, label := range labels {
		oracle, err := hkdf.Key(sha256.New, raw, nil, label, 32)
		if err != nil {
			t.Fatal(err)
		}
		got, err := key.Password(label)
		if err != nil {
			t.Fatal(err)
		}
		if got != base64.RawURLEncoding.EncodeToString(oracle) {
			t.Errorf("%s : pas le HKDF(clé, sel nul, étiquette) de référence", label)
		}
		if again, _ := key.Password(label); again != got {
			t.Errorf("%s : la dérivation n'est pas déterministe", label)
		}
		if seen[got] {
			t.Errorf("%s : deux dépôts ont le même mot de passe", label)
		}
		seen[got] = true
	}
}

// R-E3-5 : la clé ne se laisse pas écrire par un journal ou un fmt ; Shown est
// la seule porte.
func TestR_E3_5_RecoveryKeyIsRedactedWhenPrinted(t *testing.T) {
	key, err := New()
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("key", "key", key)
	encoded, err := json.Marshal(struct{ Key Key }{key})
	if err != nil {
		t.Fatal(err)
	}
	renderings := []string{fmt.Sprint(key), fmt.Sprintf("%v %+v %#v %s", key, key, key, key), logged.String(), string(encoded)}
	raw, _ := base64.RawURLEncoding.DecodeString(key.Shown())
	for _, text := range append(renderings, fmt.Sprint(raw)) {
		if strings.Contains(text, key.Shown()) {
			t.Errorf("la clé est rendue en clair : %s", text)
		}
	}
	if fmt.Sprint(key) != redacted {
		t.Errorf("la clé imprimée rend %q", fmt.Sprint(key))
	}
}

// R-E3-4 : valeurs connues, calculées hors du code (HKDF-SHA-256, sel nul,
// RFC 5869) pour la clé 00 01 02 … 1f. Elles ne changent jamais : changer
// l'étiquette, le sel ou la fonction rendrait illisible tout dépôt déjà écrit,
// et la clé de secours déjà remise inutile.
func TestR_E3_4_KnownKeyGivesKnownRepositoryPasswords(t *testing.T) {
	var key Key
	for index := range key.raw {
		key.raw[index] = byte(index)
	}
	for label, want := range map[string]string{
		"kagu/restic/m-0123456789abcdef": "TO6tVw41ghmOLsZX3o2-eWocuCxhw5RYbLF41UN2miA",
		"kagu/database":                  "zkFBFdPwd5DTmlCk6cNzDeoXvqK-GoVwqZ5FdHOcBF8",
	} {
		got, err := key.Password(label)
		if err != nil || got != want {
			t.Errorf("%s : %q (%v), attendu %q", label, got, err, want)
		}
	}
	if got := MachineLabel("m-0123456789abcdef"); got != "kagu/restic/m-0123456789abcdef" || DatabaseLabel != "kagu/database" {
		t.Errorf("étiquettes %q et %q", got, DatabaseLabel)
	}
}

// R-E3-4 : la clé relue (pour dériver le dépôt d'une source ajoutée) dérive
// les mêmes mots de passe ; une forme autre est refusée.
func TestR_E3_4_AParsedKeyDerivesTheSamePasswords(t *testing.T) {
	key, err := New()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := Parse(key.Shown())
	if err != nil {
		t.Fatal(err)
	}
	want, _ := key.Password(MachineLabel("m1"))
	if got, _ := parsed.Password(MachineLabel("m1")); got != want {
		t.Error("la clé relue ne dérive pas le même mot de passe")
	}
	for _, shown := range []string{"", key.Shown()[:42], key.Shown() + "A", "!" + key.Shown()[1:]} {
		if _, err := Parse(shown); err == nil {
			t.Errorf("%q est relu comme une clé", shown)
		}
	}
}

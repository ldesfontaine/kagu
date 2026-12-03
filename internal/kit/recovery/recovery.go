// Package recovery tient la clé de secours d'une destination externe et les
// mots de passe qui en dérivent : les dépôts restic d'une destination n'ont
// pas de mot de passe à retenir, la clé suffit à les retrouver.
package recovery

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// KeyBytes : 256 bits.
const KeyBytes = 32

// Les étiquettes de dérivation sont figées dans brand : elles ne suivent pas
// le nom du produit (R-E3-4).
const (
	machineLabelPrefix = brand.RecoveryMachineLabelPrefix
	DatabaseLabel      = brand.RecoveryDatabaseLabel
)

const redacted = "[secret]"

// Key est la clé de secours. Elle se masque d'elle-même dans un %v, un
// journal ou un JSON écrit par mégarde ; Shown est la seule porte.
type Key struct {
	raw [KeyBytes]byte
}

func (Key) String() string { return redacted }

func (Key) GoString() string { return redacted }

func (Key) LogValue() slog.Value { return slog.StringValue(redacted) }

func (Key) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// New tire une clé de secours.
func New() (Key, error) {
	var key Key
	if _, err := rand.Read(key.raw[:]); err != nil {
		return Key{}, fmt.Errorf("draw recovery key: %w", err)
	}
	return key, nil
}

// Shown rend la clé telle que l'écran la montre, une fois : 43 caractères en
// base64url, que l'opérateur peut recopier à la main.
func (k Key) Shown() string {
	return base64.RawURLEncoding.EncodeToString(k.raw[:])
}

// Parse relit une clé telle que Shown l'écrit ; toute autre forme est refusée.
func Parse(shown string) (Key, error) {
	raw, err := base64.RawURLEncoding.DecodeString(shown)
	if err != nil || len(raw) != KeyBytes {
		return Key{}, errMalformed
	}
	var key Key
	copy(key.raw[:], raw)
	return key, nil
}

var errMalformed = errors.New("recovery key is not in its form")

// MachineLabel est l'étiquette du dépôt d'une machine source.
func MachineLabel(machineID string) string {
	return machineLabelPrefix + machineID
}

// Password dérive un mot de passe de dépôt : HKDF-SHA-256, sans sel, sous
// l'étiquette donnée. 43 caractères en base64url, la forme d'un mot de passe
// restic de Kagu (agentwire.IsResticPassword).
func (k Key) Password(label string) (string, error) {
	derived, err := hkdf.Key(sha256.New, k.raw[:], nil, label, KeyBytes)
	if err != nil {
		return "", fmt.Errorf("derive repository password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(derived), nil
}

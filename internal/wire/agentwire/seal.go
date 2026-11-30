package agentwire

import (
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// SealedSecretKind est ce que l'agent annonce (« sealed_secret@1 ») quand il
// ouvre le champ secret d'un ordre ; ce n'est pas un ordre mais une capacité
// de lecture de l'enveloppe (R-D3-10). Un agent qui ne l'annonce pas ne reçoit
// aucun ordre à secret.
const (
	SealedSecretKind     = "sealed_secret"
	SealedSecretRevision = 1
)

// ErrSealedSecret : le champ secret n'est pas une boîte scellée pour cette
// clé, ou a été changé. L'agent refuse l'ordre bad_order.
var ErrSealedSecret = errors.New("secret field does not open")

// La boîte scellée est un HPKE de base (RFC 9180) : clé éphémère X25519, puis
// ChaCha20-Poly1305. Seul le détenteur de la clé privée de l'agent l'ouvre.
func sealing() (hpke.KDF, hpke.AEAD) {
	return hpke.HKDFSHA256(), hpke.ChaCha20Poly1305()
}

// SealSecret scelle le champ secret pour la moitié publique X25519 de l'agent.
// Le résultat est une chaîne JSON (base64) : c'est lui que la clé du serveur
// signe, puis qui voyage.
func SealSecret(recipient []byte, secret json.RawMessage) (json.RawMessage, error) {
	if len(secret) > MaxSecretBytes {
		return nil, ErrSecretTooLarge
	}
	public, err := ecdh.X25519().NewPublicKey(recipient)
	if err != nil {
		return nil, fmt.Errorf("agent seal key: %w", err)
	}
	key, err := hpke.NewDHKEMPublicKey(public)
	if err != nil {
		return nil, fmt.Errorf("agent seal key: %w", err)
	}
	kdf, aead := sealing()
	box, err := hpke.Seal(key, kdf, aead, []byte(brand.SealedSecretInfo), secret)
	if err != nil {
		return nil, fmt.Errorf("seal secret: %w", err)
	}
	return json.Marshal(base64.StdEncoding.EncodeToString(box))
}

// OpenSecret ouvre le champ secret avec la moitié privée X25519 de l'agent.
func OpenSecret(private []byte, sealed json.RawMessage) (json.RawMessage, error) {
	ecdhKey, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		return nil, fmt.Errorf("%w: no seal key", ErrSealedSecret)
	}
	key, err := hpke.NewDHKEMPrivateKey(ecdhKey)
	if err != nil {
		return nil, fmt.Errorf("%w: no seal key", ErrSealedSecret)
	}
	var text string
	if err := json.Unmarshal(sealed, &text); err != nil {
		return nil, fmt.Errorf("%w: not a sealed box", ErrSealedSecret)
	}
	box, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("%w: not base64", ErrSealedSecret)
	}
	kdf, aead := sealing()
	secret, err := hpke.Open(key, kdf, aead, []byte(brand.SealedSecretInfo), box)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrSealedSecret, err)
	}
	return secret, nil
}

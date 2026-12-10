package secretdraw

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// Les tireurs, par leur nom d'ordre (D3 §5).
const (
	Password  = "password"
	Hex       = "hex"
	Base64URL = "base64url"
)

// Les longueurs que le tireur rend, en caractères.
const (
	MinLength = 16
	MaxLength = 128
)

// passwordAlphabet : lettres et chiffres, que tout formulaire accepte.
const passwordAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// unbiasedBytes : le plus grand multiple de l'alphabet sous 256 ; un octet
// au-dessus est rejeté, sinon le modulo favoriserait les premières lettres.
const unbiasedBytes = 256 / len(passwordAlphabet) * len(passwordAlphabet)

// IsGenerator dit si le nom est celui d'un tireur.
func IsGenerator(name string) bool {
	return name == Password || name == Hex || name == Base64URL
}

// IsLength dit si la longueur demandée est une longueur que le tireur rend.
func IsLength(length int) bool {
	return length >= MinLength && length <= MaxLength
}

// Draw tire un secret de length caractères sous la forme generator.
func Draw(generator string, length int) (string, error) {
	if !IsLength(length) {
		return "", fmt.Errorf("secret length %d is outside %d-%d", length, MinLength, MaxLength)
	}
	switch generator {
	case Password:
		return drawPassword(length)
	case Hex:
		return drawHex(length)
	case Base64URL:
		return drawBase64URL(length)
	}
	return "", fmt.Errorf("unknown secret generator %q", generator)
}

func drawPassword(length int) (string, error) {
	password := make([]byte, 0, length)
	raw := make([]byte, length)
	for len(password) < length {
		if _, err := rand.Read(raw); err != nil {
			return "", err
		}
		for _, next := range raw {
			if int(next) < unbiasedBytes && len(password) < length {
				password = append(password, passwordAlphabet[int(next)%len(passwordAlphabet)])
			}
		}
	}
	return string(password), nil
}

// hexAlphabet : un octet tiré donne un chiffre par son quartet bas, sans
// biais (16 divise 256).
const hexAlphabet = "0123456789abcdef"

func drawHex(length int) (string, error) {
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	digits := make([]byte, length)
	for index, next := range raw {
		digits[index] = hexAlphabet[next&0x0f]
	}
	return string(digits), nil
}

// drawBase64URL : sans remplissage, coupé à length ; chaque caractère porte
// six bits tirés.
func drawBase64URL(length int) (string, error) {
	raw := make([]byte, (length*6+7)/8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw)[:length], nil
}

package agentwire

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Le vecteur fixe de R-D3-10 : la clé privée X25519 de l'agent, la boîte telle
// qu'elle voyage (une chaîne JSON en base64), produite une fois par SealSecret,
// et le clair qu'elle contient. Un changement de primitive, d'étiquette ou de
// forme rend ce test rouge : les ordres déjà en vol ne s'ouvriraient plus.
const (
	vectorPrivateKey = "21edbb63cb5ba1a7aa432164cf84ded23dab18512a57386c9f3e490dc155009a"
	vectorBox        = `"dVZBOOJ4T9a1aEHtuwTiPJqKaWOAW2Wz6amGBpnWOFWpocKboAOqdZhW0zj+ND6/bb/K3gKxins25m1TpPFb1saQl+2LNCX+rpnMu7KoUqqdxaFH4ok="`
	vectorPlaintext  = `{"repo_password":"vecteur-fixe-d3-10"}`
	otherPrivateKey  = "0707070707070707070707070707070707070707070707070707070707070707"
)

func decodeKey(t *testing.T, text string) []byte {
	t.Helper()
	key, err := hex.DecodeString(text)
	if err != nil || len(key) != 32 {
		t.Fatalf("key %q: %v", text, err)
	}
	return key
}

func TestR_D3_10_AFixedBoxOpensToItsPlaintext(t *testing.T) {
	opened, err := OpenSecret(decodeKey(t, vectorPrivateKey), json.RawMessage(vectorBox))
	if err != nil || string(opened) != vectorPlaintext {
		t.Fatalf("opened %q, %v", opened, err)
	}
}

func TestR_D3_10_AFixedBoxDoesNotOpenUnderAnotherKeyOrWithAChangedOctet(t *testing.T) {
	if _, err := OpenSecret(decodeKey(t, otherPrivateKey), json.RawMessage(vectorBox)); !errors.Is(err, ErrSealedSecret) {
		t.Errorf("another key: %v", err)
	}
	var text string
	if err := json.Unmarshal([]byte(vectorBox), &text); err != nil {
		t.Fatal(err)
	}
	box, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{0, 31, 32, len(box) - 1} {
		changed := append([]byte(nil), box...)
		changed[at] ^= 0x01
		encoded, _ := json.Marshal(base64.StdEncoding.EncodeToString(changed))
		if _, err := OpenSecret(decodeKey(t, vectorPrivateKey), encoded); !errors.Is(err, ErrSealedSecret) {
			t.Errorf("octet %d changed: %v", at, err)
		}
	}
	for name, raw := range map[string]string{"not a string": `{"a":1}`, "not base64": `"%%%"`, "empty": `""`} {
		if _, err := OpenSecret(decodeKey(t, vectorPrivateKey), json.RawMessage(raw)); !errors.Is(err, ErrSealedSecret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Un secret de MaxSecretBytes se scelle et s'ouvre ; un octet de plus est
// refusé avant d'être scellé.
func TestR_D3_10_TheBiggestSecretSealsAndOneOctetMoreIsRefused(t *testing.T) {
	private := decodeKey(t, vectorPrivateKey)
	public := publicOf(t, private)
	biggest := json.RawMessage(strings.Repeat("a", MaxSecretBytes))
	sealed, err := SealSecret(public, biggest)
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := OpenSecret(private, sealed); err != nil || string(opened) != string(biggest) {
		t.Fatalf("the biggest secret does not come back: %v", err)
	}
	if _, err := SealSecret(public, json.RawMessage(strings.Repeat("a", MaxSecretBytes+1))); !errors.Is(err, ErrSecretTooLarge) {
		t.Fatalf("one octet more: %v", err)
	}
}

func publicOf(t *testing.T, private []byte) []byte {
	t.Helper()
	key, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return key.PublicKey().Bytes()
}

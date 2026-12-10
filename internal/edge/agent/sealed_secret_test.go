package agent

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// witnessPassword est une valeur témoin : 43 caractères de la forme d'un mot
// de passe de dépôt, qu'aucune autre donnée du test ne porte.
const witnessPassword = "TEMOIN-d3-10-le-secret-ne-sort-pas-du-champ" // gitleaks:allow

func verifyOrder(t *testing.T, seq int64) agentwire.OrderBody {
	t.Helper()
	body := longOrder(seq, agentwire.KindResticVerify, agentwire.ResticVerifyParams{User: "source-1"})
	secret, err := json.Marshal(agentwire.ResticVerifySecret{RepoPassword: witnessPassword})
	if err != nil {
		t.Fatal(err)
	}
	body.Secret = secret
	return body
}

// sealedBody rend le corps tel que le serveur l'écrit : le champ secret scellé.
func sealedBody(t *testing.T, body agentwire.OrderBody) agentwire.OrderBody {
	t.Helper()
	sealed, err := sealOrder(body)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

// withFlippedOctet change un octet de la boîte scellée, puis la réécrit comme
// le serveur l'écrirait.
func withFlippedOctet(t *testing.T, body agentwire.OrderBody) agentwire.OrderBody {
	t.Helper()
	var text string
	if err := json.Unmarshal(body.Secret, &text); err != nil {
		t.Fatal(err)
	}
	box, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	box[len(box)-1] ^= 0x01
	body.Secret, err = json.Marshal(base64.StdEncoding.EncodeToString(box))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// R-D3-10 : le champ secret voyage scellé pour l'agent. Un champ changé d'un
// octet, même re-signé par la clé du serveur, ne s'ouvre pas : bad_order ; un
// champ en clair, scellé pour un autre agent ou pour une autre étiquette non
// plus. Le témoin : le même ordre scellé pour cet agent passe, et son secret
// se lit.
func TestR_D3_10_ASealedFieldThatDoesNotOpenIsRefusedBadOrder(t *testing.T) {
	b := newOrderBenchWithRights(t, []string{"observe", "restic.verify"})
	judged, reason := b.runner.judge(b.signedOrder(t, verifyOrder(t, 1)))
	if reason != "" || judged.Secret != (agentwire.ResticVerifySecret{RepoPassword: witnessPassword}) {
		t.Fatalf("the sealed order does not pass: %+v %q", judged, reason)
	}

	stranger, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := agentwire.SealSecret(stranger.PublicKey().Bytes(), verifyOrder(t, 2).Secret)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]agentwire.OrderBody{
		"one octet changed":            withFlippedOctet(t, sealedBody(t, verifyOrder(t, 2))),
		"in the clear":                 verifyOrder(t, 3),
		"sealed for another agent":     func() agentwire.OrderBody { o := verifyOrder(t, 4); o.Secret = foreign; return o }(),
		"not a sealed box":             func() agentwire.OrderBody { o := verifyOrder(t, 5); o.Secret = json.RawMessage(`"AAAA"`); return o }(),
		"a sealed box that is no text": func() agentwire.OrderBody { o := verifyOrder(t, 6); o.Secret = json.RawMessage(`{"a":1}`); return o }(),
	}
	for name, body := range cases {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		// Re-signé par la clé du serveur : seul le champ est en cause.
		signed := agentwire.SignedOrder{Body: encoded, Signature: ed25519.Sign(b.private, agentwire.OrderSigningBytes(agentwire.OrderVersion, encoded))}
		if _, reason := b.runner.judge(signed); reason != agentwire.ReasonBadOrder {
			t.Errorf("%s: reason %q, want bad_order", name, reason)
		}
	}
}

// Changé sans re-signer, le champ scellé fait refuser l'ordre bad_signature :
// la signature couvre les octets qui voyagent, champ scellé compris.
func TestR_D3_10_AChangedFieldWithoutResigningIsRefusedBadSignature(t *testing.T) {
	b := newOrderBenchWithRights(t, []string{"observe", "restic.verify"})
	signed := b.signedOrder(t, verifyOrder(t, 1))
	var body agentwire.OrderBody
	if err := json.Unmarshal(signed.Body, &body); err != nil {
		t.Fatal(err)
	}
	tampered, err := json.Marshal(withFlippedOctet(t, body))
	if err != nil {
		t.Fatal(err)
	}
	signed.Body = tampered
	if _, reason := b.runner.judge(signed); reason != agentwire.ReasonBadSignature {
		t.Fatalf("reason %q, want bad_signature", reason)
	}
}

// Un agent ré-enrôlé tire une autre paire : un champ scellé pour l'ancienne
// ne s'ouvre plus chez lui (R-B1-18).
func TestR_D3_10_AReenrolledAgentCannotOpenAnOlderField(t *testing.T) {
	first, err := NewIdentity("https://kagu.example.org", "fr", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewIdentity("https://kagu.example.org", "fr", nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(first.SealPublicKey()) == string(second.SealPublicKey()) {
		t.Fatal("a new enrollment drew the same seal key")
	}
	sealed, err := agentwire.SealSecret(first.SealPublicKey(), verifyOrder(t, 1).Secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentwire.OpenSecret(first.SealPrivateKey, sealed); err != nil {
		t.Fatalf("the agent that holds the key does not open it: %v", err)
	}
	if _, err := agentwire.OpenSecret(second.SealPrivateKey, sealed); err == nil {
		t.Fatal("the re-enrolled agent opened a field sealed for its old key")
	}
}

// R-SEC-2 : la valeur témoin d'un déploiement n'est que dans le .env de la
// machine : ni dans le résultat rapporté, ni dans le journal de l'agent, ni
// dans un fichier de son état.
func TestR_SEC_2_TheWitnessIsOnlyInTheEnvOfTheMachine(t *testing.T) {
	f := newDockerFlow(t, "docker.deploy")
	const witness = "valeur-temoin-qui-ne-vit-que-dans-le-env" // gitleaks:allow
	body := longOrder(1, agentwire.KindDockerDeploy, agentwire.DockerParams{
		ServiceID: "svc_1", Project: "nextcloud", Folder: "nextcloud", Compose: testCompose, DataDirs: []string{"app"}, EnvChange: &agentwire.EnvChange{Set: []string{"TEMOIN_SEC_2"}},
	})
	body.Secret, _ = json.Marshal(agentwire.DockerSecret{Set: map[string]string{"TEMOIN_SEC_2": witness}})
	f.runner.receive(f.signed(t, body))
	results := f.until(t, body.RunID)
	if last := results[len(results)-1]; last.State != agentwire.ActionSucceeded {
		t.Fatalf("results %+v", results)
	}

	const needle = "valeur-temoin-qui-ne-vit-que-dans-le-env"
	envPath := f.path("nextcloud", ".env")
	if content, err := os.ReadFile(envPath); err != nil || !strings.Contains(string(content), needle) {
		t.Fatalf("the .env does not hold the witness: %q %v", content, err)
	}
	reported, _ := json.Marshal(results)
	if strings.Contains(string(reported), needle) || strings.Contains(f.logs.String(), needle) {
		t.Fatalf("the witness left the .env:\n%s\n%s", reported, f.logs.String())
	}
	for _, root := range []string{f.stateDir.Name(), f.root} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || path == envPath {
				return err
			}
			content, err := os.ReadFile(path)
			if err == nil && strings.Contains(string(content), needle) {
				t.Errorf("the witness is also in %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

package agentapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/server/servertest"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
	"github.com/ldesfontaine/kagu/internal/wire/judge"
)

// witnessPassword est la valeur témoin posée dans le secret : aucune autre
// donnée du test ne la porte.
const witnessPassword = "TEMOIN-d3-10-le-secret-ne-sort-pas-du-champ" // gitleaks:allow

// capture garde ce que voit qui termine TLS entre l'agent et le serveur : les
// octets de la requête et de la réponse, déchiffrés.
type capture struct {
	mu    sync.Mutex
	bytes bytes.Buffer
}

func (c *capture) Write(data []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes.Write(data)
}

func (c *capture) contains(needle string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Contains(c.bytes.Bytes(), []byte(needle))
}

// teeBody copie ce qui passe vers la capture, au fil de la lecture.
type teeBody struct {
	io.Reader
	io.Closer
}

// tlsProxyTo monte un proxy qui termine TLS devant backend, comme celui de la
// machine Kagu ou d'un CDN : il lit tout ce qui passe, et le garde.
func tlsProxyTo(t *testing.T, backend *httptest.Server, seen *capture) *httptest.Server {
	t.Helper()
	target, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	relay := httputil.NewSingleHostReverseProxy(target)
	relay.FlushInterval = -1
	relay.ModifyResponse = func(response *http.Response) error {
		response.Body = teeBody{Reader: io.TeeReader(response.Body, seen), Closer: response.Body}
		return nil
	}
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dump, _ := httputil.DumpRequest(r, true)
		_, _ = seen.Write(dump)
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	return proxy
}

// openStreamThrough ouvre le flux d'un agent à travers le proxy, et rend le
// lecteur de l'événement qui suit la session.
func openStreamThrough(t *testing.T, proxy *httptest.Server, machineID string, private ed25519.PrivateKey) (*bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request := servertest.SignedStreamRequest(t, proxy.URL, machineID, private, servertest.NewNonce(t)).WithContext(ctx)
	response, err := proxy.Client().Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("stream: %d", response.StatusCode)
	}
	t.Cleanup(func() { response.Body.Close() })
	reader := bufio.NewReader(response.Body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if strings.HasPrefix(line, "data: ") {
			return reader, cancel
		}
	}
}

// R-D3-10 : une capture du flux entre l'agent et le serveur, prise derrière le
// proxy qui termine TLS, ne contient aucune valeur témoin posée dans le secret
// d'un ordre ; l'agent, lui, l'ouvre après avoir vérifié la signature. R-SEC-2 :
// côté serveur, le témoin ne se retrouve dans aucun fichier de l'état.
func TestR_D3_10_ACaptureBehindTheTLSProxyHoldsNoWitness(t *testing.T) {
	b := newBench(t)
	key := action.GenerateKey()
	b.actions.SetKey(key)
	b.actions.SetCommander(streamCommander{machines: b.machines})
	enrolled, private := b.enroll(t, "sealed", remoteID)

	backend := httptest.NewServer(b)
	t.Cleanup(backend.Close)
	var seen capture
	proxy := tlsProxyTo(t, backend, &seen)
	reader, cancel := openStreamThrough(t, proxy, enrolled.ID, private)
	defer cancel()

	params, err := json.Marshal(agentwire.ResticVerifyParams{User: "source-1"})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := json.Marshal(agentwire.ResticVerifySecret{RepoPassword: witnessPassword})
	if err != nil {
		t.Fatal(err)
	}
	run, err := b.actions.SendForService(context.Background(), action.ServiceOrder{
		MachineID: enrolled.ID, Kind: agentwire.KindResticVerify, Params: params, Secret: secret, SecretLabel: "repo_password",
	})
	if err != nil || run.State != action.StateSent {
		t.Fatalf("restic.verify: %+v %v", run, err)
	}
	signed := nextOrder(t, reader)

	if !seen.contains("event: order") {
		t.Fatal("the capture saw no order: the test proves nothing")
	}
	if seen.contains(witnessPassword) || bytes.Contains(signed.Body, []byte(witnessPassword)) {
		t.Fatal("the witness crossed the TLS-terminating proxy in the clear")
	}

	// L'agent : la signature d'abord, puis le champ scellé s'ouvre avec sa clé.
	public, _, _ := b.actions.ServerKey()
	policy := agentpolicy.Policy{MachineID: enrolled.ID, ServerKeys: [][]byte{public}, Rights: []agentpolicy.Capability{{Name: agentpolicy.CapabilityResticVerify}}}
	verdict := judge.Judge(signed, policy, storetest.SealKey.Bytes(), testNow)
	if verdict.Reason != "" || verdict.Order.Secret != (agentwire.ResticVerifySecret{RepoPassword: witnessPassword}) {
		t.Fatalf("the agent does not read its order: %+v", verdict)
	}

	// Le serveur ne garde pas le témoin : ni dans la base, ni dans son état.
	err = fs.WalkDir(b.stateDir.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(b.stateDir.FS(), path)
		if err == nil && bytes.Contains(content, []byte(witnessPassword)) {
			t.Errorf("the server kept the witness in %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Un agent qui n'annonce pas sealed_secret@1, ou dont le serveur n'a pas la clé
// de scellement, ne reçoit aucun ordre à secret : refusé avant d'être écrit.
func TestR_D3_10_AnAgentThatDoesNotAnnounceSealedSecretGetsNoSecretOrder(t *testing.T) {
	b := newBench(t)
	b.actions.SetCommander(streamCommander{machines: b.machines})
	enrolled, private := b.enroll(t, "unsealed", remoteID)
	withoutSeal := strings.ReplaceAll(agentwire.AnnouncedKinds().Format(), agentwire.SealedSecretKind+"@1", "")
	withoutSeal = strings.Trim(strings.ReplaceAll(withoutSeal, ",,", ","), ",")
	_, _, _, cancel := servertest.OpenStreamAnnouncing(t, b, enrolled.ID, private, withoutSeal)
	defer cancel()

	params, _ := json.Marshal(agentwire.ResticVerifyParams{User: "source-1"})
	secret, _ := json.Marshal(agentwire.ResticVerifySecret{RepoPassword: witnessPassword})
	_, err := b.actions.SendForService(context.Background(), action.ServiceOrder{
		MachineID: enrolled.ID, Kind: agentwire.KindResticVerify, Params: params, Secret: secret, SecretLabel: "repo_password",
	})
	if !errors.Is(err, action.ErrAgentOutdated) {
		t.Fatalf("an agent without sealed_secret@1 received a secret order: %v", err)
	}
	runs, err := b.db.ListActionRuns(context.Background(), action.Query{MachineID: enrolled.ID, Limit: 10})
	if err != nil || len(runs) != 0 {
		t.Fatalf("a refused order was written: %v %v", runs, err)
	}
}

// Un agent enrôlé sans clé de scellement (d'avant R-B1-18) n'en reçoit pas non
// plus, même s'il annonce tout.
func TestR_D3_10_AnAgentWithoutASealKeyGetsNoSecretOrder(t *testing.T) {
	b := newBench(t)
	b.actions.SetCommander(streamCommander{machines: b.machines})
	ctx := context.Background()
	cleartext, _, err := b.machines.CreateToken(ctx, "old", machine.RoleGeneric, nil)
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := b.machines.Enroll(ctx, machine.Enrollment{
		MachineID: remoteID, PublicKey: public, Token: cleartext,
		Hostname: "old", Address: "203.0.113.114", OS: "Debian 12", Arch: "amd64", AgentVersion: "v0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, cancel := b.openStream(t, enrolled.ID, private)
	defer cancel()

	params, _ := json.Marshal(agentwire.ResticVerifyParams{User: "source-1"})
	secret, _ := json.Marshal(agentwire.ResticVerifySecret{RepoPassword: witnessPassword})
	_, err = b.actions.SendForService(ctx, action.ServiceOrder{
		MachineID: enrolled.ID, Kind: agentwire.KindResticVerify, Params: params, Secret: secret, SecretLabel: "repo_password",
	})
	if key, _ := refusal.KeyOf(err); !errors.Is(err, action.ErrAgentUnsealed) || key != "action.agent_unsealed" {
		t.Fatalf("an agent without a seal key: %v (key %q), want action.agent_unsealed", err, key)
	}
	if runs, err := b.db.ListActionRuns(ctx, action.Query{MachineID: enrolled.ID, Limit: 10}); err != nil || len(runs) != 0 {
		t.Fatalf("a refused order was written: %v %v", runs, err)
	}
}

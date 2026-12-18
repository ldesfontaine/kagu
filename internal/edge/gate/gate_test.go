package gate

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const benchMachineID = "11111111-2222-4333-8444-555555555555"

var benchNow = time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

// bench est une porte à l'essai : la politique et la clé du serveur qu'elle
// accepte, le dossier de ses ordres servis, ce qu'elle a écrit au journal.
type bench struct {
	t       *testing.T
	private ed25519.PrivateKey
	policy  agentpolicy.Policy
	options Options
	now     time.Time
	mu      sync.Mutex
	journal []string
	served  []string
}

func newBench(t *testing.T, rights string) *bench {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := agentpolicy.ParseCapabilities(rights)
	if err != nil {
		t.Fatal(err)
	}
	b := &bench{
		t: t, private: private, now: benchNow,
		policy: agentpolicy.Policy{MachineID: benchMachineID, ServerKeys: [][]byte{public}, Rights: capabilities},
	}
	uid := uint32(os.Getuid()) // #nosec G115 -- un uid.
	b.options = Options{
		Version: "v9.9.9",
		// Le compte de l'agent est celui du test : le pair réel de la paire de sockets.
		AgentUID: func() (uint32, error) { return uid, nil },
		Policy:   func(agentpolicy.Clock) (agentpolicy.Policy, error) { return b.policy, nil },
		Clock:    func() agentpolicy.Clock { return agentpolicy.Clock{Now: b.now} },
		Served:   Served{Dir: filepath.Join(t.TempDir(), "gate"), Owner: uid},
		Audit: func(line string) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.journal = append(b.journal, line)
			return nil
		},
		// Le geste de l'essai naît d'un ordre agent.ping et note ce qu'il a servi.
		Handlers: map[string]Handler{GestureShell: {Kinds: []agentwire.Kind{agentwire.KindAgentPing}, Serve: func(_ context.Context, call Call) string {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.served = append(b.served, call.Verdict.Body.RunID)
			return ""
		}}},
	}
	return b
}

func (b *bench) ping(runID string) agentwire.OrderBody {
	return agentwire.OrderBody{
		V: agentwire.OrderVersion, RunID: runID, MachineID: benchMachineID, AgentID: "agt_1", Kind: agentwire.KindAgentPing,
		NotAfter: b.now.Add(time.Minute).Unix(), Seq: 1, Actor: "lucas", Level: 3,
	}
}

func (b *bench) sign(body agentwire.OrderBody, signer ed25519.PrivateKey) *agentwire.SignedOrder {
	b.t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		b.t.Fatal(err)
	}
	return &agentwire.SignedOrder{Body: encoded, Signature: ed25519.Sign(signer, agentwire.OrderSigningBytes(agentwire.OrderVersion, encoded))}
}

func socketPair(t *testing.T) (client, server net.Conn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	for _, fd := range fds {
		file := os.NewFile(uintptr(fd), "gate-pair") // #nosec G115 -- un descripteur.
		conn, err := net.FileConn(file)
		_ = file.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		conns = append(conns, conn)
	}
	return conns[0], conns[1]
}

// askLine écrit la ligne et rend la réponse ; la porte sert l'autre bout.
func (b *bench) askLine(line string) Response {
	b.t.Helper()
	client, server := socketPair(b.t)
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), server, b.options)
		_ = server.Close()
	}()
	// Une porte qui refuse le pair répond sans lire la ligne puis ferme :
	// l'écriture peut trouver le bout fermé, la réponse reste à lire.
	if _, err := client.Write([]byte(line)); err != nil && !errors.Is(err, syscall.EPIPE) {
		b.t.Fatal(err)
	}
	answer, err := bufio.NewReader(client).ReadBytes('\n')
	if err != nil {
		b.t.Fatalf("no answer: %v", err)
	}
	if err := <-done; err != nil {
		b.t.Fatalf("serve: %v", err)
	}
	var response Response
	if err := json.Unmarshal(answer, &response); err != nil {
		b.t.Fatalf("answer %q: %v", answer, err)
	}
	return response
}

func (b *bench) ask(request Request) Response {
	b.t.Helper()
	line, err := json.Marshal(request)
	if err != nil {
		b.t.Fatal(err)
	}
	return b.askLine(string(line) + "\n")
}

func (b *bench) refusedWith(request Request, reason string) {
	b.t.Helper()
	if got := b.ask(request); got.Result != RefusedResult(reason) {
		b.t.Fatalf("result %q, want %q", got.Result, RefusedResult(reason))
	}
}

// R-A5-5 : la porte juge l'identifiant du compte qui l'appelle, jamais son
// groupe. Le pair de l'essai est celui de la paire de sockets, le compte du
// test, qui tient ici la place de « serve » : membre du groupe de la socket
// (B1 le lui donne pour la socket des agents locaux), il la peut ouvrir ;
// la porte ne l'admet pas, quel que soit son groupe.
func TestR_A5_5_APeerOfAnotherUIDIsRefusedEvenInTheGroup(t *testing.T) {
	b := newBench(t, "")
	hello := Request{Gesture: GestureHello}
	if got := b.ask(hello); got.Result != ResultOK {
		t.Fatalf("the agent account is refused: %+v", got)
	}
	// Le compte de l'agent est un autre uid que celui du pair.
	other := uint32(os.Getuid()) + 1 // #nosec G115 -- un uid.
	b.options.AgentUID = func() (uint32, error) { return other, nil }
	for _, request := range []Request{hello, {Gesture: GestureShell, Order: b.sign(b.ping("run-peer"), b.private)}} {
		b.refusedWith(request, agentwire.ReasonGateDenied)
	}
	if len(b.served) != 0 {
		t.Fatalf("a gesture ran for a peer of another uid: %v", b.served)
	}
	// Un compte de l'agent introuvable refuse aussi : rien ne s'admet par défaut.
	b.options.AgentUID = func() (uint32, error) { return 0, errors.New("no such user") }
	b.refusedWith(hello, agentwire.ReasonGateDenied)
	// Ni le pair ni le refus ne se lisent dans le groupe : le source de la porte
	// ne demande jamais ses groupes à un compte.
	assertSourceNeverReadsGroups(t)
}

func assertSourceNeverReadsGroups(t *testing.T) {
	t.Helper()
	forEachSource(t, func(path string, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if ok && slices.Contains([]string{"LookupGroup", "LookupGroupId", "GroupIds", "Getgroups", "Gid"}, selector.Sel.Name) {
				t.Errorf("%s reads a group (%s): the gate judges the uid, never the group", path, selector.Sel.Name)
			}
			return true
		})
	})
}

func forEachSource(t *testing.T, visit func(path string, file *ast.File)) {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		visit(path, file)
	}
}

// R-A5-2 : cinq gestes, liste fermée ; tout autre nom est refusé, « hello »
// dit ceux que la porte sert.
func TestR_A5_2_OnlyTheFiveGesturesOfTheClosedListAreKnown(t *testing.T) {
	want := []string{"shell", "network.private.apply", "network.private.status", "ssh_keys.read", "vzdump"}
	if got := Gestures(); !slices.Equal(got, want) {
		t.Fatalf("gestures %v, want %v", got, want)
	}
	b := newBench(t, "")
	for _, name := range []string{"exec", "shell ", "Shell", "network.private", "hello2", "../shell", "", "terminal.open", "agent.ping"} {
		b.refusedWith(Request{Gesture: name}, ReasonUnknownGesture)
	}
	// Un geste de la liste que la porte ne sert pas encore : sa version est trop ancienne.
	b.refusedWith(Request{Gesture: GestureVzdump}, agentwire.ReasonNotImplemented)
	hello := b.ask(Request{Gesture: GestureHello})
	if hello.Result != ResultOK || hello.Version != "v9.9.9" || !slices.Equal(hello.Gestures, []string{GestureShell}) {
		t.Fatalf("hello %+v", hello)
	}
	if got := b.ask(Request{Gesture: GestureHello, Order: b.sign(b.ping("run-x"), b.private)}); got.Result != RefusedResult(ReasonBadRequest) {
		t.Fatalf("hello with an order: %+v", got)
	}
	if len(b.served) != 0 {
		t.Fatalf("a refused name ran a gesture: %v", b.served)
	}
}

// R-A5-2 : la demande se lit strictement : une clé de plus, une seconde ligne,
// un texte qui n'est pas la forme canonique ne passent pas.
func TestR_A5_2_ARequestIsReadStrictly(t *testing.T) {
	b := newBench(t, "")
	for _, line := range []string{
		"\n",
		"not json\n",
		`{"gesture":"hello","extra":1}` + "\n",
		`{ "gesture": "hello" }` + "\n",
		`{"gesture":"hello"}`, // sans fin de ligne : la connexion se ferme avant
		strings.Repeat("a", maxRequestBytes+10) + "\n",
	} {
		client, server := socketPair(t)
		done := make(chan error, 1)
		go func() {
			done <- Serve(context.Background(), server, b.options)
			_ = server.Close()
		}()
		_, _ = client.Write([]byte(line))
		if strings.HasSuffix(line, "}") {
			_ = client.(*net.UnixConn).CloseWrite()
		}
		answer, err := bufio.NewReader(client).ReadBytes('\n')
		if err != nil {
			t.Fatalf("%q: no answer: %v", line[:min(len(line), 20)], err)
		}
		if !strings.Contains(string(answer), RefusedResult(ReasonBadRequest)) {
			t.Errorf("%q answered %s", line[:min(len(line), 20)], answer)
		}
		<-done
	}
}

// R-A5-3 : la porte refait tout le jugement de l'ordre, sans rien croire de
// ce que l'agent lui dit : signature, machine, échéance, droit, rejeu.
func TestR_A5_3_TheGateJudgesTheSignedOrderItself(t *testing.T) {
	b := newBench(t, "")
	shell := func(order *agentwire.SignedOrder) Request { return Request{Gesture: GestureShell, Order: order} }
	_, stranger, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b.refusedWith(shell(b.sign(b.ping("run-forged"), stranger)), agentwire.ReasonBadSignature)

	wrongMachine := b.ping("run-machine")
	wrongMachine.MachineID = "99999999-2222-4333-8444-555555555555"
	b.refusedWith(shell(b.sign(wrongMachine, b.private)), agentwire.ReasonWrongMachine)

	expired := b.ping("run-expired")
	expired.NotAfter = b.now.Add(-time.Second).Unix()
	b.refusedWith(shell(b.sign(expired, b.private)), agentwire.ReasonExpired)

	// Un genre dont la politique ne porte pas le droit.
	rightless := b.ping("run-right")
	rightless.Kind = agentwire.KindAgentUpdate
	rightless.Params = json.RawMessage(`{"version":"v0.0.2","parcel":"p","binary":"b","files":[]}`)
	b.options.Handlers[GestureShell] = Handler{Kinds: []agentwire.Kind{agentwire.KindAgentUpdate}, Serve: b.options.Handlers[GestureShell].Serve}
	got := b.ask(shell(b.sign(rightless, b.private)))
	if !strings.HasPrefix(got.Result, RefusedResult(agentwire.ReasonRightMissing)) {
		t.Fatalf("an order without its right: %q", got.Result)
	}
	b.options.Handlers[GestureShell] = Handler{Kinds: []agentwire.Kind{agentwire.KindAgentPing}, Serve: b.options.Handlers[GestureShell].Serve}

	// Un ordre d'un autre genre que celui du geste, dont la politique porte le droit.
	holder := newBench(t, "agent.update")
	other := holder.ping("run-kind")
	other.Kind = agentwire.KindAgentRollback
	holder.refusedWith(shell(holder.sign(other, holder.private)), agentwire.ReasonUnknownKind)

	// Un ordre sans ordre, ou une lecture de politique qui échoue.
	b.refusedWith(shell(nil), ReasonBadRequest)
	b.options.Policy = func(agentpolicy.Clock) (agentpolicy.Policy, error) {
		return agentpolicy.Policy{}, agentpolicy.ErrUnreadable
	}
	b.refusedWith(shell(b.sign(b.ping("run-policy"), b.private)), ReasonPolicyUnreadable)
	b.options.Policy = func(agentpolicy.Clock) (agentpolicy.Policy, error) { return b.policy, nil }

	if len(b.served) != 0 {
		t.Fatalf("a refused order ran: %v", b.served)
	}
	if got := b.ask(shell(b.sign(b.ping("run-good"), b.private))); got.Result != ResultOK {
		t.Fatalf("a good order is refused: %+v", got)
	}
	if !slices.Equal(b.served, []string{"run-good"}) {
		t.Fatalf("served %v", b.served)
	}
	// Le même run_id deux fois : le second est refusé.
	b.refusedWith(shell(b.sign(b.ping("run-good"), b.private)), agentwire.ReasonReplayed)
	if len(b.served) != 1 {
		t.Fatalf("a replayed order ran again: %v", b.served)
	}
}

// R-A5-4 : un run_id revu est refusé ; après la purge de la liste, un ordre
// dont l'échéance précède la purge est refusé même si son run_id n'y est plus :
// une horloge reculée ne fait pas revivre un ordre gardé (N-F5).
func TestR_A5_4_TheHorizonRefusesAnOrderOlderThanThePurge(t *testing.T) {
	b := newBench(t, "")
	shell := func(runID string, notAfter time.Time) Request {
		body := b.ping(runID)
		body.NotAfter = notAfter.Unix()
		return Request{Gesture: GestureShell, Order: b.sign(body, b.private)}
	}
	// Un ordre gardé par un agent pris, valable dix minutes, servi une fois.
	kept := shell("run-kept", benchNow.Add(10*time.Minute))
	if got := b.ask(kept); got.Result != ResultOK {
		t.Fatalf("first service: %+v", got)
	}
	b.refusedWith(kept, agentwire.ReasonReplayed)

	// Vingt minutes plus tard, un autre ordre est servi : la liste est purgée
	// de run-kept, dont l'échéance est passée ; l'horizon monte à cet instant.
	b.now = benchNow.Add(20 * time.Minute)
	if got := b.ask(shell("run-later", b.now.Add(time.Minute))); got.Result != ResultOK {
		t.Fatalf("later service: %+v", got)
	}
	state, err := readServedFile(b.options.Served)
	if err != nil {
		t.Fatal(err)
	}
	if _, listed := state.Runs["run-kept"]; listed || state.Horizon != b.now.Unix() {
		t.Fatalf("the list was not purged: %+v", state)
	}

	// L'horloge est reculée d'une heure : run-kept n'est plus dans la liste,
	// son échéance n'est pas passée pour la machine. Le juge le laisserait
	// passer ; l'horizon le refuse.
	b.now = benchNow.Add(5 * time.Minute)
	b.refusedWith(kept, agentwire.ReasonReplayed)
	if slices.Contains(b.served[1:], "run-kept") {
		t.Fatalf("a purged order lived again: %v", b.served)
	}
	// Un ordre neuf, d'une échéance après l'horizon, passe encore.
	if got := b.ask(shell("run-new", benchNow.Add(30*time.Minute))); got.Result != ResultOK {
		t.Fatalf("a new order after the horizon is refused: %+v", got)
	}
	// L'horizon ne recule pas avec l'horloge.
	if after, _ := readServedFile(b.options.Served); after.Horizon < state.Horizon {
		t.Fatalf("the horizon went back: %d then %d", state.Horizon, after.Horizon)
	}
}

func readServedFile(served Served) (servedState, error) {
	dir, err := os.OpenRoot(served.Dir)
	if err != nil {
		return servedState{}, err
	}
	defer dir.Close()
	return readServed(dir)
}

// R-A5-4 : la liste vit dans un dossier à root, fermé aux autres. Un dossier
// que quelqu'un d'autre possède, ou ouvert au groupe, n'est pas cru ; la
// liste qui ne s'écrit pas (disque plein) refuse : rien ne s'exécute sans trace.
func TestR_A5_4_TheServedRunsLiveInTheDirectoryOfRootAndRefuseWhenTheyCannotBeKept(t *testing.T) {
	b := newBench(t, "")
	order := Request{Gesture: GestureShell, Order: b.sign(b.ping("run-state"), b.private)}

	b.options.Served.Owner = uint32(os.Getuid()) + 1 // #nosec G115 -- un uid.
	b.refusedWith(order, agentwire.ReasonStateUnwritable)
	b.options.Served.Owner = uint32(os.Getuid()) // #nosec G115 -- un uid.

	if err := os.MkdirAll(b.options.Served.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b.options.Served.Dir, 0o770); err != nil { // #nosec G302 -- le défaut que l'essai provoque.
		t.Fatal(err)
	}
	b.refusedWith(order, agentwire.ReasonStateUnwritable)
	if err := os.Chmod(b.options.Served.Dir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Une liste abîmée n'est pas une liste vide : ce serait tout rejouer.
	if err := os.WriteFile(filepath.Join(b.options.Served.Dir, servedFile), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.refusedWith(order, agentwire.ReasonStateUnwritable)
	if err := os.Remove(filepath.Join(b.options.Served.Dir, servedFile)); err != nil {
		t.Fatal(err)
	}
	if len(b.served) != 0 {
		t.Fatalf("an order ran without a trace: %v", b.served)
	}
	if got := b.ask(order); got.Result != ResultOK {
		t.Fatalf("a healthy state refuses: %+v", got)
	}
	info, err := os.Stat(filepath.Join(b.options.Served.Dir, servedFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("served file: %v %v", info, err)
	}
}

// R-A5-4 : les connexions sont des processus qui se disputent la liste : le
// même run_id servi en même temps ne l'est qu'une fois.
func TestR_A5_4_TwoConnectionsRacingForTheSameRunServeItOnce(t *testing.T) {
	b := newBench(t, "")
	request := Request{Gesture: GestureShell, Order: b.sign(b.ping("run-race"), b.private)}
	results := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- b.ask(request).Result
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for result := range results {
		if result == ResultOK {
			accepted++
		}
	}
	if accepted != 1 {
		t.Fatalf("%d connections served the same run", accepted)
	}
}

// R-A5-7 : chaque geste laisse une ligne au journal avec le run_id et
// l'acteur, ses refus aussi ; ce que le serveur a écrit n'y casse pas la ligne.
func TestR_A5_7_EveryGestureLeavesALineWithTheRunAndTheActor(t *testing.T) {
	b := newBench(t, "")
	body := b.ping("run-journal")
	body.Actor = "lucas\nfake line"
	if got := b.ask(Request{Gesture: GestureShell, Order: b.sign(body, b.private)}); got.Result != ResultOK {
		t.Fatalf("served: %+v", got)
	}
	b.refusedWith(Request{Gesture: "exec"}, ReasonUnknownGesture)
	if len(b.journal) != 3 {
		t.Fatalf("journal: %q", b.journal)
	}
	for _, line := range b.journal {
		if strings.Contains(line, "\n") || !strings.HasPrefix(line, "gate ") {
			t.Errorf("line %q", line)
		}
	}
	accepted, finished, refused := b.journal[0], b.journal[1], b.journal[2]
	for _, want := range []string{`gesture="shell"`, `actor="lucas\nfake line"`, `run_id="run-journal"`, `level=3`} {
		if !strings.Contains(accepted, want) || !strings.Contains(finished, want) {
			t.Errorf("missing %s in %q / %q", want, accepted, finished)
		}
	}
	if !strings.Contains(accepted, `result="accepted"`) || !strings.Contains(finished, `result="ok"`) {
		t.Errorf("results: %q / %q", accepted, finished)
	}
	if !strings.Contains(refused, `result="refused:unknown_gesture"`) || !strings.Contains(refused, `actor="uid:`) {
		t.Errorf("refusal line %q", refused)
	}
}

// B-9, B-11 : le paquet n'a pas de jugement à lui. Il appelle peercred.Peer
// pour l'appelant et judge.Judge pour l'ordre ; il ne vérifie aucune signature,
// ne compare aucun droit ni aucune ancre, et ne nomme aucune fonction de
// jugement.
func TestR_A5_3_TheGateHasNoJudgmentOfItsOwn(t *testing.T) {
	calls := map[string]bool{}
	forEachSource(t, func(path string, file *ast.File) {
		for _, spec := range file.Imports {
			switch strings.Trim(spec.Path.Value, `"`) {
			case "crypto/ed25519", "crypto/hmac", "crypto/subtle", "github.com/ldesfontaine/kagu/internal/fact/anchor":
				t.Errorf("%s imports %s: the gate judges by judge.Judge, not by itself", path, spec.Path.Value)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.FuncDecl:
				if name := typed.Name.Name; strings.HasPrefix(name, "Judge") || strings.HasPrefix(name, "Verify") || strings.HasPrefix(name, "Covers") {
					t.Errorf("%s declares %s: a judgment of the gate's own", path, name)
				}
			case *ast.SelectorExpr:
				if pkg, ok := typed.X.(*ast.Ident); ok {
					calls[pkg.Name+"."+typed.Sel.Name] = true
					if pkg.Name == "agentpolicy" && typed.Sel.Name == "Covers" {
						t.Errorf("%s calls agentpolicy.Covers: the right is judged by judge.Judge", path)
					}
				}
			}
			return true
		})
	})
	for _, want := range []string{"peercred.Peer", "judge.Judge"} {
		if !calls[want] {
			t.Errorf("the gate does not call %s", want)
		}
	}
}

// R-A5-1 : la porte n'ouvre aucune connexion réseau ; son source ne nomme
// aucune fonction qui en ouvre.
func TestR_A5_1_TheGateSourceOpensNoNetworkConnection(t *testing.T) {
	forbidden := []string{"Dial", "DialTimeout", "DialContext", "Listen", "ListenTCP", "ListenPacket", "ListenUDP", "Get", "Post", "ListenAndServe"}
	forEachSource(t, func(path string, file *ast.File) {
		for _, spec := range file.Imports {
			if strings.Trim(spec.Path.Value, `"`) == "net/http" {
				t.Errorf("%s imports net/http", path)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "net" && slices.Contains(forbidden, selector.Sel.Name) {
				t.Errorf("%s calls net.%s", path, selector.Sel.Name)
			}
			return true
		})
	})
}

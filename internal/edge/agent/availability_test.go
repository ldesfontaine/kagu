package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/gate"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/wait/waittest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// fakeDisk juge un chemin sans toucher au disque : ce que stat en dit, ce
// qu'access répond pour un dossier qui existe.
type fakeDisk struct {
	entries map[string]fs.FileInfo
	errors  map[string]error
	denied  map[string]error
}

type fakeInfo struct {
	fs.FileInfo
	dir bool
}

func (f fakeInfo) IsDir() bool { return f.dir }

func (d fakeDisk) stat(path string) (fs.FileInfo, error) {
	if err, found := d.errors[path]; found {
		return nil, err
	}
	if info, found := d.entries[path]; found {
		return info, nil
	}
	return nil, &fs.PathError{Op: "stat", Path: path, Err: syscall.ENOENT}
}

func (d fakeDisk) access(path string) error {
	return d.denied[path]
}

func dirs(paths ...string) map[string]fs.FileInfo {
	entries := map[string]fs.FileInfo{}
	for _, path := range paths {
		entries[path] = fakeInfo{dir: true}
	}
	return entries
}

// Le jugement d'un dossier : la raison dit ce qui manque, et laisse faire ce
// qui peut l'être. Chaque cas est un refus que la machine donne vraiment.
func TestJudgeWritable_NamesWhatTheAccountLacks(t *testing.T) {
	cases := map[string]struct {
		disk fakeDisk
		path string
		want string
	}{
		"a folder the account writes": {
			disk: fakeDisk{entries: dirs("/srv/backups")}, path: "/srv/backups", want: "",
		},
		"a folder owned by another account": {
			disk: fakeDisk{entries: dirs("/srv/backups"), denied: map[string]error{"/srv/backups": syscall.EACCES}},
			path: "/srv/backups", want: agentwire.ReasonPathDenied,
		},
		"a folder refused by EPERM": {
			disk: fakeDisk{entries: dirs("/srv/backups"), denied: map[string]error{"/srv/backups": syscall.EPERM}},
			path: "/srv/backups", want: agentwire.ReasonPathDenied,
		},
		"a read-only mount is not the account's fault": {
			disk: fakeDisk{entries: dirs("/srv/backups"), denied: map[string]error{"/srv/backups": syscall.EROFS}},
			path: "/srv/backups", want: agentwire.ReasonPathUnwritable,
		},
		"a folder to create under a parent the account writes": {
			disk: fakeDisk{entries: dirs("/srv")}, path: "/srv/workspace", want: "",
		},
		"a folder to create under a parent it does not own": {
			disk: fakeDisk{entries: dirs("/srv"), denied: map[string]error{"/srv": syscall.EACCES}},
			path: "/srv/workspace", want: agentwire.ReasonPathDenied,
		},
		"the nearest parent is the one judged, deep below": {
			disk: fakeDisk{entries: dirs("/srv", "/srv/a"), denied: map[string]error{"/srv/a": syscall.EACCES}},
			path: "/srv/a/b/c/d", want: agentwire.ReasonPathDenied,
		},
		"the nearest parent on a read-only mount": {
			disk: fakeDisk{entries: dirs("/srv"), denied: map[string]error{"/srv": syscall.EROFS}},
			path: "/srv/a/b", want: agentwire.ReasonPathUnwritable,
		},
		"a parent that cannot even be crossed": {
			disk: fakeDisk{errors: map[string]error{"/srv/private/backups": &fs.PathError{Op: "stat", Err: syscall.EACCES}}},
			path: "/srv/private/backups", want: agentwire.ReasonPathDenied,
		},
		"a symbolic loop is not a permission": {
			disk: fakeDisk{errors: map[string]error{"/srv/loop": &fs.PathError{Op: "stat", Err: syscall.ELOOP}}},
			path: "/srv/loop", want: agentwire.ReasonPathUnwritable,
		},
		"a file where a folder is needed": {
			disk: fakeDisk{entries: map[string]fs.FileInfo{"/srv/backups": fakeInfo{dir: false}}},
			path: "/srv/backups", want: agentwire.ReasonPathUnwritable,
		},
		"nothing exists up to the root": {
			disk: fakeDisk{}, path: "/srv/backups", want: agentwire.ReasonPathUnwritable,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := judgeWritable(c.path, c.disk.stat, c.disk.access); got != c.want {
				t.Errorf("judged %q, want %q", got, c.want)
			}
		})
	}
}

// Sur le vrai disque : ce que le compte du test peut écrire, et, hors root,
// ce qu'il ne peut pas.
func TestWritableOrCreatable_OnTheRealDisk(t *testing.T) {
	dir := t.TempDir()
	if got := writableOrCreatable(dir); got != "" {
		t.Errorf("a folder of the account: %q", got)
	}
	if got := writableOrCreatable(filepath.Join(dir, "a", "b")); got != "" {
		t.Errorf("a folder to create: %q", got)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := writableOrCreatable(file); got != agentwire.ReasonPathUnwritable {
		t.Errorf("a file: %q", got)
	}
	if got := writableOrCreatable(filepath.Join(file, "below")); got != agentwire.ReasonPathUnwritable {
		t.Errorf("below a file: %q", got)
	}
	// Un lien vers un dossier du compte se suit, comme os.OpenRoot le suit.
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if got := writableOrCreatable(link); got != "" {
		t.Errorf("a link to a folder of the account: %q", got)
	}
}

func TestWritableOrCreatable_ARealFolderTheAccountDoesNotOwn(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere: the refusal cannot be produced by the disk")
	}
	dir := t.TempDir()
	closed := filepath.Join(dir, "closed")
	if err := os.Mkdir(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if got := writableOrCreatable(closed); got != agentwire.ReasonPathDenied {
		t.Errorf("a read-only folder: %q", got)
	}
	if got := writableOrCreatable(filepath.Join(closed, "new", "deep")); got != agentwire.ReasonPathDenied {
		t.Errorf("a folder to create inside it: %q", got)
	}
	shut := filepath.Join(dir, "shut")
	if err := os.Mkdir(shut, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o700) })
	if got := writableOrCreatable(filepath.Join(shut, "below")); got != agentwire.ReasonPathDenied {
		t.Errorf("below a folder that cannot be crossed: %q", got)
	}
}

// listenOn ouvre une vraie socket unix sous un chemin court (la limite d'une
// socket est d'une centaine d'octets, plus court que t.TempDir()).
func listenOn(t *testing.T) (string, *net.UnixListener) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700); _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			_ = connection.Close()
		}
	}()
	return path, listener
}

func TestDockerReason_SaysWhyTheAccountCannotUseDocker(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	socket, listener := listenOn(t)

	if got := dockerReason(context.Background(), binary, socket); got != "" {
		t.Errorf("a socket that answers: %q", got)
	}
	if got := dockerReason(context.Background(), filepath.Join(t.TempDir(), "absent"), socket); got != agentwire.ReasonDockerMissing {
		t.Errorf("no program: %q", got)
	}
	// À côté de la socket qui écoute : sous t.TempDir() le chemin dépasse les
	// 108 octets d'une socket quand TMPDIR est long, et l'ouverture rend EINVAL.
	absent := filepath.Join(filepath.Dir(socket), "absent.sock")
	if got := dockerReason(context.Background(), binary, absent); got != agentwire.ReasonDockerMissing {
		t.Errorf("no socket: %q", got)
	}
	// Docker arrêté : la socket est là, plus personne n'écoute. Ce n'est pas un
	// droit qui manque, compose up le dira.
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if got := dockerReason(context.Background(), binary, socket); got != "" {
		t.Errorf("a stopped daemon is not a missing right: %q", got)
	}
}

func TestDockerReason_ASocketClosedToTheAccount(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens any socket: see TestDockerReasonOf_TranslatesTheDialErrors")
	}
	binary := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(binary, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	socket, _ := listenOn(t)
	if err := os.Chmod(socket, 0o000); err != nil {
		t.Fatal(err)
	}
	if got := dockerReason(context.Background(), binary, socket); got != agentwire.ReasonDockerDenied {
		t.Errorf("a socket closed to the account: %q", got)
	}
}

// Les erreurs d'ouverture fabriquées, pour ne pas dépendre du compte qui lance
// les tests : root ouvre toute socket, la CI tourne sans privilège.
func TestDockerReasonOf_TranslatesTheDialErrors(t *testing.T) {
	denied := &net.OpError{Op: "dial", Net: "unix", Err: &os.SyscallError{Syscall: "connect", Err: syscall.EACCES}}
	cases := map[string]struct {
		err  error
		want string
	}{
		"opened":          {nil, ""},
		"permission":      {denied, agentwire.ReasonDockerDenied},
		"wrapped denied":  {fmt.Errorf("dial: %w", denied), agentwire.ReasonDockerDenied},
		"fs permission":   {fs.ErrPermission, agentwire.ReasonDockerDenied},
		"no such socket":  {&net.OpError{Op: "dial", Err: &os.SyscallError{Err: syscall.ENOENT}}, agentwire.ReasonDockerMissing},
		"refused":         {&net.OpError{Op: "dial", Err: &os.SyscallError{Err: syscall.ECONNREFUSED}}, ""},
		"timeout":         {context.DeadlineExceeded, ""},
		"another failure": {errors.New("boom"), ""},
		"EPERM too":       {&net.OpError{Op: "dial", Err: &os.SyscallError{Err: syscall.EPERM}}, agentwire.ReasonDockerDenied},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := dockerReasonOf(c.err); got != c.want {
				t.Errorf("judged %q, want %q", got, c.want)
			}
		})
	}
}

// reasonsOf rend ce que le rapport des droits dit, avec ces vérifications.
func reasonsOf(t *testing.T, rights string, checks hostChecks) map[string]string {
	t.Helper()
	capabilities, err := agentpolicy.ParseCapabilities(rights)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := NewIdentity("http://127.0.0.1:1", "fr", capabilities)
	if err != nil {
		t.Fatal(err)
	}
	identity.RootDir = "/srv/workspace"
	return judgeRights(context.Background(), identity.Capabilities(), identity.Root(), checks)
}

// Le rapport pose la question de chaque droit au bon endroit, et ne dit rien
// de ce que le compte peut faire.
func TestJudgeRights_AsksEachRightItsOwnQuestion(t *testing.T) {
	var asked []string
	checks := hostChecks{
		docker: func(context.Context) string { return agentwire.ReasonDockerDenied },
		writable: func(path string) string {
			asked = append(asked, path)
			if path == "/srv/b" {
				return agentwire.ReasonPathDenied
			}
			return ""
		},
		agentUpdate: func() string { return agentwire.ReasonNotSelfUpdatable },
	}
	got := reasonsOf(t, "agent.update,docker.deploy,docker.update,backup.receive=/srv/a,files.write=/srv/a:/srv/b", checks)
	want := map[string]string{
		"agent.update":  agentwire.ReasonNotSelfUpdatable,
		"docker.deploy": agentwire.ReasonDockerDenied,
		"docker.update": agentwire.ReasonDockerDenied,
		"files.write":   agentwire.ReasonPathDenied,
	}
	if !mapsEqual(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
	if _, judged := got["observe"]; judged {
		t.Error("observe is never judged")
	}
	if !slices.Contains(asked, "/srv/a") || !slices.Contains(asked, "/srv/b") {
		t.Errorf("the granted folders were not all asked: %v", asked)
	}

	// Tout va bien : rien n'est dit.
	if got := reasonsOf(t, "agent.update,docker.deploy,backup.receive=/srv/a", allowAll()); len(got) != 0 {
		t.Errorf("an account that can do everything reported %v", got)
	}
}

// Docker joignable mais la racine des services refusée : la raison est celle du
// dossier. Docker d'abord quand les deux manquent.
func TestJudgeRights_DockerThenTheServicesRoot(t *testing.T) {
	checks := allowAll()
	checks.writable = func(path string) string {
		if path == "/srv/workspace" {
			return agentwire.ReasonPathDenied
		}
		return ""
	}
	got := reasonsOf(t, "docker.deploy", checks)
	if got["docker.deploy"] != agentwire.ReasonPathDenied {
		t.Errorf("reported %v", got)
	}
	checks.docker = func(context.Context) string { return agentwire.ReasonDockerMissing }
	if got := reasonsOf(t, "docker.deploy", checks); got["docker.deploy"] != agentwire.ReasonDockerMissing {
		t.Errorf("docker should come first: %v", got)
	}
}

// Un état mal gardé ne laisse que observe : il n'y a rien à juger, et rien n'est
// dit d'un droit que l'agent n'exerce de toute façon pas.
func TestJudgeRights_ANarrowedAgentSaysNothing(t *testing.T) {
	capabilities, err := agentpolicy.ParseCapabilities("docker.deploy,backup.receive=/srv/a")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := NewIdentity("http://127.0.0.1:1", "fr", capabilities)
	if err != nil {
		t.Fatal(err)
	}
	identity.narrowed = true
	denyAll := hostChecks{
		docker:      func(context.Context) string { return agentwire.ReasonDockerDenied },
		writable:    func(string) string { return agentwire.ReasonPathDenied },
		agentUpdate: func() string { return agentwire.ReasonPathDenied },
	}
	if got := judgeRights(context.Background(), identity.Capabilities(), identity.Root(), denyAll); len(got) != 0 {
		t.Errorf("a narrowed agent reported %v", got)
	}
}

// Les raisons qu'un agent peut dire sont toutes des raisons de refus connues du
// serveur : une raison nouvelle dite par l'agent sans l'être par le serveur
// serait ignorée en bloc à la lecture de l'en-tête.
func TestJudgeRights_EveryReasonIsOneTheServerReads(t *testing.T) {
	for _, reason := range []string{agentwire.ReasonDockerDenied, agentwire.ReasonDockerMissing, agentwire.ReasonPathDenied, agentwire.ReasonPathUnwritable, agentwire.ReasonNotSelfUpdatable, agentwire.ReasonGateMissing, agentwire.ReasonProducerMissing, agentwire.ReasonGateDenied} {
		text := machine.FormatUnavailable(map[string]string{agentpolicy.CapabilityDockerDeploy: reason})
		if _, err := machine.ParseUnavailable(text); err != nil {
			t.Errorf("%s: the server cannot read %q: %v", reason, text, err)
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

// produceBench est une machine de test pour backup.produce : ce que lookPath
// et la porte répondent, et ce qu'on leur a demandé. Rien ne se lance.
type produceBench struct {
	missing   map[string]bool
	gate      string
	looked    []string
	gateAsked int
}

func (b *produceBench) checks() hostChecks {
	checks := allowAll()
	checks.lookPath = func(name string) (string, error) {
		b.looked = append(b.looked, name)
		if b.missing[name] {
			return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
		}
		return name, nil
	}
	checks.vzdumpGate = func() string {
		b.gateAsked++
		return b.gate
	}
	return checks
}

// Chaque manque a sa raison, dans l'ordre où l'agent les pose : vzdump, puis
// la porte. Tout est là : rien n'est dit.
func TestJudgeRights_ProduceSaysWhatIsMissingInTheOrderItAsks(t *testing.T) {
	cases := map[string]struct {
		missing map[string]bool
		gate    string
		want    string
	}{
		"everything is there": {nil, "", ""},
		"no vzdump":           {map[string]bool{machine.VzdumpBinary: true}, "", agentwire.ReasonProducerMissing},
		"no gate":             {nil, agentwire.ReasonGateMissing, agentwire.ReasonGateMissing},
		"gate closed":         {nil, agentwire.ReasonGateDenied, agentwire.ReasonGateDenied},
		// Sans vzdump, grant ne pose pas la porte : la porte ne se juge pas.
		"no vzdump, no gate": {map[string]bool{machine.VzdumpBinary: true}, agentwire.ReasonGateMissing, agentwire.ReasonProducerMissing},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			bench := &produceBench{missing: c.missing, gate: c.gate}
			got := reasonsOf(t, "backup.produce=proxmox-vzdump", bench.checks())
			if got["backup.produce"] != c.want {
				t.Errorf("reported %v, want %q", got, c.want)
			}
			if c.want == "" && len(got) != 0 {
				t.Errorf("an agent that can produce reported %v", got)
			}
			if c.want == agentwire.ReasonProducerMissing && bench.gateAsked != 0 {
				t.Error("the gate was judged although vzdump is missing")
			}
		})
	}
}

// Le droit ne pose de question qu'à lui-même : ni Docker ni les dossiers, et un
// agent sans le droit n'est pas interrogé sur la porte.
func TestJudgeRights_ProduceAsksNothingElseAndOnlyWhenGranted(t *testing.T) {
	bench := &produceBench{}
	checks := bench.checks()
	checks.docker = func(context.Context) string { return agentwire.ReasonDockerDenied }
	checks.writable = func(string) string { return agentwire.ReasonPathDenied }
	if got := reasonsOf(t, "backup.produce=proxmox-vzdump", checks); len(got) != 0 {
		t.Errorf("produce reported %v although only Docker and the folders are refused", got)
	}
	bench = &produceBench{gate: agentwire.ReasonGateMissing}
	if got := reasonsOf(t, "agent.update,backup.receive=/srv/a", bench.checks()); len(got) != 0 || len(bench.looked) != 0 || bench.gateAsked != 0 {
		t.Errorf("an agent without the right was asked about the gate: %v %v", got, bench.looked)
	}
}

// Un état mal gardé ne laisse que observe : le droit n'est pas jugé non plus.
func TestJudgeRights_ProduceIsNotJudgedByANarrowedAgent(t *testing.T) {
	capabilities, err := agentpolicy.ParseCapabilities("backup.produce=proxmox-vzdump")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := NewIdentity("http://127.0.0.1:1", "fr", capabilities)
	if err != nil {
		t.Fatal(err)
	}
	identity.narrowed = true
	bench := &produceBench{gate: agentwire.ReasonGateMissing}
	if got := judgeRights(context.Background(), identity.Capabilities(), identity.Root(), bench.checks()); len(got) != 0 || len(bench.looked) != 0 {
		t.Errorf("a narrowed agent reported %v", got)
	}
}

// Ce que l'agent dit part dans l'en-tête et le serveur le relit.
func TestJudgeRights_ProduceReasonsTravelInTheHeader(t *testing.T) {
	bench := &produceBench{gate: agentwire.ReasonGateDenied}
	got := reasonsOf(t, "backup.receive=/srv/a,backup.produce=proxmox-vzdump", bench.checks())
	parsed, err := machine.ParseUnavailable(machine.FormatUnavailable(got))
	if err != nil || parsed["backup.produce"] != agentwire.ReasonGateDenied {
		t.Fatalf("the server reads %v %v from %v", parsed, err, got)
	}
}

// Un producteur que l'agent ne connaît pas n'est jamais dit disponible, et rien
// ne se demande pour lui : la liste fermée l'empêche d'arriver jusque-là, le
// jugement ferme quand même.
func TestProducerReason_AnUnknownProducerIsMissingWithoutAsking(t *testing.T) {
	bench := &produceBench{}
	for _, producer := range []string{"", "borg", "proxmox-vzdump;id", "/usr/bin/vzdump"} {
		if got := producerReason(bench.checks(), producer); got != agentwire.ReasonProducerMissing {
			t.Errorf("%q judged %q", producer, got)
		}
	}
	if len(bench.looked) != 0 || bench.gateAsked != 0 {
		t.Errorf("an unknown producer asked %v and the gate %d times", bench.looked, bench.gateAsked)
	}
}

// La socket de la porte se juge par access(2), sans s'y connecter : absente,
// gate_missing ; fermée au compte, gate_denied ; ouverte, rien.
func TestSocketReason_JudgesTheSocketWithoutConnecting(t *testing.T) {
	socket, listener := listenOn(t)
	defer listener.Close()
	if got := socketReason(socket + ".absent"); got != agentwire.ReasonGateMissing {
		t.Errorf("no socket: %q", got)
	}
	if got := socketReason(socket); got != "" {
		t.Errorf("open socket: %q", got)
	}
	if os.Geteuid() == 0 {
		t.Skip("root opens every socket")
	}
	if err := os.Chmod(socket, 0o400); err != nil {
		t.Fatal(err)
	}
	if got := socketReason(socket); got != agentwire.ReasonGateDenied {
		t.Errorf("closed socket: %q", got)
	}
}

// Une porte qui ne sert pas vzdump (plus ancienne que l'agent) est dite
// not_implemented ; « hello » ne la réveille qu'une fois par minute.
func TestGateStatus_AnOldGateIsSaidAndHelloIsAskedOncePerMinute(t *testing.T) {
	var mu sync.Mutex
	auditLines := 0
	options := testGateOptions()
	options.Served = gate.Served{Dir: filepath.Join(t.TempDir(), "state"), Owner: options.Served.Owner}
	options.Audit = func(string) error {
		mu.Lock()
		defer mu.Unlock()
		auditLines++
		return nil
	}
	old := newGateStatus(serveGate(t, options))
	now := orderNow
	old.now = func() time.Time { return now }
	for range 3 {
		if got := old.vzdumpReason(); got != agentwire.ReasonNotImplemented {
			t.Fatalf("a gate without vzdump: %q", got)
		}
	}
	// La porte écrit la ligne « answered » après sa réponse : l'agent peut
	// revenir avant qu'elle soit au journal.
	auditLinesAre := func(want int) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return auditLines == want
		}
	}
	waittest.Until(t, "2 audit lines: one hello, accepted then answered", auditLinesAre(2))
	now = now.Add(2 * time.Minute)
	old.vzdumpReason()
	waittest.Until(t, "4 audit lines: after a minute the gate is asked again", auditLinesAre(4))

	options.Handlers = map[string]gate.Handler{gate.GestureVzdump: gate.VzdumpHandler(nil)}
	current := newGateStatus(serveGate(t, options))
	if got := current.vzdumpReason(); got != "" {
		t.Fatalf("a gate that serves vzdump: %q", got)
	}
	if got := newGateStatus("/nulle/part.sock").vzdumpReason(); got != agentwire.ReasonGateMissing {
		t.Fatalf("no gate: %q", got)
	}
}

// R-A3-12 : l'agent dit s'il vaut root sur sa machine : root lui-même, le
// groupe docker, ou terminal.host posé ; un compte sans aucun des trois ne
// le vaut pas. Le flux le redit à son ouverture.
func TestR_A3_12_TheAgentReportsWhetherItIsWorthRoot(t *testing.T) {
	member := allowAll()
	member.dockerMember = func() bool { return true }
	observe := []agentpolicy.Capability{{Name: agentpolicy.CapabilityObserve}}
	host := []agentpolicy.Capability{{Name: agentpolicy.CapabilityTerminalHost, Paths: []string{"root"}}}
	for _, test := range []struct {
		euid   int
		rights []agentpolicy.Capability
		checks hostChecks
		want   bool
	}{
		{1000, observe, allowAll(), false},
		{0, observe, allowAll(), true},
		{1000, observe, member, true},
		{1000, host, allowAll(), true},
	} {
		if got := rootEquivalent(test.euid, test.rights, test.checks); got != test.want {
			t.Errorf("euid %d, %s, docker %v: %v, want %v", test.euid, agentpolicy.FormatCapabilities(test.rights), test.checks.dockerMember(), got, test.want)
		}
	}
	server := &fakeServer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAgentWith(t, ctx, server, &bytes.Buffer{}, nil, func(_ *Client, orders *orderRunner) {
		useHostChecks(orders, member)
	})
	waittest.Until(t, "a first stream", func() bool {
		streams, _, _ := server.snapshot()
		return len(streams) >= 1
	})
	server.mu.Lock()
	said := server.rootEquivalents[0]
	server.mu.Unlock()
	if said != "true" {
		t.Errorf("the stream said %q, want true", said)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("agent stopped with %v", err)
	}
}

// R-A5-9 : tant que la porte vzdump provisoire tient (sa socket est là), la
// porte root ne ferme rien : backup.produce est dit indisponible, avant
// gate_missing, même si la porte root répond ; la socket partie, la raison
// redevient celle de la porte root.
func TestProducerReason_SaysTheLegacyGateStillStands(t *testing.T) {
	legacy, listener := listenOn(t)
	defer listener.Close()
	rootGate, rootListener := listenOn(t)
	defer rootListener.Close()

	status := newGateStatus(socketOfNoGate(t))
	status.legacySocket = legacy
	checks := allowAll()
	checks.lookPath = func(name string) (string, error) { return name, nil }
	checks.vzdumpGate = status.vzdumpReason

	if got := producerReason(checks, agentpolicy.ProducerProxmoxVzdump); got != agentwire.ReasonLegacyGatePresent {
		t.Errorf("the legacy gate stands, no root gate: %q", got)
	}
	status.socket = rootGate
	if got := producerReason(checks, agentpolicy.ProducerProxmoxVzdump); got != agentwire.ReasonLegacyGatePresent {
		t.Errorf("the legacy gate stands beside the root gate: %q", got)
	}
	status.legacySocket = legacy + ".absent"
	status.socket = socketOfNoGate(t)
	if got := producerReason(checks, agentpolicy.ProducerProxmoxVzdump); got != agentwire.ReasonGateMissing {
		t.Errorf("the legacy gate is gone: %q", got)
	}
	if !agentwire.IsReportedReason(agentwire.ReasonLegacyGatePresent) {
		t.Error("legacy_gate_present is not in the closed list of reasons")
	}
}

// socketOfNoGate est le chemin d'une socket que personne n'ouvre.
func socketOfNoGate(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "none.sock")
}

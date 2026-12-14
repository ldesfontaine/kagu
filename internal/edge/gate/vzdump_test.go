package gate

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"filippo.io/age"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/anchor"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// vzdumpBench est une porte dont le geste « vzdump » lance un faux
// systemd-run : il note ses arguments et écrit ce qu'on lui a dit.
type vzdumpBench struct {
	*bench
	mu       sync.Mutex
	launches [][]string
	output   string
	stderr   string
	exit     int
}

func newVzdumpBench(t *testing.T, rights string, anchors map[string][]string) *vzdumpBench {
	t.Helper()
	v := &vzdumpBench{bench: newBench(t, rights), output: "the archive", exit: 0}
	v.policy.Anchors = anchors
	v.options.Handlers = map[string]Handler{GestureVzdump: VzdumpHandler(func(_ context.Context, args []string, stdout *os.File, stderr io.Writer) (func() (int, error), error) {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.launches = append(v.launches, args)
		_, _ = stdout.WriteString(v.output)
		_, _ = io.WriteString(stderr, v.stderr)
		return func() (int, error) { return v.exit, nil }, nil
	})}
	return v
}

func (v *vzdumpBench) launched() [][]string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.launches)
}

func newRecipient(t *testing.T) string {
	t.Helper()
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return identity.Recipient().String()
}

func (v *vzdumpBench) produceOrder(runID, target, producer string, recipient string) *agentwire.SignedOrder {
	body := v.ping(runID)
	body.Kind = agentwire.KindBackupProduce
	body.Params = json.RawMessage(`{"producer":"` + producer + `","target":"` + target + `","prefix":"vm","recipient":"` + recipient + `","parcel":"p-` + runID + `"}`)
	return v.sign(body, v.private)
}

func (v *vzdumpBench) resticOrder(runID, scope string, vmid int) *agentwire.SignedOrder {
	body := v.ping(runID)
	body.Kind = agentwire.KindResticBackup
	params := agentwire.ResticBackupParams{Target: "nas", Scope: scope, VMID: vmid, GuestType: agentwire.GuestQEMU}
	if scope == agentwire.ResticScopeService {
		params = agentwire.ResticBackupParams{Target: "nas", Scope: scope, Service: "forgejo"}
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		v.t.Fatal(err)
	}
	body.Params = encoded
	return v.sign(body, v.private)
}

// vzdumpAnswer est ce que l'agent reçoit : la réponse, le tube s'il y en a un
// et ce qu'il contient, la dernière ligne de la porte.
type vzdumpAnswer struct {
	response Response
	files    int
	data     string
	end      *VzdumpEnd
}

// ask joue l'agent : la demande, la réponse avec ses descripteurs, le flux du
// tube lu jusqu'à sa fin, puis la ligne de fin.
func (v *vzdumpBench) ask(order *agentwire.SignedOrder) vzdumpAnswer {
	v.t.Helper()
	client, server := socketPair(v.t)
	done := make(chan error, 1)
	go func() {
		done <- Serve(context.Background(), server, v.options)
		_ = server.Close()
	}()
	line, err := json.Marshal(Request{Gesture: GestureVzdump, Order: order})
	if err != nil {
		v.t.Fatal(err)
	}
	if _, err := client.Write(append(line, '\n')); err != nil {
		v.t.Fatal(err)
	}
	reader := &descriptorReader{conn: client.(*net.UnixConn)}
	buffered := bufio.NewReader(reader)
	answered, err := buffered.ReadBytes('\n')
	if err != nil {
		v.t.Fatalf("no answer: %v", err)
	}
	var got vzdumpAnswer
	if err := json.Unmarshal(answered, &got.response); err != nil {
		v.t.Fatal(err)
	}
	got.files = len(reader.files)
	for _, file := range reader.files {
		content, err := io.ReadAll(file)
		_ = file.Close()
		if err != nil {
			v.t.Fatal(err)
		}
		got.data += string(content)
	}
	if got.response.Result == ResultOK {
		last, err := buffered.ReadBytes('\n')
		if err != nil {
			v.t.Fatalf("no end line: %v", err)
		}
		got.end = new(VzdumpEnd)
		if err := json.Unmarshal(last, got.end); err != nil {
			v.t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		v.t.Fatalf("serve: %v", err)
	}
	return got
}

// descriptorReader lit une connexion et garde les descripteurs qui arrivent.
type descriptorReader struct {
	conn  *net.UnixConn
	files []*os.File
}

func (r *descriptorReader) Read(buffer []byte) (int, error) {
	oob := make([]byte, syscall.CmsgSpace(4*4))
	n, oobn, _, _, err := r.conn.ReadMsgUnix(buffer, oob)
	messages, parseErr := syscall.ParseSocketControlMessage(oob[:oobn])
	if parseErr == nil {
		for _, message := range messages {
			descriptors, _ := syscall.ParseUnixRights(&message)
			for _, descriptor := range descriptors {
				r.files = append(r.files, os.NewFile(uintptr(descriptor), "gate-pipe")) // #nosec G115 -- un descripteur.
			}
		}
	}
	return n, err
}

// R-A5-2 : un invité hors de l'ancre backup.guest est refusé par la porte, par
// backup.produce comme par restic.backup en portée « vm », même quand l'agent
// transmet l'ordre : vzdump n'est jamais lancé. Les deux genres passent pour
// l'invité ancré, avec chacun sa compression.
func TestR_A5_2_AGuestOutsideTheAnchorIsRefusedByBothKinds(t *testing.T) {
	recipient := newRecipient(t)
	v := newVzdumpBench(t, "backup.produce=proxmox-vzdump,restic.produce", map[string][]string{
		anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient},
	})
	for _, c := range []struct {
		name  string
		order *agentwire.SignedOrder
	}{
		{"backup.produce", v.produceOrder("run-produce-out", "202", agentpolicy.ProducerProxmoxVzdump, recipient)},
		{"restic.backup", v.resticOrder("run-restic-out", agentwire.ResticScopeVM, 202)},
	} {
		got := v.ask(c.order)
		if got.response.Result != RefusedResult("anchor_outside:backup.guest") || got.files != 0 {
			t.Errorf("%s outside the anchor: %+v", c.name, got)
		}
	}
	if launched := v.launched(); len(launched) != 0 {
		t.Fatalf("vzdump was launched for a guest outside the anchor: %v", launched)
	}

	produced := v.ask(v.produceOrder("run-produce-in", "101", agentpolicy.ProducerProxmoxVzdump, recipient))
	backedUp := v.ask(v.resticOrder("run-restic-in", agentwire.ResticScopeVM, 101))
	for _, got := range []vzdumpAnswer{produced, backedUp} {
		if got.response.Result != ResultOK || got.files != 1 || got.data != "the archive" || got.end == nil || got.end.Code != 0 {
			t.Fatalf("an anchored guest: %+v", got)
		}
	}
	want := [][]string{
		machine.VzdumpLaunchArguments("101", machine.VzdumpCompressZstd),
		machine.VzdumpLaunchArguments("101", machine.VzdumpCompressNone),
	}
	if launched := v.launched(); !slices.EqualFunc(launched, want, slices.Equal) {
		t.Fatalf("launched %q\nwant %q", launched, want)
	}
}

// R-A5-2 : la porte fixe les arguments de vzdump ; seul l'invité vient de
// l'ordre, la compression du genre. Rien d'autre ne passe : aucun crochet
// (--script), aucun dossier, aucun stockage.
func TestR_A5_2_OnlyTheGuestComesFromTheOrderAndTheCompressionFromItsKind(t *testing.T) {
	recipient := newRecipient(t)
	v := newVzdumpBench(t, "backup.produce=proxmox-vzdump,restic.produce", map[string][]string{
		anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient},
	})
	v.ask(v.produceOrder("run-a", "101", agentpolicy.ProducerProxmoxVzdump, recipient))
	v.ask(v.resticOrder("run-b", agentwire.ResticScopeVM, 101))
	for _, args := range v.launched() {
		joined := strings.Join(args, " ")
		for _, forbidden := range []string{"--script", "--hook", "--dumpdir", "--storage", "--tmpdir", "--exclude-path"} {
			if strings.Contains(joined, forbidden) {
				t.Errorf("vzdump got %s: %q", forbidden, joined)
			}
		}
		if args[0] != "--pipe" || !slices.Contains(args, machine.VzdumpBinary) || !slices.Contains(args, "--stdout") {
			t.Errorf("not the fixed launch: %q", joined)
		}
	}
	// Un numéro qui n'est pas des chiffres seuls n'est pas un invité : il ne
	// passe pas, même quand une ancre le portait (jugé par la porte seule).
	hostile := newVzdumpBench(t, "backup.produce=proxmox-vzdump", map[string][]string{
		anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient},
	})
	got := hostile.ask(hostile.produceOrder("run-c", "101 --script /tmp/x", agentpolicy.ProducerProxmoxVzdump, recipient))
	if got.response.Result == ResultOK || len(hostile.launched()) != 0 {
		t.Fatalf("a hostile guest ran: %+v %v", got, hostile.launched())
	}
}

// R-A5-2 : le geste n'est ouvert que par backup.produce=proxmox-vzdump. Les
// autres producteurs, une portée qui n'est pas « vm », un droit restic.produce
// seul, ne lancent rien.
func TestR_A5_2_VzdumpNeedsTheProducerRightAndAVMScope(t *testing.T) {
	recipient := newRecipient(t)
	anchors := map[string][]string{anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient}}

	withoutProducer := newVzdumpBench(t, "restic.produce", anchors)
	got := withoutProducer.ask(withoutProducer.resticOrder("run-right", agentwire.ResticScopeVM, 101))
	if got.response.Result != RefusedResult(agentwire.RightMissing(agentpolicy.CapabilityBackupProduce)) {
		t.Errorf("restic.produce alone: %+v", got.response)
	}

	holder := newVzdumpBench(t, "backup.produce=proxmox-vzdump,restic.produce", anchors)
	got = holder.ask(holder.resticOrder("run-service", agentwire.ResticScopeService, 0))
	if got.response.Result != RefusedResult(agentwire.ReasonUnknownKind) {
		t.Errorf("a service scope: %+v", got.response)
	}
	got = holder.ask(holder.produceOrder("run-other", "101", "other-producer", recipient))
	if got.response.Result == ResultOK {
		t.Errorf("another producer: %+v", got.response)
	}
	for _, v := range []*vzdumpBench{withoutProducer, holder} {
		if launched := v.launched(); len(launched) != 0 {
			t.Fatalf("vzdump was launched: %v", launched)
		}
	}
}

// R-A5-4 : un ordre de sauvegarde servi ne se rejoue pas.
func TestR_A5_4_ABackupOrderIsServedOnce(t *testing.T) {
	recipient := newRecipient(t)
	v := newVzdumpBench(t, "backup.produce=proxmox-vzdump", map[string][]string{anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient}})
	order := v.produceOrder("run-once", "101", agentpolicy.ProducerProxmoxVzdump, recipient)
	if got := v.ask(order); got.response.Result != ResultOK {
		t.Fatalf("first: %+v", got.response)
	}
	if got := v.ask(order); got.response.Result != RefusedResult(agentwire.ReasonReplayed) || len(v.launched()) != 1 {
		t.Fatalf("replay: %+v, launched %d times", got.response, len(v.launched()))
	}
}

// Un vzdump qui échoue rend son code, le type de l'invité et la fin de sa
// sortie d'erreur ; la porte le dit au journal.
func TestVzdumpEndCarriesTheExitCodeTheGuestKindAndTheStderrTail(t *testing.T) {
	recipient := newRecipient(t)
	v := newVzdumpBench(t, "backup.produce=proxmox-vzdump", map[string][]string{anchor.BackupGuest: {"101"}, anchor.BackupRecipient: {recipient}})
	v.exit = 3
	v.stderr = "Starting Backup of VM 101 (lxc)\n" + strings.Repeat("x", maxVzdumpStderrBytes) + "\nERROR: no space left\n"
	got := v.ask(v.produceOrder("run-fail", "101", agentpolicy.ProducerProxmoxVzdump, recipient))
	if got.end == nil || got.end.Code != 3 || got.end.Guest != machine.GuestLXC || !strings.HasSuffix(got.end.Stderr, "ERROR: no space left\n") || len(got.end.Stderr) > maxVzdumpStderrBytes {
		t.Fatalf("end %+v", got.end)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	last := v.bench.journal[len(v.bench.journal)-1]
	if !strings.Contains(last, `gesture="vzdump"`) || !strings.Contains(last, `result="refused:producer_failed"`) {
		t.Fatalf("journal %q", last)
	}
}

// Le vrai lancement : systemd-run avec les arguments fixés, un environnement
// remplacé, la sortie de vzdump sur le tube et son code de sortie rendu.
func TestSystemdRunLauncherPassesTheFixedArgumentsAndAFreshEnvironment(t *testing.T) {
	t.Setenv("KAGU_TEST_LEAK", "ne-doit-pas-passer")
	dir := t.TempDir()
	record := dir + "/record"
	program := "#!/bin/sh\nfor argument in \"$@\"; do printf '%s\\n' \"$argument\" >> " + record + "; done\n/usr/bin/env >> " + record + "\nprintf 'flux'\nprintf 'ERROR: boom\\n' >&2\nexit 2\n"
	script := dir + "/systemd-run"
	syscall.ForkLock.RLock()
	err := os.WriteFile(script, []byte(program), 0o700) // #nosec G306 -- un faux programme exécutable dans un dossier de test.
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var stderr strings.Builder
	wait, err := SystemdRunLauncher(script)(context.Background(), machine.VzdumpLaunchArguments("101", machine.VzdumpCompressZstd), writer, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	code, err := wait()
	if err != nil || code != 2 {
		t.Fatalf("code %d (%v)", code, err)
	}
	data, _ := io.ReadAll(reader)
	if string(data) != "flux" || stderr.String() != "ERROR: boom\n" {
		t.Fatalf("stdout %q stderr %q", data, stderr.String())
	}
	recorded, err := os.ReadFile(record) // #nosec G304 -- le fichier du faux programme, dans le dossier du test.
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range append(machine.VzdumpLaunchArguments("101", machine.VzdumpCompressZstd), "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C") {
		if !strings.Contains(string(recorded), want+"\n") {
			t.Errorf("systemd-run lacks %q:\n%s", want, recorded)
		}
	}
	if strings.Contains(string(recorded), "KAGU_TEST_LEAK") {
		t.Errorf("systemd-run inherited the gate's environment:\n%s", recorded)
	}
}

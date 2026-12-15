package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/gate"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le client de la porte root (A5), sous le compte de l'agent : une connexion,
// une demande, une réponse. Pour vzdump, la réponse porte l'extrémité de
// lecture d'un tube (SCM_RIGHTS), que l'agent lit jusqu'à sa fin ; la porte
// écrit alors une dernière ligne, le code de sortie de vzdump.

const (
	// Une ligne de la porte tient dans 256 Kio : la fin d'un vzdump porte au
	// plus 16 Kio de sortie d'erreur, échappés.
	maxGateLineBytes = 256 << 10
	// La porte répond aussitôt la demande reçue.
	gateAnswerTimeout = 30 * time.Second
	// Ce que « hello » dit de la porte reste vrai ce temps : la porte n'est pas
	// réveillée à chaque question de disponibilité.
	gateHelloLifetime = time.Minute
	// L'agent reçoit un seul descripteur : le tube de vzdump.
	maxGateDescriptors = 4
)

var errGateProtocol = errors.New("the gate answered out of its protocol")

// gateClient parle à la socket de la porte (brand.GateSocket) ; un test donne la sienne.
type gateClient struct {
	socket string
}

// gateTalk est une demande en cours : la connexion, la réponse lue et les
// descripteurs reçus avec elle.
type gateTalk struct {
	conn     *net.UnixConn
	reader   *bufio.Reader
	received *descriptorReader
	response gate.Response
	stop     func() bool
}

func (t *gateTalk) close() {
	t.stop()
	_ = t.conn.Close()
	for _, file := range t.received.files {
		_ = file.Close()
	}
}

// begin ouvre la connexion, écrit la demande et lit la réponse. Une porte
// absente se dit gate_missing, une porte qui ferme la socket au compte
// gate_denied ; rien n'a alors été lancé.
func (c gateClient) begin(ctx context.Context, request gate.Request) (*gateTalk, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", c.socket)
	if err != nil {
		return nil, refuseWith(gateDialReason(err), err)
	}
	unix, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errGateProtocol
	}
	received := &descriptorReader{conn: unix}
	talk := &gateTalk{conn: unix, received: received, reader: bufio.NewReaderSize(received, maxGateLineBytes)}
	// Un ordre arrêté ferme la connexion : la porte arrête vzdump.
	talk.stop = context.AfterFunc(ctx, func() { _ = unix.Close() })
	if err := talk.ask(request); err != nil {
		talk.close()
		return nil, err
	}
	return talk, nil
}

func (t *gateTalk) ask(request gate.Request) error {
	line, err := json.Marshal(request)
	if err != nil {
		return err
	}
	_ = t.conn.SetDeadline(time.Now().Add(gateAnswerTimeout))
	defer func() { _ = t.conn.SetDeadline(time.Time{}) }()
	if _, err := t.conn.Write(append(line, '\n')); err != nil {
		return err
	}
	answer, err := t.reader.ReadSlice('\n')
	if err != nil {
		return fmt.Errorf("read the answer of the gate: %w", err)
	}
	if err := json.Unmarshal(answer, &t.response); err != nil {
		return errGateProtocol
	}
	return nil
}

// refusal rend le refus de la porte, nil si elle a servi. Une raison que le
// serveur ne connaît pas se dit gate_denied.
func (t *gateTalk) refusal() error {
	reason, refused := strings.CutPrefix(t.response.Result, "refused:")
	if !refused {
		if t.response.Result == gate.ResultOK {
			return nil
		}
		return errGateProtocol
	}
	if !agentwire.IsReportedReason(reason) {
		reason = agentwire.ReasonGateDenied
	}
	return refuseWith(reason, fmt.Errorf("the gate refused: %s", t.response.Result))
}

// hello demande à la porte sa version et les gestes qu'elle sert.
func (c gateClient) hello(ctx context.Context) (gate.Response, error) {
	talk, err := c.begin(ctx, gate.Request{Gesture: gate.GestureHello})
	if err != nil {
		return gate.Response{}, err
	}
	defer talk.close()
	return talk.response, talk.refusal()
}

// vzdumpResult est ce que vzdump a donné : son code, le type de l'invité et
// la fin de sa sortie d'erreur, nettoyée.
type vzdumpResult struct {
	code   int
	guest  string
	stderr []agentwire.OutputLine
}

// vzdump demande la sauvegarde de l'invité que l'ordre signé nomme et écrit le
// flux de vzdump dans out. La porte juge l'ordre ; l'agent ne lui dit rien
// d'autre. Un refus de la porte garde sa raison.
func (c gateClient) vzdump(ctx context.Context, order agentwire.SignedOrder, out io.Writer) (vzdumpResult, error) {
	talk, err := c.begin(ctx, gate.Request{Gesture: gate.GestureVzdump, Order: &order})
	if err != nil {
		return vzdumpResult{}, err
	}
	defer talk.close()
	if err := talk.refusal(); err != nil {
		return vzdumpResult{}, err
	}
	files := talk.received.files
	if len(files) != 1 {
		return vzdumpResult{}, errGateProtocol
	}
	stream := files[0]
	closeStream := context.AfterFunc(ctx, func() { _ = stream.Close() })
	_, copyErr := io.Copy(out, stream)
	closeStream()
	if ctx.Err() != nil {
		return vzdumpResult{}, fmt.Errorf("vzdump: %w", ctx.Err())
	}
	if copyErr != nil {
		return vzdumpResult{}, copyErr
	}
	return talk.readEnd()
}

// readEnd lit la dernière ligne de la porte, une fois le tube vide.
func (t *gateTalk) readEnd() (vzdumpResult, error) {
	line, err := t.reader.ReadSlice('\n')
	if err != nil {
		return vzdumpResult{}, fmt.Errorf("read the end of vzdump: %w", err)
	}
	var end gate.VzdumpEnd
	if err := json.Unmarshal(line, &end); err != nil {
		return vzdumpResult{}, errGateProtocol
	}
	result := vzdumpResult{code: end.Code, guest: end.Guest}
	if result.guest != machine.GuestLXC {
		result.guest = machine.GuestQEMU
	}
	tail := newLineTail(producerTailLines)
	_, _ = tail.writer("stderr").Write([]byte(end.Stderr))
	tail.flush()
	result.stderr = tail.lines()
	return result, nil
}

// StreamVzdump est « agent vzdump-stream », que restic lance
// (--stdin-from-command) : le flux de vzdump sans compression sur out, la fin
// de sa sortie d'erreur sur errOut. L'ordre est celui que l'agent a reçu, passé
// par l'environnement (brand.GateOrderEnv) : la porte le juge elle-même. Une
// erreur si vzdump ne sort pas en 0 : restic ne crée alors aucun instantané.
func StreamVzdump(ctx context.Context, signed string, out, errOut io.Writer) error {
	order, err := agentwire.DecodeSignedOrder([]byte(signed))
	if err != nil {
		return err
	}
	return streamVzdump(ctx, gateClient{socket: brand.GateSocket}, order, out, errOut)
}

func streamVzdump(ctx context.Context, client gateClient, order agentwire.SignedOrder, out, errOut io.Writer) error {
	result, err := client.vzdump(ctx, order, out)
	for _, line := range result.stderr {
		fmt.Fprintln(errOut, line.Line)
	}
	if err != nil {
		return err
	}
	if result.code != 0 {
		return fmt.Errorf("vzdump exited with code %d", result.code)
	}
	return nil
}

// gateOrderEnvironment est la variable qui porte l'ordre signé au client que
// restic lance : un ordre signé n'est pas un secret, mais il ne passe jamais
// par un argument, que tout compte lit.
func gateOrderEnvironment(order agentwire.SignedOrder) (string, error) {
	encoded, err := json.Marshal(order)
	if err != nil {
		return "", err
	}
	return brand.GateOrderEnv + "=" + string(encoded), nil
}

// gateDialReason : une socket absente ou sans porte derrière manque, une
// socket que le compte n'ouvre pas refuse.
func gateDialReason(err error) string {
	if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return agentwire.ReasonGateDenied
	}
	return agentwire.ReasonGateMissing
}

// descriptorReader lit une connexion Unix et garde, dans l'ordre, les
// descripteurs qui arrivent avec les octets (SCM_RIGHTS). Chacun est mis en
// mode non bloquant : l'arrêt d'un ordre ferme le tube et interrompt la lecture.
type descriptorReader struct {
	conn  *net.UnixConn
	files []*os.File
}

func (r *descriptorReader) Read(buffer []byte) (int, error) {
	oob := make([]byte, syscall.CmsgSpace(maxGateDescriptors*4))
	n, oobn, _, _, err := r.conn.ReadMsgUnix(buffer, oob)
	messages, parseErr := syscall.ParseSocketControlMessage(oob[:oobn])
	if parseErr != nil {
		return n, errors.Join(err, errGateProtocol)
	}
	for _, message := range messages {
		descriptors, rightsErr := syscall.ParseUnixRights(&message)
		if rightsErr != nil {
			continue
		}
		for _, descriptor := range descriptors {
			r.files = append(r.files, adoptDescriptor(descriptor))
		}
	}
	return n, err
}

// adoptDescriptor fait d'un descripteur reçu un fichier de l'agent.
func adoptDescriptor(descriptor int) *os.File {
	_ = syscall.SetNonblock(descriptor, true)
	syscall.CloseOnExec(descriptor)
	return os.NewFile(uintptr(descriptor), "gate-pipe") // #nosec G115 -- un descripteur.
}

// gateStatus dit pourquoi l'agent ne peut pas demander vzdump à la porte : elle
// manque, elle ferme sa socket au compte, ou elle ne sert pas le geste (une
// porte plus ancienne que l'agent : « agent gate update »). La socket se juge
// par access(2) ; « hello » ne réveille la porte qu'une fois par minute.
type gateStatus struct {
	socket string
	// legacySocket : la socket de la porte vzdump provisoire (R-A5-9).
	legacySocket string
	now          func() time.Time

	mu      sync.Mutex
	checked time.Time
	reason  string
}

func newGateStatus(socket string) *gateStatus {
	return &gateStatus{socket: socket, legacySocket: machine.LegacyVzdumpSocket, now: time.Now}
}

// vzdumpReason rend la raison, vide quand la porte sert vzdump. La porte
// provisoire qui tient encore passe avant tout : tant qu'elle est là, la
// porte root ne ferme rien.
func (s *gateStatus) vzdumpReason() string {
	if err := syscall.Access(s.legacySocket, accessExists); err == nil {
		return agentwire.ReasonLegacyGatePresent
	}
	if reason := socketReason(s.socket); reason != "" {
		return reason
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.checked.IsZero() && s.now().Sub(s.checked) < gateHelloLifetime {
		return s.reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), gateAnswerTimeout)
	defer cancel()
	s.reason = helloReason(gateClient{socket: s.socket}.hello(ctx))
	s.checked = s.now()
	return s.reason
}

// helloReason traduit la réponse de « hello » en raison.
func helloReason(response gate.Response, err error) string {
	var failed *orderError
	switch {
	case errors.As(err, &failed):
		return failed.reason
	case err != nil:
		return agentwire.ReasonGateMissing
	case !slices.Contains(response.Gestures, gate.GestureVzdump):
		return agentwire.ReasonNotImplemented
	}
	return ""
}

// socketReason juge la socket de la porte par access(2) : se connecter à une
// socket Unix demande d'y écrire.
func socketReason(socket string) string {
	err := syscall.Access(socket, accessWrite)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return agentwire.ReasonGateDenied
	}
	return agentwire.ReasonGateMissing
}

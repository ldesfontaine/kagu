// Package gate est la porte root (fiche A5) : ce qu'une connexion à
// kagu-gate.socket fait, en root, une demande par processus. Elle juge
// l'appelant par son uid (peercred.Peer, B-9) et l'ordre dont naît un geste
// par le juge de l'agent (judge.Judge, B-11) : elle n'a pas de jugement à elle,
// c'est le même code. Elle n'ouvre aucune connexion réseau.
package gate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/peercred"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
	"github.com/ldesfontaine/kagu/internal/wire/judge"
)

// Les gestes que la porte connaît, liste fermée (R-A5-2) : tout autre nom est
// refusé. « hello » n'en est pas un : c'est la première demande de l'agent
// après son démarrage, qui n'ouvre rien.
const (
	GestureShell         = "shell"
	GestureNetworkApply  = "network.private.apply"
	GestureNetworkStatus = "network.private.status"
	GestureSSHKeysRead   = "ssh_keys.read"
	GestureVzdump        = "vzdump"

	GestureHello = "hello"
)

// Gestures rend la liste fermée des gestes de la porte.
func Gestures() []string {
	return []string{GestureShell, GestureNetworkApply, GestureNetworkStatus, GestureSSHKeysRead, GestureVzdump}
}

// Les raisons de refus du dialogue, à côté de celles d'agentwire : celles du
// juge (signature, machine, échéance, droit, ancres, rejeu) sont rendues
// telles quelles.
const (
	ReasonBadRequest       = "bad_request"
	ReasonUnknownGesture   = "unknown_gesture"
	ReasonPolicyUnreadable = "policy_unreadable"
)

// Request est la demande : une ligne JSON par connexion. Un geste né d'un
// ordre porte l'ordre signé tel que le serveur l'a écrit (R-A5-3).
type Request struct {
	Gesture string                 `json:"gesture"`
	Order   *agentwire.SignedOrder `json:"order,omitempty"`
}

// ResultOK est la réponse d'une demande servie ; un refus est
// « refused:<raison> » (RefusedResult).
const ResultOK = "ok"

// Response est la réponse : une ligne JSON. Version est celle de la porte ;
// Gestures, que « hello » rend, ceux qu'elle sert.
type Response struct {
	Result   string   `json:"result"`
	Version  string   `json:"version"`
	Gestures []string `json:"gestures,omitempty"`
}

// RefusedResult écrit le résultat d'un refus.
func RefusedResult(reason string) string {
	return "refused:" + reason
}

// Call est ce qu'un geste reçoit une fois jugé : la connexion, et quand le
// geste naît d'un ordre, le verdict du juge et la politique qui l'a rendu.
// Answer écrit la réponse « ok » avec les descripteurs que le geste rend à
// l'agent (SCM_RIGHTS) ; un geste qui a répondu ne se voit plus écrire de
// réponse, et le résultat qu'il rend n'est que pour le journal.
type Call struct {
	Conn    net.Conn
	Verdict judge.Verdict
	Policy  agentpolicy.Policy
	Answer  func(files ...*os.File) error
}

// Handler sert un geste. Kinds sont les genres d'ordre dont il naît ; aucun,
// le geste ne naît d'aucun ordre (le pair seul est jugé). Serve rend la raison
// de son échec, vide quand il a réussi.
type Handler struct {
	Kinds []agentwire.Kind
	Serve func(ctx context.Context, call Call) string
}

// maxRequestBytes borne la demande : un ordre signé, son secret scellé compris
// (agentwire.MaxSecretBytes), tient largement en 1 Mio une fois en base64.
const maxRequestBytes = 1 << 20

// requestTimeout : la demande arrive aussitôt la connexion ouverte.
const requestTimeout = 10 * time.Second

// Options est ce que la porte reçoit, jamais lu ailleurs : les fichiers et les
// comptes sont ceux que lui donne la commande, un test donne les siens.
type Options struct {
	// Version est celle de la porte, que « hello » rend.
	Version string
	// Handlers sert chaque geste : par son nom, dans Gestures. Un geste de la
	// liste que personne ne sert est refusé not_implemented : la porte est
	// plus ancienne que ce que l'agent lui demande.
	Handlers map[string]Handler
	// AgentUID rend l'uid du compte de l'agent : le seul admis (R-A5-5).
	AgentUID func() (uint32, error)
	// Policy lit la politique de la machine (root l'écrit) ; une erreur la
	// dit illisible : aucun geste né d'un ordre ne passe (§6 de la fiche).
	Policy func(clock agentpolicy.Clock) (agentpolicy.Policy, error)
	Clock  func() agentpolicy.Clock
	Served Served
	// Audit écrit une ligne au journal du système (R-A5-7).
	Audit func(line string) error
}

// AccountUID rend l'uid du compte de ce nom.
func AccountUID(name string) (uint32, error) {
	account, err := user.Lookup(name)
	if err != nil {
		return 0, err
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("uid of %s: %w", name, err)
	}
	return uint32(uid), nil
}

// AgentAccountUID rend l'uid du compte de l'agent (brand.AgentAccount).
func AgentAccountUID() (uint32, error) {
	return AccountUID(brand.AgentAccount)
}

// serving est une connexion en cours de service.
type serving struct {
	conn     net.Conn
	options  Options
	answered bool
}

// Serve sert la connexion que systemd passe à kagu-gate@.service : une
// demande, une réponse, puis la fin. Chaque geste laisse une ligne au journal
// (R-A5-7) : celle de la décision avant que rien ne s'exécute, et celle du
// résultat quand le geste a duré. Ce que Serve rend est pour le journal ;
// l'agent a lu la réponse.
func Serve(ctx context.Context, conn net.Conn, options Options) error {
	served := &serving{conn: conn, options: options}
	decision := served.decide()
	response := decision.response
	if decision.refusal == "" {
		if err := served.audit(decision.record, "accepted"); err != nil {
			return err
		}
		if decision.handler != nil {
			response = Response{Result: ResultOK}
			if reason := decision.handler.Serve(ctx, decision.call); reason != "" {
				response = refused(reason)
			}
		}
	} else {
		response = refused(decision.refusal)
	}
	response.Version = options.Version
	// Un geste qui a répondu l'a fait avec ses descripteurs : seul le journal
	// dit alors ce qu'il est devenu.
	if !served.answered {
		if err := writeResponse(conn, response); err != nil {
			return err
		}
	}
	return served.audit(decision.record, response.Result)
}

// audit écrit la ligne du journal du système ; sans journal (un test), rien.
func (s *serving) audit(noted record, result string) error {
	if s.options.Audit == nil {
		return nil
	}
	if err := s.options.Audit(noted.line(result)); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// record est ce que la porte dit d'une demande au journal : le geste, qui l'a
// demandé, le run et le niveau.
type record struct {
	gesture string
	peer    uint32
	runID   string
	actor   string
	level   int
}

// line écrit la ligne du journal. Les mots que le serveur ou l'agent ont
// écrits (geste, acteur, run) y sont entre guillemets : un saut de ligne ne
// fait pas une ligne de plus.
func (r record) line(result string) string {
	actor := r.actor
	if actor == "" {
		actor = "uid:" + strconv.FormatUint(uint64(r.peer), 10)
	}
	return fmt.Sprintf("gate gesture=%q actor=%q run_id=%q level=%d result=%q", r.gesture, actor, r.runID, r.level, result)
}

// decision est ce que la porte a jugé d'une demande : refusée (refusal), ou
// servie par handler, ou par sa seule réponse (« hello »).
type decision struct {
	record   record
	refusal  string
	response Response
	handler  *Handler
	call     Call
}

// decide juge l'appelant, lit la demande, puis le geste et l'ordre dont il naît.
func (s *serving) decide() decision {
	var current decision
	refuse := func(reason string) decision {
		current.refusal = reason
		return current
	}
	uid, err := peercred.Peer(s.conn)
	if err != nil {
		return refuse(agentwire.ReasonGateDenied)
	}
	current.record.peer = uid
	if !s.isAgent(uid) {
		return refuse(agentwire.ReasonGateDenied)
	}
	request, reason := readRequest(s.conn)
	if reason != "" {
		return refuse(reason)
	}
	current.record.gesture = request.Gesture
	if request.Gesture == GestureHello {
		if request.Order != nil {
			return refuse(ReasonBadRequest)
		}
		current.response = Response{Result: ResultOK, Gestures: s.servedGestures()}
		return current
	}
	if !slices.Contains(Gestures(), request.Gesture) {
		return refuse(ReasonUnknownGesture)
	}
	handler, served := s.options.Handlers[request.Gesture]
	if !served {
		return refuse(agentwire.ReasonNotImplemented)
	}
	current.handler = &handler
	current.call = Call{Conn: s.conn, Answer: s.answer}
	if len(handler.Kinds) == 0 {
		if request.Order != nil {
			return refuse(ReasonBadRequest)
		}
		return current
	}
	verdict, policy, reason := s.judgeOrder(request, handler.Kinds)
	current.call.Verdict, current.call.Policy = verdict, policy
	current.record.runID, current.record.actor, current.record.level = verdict.Body.RunID, verdict.Body.Actor, verdict.Body.Level
	if reason != "" {
		return refuse(reason)
	}
	return current
}

func refused(reason string) Response {
	return Response{Result: RefusedResult(reason)}
}

// isAgent juge l'identifiant du compte de l'appelant, jamais son groupe : un
// membre du groupe de la socket (le compte du serveur, que B1 y met pour la
// socket des agents locaux) l'ouvre et est refusé ici (R-A5-5). Un compte
// introuvable refuse.
func (s *serving) isAgent(uid uint32) bool {
	agentUID, err := s.options.AgentUID()
	return err == nil && uid == agentUID
}

// servedGestures rend les gestes que la porte sert, dans l'ordre de la liste
// fermée.
func (s *serving) servedGestures() []string {
	var names []string
	for _, name := range Gestures() {
		if _, served := s.options.Handlers[name]; served {
			names = append(names, name)
		}
	}
	return names
}

// judgeOrder refait tout le jugement de l'ordre, sans rien croire de ce que
// l'agent dit (R-A5-3) : judge.Judge (signature avec les clés de la politique,
// machine, échéance, lecture stricte, droit et échéance du droit, ancres), puis
// le genre que le geste attend, puis le rejeu (R-A5-4). L'agent visé et le rang
// vivent avec l'agent : la porte ne lit jamais son identité.
func (s *serving) judgeOrder(request Request, kinds []agentwire.Kind) (judge.Verdict, agentpolicy.Policy, string) {
	if request.Order == nil {
		return judge.Verdict{}, agentpolicy.Policy{}, ReasonBadRequest
	}
	clock := s.options.Clock()
	policy, err := s.options.Policy(clock)
	if err != nil {
		return judge.Verdict{}, agentpolicy.Policy{}, ReasonPolicyUnreadable
	}
	// Les ordres que la porte juge ne portent pas de secret scellé pour
	// l'agent : elle n'a pas sa clé, et ne la lit pas.
	verdict := judge.Judge(*request.Order, policy, nil, clock.Now)
	if verdict.Reason != "" {
		return verdict, policy, verdict.Reason
	}
	if !slices.Contains(kinds, verdict.Body.Kind) {
		return verdict, policy, agentwire.ReasonUnknownKind
	}
	switch err := s.options.Served.Admit(verdict.Body.RunID, verdict.Body.NotAfter, clock.Now); {
	case errors.Is(err, ErrReplayed), errors.Is(err, ErrBeforeHorizon):
		return verdict, policy, agentwire.ReasonReplayed
	case err != nil:
		return verdict, policy, agentwire.ReasonStateUnwritable
	}
	return verdict, policy, ""
}

// readRequest lit la ligne de la demande, bornée, par le lecteur strict
// d'A1 : une clé de plus, une autre forme d'écriture, une seconde ligne, rien
// ne passe.
func readRequest(conn net.Conn) (Request, string) {
	_ = conn.SetReadDeadline(time.Now().Add(requestTimeout))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	// Le tampon est la borne : une ligne plus longue que lui, sans fin de
	// ligne, ne se lit pas (bufio.ErrBufferFull).
	line, err := bufio.NewReaderSize(conn, maxRequestBytes+1).ReadSlice('\n')
	if err != nil {
		return Request{}, ReasonBadRequest
	}
	var request Request
	if err := agentwire.StrictDecode([]byte(strings.TrimSuffix(string(line), "\n")), &request); err != nil {
		return Request{}, ReasonBadRequest
	}
	return request, ""
}

// answer écrit la réponse « ok » d'un geste, avec les descripteurs que
// l'agent reçoit en même temps (SCM_RIGHTS) : un tube pour vzdump. La réponse
// et ses descripteurs partent d'un seul envoi.
func (s *serving) answer(files ...*os.File) error {
	unix, ok := s.conn.(*net.UnixConn)
	if !ok {
		return errors.New("gate: the connection cannot carry descriptors")
	}
	line, err := json.Marshal(Response{Result: ResultOK, Version: s.options.Version})
	if err != nil {
		return err
	}
	var rights []byte
	if len(files) > 0 {
		descriptors := make([]int, 0, len(files))
		for _, file := range files {
			descriptors = append(descriptors, int(file.Fd())) // #nosec G115 -- un descripteur.
		}
		rights = syscall.UnixRights(descriptors...)
	}
	if _, _, err := unix.WriteMsgUnix(append(line, '\n'), rights, nil); err != nil {
		return err
	}
	s.answered = true
	return nil
}

// writeResponse écrit la réponse, une ligne JSON.
func writeResponse(conn net.Conn, response Response) error {
	line, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = conn.Write(append(line, '\n'))
	return err
}

package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Un agent du protocole 3 devant un serveur qui parle le 2 : le 426 dit
// « version », avec les deux numéros, dans la langue de l'opérateur et dans le
// journal de l'agent (T18-06). Le numéro vient de l'en-tête de la réponse.
func TestR_B2_8_AnOlderServerIsNamedByItsProtocolHeader(t *testing.T) {
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	french := catalogs.For(lang.French)
	older := french.Format("agent.server_older", 2, agentwire.ProtocolVersion)
	cases := []struct {
		name     string
		protocol string
		want     string
	}{
		{"a server of protocol 2", "2", older},
		{"no announcement: nothing is known", "", french.Get("agent.protocol_unsupported")},
		{"an unreadable announcement", "deux", french.Get("agent.protocol_unsupported")},
		{"a newer server is not an older one", "99", french.Get("agent.protocol_unsupported")},
	}
	for _, c := range cases {
		server := &fakeServer{streamRefusal: agentwire.CodeProtocolUnsupported, protocol: c.protocol}
		var logs bytes.Buffer
		done := startAgent(t, context.Background(), server, &logs)
		select {
		case err := <-done:
			if message, refused := Explain(err, french); !refused || message != c.want {
				t.Errorf("%s: %q %v, want %q", c.name, message, refused, c.want)
			}
			if logged := strings.Contains(logs.String(), "plus ancien") || strings.Contains(logs.String(), "older"); logged != (c.want == older) {
				t.Errorf("%s: journal %q", c.name, logs.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the agent kept retrying", c.name)
		}
	}
	if !strings.Contains(older, "protocole 2") || !strings.Contains(older, "attend 3") {
		t.Fatalf("the message does not name both protocols: %q", older)
	}
}

// Un corps d'ordre v1 reçu d'un serveur plus ancien : « server_older », pas
// « bad_signature ». La version vient de l'en-tête du flux ; un corps qui
// prétend l'être, sous un flux qui ne l'annonce pas, reste refusé bad_signature.
func TestR_B2_8_AnOrderFromAnOlderServerIsRefusedAsServerOlder(t *testing.T) {
	cases := []struct {
		name     string
		protocol string
		reason   string
	}{
		{"the stream announced protocol 2", "2", agentwire.ReasonServerOlder},
		{"the stream announced nothing", "", agentwire.ReasonBadSignature},
		{"the stream announced the agent's protocol", agentwire.ProtocolVersion, agentwire.ReasonBadSignature},
		{"the stream announced a newer one", "99", agentwire.ReasonBadSignature},
	}
	for _, c := range cases {
		b := newOrderBenchWithRights(t, everyRight)
		called := countExecutors(t)
		logs := &bytes.Buffer{}
		b.runner.logger = slog.New(slog.NewJSONHandler(logs, nil))
		if c.protocol != "" {
			b.runner.serverProtocol.Store(c.protocol)
		}
		current := order(1)
		legacy, err := json.Marshal(agentwire.OrderBodyV1{
			RunID: current.RunID, MachineID: current.MachineID, AgentID: current.AgentID, Kind: agentwire.KindAgentPing,
			NotAfter: current.NotAfter, Seq: current.Seq,
		})
		if err != nil {
			t.Fatal(err)
		}
		signature := ed25519.Sign(b.private, agentwire.OrderSigningBytes(agentwire.LegacyOrderVersion, legacy))
		data, err := json.Marshal(agentwire.SignedOrder{Body: legacy, Signature: signature})
		if err != nil {
			t.Fatal(err)
		}
		b.runner.receive(data)
		report := b.results.take()
		if report == nil || len(report.Results) != 1 {
			t.Fatalf("%s: one result expected, got %+v", c.name, report)
		}
		if result := report.Results[0]; result.State != agentwire.ActionRefused || result.Reason != c.reason {
			t.Errorf("%s: %+v, want %s", c.name, result, c.reason)
		}
		if len(called) != 0 {
			t.Errorf("%s: an executor ran: %v", c.name, called)
		}
		// Le journal local garde le verdict du juge ; seule la cause rapportée
		// change, et le journal dit les deux.
		entry := findEntry(t, journalEntries(t, logs.String()), "order refused", report.Results[0].RunID)
		if entry["reason"] != agentwire.ReasonBadSignature || entry["body_sha256"] == nil || entry["signing_key"] != nil {
			t.Errorf("%s: journal entry %v", c.name, entry)
		}
		if older := c.reason == agentwire.ReasonServerOlder; (entry["reported"] == agentwire.ReasonServerOlder) != older ||
			(entry["server_protocol"] != nil) != older || (entry["agent_protocol"] != nil) != older {
			t.Errorf("%s: reported fields in %v", c.name, entry)
		}
	}
}

func TestServerOlder_IsAReportedReasonWithATextInBothLanguages(t *testing.T) {
	if !agentwire.IsReportedReason(agentwire.ReasonServerOlder) {
		t.Fatal("server_older is not a reported reason")
	}
	catalogs, err := lang.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []lang.Code{lang.French, lang.English} {
		if text := catalogs.For(code).Get("action.reason_" + agentwire.ReasonServerOlder); text == "" || strings.HasPrefix(text, "action.") {
			t.Errorf("%s: no text for the reason: %q", code, text)
		}
	}
}

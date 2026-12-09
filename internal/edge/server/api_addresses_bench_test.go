package server

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
)

// stubLine est une ligne du verdict que le banc impose au moteur : le ton, la
// raison fermée, et ce que le service distant a répondu (le texte d'un tiers).
type stubLine struct {
	Tone     string
	Reason   string
	Received string
}

type stubVerdict struct {
	Name, Certificate, Answer stubLine
}

// witness est le texte de tiers que les tests cherchent dans les réponses :
// il porte un caractère de sens d'écriture (U+202E) que untrusted refuse.
const witness = "WITNESS-PROBE-TEXT \u202e<script>x</script>"

var (
	goodLine = stubLine{Tone: "ok"}
	goodStub = stubVerdict{Name: goodLine, Certificate: goodLine, Answer: goodLine}
)

func (stub stubVerdict) verdict(at time.Time) directory.Verdict {
	line := func(from stubLine) directory.VerdictLine {
		written := directory.VerdictLine{Tone: directory.Tone(from.Tone), Reason: from.Reason}
		if from.Tone != "ok" {
			written.Todo = &directory.Todo{Key: "address.todo_stub", Args: map[string]string{"host": "stub"}}
		}
		return written
	}
	return directory.Verdict{
		CheckedAt:   at,
		Name:        line(stub.Name),
		Certificate: directory.CertificateLine{VerdictLine: line(stub.Certificate)},
		Answer:      directory.AnswerLine{VerdictLine: line(stub.Answer), Received: stub.Answer.Received},
	}
}

// stubJudge rend, par hôte, le verdict que le banc lui a imposé : « Vérifier »
// se joue sans réseau.
type stubJudge struct {
	mu       sync.Mutex
	verdicts map[string]directory.Verdict
}

func (judge *stubJudge) Judge(_ context.Context, address directory.Address, _ directory.MachineReach) directory.Verdict {
	judge.mu.Lock()
	defer judge.mu.Unlock()
	return judge.verdicts[address.Host]
}

// JudgeName rend la ligne « Nom » du verdict imposé à l'hôte.
func (judge *stubJudge) JudgeName(ctx context.Context, host string, machine directory.MachineReach) directory.VerdictLine {
	return judge.Judge(ctx, directory.Address{Host: host}, machine).Name
}

// CheckBaseDomain rend le verdict imposé à l'enregistrement générique ;
// sans, le générique est bon.
func (judge *stubJudge) CheckBaseDomain(_ context.Context, reach directory.MachineReach) directory.BaseDomainVerdict {
	judge.mu.Lock()
	defer judge.mu.Unlock()
	verdict := judge.verdicts["*."+reach.BaseDomain]
	if verdict.Name.Tone == "" {
		verdict.Name.Tone = directory.ToneOK
	}
	return directory.BaseDomainVerdict{CheckedAt: verdictAt, Name: "kagu-0123456789abcdef." + reach.BaseDomain, VerdictLine: verdict.Name}
}

var verdictAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// seedAddress pose une adresse checked sur le service, dont le dernier verdict
// est celui du banc ; elle rend l'identifiant de l'adresse. Le banc fait
// aussi que « Vérifier » rend ce verdict sans réseau.
func (ts *testServer) seedAddress(t *testing.T, serviceID, host string, stub stubVerdict) string {
	t.Helper()
	if ts.judge == nil {
		ts.judge = &stubJudge{verdicts: map[string]directory.Verdict{}}
		ts.directory.SetAddressJudge(ts.judge)
	}
	addressID := storetest.InsertAddress(t, ts.db, serviceID, host)
	verdict := stub.verdict(verdictAt)
	ts.judge.mu.Lock()
	ts.judge.verdicts[host] = verdict
	ts.judge.mu.Unlock()
	if err := ts.db.SaveAddressVerdict(context.Background(), addressID, verdict); err != nil {
		t.Fatal(err)
	}
	return addressID
}

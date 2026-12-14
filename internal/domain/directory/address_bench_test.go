package directory

import (
	"context"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/tlsinspect"
)

// verdictBench est le monde que le verdict voit : ce que le DNS répond, ce que
// la machine porte, ce que les deux moteurs (tlsinspect.Inspect,
// probe.Checker.Check) rendraient. Les moteurs sont des faux qui notent
// chaque appel : « aucune connexion » se lit dans Calls.
type verdictBench struct {
	// Resolves : nom -> adresses rendues par le DNS. Un nom absent ne résout pas.
	Resolves map[string][]string
	// MachineCarries : les adresses de la machine du service, publiques ou
	// non (la boucle locale et le pont Docker y sont, comme sur une vraie machine).
	MachineCarries []string
	// Certificate et Answer : ce que les moteurs rendent, par hôte.
	Certificate map[string]tlsinspect.Report
	Answer      map[string]probe.Result
	// AnswerFor, s'il porte le motif attendu de la tâche, remplace Answer :
	// ce que la sonde rendrait de la même réponse jugée contre ce motif.
	AnswerFor map[string]probe.Result
	// SSOHosts : les adresses du service qui fournit sso sur la machine.
	SSOHosts []string

	// Calls est rempli par run : chaque appel d'un moteur, dans l'ordre.
	Calls []engineCall
}

// engineCall : un moteur appelé, pour quel hôte, avec ou sans le droit au
// réseau privé. Le verdict ne l'appelle jamais avec.
type engineCall struct {
	Engine       string // « inspect » ou « check »
	Host         string
	AllowPrivate bool
	// ExpectedStatus : le motif de la tâche envoyée à la sonde (check).
	ExpectedStatus string
	// FollowRedirects : ce que la tâche envoyée à la sonde demandait (check).
	FollowRedirects bool
}

// verdictLine : une ligne du verdict vue par les tests.
type verdictLine struct {
	Tone   string // ok, warn, danger, idle (non essayée)
	Reason string
	Todo   todo
}

type todo struct {
	Key  string
	Args map[string]string
}

type verdictLines struct {
	Name, Certificate, Answer verdictLine
}

type benchResolver struct{ bench *verdictBench }

func (r benchResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	addresses, found := r.bench.Resolves[host]
	if !found {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var resolved []net.IPAddr
	for _, address := range addresses {
		resolved = append(resolved, net.IPAddr{IP: net.ParseIP(address)})
	}
	return resolved, nil
}

// LookupNS : aucun nom du banc n'est l'apex d'une zone.
func (r benchResolver) LookupNS(_ context.Context, host string) ([]*net.NS, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

type benchProber struct{ bench *verdictBench }

func (p benchProber) Check(_ context.Context, task probe.Task, _ time.Time) probe.Result {
	address, err := probe.ParseTarget(probe.KindHTTP, task.Target)
	if err != nil {
		return probe.Result{Outcome: probe.OutcomeDown, Reason: probe.ReasonAddress}
	}
	p.bench.Calls = append(p.bench.Calls, engineCall{Engine: "check", Host: address.Host, ExpectedStatus: task.ExpectedStatus, FollowRedirects: task.FollowRedirects})
	if judged, found := p.bench.AnswerFor[task.ExpectedStatus]; found {
		return judged
	}
	return p.bench.Answer[address.Host]
}

// run joue le verdict d'une adresse https://host/ dans le monde du banc.
func (b *verdictBench) run(t *testing.T, host string, now time.Time) verdictLines {
	t.Helper()
	return b.runAddress(t, Address{Host: host, Path: DefaultAddressPath}, now)
}

// runAddress juge une adresse entière (ses cases comprises).
func (b *verdictBench) runAddress(t *testing.T, address Address, now time.Time) verdictLines {
	t.Helper()
	checker := AddressChecker{
		resolver: benchResolver{b},
		inspect: func(_ context.Context, rawURL string, allowPrivate bool) (tlsinspect.Report, error) {
			// Comme tlsinspect : une adresse qui ne se lit pas comme https://hôte[:port] est refusée.
			parsed, err := url.Parse(rawURL)
			if err != nil || parsed.Hostname() == "" {
				return tlsinspect.Report{}, tlsinspect.ErrURLInvalid
			}
			b.Calls = append(b.Calls, engineCall{Engine: "inspect", Host: parsed.Hostname(), AllowPrivate: allowPrivate})
			return b.Certificate[parsed.Hostname()], nil
		},
		prober: benchProber{b},
		now:    func() time.Time { return now },
	}
	verdict := checker.Judge(context.Background(), address, MachineReach{Addresses: b.MachineCarries, SSOHosts: b.SSOHosts})
	return verdictLines{
		Name:        linesOf(verdict.Name),
		Certificate: linesOf(verdict.Certificate.VerdictLine),
		Answer:      linesOf(verdict.Answer.VerdictLine),
	}
}

func linesOf(line VerdictLine) verdictLine {
	seen := verdictLine{Tone: string(line.Tone), Reason: line.Reason}
	if line.Todo != nil {
		seen.Todo = todo{Key: line.Todo.Key, Args: line.Todo.Args}
	}
	return seen
}

func (b *verdictBench) callsTo(engine string) []engineCall {
	var calls []engineCall
	for _, call := range b.Calls {
		if call.Engine == engine {
			calls = append(calls, call)
		}
	}
	return calls
}

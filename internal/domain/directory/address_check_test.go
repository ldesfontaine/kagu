package directory

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/tlsinspect"
)

// R-D5-7 : une machine dont aucune adresse n'est publique (un homelab derrière
// une box) n'a jamais la ligne Nom verte : orange, sans adresse attendue
// (ARB-28, point 4).
func TestR_D5_7_AMachineWithoutAPublicAddressIsNeverGreen(t *testing.T) {
	for name, carries := range map[string][]string{
		"aucune adresse":    nil,
		"adresse privée":    {"192.168.1.20:8080"},
		"boucle et pont":    {"127.0.0.1", "172.17.0.1"},
		"adresse illisible": {"vps-1.local"},
	} {
		t.Run(name, func(t *testing.T) {
			bench := workingBench()
			bench.MachineCarries = carries

			lines := bench.run(t, wikiHost, verdictNow)

			if lines.Name.Tone != "warn" || lines.Name.Todo.Key != "address.todo_elsewhere" {
				t.Errorf("ligne Nom %+v, orange avec la phrase « ailleurs » attendue", lines.Name)
			}
			if len(bench.callsTo("inspect")) != 1 || len(bench.callsTo("check")) != 1 {
				t.Errorf("certificat et réponse attendus : %+v", bench.Calls)
			}
		})
	}
}

// R-D5-7 : sans adresse publique connue, le nom qui ne résout pas donne la
// phrase de la box, sans inventer l'adresse à écrire.
func TestR_D5_7_ANameThatDoesNotResolveOnAMachineWithoutPublicAddressSaysSo(t *testing.T) {
	bench := workingBench()
	bench.MachineCarries = []string{"192.168.1.20"}
	delete(bench.Resolves, wikiHost)

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Name.Todo.Key != "address.todo_a_record_box" || lines.Name.Todo.Args["host"] != wikiHost {
		t.Errorf("phrase %+v", lines.Name.Todo)
	}
	if _, invented := lines.Name.Todo.Args["ip"]; invented {
		t.Errorf("une adresse inventée : %v", lines.Name.Todo.Args)
	}
	if len(bench.Calls) != 0 {
		t.Errorf("connexions tentées : %+v", bench.Calls)
	}
}

// Le texte que le service a présenté est celui d'un tiers : nettoyé (sens
// d'écriture) et borné, et jamais une raison ni une phrase.
func TestR_D5_7_WhatTheProbeReceivedIsStrippedAndBounded(t *testing.T) {
	bench := workingBench()
	subject := "WITNESS-PROBE-TEXT \u202e" + strings.Repeat("é", 400)
	bench.Answer[wikiHost] = probe.Result{
		Outcome: probe.OutcomeDown, Reason: probe.ReasonStatus,
		Certificate: &probe.Certificate{Subject: subject},
	}
	checker := AddressChecker{
		resolver: benchResolver{bench},
		inspect: func(context.Context, string, bool) (tlsinspect.Report, error) {
			return goodCertificate(), nil
		},
		prober: benchProber{bench},
		now:    func() time.Time { return verdictNow },
	}

	verdict := checker.Judge(context.Background(), Address{Host: wikiHost, Path: "/"}, MachineReach{Addresses: []string{machineIP}})

	received := verdict.Answer.Received
	if !strings.HasPrefix(received, "WITNESS-PROBE-TEXT ") || strings.ContainsRune(received, '\u202e') {
		t.Errorf("texte reçu non nettoyé : %q", received)
	}
	if len(received) > probe.MaxIssuerLength {
		t.Errorf("texte reçu de %d octets, borne %d", len(received), probe.MaxIssuerLength)
	}
	for _, text := range []string{verdict.Answer.Reason, verdict.Name.Reason, verdict.Certificate.Reason} {
		if strings.Contains(text, "WITNESS") {
			t.Errorf("le texte d'un tiers dans une raison : %q", text)
		}
	}
	if args := verdict.Answer.Todo.Args; strings.Contains(args["host"]+args["code"], "WITNESS") {
		t.Errorf("le texte d'un tiers dans la phrase : %v", args)
	}
}

// R-D5-7 : un certificat reconnu qui expire dans moins de trente jours (le
// seuil des sondes) est orange avec sa phrase ; expiré, il est rouge.
func TestR_D5_7_AnExpiringCertificateIsOrangeAndAnExpiredOneIsRed(t *testing.T) {
	cases := map[string]struct {
		report tlsinspect.Report
		tone   string
		reason string
	}{
		"dans 20 jours": {tlsinspect.Report{Outcome: tlsinspect.Trusted, NotAfter: verdictNow.Add(20 * 24 * time.Hour)}, "warn", "expiring"},
		"expiré hier":   {tlsinspect.Report{Outcome: tlsinspect.Trusted, NotAfter: verdictNow.Add(-24 * time.Hour)}, "danger", "expired"},
		"non reconnu":   {tlsinspect.Report{Outcome: tlsinspect.Untrusted, NotAfter: verdictNow.Add(90 * 24 * time.Hour)}, "danger", "untrusted"},
		"injoignable":   {tlsinspect.Report{Outcome: tlsinspect.Unreachable, Cause: tlsinspect.CauseRefused}, "danger", "refused"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			bench := workingBench()
			bench.Certificate[wikiHost] = test.report

			lines := bench.run(t, wikiHost, verdictNow)

			if lines.Certificate.Tone != test.tone || lines.Certificate.Reason != test.reason {
				t.Errorf("ligne Certificat %+v, %s et %s attendus", lines.Certificate, test.tone, test.reason)
			}
			if lines.Certificate.Todo.Key != "address.todo_cert_"+test.reason {
				t.Errorf("phrase %q", lines.Certificate.Todo.Key)
			}
		})
	}
}

func TestAddressOfURL_ReadsTheHostAndThePathOfAPublicURL(t *testing.T) {
	cases := map[string][2]string{
		"https://wiki.example.org":          {"wiki.example.org", "/"},
		"http://Plain.Example.ORG:8080":     {"plain.example.org", "/"},
		"https://example.org/blog?x=1#haut": {"example.org", "/blog"},
		"https://[2001:db8::1]:8443/":       {"2001:db8::1", "/"},
	}
	for raw, want := range cases {
		host, path, ok := AddressOfURL(raw)
		if !ok || host != want[0] || path != want[1] {
			t.Errorf("%q : %q %q %v, %q %q attendus", raw, host, path, ok, want[0], want[1])
		}
	}
	for _, raw := range []string{"", "wiki.example.org", "ftp://wiki.example.org", "https://", "http://%zz"} {
		if _, _, ok := AddressOfURL(raw); ok {
			t.Errorf("%q lue comme une adresse", raw)
		}
	}
}

// Une seule définition de l'état d'une adresse : le ton de sa pire ligne, et
// « en défaut » est rouge seulement (R-G1-11) ; ni l'orange ni le non essayé.
func TestVerdictTone_IsTheWorstLineAndOnlyRedIsBad(t *testing.T) {
	line := func(tone Tone) VerdictLine { return VerdictLine{Tone: tone} }
	verdict := func(name, certificate, answer Tone) Verdict {
		return Verdict{Name: line(name), Certificate: CertificateLine{VerdictLine: line(certificate)}, Answer: AnswerLine{VerdictLine: line(answer)}}
	}
	cases := []struct {
		verdict Verdict
		tone    Tone
		bad     bool
	}{
		{verdict(ToneOK, ToneOK, ToneOK), ToneOK, false},
		{verdict(ToneWarn, ToneOK, ToneOK), ToneWarn, false},
		{verdict(ToneWarn, ToneOK, ToneDanger), ToneDanger, true},
		{verdict(ToneOK, ToneDanger, ToneIdle), ToneDanger, true},
		{verdict(ToneDanger, ToneIdle, ToneIdle), ToneDanger, true},
		{verdict(ToneIdle, ToneIdle, ToneIdle), ToneIdle, false},
	}
	for _, test := range cases {
		if got := test.verdict.Tone(); got != test.tone || test.verdict.IsBad() != test.bad {
			t.Errorf("%+v : ton %s, en défaut %v ; %s et %v attendus", test.verdict, got, test.verdict.IsBad(), test.tone, test.bad)
		}
	}
}

// Une adresse dont l'hôte est une IPv6 littérale se compose avec ses crochets
// pour les deux moteurs : sans eux, tlsinspect la refuse et la ligne Certificat
// passerait rouge à tort.
func TestR_ADR_4_AnIPv6LiteralHostIsComposedWithBrackets(t *testing.T) {
	const host = "2001:db8::1"
	bench := workingBench()
	bench.Resolves = map[string][]string{host: {host}}
	bench.MachineCarries = []string{host}
	bench.Certificate = map[string]tlsinspect.Report{host: goodCertificate()}
	bench.Answer = map[string]probe.Result{host: goodAnswer()}

	lines := bench.run(t, host, verdictNow)

	for name, line := range map[string]verdictLine{"Nom": lines.Name, "Certificat": lines.Certificate, "Réponse": lines.Answer} {
		if line.Tone != "ok" {
			t.Errorf("ligne %s : %+v, bonne attendue pour une IPv6 littérale", name, line)
		}
	}
	if got := webURL(host, "/blog"); got != "https://[2001:db8::1]/blog" {
		t.Errorf("adresse composée %q", got)
	}
	if got := webURL("wiki.example.org", ""); got != "https://wiki.example.org" {
		t.Errorf("adresse composée %q", got)
	}
}

// Une cause de tlsinspect sans phrase au catalogue ne fait pas une clé sans
// phrase : la ligne dit « other ».
func TestR_D5_7_AnUnknownCertificateCauseSaysOther(t *testing.T) {
	bench := workingBench()
	bench.Certificate[wikiHost] = tlsinspect.Report{Outcome: tlsinspect.Unreachable, Cause: "brand_new_cause"}

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Certificate.Reason != tlsinspect.CauseOther || lines.Certificate.Todo.Key != "address.todo_cert_other" {
		t.Errorf("ligne Certificat %+v", lines.Certificate)
	}
}

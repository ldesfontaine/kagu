package directory

import (
	"slices"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/kit/tlsinspect"
)

// PREP T07-04 : les tests du verdict (R-D5-7, R-D5-11 seconde moitié,
// R-ADR-4), écrits avant le moteur. Les adresses sont celles des plages de
// documentation (RFC 5737) : publiques pour la garde de sortie, jamais
// routées.

const (
	machineIP = "203.0.113.7"
	otherIP   = "198.51.100.4"
	wikiHost  = "wiki.example.org"
)

var verdictNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func goodCertificate() tlsinspect.Report {
	return tlsinspect.Report{Outcome: tlsinspect.Trusted, Subject: wikiHost, NotAfter: verdictNow.Add(60 * 24 * time.Hour)}
}

func goodAnswer() probe.Result {
	code := 200
	return probe.Result{Outcome: probe.OutcomeUp, Code: &code}
}

// workingBench : le nom pointe vers la machine, le certificat est reconnu, le
// service répond 200.
func workingBench() *verdictBench {
	return &verdictBench{
		Resolves:       map[string][]string{wikiHost: {machineIP}},
		MachineCarries: []string{machineIP, "127.0.0.1", "172.17.0.1"},
		Certificate:    map[string]tlsinspect.Report{wikiHost: goodCertificate()},
		Answer:         map[string]probe.Result{wikiHost: goodAnswer()},
	}
}

// R-D5-7 : un nom qui ne résout pas donne la phrase de l'enregistrement A, et
// rien n'est joint : ni certificat demandé, ni réponse attendue.
func TestR_D5_7_ANameThatDoesNotResolveGivesTheARecordSentenceAndNothingIsDialed(t *testing.T) {
	bench := workingBench()
	delete(bench.Resolves, wikiHost)

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Name.Tone == "ok" || lines.Name.Tone == "warn" {
		t.Errorf("ligne Nom : ton %q pour un nom qui ne résout pas", lines.Name.Tone)
	}
	if lines.Name.Todo.Key != "address.todo_a_record" {
		t.Errorf("phrase %q, « address.todo_a_record » attendue (clé proposée, PREP-T07-04.md)", lines.Name.Todo.Key)
	}
	if lines.Name.Todo.Args["host"] != wikiHost || lines.Name.Todo.Args["ip"] != machineIP {
		t.Errorf("la phrase dit l'hôte et l'adresse de la machine : %v", lines.Name.Todo.Args)
	}
	if len(bench.Calls) != 0 {
		t.Errorf("connexions tentées pour un nom qui ne résout pas : %+v", bench.Calls)
	}
	for _, line := range []verdictLine{lines.Certificate, lines.Answer} {
		if line.Tone == "ok" {
			t.Errorf("une ligne jamais essayée ne peut pas être bonne : %+v", line)
		}
	}
}

// R-D5-7 : un nom qui résout ailleurs est un avertissement, jamais une
// erreur ; le verdict continue (derrière une box, c'est normal).
func TestR_D5_7_ANameThatResolvesElsewhereIsOrangeNeverRed(t *testing.T) {
	bench := workingBench()
	bench.Resolves[wikiHost] = []string{otherIP}

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Name.Tone != "warn" {
		t.Errorf("ligne Nom : ton %q, « warn » attendu (orange, jamais rouge)", lines.Name.Tone)
	}
	if lines.Name.Todo.Key != "address.todo_elsewhere" || lines.Name.Todo.Args["ip"] != otherIP {
		t.Errorf("phrase %+v, « address.todo_elsewhere » avec l'adresse vue attendue (clé proposée)", lines.Name.Todo)
	}
	// Le reste du verdict se fait : l'adresse peut très bien marcher.
	if len(bench.callsTo("inspect")) != 1 || len(bench.callsTo("check")) != 1 {
		t.Errorf("certificat et réponse attendus malgré l'avertissement : %+v", bench.Calls)
	}
}

// R-D5-7 : un nom qui résout vers la machine est bon, sans phrase.
func TestR_D5_7_ANameThatResolvesToTheMachineIsGoodWithoutASentence(t *testing.T) {
	bench := workingBench()

	lines := bench.run(t, wikiHost, verdictNow)

	for name, line := range map[string]verdictLine{"Nom": lines.Name, "Certificat": lines.Certificate, "Réponse": lines.Answer} {
		if line.Tone != "ok" || line.Todo.Key != "" {
			t.Errorf("ligne %s : %+v, bonne et sans phrase attendue", name, line)
		}
	}
}

// R-D5-7 : chaque ligne qui n'est pas bonne porte sa phrase ; une ligne bonne
// n'en porte pas ; une ligne mauvaise ne cache pas les suivantes.
func TestR_D5_7_EveryLineThatIsNotGoodCarriesItsSentence(t *testing.T) {
	cases := map[string]func(*verdictBench){
		"certificat non reconnu": func(b *verdictBench) {
			b.Certificate[wikiHost] = tlsinspect.Report{Outcome: tlsinspect.Untrusted, Subject: wikiHost, NotAfter: verdictNow.Add(24 * time.Hour * 60)}
		},
		"certificat bientôt expiré": func(b *verdictBench) {
			b.Certificate[wikiHost] = tlsinspect.Report{Outcome: tlsinspect.Trusted, Subject: wikiHost, NotAfter: verdictNow.Add(24 * time.Hour * 3)}
		},
		"port 443 injoignable": func(b *verdictBench) {
			b.Certificate[wikiHost] = tlsinspect.Report{Outcome: tlsinspect.Unreachable, Cause: tlsinspect.CauseTimeout}
		},
		"le service répond 502": func(b *verdictBench) {
			code := 502
			b.Answer[wikiHost] = probe.Result{Outcome: probe.OutcomeDown, Code: &code, Reason: probe.ReasonStatus}
		},
		"la réponse ne vient pas": func(b *verdictBench) {
			b.Answer[wikiHost] = probe.Result{Outcome: probe.OutcomeDown, Reason: probe.ReasonRefused}
		},
	}
	// Témoin : sans mutation, tout est bon (et, tant que le moteur manque, le
	// test saute ici plutôt que de passer à vide par ses sous-tests).
	witness := workingBench()
	if lines := witness.run(t, wikiHost, verdictNow); lines.Name.Tone != "ok" || lines.Certificate.Tone != "ok" || lines.Answer.Tone != "ok" {
		t.Fatalf("le monde sans défaut n'est pas bon : %+v", lines)
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			bench := workingBench()
			mutate(bench)
			lines := bench.run(t, wikiHost, verdictNow)

			bad := 0
			for label, line := range map[string]verdictLine{"Nom": lines.Name, "Certificat": lines.Certificate, "Réponse": lines.Answer} {
				switch {
				case line.Tone == "ok" && line.Todo.Key != "":
					t.Errorf("ligne %s bonne avec une phrase : %+v", label, line)
				case line.Tone != "ok" && line.Todo.Key == "":
					t.Errorf("ligne %s %q sans phrase « ce qu'il reste à faire »", label, line.Tone)
				}
				if line.Tone != "ok" {
					bad++
				}
			}
			if bad == 0 {
				t.Error("aucune ligne mauvaise : le cas ne prouve rien")
			}
			if lines.Name.Tone != "ok" {
				t.Errorf("le nom est bon dans ce monde : %+v", lines.Name)
			}
		})
	}
}

// R-D5-11 (seconde moitié) : un nom qui résout vers la boucle locale, un pont
// Docker, le lien-local ou une IPv4 privée cachée dans une forme IPv6 n'est
// jamais joint : ligne Nom rouge, aucune connexion, même quand la machine
// porte l'adresse. C'est ce qui empêche un jeton de faire pointer
// x.attacker.example.org vers 127.0.0.1 pour lire le code HTTP d'un service local.
func TestR_D5_11_ANameThatResolvesToTheLoopbackOrABridgeIsRedAndNeverDialed(t *testing.T) {
	forbidden := []string{
		"127.0.0.1", "127.1.2.3", "::1", "::ffff:127.0.0.1",
		"172.17.0.1", "172.31.255.2", "10.0.0.5", "192.168.1.10",
		"169.254.169.254", "64:ff9b::a9fe:a9fe", "2002:a9fe:a9fe::1", "64:ff9b::a00:1",
	}
	// Témoin : le même monde, avec la machine pour cible, est joint.
	witness := workingBench()
	if lines := witness.run(t, wikiHost, verdictNow); lines.Name.Tone != "ok" || len(witness.Calls) == 0 {
		t.Fatalf("le témoin n'est pas joint : %+v %+v", lines, witness.Calls)
	}
	for _, address := range forbidden {
		t.Run(address, func(t *testing.T) {
			bench := workingBench()
			bench.Resolves[wikiHost] = []string{address}
			bench.MachineCarries = append(bench.MachineCarries, address)

			lines := bench.run(t, wikiHost, verdictNow)

			if lines.Name.Tone != "danger" {
				t.Errorf("ligne Nom : ton %q, « danger » attendu pour %s", lines.Name.Tone, address)
			}
			if lines.Name.Todo.Key == "" {
				t.Error("la ligne dit pourquoi : une phrase est attendue")
			}
			if len(bench.Calls) != 0 {
				t.Errorf("connexion tentée vers %s : %+v", address, bench.Calls)
			}
		})
	}
}

// R-D5-11 : un nom à plusieurs adresses dont une seule est interdite n'est pas
// joint par celle-là : le verdict ne choisit pas la première qui passe.
func TestR_D5_11_AMixedAnswerNeverDialsTheForbiddenAddress(t *testing.T) {
	bench := workingBench()
	bench.Resolves[wikiHost] = []string{machineIP, "127.0.0.1"}

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Name.Tone == "ok" {
		t.Errorf("une réponse qui contient la boucle locale ne peut pas être bonne : %+v", lines.Name)
	}
	for _, call := range bench.Calls {
		if call.AllowPrivate {
			t.Errorf("appel avec le droit au réseau privé : %+v", call)
		}
	}
}

// R-D5-11, la garde : quand le verdict joint quelqu'un, il le fait toujours
// sans le droit au réseau privé. Le premier piège du ticket : appeler Inspect
// tel quel, qui compose avec ce droit.
func TestR_D5_11_TheVerdictNeverUsesThePrivateNetworkRight(t *testing.T) {
	bench := workingBench()

	bench.run(t, wikiHost, verdictNow)

	if len(bench.Calls) == 0 {
		t.Fatal("aucun moteur appelé : le témoin ne prouve rien")
	}
	for _, call := range bench.Calls {
		if call.AllowPrivate {
			t.Errorf("%s a été appelé avec le droit au réseau privé pour %s", call.Engine, call.Host)
		}
	}
	engines := []string{}
	for _, call := range bench.Calls {
		engines = append(engines, call.Engine)
	}
	if !slices.Equal(engines, []string{"inspect", "check"}) {
		t.Errorf("moteurs appelés %v, attendus : tlsinspect.Inspect puis probe.Checker.Check, dans cet ordre", engines)
	}
}

// R-ADR-4 : chaque adresse est vérifiée (le nom résout, le certificat est
// bon, ça répond) et le verdict dit ce qu'il reste à faire. Les trois lignes
// sont toujours rendues, dans l'ordre nom, certificat, réponse.
func TestR_ADR_4_EveryAddressIsCheckedOnThreeLines(t *testing.T) {
	bench := workingBench()

	lines := bench.run(t, wikiHost, verdictNow)

	for name, line := range map[string]verdictLine{"Nom": lines.Name, "Certificat": lines.Certificate, "Réponse": lines.Answer} {
		if line.Tone == "" {
			t.Errorf("ligne %s absente", name)
		}
	}
	inspected, checked := bench.callsTo("inspect"), bench.callsTo("check")
	if len(inspected) != 1 || inspected[0].Host != wikiHost {
		t.Errorf("tlsinspect.Inspect : %+v, un appel pour %s attendu", inspected, wikiHost)
	}
	if len(checked) != 1 || checked[0].Host != wikiHost {
		t.Errorf("probe.Checker.Check : %+v, un appel pour %s attendu", checked, wikiHost)
	}
}

// R-ADR-4 : une adresse qui n'est pas bonne ne ferme pas le verdict aux
// autres lignes : un certificat refusé laisse la réponse se lire.
func TestR_ADR_4_ABadCertificateDoesNotHideTheAnswer(t *testing.T) {
	bench := workingBench()
	bench.Certificate[wikiHost] = tlsinspect.Report{Outcome: tlsinspect.Untrusted, Subject: wikiHost, NotAfter: verdictNow.Add(24 * time.Hour * 60)}

	lines := bench.run(t, wikiHost, verdictNow)

	if lines.Certificate.Tone == "ok" {
		t.Errorf("certificat non reconnu jugé bon : %+v", lines.Certificate)
	}
	if len(bench.callsTo("check")) != 1 {
		t.Errorf("la réponse n'a pas été lue : %+v", bench.Calls)
	}
}

// R-D5-20 : le verdict lit l'en-tête de la réponse. Case cochée sans
// en-tête (un proxy pas encore redéployé, ou déjà en place sans la ligne) :
// orange ; principal qui répond noindex : orange ; sinon la ligne reste bonne.
func TestR_D5_20_TheVerdictWarnsWhenTheRobotsHeaderDisagreesWithTheBox(t *testing.T) {
	cases := []struct {
		name       string
		noIndex    bool
		inMain     bool
		robotsTag  string
		wantReason string
	}{
		{"préproduction, en-tête là", true, false, "noindex, nofollow", ""},
		{"préproduction, en-tête absent", true, false, "", ReasonNoIndexMissing},
		{"préproduction, en-tête sans noindex", true, false, "nofollow", ReasonNoIndexMissing},
		{"principal, rien", false, true, "", ""},
		{"principal qui répond noindex", false, true, "noindex", ReasonNoIndexOnMain},
		{"principal qui répond none pour un moteur", false, true, "googlebot: none", ReasonNoIndexOnMain},
		{"hors principal, case décochée, en-tête de l'application", false, false, "noindex", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bench := workingBench()
			answer := goodAnswer()
			answer.RobotsTag = c.robotsTag
			bench.Answer[wikiHost] = answer
			lines := bench.runAddress(t, Address{Host: wikiHost, Path: DefaultAddressPath, NoIndex: c.noIndex, InMain: c.inMain}, verdictNow)
			switch {
			case c.wantReason == "" && (lines.Answer.Tone != "ok" || lines.Answer.Reason != ""):
				t.Fatalf("ligne Réponse %+v, bonne attendue", lines.Answer)
			case c.wantReason != "" && (lines.Answer.Tone != "warn" || lines.Answer.Reason != c.wantReason):
				t.Fatalf("ligne Réponse %+v, orange %q attendue", lines.Answer, c.wantReason)
			}
		})
	}
}

// R-D5-21 : la sonde part sans identifiants ; une adresse à mot de passe
// doit répondre 401, et R-D5-20 se juge alors sur ce 401. AnswerFor rend ce
// que la sonde dirait de la même réponse contre chaque motif.
func TestR_D5_21_TheVerdictExpectsARefusalOnAPasswordProtectedAddress(t *testing.T) {
	refused, served := 401, 200
	protected := Address{Host: wikiHost, Path: DefaultAddressPath, NoIndex: true, BasicUser: "client"}
	refusal := func(robotsTag string) map[string]probe.Result {
		return map[string]probe.Result{
			"401": {Outcome: probe.OutcomeUp, Code: &refused, RobotsTag: robotsTag},
			"2xx": {Outcome: probe.OutcomeDown, Code: &refused, Reason: probe.ReasonStatus, RobotsTag: robotsTag},
		}
	}

	t.Run("motif envoyé à la sonde", func(t *testing.T) {
		for _, c := range []struct {
			user, want string
		}{{"client", "401"}, {"", "2xx"}} {
			bench := workingBench()
			bench.runAddress(t, Address{Host: wikiHost, Path: DefaultAddressPath, BasicUser: c.user}, verdictNow)
			checks := bench.callsTo("check")
			if len(checks) != 1 || checks[0].ExpectedStatus != c.want {
				t.Errorf("utilisateur %q : %+v, motif %q attendu", c.user, checks, c.want)
			}
		}
	})
	t.Run("401 avec l'en-tête : bonne", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = refusal("noindex, nofollow")
		if lines := bench.runAddress(t, protected, verdictNow); lines.Answer.Tone != "ok" || lines.Answer.Reason != "" {
			t.Fatalf("ligne Réponse %+v, bonne attendue", lines.Answer)
		}
	})
	t.Run("401 sans l'en-tête : orange", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = refusal("")
		if lines := bench.runAddress(t, protected, verdictNow); lines.Answer.Tone != "warn" || lines.Answer.Reason != ReasonNoIndexMissing {
			t.Fatalf("ligne Réponse %+v, orange %q attendue", lines.Answer, ReasonNoIndexMissing)
		}
	})
	t.Run("200 sur une adresse à mot de passe : pas bonne", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = map[string]probe.Result{
			"401": {Outcome: probe.OutcomeDown, Code: &served, Reason: probe.ReasonStatus, RobotsTag: "noindex, nofollow"},
			"2xx": {Outcome: probe.OutcomeUp, Code: &served, RobotsTag: "noindex, nofollow"},
		}
		lines := bench.runAddress(t, protected, verdictNow)
		if lines.Answer.Tone != "danger" || lines.Answer.Reason != ReasonProtectionMissing {
			t.Fatalf("ligne Réponse %+v, rouge %q attendue", lines.Answer, ReasonProtectionMissing)
		}
		if lines.Answer.Todo.Key != "address.todo_answer_"+ReasonProtectionMissing || len(lines.Answer.Todo.Args) != 1 {
			t.Fatalf("phrase %+v : clé protection_missing et le seul hôte attendus", lines.Answer.Todo)
		}
	})
	t.Run("401 : jamais la raison de protection absente", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = refusal("noindex, nofollow")
		if lines := bench.runAddress(t, protected, verdictNow); lines.Answer.Reason == ReasonProtectionMissing {
			t.Fatalf("ligne Réponse %+v", lines.Answer)
		}
	})
	t.Run("500 sur une adresse à mot de passe : phrase de statut", func(t *testing.T) {
		broken := 500
		bench := workingBench()
		bench.AnswerFor = map[string]probe.Result{"401": {Outcome: probe.OutcomeDown, Code: &broken, Reason: probe.ReasonStatus}}
		if lines := bench.runAddress(t, protected, verdictNow); lines.Answer.Reason != string(probe.ReasonStatus) {
			t.Fatalf("ligne Réponse %+v, raison %q attendue", lines.Answer, probe.ReasonStatus)
		}
	})
}

// R-D5-21 : derrière le SSO, la sonde ne suit pas la redirection (elle
// finirait sur le portail, en 200, même sans forwardAuth) ; elle attend 302
// ou 401, et un 2xx met la ligne Réponse en alerte.
func TestR_D5_21_TheVerdictOfAnSSOAddressDoesNotFollowTheRedirect(t *testing.T) {
	guarded := Address{Host: wikiHost, Path: DefaultAddressPath, SSO: true}
	redirected, served := 302, 200

	t.Run("tâche envoyée à la sonde", func(t *testing.T) {
		bench := workingBench()
		bench.runAddress(t, guarded, verdictNow)
		checks := bench.callsTo("check")
		if len(checks) != 1 || checks[0].FollowRedirects || checks[0].ExpectedStatus != "302,401" {
			t.Fatalf("%+v : ni redirection suivie ni motif autre que 302,401 attendus", checks)
		}
	})
	t.Run("sans SSO, les redirections restent suivies", func(t *testing.T) {
		bench := workingBench()
		bench.runAddress(t, Address{Host: wikiHost, Path: DefaultAddressPath}, verdictNow)
		if checks := bench.callsTo("check"); len(checks) != 1 || !checks[0].FollowRedirects || checks[0].ExpectedStatus != "2xx" {
			t.Fatalf("%+v : redirections suivies et 2xx attendus", checks)
		}
	})
	t.Run("302 vers le portail : bonne", func(t *testing.T) {
		bench := workingBench()
		bench.SSOHosts = []string{"auth.example.org"}
		bench.AnswerFor = map[string]probe.Result{"302,401": {Outcome: probe.OutcomeUp, Code: &redirected, LocationHost: "auth.example.org"}}
		if lines := bench.runAddress(t, guarded, verdictNow); lines.Answer.Tone != "ok" {
			t.Fatalf("ligne Réponse %+v, bonne attendue", lines.Answer)
		}
	})
	t.Run("2xx : en alerte", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = map[string]probe.Result{
			"302,401": {Outcome: probe.OutcomeDown, Code: &served, Reason: probe.ReasonStatus},
			"2xx":     {Outcome: probe.OutcomeUp, Code: &served},
		}
		lines := bench.runAddress(t, guarded, verdictNow)
		if lines.Answer.Tone != "danger" || lines.Answer.Reason != string(probe.ReasonStatus) {
			t.Fatalf("ligne Réponse %+v, rouge %q attendue : forwardAuth manquant", lines.Answer, probe.ReasonStatus)
		}
	})
}

// R-D5-21 : un 302 que l'application pose elle-même (vers sa propre page de
// connexion) ne passe pas pour celui du SSO : seul un 302 vers l'hôte d'une
// adresse du service qui fournit sso est bon ; ailleurs, la ligne est rouge.
func TestR_D5_21_AnSSOAddressRedirectingElsewhereThanTheSSOIsDanger(t *testing.T) {
	guarded := Address{Host: wikiHost, Path: DefaultAddressPath, SSO: true}
	redirected, refused := 302, 401
	cases := []struct {
		name         string
		ssoHosts     []string
		answer       probe.Result
		wantTone     string
		wantReason   string
		wantTodoCode bool
	}{
		{"vers le SSO", []string{"auth.example.org"}, probe.Result{Outcome: probe.OutcomeUp, Code: &redirected, LocationHost: "auth.example.org"}, "ok", "", false},
		{"vers sa propre connexion (Location relative)", []string{"auth.example.org"}, probe.Result{Outcome: probe.OutcomeUp, Code: &redirected}, "danger", ReasonSSORedirectElsewhere, true},
		{"vers l'hôte même de l'adresse", []string{"auth.example.org"}, probe.Result{Outcome: probe.OutcomeUp, Code: &redirected, LocationHost: wikiHost}, "danger", ReasonSSORedirectElsewhere, true},
		{"vers un tiers", []string{"auth.example.org"}, probe.Result{Outcome: probe.OutcomeUp, Code: &redirected, LocationHost: "evil.example.net"}, "danger", ReasonSSORedirectElsewhere, true},
		{"aucun SSO connu de la machine", nil, probe.Result{Outcome: probe.OutcomeUp, Code: &redirected, LocationHost: "auth.example.org"}, "danger", ReasonSSORedirectElsewhere, true},
		{"401 : refus sans Location", []string{"auth.example.org"}, probe.Result{Outcome: probe.OutcomeUp, Code: &refused}, "ok", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bench := workingBench()
			bench.SSOHosts = c.ssoHosts
			bench.AnswerFor = map[string]probe.Result{"302,401": c.answer}
			lines := bench.runAddress(t, guarded, verdictNow)
			if lines.Answer.Tone != c.wantTone || lines.Answer.Reason != c.wantReason {
				t.Fatalf("ligne Réponse %+v, %s %q attendus", lines.Answer, c.wantTone, c.wantReason)
			}
			if c.wantTodoCode && lines.Answer.Todo.Key != "address.todo_answer_"+ReasonSSORedirectElsewhere {
				t.Fatalf("phrase %q", lines.Answer.Todo.Key)
			}
		})
	}
	t.Run("sans SSO, la Location ne compte pas", func(t *testing.T) {
		bench := workingBench()
		bench.AnswerFor = map[string]probe.Result{"2xx": {Outcome: probe.OutcomeUp, Code: new(int), LocationHost: "evil.example.net"}}
		if lines := bench.runAddress(t, Address{Host: wikiHost, Path: DefaultAddressPath}, verdictNow); lines.Answer.Tone != "ok" {
			t.Fatalf("ligne Réponse %+v", lines.Answer)
		}
	})
}

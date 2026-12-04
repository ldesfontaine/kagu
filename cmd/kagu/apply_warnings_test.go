package main

import (
	"net/http"
	"strings"
	"testing"
)

// Le plan de W-M8 tel que le serveur le rend : les signaux dont le champ
// existe (QA-27), celui d'un fichier qui cite un secret compris (E05-04),
// puis les changements.
var planWithSignals = strings.Replace(planWithChanges, `"changes": [`, `"warnings": [
    {"key": "manifest.warn_new_registry", "kind": "service", "name": "app-1/shop", "value": "registry.example.net/shop/app"},
    {"key": "manifest.warn_file_secret", "kind": "service", "name": "app-1/shop", "value": "app/config.yml"},
    {"key": "manifest.warn_probe_private", "kind": "probe", "name": "docker-api", "value": "127.0.0.1:2375"},
    {"key": "manifest.warn_socle", "kind": "service", "name": "socle/production/sso", "value": "socle"}
  ],
  "changes": [`, 1)

var signalLines = []string{
	"  ! service app-1/shop : le dépôt d'image « registry.example.net/shop/app » n'est utilisé par aucun service de l'annuaire.",
	"  ! service app-1/shop : le fichier « app/config.yml », ajouté ou changé, cite un secret.",
	"  ! sonde docker-api : la sonde vise « 127.0.0.1:2375 », sur le réseau local ou la boucle locale.",
	"  ! service socle/production/sso : service du projet « socle », qui tient la porte (proxy, SSO).",
}

func TestR_C1_11_SixSignalsComeFirstBeforeTheDiff(t *testing.T) {
	fake := &fakeServer{plans: []string{planWithSignals}, applies: []fakeAnswer{{http.StatusCreated, appliedAnswer}}}
	out, err := runApplyCommandColored(t, fake, "o\n", true, true)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	diff := strings.Index(out, "Plan pour kagu.yaml")
	question := strings.Index(out, confirmQuestion)
	if diff < 0 || question < diff {
		t.Fatalf("the diff, then the question:\n%s", out)
	}
	lines := append([]string{"À lire avant les changements"}, signalLines...)
	for _, line := range lines {
		at := strings.Index(out, redOn+line+redOff+"\n")
		if at < 0 || at > diff {
			t.Errorf("%q must be in red before the diff:\n%q", line, out)
		}
	}
}

// Hors d'un terminal (-yes dans un cron), les signaux s'écrivent, sans
// séquence de couleur.
func TestR_C1_11_NoColorOutsideATerminal(t *testing.T) {
	fake := &fakeServer{plans: []string{planWithSignals}, applies: []fakeAnswer{{http.StatusCreated, appliedAnswer}}}
	out, err := runApplyCommand(t, fake, "", false, "-yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("an escape sequence outside a terminal:\n%q", out)
	}
	diff := strings.Index(out, "Plan pour kagu.yaml")
	for _, line := range signalLines {
		if at := strings.Index(out, line+"\n"); at < 0 || at > diff {
			t.Errorf("%q must come before the diff:\n%s", line, out)
		}
	}
}

// Un signal venu d'un serveur pris n'écrit pas de séquence au terminal : son
// nom et sa valeur passent par printable, sa clé aussi.
func TestR_C1_11_ServerSignalTextIsPrintedStripped(t *testing.T) {
	hostile := strings.Replace(planWithChanges, `"changes": [`, `"warnings": [
    {"key": "manifest.warn_socle\u001b[2J", "kind": "service", "name": "x\u001b]0;pwned\u0007", "value": "socle\u001b[8m"}
  ],
  "changes": [`, 1)
	fake := &fakeServer{plans: []string{hostile}, applies: []fakeAnswer{{http.StatusCreated, appliedAnswer}}}
	out, err := runApplyCommand(t, fake, "", false, "-yes")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.ContainsAny(out, "\x1b\x07") {
		t.Fatalf("a server escape reached the terminal:\n%q", out)
	}
}

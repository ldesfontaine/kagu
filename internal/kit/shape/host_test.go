package shape

import (
	"strings"
	"testing"
)

// La forme canonique d'un hôte (R-D5-16, R-ADR-8) : minuscules, sans point
// final, sans port ni crochets, ASCII seul. Une seule fonction ; l'hôte de
// public_url et l'hôte d'une adresse de service se comparent par elle.

func TestR_D5_16_OneHostHasOneCanonicalForm(t *testing.T) {
	same := []string{
		"kagu.exemple.fr",
		"KAGU.exemple.fr",
		"Kagu.Exemple.FR",
		"kagu.exemple.fr.",
		"KAGU.EXEMPLE.FR.",
		"kagu.exemple.fr:443",
		"KAGU.exemple.fr.:8443",
	}
	want := CanonicalHost(same[0])
	if want != "kagu.exemple.fr" {
		t.Fatalf("CanonicalHost(%q) = %q, attendu %q", same[0], want, "kagu.exemple.fr")
	}
	for _, host := range same {
		if got := CanonicalHost(host); got != want {
			t.Errorf("CanonicalHost(%q) = %q, attendu %q", host, got, want)
		}
	}
}

// Un nom non ASCII n'a pas de forme : il s'écrit en xn-- (ARB-49, point D).
// Pleine chasse et point idéographique sont refusés de même, jamais devinés.
func TestR_D5_16_ANonASCIINameHasNoCanonicalForm(t *testing.T) {
	for _, host := range []string{
		"\u00e9t\u00e9.exemple.fr", "e\u0301te\u0301.exemple.fr", "b\u00fccher.exemple.fr",
		"\uff4b\uff41\uff47\uff55.exemple.fr", "kagu\u3002exemple\u3002fr",
	} {
		if got := CanonicalHost(host); got != "" {
			t.Errorf("CanonicalHost(%q) = %q, \"\" attendu", host, got)
		}
	}
	if got := CanonicalHost("XN--T-9FAB.exemple.fr."); got != "xn--t-9fab.exemple.fr" {
		t.Errorf("la forme xn-- doit passer : %q", got)
	}
}

// Deux noms différents restent deux hôtes : la forme canonique ne confond rien
// de plus qu'un navigateur.
func TestR_D5_16_TwoDifferentNamesStayTwoHosts(t *testing.T) {
	pairs := [][2]string{
		{"kagu.exemple.fr", "kagu.exemple.org"},
		{"kagu.exemple.fr", "xkagu.exemple.fr"},
		{"kagu.exemple.fr", "kagu.exemple.fr.evil.test"},
		{"kagu.exemple.fr", "api.kagu.exemple.fr"},
		{"xn--t-9fab.exemple.fr", "ete.exemple.fr"},
		{"wiki.exemple.fr", "wiki-2.exemple.fr"},
	}
	for _, pair := range pairs {
		first, second := CanonicalHost(pair[0]), CanonicalHost(pair[1])
		if first == "" || second == "" || first == second {
			t.Errorf("%q -> %q, %q -> %q : deux hôtes attendus", pair[0], first, pair[1], second)
		}
	}
}

// Ce qui n'est pas un nom d'hôte rend "" : l'appelant refuse, il ne compare
// pas des restes. Une adresse IP s'écrit telle quelle (crochets retirés).
func TestR_D5_16_WhatIsNotAHostNameHasNoCanonicalForm(t *testing.T) {
	for _, host := range []string{
		"", ".", "..", "a..b.fr", "-x.exemple.fr", "x-.exemple.fr", "ex ample.fr", "exemple.fr/admin",
		"user@exemple.fr", "https://exemple.fr", "exa\x00mple.fr", "exa\nmple.fr", "fe80::1%eth0",
		"a_b.exemple.fr", strings.Repeat("a", 64) + ".fr", strings.Repeat("a.", 130) + "fr",
	} {
		if got := CanonicalHost(host); got != "" {
			t.Errorf("CanonicalHost(%q) = %q, \"\" attendu", host, got)
		}
	}
	if got := CanonicalHost("[::1]:8080"); got != "::1" {
		t.Errorf("CanonicalHost([::1]:8080) = %q, \"::1\" attendu", got)
	}
	if got := CanonicalHost("10.0.0.5:80"); got != "10.0.0.5" {
		t.Errorf("CanonicalHost(10.0.0.5:80) = %q", got)
	}
}

func TestR_D5_16_TheCanonicalFormIsItsOwnCanonicalForm(t *testing.T) {
	for _, host := range []string{"KAGU.exemple.fr.", "XN--T-9FAB.exemple.fr", "[::1]:80", "wiki.exemple.fr:8443"} {
		once := CanonicalHost(host)
		if once == "" {
			t.Fatalf("CanonicalHost(%q) vide", host)
		}
		if twice := CanonicalHost(once); twice != once {
			t.Errorf("CanonicalHost(CanonicalHost(%q)) = %q, attendu %q", host, twice, once)
		}
	}
}

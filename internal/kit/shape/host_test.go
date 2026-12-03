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
		"kagu.example.org",
		"KAGU.example.org",
		"Kagu.Example.ORG",
		"kagu.example.org.",
		"KAGU.EXAMPLE.ORG.",
		"kagu.example.org:443",
		"KAGU.example.org.:8443",
	}
	want := CanonicalHost(same[0])
	if want != "kagu.example.org" {
		t.Fatalf("CanonicalHost(%q) = %q, attendu %q", same[0], want, "kagu.example.org")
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
		"\u00e9t\u00e9.example.org", "e\u0301te\u0301.example.org", "b\u00fccher.example.org",
		"\uff4b\uff41\uff47\uff55.example.org", "kagu\u3002example\u3002org",
	} {
		if got := CanonicalHost(host); got != "" {
			t.Errorf("CanonicalHost(%q) = %q, \"\" attendu", host, got)
		}
	}
	if got := CanonicalHost("XN--T-9FAB.example.org."); got != "xn--t-9fab.example.org" {
		t.Errorf("la forme xn-- doit passer : %q", got)
	}
}

// Deux noms différents restent deux hôtes : la forme canonique ne confond rien
// de plus qu'un navigateur.
func TestR_D5_16_TwoDifferentNamesStayTwoHosts(t *testing.T) {
	pairs := [][2]string{
		{"kagu.example.org", "kagu-autre.example.org"},
		{"kagu.example.org", "xkagu.example.org"},
		{"kagu.example.org", "kagu.example.org.evil.example.org"},
		{"kagu.example.org", "api.kagu.example.org"},
		{"xn--t-9fab.example.org", "ete.example.org"},
		{"wiki.example.org", "wiki-2.example.org"},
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
		"", ".", "..", "a..b.example.org", "-x.example.org", "x-.example.org", "ex ample.example.org", "example.org/admin",
		"user@example.org", "https://example.org", "exa\x00mple.example.org", "exa\nmple.example.org", "fe80::1%eth0",
		"a_b.example.org", strings.Repeat("a", 64) + ".example.org", strings.Repeat("a.", 130) + "example.org",
	} {
		if got := CanonicalHost(host); got != "" {
			t.Errorf("CanonicalHost(%q) = %q, \"\" attendu", host, got)
		}
	}
	if got := CanonicalHost("[::1]:8080"); got != "::1" {
		t.Errorf("CanonicalHost([::1]:8080) = %q, \"::1\" attendu", got)
	}
	if got := CanonicalHost("192.0.2.5:80"); got != "192.0.2.5" {
		t.Errorf("CanonicalHost(192.0.2.5:80) = %q", got)
	}
}

func TestR_D5_16_TheCanonicalFormIsItsOwnCanonicalForm(t *testing.T) {
	for _, host := range []string{"KAGU.example.org.", "XN--T-9FAB.example.org", "[::1]:80", "wiki.example.org:8443"} {
		once := CanonicalHost(host)
		if once == "" {
			t.Fatalf("CanonicalHost(%q) vide", host)
		}
		if twice := CanonicalHost(once); twice != once {
			t.Errorf("CanonicalHost(CanonicalHost(%q)) = %q, attendu %q", host, twice, once)
		}
	}
}

func TestIsBelowJudgesByWholeLabels(t *testing.T) {
	for _, c := range []struct {
		host, domain string
		want         bool
	}{
		{"wiki.apps.example.org", "apps.example.org", true},
		{"a.b.apps.example.org", "apps.example.org", true},
		{"apps.example.org", "apps.example.org", false},
		{"evilapps.example.org", "apps.example.org", false},
		{"apps.example.org", "", false},
		{"example.org", "apps.example.org", false},
	} {
		if got := IsBelow(c.host, c.domain); got != c.want {
			t.Errorf("IsBelow(%q, %q) = %v", c.host, c.domain, got)
		}
	}
}

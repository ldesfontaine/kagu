package directory

import (
	"errors"
	"strings"
	"testing"
)

// JudgeAddress est le juge unique de la forme et de l'hôte réservé : même nom
// sous toute écriture ASCII, refus d'un chemin ou d'un nom qui n'en est pas un.
func TestR_D5_16_JudgeAddressKeepsTheCanonicalFormAndRefusesTheInterfaceHost(t *testing.T) {
	d := New(nil, nil)
	d.SetInterfaceURL("https://Kagu.Example.org:8443/ui")

	for _, host := range []string{"kagu.example.org", "KAGU.example.org.", "kagu.example.org:443", "[kagu.example.org]"} {
		for _, path := range []string{"", "/", "/join", "/a/b"} {
			if _, err := d.JudgeAddress(AddressRequest{Host: host, Path: path}); !errors.Is(err, ErrAddressHostReserved) && !errors.Is(err, ErrAddressHostInvalid) {
				t.Errorf("%q %q : %v, refus attendu", host, path, err)
			}
		}
	}
	judged, err := d.JudgeAddress(AddressRequest{Host: "Wiki.Example.ORG.", Path: ""})
	if err != nil || judged.Host != "wiki.example.org" || judged.Path != "/" {
		t.Errorf("forme canonique : %+v %v", judged, err)
	}
	if _, err := d.JudgeAddress(AddressRequest{Host: "kagu.example.org", Path: "/join"}); !errors.Is(err, ErrAddressHostReserved) {
		t.Errorf("hôte de l'interface : %v", err)
	}
}

func TestR_D5_16_JudgeAddressRefusesWhatIsNotAHostOrAPath(t *testing.T) {
	d := New(nil, nil)
	for _, host := range []string{"", "été.example.org", "wiki.example.org:8443", "user@wiki.example.org", "wiki.example.org/x", "a..b", "-wiki.example.org"} {
		if _, err := d.JudgeAddress(AddressRequest{Host: host}); !errors.Is(err, ErrAddressHostInvalid) {
			t.Errorf("hôte %q : %v, address.host_invalid attendu", host, err)
		}
	}
	for _, path := range []string{"admin", "/a b", "/a?x=1", "/a#b", "/é", "/" + strings.Repeat("a", MaxAddressPathLength)} {
		if _, err := d.JudgeAddress(AddressRequest{Host: "wiki.example.org", Path: path}); !errors.Is(err, ErrAddressPathInvalid) {
			t.Errorf("chemin %q : %v, address.path_invalid attendu", path, err)
		}
	}
}

// Sans public_url, aucun hôte n'est réservé : « » n'est pas l'hôte de l'interface.
func TestR_D5_16_WithoutAPublicURLNoHostIsReserved(t *testing.T) {
	d := New(nil, nil)
	if _, err := d.JudgeAddress(AddressRequest{Host: "kagu.example.org"}); err != nil {
		t.Errorf("%v", err)
	}
}

// Une adresse de service n'a pas de port : les crochets d'un hôte IPv6 sans
// port n'en sont pas un.
func TestR_D5_2_AnAddressHostHasNoPort(t *testing.T) {
	d := New(nil, nil)
	for _, host := range []string{"[2001:db8::1]", "2001:db8::1"} {
		judged, err := d.JudgeAddress(AddressRequest{Host: host})
		if err != nil || judged.Host != "2001:db8::1" {
			t.Errorf("hôte %q : %+v %v, admis sous la forme 2001:db8::1 attendu", host, judged, err)
		}
	}
	for _, host := range []string{"[2001:db8::1]:443", "wiki.example.org:443"} {
		if _, err := d.JudgeAddress(AddressRequest{Host: host}); !errors.Is(err, ErrAddressHostInvalid) {
			t.Errorf("hôte %q : %v, address.host_invalid attendu", host, err)
		}
	}
}

// JudgeClaim est le juge d'un fichier : JudgeAddress, puis « un hôte, un
// service » contre les hôtes tenus ; le service qui tient l'hôte le garde.
func TestR_ADR_8_JudgeClaimRefusesAHostHeldByAnotherService(t *testing.T) {
	d := New(nil, nil)
	d.SetInterfaceURL("https://kagu.example.org")
	held := map[string]string{"wiki.example.org": "svc_wiki"}

	if _, err := d.JudgeClaim(held, "svc_other", AddressRequest{Host: "Wiki.example.org.", Path: "/admin"}); !errors.Is(err, ErrAddressHostTaken) {
		t.Errorf("hôte d'un autre : %v", err)
	}
	judged, err := d.JudgeClaim(held, "svc_wiki", AddressRequest{Host: "wiki.example.org", Path: "/docs"})
	if err != nil || judged.Host != "wiki.example.org" || judged.Path != "/docs" {
		t.Errorf("son propre hôte : %+v %v", judged, err)
	}
	// Un service que le plan crée est un service comme un autre.
	if _, err := d.JudgeClaim(held, "pending:new", AddressRequest{Host: "wiki.example.org"}); !errors.Is(err, ErrAddressHostTaken) {
		t.Errorf("service en attente : %v", err)
	}
	// Le nom de l'interface se refuse avant que l'hôte tenu soit lu.
	if _, err := d.JudgeClaim(held, "svc_other", AddressRequest{Host: "kagu.example.org", Path: "/join"}); !errors.Is(err, ErrAddressHostReserved) {
		t.Errorf("hôte de l'interface : %v", err)
	}
	if len(held) != 1 {
		t.Errorf("le juge a noté un hôte : %v", held)
	}
}

// public_url n'est plus écrite : vide ou égale à celle de la base, elle ne dit
// rien de neuf ; toute autre valeur est refusée, pour un service neuf aussi.
func TestR_D5_16_CheckPublicURLNotWrittenRefusesWhatTheDirectoryDoesNotKeep(t *testing.T) {
	cases := []struct {
		sent, kept string
		refused    bool
	}{
		{"", "", false},
		{"", "https://a.example.org", false},
		{"https://a.example.org", "https://a.example.org", false},
		{"https://b.example.org", "https://a.example.org", true},
		{"https://a.example.org", "", true},
		{"https://A.example.org", "https://a.example.org", true},
	}
	for _, c := range cases {
		err := CheckPublicURLNotWritten(c.sent, c.kept)
		if refused := errors.Is(err, ErrPublicURLNotWritten); refused != c.refused || (err != nil && !refused) {
			t.Errorf("envoyée %q, gardée %q : %v", c.sent, c.kept, err)
		}
	}
}

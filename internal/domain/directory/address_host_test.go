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

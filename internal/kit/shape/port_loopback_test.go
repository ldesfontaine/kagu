package shape

import "testing"

// T06-10 (D1 §5) : un port se publie aussi sur la boucle locale seule,
// 127.0.0.1:hôte:port. C'est la seule adresse admise : ni 0.0.0.0, ni une
// autre adresse de 127/8, ni un nom, ni IPv6, ni un port hôte laissé au
// hasard. La forme vit ici, une fois ; agentwire et l'annuaire l'appellent.
func TestPort_LoopbackBinding(t *testing.T) {
	cases := []struct {
		text string
		ok   bool
	}{
		{"127.0.0.1:8081:80", true},
		{"127.0.0.1:5432:5432/tcp", true},
		{"127.0.0.1:5353:53/udp", true},
		{"127.0.0.1:65535:1", true},
		{"127.0.0.1:80", false},
		{"127.0.0.1::80", false},
		{"127.0.0.1:0:80", false},
		{"127.0.0.1:80:0", false},
		{"127.0.0.1:80:70000", false},
		{"127.0.0.1:80:80/sctp", false},
		{"0.0.0.0:80:80", false},
		{"127.0.0.2:80:80", false},
		{"127.1:80:80", false},
		{"localhost:80:80", false},
		{"198.51.100.4:80:80", false},
		{"[::1]:80:80", false},
		{"::1:80:80", false},
		{" 127.0.0.1:80:80", false},
		{"127.0.0.1:80:80\n", false},
		{"127.0.0.1:127.0.0.1:80:80", false},
		{"127.0.0.1:8000-8010:80", false},
	}
	for _, c := range cases {
		if got := Port(c.text); got != c.ok {
			t.Errorf("Port(%q) = %v, want %v", c.text, got, c.ok)
		}
	}
}

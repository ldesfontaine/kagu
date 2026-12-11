package proxymodel

import (
	"testing"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
)

// Seul un port TCP tient le 443 du proxy : un port UDP égal (QUIC d'un autre
// service, DNS) ne le ferme pas, et la ligne d'un agent d'avant, sans
// protocole, est du TCP.
func TestJudge_OnlyATCPPortClosesTheOffer(t *testing.T) {
	cases := map[string]struct {
		listener hostconn.Listener
		offered  bool
	}{
		"udp":            {hostconn.Listener{Port: 443, Reach: hostconn.ReachAny, Protocol: hostconn.ProtocolUDP}, true},
		"tcp":            {hostconn.Listener{Port: 443, Reach: hostconn.ReachAny, Protocol: hostconn.ProtocolTCP}, false},
		"an older agent": {hostconn.Listener{Port: 443, Reach: hostconn.ReachAny}, false},
	}
	for name, item := range cases {
		verdict := Judge(nil, []hostconn.Listener{item.listener}, true)
		if verdict.Offered != item.offered {
			t.Errorf("%s: offered %v, want %v", name, verdict.Offered, item.offered)
		}
	}
}

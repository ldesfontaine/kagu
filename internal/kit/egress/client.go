package egress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"
)

// MaxRedirects : les redirections suivies quand l'appelant les demande.
const MaxRedirects = 5

// ErrTooManyRedirects : la cible renvoie plus loin que ce qu'on suit.
var ErrTooManyRedirects = errors.New("too many redirects")

// Options : ce qui change d'un client gardé à l'autre. La valeur zéro est
// la plus fermée : réseau local refusé, racines du système, aucune
// redirection suivie.
type Options struct {
	// AllowPrivate ouvre la boucle locale et les réseaux privés ; le
	// lien-local reste fermé.
	AllowPrivate bool
	// Roots à nil vaut le magasin du système.
	Roots *x509.CertPool
	// FollowRedirects suit jusqu'à MaxRedirects sauts, chacun repassant
	// par la garde d'adresse ; sans lui, la réponse de redirection est rendue.
	FollowRedirects bool
}

// Client est la seule écriture d'un client HTTP gardé : le délai borne
// chaque phase, aucun mandataire d'environnement ne contourne la garde, et
// les connexions ne sont pas gardées ouvertes (les cibles sont données
// par l'opérateur).
func Client(timeout time.Duration, options Options) *http.Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return DialWith(ctx, network, address, timeout, options.AllowPrivate)
		},
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: options.Roots},
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		DisableKeepAlives:     true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if !options.FollowRedirects {
				return http.ErrUseLastResponse
			}
			if len(via) >= MaxRedirects {
				return ErrTooManyRedirects
			}
			return nil
		},
	}
}

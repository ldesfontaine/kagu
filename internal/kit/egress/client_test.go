package egress

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const clientTimeout = 2 * time.Second

// serverWithRedirect rend un serveur de la boucle locale : /start redirige
// vers target, /target compte ses visites.
func serverWithRedirect(t *testing.T, target string) (server *httptest.Server, targetHits *atomic.Int32) {
	t.Helper()
	targetHits = new(atomic.Int32)
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			http.Redirect(w, r, target, http.StatusFound)
		case "/target":
			targetHits.Add(1)
		}
	}))
	t.Cleanup(server.Close)
	return server, targetHits
}

// R-X19 : aucune redirection n'est suivie par défaut. C'est la réponse 302
// elle-même qu'on rend, sans erreur, et la cible n'est jamais jointe.
func TestR_X19_ClientDoesNotFollowRedirectsByDefault(t *testing.T) {
	server, hits := serverWithRedirect(t, "/target")
	client := Client(clientTimeout, Options{AllowPrivate: true})

	response, err := client.Get(server.URL + "/start")
	if err != nil {
		t.Fatalf("a redirect must come back as a response, got error %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("status %d, want 302", response.StatusCode)
	}
	if hits.Load() != 0 {
		t.Fatalf("the redirect target was reached %d time(s)", hits.Load())
	}
}

// Sur demande (la sonde), la redirection est suivie.
func TestR_X19_ClientFollowsRedirectsWhenAsked(t *testing.T) {
	server, hits := serverWithRedirect(t, "/target")
	client := Client(clientTimeout, Options{AllowPrivate: true, FollowRedirects: true})

	response, err := client.Get(server.URL + "/start")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("status %d, target hits %d", response.StatusCode, hits.Load())
	}
}

// La borne : une boucle de redirections s'arrête à MaxRedirects requêtes
// (comportement actuel de probe : l'erreur tombe au cinquième contrôle) et
// l'erreur se reconnaît par ErrTooManyRedirects.
func TestR_X19_FollowedRedirectsAreBounded(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()
	client := Client(clientTimeout, Options{AllowPrivate: true, FollowRedirects: true})

	response, err := client.Get(server.URL + "/start")
	if err == nil {
		response.Body.Close()
		t.Fatal("a redirect loop must fail")
	}
	if !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("err %v, want ErrTooManyRedirects", err)
	}
	if hits.Load() != MaxRedirects {
		t.Fatalf("%d requests, want %d", hits.Load(), MaxRedirects)
	}
}

// Négatif de sécurité : suivre une redirection ne contourne pas la garde.
// Le saut vers le lien-local est refusé avant tout appel réseau.
func TestR_X19_FollowedRedirectCannotReachMetadata(t *testing.T) {
	server, _ := serverWithRedirect(t, "http://169.254.169.254/latest/meta-data/")
	client := Client(clientTimeout, Options{AllowPrivate: true, FollowRedirects: true})

	response, err := client.Get(server.URL + "/start")
	if err == nil {
		response.Body.Close()
		t.Fatal("the hop to the metadata address must fail")
	}
	if !errors.Is(err, ErrForbiddenAddress) {
		t.Fatalf("err %v, want ErrForbiddenAddress", err)
	}
}

// Négatif de sécurité : un nom qui résout vers 169.254.169.254 n'est pas
// joint, pour une URL de départ comme pour tout autre.
func TestR_X19_NameResolvingToMetadataIsNotDialed(t *testing.T) {
	withFakeDNS(t, []string{"169.254.169.254"})
	for _, options := range []Options{{}, {AllowPrivate: true}, {AllowPrivate: true, FollowRedirects: true}} {
		client := Client(clientTimeout, options)
		response, err := client.Get("http://metadata.kagu.test/latest/meta-data/")
		if err == nil {
			response.Body.Close()
			t.Fatalf("%+v: the name was joined", options)
		}
		if !errors.Is(err, ErrForbiddenAddress) {
			t.Fatalf("%+v: err %v, want ErrForbiddenAddress", options, err)
		}
	}
}

// AllowPrivate : sans lui le réseau local est refusé (ErrPrivateAddress) ;
// la valeur zéro de Options est donc la plus fermée.
func TestR_X19_PrivateNetworkNeedsAllowPrivate(t *testing.T) {
	server, _ := serverWithRedirect(t, "/target")

	response, err := Client(clientTimeout, Options{}).Get(server.URL + "/target")
	if err == nil {
		response.Body.Close()
		t.Fatal("loopback must be refused without AllowPrivate")
	}
	if !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("err %v, want ErrPrivateAddress", err)
	}

	response, err = Client(clientTimeout, Options{AllowPrivate: true}).Get(server.URL + "/target")
	if err != nil {
		t.Fatalf("with AllowPrivate: %v", err)
	}
	response.Body.Close()
}

// Le délai borne la requête entière : un serveur qui ne répond pas rend la
// main à l'échéance.
func TestR_X19_TimeoutBoundsTheWholeRequest(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer server.Close()
	defer close(release)

	const short = 150 * time.Millisecond
	client := Client(short, Options{AllowPrivate: true})
	if client.Timeout != short {
		t.Fatalf("Timeout %v, want %v", client.Timeout, short)
	}
	started := time.Now()
	response, err := client.Get(server.URL)
	if err == nil {
		response.Body.Close()
		t.Fatal("a stalled server must fail")
	}
	if elapsed := time.Since(started); elapsed > 5*short {
		t.Fatalf("returned after %v", elapsed)
	}
}

// Roots : les racines données jugent le certificat ; sans elles, ce sont
// celles du système, et un certificat inconnu est refusé.
func TestR_X19_RootsJudgeTheCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())

	response, err := Client(clientTimeout, Options{AllowPrivate: true, Roots: roots}).Get(server.URL)
	if err != nil {
		t.Fatalf("with the server's root: %v", err)
	}
	response.Body.Close()

	response, err = Client(clientTimeout, Options{AllowPrivate: true}).Get(server.URL)
	if err == nil {
		response.Body.Close()
		t.Fatal("an unknown authority must be refused")
	}
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Fatalf("err %v, want an unknown authority", err)
	}
}

// Ce que le transport pose sur chaque phase (le piège « unifier en silence ») :
// le plus sûr des cinq, pas le plus petit. Le keep-alive est coupé pour les
// cinq clients : chaque requête repasse par DialWith, donc un nom qui change
// d'adresse entre deux requêtes est rejugé. Contrepartie : une connexion par
// requête pour le registre (pages de tags, jeton bearer), volume faible.
func TestR_X19_TransportBoundsEveryPhaseAndIgnoresTheEnvironmentProxy(t *testing.T) {
	const timeout = 3 * time.Second
	roots := x509.NewCertPool()
	client := Client(timeout, Options{Roots: roots})

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport is %T, want *http.Transport", client.Transport)
	}
	if transport.DialContext == nil {
		t.Error("no DialContext: the address guard is not in the path")
	}
	if transport.Proxy != nil {
		t.Error("an environment proxy would carry the connection around the guard")
	}
	if transport.TLSHandshakeTimeout != timeout || transport.ResponseHeaderTimeout != timeout {
		t.Errorf("handshake %v, header %v, want %v", transport.TLSHandshakeTimeout, transport.ResponseHeaderTimeout, timeout)
	}
	if transport.TLSClientConfig == nil || transport.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Error("TLS 1.2 minimum is not set")
	}
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.RootCAs != roots {
		t.Error("Roots not passed to the TLS config")
	}
	if client.CheckRedirect == nil {
		t.Error("nil CheckRedirect follows ten redirects")
	}
}

package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeRegistry joue un registre v2 : un défi Bearer sur tout /v2, un
// realm qui rend un jeton, des tags paginés par Link, des manifestes en
// HEAD. Le dépôt « private/app » exige des identifiants au realm.
type fakeRegistry struct {
	server       *httptest.Server
	tokenCalls   atomic.Int32
	tags         map[string][]string
	digests      map[string]string
	basicOnly    bool
	noDigestHead bool
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	fake := &fakeRegistry{
		tags: map[string][]string{
			"library/alpine": {"2.6", "3.19", "3.20", "3.21", "3.22", "latest"},
			"private/app":    {"1.0.0", "1.1.0"},
		},
		digests: map[string]string{
			"library/alpine:3.20": "sha256:" + strings.Repeat("a", 64),
			"library/alpine:3.22": "sha256:" + strings.Repeat("b", 64),
			"private/app:1.1.0":   "sha256:" + strings.Repeat("c", 64),
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", fake.token)
	mux.HandleFunc("/v2/", fake.v2)
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeRegistry) host() string {
	return strings.TrimPrefix(f.server.URL, "http://")
}

func (f *fakeRegistry) token(w http.ResponseWriter, r *http.Request) {
	f.tokenCalls.Add(1)
	if strings.Contains(r.URL.Query().Get("scope"), "private/") {
		user, password, ok := r.BasicAuth()
		if !ok || user != "lucas" || password != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"token": "good", "expires_in": 300})
}

func (f *fakeRegistry) v2(w http.ResponseWriter, r *http.Request) {
	if f.basicOnly {
		if user, password, ok := r.BasicAuth(); !ok || user != "lucas" || password != "secret" {
			w.Header().Set("Www-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	} else if r.Header.Get("Authorization") != "Bearer good" {
		w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="fake",scope="repository:%s:pull"`, f.server.URL, repositoryOf(r.URL.Path)))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/tags/list"):
		f.serveTags(w, r)
	case strings.Contains(r.URL.Path, "/manifests/"):
		f.serveManifest(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func repositoryOf(path string) string {
	path = strings.TrimPrefix(path, "/v2/")
	if index := strings.Index(path, "/tags/"); index >= 0 {
		return path[:index]
	}
	if index := strings.Index(path, "/manifests/"); index >= 0 {
		return path[:index]
	}
	return path
}

// Deux tags par page, pour exercer la pagination sans mille tags.
func (f *fakeRegistry) serveTags(w http.ResponseWriter, r *http.Request) {
	tags, ok := f.tags[repositoryOf(r.URL.Path)]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	start := 0
	if last := r.URL.Query().Get("last"); last != "" {
		for index, tag := range tags {
			if tag == last {
				start = index + 1
			}
		}
	}
	end := min(start+2, len(tags))
	if end < len(tags) {
		w.Header().Set("Link", fmt.Sprintf(`</v2/%s/tags/list?last=%s&n=2>; rel="next"`, repositoryOf(r.URL.Path), tags[end-1]))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"name": repositoryOf(r.URL.Path), "tags": tags[start:end]})
}

func (f *fakeRegistry) serveManifest(w http.ResponseWriter, r *http.Request) {
	repository, tag, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v2/"), "/manifests/")
	digest, ok := f.digests[repository+":"+tag]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !strings.Contains(r.Header.Get("Accept"), "application/vnd.oci.image.index.v1+json") {
		w.WriteHeader(http.StatusNotAcceptable)
		return
	}
	if !f.noDigestHead {
		w.Header().Set("Docker-Content-Digest", digest)
	}
	w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(`{"schemaVersion":2}`))
	}
}

func reference(t *testing.T, fake *fakeRegistry, image string) Reference {
	t.Helper()
	ref, err := Parse(fake.host() + "/" + image)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestTags_FollowsPagination_WithOneToken(t *testing.T) {
	fake := newFakeRegistry(t)
	client := New(nil)
	ref := reference(t, fake, "library/alpine:3.20")
	tags, err := client.Tags(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(tags, ",") != "2.6,3.19,3.20,3.21,3.22,latest" {
		t.Fatalf("tags = %v", tags)
	}
	digest, err := client.Digest(context.Background(), ref)
	if err != nil || digest != "sha256:"+strings.Repeat("a", 64) {
		t.Fatalf("digest = %q, %v", digest, err)
	}
	if calls := fake.tokenCalls.Load(); calls != 1 {
		t.Fatalf("token fetched %d times, want once for the repository", calls)
	}
}

func TestDigest_FallsBackToGet_WhenHeadHasNoDigest(t *testing.T) {
	fake := newFakeRegistry(t)
	fake.noDigestHead = true
	digest, err := New(nil).Digest(context.Background(), reference(t, fake, "library/alpine:3.22"))
	if err != nil || !strings.HasPrefix(digest, "sha256:") || len(digest) != 71 {
		t.Fatalf("digest = %q, %v", digest, err)
	}
}

func TestPrivateRepository_NeedsKeychain(t *testing.T) {
	fake := newFakeRegistry(t)
	ref := reference(t, fake, "private/app:1.0.0")
	_, err := New(nil).Tags(context.Background(), ref)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("anonymous: err = %v, want ErrUnauthorized", err)
	}
	keychain := Static{fake.host(): {Username: "lucas", Password: "secret"}}
	tags, err := New(keychain).Tags(context.Background(), ref)
	if err != nil || len(tags) != 2 {
		t.Fatalf("signed: tags = %v, %v", tags, err)
	}
}

func TestBasicRegistry_UsesKeychain(t *testing.T) {
	fake := newFakeRegistry(t)
	fake.basicOnly = true
	ref := reference(t, fake, "private/app:1.1.0")
	if _, err := New(nil).Digest(context.Background(), ref); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("anonymous: err = %v", err)
	}
	digest, err := New(Static{fake.host(): {Username: "lucas", Password: "secret"}}).Digest(context.Background(), ref)
	if err != nil || digest != "sha256:"+strings.Repeat("c", 64) {
		t.Fatalf("digest = %q, %v", digest, err)
	}
}

func TestErrors_AreSentinels(t *testing.T) {
	fake := newFakeRegistry(t)
	client := New(nil)
	if _, err := client.Tags(context.Background(), reference(t, fake, "library/nope:1")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown repository: %v", err)
	}
	if _, err := client.Digest(context.Background(), reference(t, fake, "library/alpine:9.9")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown tag: %v", err)
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer down.Close()
	ref, _ := Parse(strings.TrimPrefix(down.URL, "http://") + "/x/y:1")
	if _, err := client.Tags(context.Background(), ref); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("502: %v", err)
	}
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) }))
	defer redirecting.Close()
	ref, _ = Parse(strings.TrimPrefix(redirecting.URL, "http://") + "/x/y:1")
	if _, err := client.Tags(context.Background(), ref); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("redirect must not be followed: %v", err)
	}
}

func TestParse_ReadsWhatDockerWrites(t *testing.T) {
	cases := []struct {
		image    string
		want     Reference
		familiar string
	}{
		{"alpine", Reference{DockerHub, "library/alpine", "latest", ""}, "alpine"},
		{"alpine:3.20", Reference{DockerHub, "library/alpine", "3.20", ""}, "alpine"},
		{"docker.io/library/nginx:1.27", Reference{DockerHub, "library/nginx", "1.27", ""}, "nginx"},
		{"prom/node-exporter:v1.8.2", Reference{DockerHub, "prom/node-exporter", "v1.8.2", ""}, "prom/node-exporter"},
		{"ghcr.io/ldesfontaine/portfolio:0.0.2", Reference{"ghcr.io", "ldesfontaine/portfolio", "0.0.2", ""}, "ghcr.io/ldesfontaine/portfolio"},
		{"localhost:5000/app", Reference{"localhost:5000", "app", "latest", ""}, "localhost:5000/app"},
		{"nginx@sha256:" + strings.Repeat("0", 64), Reference{DockerHub, "library/nginx", "", "sha256:" + strings.Repeat("0", 64)}, "nginx"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.image)
		if err != nil || got != tc.want {
			t.Errorf("Parse(%q) = %+v, %v ; want %+v", tc.image, got, err, tc.want)
		}
		if got.Familiar() != tc.familiar {
			t.Errorf("Parse(%q).Familiar() = %q, want %q", tc.image, got.Familiar(), tc.familiar)
		}
	}
	for _, bad := range []string{"", "Alpine", "alpine:", "alpine:tag with space", "a@sha256:short", "/x", "x//y"} {
		if _, err := Parse(bad); !errors.Is(err, ErrBadReference) {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	if ref, _ := Parse("alpine:3.20"); ref.String() != "alpine:3.20" || ref.WithTag("3.22").String() != "alpine:3.22" {
		t.Fatalf("String/WithTag: %q", ref.String())
	}
}

func TestLoadDockerConfig_ReadsInlineAuths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	content := `{"auths": {
		"https://index.docker.io/v1/": {"auth": "bHVjYXM6aHVi"},
		"ghcr.io": {"username": "lucas", "password": "ghp"},
		"broken.example": {"auth": "%%%"},
		"helper.example": {}
	}, "credHelpers": {"gcr.io": "gcloud"}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	keychain, err := LoadDockerConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := keychain.Lookup(DockerHub); !ok || got != (Credentials{"lucas", "hub"}) {
		t.Fatalf("hub = %+v %v", got, ok)
	}
	if got, ok := keychain.Lookup("ghcr.io"); !ok || got != (Credentials{"lucas", "ghp"}) {
		t.Fatalf("ghcr = %+v %v", got, ok)
	}
	if len(keychain) != 2 {
		t.Fatalf("keychain = %+v", keychain)
	}
	missing, err := LoadDockerConfig(filepath.Join(t.TempDir(), "none.json"))
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing file: %+v %v", missing, err)
	}
}

// recordingTransport répond à la place du réseau et note chaque requête :
// ce qui n'y figure pas n'a pas été tenté.
type recordingTransport struct {
	handler  func(*http.Request) *http.Response
	requests []*http.Request
}

func (r *recordingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	r.requests = append(r.requests, request)
	return r.handler(request), nil
}

// stubbed pose le transport de banc sur les deux clients : le registre et
// tout realm passent par lui.
func stubbed(client *Client, transport http.RoundTripper) {
	client.http.Transport = transport
	client.public.Transport = transport
}

func stubResponse(status int, header http.Header, body string) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}
}

func TestR_D1_10(t *testing.T) {
	t.Run("Link vers un autre hôte n'est pas suivi", func(t *testing.T) {
		for _, link := range []string{
			`<@127.0.0.1:1/x>; rel="next"`,
			`<//127.0.0.1:1/x>; rel="next"`,
			`<http://127.0.0.1:1/v2/x>; rel="next"`,
			`</v2/a/tags/list@127.0.0.1:1/x>; rel="next"`,
			`</other/path>; rel="next"`,
			`</v2//127.0.0.1:1/x>; rel="next"`,
		} {
			transport := &recordingTransport{handler: func(*http.Request) *http.Response {
				return stubResponse(200, http.Header{"Link": {link}}, `{"tags":["1"]}`)
			}}
			client := New(nil)
			stubbed(client, transport)
			ref, _ := Parse("127.0.0.1:5000/library/alpine:1")
			tags, err := client.Tags(context.Background(), ref)
			if err != nil || len(tags) != 1 {
				t.Fatalf("%s: tags = %v, %v", link, tags, err)
			}
			for _, request := range transport.requests {
				if request.URL.Host != "127.0.0.1:5000" || request.URL.User != nil {
					t.Fatalf("%s: request left the registry: %s", link, request.URL)
				}
			}
			if len(transport.requests) != 1 {
				t.Fatalf("%s: %d requests, want 1", link, len(transport.requests))
			}
		}
	})

	t.Run("Link /v2/ du même hôte reste suivi", func(t *testing.T) {
		if got := nextPage(`</v2/a/tags/list?last=x&n=1000>; rel="next"`); got != "/v2/a/tags/list?last=x&n=1000" {
			t.Fatalf("nextPage = %q", got)
		}
	})

	t.Run("realm http pour un registre distant : unauthorized sans requête", func(t *testing.T) {
		transport := &recordingTransport{handler: func(*http.Request) *http.Response {
			return stubResponse(401, http.Header{"Www-Authenticate": {`Bearer realm="http://127.0.0.1:1/token",service="x"`}}, "")
		}}
		client := New(Static{"registry.example.test": {Username: "lucas", Password: "secret"}})
		stubbed(client, transport)
		ref, _ := Parse("registry.example.test/library/alpine:1")
		if _, err := client.Tags(context.Background(), ref); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("err = %v, want ErrUnauthorized", err)
		}
		for _, request := range transport.requests {
			if request.URL.Host != "registry.example.test" {
				t.Fatalf("request to %s", request.URL)
			}
		}
	})

	// N-6 : un realm https vers un hôte privé (egress.Private) ou interdit
	// (egress.Forbidden) n'est suivi que si le registre est lui-même privé,
	// comme pour http ; jamais vers le lien-local.
	t.Run("realm privé pour un registre public : unauthorized sans requête", func(t *testing.T) {
		for _, realm := range []string{
			"https://10.0.0.1/token",
			"https://10.0.0.1:8443/token",
			"https://127.0.0.1/token",
			"https://[::1]/token",
			"https://172.17.0.1/token",
			"https://192.168.1.1/token",
			"https://100.64.0.1/token",
			"https://[::ffff:10.0.0.1]/token",
			"https://0.0.0.0/token",
			"https://169.254.169.254/token",
			"https://localhost/token",
		} {
			transport := &recordingTransport{handler: func(*http.Request) *http.Response {
				return stubResponse(401, http.Header{"Www-Authenticate": {fmt.Sprintf(`Bearer realm="%s",service="x"`, realm)}}, "")
			}}
			client := New(nil)
			stubbed(client, transport)
			ref, _ := Parse("registry.example.test/library/alpine:1")
			if _, err := client.Tags(context.Background(), ref); !errors.Is(err, ErrUnauthorized) {
				t.Errorf("%s: err = %v, want ErrUnauthorized", realm, err)
			}
			for _, request := range transport.requests {
				if request.URL.Host != "registry.example.test" {
					t.Errorf("%s: request to %s", realm, request.URL)
				}
			}
		}
	})

	t.Run("realm privé pour un registre privé : suivi, jamais le lien-local", func(t *testing.T) {
		cases := []struct {
			registry, realm string
			followed        bool
		}{
			{"10.0.0.5:5000", "https://10.0.0.1/token", true},
			{"192.168.1.10", "https://192.168.1.10:8443/token", true},
			{"127.0.0.1:5000", "http://127.0.0.1:5001/token", true},
			{"10.0.0.5:5000", "https://169.254.169.254/token", false},
		}
		for _, tc := range cases {
			transport := &recordingTransport{handler: func(request *http.Request) *http.Response {
				if request.URL.Path == "/token" {
					return stubResponse(200, nil, `{"token":"t"}`)
				}
				if request.Header.Get("Authorization") == "" {
					return stubResponse(401, http.Header{"Www-Authenticate": {fmt.Sprintf(`Bearer realm="%s"`, tc.realm)}}, "")
				}
				return stubResponse(200, nil, `{"tags":[]}`)
			}}
			client := New(nil)
			stubbed(client, transport)
			ref, _ := Parse(tc.registry + "/library/alpine:1")
			_, err := client.Tags(context.Background(), ref)
			asked := slices.ContainsFunc(transport.requests, func(request *http.Request) bool { return request.URL.Path == "/token" })
			if asked != tc.followed || (tc.followed && err != nil) || (!tc.followed && !errors.Is(err, ErrUnauthorized)) {
				t.Errorf("%s for %s: realm asked %v, err %v; want followed %v", tc.realm, tc.registry, asked, err, tc.followed)
			}
		}
	})

	// N-6 : un realm nommé qui résout vers le réseau local (realm.localhost,
	// la boucle locale) n'est suivi que pour un registre privé. Pour un
	// registre public, la garde egress le refuse à la connexion, après
	// résolution : unauthorized, aucune connexion, aucun trousseau parti.
	t.Run("realm nommé qui résout en privé : refusé au registre public, suivi pour le privé", func(t *testing.T) {
		var connections atomic.Int32
		realmServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"token":"t"}`)
		}))
		realmServer.Config.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				connections.Add(1)
			}
		}
		realmServer.StartTLS()
		t.Cleanup(realmServer.Close)
		_, port, _ := net.SplitHostPort(realmServer.Listener.Addr().String())
		realmHost := "realm.localhost:" + port
		registryAnswer := func(request *http.Request) *http.Response {
			if request.URL.Host == realmHost {
				return stubResponse(200, nil, `{"token":"t"}`)
			}
			if request.Header.Get("Authorization") == "" {
				return stubResponse(401, http.Header{"Www-Authenticate": {`Bearer realm="https://` + realmHost + `/token",service="x"`}}, "")
			}
			return stubResponse(200, nil, `{"tags":[]}`)
		}

		public := &recordingTransport{handler: registryAnswer}
		client := New(Static{"registry.example.org": {Username: "lucas", Password: "secret"}})
		client.http.Transport = public
		ref, _ := Parse("registry.example.org/library/alpine:1")
		if _, err := client.Tags(context.Background(), ref); !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("public registry: err = %v, want ErrUnauthorized", err)
		}
		if got := connections.Load(); got != 0 {
			t.Fatalf("public registry: %d connections to the realm, want none", got)
		}
		for _, request := range public.requests {
			if request.URL.Host != "registry.example.org" || request.Header.Get("Authorization") != "" {
				t.Fatalf("public registry: request %s with Authorization %q", request.URL, request.Header.Get("Authorization"))
			}
		}

		private := &recordingTransport{handler: registryAnswer}
		client = New(nil)
		client.http.Transport = private
		ref, _ = Parse("10.0.0.5:5000/library/alpine:1")
		if _, err := client.Tags(context.Background(), ref); err != nil {
			t.Fatalf("private registry: %v", err)
		}
		if !slices.ContainsFunc(private.requests, func(request *http.Request) bool { return request.URL.Host == realmHost }) {
			t.Fatal("private registry: the realm was not followed")
		}
	})

	t.Run("le trousseau ne part que vers le registre ou auth.docker.io", func(t *testing.T) {
		cases := []struct {
			realm      string
			wantBasic  bool
			registry   string
			wantTokens bool
		}{
			{"https://evil.example.test/token", false, "registry.example.test", true},
			{"https://registry.example.test/token", true, "registry.example.test", true},
			{"https://auth.docker.io/token", true, "registry-1.docker.io", true},
			{"https://auth.docker.io.evil.test/token", false, "registry-1.docker.io", true},
		}
		for _, tc := range cases {
			transport := &recordingTransport{handler: func(request *http.Request) *http.Response {
				if request.URL.Path == "/token" {
					return stubResponse(200, nil, `{"token":"t"}`)
				}
				if request.Header.Get("Authorization") == "" {
					return stubResponse(401, http.Header{"Www-Authenticate": {fmt.Sprintf(`Bearer realm="%s"`, tc.realm)}}, "")
				}
				return stubResponse(200, nil, `{"tags":[]}`)
			}}
			client := New(Static{tc.registry: {Username: "lucas", Password: "secret"}})
			stubbed(client, transport)
			ref, _ := Parse(tc.registry + "/library/alpine:1")
			if _, err := client.Tags(context.Background(), ref); err != nil {
				t.Fatalf("%s: %v", tc.realm, err)
			}
			for _, request := range transport.requests {
				_, _, hasBasic := request.BasicAuth()
				isRealm := request.URL.Path == "/token"
				if isRealm && hasBasic != tc.wantBasic {
					t.Fatalf("%s: basic sent = %v, want %v", tc.realm, hasBasic, tc.wantBasic)
				}
				if !isRealm && hasBasic {
					t.Fatalf("%s: basic sent to the registry itself", tc.realm)
				}
			}
		}
	})
}

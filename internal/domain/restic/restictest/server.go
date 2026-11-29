package restictest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Server applique ce que rest-server --append-only applique. En forme privée
// (NewPrivate), il applique aussi --tls --private-repos --htpasswd-file : un
// utilisateur et son mot de passe par requête, un dossier par dépôt ouvert à
// son seul utilisateur, créé avant d'y écrire.
type Server struct {
	// URL est l'adresse du faux ; Client n'épingle que son certificat en
	// forme privée, comme l'exécuteur de la cible.
	URL    *url.URL
	Client *http.Client

	private bool
	mu      sync.Mutex
	users   map[string]string
	repos   map[string]bool
	files   map[string][]byte
	seen    []string
}

// New rend un faux en clair, sans authentification : toute requête est reçue,
// aucun dépôt n'a besoin d'être créé.
func New(t *testing.T) *Server {
	t.Helper()
	return start(t, false)
}

// NewPrivate rend un faux en TLS qui exige l'utilisateur du dépôt (AddUser)
// et un dépôt créé (POST ?create=true).
func NewPrivate(t *testing.T) *Server {
	t.Helper()
	return start(t, true)
}

func start(t *testing.T, private bool) *Server {
	t.Helper()
	fake := &Server{private: private, users: map[string]string{}, repos: map[string]bool{}, files: map[string][]byte{}}
	var server *httptest.Server
	if private {
		server = httptest.NewTLSServer(fake)
	} else {
		server = httptest.NewServer(fake)
	}
	t.Cleanup(server.Close)
	location, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	fake.URL = location
	fake.Client = server.Client()
	return fake
}

// AddUser pose la ligne htpasswd d'un utilisateur.
func (s *Server) AddUser(user, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[user] = password
}

// Requests rend les requêtes reçues, « MÉTHODE chemin?requête », dans l'ordre.
func (s *Server) Requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

// FileCount compte les fichiers écrits dans un dépôt.
func (s *Server) FileCount(repo string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for name := range s.files {
		if strings.HasPrefix(name, "/"+repo+"/") {
			count++
		}
	}
	return count
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, r.Method+" "+r.URL.RequestURI())
	repo, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if s.private && !s.admits(r, repo) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if rest == "" && r.Method == http.MethodPost && r.URL.RawQuery == "create=true" {
		s.repos[repo] = true
		return
	}
	if s.private && !s.repos[repo] {
		http.NotFound(w, r)
		return
	}
	switch {
	case rest == "":
		w.WriteHeader(http.StatusMethodNotAllowed)
	case strings.HasSuffix(rest, "/"):
		s.list(w, r)
	default:
		s.file(w, r, rest)
	}
}

// admits applique htpasswd, puis --private-repos : l'utilisateur n'ouvre que
// son dépôt.
func (s *Server) admits(r *http.Request, repo string) bool {
	user, password, hasAuth := r.BasicAuth()
	known, isUser := s.users[user]
	return hasAuth && isUser && known == password && user == repo
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	entries := []entry{}
	for name, content := range s.files {
		if base, ok := strings.CutPrefix(name, r.URL.Path); ok {
			entries = append(entries, entry{Name: base, Size: len(content)})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	w.Header().Set("Content-Type", "application/vnd.x.restic.rest.v2")
	_ = json.NewEncoder(w).Encode(entries)
}

func (s *Server) file(w http.ResponseWriter, r *http.Request, rest string) {
	content, exists := s.files[r.URL.Path]
	switch r.Method {
	case http.MethodPost:
		if exists {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.files[r.URL.Path] = body
	case http.MethodDelete:
		if !strings.HasPrefix(rest, "locks/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		delete(s.files, r.URL.Path)
	case http.MethodGet, http.MethodHead:
		if !exists {
			http.NotFound(w, r)
			return
		}
		serveRange(w, r, content)
	default:
		w.WriteHeader(http.StatusForbidden)
	}
}

// serveRange ne connaît que « bytes=a-b », ce que restic demande.
func serveRange(w http.ResponseWriter, r *http.Request, content []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	var first, last int
	if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last); err == nil && last < len(content) {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, len(content)))
		w.Header().Set("Content-Length", strconv.Itoa(last-first+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(content[first : last+1])
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	_, _ = w.Write(content)
}

package agent

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// Un S3 minimal, joué sans MinIO, pour ce que l'agent fait de l'objet témoin
// et du préfixe voisin. Il ne parle que ce que les essais disent : PUT objet,
// DELETE objet (sans version : marqueur ou effacement ; avec version), HEAD
// d'une version, GET ?versions&prefix=, GET ?list-type=2&prefix=. Chaque
// requête est notée : le test lit d'où elle vient (la clé d'accès) et ce
// qu'elle touche. Il ne vérifie pas la signature : il note l'en-tête.

type s3Request struct {
	method    string
	key       string // « kagu/vps/kagu-witness-… », ou vide pour une liste
	prefix    string // pour une liste
	versionID string
	listing   string // « versions », « objects » ou vide
	accessKey string
	raw       string // en-têtes, adresse et corps : cherchés pour les secrets
	status    int
}

type s3Version struct {
	id     string
	marker bool
}

type fakeS3 struct {
	mu     sync.Mutex
	server *httptest.Server
	bucket string
	// Les versions sont actives sur le seau.
	versioning bool
	// L'effacement d'une version est refusé (403), comme sous Object Lock ou
	// sans s3:DeleteObjectVersion.
	denyVersionDelete bool
	// Lister les versions est refusé (403).
	denyVersionList bool
	// Une écriture refusée (403).
	denyPut bool
	// L'effacement d'une version échoue en 500 : un essai qui ne conclut pas.
	breakVersionDelete bool
	// Relire une version est refusé (403) : sans s3:GetObjectVersion.
	denyVersionRead bool
	// Relire une version échoue en 500.
	breakVersionRead bool
	// clé d'accès -> préfixe permis (« » : tout le seau, comme un
	// administrateur ou un identifiant commun).
	users    map[string]string
	objects  map[string][]s3Version
	requests []s3Request
	counter  int
}

func newFakeS3(t *testing.T, users map[string]string) *fakeS3 {
	t.Helper()
	t.Setenv(brand.TestPlainS3Env, "1")
	fake := &fakeS3{bucket: "kagu-bucket", users: users, objects: map[string][]s3Version{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeS3) endpoint() string { return f.server.URL }

var credentialPattern = regexp.MustCompile(`Credential=([^/,\s]+)/`)

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	request := s3Request{method: r.Method, versionID: r.URL.Query().Get("versionId")}
	if match := credentialPattern.FindStringSubmatch(r.Header.Get("Authorization")); match != nil {
		request.accessKey = match[1]
	}
	request.raw = fmt.Sprintf("%s %s\n%v\n%s", r.Method, r.URL.String(), r.Header, body)
	path := strings.TrimPrefix(r.URL.Path, "/"+f.bucket)
	request.key = strings.TrimPrefix(path, "/")
	query := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && query.Has("versions"):
		request.listing, request.prefix = "versions", query.Get("prefix")
	case r.Method == http.MethodGet:
		request.listing, request.prefix = "objects", query.Get("prefix")
	}
	finish := func(status int, payload string) {
		request.status = status
		f.requests = append(f.requests, request)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, payload)
	}
	allowed, known := f.users[request.accessKey]
	touched := request.key
	if request.listing != "" {
		touched = request.prefix
	}
	switch {
	case !known:
		finish(http.StatusForbidden, `<Error><Code>InvalidAccessKeyId</Code></Error>`)
	case allowed != "" && !strings.HasPrefix(touched, allowed+"/"):
		finish(http.StatusForbidden, `<Error><Code>AccessDenied</Code></Error>`)
	case request.listing == "versions":
		if f.denyVersionList {
			finish(http.StatusForbidden, `<Error><Code>AccessDenied</Code></Error>`)
			return
		}
		finish(http.StatusOK, f.versionsXML(request.prefix))
	case request.listing == "objects":
		finish(http.StatusOK, f.objectsXML(request.prefix))
	case r.Method == http.MethodPut:
		if f.denyPut {
			finish(http.StatusForbidden, `<Error><Code>AccessDenied</Code></Error>`)
			return
		}
		f.counter++
		version := s3Version{id: fmt.Sprintf("v%d", f.counter)}
		if f.versioning {
			f.objects[request.key] = append(f.objects[request.key], version)
		} else {
			f.objects[request.key] = []s3Version{version}
		}
		finish(http.StatusOK, "")
	case r.Method == http.MethodHead:
		if f.denyVersionRead {
			finish(http.StatusForbidden, "")
			return
		}
		if f.breakVersionRead {
			finish(http.StatusInternalServerError, "")
			return
		}
		if !f.hasVersion(request.key, request.versionID) {
			finish(http.StatusNotFound, "")
			return
		}
		finish(http.StatusOK, "")
	case r.Method == http.MethodDelete && request.versionID != "":
		switch {
		case f.denyVersionDelete:
			finish(http.StatusForbidden, `<Error><Code>AccessDenied</Code><Message>Object is WORM protected</Message></Error>`)
		case f.breakVersionDelete:
			finish(http.StatusInternalServerError, `<Error><Code>InternalError</Code></Error>`)
		default:
			f.dropVersion(request.key, request.versionID)
			finish(http.StatusNoContent, "")
		}
	case r.Method == http.MethodDelete:
		if f.versioning {
			f.counter++
			f.objects[request.key] = append(f.objects[request.key], s3Version{id: fmt.Sprintf("v%d", f.counter), marker: true})
		} else {
			delete(f.objects, request.key)
		}
		finish(http.StatusNoContent, "")
	default:
		finish(http.StatusMethodNotAllowed, "")
	}
}

func (f *fakeS3) hasVersion(key, id string) bool {
	for _, version := range f.objects[key] {
		if version.id == id && !version.marker {
			return true
		}
	}
	return false
}

func (f *fakeS3) dropVersion(key, id string) {
	kept := f.objects[key][:0:0]
	for _, version := range f.objects[key] {
		if version.id != id {
			kept = append(kept, version)
		}
	}
	if len(kept) == 0 {
		delete(f.objects, key)
		return
	}
	f.objects[key] = kept
}

func (f *fakeS3) versionsXML(prefix string) string {
	var out strings.Builder
	out.WriteString(`<ListVersionsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for key, versions := range f.objects {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		for index, version := range versions {
			tag := "Version"
			if version.marker {
				tag = "DeleteMarker"
			}
			fmt.Fprintf(&out, `<%s><Key>%s</Key><VersionId>%s</VersionId><IsLatest>%t</IsLatest></%s>`,
				tag, key, version.id, index == len(versions)-1, tag)
		}
	}
	out.WriteString(`</ListVersionsResult>`)
	return out.String()
}

func (f *fakeS3) objectsXML(prefix string) string {
	var out strings.Builder
	out.WriteString(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for key, versions := range f.objects {
		if strings.HasPrefix(key, prefix) && !versions[len(versions)-1].marker {
			fmt.Fprintf(&out, `<Contents><Key>%s</Key></Contents>`, key)
		}
	}
	out.WriteString(`</ListBucketResult>`)
	return out.String()
}

// seen rend, une fois pour toutes, ce que le test lit du journal des requêtes.
func (f *fakeS3) seen() []s3Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]s3Request(nil), f.requests...)
}

// plant pose un objet comme une AUTRE source l'a écrit (le préfixe voisin
// existe chez le fournisseur avant l'essai).
func (f *fakeS3) plant(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counter++
	f.objects[key] = append(f.objects[key], s3Version{id: fmt.Sprintf("v%d", f.counter)})
}

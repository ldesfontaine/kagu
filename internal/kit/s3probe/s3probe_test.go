package s3probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// La signature d'une liste d'objets de l'exemple de la documentation AWS
// (« Signature Calculations for the Authorization Header », GET Bucket) : une
// erreur de requête canonique, de clé dérivée ou de chaîne à signer la change.
func TestSign_MatchesTheAWSExample(t *testing.T) {
	client := Client{
		region: "us-east-1", accessKey: "AKIAIOSFODNN7EXAMPLE", secretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", // gitleaks:allow -- clé de la documentation AWS
		now: func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) },
	}
	request, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/?"+canonicalQuery(url.Values{"prefix": {"J"}, "max-keys": {"2"}}), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	client.sign(request, nil)
	const want = "Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"
	if got := request.Header.Get("Authorization"); !strings.HasSuffix(got, want) {
		t.Errorf("Authorization = %q, il faut finir par %q", got, want)
	}
}

// Un paramètre sans valeur s'écrit « nom= », les noms sont triés, et ce qui
// part est ce qui est signé.
func TestCanonicalQuery_SortsAndEncodes(t *testing.T) {
	got := canonicalQuery(url.Values{"versions": {""}, "prefix": {"kagu/vps a"}, "versionId": {"x+y/z"}})
	if want := "prefix=kagu%2Fvps%20a&versionId=x%2By%2Fz&versions="; got != want {
		t.Errorf("%q, il faut %q", got, want)
	}
}

// Le client rend le statut, jamais le corps ; la clé secrète ne voyage pas,
// et aucune redirection n'est suivie (elle emporterait la signature ailleurs).
func TestClient_SendsOnlyTheSignatureAndFollowsNoRedirect(t *testing.T) {
	var seen []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
		if r.Method == http.MethodDelete {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<Error><Code>AccessDenied</Code></Error>"))
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	client := New(endpoint, "kagu-bucket", "eu-west-1", "AKIAPROBE0T0907", "probe-secret-0t0907-xyz")
	ctx := context.Background()
	if status, err := client.Put(ctx, "kagu/vps/kagu-witness-00", []byte("témoin")); err != nil || status != http.StatusForbidden {
		t.Errorf("put : %d %v", status, err)
	}
	if status, err := client.Delete(ctx, "kagu/vps/kagu-witness-00", "v 1"); err != nil || status != http.StatusTemporaryRedirect {
		t.Errorf("delete : %d %v, la redirection doit être rendue, pas suivie", status, err)
	}
	if len(seen) != 2 {
		t.Fatalf("%d requêtes, il en faut 2", len(seen))
	}
	if seen[1].URL.Path != "/kagu-bucket/kagu/vps/kagu-witness-00" || seen[1].URL.RawQuery != "versionId=v%201" {
		t.Errorf("delete : %s ? %s", seen[1].URL.Path, seen[1].URL.RawQuery)
	}
	for _, request := range seen {
		if !strings.Contains(request.Header.Get("Authorization"), "Credential=AKIAPROBE0T0907/") {
			t.Errorf("Authorization = %q", request.Header.Get("Authorization"))
		}
		for name, values := range request.Header {
			if strings.Contains(strings.Join(values, " "), "probe-secret-0t0907-xyz") {
				t.Errorf("l'en-tête %s porte la clé secrète", name)
			}
		}
	}
}

// ListFolders demande la liste par dossiers (delimiter=/) sous le préfixe et
// rend chacun tel que le seau le nomme ; un refus rend son statut, sans liste.
func TestClient_ListFoldersReadsTheCommonPrefixes(t *testing.T) {
	var query string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`<ListBucketResult><CommonPrefixes><Prefix>kagu/kagu-local/</Prefix></CommonPrefixes>` +
			`<CommonPrefixes><Prefix>kagu/nas-22222222/</Prefix></CommonPrefixes></ListBucketResult>`))
	}))
	defer server.Close()
	endpoint, _ := url.Parse(server.URL)
	client := New(endpoint, "kagu-bucket", "eu-west-1", "AKIAPROBE0T0912", "probe-secret-0t0912-xyz")
	folders, got, err := client.ListFolders(context.Background(), "kagu/")
	if err != nil || got != http.StatusOK || strings.Join(folders, " ") != "kagu/kagu-local/ kagu/nas-22222222/" {
		t.Fatalf("%v %d %v", folders, got, err)
	}
	if query != "delimiter=%2F&list-type=2&prefix=kagu%2F" {
		t.Errorf("requête %q", query)
	}
	status = http.StatusForbidden
	if folders, got, err := client.ListFolders(context.Background(), "kagu/"); err != nil || got != http.StatusForbidden || len(folders) != 0 {
		t.Fatalf("refus : %v %d %v", folders, got, err)
	}
}

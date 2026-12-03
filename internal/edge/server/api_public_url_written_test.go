package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
)

// D5 (ARB-33, ARB-49) : public_url n'est plus écrite. L'API et un jeton qui
// la portent sont refusés par une clé, plutôt que lus et perdus sans bruit ;
// la valeur que la base garde déjà passe, pour qu'un aller-retour de la fiche
// reste possible. Une seule règle : directory.CheckPublicURLNotWritten.

const keyPublicURLNotWritten = "directory.public_url_not_written"

func fieldsOf(t *testing.T, body string) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

// withPublicURL rend le corps avec la public_url posée.
func withPublicURL(t *testing.T, body, publicURL string) string {
	t.Helper()
	fields := fieldsOf(t, body)
	fields["public_url"] = publicURL
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestR_D5_16_APublicURLIsRefusedByThePersonAndWritesNothing(t *testing.T) {
	b := newDeclareBench(t)
	count := b.serviceCount(t)
	body := fieldsOf(t, withPublicURL(t, bodyOf(t, b.blogDeclare), "https://blog.example.org"))

	created := callAPI(b.Server, http.MethodPost, "/api/directory/services", body)
	if created.Code != http.StatusUnprocessableEntity || errorCode(t, created) != keyPublicURLNotWritten {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	updated := callAPI(b.Server, http.MethodPut, "/api/directory/services/"+b.blog, body)
	if updated.Code != http.StatusUnprocessableEntity || errorCode(t, updated) != keyPublicURLNotWritten {
		t.Fatalf("update: %d %s", updated.Code, updated.Body.String())
	}
	if b.serviceCount(t) != count {
		t.Error("a refused declaration created a service")
	}
}

func TestR_D5_16_APublicURLIsRefusedToATokenBeforeAnyRequestIsFiled(t *testing.T) {
	b := newDeclareBench(t)
	body := withPublicURL(t, bodyOf(t, b.blogDeclare), "https://blog.example.org")
	for label, got := range map[string]int{
		"create": b.create(b.bearer, body).Code,
		"update": b.update(b.bearer, b.blog, body).Code,
	} {
		if got != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d, want 422", label, got)
		}
	}
	if errorCode(t, b.create(b.bearer, body)) != keyPublicURLNotWritten {
		t.Error("the refusal does not carry its key")
	}
	pending, err := b.requests.ListPending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Errorf("%d request(s) filed, a refusal is not confirmed", len(pending))
	}
}

func TestR_D5_16_ThePublicURLTheDirectoryKeepsIsAcceptedBack(t *testing.T) {
	b := newDeclareBench(t)
	const kept = "https://blog.example.org"
	storetest.SetLegacyPublicURL(t, b.state, b.blog, kept)
	body := withPublicURL(t, bodyOf(t, b.blogDeclare), kept)
	if got := b.update(b.bearer, b.blog, body); got.Code != http.StatusOK && got.Code != http.StatusAccepted {
		t.Fatalf("the kept value is refused: %d %s", got.Code, got.Body.String())
	}
	if got := b.update(b.bearer, b.blog, withPublicURL(t, body, "https://other.example.org")); errorCode(t, got) != keyPublicURLNotWritten {
		t.Fatalf("another value is not refused: %d %s", got.Code, got.Body.String())
	}
}

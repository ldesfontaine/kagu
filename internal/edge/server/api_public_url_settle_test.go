package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/edge/store/storetest"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
)

// ARB-84 : la ligne « à traiter » d'une public_url héritée a une sortie, un
// geste de personne seule (niveau 3) qui l'efface, ou la reprend en adresse
// quand elle se lit. Les tests lisent l'API et la liste des lignes.

const (
	settleVerb   = "service.public_url.settle"
	settleRoute  = "/api/directory/services/{id}/actions/settle-public-url"
	keySettled   = "directory.public_url_settled"
	legacyUnread = "https://café.example.org/wiki"
)

func (b *addressBench) settle(serviceID, bearer string) *httptest.ResponseRecorder {
	return b.call(http.MethodPost, strings.Replace(settleRoute, "{id}", serviceID, 1), bearer, "")
}

func (b *addressBench) unmigratedIDs(t *testing.T) []string {
	t.Helper()
	listed, err := b.db.ListUnmigratedAddresses(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, service := range listed {
		ids = append(ids, service.ServiceID)
	}
	return ids
}

func (b *addressBench) detail(t *testing.T, serviceID string) declaredServiceDetailJSON {
	t.Helper()
	recorder := b.call(http.MethodGet, "/api/directory/services/"+serviceID, "", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("fiche : %d %s", recorder.Code, recorder.Body.String())
	}
	var detail declaredServiceDetailJSON
	decodeAPI(t, recorder, &detail)
	return detail
}

func requireUnmigrated(t *testing.T, ids []string, serviceID string, want bool) {
	t.Helper()
	for _, id := range ids {
		if id == serviceID {
			if !want {
				t.Fatalf("la liste « à traiter » cite encore %s : %v", serviceID, ids)
			}
			return
		}
	}
	if want {
		t.Fatalf("la liste « à traiter » ne cite pas %s : %v", serviceID, ids)
	}
}

func TestR_D5_16_AServiceWithAnUnreadablePublicURLHasAWayOut(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	storetest.SetLegacyPublicURL(t, b.state, b.wiki, legacyUnread)
	requireUnmigrated(t, b.unmigratedIDs(t), b.wiki, true)
	if got := b.detail(t, b.wiki).PublicURLSettlement; got != "clear" {
		t.Fatalf("la fiche annonce %q, « clear » attendu", got)
	}

	// Un jeton, même complet, n'ouvre pas le geste : 403, rien n'est écrit.
	token := b.issueEveryVerbToken(t, "agent")
	if recorder := b.settle(b.wiki, token); recorder.Code != http.StatusForbidden {
		t.Fatalf("un jeton : %d, 403 attendu", recorder.Code)
	}
	requireUnmigrated(t, b.unmigratedIDs(t), b.wiki, true)
	if kept := b.detail(t, b.wiki).PublicURL; kept != legacyUnread {
		t.Fatalf("un refus n'efface rien : %q", kept)
	}

	before := b.latestAuditID(t)
	recorder := b.settle(b.wiki, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("geste : %d %s", recorder.Code, recorder.Body.String())
	}
	var settled publicURLSettledJSON
	decodeAPI(t, recorder, &settled)
	if settled.Outcome != "clear" {
		t.Fatalf("résultat %q, « clear » attendu", settled.Outcome)
	}
	requireUnmigrated(t, b.unmigratedIDs(t), b.wiki, false)
	after := b.detail(t, b.wiki)
	if after.PublicURL != "" || after.PublicURLSettlement != "" || len(after.Addresses) != 0 {
		t.Errorf("fiche après le geste : %+v", after)
	}
	for _, line := range b.attentionLines(t) {
		if line.Kind == "address_unmigrated" {
			t.Errorf("la ligne s'éteint avec le geste : %+v", line)
		}
	}
	events := b.auditSince(t, before)
	if len(events) != 1 || events[0].Action != audit.ServicePublicURLSettle || events[0].Details["outcome"] != "clear" {
		t.Errorf("journal : %+v", events)
	}

	// Rien à régler : un refus, pas un succès vide.
	if recorder := b.settle(b.wiki, ""); recorder.Code != http.StatusConflict || errorCode(t, recorder) != keySettled {
		t.Errorf("second geste : %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestR_D5_16_AReadablePublicURLThatNobodyHoldsBecomesTheAddress(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	storetest.SetLegacyPublicURL(t, b.state, b.wiki, "https://Wiki.Example.org/docs")
	requireUnmigrated(t, b.unmigratedIDs(t), b.wiki, true)
	if got := b.detail(t, b.wiki).PublicURLSettlement; got != "take" {
		t.Fatalf("la fiche annonce %q, « take » attendu", got)
	}

	recorder := b.settle(b.wiki, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("geste : %d %s", recorder.Code, recorder.Body.String())
	}
	requireUnmigrated(t, b.unmigratedIDs(t), b.wiki, false)
	after := b.detail(t, b.wiki)
	if after.PublicURL != "" || len(after.Addresses) != 1 || after.Addresses[0].Host != "wiki.example.org" || after.Addresses[0].Path != "/docs" {
		t.Errorf("fiche après le geste : %+v", after)
	}
}

func TestR_D5_16_APublicURLOnAnotherServicesHostOrTheInterfaceIsOnlyCleared(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if recorder := b.call(http.MethodPost, strings.Replace(addAddressRoute, "{id}", b.site, 1), "", `{"host":"shared.example.org"}`); recorder.Code != http.StatusCreated {
		t.Fatalf("adresse du site : %d %s", recorder.Code, recorder.Body.String())
	}
	for name, legacy := range map[string]string{"un autre service": "https://shared.example.org/wiki", "l'interface": "https://" + reservedInterfaceHost + "/wiki"} {
		storetest.SetLegacyPublicURL(t, b.state, b.wiki, legacy)
		if got := b.detail(t, b.wiki).PublicURLSettlement; got != "clear" {
			t.Fatalf("%s : la fiche annonce %q, « clear » attendu", name, got)
		}
		if recorder := b.settle(b.wiki, ""); recorder.Code != http.StatusOK {
			t.Fatalf("%s : %d %s", name, recorder.Code, recorder.Body.String())
		}
		if after := b.detail(t, b.wiki); after.PublicURL != "" || len(after.Addresses) != 0 {
			t.Errorf("%s : l'hôte d'un autre ne se prend pas : %+v", name, after)
		}
	}
	if holder, _ := b.db.AddressHostHolder(context.Background(), "shared.example.org"); holder != b.site {
		t.Errorf("l'hôte reste au site, tenu par %q", holder)
	}
}

func TestR_D5_16_ASettledServiceHasNothingToSettleAndAnUnknownOneIsNotFound(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	if recorder := b.settle(b.site, ""); recorder.Code != http.StatusConflict || errorCode(t, recorder) != keySettled {
		t.Errorf("service sans public_url : %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := b.settle("svc_unknown", ""); recorder.Code != http.StatusNotFound {
		t.Errorf("service inconnu : %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestR_D5_16_TheSettleVerbIsLevelThreeAndClosedToTokens(t *testing.T) {
	registered, ok := verb.Default.Lookup(settleVerb)
	if !ok {
		t.Fatalf("%s n'est pas au registre", settleVerb)
	}
	if registered.Level != 3 || registered.Token || registered.Reason == "" || registered.Route != "POST "+settleRoute {
		t.Errorf("verbe %+v : niveau 3, fermé aux jetons, avec sa raison", registered)
	}
}

// Une public_url héritée peut porter des identifiants : le journal garde
// l'hôte et le chemin, jamais la valeur brute.
func TestR_D5_16_TheJournalOfASettledPublicURLNeverKeepsItsCredentials(t *testing.T) {
	b := newAddressBench(t, "https://"+reservedInterfaceHost)
	storetest.SetLegacyPublicURL(t, b.state, b.wiki, "https://operator:hunter2@wiki.example.org/docs")
	before := b.latestAuditID(t)
	if recorder := b.settle(b.wiki, ""); recorder.Code != http.StatusOK {
		t.Fatalf("geste : %d %s", recorder.Code, recorder.Body.String())
	}
	for _, event := range b.auditSince(t, before) {
		for name, value := range event.Details {
			if strings.Contains(value, "hunter2") || strings.Contains(value, "operator") {
				t.Errorf("%s : le détail %s garde les identifiants : %q", event.Action, name, value)
			}
		}
	}
}

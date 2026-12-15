package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/heartbeat"
	"github.com/ldesfontaine/kagu/internal/fact/container"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/fact/probe"
	"github.com/ldesfontaine/kagu/internal/fact/update"
	"github.com/ldesfontaine/kagu/internal/kit/goldentest"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/sampler"
)

// callAPI joue une requête JSON comme le front la fait : même origine,
// corps en application/json.
func callAPI(server *Server, method, path string, payload any) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, newAPIRequest(method, path, payload))
	return recorder
}

// callSetupAPI joue la première configuration sur HTTPS, comme le navigateur :
// en HTTP clair, d'une adresse publique, aucune session ne s'ouvre (R-A2-4).
func callSetupAPI(server *Server, payload any) *httptest.ResponseRecorder {
	request := newAPIRequest(http.MethodPost, "/api/auth/setup", payload)
	request.TLS = &tls.ConnectionState{}
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

func newAPIRequest(method, path string, payload any) *http.Request {
	var body bytes.Buffer
	if payload != nil {
		_ = json.NewEncoder(&body).Encode(payload)
	}
	request := httptest.NewRequest(method, path, &body)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	// Comme le front : toute écriture part en JSON, même sans corps.
	if payload != nil || method != http.MethodGet {
		request.Header.Set("Content-Type", "application/json")
	}
	return request
}

func decodeAPI(t *testing.T, recorder *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.Unmarshal(recorder.Body.Bytes(), into); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
}

func errorCode(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var response apiError
	decodeAPI(t, recorder, &response)
	return response.Error
}

// Deux tâches pour des réponses parlantes : l'une rattachée à la machine
// distante, démarrée puis finie ; l'autre sans machine, en échec.
func (ts *testServer) seedJobs(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	backup, err := ts.heartbeats.Create(ctx, heartbeat.Definition{Name: "sauvegarde nextcloud", MachineID: remoteID, Interval: 24 * time.Hour, Grace: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	for _, ping := range []heartbeat.Ping{{Kind: heartbeat.KindStart}, {Kind: heartbeat.KindExitCode, ExitCode: &zero}} {
		ping.Source = "203.0.113.114"
		ping.Method = "GET"
		if _, err := ts.heartbeats.Receive(ctx, backup.Token, ping); err != nil {
			t.Fatal(err)
		}
	}
	certbot, err := ts.heartbeats.Create(ctx, heartbeat.Definition{Name: "certbot renew", Interval: 12 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	one := 1
	if _, err := ts.heartbeats.Receive(ctx, certbot.Token, heartbeat.Ping{Kind: heartbeat.KindExitCode, ExitCode: &one, Source: "10.8.0.1", Method: "POST"}); err != nil {
		t.Fatal(err)
	}
	return backup.ID
}

// Deux sondes pour des réponses parlantes : l'une sur le site de la
// machine distante, qui vise le service déclaré de l'annuaire, déjà sondée trois fois et dégradée par un certificat
// d'autorité interne qui approche de sa fin, l'autre sur la base, portée
// par la machine Kagu et encore neuve. Une seule a donc un agrégat
// journalier.
func (ts *testServer) seedProbes(t *testing.T, declaredServiceID string) string {
	t.Helper()
	ctx := context.Background()
	site, err := ts.probes.Create(ctx, probe.Definition{
		Name: "site nextcloud", Kind: probe.KindHTTP, Target: "https://cloud.exemple.fr/status.php",
		MachineID: remoteID, ServiceID: declaredServiceID, ExpectedBody: "installed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ts.probes.Create(ctx, probe.Definition{
		Name: "base nextcloud", Kind: probe.KindTCP, Target: "127.0.0.1:5432", MachineID: machine.LocalID,
	}); err != nil {
		t.Fatal(err)
	}
	code := 200
	// Le cas que la direction artistique montre : le nom correspond, la
	// chaîne remonte à une autorité que cette machine ne connaît pas, et
	// l'échéance approche. Les deux faits se lisent séparément.
	certificate := &probe.Certificate{
		Subject: "cloud.exemple.fr", Issuer: "Kagu dev",
		NotBefore: testNow.Add(-78 * 24 * time.Hour), NotAfter: testNow.Add(12 * 24 * time.Hour),
		Fingerprint: strings.Repeat("e", 64),
		ChainValid:  false, HostnameMatch: true,
	}
	results := []probe.Result{
		{ProbeID: site.ID, CheckedAt: testNow.Add(-48 * time.Hour), Outcome: probe.OutcomeDown, DurationMs: 10_000, Reason: probe.ReasonTimeout},
		{ProbeID: site.ID, CheckedAt: testNow.Add(-24 * time.Hour), Outcome: probe.OutcomeUp, DurationMs: 118, Code: &code},
		{ProbeID: site.ID, CheckedAt: testNow.Add(-30 * time.Second), Outcome: probe.OutcomeDegraded, DurationMs: 132, Code: &code, Reason: probe.ReasonTLSUntrusted, Certificate: certificate},
	}
	if err := ts.probes.Record(ctx, remoteID, probe.Report{Results: results}); err != nil {
		t.Fatal(err)
	}
	if err := ts.probes.Rollup(ctx); err != nil {
		t.Fatal(err)
	}
	return site.ID
}

// Une lecture parlante, celle de la planche « Machine » de la direction
// artistique, avec un second volume de données plus plein que le système.
func testReading(at time.Time, cpu float64) sampler.Reading {
	return sampler.Reading{
		SampledAt: at, CPUPercent: cpu, CPUCores: 4, Load1: 0.9,
		MemUsed: 3_328_599_654, MemTotal: 8_589_934_592, SwapUsed: 0, SwapTotal: 2_147_483_648,
		DiskUsed: 366_145_961_984, DiskTotal: 622_770_257_920, NetRxPerSecond: 1_048_576, NetTxPerSecond: 209_715,
		Disks: []sampler.Disk{
			{MountPoint: "/", Device: "/dev/vda1", Used: 44_023_414_784, Total: 85_899_345_920},
			{MountPoint: "/data", Device: "/dev/vdb", Used: 322_122_547_200, Total: 536_870_912_000},
		},
	}
}

// La machine Kagu a mesuré à l'instant ; la machine distante a une
// lecture trop vieille pour valoir « maintenant ».
func (ts *testServer) seedResources(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	local := []sampler.Reading{testReading(testNow.Add(-20*time.Second), 18), testReading(testNow.Add(-10*time.Second), 23)}
	if err := ts.resources.Record(ctx, machine.LocalID, local); err != nil {
		t.Fatal(err)
	}
	if err := ts.resources.Record(ctx, remoteID, []sampler.Reading{testReading(testNow.Add(-5*time.Minute), 61)}); err != nil {
		t.Fatal(err)
	}
}

// Deux conteneurs sur la machine distante, le projet Compose de la planche
// « Machine » : nextcloud actif, mesuré, publié sur toutes les interfaces
// et sur le réseau interne du projet, avec un correctif publié sur le
// registre ; sa base sur ce réseau seul, avec son port publié sur la
// boucle locale, arrêtée sur un crash, dont le tag a été reconstruit ; et
// sur la machine Kagu, un Docker absent.
func (ts *testServer) seedContainers(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	started := testNow.Add(-26 * time.Hour)
	finished := testNow.Add(-10 * time.Minute)
	internalNet, bridgeNet := strings.Repeat("c", 64), strings.Repeat("d", 64)
	web := container.Observed{
		ContainerID: strings.Repeat("a", 64), Name: "nextcloud", Group: "nextcloud", Image: "nextcloud:29.0.4", ImageID: "sha256:" + strings.Repeat("1", 64),
		ComposeService: "nextcloud", ComposeDir: "/srv/nextcloud", ComposeFile: "/srv/nextcloud/compose.yaml",
		State: container.StateRunning, Health: container.HealthHealthy, RestartCount: 0,
		Ports:       []container.Port{{IP: "0.0.0.0", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}, {IP: "::", HostPort: 8080, ContainerPort: 80, Protocol: "tcp"}},
		NetworkMode: "nextcloud_internal",
		Networks:    []container.Attachment{{NetworkID: internalNet, Name: "nextcloud_internal", IP: "172.20.0.2", Aliases: []string{"nextcloud"}}},
		DependsOn:   []container.Dependency{{Name: "nextcloud-db", Source: container.DependencyCompose}},
		CreatedAt:   testNow.Add(-48 * time.Hour), StartedAt: &started,
	}
	db := container.Observed{
		ContainerID: strings.Repeat("b", 64), Name: "nextcloud-db", Group: "nextcloud", Image: "postgres:16.4", ImageID: "sha256:" + strings.Repeat("2", 64),
		ComposeService: "nextcloud-db", ComposeDir: "/srv/nextcloud", ComposeFile: "/srv/nextcloud/compose.yaml",
		State: container.StateRunning, CreatedAt: testNow.Add(-48 * time.Hour), StartedAt: &started,
		Ports:       []container.Port{{IP: "127.0.0.1", HostPort: 5432, ContainerPort: 5432, Protocol: "tcp"}},
		NetworkMode: "nextcloud_internal",
		Networks:    []container.Attachment{{NetworkID: internalNet, Name: "nextcloud_internal", IP: "172.20.0.3", Aliases: []string{"nextcloud-db", "postgres"}}},
	}
	report := container.Report{
		Engine: &container.EngineReport{Present: true, Version: "29.8.0", APIVersion: "1.56"}, Complete: true, Inventory: []container.Observed{web, db},
		NetworksComplete: true, Networks: []container.NetworkReport{
			{NetworkID: bridgeNet, Name: "bridge", Driver: "bridge"},
			{NetworkID: internalNet, Name: "nextcloud_internal", Driver: "bridge", Internal: true, Group: "nextcloud"},
		},
		Stats: []container.Stat{{ContainerID: web.ContainerID, SampledAt: testNow.Add(-10 * time.Second), CPUPercent: 12.5, MemUsed: 1_503_238_553, MemLimit: 8_589_934_592}},
	}
	if err := ts.containers.Record(ctx, remoteID, report); err != nil {
		t.Fatal(err)
	}
	one := 1
	db.State, db.ExitCode, db.FinishedAt = container.StateExited, 1, &finished
	crash := container.Report{Events: []container.Event{{At: finished, Action: "die", ContainerID: db.ContainerID, State: container.StateExited, ExitCode: &one, Snippet: "FATAL: out of memory", Container: &db}}}
	if err := ts.containers.Record(ctx, remoteID, crash); err != nil {
		t.Fatal(err)
	}
	absent := container.Report{Engine: &container.EngineReport{Present: false, Reason: container.ReasonNoSocket}}
	if err := ts.containers.Record(ctx, machine.LocalID, absent); err != nil {
		t.Fatal(err)
	}
	checks := update.Report{Results: []update.Result{
		{Image: "nextcloud:29.0.4", CheckedAt: testNow.Add(-3 * time.Hour), Outcome: update.OutcomeOK,
			LocalDigest: "sha256:" + strings.Repeat("a", 64), RemoteDigest: "sha256:" + strings.Repeat("a", 64),
			NewerTag: "29.0.6", NewerDigest: "sha256:" + strings.Repeat("b", 64)},
		{Image: "postgres:16.4", CheckedAt: testNow.Add(-3 * time.Hour), Outcome: update.OutcomeOK,
			LocalDigest: "sha256:" + strings.Repeat("c", 64), RemoteDigest: "sha256:" + strings.Repeat("d", 64)},
	}}
	if err := ts.updates.Record(ctx, remoteID, checks); err != nil {
		t.Fatal(err)
	}
	return container.ID(remoteID, db.ContainerID)
}

var (
	pingToken  = regexp.MustCompile(`hb_[a-z2-7]{26}`)
	shortID    = regexp.MustCompile(`"(id|machine_id|page_id)":"[0-9a-f]{16}"`)
	tokenMask  = regexp.MustCompile(`kg[k]?_[a-z2-7]{6}…`)
	tokenValue = regexp.MustCompile(`kg[k]?_[a-z2-7]{20,}`)
	// Les jours d'une sonde sont rangés sous son identifiant, en clé.
	probeKey = regexp.MustCompile(`"[0-9a-f]{16}":\[`)
	// Les identifiants de l'annuaire et des agents sont tirés à chaque
	// création, préfixe en tête.
	directoryID = regexp.MustCompile(`"(svc|unit|prj|env|agt|lnk)_[0-9a-f]{16}"`)
	// Un fichier rendu dans une chaîne JSON (le compose d'un plan de
	// déploiement) : ses identifiants y sont dans le texte, pas entre guillemets.
	yamlInJSONDirectoryID = regexp.MustCompile(`\b(svc|prj|env)_[0-9a-f]{16}\b`)
	// La clé d'un agent est tirée à son enrôlement : son empreinte aussi.
	agentKeyFingerprint = regexp.MustCompile(`"key_fingerprint":"SHA256:[A-Za-z0-9+/]{43}"`)
)

// Les identifiants de tâche et de jeton, les jetons de ping et
// d'enrôlement changent à chaque requête ; la référence les remplace.
func normalize(body string) string {
	body = pingToken.ReplaceAllString(body, "hb_TOKEN")
	body = shortID.ReplaceAllString(body, `"$1":"ID"`)
	body = tokenMask.ReplaceAllString(body, "kg_MASKED…")
	body = probeKey.ReplaceAllString(body, `"ID":[`)
	body = directoryID.ReplaceAllString(body, `"${1}_ID"`)
	body = yamlInJSONDirectoryID.ReplaceAllString(body, "${1}_ID")
	body = agentKeyFingerprint.ReplaceAllString(body, `"key_fingerprint":"SHA256:KEY"`)
	return tokenValue.ReplaceAllString(body, "kg_TOKEN")
}

// Ces lectures grandissent à chaque verbe : leur référence est indentée, une
// entrée par ligne, pour que deux branches ne se heurtent pas au rebase.
var indentedGoldens = map[string]bool{"session": true, "api_tokens": true}

// Chaque lecture de l'API est figée dans testdata/*.golden.json ;
// `go test ./internal/edge/server -update` les réécrit après un changement voulu.
func TestAPI_ReadsMatchGoldenFiles(t *testing.T) {
	server := newTestServer(t)
	server.enroll(t, "vps-paris-1", remoteID)
	// L'agent de la machine distante vient de signaler : ses conteneurs sont
	// observés. La machine Kagu, elle, n'a jamais signalé.
	server.signaledAt(t, remoteID, testNow)
	if _, _, err := server.machines.CreateToken(context.Background(), "vps-lyon-2", machine.RoleGeneric, nil); err != nil {
		t.Fatal(err)
	}
	jobID := server.seedJobs(t)
	server.seedResources(t)
	containerID := server.seedContainers(t)
	declaredID := server.seedGaps(t)
	probeID := server.seedProbes(t, declaredID)
	server.issueAPIToken(t, "mcp-maison")
	server.fileVerbRequest(t, remoteID)
	cases := map[string]string{
		"probes":              "/api/probes",
		"probe":               "/api/probes/" + probeID,
		"machine_probes":      "/api/machines/" + remoteID + "/probes",
		"containers":          "/api/containers",
		"machine_containers":  "/api/machines/" + remoteID + "/containers",
		"machine_network":     "/api/machines/" + remoteID + "/network",
		"local_network":       "/api/machines/local/network",
		"network":             "/api/network",
		"local_containers":    "/api/machines/local/containers",
		"container":           "/api/containers/" + containerID,
		"transitions":         "/api/containers/" + containerID + "/transitions?limit=1",
		"session":             "/api/session",
		"counts":              "/api/counts",
		"machines":            "/api/machines",
		"machine":             "/api/machines/" + remoteID,
		"machine_delete_plan": "/api/machines/" + remoteID + "/delete-plan",
		"local":               "/api/machines/local",
		"jobs":                "/api/jobs",
		"job":                 "/api/jobs/" + jobID,
		"resources":           "/api/resources",
		"local_resources":     "/api/machines/local/resources",
		"remote_resources":    "/api/machines/" + remoteID + "/resources",
		"history":             "/api/machines/local/resources/history?window=1h",
		"history_hourly":      "/api/machines/local/resources/history?window=7d",
		"api_tokens":          "/api/settings/api-tokens",
		"settings_ai_agent":   "/api/settings/mcp",
		"verb_requests":       "/api/verb-requests",
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			recorder := callAPI(server.Server, http.MethodGet, path, nil)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Content-Type"); got != "application/json" {
				t.Fatalf("Content-Type %q", got)
			}
			got := normalize(recorder.Body.String())
			if indentedGoldens[name] {
				got = goldentest.Indent(t, got)
			}
			goldentest.Compare(t, filepath.Join("testdata", name+".golden.json"), got)
		})
	}
}

func TestAPI_Catalog_ServesEveryKeyOfALanguage(t *testing.T) {
	server := newTestServer(t)
	for _, code := range lang.Codes() {
		recorder := callAPI(server.Server, http.MethodGet, "/api/i18n/"+string(code), nil)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d", code, recorder.Code)
		}
		var strings map[string]string
		decodeAPI(t, recorder, &strings)
		catalog := server.catalogs.For(code)
		if len(strings) != len(catalog.Keys()) || strings["nav.overview"] != catalog.Get("nav.overview") {
			t.Fatalf("%s: %d strings, want %d", code, len(strings), len(catalog.Keys()))
		}
	}
	if got := callAPI(server.Server, http.MethodGet, "/api/i18n/klingon", nil); got.Code != http.StatusNotFound {
		t.Fatalf("unknown language: %d", got.Code)
	}
}

func TestAPI_SetLanguage_SavesAndRefusesUnknown(t *testing.T) {
	server := newTestServer(t)
	if got := callAPI(server.Server, http.MethodPut, "/api/session/language", languageRequest{Language: "en"}); got.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", got.Code, got.Body.String())
	}
	saved, err := server.db.LoadSettings(context.Background())
	if err != nil || saved.Language != "en" {
		t.Fatalf("saved %+v %v", saved, err)
	}
	var session sessionResponse
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/session", nil), &session)
	if session.Language != "en" || len(session.Languages) != 2 {
		t.Fatalf("session %+v", session)
	}
	got := callAPI(server.Server, http.MethodPut, "/api/session/language", languageRequest{Language: "klingon"})
	if got.Code != http.StatusBadRequest || errorCode(t, got) != "error.unknown_language" {
		t.Fatalf("unknown language: %d %s", got.Code, got.Body.String())
	}
}

// Un POST venu d'un autre site, ou un formulaire classique, est refusé
// avant d'atteindre le handler ; une lecture passe toujours.
func TestAPI_Writes_RequireTheSameOrigin(t *testing.T) {
	server := newTestServer(t)
	crossSite := httptest.NewRequest(http.MethodPut, "/api/session/language", strings.NewReader(`{"language":"en"}`))
	crossSite.Header.Set("Content-Type", "application/json")
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, crossSite)
	if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != codeOrigin {
		t.Fatalf("cross-site: %d %s", recorder.Code, recorder.Body.String())
	}

	form := httptest.NewRequest(http.MethodPut, "/api/session/language", strings.NewReader("language=en"))
	form.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, form)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("form post: %d", recorder.Code)
	}

	read := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	read.Header.Set("Sec-Fetch-Site", "cross-site")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, read)
	if recorder.Code != http.StatusOK {
		t.Fatalf("cross-site read: %d", recorder.Code)
	}
	if saved, _ := server.db.LoadSettings(context.Background()); saved.Language == "en" {
		t.Fatal("a refused write must not be applied")
	}
}

// Une écriture sans Content-Type JSON est refusée, corps vide compris :
// c'est ce qu'un formulaire ou un fetch « simple » d'un autre site enverrait,
// sans pré-requête CORS. Le même appel en JSON passe.
func TestAPI_Writes_WithoutJSONContentType_AreRefusedEvenWithoutBody(t *testing.T) {
	server := newTestServer(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		request := httptest.NewRequest(method, "/api/settings/api-tokens", nil)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != codeOrigin {
			t.Errorf("%s without type: %d %s", method, recorder.Code, recorder.Body.String())
		}
	}
	plain := httptest.NewRequest(http.MethodPost, "/api/settings/api-tokens", strings.NewReader("{}"))
	plain.Header.Set("Content-Type", "text/plain")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, plain)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("text/plain: %d", recorder.Code)
	}
	if tokens, _ := server.apiTokens.List(context.Background()); len(tokens) != 0 {
		t.Fatal("a refused write must not create an API token")
	}
	none := httptest.NewRequest(http.MethodPost, "/api/settings/api-tokens", strings.NewReader(`{"client":"test","name":"inspecteur"}`))
	none.Header.Set("Content-Type", "application/json; charset=utf-8")
	none.Header.Set("Sec-Fetch-Site", "none")
	recorder = httptest.NewRecorder()
	server.ServeHTTP(recorder, none)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("json write: %d %s", recorder.Code, recorder.Body.String())
	}
}

// Un nom qui pointe soudain sur Kagu (DNS rebinding) arrive avec un
// Host qui n'est pas le nôtre : refusé sous /api, avec une ligne de journal
// qui dit quoi régler. Les autres routes ne sont pas concernées.
func TestHost_UnknownIsRefusedOnTheAPI(t *testing.T) {
	var journal bytes.Buffer
	server := newTestServer(t)
	server.logger = slog.New(slog.NewTextHandler(&journal, nil))
	server.publicURL = "https://cloud.exemple.fr"
	accepted := []string{"cloud.exemple.fr", "CLOUD.exemple.fr:443", "localhost:8080", "127.0.0.1", "10.8.0.1:8080", "[::1]:8080", "::1", "example.com"}
	for _, host := range accepted {
		request := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		request.Host = host
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Errorf("%s: %d", host, recorder.Code)
		}
	}
	for _, target := range []string{"/api/session", "/api/nope"} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.Host = "autre.exemple"
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden || errorCode(t, recorder) != codeHost {
			t.Errorf("%s: %d %s", target, recorder.Code, recorder.Body.String())
		}
	}
	if !strings.Contains(journal.String(), "public_url") || !strings.Contains(journal.String(), "autre.exemple") {
		t.Fatalf("the journal must say which Host and what to set:\n%s", journal.String())
	}
	elsewhere := httptest.NewRequest(http.MethodGet, "/ping/hb_unknown", nil)
	elsewhere.Host = "autre.exemple"
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, elsewhere)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("ping with another Host: %d", recorder.Code)
	}
}

// Derrière Traefik, le Host peut être l'adresse de la boucle et le vrai nom
// dans X-Forwarded-Host : ce nom est jugé aussi, mais seulement s'il vient
// d'un mandataire de confiance.
func TestHost_ForwardedHostIsJudgedFromATrustedProxy(t *testing.T) {
	server := newTestServer(t)
	server.publicURL = "https://cloud.exemple.fr"
	server.trustedProxies = parsePrefixes(t, "192.0.2.0/24")
	call := func(forwardedHost string) int {
		request := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		request.Host = "127.0.0.1:8080"
		request.Header.Set("X-Forwarded-Host", forwardedHost)
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if got := call("cloud.exemple.fr"); got != http.StatusOK {
		t.Fatalf("public host forwarded: %d", got)
	}
	if got := call("autre.exemple"); got != http.StatusForbidden {
		t.Fatalf("foreign host forwarded: %d", got)
	}
	server.trustedProxies = nil
	if got := call("autre.exemple"); got != http.StatusOK {
		t.Fatalf("an untrusted X-Forwarded-Host is ignored: %d", got)
	}
}

func TestAPI_UnknownRoute_IsAJSON404(t *testing.T) {
	server := newTestServer(t)
	for _, path := range []string{"/api/nope", "/api/machines/x/y"} {
		got := callAPI(server.Server, http.MethodGet, path, nil)
		if got.Code != http.StatusNotFound || errorCode(t, got) != codeNotFound {
			t.Errorf("%s: %d %s", path, got.Code, got.Body.String())
		}
	}
	if got := callAPI(server.Server, http.MethodPost, "/api/counts", nil); got.Code != http.StatusNotFound {
		t.Errorf("wrong method: %d", got.Code)
	}
}

var refusalCall = regexp.MustCompile(`apiRefuse\(w, http\.Status[A-Za-z]+, "([^"]+)"\)`)

// Le garde-fou des refus encore écrits à la main dans un handler (404 avec
// clé, 503, refus sans sentinelle) : leur clé existe dans les deux
// catalogues. Ceux des domaines sont vérifiés par
// TestRefusals_KeysExistInEveryCatalog.
func TestAPI_LiteralRefusalKeysExistInEveryCatalog(t *testing.T) {
	server := newTestServer(t)
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		content, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range refusalCall.FindAllStringSubmatch(string(content), -1) {
			found++
			for _, code := range lang.Codes() {
				if strings.HasPrefix(server.catalogs.For(code).Get(match[1]), "[") {
					t.Errorf("%s: la clé %q manque dans %s", source, match[1], code)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("no refusal found: the guard no longer sees the code")
	}
}

func TestAPI_Resources_AnswerNotFoundAndUnknownWindow(t *testing.T) {
	server := newTestServer(t)
	if got := callAPI(server.Server, http.MethodGet, "/api/machines/nope/resources", nil); got.Code != http.StatusNotFound {
		t.Fatalf("unknown machine: %d", got.Code)
	}
	got := callAPI(server.Server, http.MethodGet, "/api/machines/local/resources/history?window=2h", nil)
	if got.Code != http.StatusBadRequest || errorCode(t, got) != codeWindowUnknown {
		t.Fatalf("unknown window: %d %s", got.Code, got.Body.String())
	}
	// Sans lecture : indisponible, et rien qui ressemble à un zéro.
	var current currentJSON
	decodeAPI(t, callAPI(server.Server, http.MethodGet, "/api/machines/local/resources", nil), &current)
	if current.Available || current.Sample != nil {
		t.Fatalf("empty machine: %+v", current)
	}
}

package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
	"github.com/ldesfontaine/kagu/internal/gesture/verb"
)

func ciRequest(serviceIDs ...string) apiTokenRequest {
	days := 90
	return apiTokenRequest{
		Name: "ci-web", Client: "ci-web", Scope: "write", Usage: "ci", Verbs: []string{verb.DeployService}, ExpiresInDays: &days,
		reachRequest: reachRequest{Services: &serviceIDs},
	}
}

// R-D8-4 : le jeton de CI ne porte que service.deploy, sur un seul service, et
// échoit à 90 jours au plus ; il n'ouvre aucun autre service.
func TestR_D8_4_ACITokenCarriesTheDeployVerbOnOneServiceForNinetyDaysAtMost(t *testing.T) {
	bench := newEnvironmentBench(t)
	var created apiTokenCreated
	got := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", ciRequest(bench.web))
	decodeAPI(t, got, &created)
	if got.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", got.Code, got.Body.String())
	}
	item := created.Item
	if item.Usage != "ci" || item.Scope != "write" || len(item.Verbs) != 1 || item.Verbs[0] != verb.DeployService || len(item.Services) != 1 || item.Services[0] != bench.web {
		t.Errorf("the token is not the CI token: %+v", item)
	}
	if limit := time.Now().Add(90*24*time.Hour + time.Minute); item.ExpiresAt.After(limit) {
		t.Errorf("expires at %s, more than 90 days away", item.ExpiresAt)
	}
	requireJudged(t, "own service", bench.call(t, verb.DeployService, bench.web, "{}", created.Token), true)
	requireJudged(t, "other service of the environment", bench.call(t, verb.DeployService, bench.wiki, "{}", created.Token), false)
	requireJudged(t, "service of staging", bench.call(t, verb.DeployService, bench.stagingWeb, "{}", created.Token), false)

	// Le clair ne sort qu'à la création (R-A4-1) : la liste ne le redit pas.
	listed := callAPI(bench.Server, http.MethodGet, "/api/settings/api-tokens", nil)
	if strings.Contains(listed.Body.String(), created.Token) {
		t.Error("the list shows the token again")
	}
}

// R-D8-4 : toute autre forme est refusée sous le même usage, et rien n'est
// créé ; un usage inconnu aussi, et un jeton sans usage reste un agent.
func TestR_D8_4_ACITokenOfAnyOtherShapeIsRefused(t *testing.T) {
	bench := newEnvironmentBench(t)
	days := func(n int) *int { return &n }
	cases := map[string]struct {
		change func(*apiTokenRequest)
		code   string
	}{
		"another verb": {func(r *apiTokenRequest) { r.Verbs = []string{verb.StopService} }, "api_token.ci_shape"},
		"two verbs":    {func(r *apiTokenRequest) { r.Verbs = []string{verb.DeployService, verb.StopService} }, "api_token.ci_shape"},
		"no verb":      {func(r *apiTokenRequest) { r.Verbs = nil }, "api_token.ci_shape"},
		"read scope":   {func(r *apiTokenRequest) { r.Scope, r.Verbs = "read", nil }, "api_token.reach_needs_write"},
		"two services": {func(r *apiTokenRequest) { r.reachRequest = reachRequest{Services: &[]string{bench.web, bench.wiki}} }, "api_token.ci_shape"},
		"no service":   {func(r *apiTokenRequest) { r.reachRequest = reachRequest{Services: &[]string{}} }, "api_token.ci_shape"},
		"every service": {func(r *apiTokenRequest) {
			r.reachRequest = reachRequest{Environments: &[]string{bench.production}}
		}, "api_token.ci_shape"},
		"one year":      {func(r *apiTokenRequest) { r.ExpiresInDays = days(365) }, "api_token.lifetime_invalid"},
		"unknown usage": {func(r *apiTokenRequest) { r.Usage = "robot" }, "api_token.usage_invalid"},
	}
	for name, refused := range cases {
		request := ciRequest(bench.web)
		refused.change(&request)
		got := callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", request)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != refused.code {
			t.Errorf("%s: %d %s, %s expected", name, got.Code, got.Body.String(), refused.code)
		}
	}
	tokens, err := bench.apiTokens.List(t.Context())
	if err != nil || len(tokens) != 0 {
		t.Fatalf("a refused CI token was created: %v %+v", err, tokens)
	}
	plain := apiTokenRequest{Client: "test", Name: "agent"}
	var created apiTokenCreated
	decodeAPI(t, callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", plain), &created)
	if created.Item.Usage != string(apitoken.UsageAgent) {
		t.Errorf("a token without usage is %q, agent expected", created.Item.Usage)
	}
}

// R-D8-4 : la forme d'un jeton de CI tient aussi quand sa portée change : un
// second service, un environnement, aucune limite ou aucun service sont
// refusés, la portée ne bouge pas ; la même forme reste acceptée.
func TestR_D8_4_ACITokenKeepsItsShapeWhenItsReachChanges(t *testing.T) {
	bench := newEnvironmentBench(t)
	var created apiTokenCreated
	decodeAPI(t, callAPI(bench.Server, http.MethodPost, "/api/settings/api-tokens", ciRequest(bench.web)), &created)
	path := "/api/settings/api-tokens/" + created.Item.ID + "/reach"
	for name, body := range map[string]reachRequest{
		"two services":   {Services: &[]string{bench.web, bench.wiki}},
		"an environment": {Environments: &[]string{bench.production}},
		"no limit":       {},
		"no service":     {Services: &[]string{}},
	} {
		got := callAPI(bench.Server, http.MethodPut, path, body)
		if got.Code != http.StatusUnprocessableEntity || errorCode(t, got) != "api_token.ci_shape" {
			t.Errorf("%s: %d %s", name, got.Code, got.Body.String())
		}
	}
	requireJudged(t, "other service after the refusals", bench.call(t, verb.DeployService, bench.wiki, "{}", created.Token), false)
	requireJudged(t, "own service after the refusals", bench.call(t, verb.DeployService, bench.web, "{}", created.Token), true)
	if got := callAPI(bench.Server, http.MethodPut, path, reachRequest{Services: &[]string{bench.web}}); got.Code != http.StatusOK {
		t.Errorf("same shape: %d %s", got.Code, got.Body.String())
	}
}

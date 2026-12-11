package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/htpasswd"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// R-D5-21 : le mot de passe d'une adresse part dans le secret de l'ordre ;
// l'agent n'en écrit que l'empreinte, dans le fichier d'utilisateurs du
// service (0600), à côté de sa route, une fois la santé bonne. Valeur témoin.

const (
	routeUsersFile  = "svc-svc_1.htpasswd"
	routeBasicUser  = "client"
	routePassword   = "temoin-mot-de-passe-7c41e0" // gitleaks:allow
	routePassword2  = "temoin-autre-mot-de-passe-19ab"
	routeOtherUser  = "relecteur"
	routeOtherEntry = "relecteur:$2y$10$" + "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0"
)

var protectedAddresses = []agentwire.RouteAddress{{Host: "pp.example.org", Path: "/", Unit: "app", Port: 80, NoIndex: true, BasicUser: routeBasicUser}}

func (b *safetyBench) usersFile() string { return filepath.Join(b.routesDir(), routeUsersFile) }

// protectedUpgrade : la montée du banc pour une adresse protégée, avec ses mots
// de passe dans le secret (nil : aucun).
func (b *safetyBench) protectedUpgrade(t *testing.T, addresses []agentwire.RouteAddress, passwords []agentwire.AddressPassword) dockerJob {
	t.Helper()
	job := b.routedUpgrade(t, addresses)
	job.passwords, job.params.PasswordsSent = passwords, len(passwords) > 0
	return job
}

// deployHealthy joue la montée jusqu'à la santé bonne.
func (b *safetyBench) deployHealthy(t *testing.T, job dockerJob) {
	t.Helper()
	b.healthyAfter()
	if _, err := b.tools.deployAndJudge(context.Background(), job); err != nil {
		t.Fatalf("update: %v", err)
	}
}

// filesHolding rend les fichiers sous root qui portent le texte.
func filesHolding(t *testing.T, root, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(content), text) {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestR_D5_21_TheAgentWritesOnlyTheHashOfThePasswordOnceHealthy(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	job := b.protectedUpgrade(t, protectedAddresses, []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}})
	seenDuringUp := false
	b.compose.onUp = func(int) error {
		b.upAt = b.now
		_, err := os.Stat(b.usersFile())
		seenDuringUp = err == nil
		return nil
	}
	b.deployHealthy(t, job)

	if seenDuringUp {
		t.Fatal("the users file existed before the health was good")
	}
	content, err := os.ReadFile(b.usersFile())
	if err != nil {
		t.Fatalf("users file: %v", err)
	}
	user, hash, _ := strings.Cut(strings.TrimSpace(string(content)), ":")
	if user != routeBasicUser || !htpasswd.IsBcryptHash(hash) || !htpasswd.PasswordMatches(hash, []byte(routePassword)) {
		t.Fatalf("users file %q: one line, the user and the bcrypt hash of the password", content)
	}
	if info, err := os.Lstat(b.usersFile()); err != nil || info.Mode().Perm() != htpasswd.FileMode {
		t.Fatalf("users file mode %v (%v), want 0600", info, err)
	}
	route, _ := b.routeBytes(t)
	if !strings.Contains(route, "/etc/traefik/routes/"+routeUsersFile) {
		t.Fatalf("the route does not name the users file:\n%s", route)
	}
	// Ni l'état de l'agent (le marqueur), ni le dossier du service, ni la
	// route ne gardent le mot de passe.
	for _, root := range []string{b.stateDirPath, b.root} {
		if found := filesHolding(t, root, routePassword); len(found) > 0 {
			t.Fatalf("the password is written in %v", found)
		}
	}
}

// Un redéploiement sans mot de passe garde l'empreinte déjà écrite ; un
// utilisateur que l'ordre ne demande plus sort du fichier ; une adresse qui
// n'en demande plus aucun retire le fichier.
func TestR_D5_21_ARedeploymentWithoutPasswordKeepsTheHashAndDropsTheOthers(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	b.deployHealthy(t, b.protectedUpgrade(t, protectedAddresses, []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}))
	first, err := os.ReadFile(b.usersFile())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.usersFile(), append(first, []byte(routeOtherEntry+"\n")...), 0o600); err != nil {
		t.Fatal(err)
	}

	b.deployHealthy(t, b.protectedUpgrade(t, protectedAddresses, nil))
	if again, _ := os.ReadFile(b.usersFile()); string(again) != string(first) {
		t.Fatalf("users file %q, want the kept line of %s alone %q", again, routeBasicUser, first)
	}

	b.deployHealthy(t, b.protectedUpgrade(t, protectedAddresses, []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword2}}))
	changed, _ := os.ReadFile(b.usersFile())
	_, hash, _ := strings.Cut(strings.TrimSpace(string(changed)), ":")
	if !htpasswd.PasswordMatches(hash, []byte(routePassword2)) {
		t.Fatalf("the new password did not replace the old one: %q", changed)
	}

	open := []agentwire.RouteAddress{{Host: "pp.example.org", Path: "/", Unit: "app", Port: 80, NoIndex: true}}
	b.deployHealthy(t, b.protectedUpgrade(t, open, nil))
	if _, err := os.Lstat(b.usersFile()); !os.IsNotExist(err) {
		t.Fatalf("the users file stayed without a protected address: %v", err)
	}
	if listing := b.routesListing(t); strings.Contains(strings.Join(listing, " "), ".htpasswd") {
		t.Fatalf("routes/ holds %q", listing)
	}
}

// Retirer le service retire sa route et son fichier d'utilisateurs.
func TestR_D5_21_RemovingTheRouteRemovesTheUsersFile(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	b.deployHealthy(t, b.protectedUpgrade(t, protectedAddresses, []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}))
	output := b.tools.settleRoute(context.Background(), b.root, "svc_1", nil, "", nil)
	if _, err := os.Lstat(b.usersFile()); !os.IsNotExist(err) {
		t.Fatalf("users file kept after the route was removed (%v): %v", err, output)
	}
	if _, found := b.routeBytes(t); found {
		t.Fatal("route kept")
	}
}

// L'ordre porte exactement les mots de passe qu'il annonce, pour les
// utilisateurs de ses adresses, et seulement avec une route.
func TestR_D5_21_AnOrderWhosePasswordsDoNotMatchItsAddressesIsRefused(t *testing.T) {
	good := withRoute(routeParams(t), protectedAddresses, mustRenderRoute(t, protectedAddresses))
	good.PasswordsSent = true
	judge := func(params agentwire.DockerParams, secret any) bool {
		t.Helper()
		_, refused := readDockerOrder(judgedOrder{RunID: "run1", Order: agentwire.Order{Params: params, Secret: secret}}, "/srv/workspace", false)
		return refused == nil
	}
	if !judge(good, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}}) {
		t.Fatal("the server's own order is refused")
	}
	withVariables := good
	withVariables.EnvChange = &agentwire.EnvChange{Set: []string{"A"}}
	if !judge(withVariables, agentwire.DockerSecret{Set: map[string]string{"A": "1"}, Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}}) {
		t.Fatal("variables and passwords in one secret are refused")
	}
	unannounced := good
	unannounced.PasswordsSent = false
	noRoute := withRoute(good, nil, "")
	twice := []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}, {User: routeBasicUser, Password: routePassword2}}
	cases := map[string]struct {
		params agentwire.DockerParams
		secret any
	}{
		"utilisateur inconnu":                 {good, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeOtherUser, Password: routePassword}}}},
		"annoncé, absent":                     {good, nil},
		"deux fois le même":                   {good, agentwire.DockerSecret{Passwords: twice}},
		"annoncé, vide":                       {good, agentwire.DockerSecret{}},
		"non annoncé":                         {unannounced, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}}},
		"sans route":                          {noRoute, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}}},
		"retour à la ligne":                   {good, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: "a\nrelecteur:x"}}}},
		"plus long que bcrypt ne lit":         {good, agentwire.DockerSecret{Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: strings.Repeat("a", agentwire.MaxBasicPasswordBytes+1)}}}},
		"des variables non annoncées en plus": {good, agentwire.DockerSecret{Set: map[string]string{"A": "1"}, Passwords: []agentwire.AddressPassword{{User: routeBasicUser, Password: routePassword}}}},
	}
	for name, c := range cases {
		if judge(c.params, c.secret) {
			t.Errorf("%s : accepted", name)
		}
	}
}

// R-D5-9 : une adresse gardée par le SSO de la machine : la route écrite
// porte le forwardAuth, jamais une valeur de l'.env de l'ordre (témoin).
func TestR_D5_9_AnSSOAddressRouteFileHoldsNoEnvValue(t *testing.T) {
	b := newSafetyBench(t)
	b.installProxy(t, routeFixedHost)
	guarded := []agentwire.RouteAddress{{Host: "pp.example.org", Path: "/", Unit: "app", Port: 80, SSO: &agentwire.RouteSSO{Product: shape.SSOAuthelia, Container: "auth-app"}}}
	job := b.routedUpgrade(t, guarded)
	const witness = "temoin-secret-sso-a41c07"
	job.set = map[string]string{"AUTHELIA_SESSION_SECRET": witness}
	job.params.EnvChange = &agentwire.EnvChange{Set: []string{"AUTHELIA_SESSION_SECRET"}}
	b.deployHealthy(t, job)
	route, found := b.routeBytes(t)
	if !found || !strings.Contains(route, "forwardAuth:") {
		t.Fatalf("found %v, the route does not go through the SSO:\n%s", found, route)
	}
	for _, root := range []string{b.routesDir(), b.stateDirPath} {
		if holding := filesHolding(t, root, witness); len(holding) > 0 {
			t.Fatalf("the witness is written in %v", holding)
		}
	}
}

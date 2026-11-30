package agentpolicy

import (
	"strconv"
	"testing"
	"time"
)

// reported est un agent actif qui a rapporté ces droits.
func reported(t *testing.T, text string) AgentStatus {
	t.Helper()
	rights, err := ParseCapabilities(text)
	if err != nil {
		t.Fatal(err)
	}
	return AgentStatus{Active: true, Reported: true, Rights: rights}
}

// X-24 : un agent révoqué n'a aucun droit, même ceux qu'il a rapportés.
func TestFit_ARevokedAgentLacksEveryRight(t *testing.T) {
	status := reported(t, "docker.deploy,backup.receive=/srv/backups")
	status.Active = false
	for _, right := range []string{CapabilityObserve, CapabilityDockerDeploy, CapabilityBackupReceive} {
		if fit := Fit(status, right, "", grantedAt); fit.State != FitMissing {
			t.Errorf("%s: %+v, want missing", right, fit)
		}
	}
}

// X-24 : un agent qui n'a pas encore parlé est inconnu ; ce que son jeton
// demandait n'y change rien.
func TestFit_AnAgentThatHasNotSpokenIsUnknown(t *testing.T) {
	status := AgentStatus{Active: true}
	if fit := Fit(status, CapabilityDockerDeploy, "", grantedAt); fit.State != FitUnknown {
		t.Fatalf("%+v, want unknown", fit)
	}
}

// X-24 : un droit porté que le compte de l'agent ne peut pas exercer est
// inexerçable, avec la raison rapportée ; un autre droit reste permis.
func TestFit_ARightHeldButNotExercisableIsUnavailable(t *testing.T) {
	status := reported(t, "docker.deploy,agent.update")
	status.Unavailable = map[string]string{CapabilityDockerDeploy: "docker_denied"}
	if fit := Fit(status, CapabilityDockerDeploy, "", grantedAt); fit.State != FitUnavailable || fit.Reason != "docker_denied" {
		t.Fatalf("%+v, want unavailable docker_denied", fit)
	}
	if fit := Fit(status, CapabilityAgentUpdate, "", grantedAt); fit.State != FitOK || fit.Reason != "" {
		t.Fatalf("%+v, want ok", fit)
	}
}

// La valeur se juge par la portée du droit : un chemin sous celui du droit,
// un producteur nommé ; hors de la portée, le droit manque.
func TestFit_TheValueMustBeCoveredByTheRight(t *testing.T) {
	status := reported(t, "backup.receive=/srv/backups,backup.produce=proxmox-vzdump")
	cases := []struct {
		right, value string
		want         FitState
	}{
		{CapabilityBackupReceive, "/srv/backups/nuit", FitOK},
		{CapabilityBackupReceive, "/srv/backups2", FitMissing},
		{CapabilityBackupReceive, "/srv/backups/../etc", FitMissing},
		{CapabilityBackupProduce, ProducerProxmoxVzdump, FitOK},
		{CapabilityBackupProduce, "pg-dump", FitMissing},
		{CapabilityFilesWrite, "/srv/backups", FitMissing},
	}
	for _, c := range cases {
		if fit := Fit(status, c.right, c.value, grantedAt); fit.State != c.want {
			t.Errorf("%s=%s: %+v, want %s", c.right, c.value, fit, c.want)
		}
	}
}

// Le seul juge du droit lit son échéance : un droit qui tombe avant at
// manque, à l'écran comme à l'envoi (R-A3-5, ARB-19 N-1).
func TestFit_ARightThatLapsesBeforeAtIsMissing(t *testing.T) {
	status := AgentStatus{
		Active: true, Reported: true,
		Rights: []Capability{{Name: CapabilityObserve}, {Name: CapabilityDockerDeploy}},
		Until:  map[string]time.Time{CapabilityDockerDeploy: grantedAt},
	}
	if fit := Fit(status, CapabilityDockerDeploy, "", grantedAt); fit.State != FitOK {
		t.Fatalf("held until at: %+v", fit)
	}
	if fit := Fit(status, CapabilityDockerDeploy, "", grantedAt.Add(time.Second)); fit.State != FitMissing {
		t.Fatalf("lapsed before at: %+v", fit)
	}
	if fit := Fit(status, CapabilityObserve, "", grantedAt.Add(time.Hour)); fit.State != FitOK {
		t.Fatalf("a right without expiry lapsed: %+v", fit)
	}
}

// La valeur suit la grammaire du droit (fiche A3 §5) : un compte s'égale, un
// nombre de pairs se plafonne, un droit sans valeur refuse toute valeur.
func TestFit_TheValueFollowsTheGrammarOfTheRight(t *testing.T) {
	status := AgentStatus{
		Active: true, Reported: true,
		Rights: []Capability{
			{Name: CapabilityObserve},
			{Name: CapabilityDockerDeploy},
			{Name: CapabilityTerminalHost, Paths: []string{"root"}},
			{Name: CapabilityNetworkPrivate, Paths: []string{"4"}},
			{Name: CapabilityBackupReceive, Paths: []string{"/srv/backups"}},
			{Name: CapabilityBackupProduce, Paths: []string{ProducerProxmoxVzdump}},
		},
	}
	cases := []struct {
		right, value string
		want         FitState
	}{
		{CapabilityTerminalHost, "root", FitOK},
		{CapabilityTerminalHost, "alice", FitMissing},
		{CapabilityNetworkPrivate, "1", FitOK},
		{CapabilityNetworkPrivate, "4", FitOK},
		{CapabilityNetworkPrivate, "2", FitOK},
		{CapabilityNetworkPrivate, "3", FitOK},
		{CapabilityNetworkPrivate, "5", FitMissing},
		{CapabilityNetworkPrivate, "04", FitMissing},
		{CapabilityNetworkPrivate, "0", FitMissing},
		{CapabilityNetworkPrivate, "-1", FitMissing},
		{CapabilityNetworkPrivate, "many", FitMissing},
		{CapabilityDockerDeploy, "", FitOK},
		{CapabilityDockerDeploy, "/srv", FitMissing},
		{CapabilityBackupReceive, "/srv/backups/nuit", FitOK},
		{CapabilityBackupReceive, "/srv/backups2", FitMissing},
		{CapabilityBackupProduce, ProducerProxmoxVzdump, FitOK},
		{CapabilityBackupProduce, "pg-dump", FitMissing},
		{"no.such.right", "x", FitMissing},
	}
	for _, c := range cases {
		if fit := Fit(status, c.right, c.value, grantedAt); fit.State != c.want {
			t.Errorf("%s=%s: %+v, want %s", c.right, c.value, fit, c.want)
		}
	}
}

// La borne de normalizePeers vaut aussi pour la valeur demandée : un droit
// tenu au-delà (écrit à la main) ne couvre pas un nombre qu'aucun droit
// valide ne porterait.
func TestFit_PeersBeyondTheBoundAreNotCovered(t *testing.T) {
	status := AgentStatus{
		Active: true, Reported: true,
		Rights: []Capability{{Name: CapabilityNetworkPrivate, Paths: []string{"1000"}}},
	}
	beyond := strconv.Itoa(maxPrivatePeers + 1)
	if fit := Fit(status, CapabilityNetworkPrivate, beyond, grantedAt); fit.State != FitMissing {
		t.Fatalf("%s peers covered: %+v", beyond, fit)
	}
}

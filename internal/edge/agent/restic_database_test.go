package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// databaseDir est le dossier que l'agent sauvegarde : « database-backups »
// sous son dossier d'état (brand.AgentDatabaseBackupsDir en production, où le
// dossier d'état est brand.AgentStateDir).
func databaseDir(b *resticBench) string {
	return filepath.Join(b.stateDir.Name(), brand.AgentDatabaseBackupsName)
}

// holdDatabaseRights passe l'agent à la politique et lui donne ce que setup pose
// sur la machine Kagu quel que soit le jeu : restic.database et backup.receive
// sur le dossier des sauvegardes de la base ; plus ce que dit held (un jeu).
func (b *resticBench) holdDatabaseRights(t *testing.T, held ...agentpolicy.Capability) {
	t.Helper()
	b.holdRights(t, append([]agentpolicy.Capability{
		{Name: agentpolicy.CapabilityResticDatabase},
		{Name: agentpolicy.CapabilityBackupReceive, Paths: []string{databaseDir(b)}},
	}, held...)...)
}

// holdRights passe l'agent à la politique et y pose ces droits : restic.database
// ne se lit que là (R-A3-10).
func (b *resticBench) holdRights(t *testing.T, rights ...agentpolicy.Capability) {
	t.Helper()
	migrated := migrate(t, b.orderBench)
	migrated.opts.System = newRecordingSystem()
	if _, err := GrantRights(migrated.opts, rights, agentpolicy.Term{Permanent: true}, accept); err != nil {
		t.Fatal(err)
	}
}

func databaseBackupOrder() externalOrder {
	return externalOrder{kind: agentwire.KindResticBackup, params: agentwire.ResticBackupParams{
		Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeDatabase,
	}}
}

func (b *resticBench) putReceivedArchive(t *testing.T, name string) {
	t.Helper()
	dir := databaseDir(b)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("archive age de la nuit"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// resticBackupCalls rend les appels `restic backup` faits jusqu'ici.
func (b *resticBench) resticBackupCalls() []fakeCall {
	return slices.DeleteFunc(b.restic.callsMade(), func(call fakeCall) bool { return !slices.Contains(call.args, "backup") })
}

// R-SAUV-2, R-E3-2 : l'agent de la machine Kagu sauvegarde SON dossier des
// archives de la base, vers le dépôt externe, au seul droit restic.database :
// sous « Observer » comme sous « Gérer » ; le chemin est le sien, il ne vient
// d'aucun paramètre.
func TestR_SAUV_2_TheAgentBacksUpItsOwnDatabaseFolderOnObserveAndOnManage(t *testing.T) {
	for name, held := range map[string][]agentpolicy.Capability{
		"observe": nil,
		"manage":  {{Name: agentpolicy.CapabilityResticProduce}, {Name: agentpolicy.CapabilityResticDocker}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newResticBench(t)
			b.holdDatabaseRights(t, held...)
			b.putReceivedArchive(t, agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)))
			expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
			expectResult(t, b.play(t, databaseBackupOrder()), agentwire.ActionSucceeded, "")

			calls := b.resticBackupCalls()
			if len(calls) != 1 {
				t.Fatalf("%d appel(s) à restic backup, il en faut un", len(calls))
			}
			if !slices.Contains(calls[0].args, databaseDir(b)) {
				t.Errorf("restic ne sauvegarde pas le dossier des archives %s : %v", databaseDir(b), calls[0].args)
			}
			if strings.Contains(strings.Join(calls[0].args, " "), b.root) {
				t.Errorf("restic touche la racine des services %s : %v", b.root, calls[0].args)
			}
		})
	}
}

// R-SAUV-2 : sous « Observer », seul le dossier de la base part : une
// sauvegarde de service vers le même dépôt est refusée, restic.produce manque.
func TestR_SAUV_2_OnObserveAServiceBackupIsRefusedAndTheDatabaseOneIsNot(t *testing.T) {
	b := newResticBench(t)
	b.holdDatabaseRights(t)
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	service := externalOrder{kind: agentwire.KindResticBackup, params: agentwire.ResticBackupParams{
		Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeService, Service: "ghost",
	}}
	expectResult(t, b.play(t, service), agentwire.ActionRefused, agentwire.RightMissing(agentpolicy.CapabilityResticProduce))
	if calls := b.resticBackupCalls(); len(calls) != 0 {
		t.Errorf("restic a sauvegardé un service sous « Observer » : %v", calls)
	}
}

// R-E3-15, R-SAUV-2 : sous « Observer » avec restic.database seul (sans
// restic.produce), le juge de l'agent accepte le témoin et l'essai du voisin
// du dépôt externe ; le même banc refuse encore la sauvegarde de service.
func TestR_E3_15_OnObserveWithTheDatabaseRightAloneTheWitnessAndTheNeighbourAreAccepted(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning = true
	s3.plant(neighbourPath + "/kagu-witness-0123456789abcdef")
	b := newResticBench(t)
	b.holdDatabaseRights(t)
	params := externalParams()
	params.Endpoint, params.Bucket = s3.endpoint(), s3.bucket
	expectResult(t, b.play(t, externalOrder{kind: agentwire.KindResticExternalProvision, params: params, secret: externalSecret()}),
		agentwire.ActionSucceeded, "")

	expectResult(t, b.play(t, witnessOrder()), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, neighbourOrder(neighbourPath)), agentwire.ActionSucceeded, "")

	service := externalOrder{kind: agentwire.KindResticBackup, params: agentwire.ResticBackupParams{
		Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeService, Service: "ghost",
	}}
	expectResult(t, b.play(t, service), agentwire.ActionRefused, agentwire.RightMissing(agentpolicy.CapabilityResticProduce))
}

// R-SAUV-2 : sans restic.database ni restic.produce, rien ne part ; le refus
// nomme le droit étroit.
func TestR_SAUV_2_WithoutTheDatabaseRightTheFolderIsNotBackedUp(t *testing.T) {
	b := newResticBench(t)
	b.putReceivedArchive(t, agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)))
	expectResult(t, b.play(t, databaseBackupOrder()), agentwire.ActionRefused, agentwire.RightMissing(agentpolicy.CapabilityResticDatabase))
	if calls := b.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic a été lancé sans le droit : %v", calls)
	}
}

// R-SAUV-2 : restic.database sans backup.receive sur le dossier (une machine
// qui n'est pas celle de la base) : l'agent refuse, il n'a pas ce dossier à lui.
func TestR_SAUV_2_TheFolderMustBeTheOneOfItsReceiveRight(t *testing.T) {
	b := newResticBench(t)
	b.holdRights(t, agentpolicy.Capability{Name: agentpolicy.CapabilityResticDatabase},
		agentpolicy.Capability{Name: agentpolicy.CapabilityBackupReceive, Paths: []string{"/srv/other-backups"}})
	b.putReceivedArchive(t, agentwire.BackupFileName(agentwire.DatabaseSubject, time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)))
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, databaseBackupOrder()), agentwire.ActionRefused, agentwire.RightMissing(agentpolicy.CapabilityBackupReceive))
	if calls := b.resticBackupCalls(); len(calls) != 0 {
		t.Errorf("restic a été lancé : %v", calls)
	}
}

// Négatif de sécurité : un ordre de la portée database qui nomme un dossier,
// un volume ou une base est refusé AVANT restic ; le serveur ne dirige pas ce
// que l'agent lit.
func TestR_SAUV_2_AnOrderNamingAFolderIsRefusedBeforeRestic(t *testing.T) {
	b := newResticBench(t)
	b.holdDatabaseRights(t, agentpolicy.Capability{Name: agentpolicy.CapabilityResticDocker})
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	before := len(b.restic.callsMade())
	for name, params := range map[string]agentwire.ResticBackupParams{
		"un dossier de service": {Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeDatabase, Service: "ghost"},
		"un chemin remonté":     {Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeDatabase, Service: "../.."},
		"un volume":             {Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeDatabase, Volumes: []string{"data"}},
		"le relais forcé":       {Target: agentwire.ExternalRepoFor(externalDestination), Scope: agentwire.ResticScopeDatabase, ForceRelay: true},
	} {
		expectResult(t, b.play(t, externalOrder{kind: agentwire.KindResticBackup, params: params}), agentwire.ActionFailed, agentwire.ReasonBadOrder)
		if got := len(b.restic.callsMade()); got != before {
			t.Errorf("%s : restic a été lancé", name)
		}
	}
}

// Négatif : le dossier de l'agent est un lien posé par quelqu'un d'autre vers
// /etc ; la sauvegarde ne le suit pas (même jugement que serviceDir pour un
// dossier de service).
func TestR_SAUV_2_ADatabaseFolderThatIsALinkIsNotFollowed(t *testing.T) {
	b := newResticBench(t)
	b.holdDatabaseRights(t)
	expectResult(t, b.play(t, externalProvisionOrder(t)), agentwire.ActionSucceeded, "")
	outside := t.TempDir()
	if err := os.Symlink(outside, databaseDir(b)); err != nil {
		t.Fatal(err)
	}
	if result := finalOf(t, b.play(t, databaseBackupOrder())); result.State == agentwire.ActionSucceeded {
		t.Error("la sauvegarde a suivi un lien hors du dossier d'état")
	}
	if calls := b.resticBackupCalls(); len(calls) != 0 {
		t.Errorf("restic a lu au-delà du lien : %v", calls)
	}
}

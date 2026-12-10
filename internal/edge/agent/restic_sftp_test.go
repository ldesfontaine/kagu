package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess"
	"github.com/ldesfontaine/kagu/internal/kit/sftpaccess/sftptest"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que l'agent source fait d'une destination SFTP, sur le banc `resticBench`
// (faux restic) et un serveur SFTP de test à comptes enfermés : la clé SSH est
// tirée ici et seule la publique sort ; l'hôte est épinglé au premier test et
// vérifié ensuite ; le compte d'une machine ne voit pas le dossier d'une autre.

const (
	sftpSourcePath    = "kagu/vps-0a1b2c3d" // externalParams().RepoPath
	sftpNeighbourPath = "kagu/nas-1a2b3c4d"
	sftpAccount       = "compte-vps"
)

type sftpRig struct {
	*resticBench
	server *sftptest.Server
	// Les dossiers racines enfermant le compte de la source et celui de son voisin.
	jailSource, jailNeighbour string
}

func newSFTPRig(t *testing.T) *sftpRig {
	t.Helper()
	rig := &sftpRig{resticBench: newResticBench(t, "restic.produce"), server: sftptest.Start(t)}
	root := t.TempDir()
	rig.jailSource, rig.jailNeighbour = filepath.Join(root, "vps"), filepath.Join(root, "nas")
	for _, dir := range []string{filepath.Join(rig.jailSource, sftpSourcePath), filepath.Join(rig.jailNeighbour, sftpNeighbourPath)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return rig
}

func (r *sftpRig) provisionOrder(hostKeyFP string) externalOrder {
	return externalOrder{
		kind: agentwire.KindResticExternalProvision,
		params: agentwire.ResticExternalProvisionParams{
			DestinationID: externalDestination, Kind: agentwire.ExternalKindSFTP, Endpoint: r.server.Addr,
			RepoPath: sftpSourcePath, SFTPUser: sftpAccount, HostKeyFP: hostKeyFP,
		},
		secret: agentwire.ResticExternalProvisionSecret{RepoPassword: witnessRepoSecret},
	}
}

func (r *sftpRig) stateFile(name string) string {
	return filepath.Join(r.runner.restic.source.stateDir.Name(), resticDir, externalDir, externalDestination, name)
}

// provisionedRig : la clé publique de la source est posée chez le fournisseur
// et la mise à disposition a réussi ; rend l'empreinte épinglée.
func provisionedRig(t *testing.T, jailed bool) (*sftpRig, string) {
	t.Helper()
	return provisionedRigWith(t, func(rig *sftpRig, publicKey string) {
		jail := rig.jailSource
		if !jailed {
			jail = filepath.Dir(rig.jailSource)
		}
		rig.server.AddAccount(t, sftpAccount, publicKey, jail)
	})
}

// provisionedRigWith pose le compte comme addAccount le décide.
func provisionedRigWith(t *testing.T, addAccount func(rig *sftpRig, publicKey string)) (*sftpRig, string) {
	t.Helper()
	rig := newSFTPRig(t)
	first := expectResult(t, rig.play(t, rig.provisionOrder("")), agentwire.ActionFailed, agentwire.ReasonSFTPKeyRefused)
	addAccount(rig, first.SFTP.PublicKey)
	expectResult(t, rig.play(t, rig.provisionOrder(first.SFTP.HostKeyFP)), agentwire.ActionSucceeded, "")
	return rig, first.SFTP.HostKeyFP
}

var pemBody = regexp.MustCompile(`-----BEGIN [A-Z ]+-----\n|\n-----END [A-Z ]+-----\n?`)

// R-E3-14 : la clé SSH est tirée sur la source et ne la quitte pas. Le premier
// test, que le fournisseur refuse faute de clé posée, rapporte quand même la
// clé publique et l'empreinte de l'hôte ; le suivant reprend la même clé.
// Dans les résultats, le journal et ce que restic reçoit, la clé privée n'est
// nulle part ; dans l'état, elle est un fichier 0600.
func TestR_E3_14_TheSourceDrawsItsOwnSSHKeyAndOnlyThePublicOneComesOut(t *testing.T) {
	rig := newSFTPRig(t)
	first := expectResult(t, rig.play(t, rig.provisionOrder("")), agentwire.ActionFailed, agentwire.ReasonSFTPKeyRefused)
	if first.SFTP == nil || first.SFTP.Validate() != nil || first.SFTP.HostKeyFP != sftpaccess.Fingerprint(rig.server.HostKey()) {
		t.Fatalf("rapport de la clé publique et de l'hôte : %+v", first.SFTP)
	}
	if calls := rig.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic a été lancé %d fois avant que le fournisseur accepte la clé", len(calls))
	}
	if _, err := os.Stat(rig.stateFile(externalStateFile)); err == nil {
		t.Error("l'état de la destination s'écrit en dernier : sans clé acceptée, elle n'est pas mise à disposition")
	}

	rig.server.AddAccount(t, sftpAccount, first.SFTP.PublicKey, rig.jailSource)
	second := expectResult(t, rig.play(t, rig.provisionOrder(first.SFTP.HostKeyFP)), agentwire.ActionSucceeded, "")
	if second.SFTP == nil || *second.SFTP != *first.SFTP {
		t.Errorf("la clé tirée au premier test n'est pas reprise : %+v puis %+v", first.SFTP, second.SFTP)
	}

	private, err := os.ReadFile(rig.stateFile(externalSSHKeyFile)) // #nosec G304 -- l'état du banc.
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{externalSSHKeyFile, externalKnownHostsFile, externalStateFile, externalRepoPasswordFile} {
		info, err := os.Stat(rig.stateFile(name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s : %v %v, il faut un fichier 0600", name, info, err)
		}
	}
	body := strings.TrimSpace(pemBody.ReplaceAllString(string(private), ""))
	if len(body) < 100 {
		t.Fatalf("la clé privée n'a pas la forme attendue : %q", body)
	}
	secretPart := strings.ReplaceAll(body, "\n", "")[60:100]
	encoded, err := json.Marshal([]any{first, second})
	if err != nil {
		t.Fatal(err)
	}
	outputs := []string{string(encoded), rig.logs.String()}
	for _, call := range rig.restic.callsMade() {
		outputs = append(outputs, strings.Join(call.args, " "))
		for name, value := range call.env {
			outputs = append(outputs, name+"="+value)
		}
	}
	for _, text := range outputs {
		if strings.Contains(strings.ReplaceAll(text, "\n", ""), secretPart) || strings.Contains(text, "PRIVATE KEY") {
			t.Errorf("la clé privée est sortie de l'agent : %.200s", text)
		}
	}
}

// R-E3-14 : restic ne joint le serveur que par la clé de la machine et l'hôte
// épinglé ; son dépôt est « sftp://compte@hôte:port/<dépôt de la machine> ».
func TestR_E3_14_ResticReachesTheServerOnlyWithTheMachineKeyAndThePinnedHost(t *testing.T) {
	rig, _ := provisionedRig(t, true)
	calls := rig.restic.callsMade()
	if len(calls) < 2 || !slices.Contains(calls[0].args, "init") {
		t.Fatalf("la mise à disposition commence par restic init : %+v", calls)
	}
	wantRepository := "sftp://" + sftpAccount + "@" + rig.server.Addr + "/" + sftpSourcePath
	for _, call := range calls {
		if call.env["RESTIC_REPOSITORY"] != wantRepository {
			t.Errorf("dépôt %q, il faut %q", call.env["RESTIC_REPOSITORY"], wantRepository)
		}
		for name := range call.env {
			if strings.HasPrefix(name, "AWS_") {
				t.Errorf("la variable %s : une destination SFTP n'a aucune clé S3", name)
			}
			if !isAllowedResticVariable(name) {
				t.Errorf("la variable %s n'est pas de l'environnement d'un restic externe", name)
			}
		}
		options := ""
		if index := slices.Index(call.args, "-o"); index >= 0 && index+1 < len(call.args) {
			options = call.args[index+1]
		}
		for _, want := range []string{
			"sftp.args=", "-i " + rig.stateFile(externalSSHKeyFile), "UserKnownHostsFile=" + rig.stateFile(externalKnownHostsFile),
			"StrictHostKeyChecking=yes", "GlobalKnownHostsFile=/dev/null", "IdentitiesOnly=yes", "PasswordAuthentication=no", "BatchMode=yes",
		} {
			if !strings.Contains(options, want) {
				t.Errorf("les options de ssh n'ont pas %q : %q", want, options)
			}
		}
		if strings.Contains(strings.Join(call.args, " "), witnessRepoSecret) {
			t.Error("le mot de passe du dépôt est dans un argument de restic")
		}
	}
	known, err := os.ReadFile(rig.stateFile(externalKnownHostsFile)) // #nosec G304 -- l'état du banc.
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := sftpaccess.ParseKnownHosts(known)
	if err != nil || sftpaccess.Fingerprint(pinned) != sftpaccess.Fingerprint(rig.server.HostKey()) {
		t.Errorf("known_hosts n'épingle pas la clé de l'hôte vu : %v", err)
	}
}

// R-E3-14 : un hôte qui change de clé est refusé avant tout envoi : la mise à
// disposition, l'essai du voisin. known_hosts n'est pas réécrit, aucun rapport
// de clé ne part.
func TestR_E3_14_AHostThatChangesItsKeyIsRefusedBeforeAnythingIsSent(t *testing.T) {
	rig, pinned := provisionedRig(t, true)
	before, err := os.ReadFile(rig.stateFile(externalKnownHostsFile)) // #nosec G304 -- l'état du banc.
	if err != nil {
		t.Fatal(err)
	}
	calls := len(rig.restic.callsMade())
	rig.server.RotateHostKey(t)

	provision := expectResult(t, rig.play(t, rig.provisionOrder(pinned)), agentwire.ActionFailed, agentwire.ReasonSFTPHostKeyChanged)
	if provision.SFTP != nil {
		t.Errorf("un hôte refusé rapporte tout de même une empreinte : %+v", provision.SFTP)
	}
	neighbour := expectResult(t, rig.play(t, neighbourOrder(sftpNeighbourPath)), agentwire.ActionFailed, agentwire.ReasonSFTPHostKeyChanged)
	if neighbour.Neighbour != nil {
		t.Errorf("l'essai du voisin conclut chez un hôte qui n'est pas celui épinglé : %+v", neighbour.Neighbour)
	}
	after, err := os.ReadFile(rig.stateFile(externalKnownHostsFile)) // #nosec G304 -- l'état du banc.
	if err != nil || string(after) != string(before) {
		t.Errorf("known_hosts a été réécrit après un changement de clé : %v", err)
	}
	if got := len(rig.restic.callsMade()); got != calls {
		t.Errorf("restic lancé %d fois de plus chez un hôte refusé", got-calls)
	}
}

// R-E3-14 : le compte d'une machine est enfermé dans son dossier : avec lui, le
// dossier d'une autre est hors d'atteinte (« refused »). Un fournisseur qui
// ouvrirait le dossier des autres est vu (« listed »).
func TestR_E3_14_WithTheAccountOfOneMachineTheFolderOfAnotherIsOutOfReach(t *testing.T) {
	jailed, _ := provisionedRig(t, true)
	result := expectResult(t, jailed.play(t, neighbourOrder(sftpNeighbourPath)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != agentwire.NeighbourRefused {
		t.Errorf("compte enfermé : issue %q, il faut refused", got)
	}

	shared, _ := provisionedRig(t, false)
	// Le compte a pour racine celle des deux dossiers : il voit celui de l'autre.
	result = expectResult(t, shared.play(t, neighbourOrder("nas/"+sftpNeighbourPath)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != agentwire.NeighbourListed {
		t.Errorf("compte non enfermé : issue %q, il faut listed", got)
	}
}

// R-E3-14, R-SAUV-9 : échec fermé. Un compte Unix ordinaire (dossier personnel,
// pas d'enfermement prouvé) ne voit pas le chemin de l'autre machine sous sa
// racine : ce « inconnu » n'est pas un refus, l'issue est « inconclusive ».
func TestR_E3_14_AnAccountNotProvenConfinedNeverConcludesThatTheNeighbourIsRefused(t *testing.T) {
	rig, _ := provisionedRigWith(t, func(rig *sftpRig, publicKey string) {
		rig.server.AddUnconfinedAccount(t, sftpAccount, publicKey, rig.jailSource, "/home/"+sftpAccount)
	})
	result := expectResult(t, rig.play(t, neighbourOrder(sftpNeighbourPath)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != agentwire.NeighbourInconclusive {
		t.Errorf("compte non enfermé : issue %q, il faut inconclusive", got)
	}
}

// R-E3-14 : chez SFTP, jamais d'objet témoin (rien n'y est verrouillé) : l'ordre
// est refusé sans toucher le serveur ; le voisin refuse son propre dépôt.
func TestR_E3_14_AnSFTPDestinationHasNoWitnessAndTheNeighbourIsNeverItself(t *testing.T) {
	rig, _ := provisionedRig(t, true)
	witness := finalOf(t, rig.play(t, witnessOrder()))
	if witness.State == agentwire.ActionSucceeded || witness.Witness != nil {
		t.Errorf("l'objet témoin chez SFTP : %+v", witness)
	}
	expectResult(t, rig.play(t, neighbourOrder(sftpSourcePath)), agentwire.ActionFailed, agentwire.ReasonBadOrder)
}

// R-E3-14 : l'ordre de mise à disposition d'un compte SFTP refuse ce qui n'est
// pas à lui : une clé S3 dans son secret, un seau dans ses paramètres.
func TestR_E3_14_AnSFTPProvisionOrderRefusesS3Fields(t *testing.T) {
	rig := newSFTPRig(t)
	withKeys := rig.provisionOrder("")
	withKeys.secret = agentwire.ResticExternalProvisionSecret{AccessKey: witnessAccessKey, SecretKey: witnessSecretKey, RepoPassword: witnessRepoSecret}
	expectResult(t, rig.play(t, withKeys), agentwire.ActionFailed, agentwire.ReasonBadOrder)

	withBucket := rig.provisionOrder("")
	params := withBucket.params.(agentwire.ResticExternalProvisionParams)
	params.Bucket = "kagu-bucket"
	withBucket.params = params
	expectResult(t, rig.play(t, withBucket), agentwire.ActionFailed, agentwire.ReasonBadOrder)
	if calls := rig.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic lancé %d fois pour un ordre refusé", len(calls))
	}
}

// R-E3-14 : restic joint les arguments de ssh par des espaces ; un dossier
// d'état qui en contient un est refusé avant que la clé soit tirée.
func TestR_E3_14_SFTPProvisionRefusesAStateDirWithASpace(t *testing.T) {
	rig := newSFTPRig(t)
	spaced := filepath.Join(t.TempDir(), "etat avec espace")
	if err := os.MkdirAll(filepath.Join(spaced, resticDir), 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(spaced)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	rig.runner.restic.source.stateDir = root

	expectResult(t, rig.play(t, rig.provisionOrder("")), agentwire.ActionFailed, agentwire.ReasonPathUnwritable)
	if _, err := os.Stat(rig.stateFile(externalSSHKeyFile)); err == nil {
		t.Error("une clé SSH a été tirée dans un dossier que ssh ne saurait pas lire")
	}
	if calls := rig.restic.callsMade(); len(calls) != 0 {
		t.Errorf("restic lancé %d fois", len(calls))
	}
}

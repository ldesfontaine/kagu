package agent

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Ce que l'agent source fait de l'objet témoin (R-E3-15) et du préfixe voisin
// (R-E3-14), joué sur un S3 minimal (restic_external_fakes3_test.go). Les
// critères 13 et 14 avec le vrai MinIO sont dans
// restic_external_witness_minio_test.go.
//
// Piège, qui dicte tout le fichier : l'essai se fait avec les identifiants
// d'UNE SOURCE (ceux que sa mise à disposition a laissés dans son état 0600),
// jamais avec ceux d'administration du seau. Avec ceux-là, le seau dirait
// « non verrouillé » à tort (l'administrateur efface tout), ou « verrouillé »
// pour un autre compte. Le fake S3 connaît l'administrateur : s'il voit sa clé
// passer, le test échoue.

const (
	adminAccessKey = "AKIAADMIN0T0907ADMINKEY"            // gitleaks:allow -- faux secret de test
	adminSecretKey = "admin-secret-key-0t0907-bucketwide" // gitleaks:allow -- faux secret de test

	sourcePath    = "kagu/vps-0a1b2c3d" // externalParams().RepoPath
	neighbourPath = "kagu/nas-1a2b3c4d"
)

var witnessKeyShape = regexp.MustCompile(`^` + regexp.QuoteMeta(sourcePath+"/"+witnessPrefix) + `[0-9a-f]{16,}$`)

// witnessBench provisionne la source sur le faux S3 avec les identifiants
// témoins de la source ; l'administrateur et le voisin existent chez le
// fournisseur.
func witnessBench(t *testing.T, s3 *fakeS3) *resticBench {
	t.Helper()
	b := newResticBench(t, "restic.produce")
	params := externalParams()
	params.Endpoint, params.Bucket = s3.endpoint(), s3.bucket
	expectResult(t, b.play(t, externalOrder{kind: agentwire.KindResticExternalProvision, params: params, secret: externalSecret()}),
		agentwire.ActionSucceeded, "")
	return b
}

func ownPrefixOnly() map[string]string {
	return map[string]string{witnessAccessKey: sourcePath, adminAccessKey: "", "AKIANEIGHBOUR0T0907": neighbourPath}
}

// R-E3-15 : l'objet témoin est écrit sous le préfixe de la source, effacé,
// ses versions listées, la version qui demeure relue, puis son effacement
// tenté. Refusé : version_protected. L'ordre des cinq gestes est celui de la
// fiche (ARB-67).
func TestR_E3_15_TheWitnessIsWrittenDeletedListedAndItsVersionTried(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning, s3.denyVersionDelete = true, true
	b := witnessBench(t, s3)

	result := expectResult(t, b.play(t, witnessOrder()), agentwire.ActionSucceeded, "")
	if got := witnessOutcomeOf(t, result); got != "version_protected" {
		t.Fatalf("issue %q, il faut version_protected (effacement de version refusé)", got)
	}
	var steps []string
	for _, request := range s3.seen() {
		if request.listing == "" && request.key == "" {
			continue
		}
		switch {
		case request.method == "PUT":
			steps = append(steps, "put")
		case request.method == "DELETE" && request.versionID == "":
			steps = append(steps, "delete")
		case request.listing == "versions":
			steps = append(steps, "versions")
		case request.method == "HEAD":
			steps = append(steps, "head-version")
		case request.method == "DELETE":
			steps = append(steps, "delete-version")
		}
	}
	// Les gestes du témoin viennent après ceux de la mise à disposition (que
	// restic joue, pas ce faux S3) : la suite entière est celle-ci.
	if strings.Join(steps, " ") != "put delete versions head-version delete-version" {
		t.Errorf("gestes %v, il faut put, delete, versions, head-version, delete-version", steps)
	}
}

// R-E3-15 : le témoin ne touche QUE `<préfixe de la source>/kagu-witness-<aléa>`,
// jamais un autre objet (un témoin qui effacerait une sauvegarde serait pire
// que le mal qu'il cherche), et l'aléa change à chaque essai.
func TestR_E3_15_TheWitnessTouchesOnlyItsOwnRandomObject(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning = true
	s3.plant(sourcePath + "/config") // une vraie donnée de la source, à ne pas toucher
	b := witnessBench(t, s3)

	keys := map[string]bool{}
	for range 2 {
		expectResult(t, b.play(t, witnessOrder()), agentwire.ActionSucceeded, "")
	}
	for _, request := range s3.seen() {
		if request.method == "GET" {
			if !strings.HasPrefix(request.prefix, sourcePath+"/"+witnessPrefix) && request.prefix != sourcePath+"/" {
				t.Errorf("liste du préfixe %q : le témoin ne lit que le sien", request.prefix)
			}
			continue
		}
		if !witnessKeyShape.MatchString(request.key) {
			t.Errorf("%s %q : le témoin touche autre chose que kagu-witness-<aléa> sous son préfixe", request.method, request.key)
		}
		keys[request.key] = true
	}
	if len(keys) < 2 {
		t.Errorf("%d clé(s) de témoin sur deux essais : l'aléa ne change pas", len(keys))
	}
	if len(s3.objects[sourcePath+"/config"]) != 1 {
		t.Error("une donnée de la source a été touchée par le témoin")
	}
}

// R-E3-15 : les issues, une par ce qui a manqué (« non verrouillée, avec ce
// qui a manqué »). Jamais version_protected hors d'un 403 : un 500 ou un
// réseau coupé ne prouve rien.
func TestR_E3_15_EachWayTheLockCanBeMissingHasItsOwnOutcome(t *testing.T) {
	for name, tested := range map[string]struct {
		configure func(*fakeS3)
		outcome   string
	}{
		"versions actives, version effaçable": {func(s *fakeS3) { s.versioning = true }, "version_deletable"},
		"seau sans versions":                  {func(s *fakeS3) {}, "versions_off"},
		"versions illisibles":                 {func(s *fakeS3) { s.versioning, s.denyVersionList = true, true }, "versions_unreadable"},
		"écriture refusée":                    {func(s *fakeS3) { s.denyPut = true }, "write_refused"},
		"effacement de version en 500":        {func(s *fakeS3) { s.versioning, s.breakVersionDelete = true, true }, "inconclusive"},
		"version relue refusée":               {func(s *fakeS3) { s.versioning, s.denyVersionRead = true, true }, "versions_unreadable"},
		// Un 403 qui suivrait une relecture ratée (une signature fausse avec
		// versionId le rendrait aussi) n'est pas un verrou (ARB-67).
		"relecture ratée, effacement refusé": {func(s *fakeS3) {
			s.versioning, s.breakVersionRead, s.denyVersionDelete = true, true, true
		}, "inconclusive"},
	} {
		t.Run(name, func(t *testing.T) {
			s3 := newFakeS3(t, ownPrefixOnly())
			tested.configure(s3)
			b := witnessBench(t, s3)
			result := finalOf(t, b.play(t, witnessOrder()))
			if got := witnessOutcomeOf(t, result); got != tested.outcome {
				t.Errorf("issue %q, il faut %q (résultat %+v)", got, tested.outcome, result)
			}
		})
	}
}

// R-E3-15 : un fournisseur injoignable n'est pas un verrou. Le serveur ferme
// avant de répondre : l'issue est « inconclusive », jamais version_protected.
func TestR_E3_15_AnUnreachableProviderIsNeverALockedStorage(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	b := witnessBench(t, s3)
	s3.server.Close()
	result := finalOf(t, b.play(t, witnessOrder()))
	if got := witnessOutcomeOf(t, result); got == "version_protected" {
		t.Error("un fournisseur éteint est dit verrouillé")
	}
}

// PIÈGE (R-E3-15, R-E3-14) : l'essai se fait avec les identifiants de la
// source. Chaque requête porte la clé d'accès de la source ; celle de
// l'administrateur du seau n'est jamais vue, ni celle d'une autre machine.
func TestR_E3_15_TheWitnessIsPlayedWithTheSourceCredentialsNeverTheAdminOnes(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning, s3.denyVersionDelete = true, true
	b := witnessBench(t, s3)
	s3.mu.Lock()
	s3.requests = nil // ne garder que ce que les deux essais envoient
	s3.mu.Unlock()

	expectResult(t, b.play(t, witnessOrder()), agentwire.ActionSucceeded, "")
	expectResult(t, b.play(t, neighbourOrder(neighbourPath)), agentwire.ActionSucceeded, "")
	requests := s3.seen()
	if len(requests) == 0 {
		t.Fatal("aucune requête vers le seau : l'essai n'a rien essayé")
	}
	for _, request := range requests {
		if request.accessKey != witnessAccessKey {
			t.Errorf("%s %q avec la clé d'accès %q : l'essai doit se faire avec celle de la source (%s)",
				request.method, request.key+request.prefix, request.accessKey, witnessAccessKey)
		}
		for _, banned := range []string{adminAccessKey, adminSecretKey, witnessSecretKey} {
			if strings.Contains(request.raw, banned) {
				t.Errorf("une requête porte un secret en clair (%q) : la clé secrète ne sert qu'à signer", banned)
			}
		}
	}
}

// PIÈGE : l'ordre n'a aucun moyen de donner d'autres identifiants. Un secret
// joint à l'ordre (des clés d'administration) est refusé bad_order, avant
// toute connexion : l'agent ne les essaierait pas, et ne les écrirait pas.
func TestR_E3_15_AnOrderCarryingAdminCredentialsIsRefusedBeforeAnyConnection(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning = true
	b := witnessBench(t, s3)
	s3.mu.Lock()
	s3.requests = nil
	s3.mu.Unlock()

	order := witnessOrder()
	order.secret = agentwire.ResticExternalProvisionSecret{AccessKey: adminAccessKey, SecretKey: adminSecretKey, RepoPassword: witnessRepoSecret}
	// Le juge de l'ordre le refuse avant l'exécuteur : le genre ne déclare
	// aucun secret.
	expectResult(t, b.play(t, order), agentwire.ActionRefused, agentwire.ReasonBadOrder)
	if requests := s3.seen(); len(requests) != 0 {
		t.Errorf("%d requête(s) vers le seau après un ordre refusé", len(requests))
	}
}

// R-E3-5 : sans mise à disposition, pas d'essai, pas de connexion : la source
// n'a pas de clé à essayer.
func TestR_E3_15_AWitnessNeedsAProvisionedDestination(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	b := newResticBench(t, "restic.produce")
	expectResult(t, b.play(t, witnessOrder()), agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	expectResult(t, b.play(t, neighbourOrder(neighbourPath)), agentwire.ActionRefused, agentwire.ReasonResticNotProvisioned)
	if requests := s3.seen(); len(requests) != 0 {
		t.Errorf("%d requête(s) sans mise à disposition", len(requests))
	}
}

// R-E3-14 : avec les identifiants de la source, lister le préfixe de l'autre
// machine. Un 403 : « refused » (le bon résultat). Une liste qui répond :
// « listed » (les identifiants ouvrent tout le seau). Le préfixe voisin
// contient un objet que le voisin a écrit.
func TestR_E3_14_TheNeighbourPrefixIsRefusedToScopedCredentialsAndListedToWideOnes(t *testing.T) {
	for name, tested := range map[string]struct {
		users   map[string]string
		outcome string
	}{
		"identifiants bornés à la source": {map[string]string{witnessAccessKey: sourcePath}, "refused"},
		"identifiants du seau entier":     {map[string]string{witnessAccessKey: ""}, "listed"},
	} {
		t.Run(name, func(t *testing.T) {
			s3 := newFakeS3(t, tested.users)
			s3.plant(neighbourPath + "/kagu-witness-0123456789abcdef")
			b := witnessBench(t, s3)
			result := expectResult(t, b.play(t, neighbourOrder(neighbourPath)), agentwire.ActionSucceeded, "")
			if got := neighbourOutcomeOf(t, result); got != tested.outcome {
				t.Errorf("issue %q, il faut %q", got, tested.outcome)
			}
		})
	}
}

// R-E3-14 : l'essai du voisin ne LIT que la liste : jamais un objet du
// voisin, jamais une écriture ni un effacement chez lui. Sur des identifiants
// trop larges, c'est ce qui sépare « on l'a vu » de « on l'a abîmé ».
func TestR_E3_14_TheNeighbourProbeOnlyListsAndNeverReadsWritesOrDeletes(t *testing.T) {
	s3 := newFakeS3(t, map[string]string{witnessAccessKey: ""})
	s3.plant(neighbourPath + "/kagu-witness-0123456789abcdef")
	b := witnessBench(t, s3)
	s3.mu.Lock()
	s3.requests = nil
	s3.mu.Unlock()
	expectResult(t, b.play(t, neighbourOrder(neighbourPath)), agentwire.ActionSucceeded, "")
	for _, request := range s3.seen() {
		if request.listing == "" || request.method != "GET" {
			t.Errorf("%s %q : l'essai du voisin ne fait que lister", request.method, request.key)
		}
		if !strings.HasPrefix(request.prefix, neighbourPath) {
			t.Errorf("liste du préfixe %q : ce n'est pas celui du voisin", request.prefix)
		}
	}
	if len(s3.objects[neighbourPath+"/kagu-witness-0123456789abcdef"]) != 1 {
		t.Error("l'objet du voisin a été modifié par l'essai")
	}
}

// R-E3-14 : un « voisin » qui est le dépôt de la source elle-même n'essaie
// rien : l'agent refuse (un serveur pris ne se sert pas de l'essai pour
// obtenir un « bornée » facile).
func TestR_E3_14_TheNeighbourCannotBeTheSourceItself(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	b := witnessBench(t, s3)
	expectResult(t, b.play(t, neighbourOrder(sourcePath)), agentwire.ActionFailed, agentwire.ReasonBadOrder)
}

// R-E3-5 : rien de secret ne sort de l'agent par l'essai : ni le résultat ni
// son journal. La réponse brute du fournisseur n'y est pas non plus (non
// fiable : seule l'issue fermée part).
func TestR_E3_15_NothingSensibleLeavesTheAgentThroughTheWitness(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	s3.versioning, s3.denyVersionDelete = true, true
	b := witnessBench(t, s3)
	var outputs []string
	for _, order := range []externalOrder{witnessOrder(), neighbourOrder(neighbourPath)} {
		encoded, err := json.Marshal(b.play(t, order))
		if err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, string(encoded))
	}
	outputs = append(outputs, b.logs.String())
	for _, text := range outputs {
		for _, witness := range append(witnesses(), adminAccessKey, adminSecretKey) {
			if strings.Contains(text, witness) {
				t.Errorf("%q est sorti de l'agent : %.200s", witness, text)
			}
		}
		if strings.Contains(text, "WORM protected") || strings.Contains(text, "AccessDenied") {
			t.Errorf("le texte du fournisseur est sorti tel quel (non fiable) : %.200s", text)
		}
	}
}

// R-E3-8 : un essai sur un dépôt occupé par une sauvegarde est refusé
// (busy), comme les autres passages : jamais deux gestes restic et S3 en
// même temps sur la même destination.
func TestR_E3_8_AWitnessWaitsForTheRepositoryToBeFree(t *testing.T) {
	s3 := newFakeS3(t, ownPrefixOnly())
	b := witnessBench(t, s3)
	if !b.runner.restic.source.claimExternal(externalDestination) {
		t.Fatal("la destination est déjà prise")
	}
	defer b.runner.restic.source.releaseExternal(externalDestination)
	expectResult(t, b.play(t, witnessOrder()), agentwire.ActionRefused, agentwire.ReasonBusy)
}

// R-E3-14 : chaque source essaie le dépôt de CHACUNE des autres (toutes les
// paires, ARB-67) : un seul qui répond fait listed ; refused ne se dit que si
// tous refusent.
func TestR_E3_14_EveryOtherRepositoryIsTriedAndOneAnswerIsEnough(t *testing.T) {
	const third = "kagu/web-2a3b4c5d"
	s3 := newFakeS3(t, map[string]string{witnessAccessKey: sourcePath})
	b := witnessBench(t, s3)
	result := expectResult(t, b.play(t, neighbourOrder(neighbourPath, third)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != "refused" {
		t.Errorf("deux dépôts refusés : issue %q, il faut refused", got)
	}
	var listed []string
	for _, request := range s3.seen() {
		if request.listing == "objects" {
			listed = append(listed, request.prefix)
		}
	}
	if strings.Join(listed, " ") != neighbourPath+"/ "+third+"/" {
		t.Errorf("préfixes listés %v, il faut les deux voisins", listed)
	}

	// Une politique qui couvre le troisième dépôt par mégarde (un motif trop
	// large) : l'anneau ne l'aurait pas vu, toutes les paires le voient.
	s3.mu.Lock()
	s3.users[witnessAccessKey] = ""
	s3.mu.Unlock()
	result = expectResult(t, b.play(t, neighbourOrder(neighbourPath, third)), agentwire.ActionSucceeded, "")
	if got := neighbourOutcomeOf(t, result); got != "listed" {
		t.Errorf("un dépôt qui répond : issue %q, il faut listed", got)
	}
}

func witnessOrder() externalOrder {
	return externalOrder{kind: agentwire.KindResticExternalWitness, params: agentwire.ResticExternalWitnessParams{DestinationID: externalDestination}}
}

func neighbourOrder(paths ...string) externalOrder {
	return externalOrder{kind: agentwire.KindResticExternalNeighbour, params: agentwire.ResticExternalNeighbourParams{
		DestinationID: externalDestination, NeighbourPaths: paths,
	}}
}

func witnessOutcomeOf(t *testing.T, result agentwire.ActionResult) string {
	t.Helper()
	if result.Witness == nil {
		return ""
	}
	return result.Witness.Outcome
}

func neighbourOutcomeOf(t *testing.T, result agentwire.ActionResult) string {
	t.Helper()
	if result.Neighbour == nil {
		return ""
	}
	return result.Neighbour.Outcome
}

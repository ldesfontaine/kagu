package agent

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// s3Call envoie une requête S3 signée (SigV4, chemin dans l'URL) à MinIO avec
// les identifiants de l'administrateur du seau : ce que fait un opérateur avec
// `mc`, que ce banc n'a pas. Rend le corps de la réponse.
func s3Call(t *testing.T, s3 minioFixture, method, path string, query url.Values, body string) []byte {
	t.Helper()
	endpoint, err := url.Parse(s3.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	date, stamp := now.Format("20060102"), now.Format("20060102T150405Z")
	payload := sha256.Sum256([]byte(body))
	payloadHash := hex.EncodeToString(payload[:])
	canonicalQuery := strings.ReplaceAll(query.Encode(), "+", "%20")
	canonical := strings.Join([]string{
		method, (&url.URL{Path: path}).EscapedPath(), canonicalQuery,
		"host:" + endpoint.Host + "\nx-amz-content-sha256:" + payloadHash + "\nx-amz-date:" + stamp + "\n",
		"host;x-amz-content-sha256;x-amz-date", payloadHash,
	}, "\n")
	scope := date + "/" + s3.Region + "/s3/aws4_request"
	hashed := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(hashed[:])
	mac := func(key []byte, text string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	key := mac(mac(mac(mac([]byte("AWS4"+s3.Password), date), s3.Region), "s3"), "aws4_request")
	request, err := http.NewRequestWithContext(t.Context(), method, s3.Endpoint+(&url.URL{Path: path}).EscapedPath()+"?"+canonicalQuery, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("x-amz-date", stamp)
	request.Header.Set("x-amz-content-sha256", payloadHash)
	request.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s",
		s3.User, scope, hex.EncodeToString(mac(key, toSign))))
	response, err := http.DefaultClient.Do(request) // #nosec G107 -- boucle locale du test.
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	if response.StatusCode/100 != 2 {
		t.Fatalf("%s %s : %d %s", method, path, response.StatusCode, content)
	}
	return content
}

type versionsListed struct {
	DeleteMarkers []struct {
		Key       string `xml:"Key"`
		VersionID string `xml:"VersionId"`
		IsLatest  bool   `xml:"IsLatest"`
	} `xml:"DeleteMarker"`
}

// resticAs joue restic avec les identifiants donnés, comme la source (ou un
// opérateur) le ferait à la main.
func resticAs(t *testing.T, resticBinary string, s3 minioFixture, password string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, resticBinary, append([]string{"-r", "s3:" + s3.Endpoint + "/" + s3.Bucket + "/" + minioRepoPath, "--no-cache"}, args...)...)
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "AWS_ACCESS_KEY_ID=" + s3.User, "AWS_SECRET_ACCESS_KEY=" + s3.Password, "RESTIC_PASSWORD=" + password}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("restic %v : %v\n%s", args, err, stderr.String())
	}
	return output
}

// Critère 14 d'E3 (dernière phrase), essai E09-06 rejoué sur MinIO avec le vrai
// restic : l'instantané de sûreté d'une restauration en place, oublié puis
// purgé par la source (restic forget --prune), ne se retrouve plus par restic ;
// mais le seau a les versions des objets (les effacements ne sont que des
// marqueurs) : on les lève, et l'instantané revient, avec son contenu.
func TestR_E3_15_OnMinIO_ASafetySnapshotPurgedBySourceComesBackFromItsVersions(t *testing.T) {
	resticBinary := lookTool(t, "KAGU_TEST_RESTIC", "restic")
	s3 := startMinIO(t)
	const password = "un-mot-de-passe-de-depot-0123456789"
	area, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := newResticBench(t, "restic.produce", "restic.restore", "files.write="+area)
	b.runner.identity.RootDir = area
	b.root = area
	b.runner.restic.source.runner = execResticRunner{}
	b.runner.checks.findRestic = func() (string, error) { return resticBinary, nil }
	dir := b.service(t, "ghost")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expectResult(t, b.play(t, minioProvisionOrder(s3, password)), agentwire.ActionSucceeded, "")
	// Le seau garde les versions : réglé une fois, avant la première sauvegarde.
	s3Call(t, s3, http.MethodPut, "/"+s3.Bucket, url.Values{"versioning": {""}},
		`<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`)

	write("l'état de la sauvegarde")
	base := expectResult(t, b.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionSucceeded, "").Restic.Parts[0].SnapshotID
	write("l'état présent, que la restauration va écraser")
	safety := expectResult(t, b.play(t, externalBackupOrder(t, "ghost")), agentwire.ActionSucceeded, "").Restic.Parts[0].SnapshotID
	restore := externalOrder{kind: agentwire.KindResticRestore, params: agentwire.ResticRestoreParams{
		Target: agentwire.ExternalRepoFor(externalDestination), Mode: agentwire.RestoreModeInPlace, Service: "ghost",
		Parts: []agentwire.RestorePart{{Kind: agentwire.ResticPartFolder, Snapshot: base}},
	}}
	expectResult(t, b.play(t, restore), agentwire.ActionSucceeded, "")
	if readText(t, filepath.Join(dir, "note.txt")) != "l'état de la sauvegarde" {
		t.Fatal("the restoration did not put the snapshot in place")
	}

	// La source oublie puis purge l'instantané de sûreté : il disparaît de restic.
	resticAs(t, resticBinary, s3, password, "forget", safety, "--prune")
	ids := func() []string {
		var found []string
		var listed []snapshotListed
		if err := json.Unmarshal(resticAs(t, resticBinary, s3, password, "snapshots", "--json", "--no-lock"), &listed); err != nil {
			t.Fatal(err)
		}
		for _, snapshot := range listed {
			found = append(found, snapshot.ID)
		}
		return found
	}
	if slices.Contains(ids(), safety) {
		t.Fatal("the safety snapshot survived the forget")
	}

	// Les versions des objets effacés restent : on lève les marqueurs d'effacement.
	var listed versionsListed
	if err := xml.Unmarshal(s3Call(t, s3, http.MethodGet, "/"+s3.Bucket, url.Values{"versions": {""}, "prefix": {minioRepoPath + "/"}}, ""), &listed); err != nil {
		t.Fatal(err)
	}
	lifted := 0
	for _, marker := range listed.DeleteMarkers {
		if marker.IsLatest {
			s3Call(t, s3, http.MethodDelete, "/"+s3.Bucket+"/"+marker.Key, url.Values{"versionId": {marker.VersionID}}, "")
			lifted++
		}
	}
	if lifted == 0 {
		t.Fatal("the purge left no delete marker: the versions are not kept")
	}
	if !slices.Contains(ids(), safety) {
		t.Fatalf("the safety snapshot did not come back from its versions: %v", ids())
	}
	// Et il se restaure : le contenu d'avant l'écrasement est là.
	back := t.TempDir()
	resticAs(t, resticBinary, s3, password, "restore", safety, "--target", back, "--no-lock")
	var content []byte
	_ = filepath.WalkDir(back, func(path string, entry os.DirEntry, _ error) error {
		if entry != nil && entry.Name() == "note.txt" {
			content, _ = os.ReadFile(path)
		}
		return nil
	})
	if string(content) != "l'état présent, que la restauration va écraser" {
		t.Fatalf("the safety snapshot restored %q", content)
	}
}

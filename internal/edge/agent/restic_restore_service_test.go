package agent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	folderSnapshotID   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	databaseSnapshotID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	completeExport     = "CREATE TABLE a (b int);\n-- PostgreSQL database cluster dump complete\n--\n\n"
)

// serviceRestoreBench : une source liée à une cible qui répond, la racine des
// services sous files.write, un service « nextcloud » qui a des données. Le faux
// restic répond à stats (la taille) et « restaure » le contenu choisi sous le
// chemin demandé.
type serviceRestoreBench struct {
	*resticBench
	folder string
	// export : ce que le faux restic rend pour l'export de la base.
	export string
	// size : ce que restic stats annonce.
	size uint64
}

func serviceRestoreBenchFor(t *testing.T, rights ...string) *serviceRestoreBench {
	t.Helper()
	area, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := newResticBench(t, append([]string{"restic.produce", "restic.restore", "files.write=" + area}, rights...)...)
	b.runner.identity.RootDir = area
	b.root = area
	port, certificatePEM := reachableTarget(t)
	b.provision(t, "127.0.0.1", port, certificatePEM)
	bench := &serviceRestoreBench{resticBench: b, folder: b.service(t, "nextcloud"), export: completeExport, size: 1 << 10}
	if err := os.WriteFile(filepath.Join(bench.folder, "present"), []byte("l'état d'aujourd'hui"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.restic.answer = func(call fakeCall, _ int, stdout, _ io.Writer) int {
		if call.args[0] == "stats" {
			_, _ = fmt.Fprintf(stdout, `{"total_size":%d,"total_file_count":2}`, bench.size)
			return 0
		}
		target := inheritedPath(call, call.args[slices.Index(call.args, "--target")+1])
		include := call.args[slices.Index(call.args, "--include")+1]
		restored := filepath.Join(target, include)
		if err := os.MkdirAll(filepath.Dir(restored), 0o700); err != nil {
			return 1
		}
		if strings.HasPrefix(include, area) {
			_ = os.MkdirAll(restored, 0o700)
			_ = os.WriteFile(filepath.Join(restored, "data"), []byte("l'état de la sauvegarde"), 0o600)
			_ = os.WriteFile(filepath.Join(restored, ".env"), []byte("A=1\n"), 0o600)
			return 0
		}
		_ = os.WriteFile(restored, []byte(bench.export), 0o600)
		return 0
	}
	return bench
}

func (b *serviceRestoreBench) params(mode string, trial bool) agentwire.ResticRestoreParams {
	return agentwire.ResticRestoreParams{
		Target: resticTargetID, Mode: mode, Trial: trial, Service: "nextcloud",
		Parts: []agentwire.RestorePart{
			{Kind: agentwire.ResticPartFolder, Snapshot: folderSnapshotID},
			{Kind: agentwire.ResticPartDatabase, Name: "db-1", Snapshot: databaseSnapshotID, Path: "/database-db-1.sql"},
		},
	}
}

func (b *serviceRestoreBench) restoreCalls() [][]string {
	var calls [][]string
	for _, call := range b.restic.callsMade() {
		if call.args[0] == "restore" {
			calls = append(calls, call.args)
		}
	}
	return calls
}

// noLeftover : rien ne traîne sous la racine des services que le service lui-même.
func (b *serviceRestoreBench) noLeftover(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(b.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "nextcloud" {
		t.Fatalf("the services root holds %v", entries)
	}
}

// En place, le dossier du service est remplacé par celui de l'instantané choisi
// (son identifiant, jamais « latest ») et l'export de la base est déposé dedans ;
// ce qui était là n'existe plus, aucun dossier temporaire ne reste.
func TestResticRestore_InPlaceReplacesTheServiceFolderAndDropsTheExport(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	result := expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionSucceeded, "")

	if readText(t, filepath.Join(b.folder, "data")) != "l'état de la sauvegarde" || readText(t, filepath.Join(b.folder, ".env")) != "A=1\n" {
		t.Fatal("the folder of the snapshot is not in place")
	}
	if _, err := os.Stat(filepath.Join(b.folder, "present")); !os.IsNotExist(err) {
		t.Fatalf("what was there survived the replacement: %v", err)
	}
	if readText(t, filepath.Join(b.folder, "database-db-1.sql")) != completeExport {
		t.Fatal("the export of the database was not dropped in the folder")
	}
	b.noLeftover(t)
	calls := b.restoreCalls()
	if len(calls) != 2 || !slices.Contains(calls[0], folderSnapshotID) || !slices.Contains(calls[1], databaseSnapshotID) {
		t.Fatalf("restic restored %v", calls)
	}
	if !hasLine(result.Output, "restored folder nextcloud") || !hasLine(result.Output, "restored database db-1") {
		t.Fatalf("output %+v", result.Output)
	}
}

// R-E3-20 : l'essai restaure à côté, dit ce qu'il a retrouvé (dossiers, tailles,
// et si chaque export de base est complet), puis efface la copie : le service
// et ses données sont intacts, aucun fichier ne reste.
func TestR_E3_20_TheTrialReportsWhatWasFoundAndLeavesNothing(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	result := expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeBeside, true)), agentwire.ActionSucceeded, "")

	for _, want := range []string{"trial folder files=2 bytes=", "trial database db-1 bytes=", "complete=yes"} {
		if !hasLine(result.Output, want) {
			t.Errorf("the trial does not say %q: %+v", want, result.Output)
		}
	}
	if readText(t, filepath.Join(b.folder, "present")) != "l'état d'aujourd'hui" {
		t.Fatal("the trial touched the service")
	}
	if _, err := os.Stat(filepath.Join(b.folder, "database-db-1.sql")); !os.IsNotExist(err) {
		t.Fatalf("the trial left an export in the folder: %v", err)
	}
	b.noLeftover(t)
}

// Un export coupé (sa dernière ligne n'est pas celle que l'outil écrit en
// finissant) fait échouer l'essai, et la copie est quand même effacée.
func TestR_E3_20_ACutExportFailsTheTrial(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	b.export = "CREATE TABLE a (b int);\nINSERT INTO a VALUES (1"
	result := expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeBeside, true)), agentwire.ActionFailed, agentwire.ReasonDumpFailed)
	if !hasLine(result.Output, "complete=no") {
		t.Fatalf("output %+v", result.Output)
	}
	b.noLeftover(t)
}

// R-E3-20 : sans la place libre, l'essai est refusé avec la raison, avant
// d'avoir demandé à restic de restaurer quoi que ce soit.
func TestR_E3_20_WithoutRoomTheTrialIsRefused(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	b.size = 1 << 62
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeBeside, true)), agentwire.ActionRefused, agentwire.ReasonDiskFull)
	if len(b.restoreCalls()) != 0 {
		t.Fatal("restic restored although the disk could not hold it")
	}
	b.noLeftover(t)
}

// Sans la place, restaurer en place est refusé de même : l'ancien dossier reste.
func TestResticRestore_InPlaceWithoutRoomLeavesTheFolderAlone(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	b.size = 1 << 62
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionRefused, agentwire.ReasonDiskFull)
	if readText(t, filepath.Join(b.folder, "present")) != "l'état d'aujourd'hui" {
		t.Fatal("the folder changed")
	}
}

// Une partie qui échoue arrête l'ordre : le dossier est déjà remplacé, l'export
// n'est pas déposé, l'ordre échoue avec la raison de restic.
func TestResticRestore_APartThatFailsStopsTheOrder(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	answer := b.restic.answer
	b.restic.answer = func(call fakeCall, n int, stdout, stderr io.Writer) int {
		if call.args[0] == "restore" && slices.Contains(call.args, databaseSnapshotID) {
			return 1
		}
		return answer(call, n, stdout, stderr)
	}
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionFailed, agentwire.ReasonRestoreFailed)
	if _, err := os.Stat(filepath.Join(b.folder, "database-db-1.sql")); !os.IsNotExist(err) {
		t.Fatal("the export was dropped although restic failed")
	}
	b.noLeftover(t)
}

// Le droit files.write doit couvrir le dossier qui reçoit : sans lui, rien
// n'est écrit, rien n'est lancé.
func TestResticRestore_InPlaceNeedsFilesWriteOverTheServicesRoot(t *testing.T) {
	b := newResticBench(t, "restic.produce", "restic.restore", "files.write=/nonexistent-elsewhere")
	port, certificatePEM := reachableTarget(t)
	b.provision(t, "127.0.0.1", port, certificatePEM)
	b.service(t, "nextcloud")
	bench := &serviceRestoreBench{resticBench: b}
	expectResult(t, b.run(t, agentwire.KindResticRestore, bench.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionRefused, agentwire.ReasonPathOutsideRight)
	if len(b.restic.callsMade()) != 0 {
		t.Fatal("restic ran")
	}
}

// R-E3-11 : à la place d'une machine perdue, le dossier du service, absent ici,
// est posé tel que l'instantané le rend (data/ et .env), le dossier du projet
// créé sous le droit, et l'export de la base déposé dedans.
func TestR_E3_11_ReplacePlacesTheFolderOfAServiceAbsentHere(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	params := b.params(agentwire.RestoreModeReplace, false)
	params.Service = "docs/wiki-production"
	folder := filepath.Join(b.root, "docs", "wiki-production")

	result := expectResult(t, b.run(t, agentwire.KindResticRestore, params), agentwire.ActionSucceeded, "")

	if readText(t, filepath.Join(folder, "data")) != "l'état de la sauvegarde" || readText(t, filepath.Join(folder, ".env")) != "A=1\n" {
		t.Fatal("the folder of the snapshot is not in place")
	}
	if readText(t, filepath.Join(folder, "database-db-1.sql")) != completeExport {
		t.Fatal("the export of the database was not dropped in the folder")
	}
	entries, err := os.ReadDir(filepath.Join(b.root, "docs"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("the project folder holds %v (%v)", entries, err)
	}
	if !hasLine(result.Output, "restored folder wiki-production") {
		t.Fatalf("output %+v", result.Output)
	}
}

// R-E3-11 : le dossier d'un service déjà présent n'est jamais écrasé par un
// remplacement : refusé avant restic, ce qui était là reste.
func TestR_E3_11_ReplaceNeverWritesOverAPresentFolder(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeReplace, false)), agentwire.ActionRefused, agentwire.ReasonPathExists)
	if readText(t, filepath.Join(b.folder, "present")) != "l'état d'aujourd'hui" {
		t.Fatal("what was there was touched")
	}
	if calls := b.restoreCalls(); len(calls) != 0 {
		t.Fatalf("restic restored %v", calls)
	}
}

// Un dossier de service dont une partie est montée d'un autre disque ne se
// remplace pas en place : l'effacer viderait l'autre disque, et le montage
// recouvrirait la copie. Refusé avant toute écriture, sans lancer restic, le
// service intact.
func TestR_E3_21_InPlaceIsRefusedWhenAMountPointIsInsideTheServiceFolder(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	var asked string
	b.runner.checks.mountPointsAtOrBelow = func(folder string) ([]string, error) {
		asked = folder
		return []string{filepath.Join(folder, "data")}, nil
	}
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionRefused, agentwire.ReasonPathMounted)
	if asked != b.folder {
		t.Fatalf("the table was asked about %q, want the resolved service folder %q", asked, b.folder)
	}
	if len(b.restic.callsMade()) != 0 {
		t.Fatal("restic ran although the folder holds a mount point")
	}
	if readText(t, filepath.Join(b.folder, "present")) != "l'état d'aujourd'hui" {
		t.Fatal("the folder changed")
	}
	b.noLeftover(t)
}

// Sans table lisible, rien ne dit que le dossier est sûr : refusé aussi.
func TestR_E3_21_InPlaceIsRefusedWhenTheMountTableCannotBeRead(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	b.runner.checks.mountPointsAtOrBelow = func(string) ([]string, error) { return nil, os.ErrPermission }
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeInPlace, false)), agentwire.ActionRefused, agentwire.ReasonPathUnwritable)
	if len(b.restic.callsMade()) != 0 {
		t.Fatal("restic ran")
	}
}

// L'essai restaure à côté et efface sa copie : il reste permis sur un dossier
// monté, et ne lit même pas la table.
func TestR_E3_21_TheTrialStaysAllowedOnAMountedServiceFolder(t *testing.T) {
	b := serviceRestoreBenchFor(t)
	b.runner.checks.mountPointsAtOrBelow = func(folder string) ([]string, error) {
		t.Error("the trial read the mount table")
		return []string{folder}, nil
	}
	expectResult(t, b.run(t, agentwire.KindResticRestore, b.params(agentwire.RestoreModeBeside, true)), agentwire.ActionSucceeded, "")
	b.noLeftover(t)
}

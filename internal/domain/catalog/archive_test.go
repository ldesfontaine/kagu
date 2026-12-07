package catalog

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"slices"
	"strings"
	"testing"
)

// Les tests de T08-02 sur la lecture de `catalog.tar.gz` (PREP-T08-02.md §5) :
// ce que l'archive dit d'un modèle, et surtout ce qu'elle ne peut pas faire
// dire au lecteur. L'archive est signée (elle vient de la version), mais le
// lecteur ne s'y fie pas pour les chemins ni pour les tailles : le patron est
// backup.extractEntry (fichier ordinaire seul, nom attendu, taille bornée).

const digestWitness = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// modelYML est un modèle valide au vocabulaire d'apply d'aujourd'hui (P5 de
// PREP-T08-01 : sans env, expose, health, data…). Le témoin de T08-01 en est la
// source : au code, remplacer par la même constante.
func modelYML(name string) string {
	return `model: 1
name: ` + name + `
version: 2
title: Demo
summary: Un modèle d'essai.
category: security
nature: application
needs: { memory: 128M, disk: 1G }
service:
  units:
    - name: app
      image: docker.io/example/demo
      version: "1.32.7"
      digest: ` + digestWitness + `
      ports: ["8080:80"]
      updates: watch
`
}

// tarEntry est une entrée d'archive : un en-tête et son contenu.
type tarEntry struct {
	header  tar.Header
	content []byte
}

func file(name, content string) tarEntry {
	return tarEntry{header: tarHeader(name, len(content)), content: []byte(content)}
}

// tarHeader est l'en-tête d'un fichier ordinaire de size octets.
func tarHeader(name string, size int) tar.Header {
	return tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(size)}
}

func folder(name string) tarEntry {
	return tarEntry{header: tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o755}}
}

// goodModel est le dossier d'un modèle valide : `<nom>/` et `<nom>/model.yml`.
func goodModel(name string) []tarEntry {
	return []tarEntry{folder(name + "/"), file(name+"/model.yml", modelYML(name))}
}

func gzipped(t *testing.T, tarBytes []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(tarBytes); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// archiveOf écrit une archive stable de ces entrées, dans cet ordre.
func archiveOf(t *testing.T, entries ...[]tarEntry) []byte {
	t.Helper()
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	for _, group := range entries {
		for _, entry := range group {
			header := entry.header
			if err := writer.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.Write(entry.content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return gzipped(t, raw.Bytes())
}

func TestR_D6_4_AnArchiveOfModelsIsReadInOrder(t *testing.T) {
	read, err := readArchiveOf(t, archiveOf(t, goodModel("alpha"), goodModel("beta")))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read.Accepted, []string{"alpha", "beta"}) || len(read.Refused) != 0 {
		t.Fatalf("read %+v", read)
	}
}

// Une archive vide de modèles se lit : « pas de modèle », pas une erreur
// (l'archive sans catalogue, elle, n'arrive pas jusqu'ici).
func TestR_D6_4_AnArchiveWithoutAnyModelIsReadAsEmpty(t *testing.T) {
	read, err := readArchiveOf(t, archiveOf(t))
	if err != nil || len(read.Accepted) != 0 || len(read.Refused) != 0 {
		t.Fatalf("read %+v %v", read, err)
	}
}

// Critère D6 §6 : un modèle invalide est refusé avec sa ligne, les autres entrent.
func TestR_D6_4_AnInvalidModelIsRefusedWithItsLineAndTheOthersEnter(t *testing.T) {
	broken := strings.Replace(modelYML("beta"), `version: "1.32.7"`, `version: latest`, 1)
	brokenLine := 0
	for index, line := range strings.Split(broken, "\n") {
		if strings.Contains(line, "version: latest") {
			brokenLine = index + 1
		}
	}
	if brokenLine == 0 {
		t.Fatal("the broken line is not in the fixture")
	}
	archive := archiveOf(t, goodModel("alpha"),
		[]tarEntry{folder("beta/"), file("beta/model.yml", broken)},
		goodModel("gamma"))
	read, err := readArchiveOf(t, archive)
	if err != nil {
		t.Fatalf("one invalid model must not refuse the archive: %v", err)
	}
	if !slices.Equal(read.Accepted, []string{"alpha", "gamma"}) {
		t.Fatalf("accepted %v, want alpha and gamma", read.Accepted)
	}
	if len(read.Refused) != 1 || read.Refused[0].Model != "beta" || read.Refused[0].Key == "" {
		t.Fatalf("refused %+v", read.Refused)
	}
	if line := read.Refused[0].Line; line != brokenLine && line != brokenLine-1 { // P4 de PREP-T08-01 : la clé ou l'unité
		t.Fatalf("the refusal cites line %d, the fault is on line %d", line, brokenLine)
	}
}

// Le dossier dit le nom : un model.yml qui se donne un autre nom que son
// dossier est refusé (il prendrait la place d'un autre modèle).
func TestR_D6_4_AModelWhoseNameIsNotItsFolderIsRefused(t *testing.T) {
	archive := archiveOf(t, goodModel("alpha"),
		[]tarEntry{folder("beta/"), file("beta/model.yml", modelYML("alpha"))})
	read, err := readArchiveOf(t, archive)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read.Accepted, []string{"alpha"}) || len(read.Refused) != 1 || read.Refused[0].Model != "beta" {
		t.Fatalf("read %+v", read)
	}
}

// Un dossier sans model.yml est un modèle refusé, pas un trou silencieux.
func TestR_D6_4_AFolderWithoutAModelFileIsRefused(t *testing.T) {
	archive := archiveOf(t, goodModel("alpha"), []tarEntry{folder("empty/")})
	read, err := readArchiveOf(t, archive)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read.Accepted, []string{"alpha"}) || len(read.Refused) != 1 || read.Refused[0].Model != "empty" {
		t.Fatalf("read %+v", read)
	}
}

// --- Négatifs de sécurité : une archive abîmée ou hostile ne pose rien et ne
// laisse entrer aucun modèle (refus de l'archive entière : P2). ---

func TestR_D6_4_AHostileArchiveIsRefusedWholeAndWritesNothingOutside(t *testing.T) {
	huge := strings.Repeat("a", 300<<10) // au-delà de manifest.MaxFileBytes (256 Kio)
	cases := map[string][]tarEntry{
		"symlink":              {{header: tar.Header{Name: "evil/model.yml", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777}}},
		"symlink out":          {{header: tar.Header{Name: "evil", Typeflag: tar.TypeSymlink, Linkname: "../..", Mode: 0o777}}},
		"hard link":            {{header: tar.Header{Name: "evil/model.yml", Typeflag: tar.TypeLink, Linkname: "alpha/model.yml", Mode: 0o644}}},
		"parent traversal":     {file("../escaped/model.yml", modelYML("escaped"))},
		"inner traversal":      {file("alpha/../../escaped.yml", "x")},
		"absolute path":        {file("/tmp/escaped/model.yml", modelYML("escaped"))},
		"dot slash prefix":     {file("./alpha2/model.yml", modelYML("alpha2"))},
		"backslash":            {file(`evil\..\model.yml`, "x")},
		"character device":     {{header: tar.Header{Name: "dev/null", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3, Mode: 0o666}}},
		"fifo":                 {{header: tar.Header{Name: "pipe", Typeflag: tar.TypeFifo, Mode: 0o644}}},
		"file at the root":     {file("model.yml", modelYML("root"))},
		"too deep":             {file("a/b/c/d/e/model.yml", "x")},
		"duplicate entry":      {file("alpha/model.yml", modelYML("alpha"))}, // alpha est déjà dans goodModel
		"model file too large": {folder("big/"), file("big/model.yml", huge)},
		"unknown file":         {file("alpha/run.sh", "#!/bin/sh\nrm -rf /\n")},
		"empty name":           {file("", "x")},
	}
	for name, hostile := range cases {
		t.Run(name, func(t *testing.T) {
			read, err := readArchiveOf(t, archiveOf(t, goodModel("alpha"), hostile))
			if err == nil {
				t.Fatalf("a hostile archive was read: %+v", read)
			}
			if len(read.Accepted) != 0 {
				t.Fatalf("models accepted from a hostile archive: %v", read.Accepted)
			}
		})
	}
}

// Un tar qui ment sur sa taille : l'en-tête annonce plus que ce qui suit.
func TestR_D6_4_ATruncatedArchiveIsRefusedWhole(t *testing.T) {
	whole := archiveOf(t, goodModel("alpha"), goodModel("beta"))
	for _, cut := range []int{len(whole) - 1, len(whole) / 2, 20} {
		if read, err := readArchiveOf(t, whole[:cut]); err == nil {
			t.Fatalf("an archive cut at %d bytes was read: %+v", cut, read)
		}
	}
}

func TestR_D6_4_BytesThatAreNotAGzipTarAreRefused(t *testing.T) {
	var rawTar bytes.Buffer
	writer := tar.NewWriter(&rawTar)
	for _, entry := range goodModel("alpha") {
		header := entry.header
		_ = writer.WriteHeader(&header)
		_, _ = writer.Write(entry.content)
	}
	_ = writer.Close()
	for name, content := range map[string][]byte{
		"empty": {}, "text": []byte("not an archive"), "a tar that is not gzipped": rawTar.Bytes(),
		"gzip of text": gzipped(t, []byte("only text, no tar header, but long enough to be read as blocks "+strings.Repeat("x", 600))),
	} {
		if read, err := readArchiveOf(t, content); err == nil {
			t.Errorf("%s was read: %+v", name, read)
		}
	}
}

// La bombe : peu d'octets compressés, énormément une fois lus. Le lecteur
// s'arrête à sa borne ; il ne lit pas des gigaoctets pour s'en apercevoir.
func TestR_D6_4_AnArchiveThatExpandsWithoutBoundIsRefused(t *testing.T) {
	if testing.Short() {
		t.Skip("128 Mio de zéros compressés")
	}
	const expanded = 128 << 20
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	header := tar.Header{Name: "bomb/model.yml", Typeflag: tar.TypeReg, Mode: 0o644, Size: expanded}
	if err := writer.WriteHeader(&header); err != nil {
		t.Fatal(err)
	}
	zeros := make([]byte, 1<<20)
	for written := 0; written < expanded; written += len(zeros) {
		if _, err := writer.Write(zeros); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	bomb := gzipped(t, raw.Bytes())
	if len(bomb) > 1<<20 {
		t.Fatalf("the fixture is not a bomb: %d compressed bytes", len(bomb))
	}
	if read, err := readArchiveOf(t, bomb); err == nil {
		t.Fatalf("a bomb was read: %+v", read)
	}
}

// Beaucoup d'entrées vides : le nombre d'entrées est borné, pas seulement les octets.
func TestR_D6_4_AnArchiveOfMillionsOfEntriesIsRefused(t *testing.T) {
	var entries []tarEntry
	for index := range 20000 {
		entries = append(entries, folder("m"+strings.Repeat("x", index%7)+string(rune('a'+index%26))+"/"+strings.Repeat("y", index%50)+"/"))
	}
	if read, err := readArchiveOf(t, archiveOf(t, goodModel("alpha"), entries)); err == nil {
		t.Fatalf("20000 entries were read: %+v", read)
	}
}

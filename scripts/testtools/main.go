// Command testtools pose sous bin/ les binaires que des tests lancent pour de
// vrai (restic, MinIO et mc : critères 1, 13 et 14 d'E3). Chaque binaire a sa version et sa
// somme SHA-256 épinglées ; la somme est vérifiée avant que le fichier ne prenne
// son nom : un téléchargement qui ne la tient pas ne laisse rien.
//
//	testtools restic <fichier>                  restic de brand.ResticVersion, la somme de brand.ResticArchiveSums
//	testtools fetch <url> <sha256> <fichier>    un binaire à son adresse, sous sa somme (MinIO, mc, épinglés au Makefile)
package main

import (
	"compress/bzip2"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

const downloadTimeout = 10 * time.Minute

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "testtools:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 2 && args[0] == "restic":
		return fetchRestic(args[1])
	case len(args) == 4 && args[0] == "fetch":
		return fetch(args[1], args[2], args[3], false)
	}
	return errors.New("usage : testtools restic <fichier> | testtools fetch <url> <sha256> <fichier>")
}

// fetchRestic pose le restic que setup installe sur les machines : même
// version, mêmes sommes (brand), jamais recopiées ici.
func fetchRestic(destination string) error {
	arch := runtime.GOARCH
	sum, known := brand.ResticArchiveSums[arch]
	if !known {
		return fmt.Errorf("pas de somme épinglée pour l'architecture %s", arch)
	}
	url := fmt.Sprintf("%s/v%s/restic_%s_linux_%s.bz2", brand.ResticReleaseURL, brand.ResticVersion, brand.ResticVersion, arch)
	return fetch(url, sum, destination, true)
}

// fetch télécharge url, vérifie sa somme SHA-256 (sur le fichier tel que servi),
// le décompresse si c'est du bzip2, et ne le pose sous son nom qu'ensuite.
func fetch(url, wantSum, destination string, isBzip2 bool) error {
	if len(wantSum) != sha256.Size*2 {
		return fmt.Errorf("somme épinglée mal formée : %q", wantSum)
	}
	client := &http.Client{Timeout: downloadTimeout}
	response, err := client.Get(url) // #nosec G107 G704 -- l'adresse est une constante épinglée du Makefile ou de brand.
	if err != nil {
		return fmt.Errorf("télécharger %s : %w", url, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("télécharger %s : %s", url, response.Status)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o750); err != nil { // #nosec G703 -- le chemin vient de la ligne de commande du Makefile ou d'un fichier temporaire créé ici ; l'outil ne tourne qu'à la main.
		return err
	}
	raw, err := os.CreateTemp(filepath.Dir(destination), ".testtools-*")
	if err != nil {
		return err
	}
	defer os.Remove(raw.Name())
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(raw, hash), response.Body); err != nil {
		_ = raw.Close()
		return fmt.Errorf("lire %s : %w", url, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != wantSum {
		_ = raw.Close()
		return fmt.Errorf("%s : somme %s, épinglée %s : rien n'est posé", url, got, wantSum)
	}
	if err := raw.Close(); err != nil {
		return err
	}
	if isBzip2 {
		if err := decompress(raw.Name()); err != nil {
			return err
		}
	}
	if err := os.Chmod(raw.Name(), 0o755); err != nil { // #nosec G302 G703 -- un binaire d'essai, exécutable.
		return err
	}
	return os.Rename(raw.Name(), destination) // #nosec G703 -- le chemin vient de la ligne de commande du Makefile ou d'un fichier temporaire créé ici ; l'outil ne tourne qu'à la main.
}

// decompress remplace le fichier bzip2 par son contenu.
func decompress(path string) error {
	source, err := os.Open(path) // #nosec G304 G703 -- le fichier temporaire qu'on vient de créer.
	if err != nil {
		return err
	}
	defer source.Close()
	plain, err := os.CreateTemp(filepath.Dir(path), ".testtools-plain-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(plain, bzip2.NewReader(source)); err != nil {
		_ = plain.Close()
		_ = os.Remove(plain.Name()) // #nosec G703 -- un fichier temporaire créé ici.
		return fmt.Errorf("décompresser : %w", err)
	}
	if err := plain.Close(); err != nil {
		return err
	}
	return os.Rename(plain.Name(), path) // #nosec G703 -- un fichier temporaire créé ici.
}

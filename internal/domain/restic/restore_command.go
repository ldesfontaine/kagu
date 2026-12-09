package restic

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

var errRestorePath = errors.New("restic restore: path invalid")

// RestoreSnapshot : restic restore d'un ou plusieurs chemins d'un instantané,
// dans un dossier temporaire que l'appelant a créé ; l'agent le déplace ensuite
// à côté de l'original, setup --restore n'y prend que les fichiers qu'il nomme.
// --no-lock : restic ne pose aucun verrou, donc n'écrit rien dans le dépôt et
// n'envoie aucun DELETE (la règle du dépôt ne les laisse passer que sur les
// verrous). Le chemin est un motif pour restic : ses caractères spéciaux sont
// protégés, un nom comme « a*b » ne restaure pas ses voisins.
func RestoreSnapshot(binary string, repository Repository, snapshotID, targetDir string, includePaths ...string) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	if !snapshotIDPattern(snapshotID) {
		return Command{}, errVerifySnapshot
	}
	if !filepath.IsAbs(targetDir) || len(includePaths) == 0 {
		return Command{}, errRestorePath
	}
	for _, includePath := range includePaths {
		if includePath == "/" || !agentwire.IsBrowsePath(includePath) {
			return Command{}, errRestorePath
		}
	}
	env, options, err := repository.access()
	if err != nil {
		return Command{}, err
	}
	args := append(options, "restore", "--no-lock")
	if repository.CacheDir != "" {
		args = append(args, "--cache-dir", repository.CacheDir)
	} else {
		args = append(args, "--no-cache")
	}
	args = append(args, "--target", targetDir)
	for _, includePath := range includePaths {
		args = append(args, "--include", escapePattern(includePath))
	}
	args = append(args, "--", snapshotID)
	return Command{Binary: binary, Args: args, Env: env}, nil
}

// escapePattern protège ce que restic lit comme un motif : * ? [ et la barre
// inverse.
func escapePattern(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// RestoreSizeSnapshot : restic stats d'un instantané, en taille de restauration,
// pour savoir avant d'écrire ce qu'il faut de place. --no-lock comme le
// restore : rien n'est écrit dans le dépôt.
func RestoreSizeSnapshot(binary string, repository Repository, snapshotID string) (Command, error) {
	if !filepath.IsAbs(binary) {
		return Command{}, errCommandBinary
	}
	if !snapshotIDPattern(snapshotID) {
		return Command{}, errVerifySnapshot
	}
	env, err := repository.environment()
	if err != nil {
		return Command{}, err
	}
	args := []string{"stats", "--no-lock", "--json", "--mode", "restore-size"}
	if repository.CacheDir != "" {
		args = append(args, "--cache-dir", repository.CacheDir)
	} else {
		args = append(args, "--no-cache")
	}
	args = append(args, "--", snapshotID)
	return Command{Binary: binary, Args: args, Env: env}, nil
}

// RestoreSize lit la sortie de RestoreSizeSnapshot : le total d'octets que
// l'instantané occupera une fois restauré.
func RestoreSize(output []byte) (uint64, error) {
	var stats struct {
		TotalSize uint64 `json:"total_size"`
	}
	if err := json.Unmarshal(output, &stats); err != nil {
		return 0, fmt.Errorf("read restic stats: %w", err)
	}
	return stats.TotalSize, nil
}

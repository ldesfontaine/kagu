package fsx

import (
	"errors"
	"path/filepath"
	"syscall"
)

// FreeBytesUnder rend l'espace qu'un compte sans privilège peut écrire sous ce
// chemin (Bavail, pas Bfree : la réserve de root n'en est pas), ou sous son plus
// proche dossier existant s'il n'existe pas encore.
func FreeBytesUnder(target string) (uint64, error) {
	for {
		var stat syscall.Statfs_t
		err := syscall.Statfs(target, &stat)
		if err == nil {
			blockSize := uint64(stat.Bsize) // #nosec G115 -- une taille de bloc, toujours positive.
			return stat.Bavail * blockSize, nil
		}
		if !errors.Is(err, syscall.ENOENT) || target == "/" {
			return 0, err
		}
		target = filepath.Dir(target)
	}
}

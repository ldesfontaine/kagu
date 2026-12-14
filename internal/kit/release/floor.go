package release

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
)

// Le plancher que tient celui qui pose une version (R-B2-11) : un fichier
// release-floor dans son état, à lui, 0600 : celui de l'agent dans l'état de
// l'agent, celui de la porte root dans le dossier de root. Comme les clés
// retirées, il survit au retour arrière : un binaire d'avant revenu ne
// redescend pas plus bas.
const floorFileMode = 0o600

// ReadFloor lit le plancher noté dans dir ; zéro s'il n'y en a pas. Un
// plancher illisible ne se devine pas : l'erreur arrête qui l'attend.
func ReadFloor(dir *os.Root) (Version, error) {
	text, err := dir.ReadFile(brand.AgentReleaseFloorFile)
	if errors.Is(err, fs.ErrNotExist) {
		return Version{}, nil
	}
	if err != nil {
		return Version{}, fmt.Errorf("read release floor: %w", err)
	}
	floor, err := ParseVersion(strings.TrimSpace(string(text)))
	if err != nil {
		return Version{}, fmt.Errorf("release floor: %w", err)
	}
	return floor, nil
}

// RaiseFloor note floor, le plancher d'une version installée
// (Release.FloorOnceInstalled), s'il dépasse celui déjà noté : le plancher ne
// descend jamais.
func RaiseFloor(dir *os.Root, floor Version) error {
	noted, err := ReadFloor(dir)
	if err != nil {
		return err
	}
	if !IsBelowFloor(noted, floor) {
		return nil
	}
	if err := fsx.WriteAtomic(dir, brand.AgentReleaseFloorFile, []byte(floor.String()+"\n"), floorFileMode); err != nil {
		return fmt.Errorf("note release floor: %w", err)
	}
	return nil
}

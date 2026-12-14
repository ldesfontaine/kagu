package release

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// ErrRetiredKeysUnreadable : la note des clés retirées existe mais ne se lit
// pas. Rien n'est cru : une clé retirée ne doit jamais revenir par un fichier
// abîmé.
var ErrRetiredKeysUnreadable = refusal.Conflict("release.retired_keys_unreadable", "release: the retired release keys cannot be read")

// La note ne porte que des clés publiques ; elle est au compte qui la tient.
const retiredKeysMode = 0o600

// WithoutRetired rend les clés moins celles que la note de stateDir retire
// (brand.RetiredKeysFile) : ce que l'agent, la bibliothèque du serveur et
// upgrade croient (R-B2-10). Sans note, rien n'est retiré.
func (keys Keys) WithoutRetired(stateDir *os.Root) (Keys, error) {
	retired, err := RetiredKeys(stateDir)
	if err != nil {
		return Keys{}, err
	}
	return keys.Without(retired)
}

// NoteRetirement : une version signée par la clé de secours retire la
// courante (R-B2-10). keys sont celles qui ont vérifié signed ; la courante
// est ajoutée à la note de stateDir, à jamais. Une version signée par la
// courante ne note rien. Elle rend vrai si elle vient de retirer la
// courante : une clé déjà notée ne compte pas (FloorOnceInstalled).
func NoteRetirement(stateDir *os.Root, signed Release, keys Keys) (bool, error) {
	if !signed.ByBackup {
		return false, nil
	}
	return RetireKey(stateDir, keys.Current)
}

// RetireKey ajoute key à la note de stateDir, à jamais ; vrai si elle n'y
// était pas. La note de l'agent, celle du serveur et celle de root (R-DROIT-10)
// s'écrivent ainsi : la note qui compte est celle du compte qui vérifie.
func RetireKey(stateDir *os.Root, key PublicKey) (bool, error) {
	retired, err := RetiredKeys(stateDir)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(retired, key.Equal) {
		return false, nil
	}
	var text strings.Builder
	for _, kept := range append(retired, key) {
		text.WriteString(kept.String() + "\n")
	}
	if err := fsx.WriteAtomic(stateDir, brand.RetiredKeysFile, []byte(text.String()), retiredKeysMode); err != nil {
		return false, fmt.Errorf("retire release key: %w", err)
	}
	return true, nil
}

// FloorOnceInstalled est le plancher que laisse l'installation de installed
// (R-B2-11) : son plancher signé, ou sa propre version quand l'installation
// vient de retirer une clé (retiredKey) : on ne revient pas sous la remède,
// qu'elle porte « floor » ou non. Deux faits alimentent retiredKey :
// NoteRetirement (l'agent) et currentKeyRetired (kagu upgrade, quand la note
// retire déjà la clé courante). Il se déduit du fait signé, jamais de l'ordre.
func (installed Release) FloorOnceInstalled(retiredKey bool) Version {
	if retiredKey {
		return installed.Version
	}
	return installed.Floor
}

// RetiredKeys lit la note de stateDir : les clés que des versions de secours
// ont retirées, dans l'ordre de leur retrait. Sans note, aucune.
func RetiredKeys(stateDir *os.Root) ([]PublicKey, error) {
	text, err := stateDir.ReadFile(brand.RetiredKeysFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRetiredKeysUnreadable, err)
	}
	var retired []PublicKey
	for _, line := range strings.Fields(string(text)) {
		key, err := ParsePublicKey(line)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrRetiredKeysUnreadable, err)
		}
		retired = append(retired, key)
	}
	return retired, nil
}

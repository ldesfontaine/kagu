package gate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/fsx"
)

// Les ordres que la porte a servis (R-A5-4) : sa propre liste de run_id, dans
// un dossier à root, que l'agent ne lit ni n'écrit. Un run_id revu est
// refusé. La liste est purgée après l'échéance de chaque ordre ; elle garde
// aussi l'horizon, l'heure de la dernière purge : un ordre dont l'échéance
// est antérieure à l'horizon est refusé, même si son run_id n'est plus dans
// la liste, car la purge a pu l'oublier. Une horloge reculée (NTP n'est pas
// authentifié) ne fait donc pas revivre un ordre gardé (N-F5).

const (
	servedFile = "served.json"
	servedLock = "served.lock"
	// La liste tient en quelques lignes par ordre servi, purgées à l'échéance.
	maxServedBytes = 8 << 20
	stateDirMode   = 0o700
	servedFileMode = 0o600
)

var (
	// ErrReplayed : ce run_id a déjà été servi.
	ErrReplayed = errors.New("gate: run already served")
	// ErrBeforeHorizon : l'échéance de l'ordre précède la dernière purge de la
	// liste ; le run_id a pu être servi puis oublié.
	ErrBeforeHorizon = errors.New("gate: order expires before the last purge of the served runs")
	// ErrStateUnwritable : la liste ne se lit pas ou ne s'écrit pas (disque
	// plein, dossier qui n'est pas à root). Rien ne s'exécute sans trace.
	ErrStateUnwritable = errors.New("gate: the served runs cannot be kept")
)

// Served est la liste des ordres servis, dans le dossier d'état de la porte.
type Served struct {
	// Dir est brand.GateStateDir : à root, 0700.
	Dir string
	// Owner est l'uid à qui Dir doit appartenir : root. Un test donne le sien.
	Owner uint32
}

// servedState est le fichier : l'horizon (secondes Unix) et, par run_id,
// l'échéance de l'ordre.
type servedState struct {
	Horizon int64            `json:"horizon"`
	Runs    map[string]int64 `json:"runs"`
}

// Admit note que runID, dont l'ordre expire à notAfter (secondes Unix), est
// servi à l'instant now, et refuse un ordre déjà servi ou antérieur à
// l'horizon. La liste est écrite avant de rendre : un ordre exécuté ne se
// rejoue plus, même après un redémarrage. Les processus de la porte (un par
// connexion) se la disputent sous un verrou.
func (s Served) Admit(runID string, notAfter int64, now time.Time) error {
	dir, err := OpenStateDir(s.Dir, s.Owner)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStateUnwritable, err)
	}
	defer dir.Close()
	unlock, err := fsx.Lock(dir, servedLock, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStateUnwritable, err)
	}
	defer unlock()
	state, err := readServed(dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStateUnwritable, err)
	}
	purged := state.purge(now.Unix())
	switch {
	case notAfter <= state.Horizon:
		// La purge de cette passe est écrite quand même : l'horizon ne recule pas.
		return errors.Join(ErrBeforeHorizon, s.keepIf(dir, state, purged))
	case state.has(runID):
		return errors.Join(ErrReplayed, s.keepIf(dir, state, purged))
	}
	state.Runs[runID] = notAfter
	if err := writeServed(dir, state); err != nil {
		return fmt.Errorf("%w: %w", ErrStateUnwritable, err)
	}
	return nil
}

// keepIf écrit la liste purgée si la purge a retiré quelque chose.
func (s Served) keepIf(dir *os.Root, state servedState, purged bool) error {
	if !purged {
		return nil
	}
	if err := writeServed(dir, state); err != nil {
		return fmt.Errorf("%w: %w", ErrStateUnwritable, err)
	}
	return nil
}

// purge retire les ordres dont l'échéance est passée et monte l'horizon à
// now : tout ordre oublié a une échéance au plus égale à l'horizon. Rend vrai
// si quelque chose a été retiré.
func (state *servedState) purge(now int64) bool {
	removed := false
	for runID, notAfter := range state.Runs {
		if notAfter <= now {
			delete(state.Runs, runID)
			removed = true
		}
	}
	if removed {
		state.Horizon = max(state.Horizon, now)
	}
	return removed
}

func (state servedState) has(runID string) bool {
	_, served := state.Runs[runID]
	return served
}

// OpenStateDir ouvre le dossier d'état de la porte, créé s'il manque, après
// avoir jugé celui qui est ouvert : un dossier, à owner, fermé aux autres. Un
// dossier que le compte de l'agent aurait préparé ne vaut rien. La liste des
// ordres servis et le plancher de la copie de root y vivent.
func OpenStateDir(path string, owner uint32) (*os.Root, error) {
	if err := os.MkdirAll(path, stateDirMode); err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat(".")
	if err != nil {
		_ = dir.Close()
		return nil, err
	}
	raw, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || raw.Uid != owner || info.Mode().Perm()&0o077 != 0 {
		_ = dir.Close()
		return nil, fmt.Errorf("%s is not a directory of its owner closed to the others", path)
	}
	return dir, nil
}

// readServed lit la liste ; sans fichier, elle est vide. Un fichier qui ne se
// lit pas n'est pas une liste vide : ce serait tout rejouer.
func readServed(dir *os.Root) (servedState, error) {
	file, err := dir.Open(servedFile)
	if errors.Is(err, fs.ErrNotExist) {
		return servedState{Runs: map[string]int64{}}, nil
	}
	if err != nil {
		return servedState{}, err
	}
	defer file.Close()
	content, err := fsx.ReadLimited(file, maxServedBytes)
	if err != nil {
		return servedState{}, err
	}
	var state servedState
	if err := json.Unmarshal(content, &state); err != nil {
		return servedState{}, fmt.Errorf("read the served runs: %w", err)
	}
	if state.Runs == nil {
		state.Runs = map[string]int64{}
	}
	return state, nil
}

func writeServed(dir *os.Root, state servedState) error {
	content, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(dir, servedFile, content, servedFileMode)
}

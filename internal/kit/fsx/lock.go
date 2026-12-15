package fsx

import (
	"fmt"
	"os"
	"syscall"
)

// lockMode : un fichier de verrou n'est lisible que de son propriétaire.
const lockMode = 0o600

// Lock prend le verrou exclusif d'un fichier que deux écrivains pourraient
// réécrire ensemble (flock sur name, un fichier à côté, 0600) ; unlock le
// rend. Le verrou tombe avec le processus. Créé par root, un verrou peut
// appartenir à owner (nil : à qui le crée) : sans quoi le compte qui doit le
// prendre ne pourrait plus l'ouvrir.
func Lock(dir *os.Root, name string, owner *Owner) (unlock func(), err error) {
	lock, err := dir.OpenFile(name, os.O_RDWR|os.O_CREATE, lockMode)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", name, err)
	}
	if owner != nil {
		if err := lock.Chown(owner.UID, owner.GID); err != nil {
			_ = lock.Close()
			return nil, fmt.Errorf("chown lock %s: %w", name, err)
		}
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil { // #nosec G115 -- un descripteur tient dans un int.
		_ = lock.Close()
		return nil, fmt.Errorf("lock %s: %w", name, err)
	}
	return func() { _ = lock.Close() }, nil
}

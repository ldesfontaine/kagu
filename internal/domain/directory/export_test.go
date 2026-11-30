package directory

import (
	"context"
	"time"
)

// Les tests de l'annuaire lancent le verdict d'après un déploiement sur place et
// règlent l'attente entre deux tours.
func (d *Directory) RunBackgroundInline() {
	d.spawn = func(work func()) { work() }
}

func (d *Directory) SetPause(pause func(ctx context.Context, delay time.Duration) bool) {
	d.pause = pause
}

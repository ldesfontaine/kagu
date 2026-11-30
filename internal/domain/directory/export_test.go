package directory

import (
	"context"
	"time"
)

// Les tests de l'annuaire lancent le verdict d'après un déploiement sur place et
// règlent l'attente entre deux tours.
func (d *Directory) RunBackgroundInline() {
	d.spawn = func(work func(ctx context.Context)) { work(context.Background()) }
}

// RunBackgroundWith lance le travail avec ce contexte : celui de serve.
func (d *Directory) RunBackgroundWith(ctx context.Context) {
	d.spawn = func(work func(ctx context.Context)) { work(ctx) }
}

func (d *Directory) SetPause(pause func(ctx context.Context, delay time.Duration) bool) {
	d.pause = pause
}

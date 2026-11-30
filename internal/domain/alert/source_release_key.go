package alert

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/release"
)

// releaseKeyCheckPeriod : la lecture ne coûte que celle d'un petit fichier ;
// une minute rattrape aussi bien `serve` qui importe que `release import`
// lancé à la main, que le serveur ne voit pas passer.
const releaseKeyCheckPeriod = time.Minute

// ReleaseKeyWatch suit la note des clés de version retirées (R-B2-10). Une
// version de secours en a retiré une : l'alerte s'ouvre, une par clé, et
// elle ne se résout jamais, la note ne se vide pas. L'opérateur la lit
// (acquittement) ; elle reste dans « À traiter » tant qu'elle est ouverte.
type ReleaseKeyWatch struct {
	alerts *Engine
	// retired lit la note : release.RetiredKeys sur state_dir en production.
	retired    func() ([]release.PublicKey, error)
	readFailed bool
}

func NewReleaseKeyWatch(alerts *Engine, retired func() ([]release.PublicKey, error)) *ReleaseKeyWatch {
	return &ReleaseKeyWatch{alerts: alerts, retired: retired}
}

// Check lit la note une fois et ouvre l'alerte de chaque clé retirée. Une
// note illisible ne change rien : elle se journalise une fois, et rien n'est
// cru tant qu'elle n'est pas réparée (release.ErrRetiredKeysUnreadable).
func (w *ReleaseKeyWatch) Check(ctx context.Context) {
	keys, err := w.retired()
	if err != nil {
		if !w.readFailed {
			w.alerts.logger.Warn("read retired release keys", "error", err)
		}
		w.readFailed = true
		return
	}
	w.readFailed = false
	for _, key := range keys {
		w.alerts.Open(ctx, Fact{
			Kind:     KindReleaseKeyRetired,
			Severity: SeverityAttention,
			Object:   ReleaseKeyObject(key),
			Details:  Details{Target: key.ID()},
		})
	}
}

// ReleaseKeyObject est l'objet de l'alerte d'une clé retirée.
func ReleaseKeyObject(key release.PublicKey) Object {
	return Object{Kind: ObjectServer, ID: "release-key:" + key.ID(), Name: key.ID()}
}

// Watch lit la note au départ, puis chaque minute.
func (w *ReleaseKeyWatch) Watch(ctx context.Context) {
	w.Check(ctx)
	ticker := time.NewTicker(releaseKeyCheckPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Check(ctx)
		}
	}
}

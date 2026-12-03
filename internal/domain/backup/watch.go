package backup

import (
	"context"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
)

// Watch est la boucle de fond : toutes les quinze minutes, un plan est-il
// dû ? Un serveur arrêté à l'heure de la nuit rattrape à son retour.
func (s *Service) Watch(ctx context.Context) {
	// Un plan machine lancé à la main court encore : la base ne ferme pas
	// dessous.
	defer s.WaitBackground()
	ticker := time.NewTicker(watchPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RunIfDue(ctx)
		}
	}
}

// RunIfDue lance les sauvegardes des plans dus, l'un après l'autre, sous
// l'acteur « backup » : c'est une règle du serveur qui l'a décidé, pas
// l'opérateur. Le refus d'un plan n'arrête pas les suivants. Le plan de la base
// que porte une destination externe n'est pas lancé ici : sa nuit est menée
// une seule fois, par le porteur (archive puis dossier).
func (s *Service) RunIfDue(ctx context.Context) {
	plans, err := s.store.ListBackupPlans(ctx)
	if err != nil {
		s.logger.Error("list backup plans", "error", err)
		return
	}
	for _, plan := range plans {
		if !s.isDue(ctx, plan.Subject) || s.isCarried(ctx, plan.Subject) {
			continue
		}
		if _, err := s.run(audit.WithActor(ctx, audit.Rule("backup")), plan.Subject); err != nil && ctx.Err() == nil {
			s.logRun(plan.Subject, err)
		}
	}
}

// isDue relit le plan avant de le lancer : un plan machine précédent dure des
// heures, et un autre passage a pu faire celui-ci, ou le supprimer.
func (s *Service) isDue(ctx context.Context, subject string) bool {
	plan, err := s.store.GetBackupPlan(ctx, subject)
	if err != nil {
		return false
	}
	return s.night.Due(s.now(), plan.LastAttemptAt)
}

func (s *Service) logRun(subject string, err error) {
	if _, isRefusal := refusal.KeyOf(err); isRefusal {
		s.logger.Warn("nightly backup refused", "subject", subject, "error", err)
		return
	}
	s.logger.Error("nightly backup failed", "subject", subject, "error", err)
}

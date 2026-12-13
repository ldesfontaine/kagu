package agent

import (
	"context"
	"log/slog"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/osupdate"
	"github.com/ldesfontaine/kagu/internal/kit/wait"
)

// Les mises à jour du système se relisent toutes les six heures : une faille
// publiée le matin s'affiche au plus six heures plus tard. Lecture seule,
// aucun droit demandé : apt-get simule sans verrou, sous le compte de l'agent.
// La lecture est bornée (osupdate.Exec) : un Pi lent ne retient pas la boucle.
const osUpdatesPeriod = 6 * time.Hour

// osUpdatesLoop relève les mises à jour au démarrage puis à chaque période,
// jusqu'à l'arrêt de l'agent. Le relevé vit à part du flux : une coupure ne
// l'arrête pas. Le journal ne dit que des comptes, jamais un nom de paquet.
func osUpdatesLoop(ctx context.Context, read func(context.Context) osupdate.Report, reports *osUpdateReports, period time.Duration, logger *slog.Logger) {
	for {
		report := read(ctx)
		if reports.update(report) {
			logger.Info("os updates read", "package_manager", report.PackageManager, "failed", report.Failed, "reason", report.Reason, "pending", report.Pending, "security", report.Security)
		}
		if !wait.For(ctx, period) {
			return
		}
	}
}

// readOSUpdates lit la vraie machine.
func readOSUpdates(ctx context.Context) osupdate.Report {
	return osupdate.Read(ctx, osupdate.Exec, osupdate.SystemPaths())
}

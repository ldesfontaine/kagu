package agent

import (
	"context"
	"log/slog"
	"reflect"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/kit/wait"
)

// La table des connexions de l'hôte se relit toutes les quinze secondes : un
// instantané manque ce qui dure moins que sa période, et un client qui revient
// toutes les minutes doit y tomber. Lecture seule, par hostconn, aucun
// droit demandé : tout compte la lit.
const connectionsPeriod = 15 * time.Second

// connectionsHeartbeat : un rapport inchangé repart quand même à cette cadence.
// Le serveur avance la dernière vue de ce que le rapport porte ; sans cela, une
// connexion qui dure passerait pour « ancienne ».
const connectionsHeartbeat = time.Minute

// connectionsLoop relit la table au démarrage puis à chaque période, jusqu'à
// l'arrêt de l'agent. La lecture vit à part du flux : une coupure ne l'arrête
// pas. Chaque lecture livrée porte son instant (ReadAt) : un rapport redit à
// l'ouverture d'un flux garde le sien, et le serveur ne le compte pas deux
// fois ; la lecture du battement, elle, est une lecture neuve. Le journal ne
// dit que des comptes, jamais un port, un compte ou une adresse.
func connectionsLoop(ctx context.Context, read func() hostconn.Report, reports *connectionReports, period, heartbeat time.Duration, logger *slog.Logger) {
	lastDelivery := time.Now()
	var previous *hostconn.Report
	for {
		report := read()
		changed := previous == nil || !sameReading(*previous, report)
		previous = &report
		if changed || time.Since(lastDelivery) >= heartbeat {
			delivered := report
			delivered.ReadAt = time.Now().UTC()
			reports.update(delivered)
			lastDelivery = time.Now()
			if changed {
				logger.Info("host connections read", "available", report.Available, "connections", len(report.Connections))
			}
		}
		if !wait.For(ctx, period) {
			return
		}
	}
}

// sameReading dit si deux lectures disent la même chose, leur date mise à part.
func sameReading(before, after hostconn.Report) bool {
	before.ReadAt, after.ReadAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(before, after)
}

// readConnections lit la vraie machine.
func readConnections() hostconn.Report {
	return hostconn.Read(hostconn.Local())
}

package backup

import (
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/schedule"
)

// Due ouvre la règle du rythme aux tests de backup_test, qui ne peuvent pas
// être internes (le banc de test importe le store, qui importe ce paquet) :
// la nuit par défaut, sur la dernière tentative du plan.
func Due(now time.Time, plan Plan) bool {
	return schedule.DefaultNight.Due(now, plan.LastAttemptAt)
}

// Settle attend la fin des passages menés en arrière-plan par RunNow.
func (s *Service) Settle() {
	s.background.Wait()
}

// CheckDestinationVersion ouvre le garde-fou sur l'agent de la destination à
// une version écrite en clair.
func CheckDestinationVersion(version string) error {
	return checkDestinationAgent(machine.Status{Machine: machine.Machine{Agent: machine.Agent{Version: version}}})
}

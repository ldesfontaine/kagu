// Package schedule dit quand revient une tâche de nuit : la règle de la
// sauvegarde des plans par archives et de restic, écrite une fois.
package schedule

import "time"

// Daily est l'heure du serveur (0 à 23) après laquelle la nuit fait sa
// tentative. Une heure de l'horloge, pas une durée depuis minuit : le jour
// d'un changement d'heure en compte une de plus ou de moins.
type Daily int

// DefaultNight est l'heure de la nuit quand le fichier de configuration
// n'en donne pas.
const DefaultNight Daily = 3

// Due dit si la nuit doit faire sa tentative : une par nuit, la première à
// partir de l'heure. Elle est due quand aucune tentative n'a eu lieu depuis
// la dernière heure passée, y compris celle d'hier si on n'y est pas encore :
// un serveur éteint à l'heure rattrape à son retour.
func (d Daily) Due(now, last time.Time) bool {
	return last.Before(d.lastThreshold(now))
}

// Next dit quand la nuit fera la tentative : au prochain passage si elle est
// due, sinon à la prochaine heure.
func (d Daily) Next(now, last time.Time) time.Time {
	if d.Due(now, last) {
		return now
	}
	return d.lastThreshold(now).AddDate(0, 0, 1)
}

func (d Daily) lastThreshold(now time.Time) time.Time {
	year, month, day := now.Date()
	threshold := time.Date(year, month, day, int(d), 0, 0, 0, now.Location())
	if now.Before(threshold) {
		threshold = time.Date(year, month, day-1, int(d), 0, 0, 0, now.Location())
	}
	return threshold
}

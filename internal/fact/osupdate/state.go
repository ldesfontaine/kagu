package osupdate

import "time"

// ListsStaleAfter : des listes de paquets plus vieilles ne donnent pas de
// compte (R-E1-5).
const ListsStaleAfter = 7 * 24 * time.Hour

// AlertAfter : une sécurité ou un redémarrage qui attend depuis ce temps
// ouvre son alerte (R-E1-9).
const AlertAfter = 7 * 24 * time.Hour

// State dit ce que le relevé permet d'affirmer. Aucun état ne dit « à jour » :
// un compte à zéro n'est qu'un compte (R-E1-5, R-E1-6).
type State string

const (
	// StateObserved : apt a été lu sur des listes fraîches ; les comptes valent.
	StateObserved State = "observed"
	// StateNotObserved : pas de relevé, pas d'apt, ou apt n'a rien rendu.
	StateNotObserved State = "not_observed"
	// StateListsStale : des listes trop vieilles, ou jamais rafraîchies ; aucun
	// compte n'est rendu.
	StateListsStale State = "lists_stale"
)

// StateAt juge le relevé à l'heure now : l'âge des listes se juge à la
// lecture, un agent muet vieillit son relevé.
func (s Snapshot) StateAt(now time.Time) State {
	switch {
	case s.ReportedAt.IsZero() || s.PackageManager == "" || s.Failed:
		return StateNotObserved
	case s.ListsRefreshedAt == 0 || now.Sub(time.Unix(s.ListsRefreshedAt, 0)) > ListsStaleAfter:
		return StateListsStale
	}
	return StateObserved
}

// CountsKnown dit si les comptes du relevé sont ceux d'apt : sans apt, ou en
// échec, ils sont inconnus et ne comptent ni pour ni contre la machine.
func (r Report) CountsKnown() bool {
	return r.PackageManager != "" && !r.Failed
}

// KernelKnown dit si le noyau a été lu : il ne dépend pas d'apt, mais une
// machine sans apt n'est pas lue du tout.
func (r Report) KernelKnown() bool {
	return r.PackageManager != ""
}

// Since rend depuis quand une attente dure : celle d'avant si elle continue,
// at si elle commence, zéro si elle finit. Quand le relevé ne dit rien de
// fiable (known faux), l'attente d'avant est gardée telle quelle.
func Since(previous, at int64, waiting, known bool) int64 {
	switch {
	case !known:
		return previous
	case !waiting:
		return 0
	case previous > 0:
		return previous
	}
	return at
}

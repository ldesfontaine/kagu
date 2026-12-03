package restic

import (
	"slices"

	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Le verdict de « Tester » se juge ici, une fois : l'agent rapporte des
// issues fermées, le serveur les juge, l'écran affiche (R-E3-14, R-E3-15).

// unlockedReasons : ce qui a manqué au verrou, dans l'ordre où l'écran le
// dit ; la première issue trouvée chez une source est la raison.
var unlockedReasons = []string{
	agentwire.WitnessVersionDeletable, agentwire.WitnessVersionsOff, agentwire.WitnessVersionsUnreadable, agentwire.WitnessInconclusive,
}

// judgeVerdict lit l'issue du témoin de chaque source et, avec deux sources
// ou plus, celle de son voisin. locked n'est vrai que si chaque source s'est
// vu refuser l'effacement de sa version ; scoped que si chaque source s'est vu
// refuser chacun des autres dépôts. Une liste qui répond fait single_machine ;
// un essai inconclusif, ou une seule source, laisse scoped non vérifié.
// L'écriture refusée du témoin n'est pas un verdict : le test échoue.
func judgeVerdict(witnesses, neighbours map[string]string) (Verdict, error) {
	var verdict Verdict
	if len(witnesses) == 0 {
		return verdict, nil
	}
	witnessed := outcomesOf(witnesses)
	if slices.Contains(witnessed, agentwire.WitnessWriteRefused) {
		return verdict, ErrDestinationWriteRefused
	}
	locked := true
	for _, reason := range unlockedReasons {
		if slices.Contains(witnessed, reason) {
			locked, verdict.UnlockedReason = false, reason
			break
		}
	}
	// Une issue hors de la liste (ou vide) ne vaut jamais un verrou.
	if locked && slices.ContainsFunc(witnessed, func(outcome string) bool { return outcome != agentwire.WitnessVersionProtected }) {
		locked, verdict.UnlockedReason = false, agentwire.WitnessInconclusive
	}
	verdict.Locked = new(locked)
	listed := outcomesOf(neighbours)
	switch {
	case len(listed) == 0:
	case slices.Contains(listed, agentwire.NeighbourListed):
		verdict.Scoped, verdict.SingleMachine = new(false), new(true)
	case slices.ContainsFunc(listed, func(outcome string) bool { return outcome != agentwire.NeighbourRefused }):
	default:
		verdict.Scoped, verdict.SingleMachine = new(true), new(false)
	}
	return verdict, nil
}

func outcomesOf(bySource map[string]string) []string {
	outcomes := make([]string, 0, len(bySource))
	for _, outcome := range bySource {
		outcomes = append(outcomes, outcome)
	}
	return outcomes
}

// JudgeSources est la porte d'une destination (R-SAUV-9) : jugée ouvrir le
// dépôt des autres machines, elle ne sert qu'une machine. Avec `sources`
// sources (celles qu'elle a, ou qu'elle aurait après un ajout), deux ou plus
// la ferment : aucun ordre ne part vers aucune d'elles, aucune ne s'ajoute,
// « Tester » la dit refusée. Rien n'est effacé.
func (d Destination) JudgeSources(sources int) error {
	if d.Verdict.SingleMachine != nil && *d.Verdict.SingleMachine && sources >= 2 {
		return ErrDestinationSingleMachine
	}
	return nil
}

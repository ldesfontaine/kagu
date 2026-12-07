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

// UnlockedSFTP est la raison pour laquelle une destination SFTP n'est jamais
// verrouillée : un serveur SFTP n'a pas de version qu'une machine prise ne
// pourrait effacer. Elle n'est pas une issue du témoin, qu'aucune source ne joue.
const UnlockedSFTP = "sftp"

// judgeVerdict lit l'issue du témoin de chaque source et, avec deux sources
// ou plus, celle de son voisin. locked n'est vrai que si chaque source s'est
// vu refuser l'effacement de sa version ; scoped que si chaque source s'est vu
// refuser chacun des autres dépôts. Une liste qui répond fait single_machine ;
// un essai inconclusif, ou une seule source, laisse scoped non vérifié.
// L'écriture refusée du témoin n'est pas un verdict : le test échoue. Une
// destination SFTP n'a pas de témoin et n'est jamais verrouillée.
func judgeVerdict(kind string, witnesses, neighbours map[string]string) (Verdict, error) {
	var verdict Verdict
	if kind == DestinationKindSFTP {
		verdict.markNeverLocked()
		judgeScope(&verdict, neighbours)
		return verdict, nil
	}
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
	judgeScope(&verdict, neighbours)
	return verdict, nil
}

// markNeverLocked pose ce que le verrou dit d'un serveur SFTP, toujours.
func (v *Verdict) markNeverLocked() {
	v.Locked, v.UnlockedReason = new(false), UnlockedSFTP
}

// shownVerdict rend le verdict que la page montre : celui de « Tester », sauf chez
// SFTP, où le verrou n'a rien à prouver et se dit dès la création.
func (d Destination) shownVerdict() Verdict {
	verdict := d.Verdict
	if d.Kind == DestinationKindSFTP {
		verdict.markNeverLocked()
	}
	return verdict
}

// judgeScope lit l'issue du voisin de chaque source.
func judgeScope(verdict *Verdict, neighbours map[string]string) {
	listed := outcomesOf(neighbours)
	switch {
	case len(listed) == 0:
	case slices.Contains(listed, agentwire.NeighbourListed):
		verdict.Scoped, verdict.SingleMachine = new(false), new(true)
	case slices.ContainsFunc(listed, func(outcome string) bool { return outcome != agentwire.NeighbourRefused }):
	default:
		verdict.Scoped, verdict.SingleMachine = new(true), new(false)
	}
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

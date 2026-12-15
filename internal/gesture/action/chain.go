package action

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/step"
)

var (
	// ErrLinkFailed : un maillon de cet enchaînement a échoué, la chaîne
	// reste arrêtée.
	ErrLinkFailed = errors.New("action: a link of this chain failed")
	// ErrLinkInterrupted : serve s'est arrêté autour de l'envoi d'un maillon,
	// on ne sait pas si son ordre est parti ; la chaîne s'arrête plutôt que de
	// le renvoyer.
	ErrLinkInterrupted = fmt.Errorf("%w: interrupted around its sending", ErrLinkFailed)
)

// Link est un maillon d'un enchaînement d'ordres (brique B-2) : la clé de son
// étape, l'envoi de son ordre, et le jugement de son issue. Judge rend nil
// pour laisser partir le maillon suivant.
type Link struct {
	Key   step.Key
	Send  func(context.Context) (Run, error)
	Judge func(Run) error
}

// LinkStep est l'étape d'un maillon dans gesture_steps : son état, et le run
// de son ordre ; RunID vide tant que l'ordre n'est pas connu parti. Refusal
// est la clé du refus qui a empêché l'envoi, Names ce qu'il nomme (les
// variables qui manquent) : vides hors d'un envoi refusé.
type LinkStep struct {
	Key     step.Key
	State   step.State
	RunID   string
	Refusal string
	Names   []string
	At      time.Time
}

// Detail est ce que gesture_steps garde du refus : « clé nom,nom ». Les noms
// qui ne tiennent pas dans la borne du détail sont laissés, jamais coupés.
func (l LinkStep) Detail() string {
	if l.Refusal == "" {
		return ""
	}
	detail := l.Refusal
	for index, name := range l.Names {
		separator := " "
		if index > 0 {
			separator = ","
		}
		if len([]rune(detail+separator+name)) > step.MaxDetailRunes {
			break
		}
		detail += separator + name
	}
	return detail
}

// ReadDetail est l'inverse de Detail : la clé du refus et les noms gardés.
func ReadDetail(detail string) (refusalKey string, names []string) {
	refusalKey, list, found := strings.Cut(detail, " ")
	if found {
		names = strings.Split(list, ",")
	}
	return refusalKey, names
}

// Chain envoie les maillons un par un : l'étape de chacun s'écrit avant
// l'envoi, reçoit son run avant l'attente, puis l'issue est jugée ; un
// maillon jugé en échec arrête la chaîne. Le sujet nomme une exécution du
// geste (un identifiant frais, une version), jamais un objet stable :
// rappelée sous un sujet déjà fini, la chaîne n'envoie rien. Rappelée sous le
// même sujet après un redémarrage de serve, elle passe ce qui est fait,
// attend le run d'un maillon envoyé, et ne renvoie jamais un ordre : un
// maillon dont on ne sait pas si l'ordre est parti arrête la chaîne.
func (s *Service) Chain(ctx context.Context, subject string, links []Link) error {
	written, err := s.store.ChainSteps(ctx, subject)
	if err != nil {
		return fmt.Errorf("read chain steps: %w", err)
	}
	for _, link := range links {
		if err := s.followLink(ctx, subject, link, stepOf(written, link.Key)); err != nil {
			return fmt.Errorf("chain link %s: %w", link.Key, err)
		}
	}
	return nil
}

// followLink mène un maillon depuis ce que son étape dit de lui : rien (il
// part), envoyé (son run est relu), interrompu, fait ou échoué.
func (s *Service) followLink(ctx context.Context, subject string, link Link, written LinkStep) error {
	switch written.State {
	case step.StateDone:
		return nil
	case step.StateFailed:
		return ErrLinkFailed
	}
	// L'arrêt de serve annule ctx : ce qui suit un envoi s'écrit quand même.
	kept := context.WithoutCancel(ctx)
	runID := written.RunID
	switch {
	case written.State == step.StateRunning && runID == "":
		// Écrite avant l'envoi, jamais complétée : l'ordre est peut-être
		// parti. Le renvoyer en ferait un second ordre.
		return errors.Join(ErrLinkInterrupted, s.setLinkStep(kept, subject, link.Key, step.StateFailed, ""))
	case written.State == step.StateRunning:
		s.logger.Info("chain link resumed", "subject", subject, "key", string(link.Key), "run_id", runID)
	default:
		if err := s.setLinkStep(ctx, subject, link.Key, step.StateRunning, ""); err != nil {
			return err
		}
		run, err := link.Send(ctx)
		if err != nil {
			refused := LinkStep{Key: link.Key, State: step.StateFailed}
			refused.Refusal, _ = refusal.KeyOf(err)
			refused.Names = refusal.NamesOf(err)
			return errors.Join(err, s.writeLinkStep(kept, subject, refused))
		}
		// Écrit avant d'attendre : un arrêt pendant l'attente relit ce run au
		// redémarrage, il ne le renvoie pas.
		if err := s.setLinkStep(kept, subject, link.Key, step.StateRunning, run.ID); err != nil {
			return err
		}
		runID = run.ID
	}
	run, err := s.Wait(ctx, runID)
	if err != nil {
		return err
	}
	if err := link.Judge(run); err != nil {
		return errors.Join(err, s.setLinkStep(kept, subject, link.Key, step.StateFailed, run.ID))
	}
	return s.setLinkStep(kept, subject, link.Key, step.StateDone, run.ID)
}

// setLinkStep écrit l'étape d'un maillon avec le run de son ordre.
func (s *Service) setLinkStep(ctx context.Context, subject string, key step.Key, state step.State, runID string) error {
	return s.writeLinkStep(ctx, subject, LinkStep{Key: key, State: state, RunID: runID})
}

// writeLinkStep écrit l'étape donnée, à l'instant du jour.
func (s *Service) writeLinkStep(ctx context.Context, subject string, link LinkStep) error {
	link.At = s.now()
	if err := s.store.SetChainStep(ctx, subject, link); err != nil {
		return fmt.Errorf("write chain step: %w", err)
	}
	return nil
}

// stepOf rend l'étape écrite pour cette clé ; zéro si le maillon n'est jamais
// parti.
func stepOf(written []LinkStep, key step.Key) LinkStep {
	for _, candidate := range written {
		if candidate.Key == key {
			return candidate
		}
	}
	return LinkStep{}
}

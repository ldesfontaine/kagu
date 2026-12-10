package restic

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// « Tester » avance par étapes, chacune quand toutes les sources ont fini la
// précédente : la mise à disposition, l'objet témoin (R-E3-15, jamais chez
// SFTP, qui n'est jamais verrouillé), puis, avec
// deux sources ou plus, le voisin (R-E3-14) ; enfin le jugement. Les deux
// essais ne portent aucun secret : chaque source les joue avec SES
// identifiants, ceux de sa mise à disposition.

// probeStage est l'état d'une étape, celui de ses sources : une source en
// cours fait « en cours », un échec avant une réussite fait l'échec.
type probeStage struct {
	state  string
	reason string
}

func stageOf(states, reasons []string) probeStage {
	var stage probeStage
	for index, state := range states {
		switch {
		case state == StateSent || state == StateRunning:
			stage = probeStage{state: StateSent}
		case state != StateSucceeded && stage.state != StateSent:
			stage = probeStage{state: state, reason: reasons[index]}
		case stage.state == "":
			stage.state = StateSucceeded
		}
	}
	return stage
}

// advanceTest pose l'état de « Tester » et envoie l'étape suivante quand la
// précédente est finie partout. L'appelant tient s.testing : deux rapports
// simultanés n'envoient pas deux fois le même essai.
func (s *Service) advanceTest(ctx context.Context, destinationID string) error {
	destination, err := s.store.GetExternalDestination(ctx, destinationID)
	if err != nil {
		return err
	}
	listed, err := s.store.ListExternalSources(ctx)
	if err != nil {
		return fmt.Errorf("list external sources: %w", err)
	}
	outcome := s.nextTestStep(ruleContext(ctx), destination, sourcesOfDestination(listed, destinationID))
	outcome.At = s.now()
	if err := s.store.NoteExternalTest(ctx, destinationID, outcome); err != nil {
		return err
	}
	s.changed()
	return nil
}

func (s *Service) nextTestStep(ctx context.Context, destination Destination, sources []ExternalSource) TestOutcome {
	if err := destination.JudgeSources(len(sources)); err != nil {
		return refusedTest(err)
	}
	provision := probeStage{}
	if hasAnyProvision(sources) {
		provision = stageOf(statesOf(sources, func(source ExternalSource) (string, string) {
			return notTestedWhenEmpty(source.Provision.State, source.Provision.Reason)
		}))
	}
	if provision.state != StateSucceeded {
		return TestOutcome{State: provision.state, Reason: provision.reason}
	}
	witnesses, stage := map[string]string{}, probeStage{}
	if destination.Kind != DestinationKindSFTP {
		if witnesses, stage = s.probeStep(ctx, destination, sources, TestProbeWitness); stage.state != StateSucceeded {
			return TestOutcome{State: stage.state, Reason: stage.reason}
		}
	}
	neighbours := map[string]string{}
	if len(sources) >= 2 {
		if neighbours, stage = s.probeStep(ctx, destination, sources, TestProbeNeighbour); stage.state != StateSucceeded {
			return TestOutcome{State: stage.state, Reason: stage.reason}
		}
	}
	verdict, err := judgeVerdict(destination.Kind, witnesses, neighbours)
	if err != nil {
		return TestOutcome{State: StateFailed, Reason: refusalKey(err)}
	}
	if err := s.store.NoteExternalVerdict(ctx, destination.ID, verdict); err != nil {
		s.logger.Error("note external verdict", "destination_id", destination.ID, "error", err)
		return TestOutcome{State: StateFailed, Reason: reasonUnknown}
	}
	destination.Verdict = verdict
	if err := destination.JudgeSources(len(sources)); err != nil {
		return refusedTest(err)
	}
	return TestOutcome{State: StateSucceeded}
}

// probeStep envoie l'essai aux sources qui ne l'ont pas reçu, puis rend
// l'issue de chacune et l'état de l'étape.
func (s *Service) probeStep(ctx context.Context, destination Destination, sources []ExternalSource, probe TestProbe) (map[string]string, probeStage) {
	for index, source := range sources {
		if probeOf(source, probe).State != "" {
			continue
		}
		sources[index] = s.sendProbe(ctx, destination, sources, source, probe)
	}
	outcomes := map[string]string{}
	for _, source := range sources {
		outcomes[source.MachineID] = probeOf(source, probe).Outcome
	}
	return outcomes, stageOf(statesOf(sources, func(source ExternalSource) (string, string) {
		return probeOf(source, probe).State, probeOf(source, probe).Reason
	}))
}

// sendProbe envoie l'essai à une source, noté avec l'ordre (sendNoted), et
// suit sa fin. Le voisin porte les dépôts de TOUTES les autres sources (ARB-67 :
// toutes les paires). Un refus d'envoi se note sur la source : l'étape échoue
// avec lui.
func (s *Service) sendProbe(ctx context.Context, destination Destination, sources []ExternalSource, source ExternalSource, probe TestProbe) ExternalSource {
	run, err := s.sendProbeOrder(ctx, destination, sources, source, probe)
	outcome := ProbeOutcome{RunID: run.ID, State: StateSent}
	if err != nil {
		s.logger.Warn("external probe not sent", "destination_id", destination.ID, "source", source.MachineID, "probe", probe, "error", err)
		outcome = ProbeOutcome{State: StateRefused, Reason: refusalKey(err)}
		s.noteProbe(ctx, probe, source, outcome)
	}
	setProbe(&source, probe, outcome)
	if err == nil {
		followCtx := audit.WithActor(s.lifetime, audit.ActorFrom(ctx))
		s.background.Add(1)
		go func() {
			defer s.background.Done()
			s.followProbe(followCtx, probe, source, run)
		}()
	}
	return source
}

func (s *Service) sendProbeOrder(ctx context.Context, destination Destination, sources []ExternalSource, source ExternalSource, probe TestProbe) (action.Run, error) {
	status, err := s.machines.Get(ctx, source.MachineID)
	if err != nil {
		return action.Run{}, fmt.Errorf("get source machine: %w", err)
	}
	if err := judgeRepositoryRight(status, action.OrderEnd(s.now())); err != nil {
		return action.Run{}, err
	}
	kind, params := agentwire.KindResticExternalWitness, any(agentwire.ResticExternalWitnessParams{DestinationID: destination.ID})
	if probe == TestProbeNeighbour {
		kind, params = agentwire.KindResticExternalNeighbour, agentwire.ResticExternalNeighbourParams{
			DestinationID: destination.ID, NeighbourPaths: neighbourPathsOf(sources, source.MachineID),
		}
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return action.Run{}, fmt.Errorf("encode %s: %w", kind, err)
	}
	order := action.ServiceOrder{MachineID: source.MachineID, Kind: kind, Params: encoded}
	// Un ordre noté mais pas parti se dit par le refus que sendProbe note.
	return s.sendNoted(ctx, order, ErrSourceRightMissing, orderNote{
		sent: func(ctx context.Context, run action.Run) error {
			return s.store.NoteExternalProbe(ctx, probe, destination.ID, source.MachineID, ProbeOutcome{RunID: run.ID, State: StateSent})
		},
	})
}

// neighbourPathsOf rend les dépôts que la source essaie : ceux de TOUTES les
// autres sources (ARB-67), jamais le sien. Un anneau n'en éprouverait qu'un.
func neighbourPathsOf(sources []ExternalSource, machineID string) []string {
	var others []string
	for _, other := range sources {
		if other.MachineID != machineID {
			others = append(others, other.RepoPath)
		}
	}
	return others
}

// followProbe attend la fin de l'ordre : un ordre fini sans réponse de
// l'agent (expiré, non livré, délai dépassé) se note ici.
func (s *Service) followProbe(ctx context.Context, probe TestProbe, source ExternalSource, run action.Run) {
	waitCtx, cancel := context.WithTimeout(ctx, runWaitLimit)
	defer cancel()
	finished, err := s.sender.Wait(waitCtx, run.ID)
	if err != nil || !isServerFinished(finished) {
		return
	}
	latest, err := s.store.FindExternalSourceByProbeRun(ctx, probe, source.MachineID, run.ID)
	if err != nil || probeOf(latest, probe).State != StateSent {
		return
	}
	s.noteProbeAndAdvance(ctx, probe, latest, ProbeOutcome{RunID: run.ID, State: StateFailed, Reason: runReason(finished.State, finished.Reason)})
}

// recordProbeResult garde ce qu'une source a rapporté d'un essai, rattaché à
// l'ordre par son numéro ET sa machine : le rapport d'une autre machine, ou
// d'un ordre déjà clos, ne change rien. Rend vrai si le résultat était celui
// d'un essai.
func (s *Service) recordProbeResult(ctx context.Context, machineID string, result agentwire.ActionResult) bool {
	for _, probe := range []TestProbe{TestProbeWitness, TestProbeNeighbour} {
		source, err := s.store.FindExternalSourceByProbeRun(ctx, probe, machineID, result.RunID)
		if err != nil {
			continue
		}
		state := agentState(result.State)
		if state == StateRunning || probeOf(source, probe).State != StateSent {
			return true
		}
		outcome := ProbeOutcome{RunID: result.RunID, State: state, Reason: agentReason(result.Reason)}
		if state == StateSucceeded {
			outcome.Outcome = reportedOutcome(result, probe)
			if outcome.Outcome == "" {
				outcome.State, outcome.Reason = StateFailed, reasonUnknown
			}
		}
		s.noteProbeAndAdvance(ctx, probe, source, outcome)
		return true
	}
	return false
}

// reportedOutcome lit l'issue du rapport de l'essai, rejugée contre sa liste
// fermée ; hors liste, ou absente, elle est vide.
func reportedOutcome(result agentwire.ActionResult, probe TestProbe) string {
	if probe == TestProbeWitness && result.Witness != nil && result.Witness.Validate() == nil {
		return result.Witness.Outcome
	}
	if probe == TestProbeNeighbour && result.Neighbour != nil && result.Neighbour.Validate() == nil {
		return result.Neighbour.Outcome
	}
	return ""
}

func (s *Service) noteProbeAndAdvance(ctx context.Context, probe TestProbe, source ExternalSource, outcome ProbeOutcome) {
	s.testing.Lock()
	defer s.testing.Unlock()
	s.noteProbe(ctx, probe, source, outcome)
	if err := s.advanceTest(ctx, source.DestinationID); err != nil {
		s.logger.Error("advance external test", "destination_id", source.DestinationID, "error", err)
	}
}

func (s *Service) noteProbe(ctx context.Context, probe TestProbe, source ExternalSource, outcome ProbeOutcome) {
	if outcome.State == StateFailed || outcome.State == StateRefused {
		s.logger.Warn("external probe failed", "destination_id", source.DestinationID, "source", source.MachineID, "probe", probe, "reason", outcome.Reason)
	}
	if err := s.store.NoteExternalProbe(ctx, probe, source.DestinationID, source.MachineID, outcome); err != nil {
		s.logger.Error("note external probe", "destination_id", source.DestinationID, "error", err)
	}
}

func probeOf(source ExternalSource, probe TestProbe) ProbeOutcome {
	if probe == TestProbeNeighbour {
		return source.Neighbour
	}
	return source.Witness
}

func setProbe(source *ExternalSource, probe TestProbe, outcome ProbeOutcome) {
	if probe == TestProbeNeighbour {
		source.Neighbour = outcome
		return
	}
	source.Witness = outcome
}

func statesOf(sources []ExternalSource, of func(ExternalSource) (string, string)) ([]string, []string) {
	states, reasons := make([]string, len(sources)), make([]string, len(sources))
	for index, source := range sources {
		states[index], reasons[index] = of(source)
	}
	return states, reasons
}

// hasAnyProvision : une destination dont aucune source n'a rien reçu n'a
// jamais été testée.
func hasAnyProvision(sources []ExternalSource) bool {
	for _, source := range sources {
		if source.Provision.State != "" {
			return true
		}
	}
	return false
}

// notTestedWhenEmpty : une source qui n'a rien reçu quand les autres l'ont
// fait (ajoutée après le dernier test, ou que l'envoi n'a pas atteinte)
// empêche le test de conclure.
func notTestedWhenEmpty(state, reason string) (string, string) {
	if state == "" {
		return StateFailed, refusalKey(ErrDestinationNotTested)
	}
	return state, reason
}

func refusedTest(err error) TestOutcome {
	return TestOutcome{State: StateRefused, Reason: refusalKey(err)}
}

// refusalKey : la clé fermée d'un refus du domaine, ou « unknown ».
func refusalKey(err error) string {
	if key, ok := refusal.KeyOf(err); ok {
		return key
	}
	return reasonUnknown
}

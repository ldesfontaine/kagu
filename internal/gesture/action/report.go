package action

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/untrusted"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

// Record écrit ce que l'agent d'une machine rapporte de ses ordres, par la
// section actions de son signal. Un rapport hors des bornes du protocole
// est refusé en entier (ErrReportInvalid) ; un run inconnu, d'une autre
// machine ou déjà fini est ignoré : l'agent rejoue ce qu'une coupure a
// retenu, et une réponse arrivée après l'expiration ne la défait pas.
func (s *Service) Record(ctx context.Context, machineID string, report agentwire.ActionReport) error {
	results, err := readReport(report)
	if err != nil {
		return err
	}
	now := s.now()
	isChanged := false
	for _, result := range results {
		run, changed, err := s.store.ApplyRunResult(ctx, machineID, result, now)
		if err != nil {
			return fmt.Errorf("apply run result: %w", err)
		}
		if !changed {
			s.settleLateServiceReport(ctx, machineID, result)
			s.logger.Debug("run result ignored", "machine_id", machineID, "run_id", result.RunID, "state", string(result.State))
			continue
		}
		isChanged = true
		s.deliverAwaited(result)
		s.logger.Info("run result", "machine_id", machineID, "run_id", result.RunID, "state", string(result.State), "reason", result.Reason)
		if run.State == StateRefused {
			s.auditor.Record(ctx, refusedEvent(run))
		}
		// Un agent revenu à la version d'avant dit pourquoi : l'audit et
		// l'alerte, en plus du run fermé en échec.
		if run.State == StateFailed && isRollbackReport(run.Kind, result.Reason) {
			s.noteRollback(ctx, run)
		}
		s.settleServiceLife(ctx, run)
		// Une montée de version fermée : la version d'avant revient dans
		// l'annuaire si l'agent est revenu, et l'alerte suit.
		if run.Kind == agentwire.KindDockerUpdate {
			s.settleServiceUpdate(ctx, run, result)
		}
		// Un déploiement ou une montée réussis : le service peut avoir changé
		// de réponse, ses adresses se vérifient.
		if run.State == StateSucceeded && run.ServiceID != "" && s.deployed != nil &&
			(run.Kind == agentwire.KindDockerDeploy || run.Kind == agentwire.KindDockerUpdate) {
			s.deployed.ServiceDeployed(run.ServiceID)
		}
		// Un retour arrière manuel confirmé referme l'alerte de la machine.
		if run.Kind == agentwire.KindAgentRollback && run.State == StateSucceeded && s.alerter != nil {
			s.alerter.AgentUpdated(ctx, machineID)
		}
	}
	if isChanged {
		s.changed(machineID)
	}
	return nil
}

// readReport juge un rapport contre les bornes du protocole et le rend dans
// les types du composant.
func readReport(report agentwire.ActionReport) ([]Result, error) {
	if len(report.Results) > agentwire.MaxActionResults {
		return nil, fmt.Errorf("%w: %d results", ErrReportInvalid, len(report.Results))
	}
	results := make([]Result, 0, len(report.Results))
	for _, reported := range report.Results {
		result, err := readResult(reported)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func readResult(reported agentwire.ActionResult) (Result, error) {
	if reported.RunID == "" || len(reported.RunID) > maxRunIDBytes {
		return Result{}, fmt.Errorf("%w: run id", ErrReportInvalid)
	}
	state, ok := agentState(reported.State)
	if !ok {
		return Result{}, fmt.Errorf("%w: state %q", ErrReportInvalid, reported.State)
	}
	if !isReason(reported.Reason) {
		return Result{}, fmt.Errorf("%w: reason", ErrReportInvalid)
	}
	if len(reported.Output) > agentwire.MaxOutputLines {
		return Result{}, fmt.Errorf("%w: %d output lines", ErrReportInvalid, len(reported.Output))
	}
	output := make([]LogLine, 0, len(reported.Output))
	for _, line := range reported.Output {
		if (line.Stream != "stdout" && line.Stream != "stderr") || len(line.Line) > agentwire.MaxOutputLineBytes {
			return Result{}, fmt.Errorf("%w: output line", ErrReportInvalid)
		}
		// L'agent peut être pris : le serveur nettoie lui-même, chaque
		// caractère retiré devient U+FFFD et la perte se voit. U+FFFD pèse
		// jusqu'à trois fois l'octet remplacé : la ligne écrite se reborne.
		clean, stripped := untrusted.Strip(line.Line)
		clean = untrusted.Bound(clean, agentwire.MaxOutputLineBytes)
		output = append(output, LogLine{Stream: line.Stream, Line: clean, Stripped: stripped})
	}
	steps, err := readSteps(reported.Steps)
	if err != nil {
		return Result{}, err
	}
	journal, err := readJournal(reported.Journal)
	if err != nil {
		return Result{}, err
	}
	deploy, err := readDeploy(reported.Deploy)
	if err != nil {
		return Result{}, err
	}
	envNames, err := readEnvNames(reported.EnvNames)
	if err != nil {
		return Result{}, err
	}
	return Result{RunID: reported.RunID, State: state, Reason: reported.Reason, Output: output, Steps: steps, Journal: journal, Deploy: deploy, EnvNames: envNames}, nil
}

// readEnvNames juge les noms qu'a lus docker.env_names : MaxEnvNames au plus,
// chacun de la forme d'une variable, jamais « NOM=valeur » (D3 §5).
func readEnvNames(reported []string) ([]string, error) {
	if len(reported) > agentwire.MaxEnvNames {
		return nil, fmt.Errorf("%w: %d env names", ErrReportInvalid, len(reported))
	}
	for _, name := range reported {
		if !agentwire.IsComposeEnvKey(name) {
			return nil, fmt.Errorf("%w: env name", ErrReportInvalid)
		}
	}
	return reported, nil
}

// readDeploy juge la section deploy d'un déploiement (R-D2-1) et la rend ;
// nil sans section. Une unité porte le nom d'une unité, une empreinte la
// forme sha256:<64 hex>, un nom de l'.env la forme d'une variable : jamais
// « NOM=valeur » ni une longueur (D3 §5). Les sondes ne jugent qu'au
// serveur : un agent ne les invoque pas. Les noms vont au relevé des
// variables du service (T06-24), pas à la version.
func readDeploy(reported *agentwire.DeployReport) (*agentwire.DeployReport, error) {
	if reported == nil {
		return nil, nil
	}
	if len(reported.ImageDigests) > agentwire.MaxComposeUnits || len(reported.EnvNames) > agentwire.MaxEnvNames ||
		len(reported.Files) > agentwire.MaxConfFiles {
		return nil, fmt.Errorf("%w: deploy section too long", ErrReportInvalid)
	}
	for unit, digest := range reported.ImageDigests {
		if !shape.UnitName(unit) || !shape.Digest(digest) {
			return nil, fmt.Errorf("%w: image digest", ErrReportInvalid)
		}
	}
	if _, err := readEnvNames(reported.EnvNames); err != nil {
		return nil, err
	}
	for key, digest := range reported.Files {
		if !agentwire.IsFileKey(key) || !agentpolicy.IsDigest(digest) {
			return nil, fmt.Errorf("%w: file digest", ErrReportInvalid)
		}
	}
	switch reported.JudgedBy {
	case "", agentwire.JudgedByHealthcheck, agentwire.JudgedByStable:
	default:
		return nil, fmt.Errorf("%w: judged by", ErrReportInvalid)
	}
	return &agentwire.DeployReport{ImageDigests: reported.ImageDigests, JudgedBy: reported.JudgedBy, Files: reported.Files, EnvNames: reported.EnvNames, PreDeployRan: reported.PreDeployRan}, nil
}

// readSteps juge les étapes d'un run : au plus ce que le protocole porte,
// chacune passée par step.Clean.
func readSteps(reported []step.Step) ([]step.Step, error) {
	steps, ok := step.CleanAll(reported, agentwire.MaxActionSteps)
	if !ok {
		return nil, fmt.Errorf("%w: steps", ErrReportInvalid)
	}
	return steps, nil
}

// readJournal juge les lignes de journal d'une montée revenue en arrière : au
// plus ce que le protocole porte, de l'UTF-8 sans caractère de contrôle.
func readJournal(reported []string) ([]string, error) {
	if len(reported) > agentwire.MaxJournalLines {
		return nil, fmt.Errorf("%w: %d journal lines", ErrReportInvalid, len(reported))
	}
	total := 0
	for _, line := range reported {
		total += len(line)
		if total > agentwire.MaxJournalBytes || len(line) > agentwire.MaxOutputLineBytes || !isPrintable(line) {
			return nil, fmt.Errorf("%w: journal line", ErrReportInvalid)
		}
	}
	return reported, nil
}

func isPrintable(text string) bool {
	if !utf8.ValidString(text) {
		return false
	}
	for _, character := range text {
		if character < ' ' && character != '\t' || character == 0x7f {
			return false
		}
	}
	return true
}

// agentState : seuls ces quatre états viennent d'un agent.
func agentState(reported agentwire.ActionState) (State, bool) {
	switch reported {
	case agentwire.ActionAccepted:
		return StateAccepted, true
	case agentwire.ActionRefused:
		return StateRefused, true
	case agentwire.ActionSucceeded:
		return StateSucceeded, true
	case agentwire.ActionFailed:
		return StateFailed, true
	}
	return "", false
}

// isReason : du texte ASCII imprimable, court, sur une ligne. La liste des
// raisons vit chez l'agent ; le serveur garde ce qu'il reçoit tant que la
// forme tient, l'interface traduit ce qu'elle connaît.
func isReason(reason string) bool {
	if len(reason) > maxReasonBytes {
		return false
	}
	for _, character := range reason {
		if character < ' ' || character > '~' {
			return false
		}
	}
	return true
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/restic"
	"github.com/ldesfontaine/kagu/internal/fact/agentpolicy"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
)

const (
	// Toute la sauvegarde, rejeu compris, tient sous MaxRunDuration (une
	// heure, côté serveur), comme une production.
	resticBackupTimeout = 55 * time.Minute
	// Un échec se rejoue une fois (limite n° 2 : en écriture seule, un envoi
	// dont la réponse s'est perdue fait échouer la passe, la suivante passe).
	resticAttempts = 2
	// La fin de la sortie d'erreur de restic, filtrée, part dans le résultat.
	resticTailLines = 32
	// restic sort en 3 quand l'instantané est fait mais que des fichiers
	// n'ont pas pu être lus : la sauvegarde existe, incomplète.
	resticExitIncomplete = 3
	redactedSecret       = "[secret]"
)

// resticBackupJob est un ordre restic.backup jugé : tout ce que l'exécution
// lira de lui.
type resticBackupJob struct {
	// signed est l'ordre tel que l'agent l'a reçu : pour un invité, le client
	// que restic lance le présente à la porte root.
	signed agentwire.SignedOrder
	params agentwire.ResticBackupParams
	binary string
	// directory : le dossier du service, sous la racine de l'agent (portée
	// service) ; vide pour un invité.
	directory string
}

// readResticBackup juge l'ordre avant de l'accepter : sa forme, le droit
// backup.produce pour un invité, restic.docker pour des volumes ou des bases,
// restic présent, et pour un service son dossier sous la racine ; pour la base,
// le dossier des sauvegardes sous le dossier d'état. Un refus ne lance rien.
func readResticBackup(order judgedOrder, capabilities []agentpolicy.Capability, root, stateRoot string, checks hostChecks) (resticBackupJob, *agentwire.ActionResult) {
	refused := func(reason string) *agentwire.ActionResult {
		return &agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionRefused, Reason: reason}
	}
	params, ok := order.Params.(agentwire.ResticBackupParams)
	if !ok || params.Validate() != nil {
		return resticBackupJob{}, &agentwire.ActionResult{RunID: order.RunID, State: agentwire.ActionFailed, Reason: agentwire.ReasonBadOrder}
	}
	if params.Scope == agentwire.ResticScopeVM && !agentpolicy.CoversProducer(capabilities, agentpolicy.ProducerProxmoxVzdump) {
		return resticBackupJob{}, refused(agentwire.RightMissing(agentpolicy.CapabilityBackupProduce))
	}
	if needsDocker(params) && !agentpolicy.HasCapability(capabilities, agentpolicy.CapabilityResticDocker) {
		return resticBackupJob{}, refused(agentwire.RightMissing(agentpolicy.CapabilityResticDocker))
	}
	binary, err := checks.findRestic()
	if err != nil {
		return resticBackupJob{}, refused(agentwire.ReasonResticMissing)
	}
	job := resticBackupJob{signed: order.Signed, params: params, binary: binary}
	// Un service sans dossier (ses seuls volumes et bases) n'a pas cette partie.
	if params.Scope == agentwire.ResticScopeService && params.Service != "" {
		directory, reason := serviceDirectory(root, params.Service)
		if reason != "" {
			return resticBackupJob{}, refused(reason)
		}
		job.directory = directory
	}
	if params.Scope == agentwire.ResticScopeDatabase {
		directory, refusedAs := databaseDirectory(capabilities, stateRoot)
		if refusedAs != "" {
			return resticBackupJob{}, refused(refusedAs)
		}
		job.directory = directory
	}
	return job, nil
}

// databaseDirectory rend le dossier des sauvegardes de la base, sous le dossier
// d'état de l'agent : celui que son droit backup.receive couvre, jamais un
// chemin de l'ordre. Jugé étage par étage comme un dossier de service : un
// lien posé à sa place ne fait pas sauvegarder ce qu'il vise.
func databaseDirectory(capabilities []agentpolicy.Capability, stateRoot string) (string, string) {
	directory, reason := serviceDirectory(stateRoot, brand.AgentDatabaseBackupsName)
	if reason != "" {
		return "", reason
	}
	if _, covered := agentpolicy.CoveringPath(capabilities, agentpolicy.CapabilityBackupReceive, directory); !covered {
		return "", agentwire.RightMissing(agentpolicy.CapabilityBackupReceive)
	}
	return directory, ""
}

// serviceDirectory rend le chemin du dossier du service s'il existe, jugé
// étage par étage par serviceDir : un lien vers /etc ne fait pas sauvegarder
// /etc. La racine seule peut être un lien, posé par l'administrateur : elle
// est résolue d'abord. Les volumes nommés de Docker n'y sont pas : ce sont
// des parties à part.
func serviceDirectory(root, folder string) (string, string) {
	directory, exists, reason := lookServiceDirectory(root, folder)
	if reason == "" && !exists {
		reason = agentwire.ReasonServiceDirMissing
	}
	if reason != "" {
		return "", reason
	}
	return directory, ""
}

// absentServiceDirectory rend le chemin du dossier d'un service qui n'est pas
// encore sur cette machine (R-E3-11) : présent, il est refusé ; les étages qui
// existent se jugent comme ceux de serviceDirectory.
func absentServiceDirectory(root, folder string) (string, string) {
	directory, exists, reason := lookServiceDirectory(root, folder)
	if reason == "" && exists {
		reason = agentwire.ReasonPathExists
	}
	if reason != "" {
		return "", reason
	}
	return directory, ""
}

// lookServiceDirectory juge le dossier d'un service sous la racine résolue,
// étage par étage, et dit s'il existe.
func lookServiceDirectory(root, folder string) (directory string, exists bool, reason string) {
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, agentwire.ReasonServiceDirMissing
	}
	base, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return "", false, agentwire.ReasonServiceDirMissing
	}
	defer base.Close()
	dir, err := serviceDir(base, folder, openStages)
	var failed *orderError
	switch {
	case errors.As(err, &failed):
		return "", false, failed.reason
	case err != nil:
		return "", false, agentwire.ReasonPathUnwritable
	case dir != nil:
		_ = dir.Close()
		exists = true
	}
	return filepath.Join(resolvedRoot, filepath.FromSlash(folder)), exists, ""
}

// linkFiles sont les chemins absolus d'un lien que restic lit lui-même. s3 est
// le dépôt d'une destination externe, qui n'a ni fichier de dépôt ni
// certificat épinglé.
type linkFiles struct {
	repository, caCert, password, cache string
	s3                                  *restic.S3Repository
	sftp                                *restic.SFTPRepository
}

// resticOutcome est ce qu'une exécution de restic laisse : le résumé s'il est
// venu, la fin filtrée de sa sortie d'erreur.
type resticOutcome struct {
	summary restic.BackupSummary
	lines   []agentwire.OutputLine
}

// backup fait restic.backup, partie par partie. Avant chaque passe, la
// source sonde la cible (TCP puis TLS épinglé) : joignable, restic part en
// direct ; sinon il part par le relais du serveur, sans que ce soit un échec.
// Le résultat dit toujours le chemin pris et pourquoi.
func (s *resticSource) backup(ctx context.Context, job resticBackupJob, checks hostChecks) (agentwire.ResticRunReport, []agentwire.OutputLine, error) {
	ctx, cancel := context.WithTimeout(ctx, resticBackupTimeout)
	defer cancel()
	startedAt := s.now()
	parts, err := s.partsFor(ctx, job, checks)
	if err != nil {
		return agentwire.ResticRunReport{}, nil, err
	}
	if id, isExternal := agentwire.ExternalDestinationOf(job.params.Target); isExternal {
		if !s.claimExternal(id) {
			return agentwire.ResticRunReport{}, nil, refuseWith(agentwire.ReasonBusy, errors.New("the repository is busy"))
		}
		defer s.releaseExternal(id)
	}
	files, secrets, err := s.prepareRepository(job.params.Target)
	if isUntouched(err) {
		return agentwire.ResticRunReport{}, nil, err
	}
	if err != nil {
		return agentwire.ResticRunReport{}, nil, refuseWith(agentwire.ReasonPathUnwritable, err)
	}
	choice := s.runParts(ctx, job, parts, files)
	report := runReportOf(choice, parts, s.now().Sub(startedAt))
	return report, partsOutput(choice, parts, secrets), partsError(parts)
}

// partsFor rend ce que l'ordre sauvegarde : le flux de vzdump pour un
// invité, les parties d'un service sinon.
func (s *resticSource) partsFor(ctx context.Context, job resticBackupJob, checks hostChecks) ([]backupPart, error) {
	switch job.params.Scope {
	case agentwire.ResticScopeService:
		return s.serviceParts(ctx, job, checks)
	case agentwire.ResticScopeDatabase:
		return []backupPart{{report: agentwire.ResticPartReport{Kind: agentwire.ResticPartFolder}, directory: job.directory}}, nil
	}
	producer, environment, err := s.producerFor(job, checks)
	if err != nil {
		return nil, err
	}
	return []backupPart{{filename: guestFileName(job.params), producer: producer, producerEnv: environment}}, nil
}

// runParts lance les parties l'une après l'autre ; une passe rejoue celles
// qui ont échoué, sur un chemin rechoisi. Le chemin se choisit une fois par
// passe, le même pour toutes ses parties.
func (s *resticSource) runParts(ctx context.Context, job resticBackupJob, parts []backupPart, files linkFiles) restic.Choice {
	var choice restic.Choice
	for attempt := 1; attempt <= resticAttempts; attempt++ {
		choice = s.choosePath(ctx, job.params)
		s.logger.Info("restic path chosen", "target", job.params.Target, "path", choice.Path, "reason", choice.Reason, "attempt", attempt)
		for index := range parts {
			if parts[index].isPending() && ctx.Err() == nil {
				s.runPart(ctx, job, choice, files, &parts[index])
			}
		}
		if ctx.Err() != nil || !slices.ContainsFunc(parts, backupPart.isPending) {
			break
		}
	}
	// Une partie que l'arrêt a empêchée de partir a échoué.
	for index := range parts {
		if parts[index].isRunnable() && parts[index].report.State == "" {
			parts[index].report.State, parts[index].report.Reason = agentwire.ResticPartFailed, agentwire.ReasonResticFailed
		}
	}
	return choice
}

// runPart lance une partie et note ce qu'elle a donné.
func (s *resticSource) runPart(ctx context.Context, job resticBackupJob, choice restic.Choice, files linkFiles, part *backupPart) {
	outcome, err := s.runOnce(ctx, job, choice, files, *part)
	part.lines = outcome.lines
	if err != nil {
		part.report.State, part.report.Reason = agentwire.ResticPartFailed, failureReason(*part)
		part.report.BytesAdded, part.report.SnapshotID, part.snapshotID = 0, "", ""
		s.logger.Warn("restic part failed", "kind", part.report.Kind, "name", part.report.Name, "reason", part.report.Reason, "error", err)
		return
	}
	part.report.State, part.report.Reason = agentwire.ResticPartOK, ""
	part.report.BytesAdded, part.snapshotID = max(outcome.summary.DataAdded, 0), outcome.summary.SnapshotID
	if shape.Hex64(part.snapshotID) {
		part.report.SnapshotID = part.snapshotID
	}
	s.logger.Info("restic part saved", "kind", part.report.Kind, "name", part.report.Name)
}

// producerFor rend, pour un invité, la commande que restic lance et lit
// (--stdin-from-command) et l'environnement qu'elle reçoit en plus : le
// binaire de l'agent, qui présente l'ordre signé à la porte, demande vzdump
// sans compression et sort en erreur si vzdump échoue (StreamVzdump). Le
// droit se rejuge sur la machine avant de lancer.
func (s *resticSource) producerFor(job resticBackupJob, checks hostChecks) ([]string, []string, error) {
	if reason := producerReason(checks, agentpolicy.ProducerProxmoxVzdump); reason != "" {
		return nil, nil, refuseWith(reason, errors.New("the producer cannot run on this machine"))
	}
	binary, err := s.agentBinary()
	if err != nil || !filepath.IsAbs(binary) {
		return nil, nil, refuseWith(agentwire.ReasonProducerMissing, fmt.Errorf("the agent binary has no absolute path: %v", err))
	}
	order, err := gateOrderEnvironment(job.signed)
	if err != nil {
		return nil, nil, refuseWith(agentwire.ReasonBadOrder, err)
	}
	return []string{binary, "agent", machine.VzdumpStreamCommand}, []string{order}, nil
}

// guestFileName est le nom stable du flux d'un invité : restic déduplique
// d'une passe à l'autre.
func guestFileName(params agentwire.ResticBackupParams) string {
	extension := "vma"
	if params.GuestType == agentwire.GuestLXC {
		extension = "tar"
	}
	return "vzdump-" + params.GuestType + "-" + strconv.Itoa(params.VMID) + "." + extension
}

// choosePath rend le chemin de la passe : sondé pour une cible ; pour une
// destination externe, il n'y a rien à sonder, la source parle seule au
// stockage et le rapport dit « direct ».
func (s *resticSource) choosePath(ctx context.Context, params agentwire.ResticBackupParams) restic.Choice {
	return s.choosePathOf(ctx, params.Target, params.ForceRelay)
}

// choosePathOf est choosePath pour tout ordre qui vise un dépôt : la
// sauvegarde et la restauration.
func (s *resticSource) choosePathOf(ctx context.Context, target string, forceRelay bool) restic.Choice {
	if _, isExternal := agentwire.ExternalDestinationOf(target); isExternal {
		return restic.Choice{Path: agentwire.ResticPathDirect, Reason: agentwire.ResticReachable}
	}
	return restic.Choose(ctx, s.dialer, s.loadTarget(target), forceRelay)
}

// prepareRepository rend les fichiers du dépôt visé et ses secrets, à masquer
// dans toute sortie : ceux d'une destination externe, ou ceux du lien d'une cible.
func (s *resticSource) prepareRepository(target string) (linkFiles, []string, error) {
	id, isExternal := agentwire.ExternalDestinationOf(target)
	if !isExternal {
		return s.prepareLink(target)
	}
	repository, err := s.loadExternal(id)
	if err != nil {
		return linkFiles{}, nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	return linkFiles{password: repository.passwordFile, cache: repository.cacheDir, s3: repository.s3, sftp: repository.sftp}, repository.secrets, nil
}

// prepareLink rend les fichiers du lien et ses secrets, à masquer dans toute
// sortie. Sans les mots de passe de restic.provision, rien ne part.
func (s *resticSource) prepareLink(target string) (linkFiles, []string, error) {
	link, err := s.openLinkDir(target)
	if err != nil {
		return linkFiles{}, nil, err
	}
	defer link.Close()
	repoPassword, err := readLinkSecret(link, linkRepoPassword)
	if err != nil {
		return linkFiles{}, nil, refuseWith(agentwire.ReasonResticNotProvisioned, err)
	}
	secrets := []string{repoPassword}
	if restPassword, err := readLinkSecret(link, linkRESTPassword); err == nil {
		secrets = append(secrets, restPassword)
	}
	if err := link.Mkdir(linkCacheDir, resticDirMode); err != nil && !errors.Is(err, fs.ErrExist) {
		return linkFiles{}, nil, fmt.Errorf("create cache dir: %w", err)
	}
	base, err := absoluteStatePath(s.stateDir, resticDir, linksDir, target)
	if err != nil {
		return linkFiles{}, nil, err
	}
	files := linkFiles{
		repository: filepath.Join(base, linkRepositoryFile),
		caCert:     filepath.Join(base, linkCACertFile),
		password:   filepath.Join(base, linkRepoPassword),
		cache:      filepath.Join(base, linkCacheDir),
	}
	return files, secrets, nil
}

// runOnce lance restic une fois sur le chemin choisi ; un dépôt absent (la
// première sauvegarde) se crée, puis la sauvegarde repart, sans compter pour
// un rejeu.
func (s *resticSource) runOnce(ctx context.Context, job resticBackupJob, choice restic.Choice, files linkFiles, part backupPart) (resticOutcome, error) {
	repository, release, err := s.repositoryFor(choice, job.params.Target, files)
	if err != nil {
		return resticOutcome{}, err
	}
	defer release()
	command, err := part.command(job.binary, repository)
	if err != nil {
		return resticOutcome{}, err
	}
	outcome, code, err := s.execute(ctx, command)
	if err != nil || code != restic.ExitRepositoryMissing {
		return outcome, judgeExit(code, outcome, err)
	}
	init, err := restic.InitRepository(job.binary, repository)
	if err != nil {
		return outcome, err
	}
	initOutcome, initCode, err := s.execute(ctx, init)
	if err != nil {
		return initOutcome, fmt.Errorf("run restic init: %w", err)
	}
	if initCode != 0 {
		return initOutcome, fmt.Errorf("restic init exited with code %d", initCode)
	}
	outcome, code, err = s.execute(ctx, command)
	return outcome, judgeExit(code, outcome, err)
}

// judgeExit : une sauvegarde réussit quand restic sort en 0 ou 3 et a écrit
// son résumé.
func judgeExit(code int, outcome resticOutcome, err error) error {
	if err != nil {
		return fmt.Errorf("run restic: %w", err)
	}
	if (code == 0 || code == resticExitIncomplete) && outcome.summary.SnapshotID != "" {
		return nil
	}
	return fmt.Errorf("restic exited with code %d", code)
}

// repositoryFor rend le dépôt du chemin choisi. Par le relais, le mandataire
// local vit le temps d'une exécution ; release le ferme.
func (s *resticSource) repositoryFor(choice restic.Choice, target string, files linkFiles) (restic.Repository, func(), error) {
	repository := restic.Repository{Path: choice.Path, PasswordFile: files.password, CacheDir: files.cache}
	if files.s3 != nil {
		repository.Path, repository.S3 = restic.PathS3, files.s3
		return repository, func() {}, nil
	}
	if files.sftp != nil {
		repository.Path, repository.SFTP = restic.PathSFTP, files.sftp
		return repository, func() {}, nil
	}
	if choice.Path == agentwire.ResticPathDirect {
		repository.RepositoryFile, repository.CACertFile = files.repository, files.caCert
		return repository, func() {}, nil
	}
	if s.relay == nil {
		return restic.Repository{}, nil, errors.New("no relay to reach the target")
	}
	config, err := s.relay(target)
	if err != nil {
		return restic.Repository{}, nil, err
	}
	proxy := restic.NewProxy(config)
	proxyURL, err := proxy.Start()
	if err != nil {
		return restic.Repository{}, nil, err
	}
	repository.ProxyURL = proxyURL
	return repository, func() { _ = proxy.Close() }, nil
}

// execute lance restic ; la sortie standard ne sert qu'au résumé, la sortie
// d'erreur n'en garde que la fin, nettoyée.
func (s *resticSource) execute(ctx context.Context, command restic.Command) (resticOutcome, int, error) {
	summary := &summaryWriter{}
	tail := newLineTail(resticTailLines)
	code, err := s.runner.run(ctx, command, summary, tail.writer("stderr"))
	tail.flush()
	found, _ := summary.result()
	return resticOutcome{summary: found, lines: tail.lines()}, code, err
}

// runReportOf rend le bilan de l'exécution : le chemin, la somme de ce que
// les parties ont écrit, le dernier instantané réussi et, pour un service,
// le bilan de chaque partie. Un identifiant d'instantané hors forme est
// retiré plutôt que de faire refuser tout le résultat.
func runReportOf(choice restic.Choice, parts []backupPart, elapsed time.Duration) agentwire.ResticRunReport {
	report := choice.Report()
	for _, part := range parts {
		report.BytesAdded += part.report.BytesAdded
		if part.report.State == agentwire.ResticPartOK {
			report.SnapshotID = part.snapshotID
		}
		if part.report.Kind != "" {
			report.Parts = append(report.Parts, part.report)
		}
	}
	report.DurationSeconds = int64(elapsed.Seconds())
	if report.Validate() != nil {
		report.SnapshotID = ""
	}
	return report
}

// partsOutput rend la sortie de l'ordre : le chemin, puis pour chaque partie
// la fin filtrée de la sortie d'erreur de restic et son bilan. Les secrets
// du lien sont masqués ; ceux d'une base ne passent jamais par l'agent.
func partsOutput(choice restic.Choice, parts []backupPart, secrets []string) []agentwire.OutputLine {
	output := []agentwire.OutputLine{resticOutput("path " + choice.Path + " " + choice.Reason)}
	budget := partTailBudget(len(parts))
	for _, part := range parts {
		lines := part.lines[max(len(part.lines)-budget, 0):]
		output = append(output, redactLines(lines, secrets, redactedSecret)...)
		if line := part.statusLine(); line != "" {
			output = append(output, resticOutput(line))
		}
	}
	return output[:min(len(output), agentwire.MaxOutputLines)]
}

// partTailBudget partage les lignes d'un résultat entre les parties : une
// ligne de chemin, une de bilan par partie, le reste pour leur sortie.
func partTailBudget(count int) int {
	if count <= 1 {
		return resticTailLines
	}
	return max((agentwire.MaxOutputLines-1-count)/count, 0)
}

// statusLine dit ce qu'une partie a donné ; un invité ne dit que son
// instantané.
func (p backupPart) statusLine() string {
	label := p.label()
	switch {
	case p.report.State == agentwire.ResticPartOK && label == "":
		return "snapshot " + p.snapshotID
	case p.report.State == agentwire.ResticPartOK:
		return label + " snapshot " + p.snapshotID
	case label == "":
		return ""
	}
	return label + " " + p.report.State + " " + p.report.Reason
}

// partsError rend l'échec de l'ordre : la raison de la première partie en
// échec ; si aucune n'a rien sauvegardé, celle de la première ignorée.
func partsError(parts []backupPart) error {
	saved, skippedReason := false, ""
	for _, part := range parts {
		switch part.report.State {
		case agentwire.ResticPartFailed:
			return failWith(part.report.Reason, errors.New("a backup part failed"))
		case agentwire.ResticPartOK:
			saved = true
		case agentwire.ResticPartSkipped:
			if skippedReason == "" {
				skippedReason = part.report.Reason
			}
		}
	}
	if saved {
		return nil
	}
	if skippedReason == "" {
		skippedReason = agentwire.ReasonResticFailed
	}
	return failWith(skippedReason, errors.New("nothing was backed up"))
}

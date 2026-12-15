package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/agent"
	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/fsx"
	"github.com/ldesfontaine/kagu/internal/kit/lang"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

// kagu upgrade : monte le serveur de la machine Kagu à une version signée,
// en root (fiche B2). Lancé dans un terminal, il se relance dans une unité
// transitoire (systemd-run) qui survit à la session SSH ; la sortie suit dans
// le terminal tant qu'il est ouvert. Chaque étape se coche par step.Print et
// s'écrit dans son état (state.json) : --status le relit. Ce qui touche à
// state_dir passe par serve, sur sa socket de contrôle : root n'y écrit
// jamais (R-B2-2) ; au retour arrière, serve arrêté, c'est un enfant sous le
// compte du service (upgrade_rollback.go). Après « Serveur répond », la suite
// est jouée par le nouveau binaire : ses unités et son lanceur stable sont
// les siens.

const (
	// Ce que upgrade attend de health après le redémarrage (R-B2-3).
	upgradeWait = 60 * time.Second
	// Le téléchargement d'une version : deux binaires de quelques dizaines
	// de Mio.
	upgradeDownloadTimeout = 10 * time.Minute
	upgradeStateDirMode    = 0o755
	upgradeStateMode       = 0o600
	// La version vérifiée est publique : serve la lit pour l'importer.
	stagedDirMode  = 0o755
	stagedFileMode = 0o644
	// Les options internes : la commande relancée dans l'unité, puis la
	// suite jouée par le nouveau binaire.
	inUnitFlag = "in-unit"
	finishFlag = "finish"
	resumeFlag = "resume"
)

// upgradePaths : où upgrade lit et écrit. Chaque chemin se tire de brand ou
// de machine ; un test les place sous son dossier.
type upgradePaths struct {
	stateFile string
	// Les versions qui ont échoué ici (R-B2-14), hors de state.json.
	failedFile string
	lockFile   string
	// Le dossier de la version vérifiée, à côté de l'état.
	stagingDir     string
	setupStateFile string
	configFile     string
	binary         string
	previous       string
	unitDir        string
	guardPath      string
	agentStateDir  string
	// Le dossier de la politique, où root tient aussi sa liste des clés de
	// version retirées (brand.RootRetiredKeysPath).
	policyDir string
	// policyOwner : l'uid à qui ce dossier doit appartenir, root (0) ; un test
	// donne le sien.
	policyOwner uint32
	// gate est la copie de la porte root (gate_install.go) : upgrade la
	// recopie par le même chemin signé que « agent grant ».
	gate copyHost
	// system retire la porte vzdump provisoire (R-A5-9) ; un test donne le sien.
	system agent.System
}

func systemUpgradePaths() upgradePaths {
	return upgradePaths{
		stateFile: brand.UpgradeStateFile, failedFile: brand.UpgradeFailedFile, lockFile: brand.UpgradeLockPath, stagingDir: brand.UpgradeStateDir,
		setupStateFile: brand.SetupStateFile, configFile: brand.ConfigPath, binary: brand.InstalledBinary,
		previous: brand.PreviousBinary, unitDir: filepath.Dir(machine.ServerUnitFile), guardPath: brand.AgentGuardPath,
		agentStateDir: brand.AgentStateDir, policyDir: brand.AgentPolicyDir, gate: newCopyHost(""), system: agent.HostSystem{},
	}
}

// upgradeState est state.json : la version visée, les étapes cochées, les
// chemins. Root seul le lit (0600) ; il ne porte aucun secret.
type upgradeState struct {
	Running  string      `json:"running"`
	Target   string      `json:"target"`
	Binary   string      `json:"binary"`
	Previous string      `json:"previous"`
	StateDir string      `json:"state_dir"`
	Staged   string      `json:"staged"`
	Copy     string      `json:"copy,omitempty"`
	Steps    []step.Step `json:"steps"`
	Finished bool        `json:"finished"`
	// Root a dit oui, au clavier, à la migration de la politique : écrit
	// avant la relance, consommé par l'unité. Aucune option ne le pose.
	PolicyConsent bool `json:"policy_consent,omitempty"`
	// Le retour arrière a commencé : il ne se rejoue jamais (R-B2-3).
	RollbackStarted bool `json:"rollback_started,omitempty"`
	// La version visée retire la clé courante du binaire d'avant (R-B2-10),
	// par l'import de serve pendant la montée ou par un import d'avant : la
	// fin de la montée en tire le plancher (R-B2-11).
	RetiredKey bool `json:"retired_key,omitempty"`
}

// upgradeSystem est ce que upgrade demande à la machine ; un test en
// enregistre les gestes.
type upgradeSystem interface {
	// Run lance une commande du système (systemctl) et attend sa fin.
	Run(name string, args ...string) error
	// Journal rend le journal de l'unité depuis since, un message par ligne.
	Journal(unit string, since time.Time) (string, error)
	// FreeBytes : la place libre sous path pour un compte qui n'est pas
	// root (sans les blocs réservés à root).
	FreeBytes(path string) (uint64, error)
	// RunInUnit relance upgrade avec ces options dans son unité
	// transitoire, la sortie sur ce terminal, et attend sa fin.
	RunInUnit(args []string) error
	// HandOver remplace ce processus par binary avec ces options.
	HandOver(binary string, args []string) error
	// Account rend l'uid et le gid d'un compte du système ; found est faux
	// s'il n'existe pas.
	Account(name string) (account fsx.Owner, found bool, err error)
	// RunAsAccount lance args sous account, sans groupe en plus, et rend
	// ce qu'il a écrit.
	RunAsAccount(account fsx.Owner, args []string) (string, error)
}

// upgradeRun porte ce qu'une montée touche ; un test y met un faux système,
// ses chemins, ses clés et des attentes courtes.
type upgradeRun struct {
	out          io.Writer
	openTerminal terminalOpener
	text         lang.Catalog
	euid         int
	system       upgradeSystem
	paths        upgradePaths
	keys         func() (release.Keys, error)
	// La version de ce binaire.
	running string
	// L'adresse des versions, releases_url de config.toml.
	releaseBase string
	// Le transport des téléchargements ; nil, celui par défaut.
	transport  http.RoundTripper
	place      policyPlacer
	audit      func(message string) error
	wait, poll time.Duration
	// afterStep est appelé après chaque étape cochée ; nil en vrai.
	afterStep func(step.Key) error

	// --to et --from.
	to, from string
	state    upgradeState
	control  *controlClient
	verified release.Verified
	// La montée vient-elle de la bibliothèque de serve (rien à importer) ?
	fromLibrary bool
	// Le binaire de cette machine dans la version visée, tel que vérifié.
	newBinary []byte
	// Les versions qui ont échoué ici, et la plus haute que la recherche
	// a passée sans --to (R-B2-14).
	failed     failedVersions
	passedOver passedOverVersion
}

func runUpgrade(args []string) error {
	run := upgradeRun{
		out: os.Stdout, openTerminal: openControllingTerminal, euid: os.Geteuid(), system: hostUpgradeSystem{}, paths: systemUpgradePaths(),
		keys: release.TrustedPublicKeys, running: version.Number(),
		place: agent.SystemPolicyPlace, audit: auditToSystemJournal, wait: upgradeWait, poll: setupPoll,
	}
	return run.command(context.Background(), args)
}

func (r *upgradeRun) command(ctx context.Context, args []string) error {
	catalogs, err := lang.Load()
	if err != nil {
		return err
	}
	r.text = catalogs.For(lang.Default)
	flags := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	to := flags.String("to", "", "")
	from := flags.String("from", "", "")
	status := flags.Bool("status", false, "")
	inUnit := flags.Bool(inUnitFlag, false, "")
	finish := flags.Bool(finishFlag, false, "")
	resume := flags.Bool(resumeFlag, false, "")
	restoreDatabase := flags.Bool(restoreDatabaseFlag, false, "")
	if err := flags.Parse(args); err != nil {
		return &refusal{message: r.text.Get("upgrade.usage")}
	}
	// L'enfant du retour arrière, sous le compte du service : avant le
	// refus d'un autre compte que root.
	if *restoreDatabase && *inUnit {
		return r.restoreDatabase(flags.Args())
	}
	if flags.NArg() > 0 || *restoreDatabase || (*resume && (*to != "" || *from != "" || *status)) {
		return &refusal{message: r.text.Get("upgrade.usage")}
	}
	if r.euid != 0 {
		return rootOnlyRefusal(r.text)
	}
	if *status {
		return r.printStatus()
	}
	// Une montée qui tourne se dit par son verrou, avant que systemd ne
	// refuse une seconde unité du même nom.
	if !*inUnit {
		if err := r.refuseWhenLocked(); err != nil {
			return err
		}
	}
	if !*inUnit && *resume {
		return r.relaunchInUnit([]string{"--" + resumeFlag})
	}
	if !*inUnit {
		if err := r.askPolicyMigration(); err != nil {
			return err
		}
		args, err := startArgs(*to, *from)
		if err != nil {
			return err
		}
		return r.relaunchInUnit(args)
	}
	// Dans l'unité, la sortie est le terminal de systemd-run : la session
	// coupée, l'écrire échoue, et la montée continue (R-B2-5).
	signal.Ignore(syscall.SIGPIPE, syscall.SIGHUP)
	unlock, err := r.takeUpgradeLock()
	if err != nil {
		return err
	}
	if r.state, err = readStateFile[upgradeState](r.paths.stateFile); err != nil {
		unlock()
		return err
	}
	if *finish {
		defer unlock()
		return r.finish(ctx)
	}
	var handOver bool
	if *resume {
		handOver, err = r.resume(ctx)
	} else {
		handOver, err = r.startWithConsent(ctx, *to, *from)
	}
	// Le verrou tombe avant la passation : le nouveau binaire le reprend.
	unlock()
	if err != nil || !handOver {
		return err
	}
	return r.system.HandOver(r.state.Binary, []string{"--" + inUnitFlag, "--" + finishFlag})
}

// startArgs sont les options d'une montée relancée dans l'unité. --from se
// donne en chemin absolu : l'unité part de /.
func startArgs(to, from string) ([]string, error) {
	var args []string
	if to != "" {
		args = append(args, "--to", to)
	}
	if from != "" {
		folder, err := filepath.Abs(from)
		if err != nil {
			return nil, err
		}
		args = append(args, "--from", folder)
	}
	return args, nil
}

// relaunchInUnit relance la commande dans l'unité transitoire et rend son
// code de sortie.
func (r *upgradeRun) relaunchInUnit(args []string) error {
	err := r.system.RunInUnit(append([]string{"--" + inUnitFlag}, args...))
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return &exitStatus{code: exited.ExitCode()}
	}
	return err
}

// startWithConsent prend le oui de root à la migration de la politique,
// puis lance la montée.
func (r *upgradeRun) startWithConsent(ctx context.Context, to, from string) (handOver bool, err error) {
	consented, err := r.takePolicyConsent()
	if err != nil {
		return false, err
	}
	r.to, r.from = to, from
	return r.start(ctx, consented)
}

// start joue la montée jusqu'à « Serveur répond » ; handOver dit que la
// suite revient au nouveau binaire. Une montée arrêtée après « Binaire
// remplacé » ne se relance pas par-dessus : --resume la finit ou revient.
func (r *upgradeRun) start(ctx context.Context, policyConsent bool) (handOver bool, err error) {
	if r.interrupted() {
		r.printSteps()
		return false, &refusal{message: r.text.Format("upgrade.interrupted", r.state.Target)}
	}
	r.state = upgradeState{Running: r.running, PolicyConsent: policyConsent}
	fmt.Fprintln(r.out, r.text.Format("upgrade.title", r.running))
	fmt.Fprintln(r.out)
	handOver, err = r.runStepsOrRollBack(ctx, startSteps)
	if err == nil && !handOver && r.state.Target == "" {
		if nothingLeft := r.nothingLeftText(); nothingLeft != "" {
			fmt.Fprintln(r.out, nothingLeft)
		}
	}
	return handOver, err
}

// takePolicyConsent retire de state.json le oui de root à la migration, et le
// rend : la montée qui commence le garde pour sa fin (le nouveau binaire le
// relit dans l'état), aucune autre ne le retrouve.
func (r *upgradeRun) takePolicyConsent() (bool, error) {
	consented := r.state.PolicyConsent
	if !consented {
		return false, nil
	}
	r.state.PolicyConsent = false
	return true, r.saveState()
}

// recordPolicyConsent écrit le oui de root dans state.json, sous le verrou,
// juste avant la relance : c'est le seul chemin qui le pose.
func (r *upgradeRun) recordPolicyConsent() error {
	unlock, err := r.takeUpgradeLock()
	if err != nil {
		return err
	}
	defer unlock()
	if r.state, err = readStateFile[upgradeState](r.paths.stateFile); err != nil {
		return err
	}
	r.state.PolicyConsent = true
	return r.saveState()
}

// interrupted : une montée a remplacé le binaire sans finir ni revenir.
func (r *upgradeRun) interrupted() bool {
	return r.stepDone(step.UpgradeReplaced) && !r.state.Finished && !r.stepDone(step.UpgradeRolledBack)
}

// stepDone : la coche key est faite dans l'état.
func (r *upgradeRun) stepDone(key step.Key) bool {
	_, done := r.doneStep(key)
	return done
}

// doneStep rend la coche key de l'état quand elle est faite.
func (r *upgradeRun) doneStep(key step.Key) (step.Step, bool) {
	for _, checked := range r.state.Steps {
		if checked.Key == key && checked.State == step.StateDone {
			return checked, true
		}
	}
	return step.Step{}, false
}

// finish est la suite jouée par le nouveau binaire : il relit l'état, pose
// ses unités et son lanceur stable, efface l'ancien binaire s'il est sous le
// plancher, puis note la montée finie.
func (r *upgradeRun) finish(ctx context.Context) error {
	if r.state.Target != r.running || r.state.Finished {
		return &refusal{message: r.text.Format("upgrade.finish_mismatch", r.state.Target, r.running)}
	}
	done, err := r.runSteps(ctx, finishSteps)
	if err != nil || !done {
		return err
	}
	if err := r.erasePreviousBelowFloor(); err != nil {
		return err
	}
	if installed, err := release.ParseVersion(r.state.Target); err == nil {
		r.forgetFailedVersions(installed)
	}
	r.state.Finished = true
	if err := r.saveState(); err != nil {
		return err
	}
	if err := os.RemoveAll(r.state.Staged); err != nil {
		return err
	}
	fmt.Fprintln(r.out)
	fmt.Fprintln(r.out, r.text.Format("upgrade.done", r.state.Target))
	return nil
}

// erasePreviousBelowFloor efface l'ancien binaire quand la version d'où la
// montée est partie est sous le plancher de celle installée : son plancher
// signé, ou sa propre version si elle retire la clé courante du binaire
// d'avant (Release.FloorOnceInstalled, R-B2-10, R-B2-11). Jamais avant « Serveur
// répond » : le retour arrière automatique le relit. Déjà effacé, rien
// n'est à refaire.
func (r *upgradeRun) erasePreviousBelowFloor() error {
	running, err := release.ParseVersion(r.state.Running)
	if err != nil {
		return err
	}
	installed, err := r.readStaged()
	if err != nil {
		return err
	}
	floor := installed.FloorOnceInstalled(r.state.RetiredKey)
	if !release.IsBelowFloor(running, floor) {
		return nil
	}
	dir, err := os.OpenRoot(filepath.Dir(r.state.Previous))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Remove(filepath.Base(r.state.Previous)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := fsx.SyncDir(dir, "."); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "    %s\n", r.text.Format("upgrade.previous_erased", r.state.Previous, r.state.Running, floor))
	return nil
}

// upgradeStep est une coche de upgrade : sa clé et ce qui la fait.
type upgradeStep struct {
	key step.Key
	run func(r *upgradeRun, ctx context.Context) (step.State, string, error)
}

// runSteps joue chaque étape, la coche, l'écrit dans state.json, et s'arrête
// à la première en échec. done est faux quand il n'y a rien à monter : rien
// n'est écrit.
func (r *upgradeRun) runSteps(ctx context.Context, steps []upgradeStep) (done bool, err error) {
	for _, current := range steps {
		state, detail, err := current.run(r, ctx)
		if err != nil {
			reason, todo := explainStepFailure(err, r.text)
			// Un oui ne survit pas à une montée arrêtée.
			r.state.PolicyConsent = false
			r.check(current.key, step.StateFailed, reason)
			if r.state.Target != "" {
				if err := r.saveState(); err != nil {
					return false, err
				}
			}
			return false, &refusal{message: todo}
		}
		r.check(current.key, state, detail)
		if r.state.Target == "" {
			return false, nil
		}
		if err := r.saveState(); err != nil {
			return false, err
		}
		if r.afterStep != nil {
			if err := r.afterStep(current.key); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

func (r *upgradeRun) check(key step.Key, state step.State, detail string) {
	r.state.Steps = recordStep(r.out, r.text, r.state.Steps, key, state, detail)
}

// saveState écrit state.json d'un coup, à root, en 0600, dans le dossier de
// upgrade (root, 0755).
func (r *upgradeRun) saveState() error {
	dir, err := openUpgradeDir(filepath.Dir(r.paths.stateFile))
	if err != nil {
		return err
	}
	defer dir.Close()
	content, err := json.MarshalIndent(r.state, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteAtomic(dir, filepath.Base(r.paths.stateFile), append(content, '\n'), upgradeStateMode)
}

// openUpgradeDir ouvre le dossier de upgrade, créé s'il manque.
func openUpgradeDir(path string) (*os.Root, error) {
	if err := os.MkdirAll(path, upgradeStateDirMode); err != nil {
		return nil, err
	}
	return os.OpenRoot(path)
}

// printStatus dit où en est la dernière montée : ses coches, et si elle
// tourne encore (son verrou est tenu) ou s'est arrêtée.
func (r *upgradeRun) printStatus() error {
	state, err := readStateFile[upgradeState](r.paths.stateFile)
	if err != nil {
		return err
	}
	if state.Target == "" {
		fmt.Fprintln(r.out, r.text.Get("upgrade.status_none"))
		return nil
	}
	r.state = state
	fmt.Fprintln(r.out, r.text.Format("upgrade.status_title", state.Running, state.Target))
	fmt.Fprintln(r.out)
	r.printSteps()
	fmt.Fprintln(r.out)
	switch {
	case state.Finished:
		fmt.Fprintln(r.out, r.text.Format("upgrade.done", state.Target))
	case r.lockHeld():
		fmt.Fprintln(r.out, r.text.Get("upgrade.status_running"))
	default:
		fmt.Fprintln(r.out, r.text.Get("upgrade.status_stopped"))
	}
	return nil
}

func (r *upgradeRun) printSteps() {
	for _, checked := range r.state.Steps {
		step.Print(r.out, r.text, checked)
	}
}

// takeUpgradeLock prend le verrou des montées, ou refuse quand une autre le
// tient.
func (r *upgradeRun) takeUpgradeLock() (unlock func(), err error) {
	unlock, held, err := holdLock(r.paths.lockFile)
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, &refusal{message: r.text.Format("upgrade.locked", r.paths.lockFile)}
	}
	return unlock, nil
}

// refuseWhenLocked refuse quand une montée tient le verrou ; libre, il le
// relâche aussitôt : l'unité le reprend.
func (r *upgradeRun) refuseWhenLocked() error {
	unlock, err := r.takeUpgradeLock()
	if err != nil {
		return err
	}
	unlock()
	return nil
}

// lockHeld : une montée tient le verrou.
func (r *upgradeRun) lockHeld() bool {
	unlock, held, err := holdLock(r.paths.lockFile)
	if err != nil {
		return false
	}
	if held {
		unlock()
	}
	return !held
}

// hostUpgradeSystem est la vraie machine.
type hostUpgradeSystem struct {
	hostSetupSystem
}

// RunInUnit : systemd-run --pipe garde le terminal tant qu'il est ouvert ;
// l'unité, elle, ne dépend pas de lui. --collect l'efface même en échec,
// pour que la suivante reprenne son nom.
func (hostUpgradeSystem) RunInUnit(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command("systemd-run", upgradeUnitLine(self, args)...) // #nosec G204 -- ce binaire et ses propres options.
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	return command.Run()
}

// upgradeUnitLine sont les options de systemd-run qui relancent self upgrade
// dans l'unité transitoire.
func upgradeUnitLine(self string, args []string) []string {
	return append([]string{"--unit=" + brand.UpgradeUnit, "--pipe", "--wait", "--collect", "--quiet", "--", self, "upgrade"}, args...)
}

// RunAsAccount : l'enfant de root sous un autre compte, comme EnrollAgent.
func (hostUpgradeSystem) RunAsAccount(account fsx.Owner, args []string) (string, error) {
	return runAsAccount(account, args, nil)
}

// HandOver : exec garde le processus de l'unité, son terminal et son nom.
func (hostUpgradeSystem) HandOver(binary string, args []string) error {
	return syscall.Exec(binary, append([]string{binary, "upgrade"}, args...), os.Environ()) // #nosec G204 -- le binaire que upgrade vient de poser, vérifié.
}

// releaseClient télécharge à l'adresse des versions. Une redirection n'est
// suivie que vers une adresse https, comme install.sh (--proto-redir
// '=https'), dans la limite de dix ; l'intégrité vient de la signature.
func (r *upgradeRun) releaseClient() *http.Client {
	return &http.Client{
		Timeout:   upgradeDownloadTimeout,
		Transport: r.transport,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if request.URL.Scheme != "https" {
				return fmt.Errorf("%w: %s", errRedirectNotHTTPS, request.URL.Redacted())
			}
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			return nil
		},
	}
}

// maxRedirects est le plafond du client HTTP de Go par défaut.
const maxRedirects = 10

var errRedirectNotHTTPS = errors.New("redirect to an address that is not https")

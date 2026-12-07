package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ldesfontaine/kagu/internal/edge/store"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
	"github.com/ldesfontaine/kagu/internal/kit/release"
	"github.com/ldesfontaine/kagu/internal/kit/release/releasetest"
	"github.com/ldesfontaine/kagu/internal/kit/step"
	"github.com/ldesfontaine/kagu/internal/kit/version"
)

// failingUpgradeBench est la machine Kagu dont la version visée a une
// migration qui échoue : serve copie vraiment sa base, puis y écrit encore
// avant l'arrêt.
func failingUpgradeBench(t *testing.T) *upgradeBench {
	t.Helper()
	b := newUpgradeBench(t)
	b.publish(b.private)
	b.serve.writesCopy = true
	b.system.failingMigration = true
	b.afterStep = func(key step.Key) error {
		if key == step.UpgradeCopied {
			writeBenchFile(t, b.database(), "the database, then what serve wrote after the copy")
		}
		return nil
	}
	return b
}

func (b *upgradeBench) database() string {
	return filepath.Join(b.stateDir, brand.DatabaseFile)
}

func (b *upgradeBench) copyPath() string {
	return filepath.Join(b.stateDir, brand.UpgradeDir, brand.UpgradeCopyPrefix+version.Number()+".db")
}

func (b *upgradeBench) faultyPath(name string) string {
	return filepath.Join(b.stateDir, brand.UpgradeDir, name)
}

// wantRolledBack : une montée ratée revient et le dit.
func (b *upgradeBench) wantRolledBack(err error) {
	t := b.t
	t.Helper()
	var refused *refusal
	if !errors.As(err, &refused) || !strings.Contains(refused.message, "est revenu en "+version.Number()) {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	printed := b.terminal.String()
	for _, want := range []string{"✗ Serveur répond", "✓ Retour arrière", "revenu en " + version.Number(), "est perdu", "Base fautive gardée : "} {
		if !strings.Contains(printed, want) {
			t.Errorf("printed lacks %q:\n%s", want, printed)
		}
	}
}

// R-B2-3 : la nouvelle version ne répond pas (une migration échoue) ;
// upgrade arrête serve, remet l'ancien binaire et la copie, octet pour
// octet, au compte de serve en 0600, sans -wal ni -shm à côté, relance et
// attend la version d'avant.
func TestR_B2_3_ASilentServerBringsBackTheOldBinaryAndTheCopy(t *testing.T) {
	b := failingUpgradeBench(t)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	copied := b.read(b.copyPath())
	if copied != "the database" {
		t.Fatalf("copy %q", copied)
	}
	if got := b.read(b.database()); got != copied {
		t.Fatalf("restored database %q, copy %q", got, copied)
	}
	if b.system.databaseAtStart != copied {
		t.Fatalf("serve started on %q", b.system.databaseAtStart)
	}
	info, err := os.Stat(b.database())
	if err != nil || info.Mode().Perm() != store.UpgradeCopyMode {
		t.Fatalf("restored database: %v %v", info, err)
	}
	if !ownedByCaller(info) {
		t.Fatal("the restored database is not the copy's owner's")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(b.database() + suffix); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s left next to the restored database: %v", suffix, err)
		}
	}
	if got := b.read(b.paths.binary); got != "the binary in place" {
		t.Fatalf("binary %q", got)
	}
	wantCalls := []string{"systemctl restart " + brand.ServerUnit, "systemctl stop " + brand.ServerUnit, "systemctl start " + brand.ServerUnit}
	if !slices.Equal(b.system.calls, wantCalls) {
		t.Fatalf("calls %v", b.system.calls)
	}
	if b.system.handOver != nil {
		t.Fatalf("handed over to %v", b.system.handOver)
	}
	state, err := readStateFile[upgradeState](b.paths.stateFile)
	if err != nil || !state.RollbackStarted || state.Finished {
		t.Fatalf("state %+v %v", state, err)
	}
	// Revenue, la montée n'en bloque pas une autre.
	run := b.newRun(version.Number())
	run.state = state
	if run.interrupted() {
		t.Fatal("a rolled back upgrade blocks the next one")
	}
}

// R-B2-4 : la base fautive est gardée sous echec-<version visée>.db, avec
// ses -wal et -shm ; une deuxième montée ratée vers la même version n'écrase
// pas la première.
func TestR_B2_4_TheFaultyDatabaseIsKept(t *testing.T) {
	b := failingUpgradeBench(t)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	first := brand.UpgradeFailedPrefix + upgradeTarget + ".db"
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if got := b.read(b.faultyPath(first + suffix)); got != "faulty"+suffix {
			t.Fatalf("%s%s: %q", first, suffix, got)
		}
	}
	if !strings.Contains(b.terminal.String(), "Base fautive gardée : "+b.faultyPath(first)) {
		t.Fatalf("printed %q", b.terminal)
	}

	b.system.calls = nil
	b.wantRolledBack(b.upgrade("--"+inUnitFlag, "--to", upgradeTarget))
	second := brand.UpgradeFailedPrefix + upgradeTarget + "-2.db"
	if b.read(b.faultyPath(first)) != "faulty" || b.read(b.faultyPath(second)) != "faulty" {
		t.Fatal("the second faulty database is not kept apart")
	}
}

// Un retour raté ne se rejoue pas : upgrade s'arrête, écrit les trois
// commandes à jouer à la main, et ne touche plus à rien, même relancé.
func TestUpgrade_AFailedRollbackStopsAndGivesTheCommands(t *testing.T) {
	b := failingUpgradeBench(t)
	b.system.startFails = true
	err := b.upgrade("--" + inUnitFlag)
	var refused *refusal
	if !errors.As(err, &refused) {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	for _, want := range []string{
		"systemctl stop " + brand.ServerUnit,
		"install -m 0755 " + b.paths.previous + " " + b.paths.binary,
		"install -o " + brand.ServerAccount + " -g " + brand.ServerAccount + " -m 0600 " + b.copyPath() + " " + b.database(),
	} {
		if !strings.Contains(refused.message, want) {
			t.Errorf("message lacks %q:\n%s", want, refused.message)
		}
	}
	if !strings.Contains(b.terminal.String(), "✗ Retour arrière") {
		t.Fatalf("printed %q", b.terminal)
	}

	b.system.calls = nil
	b.system.startFails = false
	before := treeOf(t, b.stateDir)
	err = b.newRun(version.Number()).command(context.Background(), []string{"--" + inUnitFlag, "--" + resumeFlag})
	if !errors.As(err, &refused) || !strings.Contains(refused.message, "install -m 0755") {
		t.Fatalf("resume: %v", err)
	}
	if len(b.system.calls) != 0 || !slices.Equal(before, treeOf(t, b.stateDir)) {
		t.Fatalf("the second try touched something: %v", b.system.calls)
	}
}

// R-B2-2 (ARB-5) : root ne croit pas l'enfant sous le compte du service. Un
// nom de base fautive hors de upgrade/echec-<version visée>, avec « .. » ou
// un caractère de contrôle, ou une sortie vide, fait échouer le retour :
// la coche est ✗, le nom n'est pas rendu comme base gardée, root donne les
// commandes à la main.
func TestR_B2_2_RootRefusesAFaultyNameOfTheWrongShape(t *testing.T) {
	for _, says := range []string{
		"../../etc/kagu",
		brand.UpgradeDir + "/" + brand.UpgradeFailedPrefix + upgradeTarget + "\x1b[2J",
		brand.UpgradeDir + "/" + brand.UpgradeFailedPrefix + upgradeTarget + "/../../../etc/kagu",
		"",
	} {
		t.Run(strings.NewReplacer("/", "_", "\x1b", "ESC", "\n", "").Replace(says), func(t *testing.T) {
			b := failingUpgradeBench(t)
			b.system.childSays = &says
			var refused *refusal
			err := b.upgrade("--" + inUnitFlag)
			if !errors.As(err, &refused) || !strings.Contains(refused.message, "install -m 0755") {
				t.Fatalf("upgrade: %v\n%s", err, b.terminal)
			}
			printed := b.terminal.String()
			for _, want := range []string{"✗ Retour arrière", "unexpected faulty database name"} {
				if !strings.Contains(printed, want) {
					t.Errorf("printed lacks %q:\n%s", want, printed)
				}
			}
			for _, unwanted := range []string{"✓ Retour arrière", "Base fautive gardée"} {
				if strings.Contains(printed, unwanted) {
					t.Errorf("printed has %q:\n%s", unwanted, printed)
				}
			}
			if strings.Contains(printed, "\x1b") {
				t.Errorf("a control character reached the terminal: %q", printed)
			}
		})
	}
}

// interruptedAt écrit l'état d'une montée coupée (machine redémarrée) après
// last : le nouveau binaire posé, l'ancien gardé, la copie faite.
func (b *upgradeBench) interruptedAt(last step.Key) {
	t := b.t
	t.Helper()
	var steps []step.Step
	for _, current := range startSteps {
		steps = append(steps, step.Step{Key: current.key, State: step.StateDone, At: time.Now().UTC()})
		if current.key == last {
			break
		}
	}
	staged := releasetest.Write(t, b.private, upgradeTarget, b.binaries)
	state := upgradeState{
		Running: version.Number(), Target: upgradeTarget, Binary: b.paths.binary, Previous: b.paths.previous,
		StateDir: b.stateDir, Staged: staged, Copy: b.copyPath(), Steps: steps,
	}
	mkdir(t, filepath.Dir(b.paths.stateFile), 0o755)
	content, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	writeBenchFile(t, b.paths.stateFile, string(content))
	mkdir(t, filepath.Dir(b.copyPath()), 0o700)
	writeBenchFile(t, b.copyPath(), "the database")
	mkdir(t, filepath.Dir(b.paths.previous), 0o755)
	writeBenchFile(t, b.paths.previous, "the binary in place")
	writeBenchFile(t, b.paths.binary, string(b.binaries[release.BinaryName(runtime.GOARCH)]))
}

// --resume part de l'étape écrite : la nouvelle version répond, la montée
// finit ; elle reste muette, upgrade revient ; un retour fait à la main est
// noté ; rien à reprendre, il le dit.
func TestUpgrade_ResumeFinishesOrRollsBackFromTheWrittenStep(t *testing.T) {
	for _, test := range []struct {
		name    string
		last    step.Key
		prepare func(b *upgradeBench)
		check   func(b *upgradeBench, err error)
	}{
		{"rebooted after the binary, the new version answers", step.UpgradeReplaced, func(b *upgradeBench) {}, func(b *upgradeBench, err error) {
			if err != nil {
				t.Fatalf("resume: %v\n%s", err, b.terminal)
			}
			if !slices.Equal(b.system.calls, []string{"systemctl restart " + brand.ServerUnit}) || b.system.handOver == nil {
				t.Fatalf("calls %v, hand over %v", b.system.calls, b.system.handOver)
			}
			if state, _ := readStateFile[upgradeState](b.paths.stateFile); !state.Finished {
				t.Fatalf("not finished: %+v", state)
			}
		}},
		{"restarted, the new version stays silent", step.UpgradeRestarted, func(b *upgradeBench) {
			b.serve.stops()
			writeBenchFile(t, b.database(), "faulty")
		}, func(b *upgradeBench, err error) {
			b.wantRolledBack(err)
			if b.read(b.database()) != "the database" || b.read(b.paths.binary) != "the binary in place" {
				t.Fatal("not rolled back")
			}
			if b.read(b.faultyPath(brand.UpgradeFailedPrefix+upgradeTarget+".db")) != "faulty" {
				t.Fatal("faulty database not kept")
			}
		}},
		{"answered, the end not played", step.UpgradeAnswers, func(b *upgradeBench) {
			b.serve.runs(upgradeTarget)
		}, func(b *upgradeBench, err error) {
			if err != nil || len(b.system.calls) != 0 || b.system.handOver == nil {
				t.Fatalf("resume: %v, calls %v, hand over %v", err, b.system.calls, b.system.handOver)
			}
		}},
		{"rollback done by hand", step.UpgradeRestarted, func(b *upgradeBench) {
			state, _ := readStateFile[upgradeState](b.paths.stateFile)
			state.RollbackStarted = true
			content, _ := json.Marshal(state)
			writeBenchFile(t, b.paths.stateFile, string(content))
		}, func(b *upgradeBench, err error) {
			if err != nil || len(b.system.calls) != 0 {
				t.Fatalf("resume: %v, calls %v", err, b.system.calls)
			}
			if !strings.Contains(b.terminal.String(), "✓ Retour arrière") || !strings.Contains(b.terminal.String(), "à la main") {
				t.Fatalf("printed %q", b.terminal)
			}
			b.terminal = &cutTerminal{}
			if err := b.newRun(version.Number()).command(context.Background(), []string{"--" + inUnitFlag, "--" + resumeFlag}); err != nil || !strings.Contains(b.terminal.String(), "Rien à reprendre") {
				t.Fatalf("second resume: %v %q", err, b.terminal)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := newUpgradeBench(t)
			b.interruptedAt(test.last)
			test.prepare(b)
			test.check(b, b.newRun(upgradeTarget).command(context.Background(), []string{"--" + resumeFlag}))
		})
	}
}

// --resume se relance dans l'unité, sans question ; il refuse --to, --from et
// --status à côté de lui.
func TestUpgrade_ResumeRunsInTheUnitAlone(t *testing.T) {
	b := newUpgradeBench(t)
	if err := b.upgrade("--" + resumeFlag); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if line := strings.Join(b.system.unitArgs, " "); !strings.HasSuffix(line, " upgrade --"+inUnitFlag+" --"+resumeFlag) {
		t.Fatalf("systemd-run %s", line)
	}
	if !strings.Contains(b.terminal.String(), "Rien à reprendre") {
		t.Fatalf("printed %q", b.terminal)
	}
	for _, args := range [][]string{{"--" + resumeFlag, "--to", upgradeTarget}, {"--" + resumeFlag, "--from", b.dir}, {"--" + resumeFlag, "--status"}} {
		var refused *refusal
		if err := b.upgrade(args...); !errors.As(err, &refused) || refused.message != testCatalog(t).Get("upgrade.usage") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

// Le compte de serve peut réécrire state_dir : une copie remplacée par un
// lien vers un fichier de root n'est jamais remise à sa place. Le retour
// rate et donne la main ; le fichier visé ne devient pas la base.
func TestUpgrade_RollbackRefusesACopyThatIsALink(t *testing.T) {
	b := failingUpgradeBench(t)
	secret := filepath.Join(b.dir, "root-only")
	writeBenchFile(t, secret, "a file of root")
	b.afterStep = func(key step.Key) error {
		if key == step.UpgradeCopied {
			if err := os.Remove(b.copyPath()); err != nil {
				return err
			}
			return os.Symlink(secret, b.copyPath())
		}
		return nil
	}
	var refused *refusal
	if err := b.upgrade("--" + inUnitFlag); !errors.As(err, &refused) || !strings.Contains(refused.message, "install -m 0755") {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	if got, _ := os.ReadFile(b.database()); string(got) == "a file of root" {
		t.Fatal("the linked file became the database")
	}
	if !strings.Contains(b.terminal.String(), "✗ Retour arrière") {
		t.Fatalf("printed %q", b.terminal)
	}
}

// R-B2-2 (ARB-5) : pendant le retour, root arrête serve, remet le binaire,
// relance ; state_dir ne bouge que dans l'enfant, lancé sous le compte du
// service, depuis le binaire remis.
func TestR_B2_2_RootNeverWritesUnderStateDir(t *testing.T) {
	b := failingUpgradeBench(t)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	if !slices.Equal(b.system.accounts, []string{brand.ServerAccount}) || len(b.system.children) != 1 {
		t.Fatalf("accounts %v, children %d", b.system.accounts, len(b.system.children))
	}
	child := b.system.children[0]
	if child.account != serviceAccount() || child.account.UID == 0 {
		t.Fatalf("child account %+v", child.account)
	}
	if child.args[0] != b.paths.binary || !slices.Contains(child.args, "--"+restoreDatabaseFlag) {
		t.Fatalf("child %v", child.args)
	}
	// restart, stop, start : entre stop et l'enfant, puis entre l'enfant et
	// start, seul root agit.
	if len(b.system.treeAtCall) != 3 {
		t.Fatalf("systemctl calls %v", b.system.calls)
	}
	stopped, started := b.system.treeAtCall[1], b.system.treeAtCall[2]
	if stopped != strings.Join(child.before, "\n") {
		t.Fatalf("root wrote under state_dir before the child:\n%s\n---\n%s", stopped, strings.Join(child.before, "\n"))
	}
	if started != strings.Join(child.after, "\n") {
		t.Fatalf("root wrote under state_dir after the child:\n%s\n---\n%s", strings.Join(child.after, "\n"), started)
	}
	if strings.Join(child.before, "\n") == strings.Join(child.after, "\n") {
		t.Fatal("the child changed nothing")
	}
}

// L'enfant refuse de tourner en root : root ne touche jamais la base.
func TestUpgrade_TheDatabaseSwapRefusesRoot(t *testing.T) {
	b := newUpgradeBench(t)
	before := treeOf(t, b.stateDir)
	var refused *refusal
	err := b.upgrade("--"+inUnitFlag, "--"+restoreDatabaseFlag, b.stateDir, version.Number(), upgradeTarget)
	if !errors.As(err, &refused) || refused.message != testCatalog(t).Get("upgrade.restore_as_root") {
		t.Fatalf("swap as root: %v", err)
	}
	if !slices.Equal(before, treeOf(t, b.stateDir)) {
		t.Fatal("state_dir changed")
	}
}

// importIntoLibrary met la version dans la bibliothèque de serve.
func (b *upgradeBench) importIntoLibrary(number string) {
	t := b.t
	t.Helper()
	stateDir, err := os.OpenRoot(b.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer stateDir.Close()
	binaries := releasetest.Binaries(number, runtime.GOARCH, "riscv64")
	if _, _, err := release.NewLibrary(stateDir, b.keys).Import(releasetest.Write(t, b.private, number, binaries)); err != nil {
		t.Fatal(err)
	}
}

// wantStoppedNamingTo : upgrade s'est arrêté avant toute étape, en nommant
// --to pour rejouer la version notée, sans rien toucher à state_dir ni au
// système.
func (b *upgradeBench) wantStoppedNamingTo(err error, treeBefore []string) {
	t := b.t
	t.Helper()
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	printed := b.terminal.String()
	for _, want := range []string{"a échoué sur cette machine le ", "rien n'est fait", "upgrade --to " + upgradeTarget} {
		if !strings.Contains(printed, want) {
			t.Errorf("printed lacks %q:\n%s", want, printed)
		}
	}
	if len(b.system.calls) != 0 || !slices.Equal(treeBefore, treeOf(t, b.stateDir)) {
		t.Errorf("the stopped upgrade touched something: %v", b.system.calls)
	}
}

// R-B2-14 : après un retour arrière, upgrade sans --to ne reprend jamais
// seul la version qui a échoué, qu'elle vienne de la bibliothèque ou de
// /latest ; la note survit à une relance qui s'arrête avant toute étape et
// ne dépend pas d'echec-<v>.db.
func TestR_B2_14_UpgradeNeverRetriesAFailedVersionOnItsOwn(t *testing.T) {
	for _, test := range []struct {
		name    string
		prepare func(b *upgradeBench)
	}{
		{"from the library", func(b *upgradeBench) { b.importIntoLibrary(upgradeTarget) }},
		{"from latest", func(b *upgradeBench) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := failingUpgradeBench(t)
			test.prepare(b)
			err := b.upgrade("--" + inUnitFlag)
			b.wantRolledBack(err)
			if message := err.Error(); !strings.Contains(message, "upgrade --to "+upgradeTarget) {
				t.Errorf("the rollback does not name --to: %s", message)
			}
			tree := treeOf(t, b.stateDir)

			// Deux relances de suite : state.json est remis à zéro à chaque
			// montée, la note reste.
			for range 2 {
				b.terminal = &cutTerminal{}
				b.system.calls = nil
				b.wantStoppedNamingTo(b.upgrade("--"+inUnitFlag), tree)
			}

			// La base fautive déplacée ne lève pas la note.
			if err := os.Remove(b.faultyPath(brand.UpgradeFailedPrefix + upgradeTarget + ".db")); err != nil {
				t.Fatal(err)
			}
			tree = treeOf(t, b.stateDir)
			b.terminal = &cutTerminal{}
			b.system.calls = nil
			b.wantStoppedNamingTo(b.upgrade("--"+inUnitFlag), tree)
		})
	}
}

// R-B2-14 : la version notée ne bloque pas la suivante, de la bibliothèque.
func TestR_B2_14_TheNextVersionIsTakenPastAFailedOne(t *testing.T) {
	b := failingUpgradeBench(t)
	b.importIntoLibrary(upgradeTarget)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	b.importIntoLibrary("v0.0.3")
	b.terminal = &cutTerminal{}
	err := b.upgrade("--" + inUnitFlag)
	if printed := b.terminal.String(); !strings.Contains(printed, "Version trouvée               v0.0.3") {
		t.Fatalf("the next version is not the one taken: %v\n%s", err, printed)
	}
}

// R-B2-14 : --to <version notée> la rejoue, et le dit.
func TestR_B2_14_ToReplaysAFailedVersion(t *testing.T) {
	b := failingUpgradeBench(t)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	b.system.failingMigration = false
	b.terminal = &cutTerminal{}
	if err := b.upgrade("--"+inUnitFlag, "--to", upgradeTarget); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	printed := b.terminal.String()
	for _, want := range []string{upgradeTarget + " a déjà échoué ici le ", "rejouée parce que vous l'avez demandée", "✓ Serveur répond"} {
		if !strings.Contains(printed, want) {
			t.Errorf("printed lacks %q:\n%s", want, printed)
		}
	}
	if b.system.handOver == nil {
		t.Fatal("the replayed upgrade did not go on")
	}
}

// R-B2-14 : une version notée tombe de la note quand une version plus haute
// (ou elle-même) est installée.
func TestR_B2_14_ANoteFallsWhenAHigherVersionIsInstalled(t *testing.T) {
	at := time.Now()
	failed := failedVersions{Versions: map[string]time.Time{"v1.2.1": at, "v1.0.0": at}}
	running := release.Version{Major: 1, Minor: 1}
	if kept := failed.Above(running); len(kept.Versions) != 1 || kept.Versions["v1.2.1"].IsZero() {
		t.Fatalf("kept %v", kept.Versions)
	}
	if kept := failed.Above(release.Version{Major: 1, Minor: 2, Patch: 1}); len(kept.Versions) != 0 {
		t.Fatalf("kept %v", kept.Versions)
	}
}

// La ligne « Serveur répond » cite la dernière ligne fatale du journal de la
// version fautive, nettoyée et bornée ; sans ligne fatale, elle ne cite rien.
func TestUpgrade_TheSilentLineQuotesTheLastFatalLogLine(t *testing.T) {
	long := strings.Repeat("é", 200)
	for _, test := range []struct {
		name, journal  string
		want, unwanted string
	}{
		{"fatal line", "starting\nkagu : first\nkagu : apply migration 062: no such table\nbye\n", ": apply migration 062: no such table", "first"},
		{"control characters", "kagu : bad \x1b[2J line\n", "bad \ufffd[2J line", "\x1b"},
		{"bounded", "kagu : " + long + "\n", strings.Repeat("é", 10), strings.Repeat("é", 100)},
		{"no fatal line", "starting\nstopped\n", "pas de réponse de la nouvelle version en 2 s\n", "2 s :"},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := failingUpgradeBench(t)
			b.system.journal = test.journal
			b.wantRolledBack(b.upgrade("--" + inUnitFlag))
			printed := b.terminal.String()
			if !strings.Contains(printed, test.want) || strings.Contains(printed, test.unwanted) {
				t.Fatalf("printed:\n%s", printed)
			}
		})
	}
}

// R-B2-3 prime sur la note (R-B2-14) : quoi qu'il arrive à failed.json, le
// retour se fait, et le texte dit que l'échec n'a pas pu être noté.
func TestR_B2_3_TheRollbackIsDoneWhateverHappensToTheNote(t *testing.T) {
	for _, test := range []struct {
		name     string
		spoil    func(t *testing.T, path string)
		notNoted bool
	}{
		{"damaged", func(t *testing.T, path string) { writeBenchFile(t, path, `{"versions": {"v0.0.`) }, false},
		{"unreadable and unwritable", func(t *testing.T, path string) {
			if err := os.MkdirAll(filepath.Join(path, "inside"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := failingUpgradeBench(t)
			copied := b.afterStep
			b.afterStep = func(key step.Key) error {
				if key == step.UpgradeCopied {
					test.spoil(t, b.paths.failedFile)
				}
				return copied(key)
			}
			err := b.upgrade("--" + inUnitFlag)
			b.wantRolledBack(err)
			said := strings.Contains(err.Error(), "n'a pas pu être noté") && strings.Contains(err.Error(), "upgrade sans --to")
			if said != test.notNoted {
				t.Errorf("the failure not noted is said %v, wanted %v: %s", said, test.notNoted, err)
			}
			if !test.notNoted {
				// Une note neuve remplace l'abîmée.
				if kept, err := readFailedVersions(b.paths.failedFile); err != nil || kept.Versions[upgradeTarget].IsZero() {
					t.Errorf("fresh note %v: %v", kept.Versions, err)
				}
			}
		})
	}
}

// R-B2-14 : une version notée passée dans la bibliothèque, et rien de publié
// à l'adresse des versions : rien à monter, le texte nomme --to ; une panne
// garde son message.
func TestR_B2_14_AFailedLibraryVersionWithNothingPublishedNamesTo(t *testing.T) {
	b := failingUpgradeBench(t)
	b.importIntoLibrary(upgradeTarget)
	b.wantRolledBack(b.upgrade("--" + inUnitFlag))
	b.answerLatest = func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }
	tree := treeOf(t, b.stateDir)
	b.terminal = &cutTerminal{}
	b.system.calls = nil
	b.wantStoppedNamingTo(b.upgrade("--"+inUnitFlag), tree)

	b.answerLatest = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	b.terminal = &cutTerminal{}
	err := b.upgrade("--" + inUnitFlag)
	if err == nil || strings.Contains(b.terminal.String(), "--to") {
		t.Fatalf("a failing address is not an empty one: %v\n%s", err, b.terminal)
	}
}

// R-B2-14 : à la fin d'une montée confirmée, la note est réécrite sans les
// versions que la version installée atteint ou dépasse.
func TestR_B2_14_FinishDropsWhatTheInstalledVersionReached(t *testing.T) {
	b := newUpgradeBench(t)
	b.publish(b.private)
	at := time.Now().UTC()
	noted := failedVersions{Versions: map[string]time.Time{upgradeTarget: at, "v0.0.1": at, "v9.0.0": at}}
	content, err := json.Marshal(noted)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(b.paths.failedFile), 0o755); err != nil {
		t.Fatal(err)
	}
	writeBenchFile(t, b.paths.failedFile, string(content))
	if err := b.upgrade("--"+inUnitFlag, "--to", upgradeTarget); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, b.terminal)
	}
	kept, err := readFailedVersions(b.paths.failedFile)
	if err != nil || len(kept.Versions) != 1 || kept.Versions["v9.0.0"].IsZero() {
		t.Fatalf("kept %v: %v", kept.Versions, err)
	}
	if info, err := os.Stat(b.paths.failedFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("note %v: %v", info, err)
	}
}

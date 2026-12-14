package gate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/machine"
	"github.com/ldesfontaine/kagu/internal/wire/agentwire"
	"github.com/ldesfontaine/kagu/internal/wire/judge"
)

// Le geste « vzdump » : il naît de backup.produce (producteur proxmox-vzdump)
// ou de restic.backup en portée « vm ». La porte juge l'ordre (judge.Judge,
// puis judge.VzdumpOf pour ce que le geste en tire), fixe les arguments de
// vzdump, le lance hors de son bac à sable (systemd-run) et rend à l'agent
// l'extrémité de lecture d'un tube, avec sa réponse. Quand vzdump a fini, la
// porte écrit sur la connexion une dernière ligne : VzdumpEnd.

// VzdumpEnd est la fin du geste : le code de sortie de vzdump (-1 s'il n'est
// pas sorti de lui-même), le type de l'invité, et la fin de sa sortie
// d'erreur, que l'agent nettoie avant de la rapporter.
type VzdumpEnd struct {
	Code   int    `json:"code"`
	Guest  string `json:"guest"`
	Stderr string `json:"stderr"`
}

const (
	// vzdumpNoExitCode : vzdump n'est pas sorti de lui-même (tué).
	vzdumpNoExitCode = -1
	// maxVzdumpStderrBytes borne la fin de la sortie d'erreur rendue.
	maxVzdumpStderrBytes = 16 << 10
	// vzdumpStopDelay : le temps que vzdump a de sortir après le signal d'arrêt.
	vzdumpStopDelay = 15 * time.Second
)

// VzdumpLauncher lance systemd-run avec ces arguments, la sortie standard sur
// stdout ; un test donne le sien.
type VzdumpLauncher func(ctx context.Context, args []string, stdout *os.File, stderr io.Writer) (wait func() (int, error), err error)

// SystemdRunLauncher lance ce systemd-run (machine.SystemdRunBinary ; un test
// donne le sien), un environnement remplacé ; l'arrêt demande poliment, puis
// tue.
func SystemdRunLauncher(binary string) VzdumpLauncher {
	return func(ctx context.Context, args []string, stdout *os.File, stderr io.Writer) (func() (int, error), error) {
		command := exec.CommandContext(ctx, binary, args...) // #nosec G204 -- bounded: une constante et machine.VzdumpLaunchArguments, dont seul l'invité vient de l'ordre jugé.
		command.Env = machine.CommandEnvironment()
		command.Stdout, command.Stderr = stdout, stderr
		command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
		command.WaitDelay = vzdumpStopDelay
		if err := command.Start(); err != nil {
			return nil, err
		}
		return func() (int, error) { return exitCodeOf(command.Wait()) }, nil
	}
}

func exitCodeOf(err error) (int, error) {
	var exited *exec.ExitError
	if errors.As(err, &exited) && exited.Exited() {
		return exited.ExitCode(), nil
	}
	if err != nil {
		return vzdumpNoExitCode, err
	}
	return 0, nil
}

// VzdumpHandler sert le geste « vzdump ».
func VzdumpHandler(launch VzdumpLauncher) Handler {
	return Handler{
		Kinds: []agentwire.Kind{agentwire.KindBackupProduce, agentwire.KindResticBackup},
		Serve: func(ctx context.Context, call Call) string { return serveVzdump(ctx, call, launch) },
	}
}

// serveVzdump rend la raison de l'échec : un refus avant tout lancement, ou
// producer_failed quand vzdump n'est pas sorti en 0.
func serveVzdump(ctx context.Context, call Call, launch VzdumpLauncher) string {
	job, reason := judge.VzdumpOf(call.Verdict.Order, call.Policy.Rights)
	if reason != "" {
		return reason
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return agentwire.ReasonProducerFailed
	}
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stderr := &tailBuffer{max: maxVzdumpStderrBytes}
	guest := &machine.GuestKindWriter{}
	wait, err := launch(ctx, machine.VzdumpLaunchArguments(job.Guest, job.Compress), writer, io.MultiWriter(stderr, guest))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return agentwire.ReasonProducerMissing
		}
		return agentwire.ReasonProducerFailed
	}
	// Seul vzdump tient l'extrémité d'écriture : le tube se ferme avec lui.
	_ = writer.Close()
	if err := call.Answer(reader); err != nil {
		cancel()
		_, _ = wait()
		return agentwire.ReasonProducerFailed
	}
	_ = reader.Close()
	// L'agent n'écrit plus rien après la demande : une lecture qui finit dit
	// qu'il est parti (ordre arrêté), et vzdump s'arrête au lieu de tourner
	// pour personne.
	go func() {
		_, _ = io.Copy(io.Discard, call.Conn)
		cancel()
	}()
	code, runErr := wait()
	end := VzdumpEnd{Code: code, Guest: guest.Kind(), Stderr: stderr.String()}
	if runErr != nil {
		end.Stderr += "\n" + runErr.Error()
	}
	content, err := json.Marshal(end)
	if err != nil {
		return agentwire.ReasonProducerFailed
	}
	if _, err := call.Conn.Write(append(content, '\n')); err != nil || code != 0 {
		return agentwire.ReasonProducerFailed
	}
	return ""
}

// tailBuffer garde la fin de ce qu'on y écrit, au plus max octets.
type tailBuffer struct {
	max  int
	kept []byte
}

func (b *tailBuffer) Write(data []byte) (int, error) {
	b.kept = append(b.kept, data...)
	if len(b.kept) > b.max {
		b.kept = append(b.kept[:0], b.kept[len(b.kept)-b.max:]...)
	}
	return len(data), nil
}

func (b *tailBuffer) String() string {
	return string(b.kept)
}

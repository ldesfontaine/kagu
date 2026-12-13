package systemdunits

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Run lance une commande et rend sa sortie standard. L'agent y met exec ; un
// test, une machine fictive.
type Run func(ctx context.Context, name string, args ...string) ([]byte, error)

const (
	readTimeout = 15 * time.Second
	// Plus de sortie que cela n'est pas une liste d'unités.
	maxOutputBytes = 4 << 20
	notBootedText  = "not been booted with systemd"
)

// listArgs : les unités de service chargées, actives ou non, sans mise en
// page. --full garde les noms entiers.
var listArgs = []string{"list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager", "--full"}

// Exec lance une commande avec un environnement vide : rien de ce que l'agent
// porte en mémoire ou en variables n'arrive à systemctl, ni ne revient.
func Exec(ctx context.Context, name string, args ...string) ([]byte, error) {
	return ExecWithin(ctx, readTimeout, name, args...)
}

// ExecWithin est Exec borné à timeout : une lecture plus lente que systemctl
// (la simulation d'apt, osupdate) le reprend avec sa propre borne. Une sortie
// au-delà de maxOutputBytes est refusée plutôt que tronquée : tronquée, elle
// se lirait comme une liste plus courte.
func ExecWithin(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...) // #nosec G204 -- la commande et ses arguments sont des constantes de l'appelant.
	command.Env = []string{"LC_ALL=C", "SYSTEMD_COLORS=0", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	// Un descendant qui garde la sortie ouverte ne retient pas la lecture
	// au-delà de sa borne.
	command.WaitDelay = 5 * time.Second
	var stdout, stderr limitedBuffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	switch {
	case stdout.overflowed || stderr.overflowed:
		return nil, ErrOutputTooLarge
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err == nil:
		return stdout.Bytes(), nil
	case bytes.Contains(stderr.Bytes(), []byte(notBootedText)):
		return nil, errNotBooted
	}
	return nil, err
}

var (
	errNotBooted = errors.New("systemd is not the init system")
	// ErrOutputTooLarge : la commande a écrit plus que maxOutputBytes.
	ErrOutputTooLarge = errors.New("command output is too large")
)

// limitedBuffer garde au plus maxOutputBytes octets ; au-delà, il refuse
// l'écriture, la commande perd sa sortie et s'arrête : une sortie démesurée
// n'enfle pas la mémoire de l'agent. Le tampon n'est pas embarqué : son
// ReadFrom, promu, laisserait io.Copy écrire sans passer par Write.
type limitedBuffer struct {
	buffer     bytes.Buffer
	overflowed bool
}

func (b *limitedBuffer) Write(chunk []byte) (int, error) {
	if b.buffer.Len()+len(chunk) > maxOutputBytes {
		b.overflowed = true
		return 0, ErrOutputTooLarge
	}
	return b.buffer.Write(chunk)
}

func (b *limitedBuffer) Bytes() []byte {
	return b.buffer.Bytes()
}

// Read relève les unités de service de la machine. Un échec n'est pas une
// erreur : le rapport dit pourquoi rien n'a été lu.
func Read(ctx context.Context, run Run) Report {
	output, err := run(ctx, "systemctl", listArgs...)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return Report{Reason: ReasonNoSystemctl, Units: []Unit{}}
	case errors.Is(err, errNotBooted):
		return Report{Reason: ReasonNotBooted, Units: []Unit{}}
	case err != nil:
		return Report{Reason: ReasonUnreadable, Units: []Unit{}}
	}
	return Parse(output)
}

// Parse lit la sortie de « systemctl list-units » : une ligne par unité,
// « UNIT LOAD ACTIVE SUB DESCRIPTION ». Seuls les quatre premiers champs sont
// lus, et chacun passe par sa liste fermée : la description, texte libre, est
// jetée sans être regardée. Les unités sont rendues dans l'ordre des noms.
func Parse(output []byte) Report {
	report := Report{Available: true, Units: []Unit{}}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		unit, ok := parseLine(scanner.Text())
		if ok {
			report.Units = append(report.Units, unit)
		}
	}
	slices.SortFunc(report.Units, func(a, b Unit) int { return strings.Compare(a.Name, b.Name) })
	report.Units = slices.CompactFunc(report.Units, func(a, b Unit) bool { return a.Name == b.Name })
	if len(report.Units) > MaxUnits {
		report.Units = report.Units[:MaxUnits]
		report.Truncated = true
	}
	return report
}

func parseLine(line string) (Unit, bool) {
	fields := strings.Fields(strings.TrimLeft(line, "●*○× \t"))
	if len(fields) < 4 || !IsUnitName(fields[0]) {
		return Unit{}, false
	}
	load := Load(fields[1])
	if load == "not-found" {
		return Unit{}, false
	}
	unit := Unit{
		Name:   fields[0],
		Load:   closedOr(load, Loads()),
		Active: closedOr(Active(fields[2]), Actives()),
		Sub:    closedOr(Sub(fields[3]), Subs()),
	}
	return unit, true
}

// closedOr rend la valeur si la liste la connaît, Other sinon : ce que
// systemd écrit hors liste ne voyage pas.
func closedOr[T ~string](value T, list []T) T {
	if slices.Contains(list, value) {
		return value
	}
	return T(Other)
}

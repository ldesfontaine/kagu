package exposure

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ldesfontaine/kagu/internal/fact/hostconn"
	"github.com/ldesfontaine/kagu/internal/fact/sshkeys"
	"github.com/ldesfontaine/kagu/internal/kit/audit"
	"github.com/ldesfontaine/kagu/internal/kit/refusal"
	"github.com/ldesfontaine/kagu/internal/kit/shape"
)

// Ce que l'opérateur dit de l'exposition d'une machine (R-E2-4, R-E2-5) :
// un port qu'il attend, une clé qu'il reconnaît. Quatre gestes de niveau 3,
// jamais ouverts à un jeton ni à apply : sinon un agent trompé ferait taire
// l'alerte du port qu'on vient de lui faire ouvrir. Chacun écrit une ligne
// d'audit, puis relit la machine pour ouvrir ou fermer ses deux alertes.

const (
	// MinSightings : une alerte ne s'ouvre qu'après deux relevés de suite qui
	// voient le même port non expliqué (R-E2-3).
	MinSightings = 2
	// MaxNoteLength borne la note d'un port attendu, MaxLabelLength le nom
	// d'une clé reconnue ; en caractères.
	MaxNoteLength  = 200
	MaxLabelLength = 80
)

var (
	ErrPortInvalid        = refusal.Invalid("exposure.port_invalid", "exposure: port or protocol invalid")
	ErrNoteInvalid        = refusal.Invalid("exposure.note_invalid", "exposure: note invalid")
	ErrFingerprintInvalid = refusal.Invalid("exposure.fingerprint_invalid", "exposure: fingerprint invalid")
	ErrLabelInvalid       = refusal.Invalid("exposure.label_invalid", "exposure: label invalid")
	// ErrNotMarked : le port n'était pas attendu, la clé n'était pas reconnue.
	ErrNotMarked = errors.New("exposure: not marked")
)

// Expected est un port que l'opérateur dit attendre sur une machine.
type Expected struct {
	MachineID string
	Port      int
	Protocol  hostconn.Protocol
	Note      string
	CreatedBy string
	CreatedAt time.Time
}

// KnownKey est une clé SSH que l'opérateur reconnaît : par son empreinte, sur
// toutes les machines.
type KnownKey struct {
	Fingerprint string
	Label       string
	CreatedBy   string
	CreatedAt   time.Time
}

// Marks est ce que le composant attend de la base pour les deux listes.
type Marks interface {
	ExpectedPorts(ctx context.Context, machineID string) ([]Expected, error)
	// MarkPortExpected écrit ou remplace la note ; UnmarkPortExpected rend
	// ErrNotMarked si le port n'était pas attendu.
	MarkPortExpected(ctx context.Context, mark Expected) error
	UnmarkPortExpected(ctx context.Context, machineID string, port int, protocol hostconn.Protocol) error
	KnownKeys(ctx context.Context) ([]KnownKey, error)
	RecogniseKey(ctx context.Context, key KnownKey) error
	ForgetKey(ctx context.Context, fingerprint string) error
}

// Keys est le relevé des clés SSH, que sshkeys.Service rend ; machine.ErrNotFound
// pour une machine inconnue.
type Keys interface {
	Machine(ctx context.Context, machineID string) (sshkeys.Snapshot, error)
	Matrix(ctx context.Context) ([]sshkeys.Snapshot, error)
}

// Alerter ouvre et ferme les deux alertes de l'exposition, une par machine.
// Les ports se disent « port/protocole ».
type Alerter interface {
	PortsUnexplained(ctx context.Context, machineID, machineName string, ports []string)
	PortsExplained(ctx context.Context, machineID string)
	SSHKeysUnknown(ctx context.Context, machineID, machineName string, fingerprints []string)
	SSHKeysRecognized(ctx context.Context, machineID string)
}

func (s *Service) SetAlerter(alerter Alerter) {
	s.alerter = alerter
}

// SetAuditor branche le journal d'audit ; nil est toléré.
func (s *Service) SetAuditor(auditor *audit.Recorder) {
	s.auditor = auditor
}

func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

// Recognized dit, pour chaque empreinte reconnue, qu'elle l'est.
func (s *Service) Recognized(ctx context.Context) (map[string]bool, error) {
	known, err := s.store.KnownKeys(ctx)
	if err != nil {
		return nil, err
	}
	recognized := make(map[string]bool, len(known))
	for _, key := range known {
		recognized[key.Fingerprint] = true
	}
	return recognized, nil
}

// MarkPortExpected dit que le port est attendu sur la machine : il est alors
// expliqué, et l'alerte se ferme si c'était le dernier.
func (s *Service) MarkPortExpected(ctx context.Context, machineID string, port int, protocol hostconn.Protocol, note string) error {
	snapshot, err := s.keys.Machine(ctx, machineID)
	if err != nil {
		return err
	}
	if err := s.markPort(ctx, snapshot, port, protocol, note); err != nil {
		return err
	}
	return s.Review(ctx, machineID)
}

func (s *Service) markPort(ctx context.Context, snapshot sshkeys.Snapshot, port int, protocol hostconn.Protocol, note string) error {
	if port < 1 || port > 65535 || !slices.Contains(hostconn.Protocols(), protocol) {
		return ErrPortInvalid
	}
	note = strings.TrimSpace(note)
	if note != "" && shape.Label(note, MaxNoteLength) != nil {
		return ErrNoteInvalid
	}
	mark := Expected{MachineID: snapshot.MachineID, Port: port, Protocol: protocol, Note: note, CreatedBy: audit.ActorFrom(ctx).WrittenName(), CreatedAt: s.now().UTC()}
	if err := s.store.MarkPortExpected(ctx, mark); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ExpectedPortCreate, ObjectID: snapshot.MachineID, ObjectName: portName(port, protocol),
		Details: audit.Details{"machine": snapshot.MachineName, "note": note},
	})
	return nil
}

// UnmarkPortExpected remet le port parmi ce qui se signale ; ErrNotMarked s'il
// n'était pas attendu.
func (s *Service) UnmarkPortExpected(ctx context.Context, machineID string, port int, protocol hostconn.Protocol) error {
	snapshot, err := s.keys.Machine(ctx, machineID)
	if err != nil {
		return err
	}
	if err := s.store.UnmarkPortExpected(ctx, machineID, port, protocol); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.ExpectedPortDelete, ObjectID: machineID, ObjectName: portName(port, protocol),
		Details: audit.Details{"machine": snapshot.MachineName},
	})
	return s.Review(ctx, machineID)
}

// RecogniseKey reconnaît l'empreinte sur toutes les machines, sous ce nom.
func (s *Service) RecogniseKey(ctx context.Context, fingerprint, label string) error {
	if err := s.recognise(ctx, fingerprint, label); err != nil {
		return err
	}
	return s.reviewCarriers(ctx, fingerprint)
}

func (s *Service) recognise(ctx context.Context, fingerprint, label string) error {
	if !sshkeys.IsFingerprint(fingerprint) {
		return ErrFingerprintInvalid
	}
	label = strings.TrimSpace(label)
	if shape.Label(label, MaxLabelLength) != nil {
		return ErrLabelInvalid
	}
	key := KnownKey{Fingerprint: fingerprint, Label: label, CreatedBy: audit.ActorFrom(ctx).WrittenName(), CreatedAt: s.now().UTC()}
	if err := s.store.RecogniseKey(ctx, key); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{
		Action: audit.KnownSSHKeyCreate, ObjectID: fingerprint, ObjectName: label,
	})
	return nil
}

// ForgetKey retire l'empreinte de la liste : l'alerte se rouvre sur les
// machines qui portent encore la clé. ErrNotMarked si elle n'y était pas.
func (s *Service) ForgetKey(ctx context.Context, fingerprint string) error {
	if !sshkeys.IsFingerprint(fingerprint) {
		return ErrFingerprintInvalid
	}
	if err := s.store.ForgetKey(ctx, fingerprint); err != nil {
		return err
	}
	s.auditor.Record(ctx, audit.Event{Action: audit.KnownSSHKeyDelete, ObjectID: fingerprint, ObjectName: fingerprint})
	return s.reviewCarriers(ctx, fingerprint)
}

// Accepted dit ce que « Tout marquer attendu » a écrit.
type Accepted struct {
	Ports int
	Keys  int
}

// AcceptAll marque attendu chaque port non expliqué de la machine et reconnaît
// chacune de ses clés non reconnues, une ligne d'audit par élément. La note
// vaut pour les ports, et nomme les clés ; sans note, une clé porte le nom de
// la machine.
func (s *Service) AcceptAll(ctx context.Context, machineID, note string) (Accepted, error) {
	snapshot, err := s.keys.Machine(ctx, machineID)
	if err != nil {
		return Accepted{}, err
	}
	ports, err := s.Machine(ctx, machineID)
	if err != nil {
		return Accepted{}, err
	}
	known, err := s.Recognized(ctx)
	if err != nil {
		return Accepted{}, err
	}
	label := strings.TrimSpace(note)
	if label == "" {
		label = snapshot.MachineName
	}
	var accepted Accepted
	for _, port := range unexplainedPorts(ports, 0) {
		if err := s.markPort(ctx, snapshot, port.port, port.protocol, note); err != nil {
			return accepted, err
		}
		accepted.Ports++
	}
	for _, fingerprint := range unknownKeys(snapshot, known) {
		if err := s.recognise(ctx, fingerprint, label); err != nil {
			return accepted, err
		}
		accepted.Keys++
	}
	return accepted, s.Review(ctx, machineID)
}

// Review juge ce que la machine montre aujourd'hui et ouvre ou ferme ses deux
// alertes : des ports non expliqués, vus au moins MinSightings fois de suite,
// et des clés non reconnues. Sans moteur d'alertes, il ne fait rien.
func (s *Service) Review(ctx context.Context, machineID string) error {
	if s.alerter == nil {
		return nil
	}
	snapshot, err := s.keys.Machine(ctx, machineID)
	if err != nil {
		return err
	}
	ports, err := s.Machine(ctx, machineID)
	if err != nil {
		return err
	}
	known, err := s.Recognized(ctx)
	if err != nil {
		return err
	}
	if unexplained := unexplainedPorts(ports, MinSightings); len(unexplained) > 0 {
		names := make([]string, 0, len(unexplained))
		for _, port := range unexplained {
			names = append(names, portName(port.port, port.protocol))
		}
		s.alerter.PortsUnexplained(ctx, machineID, snapshot.MachineName, names)
	} else {
		s.alerter.PortsExplained(ctx, machineID)
	}
	if unknown := unknownKeys(snapshot, known); len(unknown) > 0 {
		s.alerter.SSHKeysUnknown(ctx, machineID, snapshot.MachineName, unknown)
	} else {
		s.alerter.SSHKeysRecognized(ctx, machineID)
	}
	return nil
}

// reviewCarriers relit chaque machine dont un relevé porte l'empreinte.
func (s *Service) reviewCarriers(ctx context.Context, fingerprint string) error {
	snapshots, err := s.keys.Matrix(ctx)
	if err != nil {
		return err
	}
	for _, snapshot := range snapshots {
		if !carries(snapshot, fingerprint) {
			continue
		}
		if err := s.Review(ctx, snapshot.MachineID); err != nil {
			return fmt.Errorf("review %s: %w", snapshot.MachineID, err)
		}
	}
	return nil
}

func carries(snapshot sshkeys.Snapshot, fingerprint string) bool {
	for _, account := range snapshot.Accounts {
		if slices.ContainsFunc(account.Keys, func(key sshkeys.Key) bool { return key.Fingerprint == fingerprint }) {
			return true
		}
	}
	return false
}

type portID struct {
	port     int
	protocol hostconn.Protocol
}

// unexplainedPorts rend les ports que rien n'explique et que au moins
// minSightings relevés de suite ont vus, une fois chacun même à plusieurs portées.
func unexplainedPorts(ports []Port, minSightings int) []portID {
	var found []portID
	for _, port := range ports {
		id := portID{port: port.Port, protocol: port.Over()}
		if port.Explanation.Kind != Unexplained || port.SeenCount < minSightings || slices.Contains(found, id) {
			continue
		}
		found = append(found, id)
	}
	return found
}

// unknownKeys rend les empreintes du relevé qui ne sont pas reconnues, sans
// doublon, dans l'ordre du relevé.
func unknownKeys(snapshot sshkeys.Snapshot, recognized map[string]bool) []string {
	var found []string
	for _, account := range snapshot.Accounts {
		for _, key := range account.Keys {
			if !recognized[key.Fingerprint] && !slices.Contains(found, key.Fingerprint) {
				found = append(found, key.Fingerprint)
			}
		}
	}
	return found
}

func portName(port int, protocol hostconn.Protocol) string {
	return strconv.Itoa(port) + "/" + string(protocol)
}

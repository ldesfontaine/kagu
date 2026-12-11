// Package report porte la forme commune des relevés par machine : un agent
// envoie son dernier relevé, le serveur garde le dernier de chaque machine.
// Chaque relevé (clés SSH, unités systemd) garde son paquet et sa base ; seul
// ce qui revient à l'identique vit ici.
package report

import (
	"context"
	"time"
)

// Validator est un relevé qui sait refuser ce qui est hors bornes.
type Validator interface {
	Validate() error
}

// Ports sont les trois lectures et écritures de la base pour un relevé.
type Ports[R Validator, S any] struct {
	// Replace remplace, en une transaction, tout ce que la machine avait.
	Replace func(ctx context.Context, machineID string, report R, at time.Time) error
	// Machine rend le relevé d'une machine ; machine.ErrNotFound si elle
	// n'existe pas.
	Machine func(ctx context.Context, machineID string) (S, error)
	// All rend le relevé de chaque machine, nommé, même sans relevé.
	All func(ctx context.Context) ([]S, error)
}

// Service garde le dernier relevé de chaque machine : R est ce que l'agent
// envoie, S ce que le serveur rend (le relevé, la machine et sa date).
type Service[R Validator, S any] struct {
	ports    Ports[R, S]
	onChange func(machineID string)
	now      func() time.Time
}

func New[R Validator, S any](ports Ports[R, S]) *Service[R, S] {
	return &Service[R, S]{ports: ports, now: time.Now}
}

// OnChange branche le direct : il reçoit chaque relevé écrit. nil est toléré.
func (s *Service[R, S]) OnChange(onChange func(machineID string)) {
	s.onChange = onChange
}

func (s *Service[R, S]) SetClock(now func() time.Time) {
	s.now = now
}

// Record garde le relevé d'une machine à la place du précédent. Un rapport
// hors bornes est refusé en entier. Rien n'est journalisé à l'audit : c'est
// une lecture de l'agent, comme ses mesures.
func (s *Service[R, S]) Record(ctx context.Context, machineID string, report R) error {
	if err := report.Validate(); err != nil {
		return err
	}
	if err := s.ports.Replace(ctx, machineID, report, s.now()); err != nil {
		return err
	}
	if s.onChange != nil {
		s.onChange(machineID)
	}
	return nil
}

// Machine rend ce que l'agent d'une machine a relevé.
func (s *Service[R, S]) Machine(ctx context.Context, machineID string) (S, error) {
	return s.ports.Machine(ctx, machineID)
}

// All rend le relevé de toutes les machines.
func (s *Service[R, S]) All(ctx context.Context) ([]S, error) {
	return s.ports.All(ctx)
}

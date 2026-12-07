package action

import (
	"context"
	"sync"
	"time"
)

// awaited tient les lectures qu'une requête attend : un ordre qui rend ce
// qu'il a lu dans son résultat (docker.env_names), que rien ne garde. Le
// résultat va à la requête, jamais en base.
type awaited struct {
	mu    sync.Mutex
	slots map[string]chan Result
}

// SendAndAwait envoie un ordre de lecture et attend son résultat, wait au
// plus : le résultat fini de l'agent, ou le run tel qu'il a fini sans
// résultat (refusé avant l'envoi, non livré). Un délai dépassé rend
// ErrAwaitTimeout ; l'ordre, lui, expire seul. Le verrou est tenu de l'envoi
// à l'ouverture du créneau : un résultat plus rapide que la fin de l'envoi
// l'attend (deliverAwaited).
func (s *Service) SendAndAwait(ctx context.Context, order ServiceOrder, wait time.Duration) (Result, error) {
	run, slot, err := s.sendAwaited(ctx, order)
	if err != nil {
		return Result{}, err
	}
	defer s.dropAwaited(run.ID)
	if run.State.IsFinished() {
		return Result{RunID: run.ID, State: run.State, Reason: run.Reason}, nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case result := <-slot:
		return result, nil
	case <-timer.C:
		return Result{}, ErrAwaitTimeout
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
}

func (s *Service) sendAwaited(ctx context.Context, order ServiceOrder) (Run, chan Result, error) {
	s.awaited.mu.Lock()
	defer s.awaited.mu.Unlock()
	run, err := s.send(ctx, order)
	if err != nil {
		return Run{}, nil, err
	}
	if s.awaited.slots == nil {
		s.awaited.slots = map[string]chan Result{}
	}
	slot := make(chan Result, 1)
	s.awaited.slots[run.ID] = slot
	return run, slot, nil
}

func (s *Service) dropAwaited(runID string) {
	s.awaited.mu.Lock()
	delete(s.awaited.slots, runID)
	s.awaited.mu.Unlock()
}

// deliverAwaited donne un résultat fini, déjà jugé et appliqué au run de sa
// machine (Record), à la requête qui l'attend ; rien si personne n'attend.
func (s *Service) deliverAwaited(result Result) {
	if !result.State.IsFinished() {
		return
	}
	s.awaited.mu.Lock()
	slot, found := s.awaited.slots[result.RunID]
	delete(s.awaited.slots, result.RunID)
	s.awaited.mu.Unlock()
	if found {
		slot <- result
	}
}

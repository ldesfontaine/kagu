package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/ldesfontaine/kagu/internal/gesture/action"
	"github.com/ldesfontaine/kagu/internal/kit/brand"
)

// openServerKey lit la clé qui signe les ordres, ou la crée au premier
// démarrage. Une clé illisible arrête serve : en tirer une neuve ferait
// refuser tous les ordres par les agents, qui ont épinglé l'ancienne.
func openServerKey(stateDir *os.Root, logger *slog.Logger) (*action.Key, error) {
	key, created, err := action.LoadOrCreateKey(stateDir)
	keyPath := filepath.Join(stateDir.Name(), brand.ServerKeyFile)
	switch {
	case errors.Is(err, action.ErrKeyFileMode):
		return nil, modeServerKeyRefusal(keyPath)
	case errors.Is(err, action.ErrKeyFileInvalid):
		return nil, damagedServerKeyRefusal(err)
	case err != nil:
		return nil, fmt.Errorf("open server key: %w", err)
	}
	if created {
		logger.Info("server key created", "file", brand.ServerKeyFile, "fingerprint", key.Fingerprint())
	}
	return key, nil
}

// modeServerKeyRefusal refuse une clé intacte mais lisible par d'autres
// comptes : on ferme les droits, on ne la remplace pas.
func modeServerKeyRefusal(keyPath string) *refusal {
	return &refusal{message: fmt.Sprintf("%s est lisible par d'autres comptes : réservez-le à son propriétaire (chmod 600 %s)", brand.ServerKeyFile, keyPath)}
}

// damagedServerKeyRefusal dit quoi faire d'une server.key abîmée : l'archive
// ne la porte plus, le remède est d'en laisser tirer une neuve.
func damagedServerKeyRefusal(cause error) *refusal {
	return &refusal{message: fmt.Sprintf("%s illisible (%v) : supprimez-la, serve en tire une neuve au démarrage, puis posez-la sur chaque machine (agent trust set server-key), sans ré-enrôler", brand.ServerKeyFile, cause)}
}

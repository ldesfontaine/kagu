package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// readStateFile relit un état JSON (setup.json, state.json) ; absent, la
// commande part de rien et rend le zéro du type.
func readStateFile[T any](path string) (T, error) {
	var state T
	content, err := os.ReadFile(path) // #nosec G304 -- chemin de brand.
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(content, &state); err != nil {
		return state, fmt.Errorf("read %s: %w", path, err)
	}
	return state, nil
}

// setupInstalled dit si setup a posé cette machine : son setup.json existe.
// Une erreur de lecture autre qu'« absent » n'est ni oui ni non : elle est
// rendue, et chaque appelant garde son comportement (upgrade : setup posé ;
// grant : renvoi générique, sans nommer setup).
func setupInstalled(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

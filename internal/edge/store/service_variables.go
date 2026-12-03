package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
)

// Les variables d'un service (D3 §5) : des noms, jamais une valeur. Les
// lignes se calculent dans l'annuaire (directory.RowsAfterDeclaration,
// RowsAfterReport) ; le store les relit et les remplace d'un coup, dans la
// transaction de la déclaration ou du rapport.

const variableColumns = `service_id, name, declared, required, birth, generator, length, aliases, source, help, present, seen_at`

// rewriteVariables écrit les variables d'une déclaration, en gardant ce que
// l'agent a vu des noms gardés.
func rewriteVariables(ctx context.Context, tx *sql.Tx, service directory.Service) error {
	previous, err := readVariables(ctx, tx, service.ID)
	if err != nil {
		return err
	}
	return replaceVariables(ctx, tx, service.ID, directory.RowsAfterDeclaration(previous, service.Variables))
}

// recordSeenVariables écrit le relevé des noms d'un rapport de déploiement.
func recordSeenVariables(ctx context.Context, tx *sql.Tx, serviceID string, names []string, at time.Time) error {
	previous, err := readVariables(ctx, tx, serviceID)
	if err != nil {
		return err
	}
	return replaceVariables(ctx, tx, serviceID, directory.RowsAfterReport(previous, names, at))
}

func readVariables(ctx context.Context, tx *sql.Tx, serviceID string) ([]directory.ServiceVariable, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+variableColumns+` FROM service_variables WHERE service_id = ? ORDER BY declared DESC, name`, serviceID)
	if err != nil {
		return nil, fmt.Errorf("read service variables: %w", err)
	}
	variables, err := collect(rows, scanVariable)
	if err != nil {
		return nil, err
	}
	result := make([]directory.ServiceVariable, 0, len(variables))
	for _, variable := range variables {
		result = append(result, variable.ServiceVariable)
	}
	return result, nil
}

func replaceVariables(ctx context.Context, tx *sql.Tx, serviceID string, variables []directory.ServiceVariable) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM service_variables WHERE service_id = ?`, serviceID); err != nil {
		return fmt.Errorf("clear service variables: %w", err)
	}
	for _, variable := range variables {
		aliases, err := jsonText(nonNil(variable.Aliases))
		if err != nil {
			return fmt.Errorf("encode variable aliases: %w", err)
		}
		var present, seenAt sql.NullInt64
		if variable.Seen {
			present = sql.NullInt64{Int64: int64(boolToInt(variable.Present)), Valid: true}
			seenAt = sql.NullInt64{Int64: variable.SeenAt.Unix(), Valid: true}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO service_variables (`+variableColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			serviceID, variable.Name, variable.Declared, variable.Required, string(variable.Birth), string(variable.Generator),
			variable.Length, aliases, string(variable.Source), variable.Help, present, seenAt)
		if err != nil {
			return fmt.Errorf("insert service variable: %w", err)
		}
	}
	return nil
}

// ownedVariable : une ligne et le service qui la porte, pour une lecture de
// plusieurs services d'un coup.
type ownedVariable struct {
	serviceID string
	directory.ServiceVariable
}

func (db *DB) listVariables(ctx context.Context, scope partsScope) ([]ownedVariable, error) {
	where, args := scope.where(`service_id`)
	query := `SELECT ` + variableColumns + ` FROM service_variables` + where + ` ORDER BY service_id, declared DESC, name` // #nosec G202 -- des conditions fixes, les valeurs sont liées.
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list service variables: %w", err)
	}
	return collect(rows, scanVariable)
}

func scanVariable(row scanner) (ownedVariable, error) {
	var variable ownedVariable
	var birth, generator, aliases, source string
	var present, seenAt sql.NullInt64
	err := row.Scan(&variable.serviceID, &variable.Name, &variable.Declared, &variable.Required, &birth, &generator,
		&variable.Length, &aliases, &source, &variable.Help, &present, &seenAt)
	if err != nil {
		return ownedVariable{}, err
	}
	variable.Birth = directory.Birth(birth)
	variable.Generator = directory.Generator(generator)
	variable.Source = directory.VariableSource(source)
	if err := json.Unmarshal([]byte(aliases), &variable.Aliases); err != nil {
		return ownedVariable{}, fmt.Errorf("decode variable aliases: %w", err)
	}
	variable.Seen, variable.Present = present.Valid, present.Int64 == 1
	if seenAt.Valid {
		variable.SeenAt = time.Unix(seenAt.Int64, 0)
	}
	return variable, nil
}

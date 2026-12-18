package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ldesfontaine/kagu/internal/domain/directory"
	"github.com/ldesfontaine/kagu/internal/gesture/apitoken"
)

var _ apitoken.Store = (*DB)(nil)

const apiTokenColumns = `id, token_hash, token_prefix, scope, name, client, created_at, expires_at, last_used_at, machines_limited, guests_limited, environments_limited, services_limited, narrowed_at, usage, requests_suspended_at` // #nosec G101 -- des noms de colonnes.

// InsertAPIToken écrit le jeton et ses verbes d'un seul tenant : un jeton
// write ne doit jamais exister à moitié.
func (db *DB) InsertAPIToken(ctx context.Context, token apitoken.Token) error {
	return db.inTx(ctx, "insert api token", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO api_tokens (id, token_hash, token_prefix, scope, name, client, created_at, expires_at, machines_limited, guests_limited, environments_limited, services_limited, usage)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			token.ID, token.Hash, token.Prefix, string(token.Scope), token.Name, token.Client, token.CreatedAt.Unix(), token.ExpiresAt.Unix(),
			token.Reach.OnlyMachines, token.Reach.OnlyGuests, token.Reach.OnlyEnvironment, token.Reach.OnlyServices, string(token.Usage))
		if err != nil {
			return fmt.Errorf("insert api token: %w", err)
		}
		for _, verbID := range token.Verbs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_token_verbs (token_id, verb) VALUES (?, ?)`, token.ID, verbID); err != nil {
				return fmt.Errorf("insert api token verb: %w", err)
			}
		}
		return insertAPITokenReach(ctx, tx, token.ID, token.Reach)
	})
}

// insertAPITokenReach écrit les listes d'une portée limitée ; une portée
// sans limite n'écrit rien.
func insertAPITokenReach(ctx context.Context, tx *sql.Tx, tokenID string, reach apitoken.Reach) error {
	if reach.OnlyMachines {
		for _, machineID := range reach.Machines {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_token_machines (token_id, machine_id) VALUES (?, ?)`, tokenID, machineID); err != nil {
				return fmt.Errorf("insert api token machine: %w", err)
			}
		}
	}
	if reach.OnlyGuests {
		for _, vmid := range reach.Guests {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_token_guests (token_id, vmid) VALUES (?, ?)`, tokenID, vmid); err != nil {
				return fmt.Errorf("insert api token guest: %w", err)
			}
		}
	}
	if reach.OnlyEnvironment {
		for _, environmentID := range reach.Environments {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_token_environments (token_id, environment_id) VALUES (?, ?)`, tokenID, environmentID); err != nil {
				return fmt.Errorf("insert api token environment: %w", err)
			}
		}
	}
	if reach.OnlyServices {
		for _, serviceID := range reach.Services {
			if _, err := tx.ExecContext(ctx, `INSERT INTO api_token_services (token_id, service_id) VALUES (?, ?)`, tokenID, serviceID); err != nil {
				return fmt.Errorf("insert api token service: %w", err)
			}
		}
	}
	return nil
}

// UpdateAPITokenReach remplace la portée du jeton d'un seul tenant : jamais
// une liste neuve avec l'ancien drapeau.
func (db *DB) UpdateAPITokenReach(ctx context.Context, id string, reach apitoken.Reach) error {
	return db.inTx(ctx, "update api token reach", func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE api_tokens SET machines_limited = ?, guests_limited = ?, environments_limited = ?, services_limited = ? WHERE id = ?`,
			reach.OnlyMachines, reach.OnlyGuests, reach.OnlyEnvironment, reach.OnlyServices, id)
		if err != nil {
			return fmt.Errorf("update api token reach: %w", err)
		}
		if err := notFoundIfNoRow(result, apitoken.ErrNotFound); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_token_machines WHERE token_id = ?`, id); err != nil {
			return fmt.Errorf("clear api token machines: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_token_guests WHERE token_id = ?`, id); err != nil {
			return fmt.Errorf("clear api token guests: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_token_environments WHERE token_id = ?`, id); err != nil {
			return fmt.Errorf("clear api token environments: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_token_services WHERE token_id = ?`, id); err != nil {
			return fmt.Errorf("clear api token services: %w", err)
		}
		return insertAPITokenReach(ctx, tx, id, reach)
	})
}

func (db *DB) GetAPIToken(ctx context.Context, hash string) (apitoken.Token, error) {
	token, err := scanAPIToken(db.sql.QueryRowContext(ctx, `SELECT `+apiTokenColumns+` FROM api_tokens WHERE token_hash = ?`, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return apitoken.Token{}, apitoken.ErrNotFound
	}
	if err != nil {
		return apitoken.Token{}, fmt.Errorf("get api token: %w", err)
	}
	verbs, err := db.listAPITokenVerbs(ctx, token.ID)
	if err != nil {
		return apitoken.Token{}, err
	}
	token.Verbs = verbs[token.ID]
	one := []apitoken.Token{token}
	if err := db.loadAPITokenReach(ctx, one, token.ID); err != nil {
		return apitoken.Token{}, err
	}
	return one[0], nil
}

// ListAPITokens rend les jetons, les plus récents d'abord.
func (db *DB) ListAPITokens(ctx context.Context) ([]apitoken.Token, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+apiTokenColumns+` FROM api_tokens ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	tokens, err := collect(rows, scanAPIToken)
	if err != nil {
		return nil, err
	}
	verbs, err := db.listAPITokenVerbs(ctx, "")
	if err != nil {
		return nil, err
	}
	for i := range tokens {
		tokens[i].Verbs = verbs[tokens[i].ID]
	}
	if err := db.loadAPITokenReach(ctx, tokens, ""); err != nil {
		return nil, err
	}
	return tokens, nil
}

// loadAPITokenReach remplit les listes des portées limitées, triées ; tokenID
// vide : pour tous les jetons. Le drapeau est déjà lu avec la ligne.
func (db *DB) loadAPITokenReach(ctx context.Context, tokens []apitoken.Token, tokenID string) error {
	machines, err := listReachValues[string](ctx, db, "machines", `SELECT token_id, machine_id FROM api_token_machines WHERE ? = '' OR token_id = ? ORDER BY token_id, machine_id`, tokenID)
	if err != nil {
		return err
	}
	guests, err := listReachValues[int](ctx, db, "guests", `SELECT token_id, vmid FROM api_token_guests WHERE ? = '' OR token_id = ? ORDER BY token_id, vmid`, tokenID)
	if err != nil {
		return err
	}
	environments, err := listReachValues[string](ctx, db, "environments", `SELECT token_id, environment_id FROM api_token_environments WHERE ? = '' OR token_id = ? ORDER BY token_id, environment_id`, tokenID)
	if err != nil {
		return err
	}
	services, err := listReachValues[string](ctx, db, "services", `SELECT token_id, service_id FROM api_token_services WHERE ? = '' OR token_id = ? ORDER BY token_id, service_id`, tokenID)
	if err != nil {
		return err
	}
	for i := range tokens {
		reach := &tokens[i].Reach
		if reach.OnlyMachines {
			reach.Machines = machines[tokens[i].ID]
		}
		if reach.OnlyGuests {
			reach.Guests = guests[tokens[i].ID]
		}
		if reach.OnlyEnvironment {
			reach.Environments = environments[tokens[i].ID]
		}
		if reach.OnlyServices {
			reach.Services = services[tokens[i].ID]
		}
	}
	return nil
}

// listReachValues lit les valeurs d'une liste de portée par jeton : la requête
// rend (token_id, valeur) et prend tokenID deux fois.
func listReachValues[T any](ctx context.Context, db *DB, what, query, tokenID string) (map[string][]T, error) {
	rows, err := db.sql.QueryContext(ctx, query, tokenID, tokenID)
	if err != nil {
		return nil, fmt.Errorf("list api token %s: %w", what, err)
	}
	defer rows.Close()
	values := map[string][]T{}
	for rows.Next() {
		var id string
		var value T
		if err := rows.Scan(&id, &value); err != nil {
			return nil, fmt.Errorf("scan api token %s: %w", what, err)
		}
		values[id] = append(values[id], value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list api token %s: %w", what, err)
	}
	return values, nil
}

// EnvironmentState dit si l'environnement existe et s'il est rangé dans le
// socle, que l'annuaire seul sait reconnaître (directory.EnvironmentOfTheBase).
func (db *DB) EnvironmentState(ctx context.Context, id string) (apitoken.EnvironmentState, error) {
	projects, err := db.ListProjects(ctx)
	if err != nil {
		return apitoken.EnvironmentState{}, err
	}
	for _, project := range projects {
		for _, environment := range project.Environments {
			if environment.ID == id {
				return apitoken.EnvironmentState{Exists: true, InTheBase: project.IsTheBase()}, nil
			}
		}
	}
	return apitoken.EnvironmentState{}, nil
}

// ServiceState rend l'état du service déclaré : il existe, son environnement,
// et s'il tient la porte, jugé par la seule définition de l'annuaire.
func (db *DB) ServiceState(ctx context.Context, id string) (apitoken.ServiceState, error) {
	found, err := db.GetDeclaredService(ctx, id)
	if errors.Is(err, directory.ErrNotFound) {
		return apitoken.ServiceState{}, nil
	}
	if err != nil {
		return apitoken.ServiceState{}, err
	}
	projects, err := db.ListProjects(ctx)
	if err != nil {
		return apitoken.ServiceState{}, err
	}
	return apitoken.ServiceState{
		Exists:        true,
		EnvironmentID: found.EnvironmentID,
		HoldsTheDoor:  found.Definition().HoldsTheDoor(projects),
	}, nil
}

// listAPITokenVerbs rend les verbes par jeton, triés ; tokenID vide : de
// tous les jetons.
func (db *DB) listAPITokenVerbs(ctx context.Context, tokenID string) (map[string][]string, error) {
	rows, err := db.sql.QueryContext(ctx,
		`SELECT token_id, verb FROM api_token_verbs WHERE ? = '' OR token_id = ? ORDER BY token_id, verb`, tokenID, tokenID)
	if err != nil {
		return nil, fmt.Errorf("list api token verbs: %w", err)
	}
	defer rows.Close()
	verbs := map[string][]string{}
	for rows.Next() {
		var id, verbID string
		if err := rows.Scan(&id, &verbID); err != nil {
			return nil, fmt.Errorf("scan api token verb: %w", err)
		}
		verbs[id] = append(verbs[id], verbID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list api token verbs: %w", err)
	}
	return verbs, nil
}

func (db *DB) TouchAPIToken(ctx context.Context, id string, at time.Time) error {
	if _, err := db.sql.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, at.Unix(), id); err != nil {
		return fmt.Errorf("touch api token: %w", err)
	}
	return nil
}

func (db *DB) DeleteAPIToken(ctx context.Context, id string) error {
	result, err := db.sql.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete api token: %w", err)
	}
	return notFoundIfNoRow(result, apitoken.ErrNotFound)
}

// DeleteAllAPITokens efface tout jeton et rend ceux qui étaient vivants. Un
// jeton déjà échu n'y figure pas : il ne servait plus. Ses demandes en attente
// partent avec lui (ON DELETE CASCADE, migration 043).
func (db *DB) DeleteAllAPITokens(ctx context.Context, now time.Time) ([]apitoken.Revoked, error) {
	var revoked []apitoken.Revoked
	err := db.inTx(ctx, "delete api tokens", func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT id, name FROM api_tokens WHERE expires_at > ? ORDER BY created_at, id`, now.Unix())
		if err != nil {
			return fmt.Errorf("list api tokens: %w", err)
		}
		revoked, err = collect(rows, func(row scanner) (apitoken.Revoked, error) {
			var token apitoken.Revoked
			err := row.Scan(&token.ID, &token.Name)
			return token, err
		})
		if err != nil {
			return fmt.Errorf("read api tokens: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_tokens`); err != nil {
			return fmt.Errorf("delete api tokens: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return revoked, nil
}

// PurgeExpiredAPITokens efface les jetons échus.
func (db *DB) PurgeExpiredAPITokens(ctx context.Context, before time.Time) error {
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM api_tokens WHERE expires_at <= ?`, before.Unix()); err != nil {
		return fmt.Errorf("purge api tokens: %w", err)
	}
	return nil
}

func scanAPIToken(row scanner) (apitoken.Token, error) {
	var token apitoken.Token
	var scope, usage string
	var createdAt int64
	var expiresAt int64
	var lastUsedAt, narrowedAt, suspendedAt sql.NullInt64
	err := row.Scan(&token.ID, &token.Hash, &token.Prefix, &scope, &token.Name, &token.Client, &createdAt, &expiresAt, &lastUsedAt,
		&token.Reach.OnlyMachines, &token.Reach.OnlyGuests, &token.Reach.OnlyEnvironment, &token.Reach.OnlyServices, &narrowedAt, &usage, &suspendedAt)
	if err != nil {
		return apitoken.Token{}, err
	}
	token.Scope = apitoken.Scope(scope)
	token.Usage = apitoken.Usage(usage)
	token.CreatedAt = time.Unix(createdAt, 0)
	token.ExpiresAt = time.Unix(expiresAt, 0)
	token.LastUsedAt = timeOf(lastUsedAt)
	token.NarrowedAt = timeOf(narrowedAt)
	token.RequestsSuspendedAt = timeOf(suspendedAt)
	return token, nil
}

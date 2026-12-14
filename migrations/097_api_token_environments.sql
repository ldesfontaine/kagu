-- Jetons d'API (T11-03, A4 PR 5). Trois choses, qui ne font que resserrer :
--   1. Une échéance obligatoire : 7, 30 ou 90 jours (R-A4-5). Un jeton sans
--      échéance, ou à 365 jours, reçoit 90 jours à compter d'aujourd'hui ; une
--      échéance plus proche est gardée. narrowed_at dit que la mise à jour y
--      a touché, pour que la page le dise.
--   2. Une portée par environnement et par service, que la migration ne
--      remplit pas : aucun jeton d'avant n'en gagne. Un drapeau à 0 veut dire
--      « tout » ; un drapeau à 1 et une liste vide, « rien ». Retirer un
--      environnement ou un service le sort des listes sans les élargir (patron
--      de la 023).
--   3. Un jeton en écriture « partout » reçoit la liste des machines
--      existantes ce jour-là : il ne gagne rien plus tard.
-- api_tokens est refaite pour que expires_at ne soit plus nul ; la
-- reconstruction se joue clés étrangères coupées (store.applyContent), sinon
-- le DROP viderait par cascade les verbes, les portées et les demandes.

INSERT INTO api_token_machines (token_id, machine_id)
SELECT t.id, m.id FROM api_tokens t CROSS JOIN machines m
WHERE t.scope = 'write' AND t.machines_limited = 0;

CREATE TABLE api_tokens_next (
    id                   TEXT    PRIMARY KEY,
    token_hash           TEXT    NOT NULL UNIQUE,
    token_prefix         TEXT    NOT NULL,
    scope                TEXT    NOT NULL DEFAULT 'read' CHECK (scope IN ('read', 'write')),
    name                 TEXT    NOT NULL,
    created_at           INTEGER NOT NULL,
    expires_at           INTEGER NOT NULL,
    last_used_at         INTEGER,
    machines_limited     INTEGER NOT NULL DEFAULT 0 CHECK (machines_limited IN (0, 1)),
    guests_limited       INTEGER NOT NULL DEFAULT 0 CHECK (guests_limited IN (0, 1)),
    environments_limited INTEGER NOT NULL DEFAULT 0 CHECK (environments_limited IN (0, 1)),
    services_limited     INTEGER NOT NULL DEFAULT 0 CHECK (services_limited IN (0, 1)),
    narrowed_at          INTEGER
);

INSERT INTO api_tokens_next (id, token_hash, token_prefix, scope, name, created_at, expires_at, last_used_at,
                             machines_limited, guests_limited, narrowed_at)
SELECT id, token_hash, token_prefix, scope, name, created_at,
       CASE
           WHEN expires_at IS NULL THEN CAST(strftime('%s', 'now') AS INTEGER) + 90 * 86400
           WHEN expires_at - created_at > 90 * 86400 THEN MIN(expires_at, CAST(strftime('%s', 'now') AS INTEGER) + 90 * 86400)
           ELSE expires_at
       END,
       last_used_at,
       CASE WHEN scope = 'write' THEN 1 ELSE machines_limited END,
       guests_limited,
       CASE
           WHEN expires_at IS NULL OR expires_at - created_at > 90 * 86400 OR (scope = 'write' AND machines_limited = 0)
           THEN CAST(strftime('%s', 'now') AS INTEGER)
       END
FROM api_tokens;

DROP TABLE api_tokens;
ALTER TABLE api_tokens_next RENAME TO api_tokens;
CREATE INDEX api_tokens_expires ON api_tokens (expires_at);

CREATE TABLE api_token_environments (
    token_id       TEXT NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    environment_id TEXT NOT NULL REFERENCES environments (id) ON DELETE CASCADE,
    PRIMARY KEY (token_id, environment_id)
) WITHOUT ROWID;

CREATE TABLE api_token_services (
    token_id   TEXT NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    service_id TEXT NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    PRIMARY KEY (token_id, service_id)
) WITHOUT ROWID;

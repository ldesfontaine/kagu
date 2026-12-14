-- Les extraits de journal que l'agent prend quand un service échoue (G1,
-- R-G1-3) : les dernières lignes d'une unité, déjà masquées par l'agent (le
-- serveur ne connaît pas les valeurs de l'.env, R-SEC-1). lines : une ligne
-- par ligne de journal, 8 Kio au plus. masking : env quand chaque valeur de
-- l'.env l'était, env_partial quand une part reste visible. Gardés 30 jours,
-- cinq par unité ; effacés avec le service.
CREATE TABLE service_log_captures (
    id          INTEGER PRIMARY KEY,
    service_id  TEXT    NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    machine_id  TEXT    NOT NULL,
    unit        TEXT    NOT NULL,
    reason      TEXT    NOT NULL CHECK (reason IN ('deploy_failed', 'rolled_back', 'unhealthy', 'exited', 'restarting')),
    captured_at INTEGER NOT NULL,
    lines       TEXT    NOT NULL CHECK (length(lines) <= 8192),
    truncated   INTEGER NOT NULL DEFAULT 0 CHECK (truncated IN (0, 1)),
    masking     TEXT    NOT NULL CHECK (masking IN ('env', 'env_partial'))
);

CREATE INDEX idx_service_log_captures_unit ON service_log_captures (service_id, unit, captured_at);

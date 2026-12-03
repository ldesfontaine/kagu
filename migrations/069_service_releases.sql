-- Une version par tentative de déploiement envoyée (D2, R-VIE-1). La liste des
-- états est celle de deploy.ReleaseStates (R-D2-9) ; une active et une pending
-- au plus par service. Une version part avec son service et survit à son run,
-- que la purge emporte à 90 jours (R-D2-8). Les colonnes de D2 §5 qui
-- viennent avec leur code : image_digests (T06-17, migration 076),
-- reverts_number (T06-19), pre_deploy_ran (T06-20), label (T06-21).
--
-- La suite en Go (store.openActiveReleases) écrit la version 1 active de
-- chaque service géré.
CREATE TABLE service_releases (
    id             TEXT    PRIMARY KEY,
    service_id     TEXT    NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    number         INTEGER NOT NULL CHECK (number >= 1),
    state          TEXT    NOT NULL CHECK (state IN ('pending', 'active', 'superseded', 'failed', 'awaiting_decision', 'refused')),
    snapshot       TEXT    NOT NULL,
    compose_sha256 TEXT    NOT NULL DEFAULT '',
    judged_by      TEXT    NOT NULL DEFAULT 'none' CHECK (judged_by IN ('healthcheck', 'probes', 'stable', 'none')),
    reason         TEXT    NOT NULL DEFAULT '',
    run_id         TEXT    REFERENCES action_runs (id) ON DELETE SET NULL,
    actor_kind     TEXT    NOT NULL,
    actor_name     TEXT    NOT NULL DEFAULT '',
    requested_at   INTEGER NOT NULL,
    settled_at     INTEGER,
    UNIQUE (service_id, number)
);

CREATE UNIQUE INDEX service_releases_active ON service_releases (service_id) WHERE state = 'active';
CREATE UNIQUE INDEX service_releases_pending ON service_releases (service_id) WHERE state = 'pending';
CREATE INDEX service_releases_run ON service_releases (run_id);

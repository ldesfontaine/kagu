-- La base de Kagu part vers la destination externe (T09-09, ARB-69) : une
-- case « base » par destination, cochée d'avance (la migration ne décoche
-- personne), et une sauvegarde de portée « database » dans restic_backups, la
-- ligne qui porte l'état, l'historique et l'alerte de la base chez cette
-- destination, comme un service.
-- restic_backups est refaite pour que son CHECK admette la portée : les lignes
-- sont recopiées telles quelles, les index remis. La reconstruction se joue
-- clés étrangères coupées (store.applyContent), sinon le DROP viderait
-- l'historique (restic_runs) par cascade.
ALTER TABLE external_destinations ADD COLUMN database_included INTEGER NOT NULL DEFAULT 1 CHECK (database_included IN (0, 1));

CREATE TABLE restic_backups_next (
    id                TEXT    PRIMARY KEY,
    name              TEXT    NOT NULL,
    source_machine_id TEXT    NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    scope             TEXT    NOT NULL CHECK (scope IN ('vm', 'service', 'database')),
    vmid              INTEGER NOT NULL DEFAULT 0,
    guest_type        TEXT    NOT NULL DEFAULT '' CHECK (guest_type IN ('', 'qemu', 'lxc')),
    service_id        TEXT    REFERENCES declared_services (id) ON DELETE CASCADE,
    target_machine_id TEXT    REFERENCES restic_targets (machine_id) ON DELETE CASCADE,
    destination_id    TEXT    REFERENCES external_destinations (id) ON DELETE CASCADE,
    repo_user         TEXT    NOT NULL,
    schedule          TEXT    NOT NULL DEFAULT 'daily' CHECK (schedule IN ('daily')),
    keep_last         INTEGER NOT NULL DEFAULT 0 CHECK (keep_last >= 0),
    keep_daily        INTEGER NOT NULL DEFAULT 0 CHECK (keep_daily >= 0),
    keep_weekly       INTEGER NOT NULL DEFAULT 0 CHECK (keep_weekly >= 0),
    keep_monthly      INTEGER NOT NULL DEFAULT 0 CHECK (keep_monthly >= 0),
    keep_yearly       INTEGER NOT NULL DEFAULT 0 CHECK (keep_yearly >= 0),
    created_at        INTEGER NOT NULL,
    last_attempt_at   INTEGER,
    last_run_id       TEXT    NOT NULL DEFAULT '',
    last_state        TEXT    NOT NULL DEFAULT '' CHECK (last_state IN ('', 'sent', 'running', 'succeeded', 'failed', 'refused')),
    last_reason       TEXT    NOT NULL DEFAULT '',
    last_path         TEXT    NOT NULL DEFAULT '' CHECK (last_path IN ('', 'direct', 'relay')),
    last_path_reason  TEXT    NOT NULL DEFAULT '',
    last_target_host  TEXT    NOT NULL DEFAULT '',
    last_target_port  INTEGER NOT NULL DEFAULT 0 CHECK (last_target_port BETWEEN 0 AND 65535),
    last_snapshot     TEXT    NOT NULL DEFAULT '',
    last_bytes_added  INTEGER NOT NULL DEFAULT 0 CHECK (last_bytes_added >= 0),
    last_duration     INTEGER NOT NULL DEFAULT 0 CHECK (last_duration >= 0),
    last_finished_at  INTEGER,
    last_success_at   INTEGER,
    last_parts        TEXT    NOT NULL DEFAULT '[]',
    CHECK ((scope = 'vm' AND vmid >= 100 AND guest_type <> '' AND service_id IS NULL)
        OR (scope = 'service' AND vmid = 0 AND guest_type = '' AND service_id IS NOT NULL)
        OR (scope = 'database' AND vmid = 0 AND guest_type = '' AND service_id IS NULL AND destination_id IS NOT NULL)),
    CHECK ((target_machine_id IS NOT NULL) <> (destination_id IS NOT NULL))
);

INSERT INTO restic_backups_next (id, name, source_machine_id, scope, vmid, guest_type, service_id, target_machine_id, destination_id,
    repo_user, schedule, keep_last, keep_daily, keep_weekly, keep_monthly, keep_yearly, created_at, last_attempt_at,
    last_run_id, last_state, last_reason, last_path, last_path_reason, last_target_host, last_target_port,
    last_snapshot, last_bytes_added, last_duration, last_finished_at, last_success_at, last_parts)
SELECT id, name, source_machine_id, scope, vmid, guest_type, service_id, target_machine_id, destination_id,
    repo_user, schedule, keep_last, keep_daily, keep_weekly, keep_monthly, keep_yearly, created_at, last_attempt_at,
    last_run_id, last_state, last_reason, last_path, last_path_reason, last_target_host, last_target_port,
    last_snapshot, last_bytes_added, last_duration, last_finished_at, last_success_at, last_parts
FROM restic_backups;

DROP TABLE restic_backups;
ALTER TABLE restic_backups_next RENAME TO restic_backups;

CREATE UNIQUE INDEX restic_backups_name ON restic_backups (name);
CREATE UNIQUE INDEX restic_backups_guest ON restic_backups (source_machine_id, vmid, target_machine_id) WHERE scope = 'vm' AND target_machine_id IS NOT NULL;
CREATE UNIQUE INDEX restic_backups_guest_destination ON restic_backups (source_machine_id, vmid, destination_id) WHERE scope = 'vm' AND destination_id IS NOT NULL;
CREATE UNIQUE INDEX restic_backups_service ON restic_backups (service_id, target_machine_id) WHERE scope = 'service' AND target_machine_id IS NOT NULL;
CREATE UNIQUE INDEX restic_backups_service_destination ON restic_backups (service_id, destination_id) WHERE scope = 'service' AND destination_id IS NOT NULL;
CREATE UNIQUE INDEX restic_backups_database_destination ON restic_backups (source_machine_id, destination_id) WHERE scope = 'database';
CREATE INDEX restic_backups_by_run ON restic_backups (last_run_id);

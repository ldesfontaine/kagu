-- Une destination externe est un stockage S3 loué : T09-04 a posé la table
-- (id, nom) ; elle prend ici son adresse, sa clé de secours scellée et sa
-- rétention. Chaque machine source y a son dépôt et ses identifiants
-- (external_sources, scellés colonne par colonne), et un service peut en être
-- sorti (external_exclusions). Le plan lui-même se calcule, il n'est pas
-- stocké (R-SAUV-1).
ALTER TABLE external_destinations ADD COLUMN kind TEXT NOT NULL DEFAULT 's3' CHECK (kind IN ('s3'));
ALTER TABLE external_destinations ADD COLUMN endpoint TEXT NOT NULL DEFAULT '';
ALTER TABLE external_destinations ADD COLUMN bucket TEXT NOT NULL DEFAULT '';
ALTER TABLE external_destinations ADD COLUMN region TEXT NOT NULL DEFAULT '';
ALTER TABLE external_destinations ADD COLUMN prefix TEXT NOT NULL DEFAULT '';
-- Scellée (R-E3-5) : tirée à la création, montrée une fois, jamais relue par une route.
ALTER TABLE external_destinations ADD COLUMN recovery_key TEXT NOT NULL DEFAULT '';
-- Sept quotidiennes, quatre hebdomadaires, six mensuelles (E3, points ouverts).
ALTER TABLE external_destinations ADD COLUMN keep_daily INTEGER NOT NULL DEFAULT 7 CHECK (keep_daily >= 0);
ALTER TABLE external_destinations ADD COLUMN keep_weekly INTEGER NOT NULL DEFAULT 4 CHECK (keep_weekly >= 0);
ALTER TABLE external_destinations ADD COLUMN keep_monthly INTEGER NOT NULL DEFAULT 6 CHECK (keep_monthly >= 0);
-- Le verdict de « Tester » : celui de ses sources.
ALTER TABLE external_destinations ADD COLUMN tested_at INTEGER;
ALTER TABLE external_destinations ADD COLUMN test_state TEXT NOT NULL DEFAULT ''
    CHECK (test_state IN ('', 'sent', 'succeeded', 'failed', 'refused'));
ALTER TABLE external_destinations ADD COLUMN test_reason TEXT NOT NULL DEFAULT '';

-- Une ligne par machine source et par destination. Les trois secrets sont
-- scellés pour leur ligne ; repo_path est calculé une fois par le serveur : un
-- renommage de la machine ne change pas son dépôt. La mise à disposition, la
-- rétention et la vérification gardent leur dernier ordre, comme restic_links.
CREATE TABLE external_sources (
    destination_id    TEXT    NOT NULL REFERENCES external_destinations (id) ON DELETE CASCADE,
    machine_id        TEXT    NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    repo_path         TEXT    NOT NULL,
    access_key        TEXT    NOT NULL DEFAULT '',
    secret_key        TEXT    NOT NULL DEFAULT '',
    repo_password     TEXT    NOT NULL DEFAULT '',
    provisioned_at    INTEGER,
    last_run_id       TEXT    NOT NULL DEFAULT '',
    last_state        TEXT    NOT NULL DEFAULT '' CHECK (last_state IN ('', 'sent', 'running', 'succeeded', 'failed', 'refused')),
    last_reason       TEXT    NOT NULL DEFAULT '',
    retain_at         INTEGER,
    retain_run_id     TEXT    NOT NULL DEFAULT '',
    retain_state      TEXT    NOT NULL DEFAULT '',
    retain_reason     TEXT    NOT NULL DEFAULT '',
    verify_at         INTEGER,
    verify_success_at INTEGER,
    verify_run_id     TEXT    NOT NULL DEFAULT '',
    verify_state      TEXT    NOT NULL DEFAULT '',
    verify_reason     TEXT    NOT NULL DEFAULT '',
    verify_snapshots  INTEGER NOT NULL DEFAULT 0,
    verify_files      INTEGER NOT NULL DEFAULT 0,
    verify_bytes      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (destination_id, machine_id)
);

-- Un service sorti du plan de cette destination, par qui et quand.
CREATE TABLE external_exclusions (
    destination_id TEXT    NOT NULL REFERENCES external_destinations (id) ON DELETE CASCADE,
    service_id     TEXT    NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    created_by     TEXT    NOT NULL,
    created_at     INTEGER NOT NULL,
    PRIMARY KEY (destination_id, service_id)
);

-- R-E3-18 : un environnement décoché sort ses services du plan. Cochée par
-- défaut : la migration ne décoche personne.
ALTER TABLE environments ADD COLUMN backup INTEGER NOT NULL DEFAULT 1 CHECK (backup IN (0, 1));

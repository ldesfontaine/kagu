-- Une destination externe peut être un serveur SFTP loué (T09-13). Le genre
-- « sftp » entre dans le CHECK de kind : SQLite ne change pas un CHECK en
-- place, external_destinations est donc refaite, ses lignes recopiées telles
-- quelles et son index remis. La reconstruction se joue clés étrangères
-- coupées (store.applyContent), sinon le DROP viderait les sources, les
-- exclusions et les sauvegardes par cascade.
-- sftp_host_key_fp : l'empreinte de la clé de l'hôte, épinglée au premier
-- « Tester » et vérifiée ensuite ; vide tant que rien n'est épinglé, et pour S3.
CREATE TABLE external_destinations_next (
    id               TEXT    PRIMARY KEY,
    name             TEXT    NOT NULL,
    created_at       INTEGER NOT NULL,
    kind             TEXT    NOT NULL DEFAULT 's3' CHECK (kind IN ('s3', 'sftp')),
    endpoint         TEXT    NOT NULL DEFAULT '',
    bucket           TEXT    NOT NULL DEFAULT '',
    region           TEXT    NOT NULL DEFAULT '',
    prefix           TEXT    NOT NULL DEFAULT '',
    recovery_key     TEXT    NOT NULL DEFAULT '',
    keep_daily       INTEGER NOT NULL DEFAULT 7 CHECK (keep_daily >= 0),
    keep_weekly      INTEGER NOT NULL DEFAULT 4 CHECK (keep_weekly >= 0),
    keep_monthly     INTEGER NOT NULL DEFAULT 6 CHECK (keep_monthly >= 0),
    tested_at        INTEGER,
    test_state       TEXT    NOT NULL DEFAULT ''
        CHECK (test_state IN ('', 'sent', 'succeeded', 'failed', 'refused')),
    test_reason      TEXT    NOT NULL DEFAULT '',
    scoped           INTEGER CHECK (scoped IN (0, 1)),
    locked           INTEGER CHECK (locked IN (0, 1)),
    single_machine   INTEGER CHECK (single_machine IN (0, 1)),
    unlocked_reason  TEXT    NOT NULL DEFAULT '',
    database_included INTEGER NOT NULL DEFAULT 1 CHECK (database_included IN (0, 1)),
    sftp_host_key_fp TEXT    NOT NULL DEFAULT '',
    -- Un serveur SFTP n'est jamais verrouillé (E3, « Stockage verrouillé ») :
    -- la base le refuse même si le composant se trompait.
    CHECK (kind = 's3' OR locked IS NOT 1)
);

INSERT INTO external_destinations_next (id, name, created_at, kind, endpoint, bucket, region, prefix, recovery_key,
    keep_daily, keep_weekly, keep_monthly, tested_at, test_state, test_reason, scoped, locked, single_machine,
    unlocked_reason, database_included)
SELECT id, name, created_at, kind, endpoint, bucket, region, prefix, recovery_key,
    keep_daily, keep_weekly, keep_monthly, tested_at, test_state, test_reason, scoped, locked, single_machine,
    unlocked_reason, database_included
FROM external_destinations;

DROP TABLE external_destinations;
ALTER TABLE external_destinations_next RENAME TO external_destinations;

CREATE UNIQUE INDEX external_destinations_name ON external_destinations (name);

-- La clé publique que la machine source a tirée pour cette destination : à
-- poser chez le fournisseur. Elle n'a rien de secret ; la clé privée ne
-- quitte jamais l'agent et n'est ni en base, ni dans un ordre, ni dans un journal.
ALTER TABLE external_sources ADD COLUMN sftp_public_key TEXT NOT NULL DEFAULT '';

-- Un service est rangé dans un seul environnement d'un projet, ou nulle part
-- (R-OBJ-2, R-OBJ-3). La suite de la migration (pas 3 à 7 : un projet pour un
-- service déployé sans projet, les services de plusieurs projets, les pages
-- figées, la fin de project_services) est l'étape Go de la 061, dans la même
-- transaction : elle lit « déployé » et la forme courte d'un nom là où ils
-- sont définis.

-- Un environnement appartient à un seul projet ; le principal ne se retire
-- pas. Retirer un projet ou un environnement passe par son plan : RESTRICT.
CREATE TABLE environments (
    id         TEXT    PRIMARY KEY,
    project_id TEXT    NOT NULL REFERENCES projects (id) ON DELETE RESTRICT,
    -- R-C1-13 : minuscules et chiffres, sans tiret, 16 au plus ; il sert de
    -- suffixe.
    name       TEXT    NOT NULL,
    main        INTEGER NOT NULL DEFAULT 0 CHECK (main IN (0, 1)),
    -- C2 : l'environnement dont celui-ci est la copie ; nul sinon.
    copied_from TEXT    REFERENCES environments (id) ON DELETE SET NULL,
    created_at  INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE UNIQUE INDEX environments_name ON environments (project_id, name);
CREATE UNIQUE INDEX environments_main ON environments (project_id) WHERE main = 1;

ALTER TABLE declared_services ADD COLUMN environment_id TEXT REFERENCES environments (id) ON DELETE RESTRICT;

-- Ce que la migration a rangé pour l'opérateur, ou lui laisse à choisir.
-- former_projects : les noms des anciens projets, en JSON ; proposed_project :
-- le projet proposé, appliqué si applied ; former_name : le nom du service
-- avant qu'un nom pris le suffixe, vide s'il n'a pas changé. Vit une version.
CREATE TABLE placement_choices (
    service_id       TEXT    PRIMARY KEY REFERENCES declared_services (id) ON DELETE CASCADE,
    former_projects  TEXT    NOT NULL,
    proposed_project TEXT    NOT NULL,
    applied          INTEGER NOT NULL DEFAULT 0 CHECK (applied IN (0, 1)),
    former_name      TEXT    NOT NULL DEFAULT '',
    created_at       INTEGER NOT NULL
);

-- Pas 1 : chaque projet reçoit son principal, « production ». L'identifiant a
-- la forme d'ident.New.
INSERT INTO environments (id, project_id, name, main, created_at, updated_at)
SELECT 'env_' || lower(hex(randomblob(8))), id, 'production', 1, created_at, created_at
FROM projects;

-- Pas 2 : un service d'un seul projet entre dans son principal.
UPDATE declared_services SET environment_id = (
    SELECT e.id FROM project_services ps JOIN environments e ON e.project_id = ps.project_id AND e.main = 1
    WHERE ps.service_id = declared_services.id
)
WHERE (SELECT COUNT(*) FROM project_services WHERE service_id = declared_services.id) = 1;

-- R-C1-3 : un nom par environnement et par machine pour un service rangé, par
-- machine pour un non rangé. Qu'un non rangé ne porte pas le nom d'un rangé de
-- sa machine, aucun index ne le voit : le code le refuse. Les index se posent
-- une fois les services d'un seul projet rangés.
DROP INDEX declared_services_name;
CREATE UNIQUE INDEX declared_services_placed ON declared_services (environment_id, name, machine_id) WHERE environment_id IS NOT NULL;
CREATE UNIQUE INDEX declared_services_unplaced ON declared_services (machine_id, name) WHERE environment_id IS NULL;
CREATE INDEX declared_services_environment ON declared_services (environment_id);

-- Pas 7 : project_services part. L'étape Go lit les anciennes appartenances
-- dans cette copie, propre à la connexion de la migration, et l'efface.
CREATE TEMP TABLE former_memberships AS SELECT project_id, service_id FROM project_services;
DROP TABLE project_services;

-- Pas 6 : un composant que l'étape Go écrit pour une page qui perd un service
-- porte l'instant de la migration ; NULL : saisi par une personne (ARB-20).
ALTER TABLE status_components ADD COLUMN frozen_at INTEGER;

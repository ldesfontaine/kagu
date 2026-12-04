-- Les fichiers déclarés d'une unité (D4, R-D4-1). Un contenu vit une fois,
-- par son empreinte, dans file_contents : 64 Kio au plus. service_files
-- relie une unité (par son nom, réécrit avec le service) à un contenu ;
-- target_path est vide pour un fichier monté avec son dossier (conf_dir).
-- Un contenu qu'aucun fichier ni l'instantané d'aucune version ne cite part
-- dans la transaction qui l'a laissé (store.purgeFileContents).
CREATE TABLE file_contents (
    sha256  TEXT    PRIMARY KEY CHECK (length(sha256) = 64 AND sha256 NOT GLOB '*[^0-9a-f]*'),
    content BLOB    NOT NULL,
    size    INTEGER NOT NULL CHECK (size BETWEEN 0 AND 65536 AND size = length(content))
);

CREATE TABLE service_files (
    id             TEXT    PRIMARY KEY,
    service_id     TEXT    NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    unit_name      TEXT    NOT NULL,
    name           TEXT    NOT NULL CHECK (name <> '' AND instr(name, '..') = 0),
    target_path    TEXT    NOT NULL DEFAULT '',
    content_sha256 TEXT    NOT NULL REFERENCES file_contents (sha256) ON DELETE RESTRICT,
    size           INTEGER NOT NULL,
    refs           TEXT    NOT NULL DEFAULT '[]',
    position       INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX service_files_name ON service_files (service_id, unit_name, name);
CREATE UNIQUE INDEX service_files_path ON service_files (service_id, unit_name, target_path) WHERE target_path <> '';
CREATE INDEX service_files_content ON service_files (content_sha256);

-- Le dossier du conteneur où se monte conf/<unité> entier ; vide, chaque
-- fichier se monte seul.
ALTER TABLE service_units ADD COLUMN conf_dir TEXT NOT NULL DEFAULT '';

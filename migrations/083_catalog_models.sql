-- Le catalogue de modèles (T08-02). Les modèles officiels viennent de
-- catalog.tar.gz, dans l'archive signée d'une version ; serve les relit de la
-- bibliothèque des versions (source « release », source_ref = la version).
-- Un modèle importé à la main (source « import », T08-05) vit dans la même
-- table. Pas de CHECK sur la catégorie ni la nature : directory.Categories()
-- et Natures() sont les seules listes, la lecture du modèle les refuse.
-- digest : sha256 du fichier model.yml, ce que la confirmation de l'assistant
-- porte. fragment : le bloc service du modèle, tel qu'écrit.
CREATE TABLE catalog_models (
    name         TEXT    NOT NULL,
    version      INTEGER NOT NULL CHECK (version >= 1),
    source       TEXT    NOT NULL CHECK (source IN ('release', 'import')),
    source_ref   TEXT,
    digest       TEXT    NOT NULL,
    title        TEXT    NOT NULL,
    summary      TEXT    NOT NULL,
    category     TEXT    NOT NULL,
    nature       TEXT    NOT NULL,
    needs_memory TEXT,
    needs_disk   TEXT,
    fragment     TEXT    NOT NULL,
    icon         BLOB,
    icon_type    TEXT,
    cover        BLOB,
    cover_type   TEXT,
    imported_at  INTEGER NOT NULL,
    PRIMARY KEY (name, version)
);

-- Les variables secrètes d'un service (D3 §5) : le nom et ce qu'on sait de
-- lui, jamais la valeur (R-D3-1, R-SEC-1). Aucune colonne ne peut en garder
-- une : un nom suit le motif des clés d'env (agentwire.IsComposeEnvKey), que
-- le CHECK redit en GLOB pour une écriture qui contournerait l'annuaire.
-- declared = 0 : un nom vu sur la machine et non déclaré. present et seen_at :
-- ce que l'agent a vu au dernier rapport de déploiement, NULL tant qu'il n'a
-- rien dit. 64 lignes par service au plus, tenues par l'annuaire.
CREATE TABLE service_variables (
    service_id TEXT    NOT NULL REFERENCES declared_services (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL CHECK (
        length(name) BETWEEN 1 AND 64 AND name GLOB '[A-Za-z_]*' AND name NOT GLOB '*[^A-Za-z0-9_]*'
    ),
    declared   INTEGER NOT NULL CHECK (declared IN (0, 1)),
    required   INTEGER NOT NULL DEFAULT 0 CHECK (required IN (0, 1)),
    birth      TEXT    NOT NULL DEFAULT 'typed' CHECK (birth IN ('typed', 'generated')),
    generator  TEXT    NOT NULL DEFAULT '' CHECK (generator IN ('', 'password', 'hex', 'base64url')),
    length     INTEGER NOT NULL DEFAULT 0,
    aliases    TEXT    NOT NULL DEFAULT '[]' CHECK (
        json_valid(aliases) AND json_type(aliases) = 'array' AND json_array_length(aliases) <= 4
    ),
    source     TEXT    NOT NULL DEFAULT 'operator' CHECK (source IN ('operator', 'model')),
    help       TEXT    NOT NULL DEFAULT '',
    present    INTEGER CHECK (present IN (0, 1)),
    seen_at    INTEGER,
    PRIMARY KEY (service_id, name),
    CHECK (
        (birth = 'typed' AND generator = '' AND length = 0)
        OR (birth = 'generated' AND generator <> '' AND length BETWEEN 16 AND 128)
    )
);

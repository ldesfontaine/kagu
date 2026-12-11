-- Ce que l'opérateur a dit attendre (E2, R-E2-4, R-E2-5) : un port que
-- l'explication ne trouve pas, une clé SSH dont il connaît l'empreinte. Le
-- relevé des ports et des clés est remplacé à chaque rapport ; ces deux
-- tables, non : un geste de niveau 3, écrit par l'interface seule.
CREATE TABLE expected_ports (
    machine_id TEXT    NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    port       INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    protocol   TEXT    NOT NULL CHECK (protocol IN ('tcp', 'udp')),
    note       TEXT    NOT NULL DEFAULT '',
    created_by TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (machine_id, port, protocol)
);

-- L'empreinte vaut sur toutes les machines : aucune clé étrangère.
CREATE TABLE known_ssh_keys (
    fingerprint TEXT    PRIMARY KEY,
    label       TEXT    NOT NULL,
    created_by  TEXT    NOT NULL,
    created_at  INTEGER NOT NULL
);

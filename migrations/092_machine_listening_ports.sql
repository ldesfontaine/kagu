-- Ce qui écoute sur une machine (E2, R-E2-3) : le dernier relevé de ses ports,
-- remplacé à chaque rapport. Jamais l'adresse d'écoute : la portée suffit.
-- L'explication d'un port (service, Docker, Kagu, attendu) n'est pas ici : elle
-- se calcule à la lecture, parce qu'elle change quand un service se déploie.
CREATE TABLE machine_listening_ports (
    machine_id    TEXT    NOT NULL REFERENCES machines (id) ON DELETE CASCADE,
    port          INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    protocol      TEXT    NOT NULL CHECK (protocol IN ('tcp', 'udp')),
    reach         TEXT    NOT NULL CHECK (reach IN ('loopback', 'any', 'address')),
    -- Le compte propriétaire de la socket ; vide quand l'agent ne l'a pas lu.
    account       TEXT    NOT NULL DEFAULT '',
    first_seen_at INTEGER NOT NULL,
    -- Les relevés de suite qui l'ont porté ; un port qui disparaît repart de 1.
    seen_count    INTEGER NOT NULL CHECK (seen_count >= 1),
    collected_at  INTEGER NOT NULL,
    PRIMARY KEY (machine_id, port, protocol, reach)
);

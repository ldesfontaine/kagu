-- L'entretien du système (E1, R-E1-5) : le dernier relevé des mises à jour
-- que l'agent a lu sur une machine à apt, remplacé à chaque rapport. Une
-- machine sans ligne n'a rien rapporté (un agent plus ancien).
CREATE TABLE machine_os_updates (
    machine_id         TEXT    PRIMARY KEY REFERENCES machines (id) ON DELETE CASCADE,
    -- Vide : la machine n'a pas apt, rien d'autre n'est alors lu.
    package_manager    TEXT    NOT NULL CHECK (package_manager IN ('', 'apt')),
    -- Non vide : apt n'a rien rendu, les comptes sont inconnus (liste fermée).
    reason             TEXT    NOT NULL DEFAULT '' CHECK (reason IN ('', 'timeout', 'apt_failed', 'unreadable')),
    pending            INTEGER NOT NULL DEFAULT 0 CHECK (pending >= 0),
    security           INTEGER NOT NULL DEFAULT 0 CHECK (security >= 0 AND security <= pending),
    reboot_required    INTEGER NOT NULL DEFAULT 0 CHECK (reboot_required IN (0, 1)),
    kernel_running     TEXT    NOT NULL DEFAULT '',
    kernel_installed   TEXT    NOT NULL DEFAULT '',
    -- Zéro : aucune liste de paquets sur la machine.
    lists_refreshed_at INTEGER NOT NULL DEFAULT 0,
    -- Au plus 200 paquets, jugés par le serveur à la réception.
    packages           TEXT    NOT NULL DEFAULT '[]',
    collected_at       INTEGER NOT NULL,
    -- Depuis quand la sécurité, ou un redémarrage, attend ; nul : rien n'attend.
    security_since     INTEGER,
    reboot_since       INTEGER
);

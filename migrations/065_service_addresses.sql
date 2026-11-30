-- Les adresses d'un service : un hôte et un chemin, uniques sur toute
-- l'installation (R-D5-2). « routed » : Kagu écrit la route ; « checked » :
-- Kagu la vérifie seulement, elle est tenue ailleurs. Le port est le port
-- interne du service, jamais celui d'une public_url.
CREATE TABLE service_addresses (
    id         TEXT    PRIMARY KEY,
    service_id TEXT    NOT NULL REFERENCES declared_services(id) ON DELETE CASCADE,
    host       TEXT    NOT NULL,
    path       TEXT    NOT NULL DEFAULT '/',
    unit_name  TEXT    NOT NULL DEFAULT '',
    port       INTEGER NOT NULL DEFAULT 0,
    kind       TEXT    NOT NULL CHECK (kind IN ('routed', 'checked')),
    created_at INTEGER NOT NULL,
    UNIQUE (host, path)
);

CREATE INDEX idx_service_addresses_service ON service_addresses(service_id);

-- Le dernier relevé de chaque adresse, seul : le précédent est écrasé. Trois
-- lignes (nom, certificat, réponse), chacune avec son ton, sa raison d'une
-- liste fermée et la phrase « ce qu'il reste à faire » (clé de catalogue et
-- arguments en JSON ; vide : aucune phrase).
CREATE TABLE address_verdicts (
    address_id       TEXT    PRIMARY KEY REFERENCES service_addresses(id) ON DELETE CASCADE,
    checked_at       INTEGER NOT NULL,
    name_tone        TEXT    NOT NULL DEFAULT 'idle',
    name_reason      TEXT    NOT NULL DEFAULT '',
    name_todo        TEXT    NOT NULL DEFAULT '',
    certificate_tone TEXT    NOT NULL DEFAULT 'idle',
    certificate_reason TEXT  NOT NULL DEFAULT '',
    certificate_todo TEXT    NOT NULL DEFAULT '',
    certificate_not_after INTEGER,
    answer_tone      TEXT    NOT NULL DEFAULT 'idle',
    answer_reason    TEXT    NOT NULL DEFAULT '',
    answer_todo      TEXT    NOT NULL DEFAULT '',
    answer_code      INTEGER,
    -- Le texte reçu du service, nettoyé et borné (untrusted) : le seul champ
    -- du verdict qui porte du texte d'un tiers.
    answer_received  TEXT    NOT NULL DEFAULT ''
);

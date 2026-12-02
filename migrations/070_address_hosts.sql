-- Un hôte n'appartient qu'à un service (R-D5-16) : toutes les adresses d'un
-- même hôte sont d'un seul service, quel que soit leur chemin.
-- UNIQUE(host, path) de service_addresses ne le dit pas ; la clé primaire de
-- cette table le juge, et le refus « address.host_taken » en vient. L'hôte y
-- est sous sa forme canonique (kit/shape) : minuscules, sans point final.
-- La table se remplit depuis les adresses existantes par l'étape Go de la
-- migration, qui donne l'hôte au service le plus ancien.
CREATE TABLE address_hosts (
    host       TEXT PRIMARY KEY,
    service_id TEXT NOT NULL REFERENCES declared_services(id) ON DELETE CASCADE
);

CREATE INDEX idx_address_hosts_service ON address_hosts(service_id);

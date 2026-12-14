-- Le dernier rapport de ports reçu de chaque machine (E2, R-E2-3), numéro
-- provisoire (FIX-REVUE-T10-08b : à confirmer au train).
-- listed : le rapport portait la clé « listening » ; sinon l'agent ne sait pas
-- (agent d'avant, table illisible) et les ports gardés sont ceux d'un relevé
-- plus ancien, dits non observés à la lecture.
-- read_at : l'instant de lecture que l'agent date (ns, 0 chez un agent d'avant) ;
-- un rapport redit à la reconnexion le porte encore, et ne compte pas deux fois.
CREATE TABLE machine_listening_reports (
    machine_id  TEXT    PRIMARY KEY REFERENCES machines (id) ON DELETE CASCADE,
    listed      INTEGER NOT NULL CHECK (listed IN (0, 1)),
    read_at     INTEGER NOT NULL DEFAULT 0,
    received_at INTEGER NOT NULL
);

-- Les ports déjà gardés viennent d'un rapport qui portait la clé.
INSERT INTO machine_listening_reports (machine_id, listed, read_at, received_at)
SELECT machine_id, 1, 0, MAX(collected_at) FROM machine_listening_ports GROUP BY machine_id;

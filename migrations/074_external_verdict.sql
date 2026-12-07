-- Le verdict de « Tester » (R-E3-14, R-E3-15) : trois faits sur la
-- destination, NULL tant qu'aucun test ne les a éprouvés (« non vérifié »).
-- scoped : les identifiants de chaque source se sont vu refuser le préfixe de
-- chacune des autres. single_machine : l'un d'eux liste le préfixe d'une
-- autre. locked : chaque source s'est vu refuser l'effacement de la version de
-- son objet témoin. unlocked_reason dit ce qui a manqué quand locked = 0.
ALTER TABLE external_destinations ADD COLUMN scoped INTEGER CHECK (scoped IN (0, 1));
ALTER TABLE external_destinations ADD COLUMN locked INTEGER CHECK (locked IN (0, 1));
ALTER TABLE external_destinations ADD COLUMN single_machine INTEGER CHECK (single_machine IN (0, 1));
ALTER TABLE external_destinations ADD COLUMN unlocked_reason TEXT NOT NULL DEFAULT '';

-- Les deux essais de chaque source, comme sa mise à disposition : le dernier
-- ordre, son état, sa raison d'échec, et l'issue fermée que l'agent rapporte.
ALTER TABLE external_sources ADD COLUMN witness_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE external_sources ADD COLUMN witness_state TEXT NOT NULL DEFAULT ''
    CHECK (witness_state IN ('', 'sent', 'running', 'succeeded', 'failed', 'refused'));
ALTER TABLE external_sources ADD COLUMN witness_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE external_sources ADD COLUMN witness_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE external_sources ADD COLUMN neighbour_run_id TEXT NOT NULL DEFAULT '';
ALTER TABLE external_sources ADD COLUMN neighbour_state TEXT NOT NULL DEFAULT ''
    CHECK (neighbour_state IN ('', 'sent', 'running', 'succeeded', 'failed', 'refused'));
ALTER TABLE external_sources ADD COLUMN neighbour_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE external_sources ADD COLUMN neighbour_outcome TEXT NOT NULL DEFAULT '';

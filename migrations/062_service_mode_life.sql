-- Le mode d'un service et où il en est (D1 §5, R-D1-1) ; son dossier sur la
-- machine, relatif à la racine de l'agent (R-OBJ-7). La suite, l'étape Go de
-- la 062 dans la même transaction, passe en « managed » les services déjà
-- déployés et range ceux qui n'ont pas d'environnement (R-D1-9) : elle lit
-- « déployé » là où le déploiement le définit.

ALTER TABLE declared_services ADD COLUMN mode TEXT NOT NULL DEFAULT 'observed'
    CHECK (mode IN ('observed', 'managed', 'free') AND (mode = 'observed' OR environment_id IS NOT NULL));
ALTER TABLE declared_services ADD COLUMN life TEXT NOT NULL DEFAULT 'declared'
    CHECK (life IN ('declared', 'running', 'rolled_back', 'failed', 'awaiting_decision', 'stopped', 'removed'));
-- <projet>/<service>-<environnement> pour un service neuf ; le projet Compose,
-- à un étage, pour un service déployé avant ; vide pour un service observé.
ALTER TABLE declared_services ADD COLUMN folder TEXT NOT NULL DEFAULT '';

-- Un dossier par machine parmi les services gérés et libres (R-OBJ-7), retiré
-- par la 028 et rendu ici. Tous les services naissent « observed » : l'index se
-- pose avant que l'étape Go en passe en « managed ».
CREATE UNIQUE INDEX declared_services_folder ON declared_services (machine_id, folder) WHERE mode IN ('managed', 'free');

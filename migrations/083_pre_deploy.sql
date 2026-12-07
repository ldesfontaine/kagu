-- Les commandes d'avant déploiement d'une unité (D2 §5, R-D2-6) : une liste
-- de commandes, chacune une liste d'arguments, lancées par
-- « docker compose run --rm » avant up. migrates_on_start : l'unité migre sa
-- base au démarrage (R-D1-12). Avec l'un ou l'autre, pas de retour seul
-- (R-D2-5, R-VIE-4).
ALTER TABLE service_units ADD COLUMN pre_deploy TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN migrates_on_start INTEGER NOT NULL DEFAULT 0 CHECK (migrates_on_start IN (0, 1));

-- La commande de premier démarrage du service (R-D2-15), en JSON
-- {unit, command} ; vide : aucune. first_start_done : le premier démarrage
-- sain a eu lieu, elle ne tourne plus.
ALTER TABLE declared_services ADD COLUMN first_start TEXT NOT NULL DEFAULT '';
ALTER TABLE declared_services ADD COLUMN first_start_done INTEGER NOT NULL DEFAULT 0 CHECK (first_start_done IN (0, 1));
-- Un service qui a déjà tenu une version a eu son premier démarrage.
UPDATE declared_services SET first_start_done = 1
    WHERE id IN (SELECT service_id FROM service_releases WHERE state IN ('active', 'superseded'));

-- La version a lancé des commandes d'avant (R-D2-5).
ALTER TABLE service_releases ADD COLUMN pre_deploy_ran INTEGER NOT NULL DEFAULT 0 CHECK (pre_deploy_ran IN (0, 1));

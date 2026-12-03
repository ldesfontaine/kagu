-- Les dossiers de données d'une unité (D1 §5, R-D1-4) : une liste JSON
-- [{name, path, dir}], où dir est figé à l'ajout du dossier (R-VIE-7). Le
-- data_path d'avant devient un dossier nommé « data », dont le dir est le
-- nom de l'unité tel quel : aucun dossier en place ne bouge. data_path,
-- recopiée, part : plus rien ne la lit (le data_path d'un fichier d'apply
-- est une clé du fichier, pas la colonne).
-- Puis la commande et l'entrypoint (listes JSON), et la limite de mémoire
-- en Mio (0 : aucune).
ALTER TABLE service_units ADD COLUMN data_mounts TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN command TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN entrypoint TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN memory_limit_mb INTEGER NOT NULL DEFAULT 0
    CHECK (memory_limit_mb = 0 OR memory_limit_mb BETWEEN 16 AND 1048576);

UPDATE service_units
SET data_mounts = json_array(json_object('name', 'data', 'path', data_path, 'dir', name))
WHERE data_path <> '';

ALTER TABLE service_units DROP COLUMN data_path;

-- Le run d'un maillon de Chain (action.Chain, brique B-2) ; NULL : l'ordre
-- n'est pas parti, ou on ne sait pas. NULL aussi hors des sujets chain:.
-- Aucune clé étrangère, comme le reste de gesture_steps : une chaîne survit
-- à la purge de ses runs jusqu'à la sienne.
ALTER TABLE gesture_steps ADD COLUMN run_id TEXT;

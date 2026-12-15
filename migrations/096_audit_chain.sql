-- La chaîne du journal : chaque ligne porte l'empreinte de la précédente
-- (prev_hash) et la sienne (hash), calculées dans la transaction qui l'écrit.
-- NULL pour les lignes d'avant cette migration : la chaîne part de la
-- première ligne qui en a une.
ALTER TABLE audit_events ADD COLUMN prev_hash TEXT;
ALTER TABLE audit_events ADD COLUMN hash TEXT;

-- Le déclencheur d'ajout seul garde aussi les deux colonnes neuves.
DROP TRIGGER audit_events_append_only;

CREATE TRIGGER audit_events_append_only
BEFORE UPDATE ON audit_events
WHEN NEW.apply_id IS NOT NULL
    OR NEW.id IS NOT OLD.id
    OR NEW.at IS NOT OLD.at
    OR NEW.actor_kind IS NOT OLD.actor_kind
    OR NEW.actor_name IS NOT OLD.actor_name
    OR NEW.actor_label IS NOT OLD.actor_label
    OR NEW.action IS NOT OLD.action
    OR NEW.object_kind IS NOT OLD.object_kind
    OR NEW.object_id IS NOT OLD.object_id
    OR NEW.object_name IS NOT OLD.object_name
    OR NEW.details IS NOT OLD.details
    OR NEW.prev_hash IS NOT OLD.prev_hash
    OR NEW.hash IS NOT OLD.hash
BEGIN
    SELECT RAISE(ABORT, 'audit_events is append-only');
END;

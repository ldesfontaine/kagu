-- Le rang de la version que reprend un retour (R-D2-3, T06-19) : la nouvelle
-- version dit « reprend N ». NULL quand la version n'est pas un retour.
ALTER TABLE service_releases ADD COLUMN reverts_number INTEGER CHECK (reverts_number IS NULL OR reverts_number >= 1);

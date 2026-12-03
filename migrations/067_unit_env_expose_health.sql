-- Le vocabulaire Compose d'une unité (D1 §5) : ses variables (objet JSON), ses
-- ports internes et les unités qu'elle attend (listes JSON), son contrôle de
-- santé (objet JSON, vide : aucun). Une unité d'avant n'en a aucun et rend
-- les octets d'aujourd'hui (R-D1-5).
ALTER TABLE service_units ADD COLUMN env TEXT NOT NULL DEFAULT '{}';
ALTER TABLE service_units ADD COLUMN expose TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN depends_on TEXT NOT NULL DEFAULT '[]';
ALTER TABLE service_units ADD COLUMN health TEXT NOT NULL DEFAULT '';

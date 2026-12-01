-- Le domaine de base et le nom public d'une machine (D5 R-D5-6, R-D5-22,
-- R-D5-23). Vides par défaut : une machine d'avant n'en a pas.
--
-- Un domaine de base n'appartient qu'à une machine : l'index en est le seul
-- juge. Les machines sans domaine se partagent le vide. Le nom public n'a pas
-- d'index : deux machines derrière la même box peuvent le porter.
ALTER TABLE machines ADD COLUMN base_domain TEXT NOT NULL DEFAULT '';
ALTER TABLE machines ADD COLUMN public_name TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX machines_base_domain ON machines (base_domain) WHERE base_domain != '';

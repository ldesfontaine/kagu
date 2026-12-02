-- L'unité qui porte une adresse rejoint le réseau de son service avec le
-- proxy (D1 §5, R-ADR-9) ; D5 pose le champ. Une unité d'avant ne rejoint
-- rien et rend les octets d'aujourd'hui (R-D1-5).
ALTER TABLE service_units ADD COLUMN join_proxy INTEGER NOT NULL DEFAULT 0 CHECK (join_proxy IN (0, 1));

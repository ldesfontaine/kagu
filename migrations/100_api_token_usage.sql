-- Usage d'un jeton (T11-12, D8, A4). « agent » : un agent IA, ce que tout
-- jeton d'avant était ; « ci » : le jeton qu'une intégration continue
-- présente pour déployer un seul service. G2 les sépare ; la création en
-- borne la forme (R-D8-4).
ALTER TABLE api_tokens ADD COLUMN usage TEXT NOT NULL DEFAULT 'agent' CHECK (usage IN ('agent', 'ci'));

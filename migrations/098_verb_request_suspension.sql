-- La suspension des demandes d'un jeton après trois refus d'une personne en
-- une heure (R-G2-9), numéro provisoire (T11-16 : 098, à confirmer au train).
-- requests_suspended_at : l'instant où le jeton a perdu le droit de déposer des
-- demandes ; NULL tant qu'il l'a. « Relancer » l'efface.
-- verb_request_refusals : un clic « Refuser » par ligne, pour la fenêtre
-- glissante ; ni l'échéance, ni la caducité, ni le refus d'un verbe retiré n'y
-- écrivent. Les lignes plus vieilles que la fenêtre sont effacées à l'écriture.
ALTER TABLE api_tokens ADD COLUMN requests_suspended_at INTEGER;

CREATE TABLE verb_request_refusals (
    token_id   TEXT    NOT NULL REFERENCES api_tokens (id) ON DELETE CASCADE,
    refused_at INTEGER NOT NULL
);

CREATE INDEX verb_request_refusals_token ON verb_request_refusals (token_id, refused_at);

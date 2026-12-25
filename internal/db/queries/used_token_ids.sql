-- name: ClaimTokenID :execrows
-- One row the first time a token id is seen, zero on a replay.
INSERT INTO used_token_ids (jti, expires_at) VALUES ($1, $2)
ON CONFLICT (jti) DO NOTHING;

-- name: PruneTokenIDs :execrows
DELETE FROM used_token_ids WHERE expires_at < now();

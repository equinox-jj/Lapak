-- +goose Up
-- A phone gets push while its session lasts, so that logging out, removing the
-- device, resetting the password and suspending the user all end it.
ALTER TABLE device_tokens DROP CONSTRAINT device_tokens_pkey;
ALTER TABLE device_tokens
  DROP COLUMN user_id,
  ADD COLUMN session_id uuid PRIMARY KEY REFERENCES sessions ON DELETE CASCADE,
  ADD UNIQUE (token);

-- +goose Down
ALTER TABLE device_tokens ADD COLUMN user_id uuid REFERENCES users ON DELETE CASCADE;
UPDATE device_tokens d SET user_id = s.user_id FROM sessions s WHERE s.id = d.session_id;
ALTER TABLE device_tokens DROP CONSTRAINT device_tokens_token_key;
ALTER TABLE device_tokens
  DROP COLUMN session_id,
  ALTER COLUMN user_id SET NOT NULL,
  ADD PRIMARY KEY (token);

-- A message can be a photo. Its text then says so, for apps that don't show photos yet.
ALTER TABLE messages ADD COLUMN photo_key TEXT;

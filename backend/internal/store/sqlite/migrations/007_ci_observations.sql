ALTER TABLE queue_items ADD COLUMN ci_observation_json TEXT NOT NULL DEFAULT '';
ALTER TABLE queue_batches ADD COLUMN ci_observation_json TEXT NOT NULL DEFAULT '';

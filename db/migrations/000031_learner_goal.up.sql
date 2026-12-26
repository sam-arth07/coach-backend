-- What a learner wants to achieve, in their own words. Empty until they say so.
-- Coaches they have a conversation with can read it.
ALTER TABLE coachee_profiles ADD COLUMN goal TEXT NOT NULL DEFAULT '';

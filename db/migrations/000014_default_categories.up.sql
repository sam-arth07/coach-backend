-- The app can't list or filter coaches without categories, and nothing but the
-- sample-data script created them, so a new hosted database had none.
INSERT INTO categories (id, name) VALUES
    ('music', 'Music'),
    ('fitness', 'Fitness'),
    ('dance', 'Dance'),
    ('art', 'Art'),
    ('coding', 'Coding'),
    ('languages', 'Languages'),
    ('chess', 'Chess')
ON CONFLICT (id) DO NOTHING;

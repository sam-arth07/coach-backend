-- Categories a coach already uses stay, or their profile would lose them.
DELETE FROM categories c
WHERE c.id IN ('music', 'fitness', 'dance', 'art', 'coding', 'languages', 'chess')
  AND NOT EXISTS (SELECT 1 FROM coach_categories cc WHERE cc.category_id = c.id);

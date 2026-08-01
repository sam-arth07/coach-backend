-- name: UpsertUserByClerkID :one
INSERT INTO users (clerk_user_id, phone_number)
VALUES ($1, $2)
ON CONFLICT (clerk_user_id) DO UPDATE SET phone_number = EXCLUDED.phone_number
RETURNING *;

-- name: GetUserByClerkID :one
SELECT * FROM users WHERE clerk_user_id = $1;

-- name: GetUserRoles :many
SELECT role FROM user_roles WHERE user_id = $1;

-- name: AddUserRole :exec
INSERT INTO user_roles (user_id, role)
VALUES ($1, $2)
ON CONFLICT (user_id, role) DO NOTHING;

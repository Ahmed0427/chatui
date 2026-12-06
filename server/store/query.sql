-- name: InsertName :exec
INSERT INTO names (name) VALUES (?);

-- name: InsertUser :one
INSERT INTO users (username, pass_hash) VALUES (?, ?)
RETURNING *;

-- name: GetUserByName :one
SELECT * FROM users WHERE username = ?;

-- name: GetUsersByNames :many
SELECT id, username FROM users
WHERE username IN (sqlc.slice(names));

-- name: InsertConv :one
INSERT INTO conversations (name) VALUES (?)
RETURNING *;

-- name: InsertMember :exec
INSERT INTO members (conv_id, user_id) VALUES (?, ?);

-- name: FindDM :one
SELECT c.* FROM conversations c
JOIN members a ON a.conv_id = c.id AND a.user_id = @user_a
JOIN members b ON b.conv_id = c.id AND b.user_id = @user_b
WHERE c.name IS NULL;

-- name: ListConvsForUser :many
SELECT c.* FROM conversations c
JOIN members m ON m.conv_id = c.id
WHERE m.user_id = ?
ORDER BY c.id;

-- name: ConvMemberNames :many
SELECT u.username FROM members m
JOIN users u ON u.id = m.user_id
WHERE m.conv_id = ?
ORDER BY u.username;

-- name: ConvMemberIDs :many
SELECT user_id FROM members WHERE conv_id = ?;

-- name: IsMember :one
SELECT EXISTS (
  SELECT 1 FROM members WHERE conv_id = ? AND user_id = ?
);

-- name: InsertMessage :one
INSERT INTO messages (conv_id, sender_id, text, created_at)
VALUES (?, ?, ?, ?)
RETURNING id, created_at;

-- name: MessagesSince :many
SELECT m.id, m.conv_id, u.username AS sender, m.text, m.created_at
FROM messages m
JOIN members mb ON mb.conv_id = m.conv_id
JOIN users u ON u.id = m.sender_id
WHERE mb.user_id = @user_id AND m.id > @after_id
ORDER BY m.id;

-- name: InsertReview :one
-- No row when the item already has a review.
INSERT INTO reviews (order_item_id, user_id, product_id, rating, comment)
VALUES (@order_item_id, @user_id, @product_id, @rating, sqlc.narg(comment))
ON CONFLICT (order_item_id) DO NOTHING
RETURNING *;

-- name: ReplyToReview :one
-- Only reviews of products of this store.
UPDATE reviews r SET seller_reply = @reply::text
FROM products p
WHERE r.id = @id AND p.id = r.product_id AND p.store_id = @store_id
RETURNING r.*;

-- name: ListReviews :many
-- The cursor is the last review of the previous page.
SELECT sqlc.embed(r), u.full_name
FROM reviews r JOIN users u ON u.id = r.user_id
WHERE r.product_id = @product_id
  AND (sqlc.narg(before_id)::uuid IS NULL
       OR (r.created_at, r.id) < (SELECT b.created_at, b.id FROM reviews b WHERE b.id = sqlc.narg(before_id)))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @max_rows::bigint;

//go:build integration

package access

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

func testCache(t *testing.T) *cache {
	t.Helper()
	opts, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}

	client := redis.NewClient(opts)
	t.Cleanup(func() { _ = client.Close() })
	return newCache(client)
}

// Another API process may change a role while this one reads the database.
func TestCacheIgnoresGrantsReadBeforeAChange(t *testing.T) {
	c := testCache(t)
	user := uuid.New()
	load := func(permission string, during func()) string {
		t.Helper()
		g, err := c.grants(t.Context(), user, func(context.Context, uuid.UUID) (grants, error) {
			during()
			return grants{{nil, permission}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}

		return g[0].Permission
	}

	load("old", func() { c.clear(t.Context()) })
	if got := load("new", func() {}); got != "new" {
		t.Errorf("got %q after the change", got)
	}
}

func TestStoreRoutesNeedARoleInThatStore(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(pool.Close)

	// The user is a seller in the first store only.
	var userID, ownStore, otherStore uuid.UUID
	err = pool.QueryRow(t.Context(), `
		WITH u AS (INSERT INTO users (email, full_name) VALUES ($1, 'Siti') RETURNING id),
		o AS (INSERT INTO users (email, full_name) VALUES ('other-' || $1, 'Budi') RETURNING id),
		a AS (INSERT INTO stores (owner_id, name, slug) SELECT id, id::text, id::text FROM u RETURNING id),
		b AS (INSERT INTO stores (owner_id, name, slug) SELECT id, id::text, id::text FROM o RETURNING id),
		ur AS (
			INSERT INTO user_roles (user_id, role_id, store_id)
			SELECT u.id, r.id, a.id FROM u, a, roles r WHERE r.code = 'seller'
		)
		SELECT u.id, a.id, b.id FROM u, a, b`, uuid.NewString()+"@example.com").Scan(&userID, &ownStore, &otherStore)
	if err != nil {
		t.Fatal(err)
	}

	h := NewHandler(NewService(pool, NewRepository(pool), testCache(t)))
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) { httpx.SetIdentity(c, httpx.Identity{UserID: userID}) })
	for path, permission := range map[string]string{"products": "product:write", "approval": "store:approve"} {
		r.GET("/stores/:storeId/"+path, func(c *gin.Context) { h.Authorize(c, permission) }, func(c *gin.Context) {
			c.Status(204)
		})
	}

	for path, want := range map[string]int{
		ownStore.String() + "/products":   204,
		otherStore.String() + "/products": 404,
		uuid.NewString() + "/products":    404,
		"nonsense/products":               404,
		ownStore.String() + "/approval":   403,
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/stores/"+path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d %s, want %d", path, w.Code, w.Body, want)
		}
	}
}

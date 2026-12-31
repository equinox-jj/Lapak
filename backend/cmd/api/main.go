// Command api serves the REST API.
package main

import (
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
	"github.com/equinox-jj/Lapak/backend/internal/modules/access"
	"github.com/equinox-jj/Lapak/backend/internal/modules/admin"
	"github.com/equinox-jj/Lapak/backend/internal/modules/agent"
	"github.com/equinox-jj/Lapak/backend/internal/modules/auth"
	"github.com/equinox-jj/Lapak/backend/internal/modules/cart"
	"github.com/equinox-jj/Lapak/backend/internal/modules/catalog"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
	"github.com/equinox-jj/Lapak/backend/internal/modules/inventory"
	"github.com/equinox-jj/Lapak/backend/internal/modules/notification"
	"github.com/equinox-jj/Lapak/backend/internal/modules/order"
	"github.com/equinox-jj/Lapak/backend/internal/modules/payment"
	"github.com/equinox-jj/Lapak/backend/internal/modules/review"
	"github.com/equinox-jj/Lapak/backend/internal/modules/store"
	"github.com/equinox-jj/Lapak/backend/internal/modules/voucher"
	"github.com/equinox-jj/Lapak/backend/internal/platform/config"
	"github.com/equinox-jj/Lapak/backend/internal/platform/httpserver"
	"github.com/equinox-jj/Lapak/backend/internal/platform/idempotency"
	"github.com/equinox-jj/Lapak/backend/internal/platform/observability"
	"github.com/equinox-jj/Lapak/backend/internal/platform/postgres"
	"github.com/equinox-jj/Lapak/backend/internal/platform/ratelimit"
	"github.com/equinox-jj/Lapak/backend/internal/platform/redis"
	"github.com/equinox-jj/Lapak/backend/internal/platform/storage"
)

type (
	// Handlers are embedded in server under their own names.
	AuthHandler         = auth.Handler
	AccessHandler       = access.Handler
	AdminHandler        = admin.Handler
	StoreHandler        = store.Handler
	CatalogHandler      = catalog.Handler
	InventoryHandler    = inventory.Handler
	CartHandler         = cart.Handler
	CheckoutHandler     = checkout.Handler
	PaymentHandler      = payment.Handler
	OrderHandler        = order.Handler
	NotificationHandler = notification.Handler
	ReviewHandler       = review.Handler
	VoucherHandler      = voucher.Handler
	AgentHandler        = agent.Handler

	// server is every endpoint in the contract. Embed each module's *Handler
	// here; the build fails while an operation in openapi.yaml has no
	// implementation.
	server struct {
		fx.In
		Config  config.Config
		Limiter *ratelimit.Limiter

		*httpserver.Health
		*AuthHandler
		*AccessHandler
		*AdminHandler
		*StoreHandler
		*CatalogHandler
		*InventoryHandler
		*CartHandler
		*CheckoutHandler
		*PaymentHandler
		*OrderHandler
		*NotificationHandler
		*ReviewHandler
		*VoucherHandler
		*AgentHandler
	}
)

var (
	// publicRoutes work without an access token; every other route needs one. Keep
	// it in step with `security: []` in openapi.yaml, which the generator ignores.
	publicRoutes = map[string]bool{
		"GET /healthz":                   true,
		"GET /readyz":                    true,
		"POST /v1/auth/register":         true,
		"POST /v1/auth/verify-email":     true,
		"POST /v1/auth/login":            true,
		"POST /v1/auth/google":           true,
		"POST /v1/auth/refresh":          true,
		"POST /v1/auth/forgot-password":  true,
		"POST /v1/auth/reset-password":   true,
		"GET /v1/categories":             true,
		"GET /v1/banners":                true,
		"GET /v1/stores/by-slug/:slug":   true,
		"GET /v1/products":               true,
		"GET /v1/products/suggest":       true,
		"GET /v1/products/:slug":         true,
		"GET /v1/products/:slug/similar": true,
		"GET /v1/products/:slug/reviews": true,

		// The signature of the provider is checked instead.
		"POST /v1/webhooks/payments/:provider": true,
	}

	// guestRoutes also work without an access token, but refuse a bad one. Keep it in
	// step with `security: [{}, { bearerAuth: [] }]` in openapi.yaml.
	guestRoutes = map[string]bool{
		"GET /v1/cart":                     true,
		"PUT /v1/cart/items/:variantId":    true,
		"DELETE /v1/cart/items/:variantId": true,
	}

	// agentRoutes are the only ones that agent tokens can use, each with the scope
	// it needs. Keep them in step with `x-agent-scope` in openapi.yaml.
	agentRoutes = map[string]string{
		"GET /v1/products":                 "catalog:read",
		"GET /v1/products/:slug":           "catalog:read",
		"GET /v1/cart":                     "cart:write",
		"PUT /v1/cart/items/:variantId":    "cart:write",
		"DELETE /v1/cart/items/:variantId": "cart:write",
		"POST /v1/checkouts/draft":         "checkout:draft",
	}

	// agentOnlyRoutes refuse people. Keep them in step with
	// `security: [{ agentToken: [] }]` in openapi.yaml.
	agentOnlyRoutes = map[string]bool{"POST /v1/checkouts/draft": true}

	// routePermissions are needed besides an access token. Keep them in step with
	// `x-permission` in openapi.yaml, which the generator ignores.
	routePermissions = map[string]string{
		"POST /v1/checkouts":                                   "order:create",
		"GET /v1/checkouts/:id":                                "order:read_own",
		"POST /v1/checkouts/:id/cancel":                        "order:create",
		"POST /v1/checkouts/:id/confirm":                       "order:create",
		"POST /v1/checkouts/:id/pay":                           "order:create",
		"POST /v1/checkouts/preview":                           "order:create",
		"GET /v1/orders":                                       "order:read_own",
		"GET /v1/orders/:id":                                   "order:read_own",
		"GET /v1/orders/:id/events":                            "order:read_own",
		"POST /v1/orders/:id/cancel":                           "order:read_own",
		"POST /v1/orders/:id/confirm-delivery":                 "order:read_own",
		"POST /v1/order-items/:id/review":                      "review:write",
		"PUT /v1/stores/:storeId/reviews/:id/reply":            "store:manage",
		"GET /v1/stores/:storeId/summary":                      "store:manage",
		"GET /v1/stores/:storeId/orders":                       "order:fulfill",
		"GET /v1/stores/:storeId/orders/:id":                   "order:fulfill",
		"POST /v1/stores/:storeId/orders/:id/accept":           "order:fulfill",
		"POST /v1/stores/:storeId/orders/:id/ship":             "order:fulfill",
		"GET /v1/admin/permissions":                            "role:manage",
		"GET /v1/admin/roles":                                  "role:manage",
		"POST /v1/admin/roles":                                 "role:manage",
		"PUT /v1/admin/roles/:id":                              "role:manage",
		"DELETE /v1/admin/roles/:id":                           "role:manage",
		"GET /v1/admin/users":                                  "user:manage",
		"PATCH /v1/admin/users/:id":                            "user:manage",
		"GET /v1/admin/users/:id/roles":                        "role:manage",
		"POST /v1/admin/users/:id/roles":                       "role:manage",
		"DELETE /v1/admin/users/:id/roles/:assignmentId":       "role:manage",
		"GET /v1/admin/stores":                                 "store:approve",
		"POST /v1/admin/stores/:id/:action":                    "store:approve",
		"GET /v1/stores/:storeId/products":                     "product:write",
		"POST /v1/stores/:storeId/products":                    "product:write",
		"PATCH /v1/stores/:storeId/products/:id":               "product:write",
		"POST /v1/stores/:storeId/products/:id/variants":       "product:write",
		"PUT /v1/stores/:storeId/products/:id/images":          "product:write",
		"POST /v1/stores/:storeId/uploads":                     "product:write",
		"PATCH /v1/stores/:storeId/variants/:id":               "product:write",
		"GET /v1/stores/:storeId/inventory":                    "inventory:write",
		"POST /v1/stores/:storeId/inventory/:variantId/adjust": "inventory:write",
		"GET /v1/admin/products":                               "product:moderate",
		"POST /v1/admin/products/:id/block":                    "product:moderate",
		"POST /v1/admin/products/:id/unblock":                  "product:moderate",
		"GET /v1/stores/:storeId/vouchers":                     "voucher:manage",
		"POST /v1/stores/:storeId/vouchers":                    "voucher:manage",
		"POST /v1/stores/:storeId/vouchers/:id/end":            "voucher:manage",
		"GET /v1/admin/vouchers":                               "voucher:manage",
		"POST /v1/admin/vouchers":                              "voucher:manage",
		"POST /v1/admin/vouchers/:id/end":                      "voucher:manage",
		"GET /v1/admin/banners":                                "banner:manage",
		"POST /v1/admin/banners":                               "banner:manage",
		"DELETE /v1/admin/banners/:id":                         "banner:manage",
		"POST /v1/admin/categories":                            "category:manage",
		"PATCH /v1/admin/categories/:id":                       "category:manage",
		"DELETE /v1/admin/categories/:id":                      "category:manage",
		"GET /v1/admin/audit-logs":                             "audit:read",
	}
)

// guard refuses requests over the rate limit or without the access their route
// needs. Users are counted by their ID, so it authenticates them first.
func (s server) guard(c *gin.Context) {
	route := c.Request.Method + " " + c.FullPath()
	isAgent := agent.HasToken(c)
	isGuest := publicRoutes[route] || guestRoutes[route] && c.GetHeader("Authorization") == ""

	switch {
	case isAgent:
		s.AuthenticateAgent(c, agentRoutes[route])
	case !isGuest:
		s.Authenticate(c)
	}
	if c.IsAborted() {
		return
	}

	s.limit(c, route)
	if c.IsAborted() || isAgent || isGuest {
		return
	}

	if agentOnlyRoutes[route] {
		httpx.Fail(c, access.ErrForbidden)
		return
	}

	if permission := routePermissions[route]; permission != "" {
		s.Authorize(c, permission)
	}
}

func options() fx.Option {
	return fx.Options(
		fx.StopTimeout(30*time.Second),
		observability.Module,
		config.Module,
		postgres.Module,
		redis.Module,
		storage.Module,
		ratelimit.Module,
		idempotency.Module,
		httpserver.Module,
		auth.Module,
		access.Module,
		admin.Module,
		store.Module,
		inventory.Module,
		catalog.Module,
		cart.Module,
		checkout.Module,
		payment.Module,
		order.Module,
		notification.Module,
		review.Module,
		voucher.Module,
		agent.Module,
		fx.Provide(
			func(s *auth.Service) access.Accounts { return s },
			func(s *auth.Service) store.Accounts { return s },
			func(s *access.Service) admin.RoleManagers { return s },
			func(s *access.Service) store.Access { return s },
			func(s *store.Service) catalog.Stores { return s },
			func(s *inventory.Service) catalog.Stock { return s },
			func(s *auth.Service) checkout.Accounts { return s },
			func(s *cart.Service) checkout.Carts { return s },
			func(s *inventory.Service) checkout.Stock { return s },
			func(s *voucher.Service) checkout.Vouchers { return s },
			func(s *voucher.Service) checkout.UsedVouchers { return s },
			func(s *checkout.Service) payment.Checkouts { return s },
			func(c *checkout.Canceller) order.Checkouts { return c },
			func(s *payment.Service) order.Payments { return s },
			func(s *inventory.Service) order.Stock { return s },
			func(s *catalog.Service) review.Products { return s },
			func(s *order.Service) review.Orders { return s },
			func(r *gin.Engine) agent.API { return r },
		),
		fx.Invoke(func(r *gin.Engine, s server) {
			// Not in the contract, because MCP has its own.
			r.Any("/mcp", s.ServeMCP)

			openapi.RegisterHandlersWithOptions(r, s, openapi.GinServerOptions{
				Middlewares: []openapi.MiddlewareFunc{s.guard},

				// Called when a path or query parameter has the wrong type.
				ErrorHandler: func(c *gin.Context, err error, _ int) {
					httpx.Fail(c, apperr.New("BAD_REQUEST", err.Error()))
				},
			})
		}),
	)
}

func main() { fx.New(options()).Run() }

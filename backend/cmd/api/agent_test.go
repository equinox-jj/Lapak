//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
)

const everyScope = `"catalog:read","cart:write","checkout:draft"`

// agentToken gives an assistant access and returns the token and its secret.
func (s shopper) agentToken(scopes string) openapi.NewAgentToken {
	s.t.Helper()
	w := s.send("POST", "/v1/me/agent-tokens", s.token, `{"name":" Claude ","scopes":[`+scopes+`]}`)
	s.expect(w, 201, "")

	var res openapi.NewAgentTokenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		s.t.Fatal(err)
	}

	return res.Data
}

func (s shopper) agentTokens() []openapi.AgentToken {
	s.t.Helper()
	w := s.send("GET", "/v1/me/agent-tokens", s.token, "")
	s.expect(w, 200, "")
	if strings.Contains(w.Body.String(), "lapak_agent_") {
		s.t.Error("the list has secrets")
	}

	var res openapi.AgentTokensResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		s.t.Fatal(err)
	}

	return res.Data
}

// draft calls the API as an assistant.
func (s shopper) draft(secret, code string) *httptest.ResponseRecorder {
	return s.send("POST", "/v1/checkouts/draft", secret, `{"voucherCode":"`+code+`"}`)
}

func (s shopper) drafted(w *httptest.ResponseRecorder) openapi.CheckoutDraft {
	s.t.Helper()
	s.expect(w, 201, "")

	var res openapi.CheckoutDraftResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		s.t.Fatal(err)
	}

	return res.Data
}

func (b buyer) confirm(id, key, extra string) *httptest.ResponseRecorder {
	return b.sendKeyed("POST", "/v1/checkouts/"+id+"/confirm", b.token, `{"addressId":"`+b.addressID+`"`+extra+`}`, key)
}

func (b buyer) draftNews() int {
	b.t.Helper()
	return b.count(`SELECT count(*) FROM outbox_events WHERE topic = 'checkout.drafted'
		AND payload->>'userId' = $1`, b.userID())
}

func TestAgentTokens(t *testing.T) {
	s, other := newShopper(t), newShopper(t)
	first := s.agentToken(`"cart:write","catalog:read","cart:write"`)
	second := s.agentToken(`"checkout:draft"`)

	list := s.agentTokens()
	if len(list) != 2 || list[0].Id != second.Token.Id || list[1].Id != first.Token.Id {
		t.Fatalf("got %+v", list)
	}

	days := list[1].ExpiresAt.Sub(list[1].CreatedAt).Hours() / 24
	if list[1].Name != "Claude" || len(list[1].Scopes) != 2 || days < 29.9 || days > 30.1 {
		t.Errorf("got %+v", list[1])
	}

	if s.queryText(`SELECT count(*)::text FROM agent_tokens t WHERE t.user_id = $1::uuid AND strpos(t::text, $2) > 0`,
		s.userID(), first.Secret) != "0" {
		t.Error("the secret is stored")
	}

	revoke := func(s shopper, id string) *httptest.ResponseRecorder {
		return s.send("DELETE", "/v1/me/agent-tokens/"+id, s.token, "")
	}
	other.expect(revoke(other, first.Token.Id), 404, "AGENT_TOKEN_NOT_FOUND")
	s.expect(revoke(s, "x"), 404, "AGENT_TOKEN_NOT_FOUND")
	s.expect(s.send("GET", "/v1/cart", first.Secret, ""), 200, "")
	s.expect(revoke(s, first.Token.Id), 204, "")
	s.expect(revoke(s, first.Token.Id), 404, "AGENT_TOKEN_NOT_FOUND")
	s.expect(s.send("GET", "/v1/cart", first.Secret, ""), 401, "UNAUTHORIZED")
	if len(s.agentTokens()) != 1 {
		t.Error("the list has a revoked token")
	}

	for name, body := range map[string]string{
		"no name":       `{"scopes":["cart:write"]}`,
		"no scopes":     `{"name":"Claude","scopes":[]}`,
		"unknown scope": `{"name":"Claude","scopes":["cart:write","order:pay"]}`,
		"0 days":        `{"name":"Claude","scopes":["cart:write"],"expiresInDays":0}`,
		"91 days":       `{"name":"Claude","scopes":["cart:write"],"expiresInDays":91}`,
	} {
		t.Log(name)
		s.expect(s.send("POST", "/v1/me/agent-tokens", s.token, body), 422, "VALIDATION_ERROR")
	}
}

// TestAgentScopes tries every route of the API with every single scope.
func TestAgentScopes(t *testing.T) {
	s := newShopper(t)
	scopes := []string{"catalog:read", "cart:write", "checkout:draft"}
	secrets := make([]string, len(scopes))
	for i, scope := range scopes {
		secrets[i] = s.agentToken(`"` + scope + `"`).Secret
	}

	var allowed int
	for _, route := range s.engine.Routes() {
		if route.Path == "/mcp" {
			continue
		}

		path := strings.NewReplacer(":storeId", uuid.NewString(), ":id", uuid.NewString()).Replace(route.Path)
		if strings.HasSuffix(path, "/suggest") {
			path += "?q=boot"
		}

		if strings.HasSuffix(path, "/summary") {
			path += "?from=2026-03-01&to=2026-03-01"
		}

		for i, scope := range scopes {
			w := s.sendKeyed(route.Method, path, secrets[i], "{}", uuid.NewString())
			refused := w.Code == 403 && strings.Contains(w.Body.String(), `"AGENT_FORBIDDEN"`)
			if want := agentRoutes[route.Method+" "+route.Path] != scope; refused != want {
				t.Errorf("%s %s with %s: got %d %s", route.Method, route.Path, scope, w.Code, w.Body)
			}

			if !refused {
				allowed++
			}
		}
	}

	if allowed != len(agentRoutes) {
		t.Errorf("%d allowed, want %d", allowed, len(agentRoutes))
	}

	// People cannot use what is only for assistants.
	s.expect(s.draft(s.token, ""), 403, "FORBIDDEN")
	s.expect(s.draft("", ""), 401, "UNAUTHORIZED")
}

func TestAgentTokenEnds(t *testing.T) {
	admin, s := newRoleClient(t, "admin"), newShopper(t)
	use := func(secret string) *httptest.ResponseRecorder { return s.send("GET", "/v1/cart", secret, "") }

	old := s.agentToken(everyScope)
	s.exec(`UPDATE agent_tokens SET expires_at = now() WHERE id = $1::uuid`, old.Token.Id)
	s.expect(use(old.Secret), 401, "UNAUTHORIZED")
	s.expect(use("lapak_agent_WRONG"), 401, "UNAUTHORIZED")
	s.expect(s.send("GET", "/v1/products", "lapak_agent_WRONG", ""), 401, "UNAUTHORIZED") // public, but it was sent

	beforeReset := s.agentToken(everyScope).Secret
	s.expect(s.reset(s.resetToken("1 hour"), newPassword), 204, "")
	s.expect(use(beforeReset), 401, "UNAUTHORIZED")

	s.token = s.tokens(s.login(s.email, newPassword)).AccessToken
	secret := s.agentToken(everyScope).Secret
	s.expect(use(secret), 200, "")
	admin.changedUser(admin.setUser(s.userID(), "suspended"))
	s.expect(use(secret), 403, "ACCOUNT_SUSPENDED")
	admin.changedUser(admin.setUser(s.userID(), "active"))
	s.expect(use(secret), 401, "UNAUTHORIZED")
}

// TestAgentDraftIsConfirmedByTheUser is the feature's "Done when".
func TestAgentDraftIsConfirmedByTheUser(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	boot := seller.stocked("Boot", 1000, 5)
	code := seller.offer(`"percentOff":10`)
	secret := p.agentToken(everyScope).Secret
	p.expect(p.draft(secret, ""), 409, "CONFLICT") // the cart is empty
	p.expect(p.send("PUT", "/v1/cart/items/"+boot, secret, `{"quantity":2}`), 200, "")
	p.refused(p.draft(secret, "NO-SUCH-CODE"), "This voucher does not exist.")

	draft := p.drafted(p.draft(secret, code))
	if draft.Preview.Discount.Amount != "200" || draft.Preview.Total.Amount != "27800" ||
		draft.ReviewUrl != "http://web.test/checkout/"+draft.Id+"/review" {
		t.Errorf("got %+v", draft)
	}

	got := p.get(draft.Id)
	if got.Status != "draft" || len(got.Orders) != 0 || got.VoucherCode == nil || *got.VoucherCode != code {
		t.Errorf("got %+v", got)
	}

	if _, reserved := seller.levels(boot); reserved != 0 || p.used(code) != 0 {
		t.Errorf("a draft reserved %d and used the voucher %d times", reserved, p.used(code))
	}

	p.expect(p.pay(draft.Id, uuid.NewString(), "qris"), 409, "")
	for _, action := range []string{"confirm", "pay", "cancel"} {
		w := p.sendKeyed("POST", "/v1/checkouts/"+draft.Id+"/"+action, secret, `{}`, uuid.NewString())
		p.expect(w, 403, "AGENT_FORBIDDEN")
	}

	// Confirming orders what is in the cart now, at the current price.
	seller.variant(seller.call("PATCH", "/variants/"+boot, `{"price":{"amount":"3000","currency":"IDR"}}`), 200)
	p.cart(p.set(boot, 1))
	key := uuid.NewString()
	other := newBuyer(t)
	other.expect(other.confirm(draft.Id, uuid.NewString(), ""), 404, "CHECKOUT_NOT_FOUND")
	confirmed := p.checkout(p.confirm(draft.Id, key, with(code)), 200)
	if confirmed.Id != draft.Id || confirmed.Status != "pending" || len(confirmed.Orders) != 1 ||
		confirmed.Orders[0].Subtotal.Amount != "3000" || confirmed.Orders[0].Discount.Amount != "300" ||
		confirmed.VoucherCode != nil {
		t.Errorf("got %+v", confirmed)
	}

	if again := p.checkout(p.confirm(draft.Id, key, with(code)), 200); again.Orders[0].Id != confirmed.Orders[0].Id {
		t.Errorf("a retry ordered again: %+v", again)
	}

	p.expect(p.confirm(draft.Id, uuid.NewString(), ""), 409, "INVALID_TRANSITION")
	if _, reserved := seller.levels(boot); reserved != 1 || p.used(code) != 1 {
		t.Errorf("reserved %d, used the voucher %d times", reserved, p.used(code))
	}

	if minutes := p.count(`SELECT round(extract(epoch FROM expires_at - now()) / 60)::int FROM checkouts
		WHERE id = $1::uuid`, draft.Id); minutes != 15 {
		t.Errorf("%d minutes to pay", minutes)
	}

	payment, event := p.started(confirmed)
	if status := p.report(event); status != 200 || p.status(payment.PaymentId) != "succeeded" {
		t.Errorf("got %d, the payment is %s", status, p.status(payment.PaymentId))
	}

	if got := p.get(draft.Id); got.Status != "paid" {
		t.Errorf("got %+v", got)
	}
}

func TestOneDraftPerUser(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 5)
	secret := b.agentToken(everyScope).Secret
	b.cart(b.set(boot, 1))

	ids := make([]string, 8)

	var wg sync.WaitGroup
	for i := range ids { // an assistant in a loop
		wg.Go(func() {
			var res openapi.CheckoutDraftResponse
			_ = json.Unmarshal(b.draft(secret, "").Body.Bytes(), &res)
			ids[i] = res.Data.Id
		})
	}

	wg.Wait()

	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("got %v", ids)
		}
	}

	if n := b.draftNews(); n != 1 {
		t.Errorf("%d notifications", n)
	}

	// Two confirmations with different keys order once.
	codes := make([]int, 2)
	for i := range codes {
		wg.Go(func() { codes[i] = b.confirm(ids[0], uuid.NewString(), "").Code })
	}

	wg.Wait()

	orders := b.count(`SELECT count(*) FROM orders WHERE checkout_id = $1::uuid`, ids[0])
	if codes[0]+codes[1] != 200+409 || orders != 1 {
		t.Errorf("got %v and %d orders", codes, orders)
	}

	next := b.drafted(b.draft(secret, "")).Id
	if next == ids[0] || b.draftNews() != 2 {
		t.Error("the confirmed draft was used again")
	}

	for range 2 {
		if code := b.cancel(next); code != 204 || b.get(next).Status != "cancelled" {
			t.Errorf("got %d and %+v", code, b.get(next))
		}
	}

	b.expect(b.confirm(next, uuid.NewString(), ""), 409, "INVALID_TRANSITION")
}

func TestDraftsExpire(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	boot := seller.stocked("Boot", 1000, 5)
	secret := b.agentToken(everyScope).Secret
	b.cart(b.set(boot, 1))

	var canceller *checkout.Canceller
	newAPI(t, &canceller)

	id := b.drafted(b.draft(secret, "")).Id
	if hours := b.count(`SELECT round(extract(epoch FROM expires_at - now()) / 3600)::int FROM checkouts
		WHERE id = $1::uuid`, id); hours != 24 {
		t.Errorf("%d hours to confirm", hours)
	}

	expire := func(want string) {
		t.Helper()
		if err := canceller.ExpireDue(t.Context()); err != nil {
			t.Fatal(err)
		}

		if got := b.get(id); string(got.Status) != want {
			t.Errorf("got %s, want %s", got.Status, want)
		}
	}
	expire("draft")
	b.timeOut(id)
	b.expect(b.confirm(id, uuid.NewString(), ""), 409, "INVALID_TRANSITION") // before the worker saw it
	expire("expired")

	b.exec(`UPDATE users SET email_verified_at = NULL WHERE email = $1`, b.email)
	b.expect(b.draft(secret, ""), 403, "EMAIL_NOT_VERIFIED")
}

// assistant is an MCP client.
type assistant struct {
	t       *testing.T
	session *mcp.ClientSession
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func (s shopper) connect(url, secret string) (assistant, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(s.t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer(secret)},
		MaxRetries: -1,
	}, nil)
	if err == nil {
		s.t.Cleanup(func() { _ = session.Close() })
	}

	return assistant{s.t, session}, err
}

func (a assistant) tools() string {
	a.t.Helper()
	res, err := a.session.ListTools(a.t.Context(), nil)
	if err != nil {
		a.t.Fatal(err)
	}

	names := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		names[i] = tool.Name
	}

	return strings.Join(names, " ")
}

// call decodes the result into out, or returns the text of a tool error.
func (a assistant) call(tool string, args map[string]any, out any) string {
	a.t.Helper()
	res, err := a.session.CallTool(a.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return err.Error()
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return text
	}

	structured, err := json.Marshal(res.StructuredContent)
	if err != nil {
		a.t.Fatal(err)
	}

	for _, data := range [][]byte{structured, []byte(text)} {
		if err := json.Unmarshal(data, out); err != nil {
			a.t.Fatalf("%s: %v in %s", tool, err, data)
		}
	}

	return ""
}

func TestMCP(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	name := "Boot " + uuid.NewString()
	boot := seller.publish(name, 1000)
	seller.stock(boot.Variants[0].Id, 5, 0)

	srv := httptest.NewServer(b.engine)
	defer srv.Close()

	created := b.agentToken(everyScope)
	a, err := b.connect(srv.URL, created.Secret)
	if err != nil {
		t.Fatal(err)
	}

	if got := a.tools(); got != "create_draft_checkout get_product search_products set_cart_item view_cart" {
		t.Errorf("tools: %s", got)
	}

	works := func(tool string, args map[string]any, out any) {
		t.Helper()
		if problem := a.call(tool, args, out); problem != "" {
			t.Fatalf("%s: %s", tool, problem)
		}
	}
	fails := func(tool string, args map[string]any, want string) {
		t.Helper()
		if got := a.call(tool, args, &struct{}{}); !strings.Contains(got, want) {
			t.Errorf("%s %v: got %q, want %q", tool, args, got, want)
		}
	}

	var found struct{ Products []openapi.ProductSummary }
	works("search_products", map[string]any{"q": name, "maxPrice": 1000}, &found)
	if len(found.Products) != 1 || found.Products[0].Slug != boot.Slug {
		t.Fatalf("got %+v", found)
	}

	works("search_products", map[string]any{"q": name, "maxPrice": 999}, &found)
	if found.Products == nil || len(found.Products) != 0 {
		t.Errorf("got %+v", found)
	}

	var product openapi.Product
	works("get_product", map[string]any{"slug": boot.Slug}, &product)
	variantID := product.Variants[0].Id

	var cart openapi.Cart
	works("set_cart_item", map[string]any{"variantId": variantID, "quantity": 2}, &cart)
	if cart.ItemCount != 2 {
		t.Errorf("got %+v", cart)
	}

	works("set_cart_item", map[string]any{"variantId": variantID, "quantity": 0}, &cart)
	if cart.ItemCount != 0 {
		t.Errorf("got %+v", cart)
	}

	fails("create_draft_checkout", nil, "CONFLICT: Your cart is empty.")
	works("set_cart_item", map[string]any{"variantId": variantID, "quantity": 1}, &cart)
	works("view_cart", nil, &cart)

	var draft openapi.CheckoutDraft
	works("create_draft_checkout", nil, &draft)
	if draft.Preview.Subtotal.Amount != "1000" || cart.ItemCount != 1 || b.get(draft.Id).Status != "draft" {
		t.Errorf("got %+v and %+v", draft, cart)
	}

	fails("set_cart_item", map[string]any{"variantId": variantID, "quantity": 6}, "INSUFFICIENT_STOCK")
	fails("set_cart_item", map[string]any{"variantId": variantID, "quantity": -1}, "quantity: Must be from 1 to")
	fails("set_cart_item", map[string]any{"variantId": "x/../../../me", "quantity": 1}, "NOT_FOUND")
	fails("get_product", map[string]any{"slug": "no-such-product"}, "PRODUCT_NOT_FOUND")
	fails("get_product", map[string]any{"slug": ""}, "BAD_REQUEST")
	fails("get_product", map[string]any{"slug": boot.Slug + "/similar"}, "AGENT_FORBIDDEN") // another route
	fails("confirm_checkout", nil, "unknown tool")

	seller.exec(`UPDATE products SET status = 'blocked' WHERE id = $1::uuid`, boot.Id)
	works("search_products", map[string]any{"q": name}, &found)
	if len(found.Products) != 0 {
		t.Error("the search shows a blocked product")
	}

	// Revoking stops an assistant that is connected.
	b.expect(b.send("DELETE", "/v1/me/agent-tokens/"+created.Token.Id, b.token, ""), 204, "")
	if got := a.call("view_cart", nil, &cart); got == "" {
		t.Error("a revoked token still works")
	}

	for name, secret := range map[string]string{"revoked": created.Secret, "a person's": b.token} {
		if _, err := b.connect(srv.URL, secret); err == nil {
			t.Errorf("connected with a token that is %s", name)
		}

		b.expect(b.send("POST", "/mcp", secret, "{}"), 401, "UNAUTHORIZED")
	}
}

func TestMCPToolsFollowScopes(t *testing.T) {
	s := newShopper(t)
	srv := httptest.NewServer(s.engine)
	defer srv.Close()

	for scope, want := range map[string]string{
		"catalog:read":   "get_product search_products",
		"cart:write":     "set_cart_item view_cart",
		"checkout:draft": "create_draft_checkout",
	} {
		a, err := s.connect(srv.URL, s.agentToken(`"`+scope+`"`).Secret)
		if err != nil {
			t.Fatal(err)
		}

		if got := a.tools(); got != want {
			t.Errorf("%s: got %s, want %s", scope, got, want)
		}

		for _, tool := range []string{"search_products", "view_cart", "create_draft_checkout"} {
			if problem := a.call(tool, nil, &struct{}{}); !strings.Contains(want, tool) &&
				!strings.Contains(problem, "unknown tool") {
				t.Errorf("%s calls %s: got %q", scope, tool, problem)
			}
		}
	}
}

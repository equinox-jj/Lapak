//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

// buyer is a shopper with a verified email and an address.
type buyer struct {
	shopper
	addressID string
}

func newBuyer(t *testing.T) buyer {
	t.Helper()
	s := newShopper(t)
	s.exec(`UPDATE users SET email_verified_at = now() WHERE email = $1`, s.email)
	return buyer{s, addressClient{s.client, s.token}.add("").Id}
}

func (b buyer) preview(extra string) *httptest.ResponseRecorder {
	return b.send("POST", "/v1/checkouts/preview", b.token, `{"addressId":"`+b.addressID+`"`+extra+`}`)
}

func (b buyer) quote(w *httptest.ResponseRecorder) openapi.CheckoutPreview {
	b.t.Helper()
	b.expect(w, 200, "")

	var res openapi.CheckoutPreviewResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		b.t.Fatal(err)
	}

	return res.Data
}

func TestPreviewCheckout(t *testing.T) {
	seller, seller2, b := newSellerClient(t), newSellerClient(t), newBuyer(t)
	seller.exec(`UPDATE stores SET name = 'A ' || name WHERE id = $1::uuid`, seller.storeID)
	seller.exec(`UPDATE stores SET name = 'B ' || name WHERE id = $1::uuid`, seller2.storeID)
	boot, lamp := seller.stocked("Boot", 1000, 5), seller2.stocked("Lamp", 30, 5)
	b.cart(b.set(boot, 2)) // 2 x 800 g
	b.cart(b.set(lamp, 1))

	// The total that the client sends is ignored.
	got := b.quote(b.preview(`,"total":{"amount":"1","currency":"IDR"}`))
	if got.Subtotal.Amount != "2030" || got.ShippingFee.Amount != "44000" || got.Total.Amount != "46030" ||
		len(got.Stores) != 2 {
		t.Fatalf("got %+v", got)
	}

	first := got.Stores[0]
	if first.Store.Id != seller.storeID || first.Subtotal.Amount != "2000" || first.ShippingFee.Amount != "26000" ||
		first.Total.Amount != "28000" || first.ShippingService != "regular" || len(first.ShippingOptions) != 2 ||
		first.ShippingOptions[1].Fee.Amount != "47000" {
		t.Errorf("got %+v", first)
	}

	if item := first.Items[0]; item.VariantId != boot || item.Quantity != 2 || item.Price.Amount != "1000" ||
		item.Total.Amount != "2000" || item.ProductName != "Boot" {
		t.Errorf("got %+v", item)
	}

	express := `,"shipping":[{"storeId":"` + seller2.storeID + `","service":"express"}],"voucherCode":" "`
	got = b.quote(b.preview(express))
	if got.Stores[0].ShippingService != "regular" || got.Stores[1].ShippingService != "express" ||
		got.ShippingFee.Amount != "58000" {
		t.Errorf("got %+v", got)
	}

	// The current price counts, not the one when the item was added.
	seller.variant(seller.call("PATCH", "/variants/"+boot, `{"price":{"amount":"700","currency":"IDR"}}`), 200)
	if got := b.quote(b.preview("")); got.Subtotal.Amount != "1430" {
		t.Errorf("got %+v", got.Subtotal)
	}

	if _, reserved := seller.levels(boot); reserved != 0 {
		t.Errorf("%d reserved", reserved)
	}
}

func TestPreviewRefusals(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	p := seller.publish("Boot", 1000)
	boot := p.Variants[0].Id
	seller.stock(boot, 5, 0)

	b.expect(b.preview(""), 409, "CONFLICT") // the cart is empty
	b.cart(b.set(boot, 3))

	choice := `{"storeId":"` + seller.storeID + `","service":"regular"}`
	for name, shipping := range map[string]string{
		"unknown service": strings.Replace(choice, "regular", "drone", 1),
		"twice":           choice + "," + choice,
		"other store":     strings.Replace(choice, seller.storeID, uuid.NewString(), 1),
		"no store":        `{"service":"regular"}`,
	} {
		t.Log(name)
		b.expect(b.preview(`,"shipping":[`+shipping+`]`), 422, "VALIDATION_ERROR")
	}

	b.expect(b.preview(`,"voucherCode":"HEMAT10"`), 422, "VOUCHER_INVALID")

	other := newBuyer(t)
	for id, want := range map[string]struct {
		status int
		code   string
	}{
		"":               {422, "VALIDATION_ERROR"},
		"x":              {404, "ADDRESS_NOT_FOUND"},
		other.addressID:  {404, "ADDRESS_NOT_FOUND"},
		uuid.NewString(): {404, "ADDRESS_NOT_FOUND"},
	} {
		b.expect(buyer{b.shopper, id}.preview(""), want.status, want.code)
	}

	seller.stock(boot, 5, 3)
	w := b.preview("")
	b.expect(w, 409, "INSUFFICIENT_STOCK")
	if !strings.Contains(w.Body.String(), "Only 2 of Boot") {
		t.Errorf("got %s", w.Body)
	}

	seller.product(seller.setProductStatus(p.Id, "archived"), 200)
	b.expect(b.preview(""), 409, "ITEM_UNAVAILABLE")
	seller.product(seller.setProductStatus(p.Id, "active"), 200)
	seller.stock(boot, 5, 0)

	// The buyer cannot have added this, but might own the store later.
	b.exec(`UPDATE stores SET owner_id = (SELECT id FROM users WHERE email = $1) WHERE id = $2::uuid`,
		b.email, seller.storeID)
	b.expect(b.preview(""), 409, "ITEM_UNAVAILABLE")

	b.exec(`UPDATE users SET email_verified_at = NULL WHERE email = $1`, b.email)
	b.expect(b.preview(""), 403, "EMAIL_NOT_VERIFIED")
	b.expect(b.send("POST", "/v1/checkouts/preview", "", "{}"), 401, "UNAUTHORIZED")
}

//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/modules/checkout"
)

const period = `"startsAt":"2026-01-01T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"`

func newVoucherCode() string {
	return "V" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:15])
}

func (c *client) voucher(w *httptest.ResponseRecorder, status int) openapi.Voucher {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.VoucherResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c *client) vouchers(w *httptest.ResponseRecorder) openapi.VoucherPageResponse {
	c.t.Helper()
	c.expect(w, 200, "")

	var res openapi.VoucherPageResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res
}

// offer adds a voucher of the store and returns its code. The terms are JSON
// fields.
func (s sellerClient) offer(terms string) string {
	s.t.Helper()
	code := newVoucherCode()
	return s.voucher(s.call("POST", "/vouchers", `{"code":"`+code+`",`+period+`,`+terms+`}`), 201).Code
}

// offer adds a voucher of the platform and returns its code.
func (c roleClient) offer(terms string) string {
	c.t.Helper()
	body := `{"code":"` + newVoucherCode() + `",` + period + `,` + terms + `}`
	return c.voucher(c.send("POST", "/v1/admin/vouchers", c.token, body), 201).Code
}

func (c *client) queryText(sql string, args ...any) string {
	c.t.Helper()
	var text string
	if err := c.pool.QueryRow(c.t.Context(), sql, args...).Scan(&text); err != nil {
		c.t.Fatal(err)
	}

	return text
}

func with(code string) string { return `,"voucherCode":"` + code + `"` }

func rupiah(amount string) string { return `{"amount":"` + amount + `","currency":"IDR"}` }

// used returns the counter of a voucher, after checking it against the redemptions.
func (b buyer) used(code string) int {
	b.t.Helper()
	counter := b.count(`SELECT used_count FROM vouchers WHERE code = $1`, code)
	rows := b.count(`SELECT count(*) FROM voucher_redemptions r JOIN vouchers v ON v.id = r.voucher_id
		WHERE v.code = $1`, code)
	if counter != rows {
		b.t.Errorf("voucher %s was used %d times but has %d redemptions", code, counter, rows)
	}

	return counter
}

func (b buyer) refused(w *httptest.ResponseRecorder, reason string) {
	b.t.Helper()
	b.expect(w, 422, "VOUCHER_INVALID")
	if !strings.Contains(w.Body.String(), reason) {
		b.t.Errorf("got %s, want %q", w.Body, reason)
	}
}

func TestStoreVoucher(t *testing.T) {
	seller, seller2, b := newSellerClient(t), newSellerClient(t), newBuyer(t)
	b.exec(`UPDATE stores SET name = 'A ' || name WHERE id = $1::uuid`, seller.storeID)
	b.exec(`UPDATE stores SET name = 'B ' || name WHERE id = $1::uuid`, seller2.storeID)
	b.cart(b.set(seller.stocked("Boot", 1999, 5), 1))
	b.cart(b.set(seller2.stocked("Lamp", 5000, 5), 1))
	code := seller.offer(`"percentOff":10`)

	// Only the items of its own store count: 10% of 1999, rounded down.
	q := b.quote(b.preview(with(" " + strings.ToLower(code) + " ")))
	if q.Discount.Amount != "199" || q.Stores[0].Discount.Amount != "199" || q.Stores[1].Discount.Amount != "0" ||
		q.Subtotal.Amount != "6999" || q.ShippingFee.Amount != "36000" || q.Total.Amount != "42800" {
		t.Errorf("got %+v", q)
	}

	if n := b.used(code); n != 0 {
		t.Errorf("a preview used the voucher %d times", n)
	}

	got := b.checkout(b.order(uuid.NewString(), with(code)), 201)
	if got.Total != q.Total || got.Orders[0].Discount.Amount != "199" || got.Orders[1].Discount.Amount != "0" ||
		got.Orders[0].Total != q.Stores[0].Total || got.Orders[1].Total != q.Stores[1].Total {
		t.Errorf("got %+v, want the totals of %+v", got, q)
	}

	amount := b.count(`SELECT amount FROM voucher_redemptions WHERE checkout_id = $1::uuid`, got.Id)
	if amount != 199 || b.used(code) != 1 {
		t.Errorf("recorded a discount of %d", amount)
	}

	b.refused(b.preview(with(code)), "again")
	b.refused(b.order(uuid.NewString(), with(code)), "again")
}

func TestPlatformVoucherIsSplit(t *testing.T) {
	admin, p := newRoleClient(t, "admin"), newPayer(t)
	for i, price := range []int{100, 101, 100} {
		seller := newSellerClient(t)
		p.exec(`UPDATE stores SET name = $2 || name WHERE id = $1::uuid`, seller.storeID, fmt.Sprint(i, " "))
		p.cart(p.set(seller.stocked("Boot", price, 5), 1))
	}

	c := p.checkout(p.order(uuid.NewString(), with(admin.offer(`"amountOff":`+rupiah("100")))), 201)
	if len(c.Orders) != 3 || c.Orders[0].Discount.Amount != "33" || c.Orders[1].Discount.Amount != "34" ||
		c.Orders[2].Discount.Amount != "33" {
		t.Fatalf("got %+v", c.Orders)
	}

	// The buyer pays the discounted total: items 301, shipping 54000.
	if _, event := p.started(c); c.Total.Amount != "54201" || event.Amount != 54201 || p.report(event) != 200 {
		t.Errorf("got total %+v and payment of %d", c.Total, event.Amount)
	}

	if got := p.get(c.Id); got.Status != "paid" {
		t.Errorf("the checkout is %s", got.Status)
	}
}

func TestVoucherNeverPaysShipping(t *testing.T) {
	seller, admin, b := newSellerClient(t), newRoleClient(t, "admin"), newBuyer(t)
	b.cart(b.set(seller.stocked("Boot", 1000, 5), 1))

	for terms, want := range map[string]string{
		`"amountOff":` + rupiah("999999"):                 "1000",
		`"percentOff":100`:                                "1000",
		`"percentOff":100,"maxDiscount":` + rupiah("300"): "300",
	} {
		q := b.quote(b.preview(with(admin.offer(terms))))
		if q.Discount.Amount != want || q.ShippingFee.Amount != "18000" {
			t.Errorf("%s: got %+v", terms, q)
		}
	}
}

func TestVoucherRefusals(t *testing.T) {
	seller, seller2, admin, b := newSellerClient(t), newSellerClient(t), newRoleClient(t, "admin"), newBuyer(t)
	b.cart(b.set(seller.stocked("Boot", 1000, 5), 1))
	b.refused(b.preview(with("NOPE")), "does not exist")

	set := func(code, change string) string {
		b.exec(`UPDATE vouchers SET `+change+` WHERE code = $1`, code)
		return code
	}
	const ten = `"percentOff":10`

	for reason, code := range map[string]string{
		"not valid yet":            set(admin.offer(ten), "starts_at = now() + interval '1 hour'"),
		"has expired":              set(admin.offer(ten), "ends_at = now()"),
		"used up":                  set(admin.offer(ten+`,"usageLimit":3`), "used_count = 3"),
		"items of another store":   seller2.offer(ten),
		"Rp1001 of items.":         admin.offer(ten + `,"minSpend":` + rupiah("1001")),
		"Rp1001 of items of its s": seller.offer(ten + `,"minSpend":` + rupiah("1001")),
	} {
		b.refused(b.preview(with(code)), reason)
		b.refused(b.order(uuid.NewString(), with(code)), reason)
	}

	// Shipping does not count for the minimum, but exactly the minimum is enough.
	b.quote(b.preview(with(admin.offer(ten + `,"minSpend":` + rupiah("1000")))))

	cheap := newBuyer(t)
	cheap.cart(cheap.set(seller.stocked("Pin", 9, 5), 1))
	cheap.refused(cheap.preview(with(admin.offer(ten))), "too little")

	if b.checkouts() != 0 {
		t.Errorf("a refused voucher left %d checkouts", b.checkouts())
	}
}

func TestVoucherLimitWithManyBuyers(t *testing.T) {
	seller := newSellerClient(t)
	boot := seller.stocked("Boot", 1000, 100)
	code := seller.offer(`"percentOff":10,"usageLimit":5`)

	buyers := make([]buyer, 15)
	for i := range buyers {
		buyers[i] = newBuyer(t)
		buyers[i].cart(buyers[i].set(boot, 1))
	}

	codes := make([]int, len(buyers))
	var wg sync.WaitGroup
	for i, b := range buyers {
		wg.Go(func() { codes[i] = b.order(uuid.NewString(), with(code)).Code })
	}
	wg.Wait()

	count := map[int]int{}
	for _, status := range codes {
		count[status]++
	}

	_, reserved := seller.levels(boot)
	if used := buyers[0].used(code); count[201] != 5 || count[422] != 10 || used != 5 || reserved != 5 {
		t.Errorf("got statuses %v, used %d, reserved %d", count, used, reserved)
	}
}

func TestVoucherLimitOfOneBuyer(t *testing.T) {
	seller, b := newSellerClient(t), newBuyer(t)
	b.cart(b.set(seller.stocked("Boot", 1000, 100), 1))
	code := seller.offer(`"percentOff":10,"perUserLimit":2`)

	codes := make([]int, 10)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = b.order(uuid.NewString(), with(code)).Code })
	}
	wg.Wait()

	var created int
	for _, status := range codes {
		if status == 201 {
			created++
		} else if status != 422 {
			t.Errorf("got status %d", status)
		}
	}

	if created != 2 || b.used(code) != 2 {
		t.Errorf("%d checkouts, used %d times, want 2", created, b.used(code))
	}

	// Another buyer still can.
	other := newBuyer(t)
	other.cart(other.set(seller.stocked("Lamp", 1000, 100), 1))
	other.checkout(other.order(uuid.NewString(), with(code)), 201)
}

func TestVoucherComesBackWhenUnpaid(t *testing.T) {
	seller, p := newSellerClient(t), newPayer(t)
	var canceller *checkout.Canceller
	newAPI(t, &canceller)
	p.cart(p.set(seller.stocked("Boot", 1000, 100), 1))
	code := seller.offer(`"percentOff":10,"usageLimit":1`)

	c := p.checkout(p.order(uuid.NewString(), with(code)), 201)
	p.refused(p.preview(with(code)), "used up")
	if p.cancel(c.Id) != 204 || p.used(code) != 0 {
		t.Errorf("used %d times after cancelling", p.used(code))
	}

	if p.cancel(c.Id) != 204 || p.used(code) != 0 { // a repeated cancel gives nothing back
		t.Errorf("used %d times after cancelling twice", p.used(code))
	}

	c = p.checkout(p.order(uuid.NewString(), with(code)), 201)
	p.timeOut(c.Id)
	if err := canceller.ExpireDue(t.Context()); err != nil {
		t.Fatal(err)
	}

	if p.used(code) != 0 {
		t.Errorf("used %d times after expiring", p.used(code))
	}

	// A paid order keeps it, also when it is cancelled later.
	c = p.checkout(p.order(uuid.NewString(), with(code)), 201)
	if _, event := p.started(c); p.report(event) != 200 {
		t.Fatal("the webhook failed")
	}

	p.readOrder(p.onOrder("POST", "/"+c.Orders[0].Id+"/cancel"))
	if p.used(code) != 1 {
		t.Errorf("used %d times after paying, want 1", p.used(code))
	}
}

func TestCreateVoucher(t *testing.T) {
	seller, rival, admin := newSellerClient(t), newSellerClient(t), newRoleClient(t, "admin")
	code := newVoucherCode()
	v := seller.voucher(seller.call("POST", "/vouchers", `{"code":" `+strings.ToLower(code)+` ",`+period+
		`,"percentOff":10,"maxDiscount":`+rupiah("500")+`,"minSpend":`+rupiah("20")+`,"usageLimit":7}`), 201)
	if v.Code != code || *v.PercentOff != 10 || v.AmountOff != nil || v.MaxDiscount.Amount != "500" ||
		v.MinSpend.Amount != "20" || *v.UsageLimit != 7 || v.PerUserLimit != 1 || v.UsedCount != 0 ||
		v.EndsAt.Year() != 2099 {
		t.Errorf("got %+v", v)
	}

	// Codes are unique among all stores and the platform.
	again := `{"code":"` + strings.ToLower(code) + `","percentOff":10,` + period + `}`
	rival.expect(rival.call("POST", "/vouchers", again), 409, "CONFLICT")
	admin.expect(admin.send("POST", "/v1/admin/vouchers", admin.token, again), 409, "CONFLICT")

	// A store role does not reach the platform or other stores.
	seller.expect(seller.send("POST", "/v1/admin/vouchers", seller.token, again), 403, "FORBIDDEN")
	path := "/v1/stores/" + seller.storeID + "/vouchers"
	rival.expect(rival.send("POST", path, rival.token, again), 404, "STORE_NOT_FOUND")
	rival.expect(rival.send("GET", path, rival.token, ""), 404, "STORE_NOT_FOUND")

	const ok = `"code":"ABC","percentOff":10,`
	for name, body := range map[string]string{
		"empty":               ``,
		"short code":          `"code":"AB","percentOff":10,` + period,
		"code with a space":   `"code":"A BC","percentOff":10,` + period,
		"no discount":         `"code":"ABC",` + period,
		"two discounts":       ok + `"amountOff":` + rupiah("5") + `,` + period,
		"0 percent":           `"code":"ABC","percentOff":0,` + period,
		"101 percent":         `"code":"ABC","percentOff":101,` + period,
		"no amount":           `"code":"ABC","amountOff":` + rupiah("0") + `,` + period,
		"zeros":               `"code":"ABC","amountOff":` + rupiah("00") + `,` + period,
		"negative amount":     `"code":"ABC","amountOff":` + rupiah("-5") + `,` + period,
		"no maximum discount": ok + `"maxDiscount":` + rupiah("0") + `,` + period,
		"no uses":             ok + `"usageLimit":0,` + period,
		"too many uses":       ok + `"perUserLimit":3000000000,` + period,
		"end before start":    ok + `"startsAt":"2099-01-02T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"`,
		"end is start":        ok + `"startsAt":"2099-01-01T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"`,
		"end is almost start": ok + `"startsAt":"2099-01-01T00:00:00Z","endsAt":"2099-01-01T00:00:00.0000001Z"`,
		"over":                ok + `"startsAt":"2020-01-01T00:00:00Z","endsAt":"2020-01-02T00:00:00Z"`,
	} {
		t.Log(name)
		seller.expect(seller.call("POST", "/vouchers", `{`+body+`}`), 422, "VALIDATION_ERROR")
		admin.expect(admin.send("POST", "/v1/admin/vouchers", admin.token, `{`+body+`}`), 422, "VALIDATION_ERROR")
	}

	id := admin.voucher(admin.send("POST", "/v1/admin/vouchers", admin.token,
		`{"code":"`+newVoucherCode()+`","amountOff":`+rupiah("5")+`,`+period+`}`), 201).Id
	if admin.queryText(`SELECT count(*)::text FROM audit_logs a JOIN users u ON u.id = a.actor_id
		WHERE a.action = 'voucher.create' AND a.entity_id = $1 AND u.email = $2`, id, admin.email) != "1" {
		t.Error("the audit log misses the voucher")
	}
}

func TestListVouchers(t *testing.T) {
	seller, rival, admin := newSellerClient(t), newSellerClient(t), newRoleClient(t, "admin")
	rival.offer(`"percentOff":1`)
	platform := admin.offer(`"percentOff":1`)

	want := map[string]bool{}
	for range 3 { // with the same start
		want[seller.offer(`"percentOff":1`)] = true
	}

	query := "?limit=1"
	for i := range 3 {
		page := seller.vouchers(seller.call("GET", "/vouchers"+query, ""))
		if len(page.Data) != 1 || !want[page.Data[0].Code] || page.Pagination.HasMore != (i < 2) {
			t.Fatalf("page %d: got %+v, want one of %v", i, page, want)
		}

		delete(want, page.Data[0].Code)
		if page.Pagination.HasMore {
			query = "?limit=1&cursor=" + *page.Pagination.NextCursor
		}
	}

	var found bool
	for _, v := range admin.vouchers(admin.send("GET", "/v1/admin/vouchers?limit=100", admin.token, "")).Data {
		found = found || v.Code == platform
		if admin.queryText(`SELECT COALESCE(store_id::text, '') FROM vouchers WHERE code = $1`, v.Code) != "" {
			t.Errorf("the platform list has %s of a store", v.Code)
		}
	}

	if !found {
		t.Error("the platform list misses its voucher")
	}

	seller.expect(seller.call("GET", "/vouchers?cursor=x", ""), 422, "VALIDATION_ERROR")
}

func TestBanners(t *testing.T) {
	admin := newRoleClient(t, "admin")
	admin.exec(`DELETE FROM banners`)

	create := func(fields string) openapi.Banner {
		t.Helper()
		w := admin.send("POST", "/v1/admin/banners", admin.token,
			`{"imageUrl":"https://img.example.com/a.jpg"`+fields+`}`)
		admin.expect(w, 201, "")
		var res openapi.BannerResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}

		return res.Data
	}
	ids := func(path, token string) string {
		t.Helper()
		w := admin.send("GET", path, token, "")
		admin.expect(w, 200, "")
		var res openapi.BannersResponse
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}

		list := make([]string, len(res.Data))
		for i, b := range res.Data {
			list[i] = b.Id
		}

		return strings.Join(list, " ")
	}

	second := create(`,"position":2,"linkUrl":"https://example.com/sale"`)
	first := create(`,"position":1,"startsAt":"2026-01-01T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"`)
	later := create(`,"startsAt":"2099-01-01T00:00:00Z"`)
	over := create(`,"position":3,"endsAt":"2099-01-01T00:00:00Z"`)
	admin.exec(`UPDATE banners SET ends_at = now() WHERE id = $1::uuid`, over.Id)

	if second.LinkUrl == nil || *second.LinkUrl != "https://example.com/sale" || second.StartsAt != nil ||
		first.LinkUrl != nil || !first.EndsAt.Equal(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("got %+v and %+v", second, first)
	}

	if got, want := ids("/v1/banners", ""), first.Id+" "+second.Id; got != want {
		t.Errorf("active: got %s, want %s", got, want)
	}

	all := []string{later.Id, first.Id, second.Id, over.Id}
	if got := ids("/v1/admin/banners", admin.token); got != strings.Join(all, " ") {
		t.Errorf("all: got %s, want %v", got, all)
	}

	if got := ids("/v1/admin/banners?limit=2&cursor="+first.Id, admin.token); got != second.Id+" "+over.Id {
		t.Errorf("second page: got %s", got)
	}

	admin.expect(admin.send("DELETE", "/v1/admin/banners/"+first.Id, admin.token, ""), 204, "")
	admin.expect(admin.send("DELETE", "/v1/admin/banners/"+first.Id, admin.token, ""), 404, "BANNER_NOT_FOUND")
	admin.expect(admin.send("DELETE", "/v1/admin/banners/x", admin.token, ""), 404, "BANNER_NOT_FOUND")
	if got := ids("/v1/banners", ""); got != second.Id {
		t.Errorf("got %s after deleting, want %s", got, second.Id)
	}

	actions := admin.queryText(`SELECT string_agg(action, ' ' ORDER BY id) FROM audit_logs
		WHERE entity_id = $1`, first.Id)
	if actions != "banner.create banner.delete" {
		t.Errorf("the audit log has %q", actions)
	}

	for _, body := range []string{
		`{}`, `{"imageUrl":"http://example.com/a.jpg"}`, `{"imageUrl":"https://a.b","linkUrl":"javascript:alert(1)"}`,
		`{"imageUrl":"https://a.b","position":-1}`, `{"imageUrl":"https://a.b","endsAt":"2020-01-01T00:00:00Z"}`,
		`{"imageUrl":"https://a.b","startsAt":"2099-01-02T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"}`,
	} {
		admin.expect(admin.send("POST", "/v1/admin/banners", admin.token, body), 422, "VALIDATION_ERROR")
	}
}

func TestEndVoucher(t *testing.T) {
	seller, rival, admin := newSellerClient(t), newSellerClient(t), newRoleClient(t, "admin")
	variantID := seller.stocked("Mug", 1000, 10)
	id := func(code string) string { return seller.queryID(`SELECT id FROM vouchers WHERE code = $1`, code) }

	code := seller.offer(`"percentOff":10,"perUserLimit":5`)
	b := newBuyer(t)
	b.set(variantID, 1)
	order := b.checkout(b.order(uuid.NewString(), with(code)), 201)

	path := "/vouchers/" + id(code) + "/end"
	rival.expect(rival.call("POST", path, ""), 404, "VOUCHER_NOT_FOUND")
	rival.expect(rival.send("POST", "/v1/stores/"+seller.storeID+path, rival.token, ""), 404, "STORE_NOT_FOUND")
	admin.expect(admin.send("POST", "/v1/admin"+path, admin.token, ""), 404, "VOUCHER_NOT_FOUND")
	seller.expect(seller.send("POST", "/v1/admin"+path, seller.token, ""), 403, "FORBIDDEN")
	for _, unknown := range []string{uuid.NewString(), "nonsense"} {
		seller.expect(seller.call("POST", "/vouchers/"+unknown+"/end", ""), 404, "VOUCHER_NOT_FOUND")
	}

	ended := seller.voucher(seller.call("POST", path, ""), 200)
	if time.Since(ended.EndsAt).Abs() > time.Minute || ended.StartsAt.Year() != 2026 || ended.UsedCount != 1 {
		t.Errorf("got %+v", ended)
	}

	if again := seller.voucher(seller.call("POST", path, ""), 200); !again.EndsAt.Equal(ended.EndsAt) {
		t.Errorf("ending again moved the end from %v to %v", ended.EndsAt, again.EndsAt)
	}

	b.set(variantID, 1)
	b.refused(b.preview(with(code)), "This voucher has expired.")
	b.refused(b.order(uuid.NewString(), with(code)), "This voucher has expired.")
	if b.queryText(`SELECT sum(discount)::text FROM orders WHERE checkout_id = $1::uuid`, order.Id) != "100" {
		t.Error("the earlier checkout lost its discount")
	}

	// One that has not started never will.
	later := admin.voucher(admin.send("POST", "/v1/admin/vouchers", admin.token, `{"code":"`+newVoucherCode()+
		`","percentOff":10,"startsAt":"2098-01-01T00:00:00Z","endsAt":"2099-01-01T00:00:00Z"}`), 201)
	path = "/v1/admin/vouchers/" + later.Id + "/end"
	for range 2 {
		ended = admin.voucher(admin.send("POST", path, admin.token, ""), 200)
	}

	if ended.EndsAt.After(time.Now().Add(time.Minute)) || !ended.StartsAt.Before(ended.EndsAt) {
		t.Errorf("got %+v", ended)
	}

	b.refused(b.preview(with(later.Code)), "This voucher has expired.")
	log := admin.auditLogs("entity=voucher:" + later.Id).Data
	if len(log) != 2 || log[0].Action != "voucher.end" ||
		(*log[0].Changes.Before)["endsAt"] == (*log[0].Changes.After)["endsAt"] {
		t.Errorf("got %+v", log)
	}
}

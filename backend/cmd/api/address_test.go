//go:build integration

package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

const addressFields = `"recipientName":"Budi Santoso","phone":"0812-3456-7890","line1":"Jl. Merdeka No. 10",
	"city":"Bandung","province":"Jawa Barat","postalCode":"40111"`

// addressClient calls the address endpoints as a signed-in user.
type addressClient struct {
	*client
	token string
}

func newAddressClient(t *testing.T) addressClient {
	t.Helper()
	c := newClient(t)
	return addressClient{c, c.tokens(c.login(c.email, password)).AccessToken}
}

func (c addressClient) call(method, id, body string) *httptest.ResponseRecorder {
	path := "/v1/me/addresses"
	if id != "" {
		path += "/" + id
	}

	return c.send(method, path, c.token, body)
}

func (c addressClient) saved(w *httptest.ResponseRecorder, status int) openapi.Address {
	c.t.Helper()
	c.expect(w, status, "")

	var res openapi.AddressResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

func (c addressClient) add(extra string) openapi.Address {
	c.t.Helper()
	return c.saved(c.call("POST", "", "{"+addressFields+extra+"}"), 201)
}

func (c addressClient) list() []openapi.Address {
	c.t.Helper()
	w := c.call("GET", "", "")
	c.expect(w, 200, "")

	var res openapi.AddressesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// defaults returns the IDs of default addresses, of which there is one at most.
func (c addressClient) defaults() string {
	c.t.Helper()
	var ids []string
	for _, a := range c.list() {
		if a.IsDefault {
			ids = append(ids, a.Id)
		}
	}

	return strings.Join(ids, ",")
}

func TestAddresses(t *testing.T) {
	c := newAddressClient(t)
	if w := c.call("GET", "", ""); !strings.Contains(w.Body.String(), `"data":[]`) {
		t.Errorf("empty list: %s", w.Body)
	}

	home := c.add(`,"label":"Home"`)
	if !home.IsDefault || home.Phone != "081234567890" || home.PostalCode != "40111" || *home.Label != "Home" {
		t.Errorf("first address: %+v", home)
	}

	office := c.add(`,"label":"Another"`)
	if office.IsDefault || c.defaults() != home.Id {
		t.Error("the second address replaced the default")
	}

	changed := c.saved(c.call("PATCH", office.Id, `{"isDefault":true,"label":""}`), 200)
	if changed.Label != nil || changed.City != "Bandung" || c.defaults() != office.Id {
		t.Errorf("got %+v, default %s", changed, c.defaults())
	}
	if list := c.list(); len(list) != 2 || list[0].Id != office.Id {
		t.Errorf("the default is not first: %+v", list)
	}

	parents := c.add(`,"isDefault":true`)
	if c.defaults() != parents.Id {
		t.Error("a new default did not replace the old one")
	}

	c.saved(c.call("PATCH", parents.Id, `{"city":"Jakarta"}`), 200)
	if c.defaults() != parents.Id {
		t.Error("changing the city changed the default")
	}

	c.expect(c.call("DELETE", parents.Id, ""), 204, "")
	c.expect(c.call("DELETE", parents.Id, ""), 404, "ADDRESS_NOT_FOUND")
	if len(c.list()) != 2 || c.defaults() != "" {
		t.Error("deleting the default chose another")
	}
}

func TestAddressValidation(t *testing.T) {
	c := newAddressClient(t)
	w := c.call("POST", "", `{}`)
	c.expect(w, 422, "VALIDATION_ERROR")
	if n := strings.Count(w.Body.String(), `"field"`); n != 6 {
		t.Errorf("%d fields: %s", n, w.Body)
	}

	home := c.add("")
	c.expect(c.call("PATCH", home.Id, `{"postalCode":"4011","city":"Jakarta"}`), 422, "VALIDATION_ERROR")
	if got := c.list()[0]; got.City != "Bandung" {
		t.Errorf("a refused change was saved: %+v", got)
	}
}

func TestAddressesOfAnotherUser(t *testing.T) {
	c, stranger := newAddressClient(t), newAddressClient(t)
	home := c.add("")
	c.expect(stranger.call("PATCH", home.Id, `{"city":"Jakarta"}`), 404, "ADDRESS_NOT_FOUND")
	c.expect(stranger.call("DELETE", home.Id, ""), 404, "ADDRESS_NOT_FOUND")
	c.expect(c.call("PATCH", "nonsense", `{}`), 404, "ADDRESS_NOT_FOUND")
	if len(stranger.list()) != 0 || len(c.list()) != 1 {
		t.Error("addresses are shared between users")
	}

	c.expect(c.send("GET", "/v1/me/addresses", "", ""), 401, "UNAUTHORIZED")
}

func TestAddressLimit(t *testing.T) {
	c := newAddressClient(t)
	for range 20 {
		c.add("")
	}

	c.expect(c.call("POST", "", "{"+addressFields+"}"), 409, "CONFLICT")
}

func TestConcurrentDefaults(t *testing.T) {
	c := newAddressClient(t)
	var wg sync.WaitGroup
	codes := make([]int, 8)

	for i := range codes {
		id := c.add("").Id
		wg.Go(func() { codes[i] = c.call("PATCH", id, `{"isDefault":true}`).Code })
	}

	wg.Wait()

	for _, code := range codes {
		if code != 200 {
			t.Fatalf("status codes %v", codes)
		}
	}

	if d := c.defaults(); d == "" || strings.Contains(d, ",") {
		t.Errorf("defaults %q", d)
	}
}

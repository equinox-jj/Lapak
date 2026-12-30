//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
)

const pngFile = "\x89PNG\r\n\x1a\n and the rest"

func (c sellerClient) upload(contentType string, size int) openapi.Upload {
	c.t.Helper()
	w := c.call("POST", "/uploads", fmt.Sprintf(`{"contentType":"%s","size":%d}`, contentType, size))
	c.expect(w, 200, "")

	var res openapi.UploadResponse
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		c.t.Fatal(err)
	}

	return res.Data
}

// put sends a file to storage and returns the status code.
func (c *client) put(url string, headers map[string]string, file string) int {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodPut, url, strings.NewReader(file))
	if err != nil {
		c.t.Fatal(err)
	}

	for name, value := range headers {
		req.Header.Set(name, value)
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}

	defer res.Body.Close()
	return res.StatusCode
}

// uploaded returns the key of a file in storage.
func (c sellerClient) uploaded(contentType, file string) string {
	c.t.Helper()
	u := c.upload(contentType, len(file))
	if code := c.put(u.UploadUrl, u.Headers, file); code != 200 {
		c.t.Fatalf("storage replied %d", code)
	}

	return u.Key
}

func imagesJSON(keys ...string) string {
	body, _ := json.Marshal(map[string][]string{"keys": keys})
	return string(body)
}

func imageKeys(p openapi.StoreProduct) []string {
	keys := make([]string, len(p.Images))
	for i, image := range p.Images {
		keys[i] = image.Key
	}

	return keys
}

func TestUploadAndPublish(t *testing.T) {
	c := newSellerClient(t)
	p := c.addProduct("Boot", variantJSON(newSKU()))
	key := c.uploaded("image/png", pngFile)

	p = c.product(c.call("PUT", "/products/"+p.Id+"/images", imagesJSON(key)), 200)
	if len(p.Images) != 1 || p.Images[0].Key != key || p.Images[0].Position != 0 {
		t.Fatalf("got %+v", p.Images)
	}

	c.product(c.setProductStatus(p.Id, "active"), 200)

	// Anyone can load the image, but not list what else is there.
	res, err := http.Get(p.Images[0].Url)
	if err != nil {
		t.Fatal(err)
	}

	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 || string(body) != pngFile || res.Header.Get("Content-Type") != "image/png" {
		t.Errorf("got %d %q %q, %v", res.StatusCode, res.Header.Get("Content-Type"), body, err)
	}

	list, err := http.Get(strings.TrimSuffix(p.Images[0].Url, key))
	if err != nil {
		t.Fatal(err)
	}

	defer list.Body.Close()
	if list.StatusCode != 403 {
		t.Errorf("listing the bucket: %d", list.StatusCode)
	}
}

func TestSignedUploadAllowsOnlyWhatWasAsked(t *testing.T) {
	c := newSellerClient(t)
	u := c.upload("image/png", len(pngFile))

	if code := c.put(u.UploadUrl, u.Headers, pngFile+"!"); code != 403 {
		t.Errorf("a larger file: %d", code)
	}

	html := map[string]string{"Content-Type": "text/html", "If-None-Match": "*"}
	if code := c.put(u.UploadUrl, html, pngFile); code != 403 {
		t.Errorf("another type: %d", code)
	}

	if code := c.put(u.UploadUrl, map[string]string{"Content-Type": "image/png"}, pngFile); code != 400 {
		t.Errorf("without If-None-Match: %d", code)
	}

	if code := c.put(strings.Replace(u.UploadUrl, u.Key, "products/other.png", 1), u.Headers, pngFile); code != 403 {
		t.Errorf("another key: %d", code)
	}

	if code := c.put(u.UploadUrl, u.Headers, pngFile); code != 200 {
		t.Errorf("the right file: %d", code)
	}

	if code := c.put(u.UploadUrl, u.Headers, strings.Repeat("x", len(pngFile))); code != 412 {
		t.Errorf("replacing it: %d", code)
	}
}

func TestUploadRefusals(t *testing.T) {
	c := newSellerClient(t)
	for _, body := range []string{
		`{}`,
		`{"contentType":"image/svg+xml","size":1}`,
		`{"contentType":"image/png","size":0}`,
		`{"contentType":"image/png","size":5242881}`,
	} {
		c.expect(c.call("POST", "/uploads", body), 422, "VALIDATION_ERROR")
	}

	c.upload("image/webp", 5242880)
}

func TestSetProductImages(t *testing.T) {
	c := newSellerClient(t)
	p := c.addProduct("Boot", variantJSON(newSKU()))
	path := "/products/" + p.Id + "/images"
	first, second := c.uploaded("image/png", pngFile), c.uploaded("image/jpeg", "\xff\xd8\xff and the rest")

	for _, keys := range [][]string{{first, second}, {second, first}, {second}, {}, {first}} {
		c.product(c.call("PUT", path, imagesJSON(keys...)), 200)
		if got := imageKeys(c.products("").Data[0]); !slices.Equal(got, keys) {
			t.Errorf("got %v, want %v", got, keys)
		}
	}

	c.product(c.setProductStatus(p.Id, "active"), 200)
	c.expect(c.call("PUT", path, `{"keys":[]}`), 409, "CONFLICT") // published

	another := c.addProduct("Shoe")
	c.expect(c.call("PUT", "/products/"+another.Id+"/images", imagesJSON(first)), 409, "CONFLICT")
	c.expect(c.call("PUT", "/products/"+uuid.NewString()+"/images", imagesJSON(first)), 404, "PRODUCT_NOT_FOUND")

	other := newSellerClient(t)
	theirs := other.uploaded("image/png", pngFile)
	fake := c.uploaded("image/png", "<script>alert(1)</script>")
	otherType := c.uploaded("image/png", "\xff\xd8\xff a JPEG")
	notSent := c.upload("image/png", 1).Key
	for body, code := range map[string]string{
		`{}`:                                    "REQUIRED",
		imagesJSON(make([]string, 11)...):       "TOO_MANY",
		imagesJSON(first, first):                "DUPLICATE",
		imagesJSON(theirs):                      "NOT_UPLOADED",
		imagesJSON(notSent):                     "NOT_UPLOADED",
		imagesJSON("https://example.com/a.png"): "NOT_UPLOADED",
		imagesJSON(fake):                        "INVALID_IMAGE",
		imagesJSON(otherType):                   "INVALID_IMAGE",
	} {
		w := c.call("PUT", path, body)
		c.expect(w, 422, "VALIDATION_ERROR")
		c.expect(w, 422, code)
	}

	if got := imageKeys(c.products("status=active").Data[0]); !slices.Equal(got, []string{first}) {
		t.Errorf("a refused change was saved: %v", got)
	}
}

func TestAPIWorksWithoutStorage(t *testing.T) {
	t.Setenv("STORAGE_URL", "http://127.0.0.1:1")
	c := newSellerClient(t)
	c.addProduct("Boot")
	c.upload("image/png", 1)
}

//go:build integration

package main

import (
	"errors"
	"testing"

	"go.uber.org/fx"
)

func TestSeedDemoStore(t *testing.T) {
	c := newClient(t)
	c.exec(`DELETE FROM stores WHERE name = 'Lapak Demo'`) // from an earlier run

	// start runs several API processes at once.
	start := func(processes int, email, sellerPassword string) error {
		t.Setenv("DEMO_SELLER_EMAIL", email)
		t.Setenv("DEMO_SELLER_PASSWORD", sellerPassword)

		results := make(chan error, processes)
		for range processes {
			go func() {
				app := fx.New(options(), fx.NopLogger)
				err := app.Start(t.Context())
				_ = app.Stop(t.Context())
				results <- err
			}()
		}

		var err error
		for range processes {
			err = errors.Join(err, <-results)
		}

		return err
	}

	signIn := func(email string) storeClient {
		return storeClient{c, c.tokens(c.login(email, password)).AccessToken}
	}

	if err := start(1, c.email, "a-different-password"); err == nil || len(signIn(c.email).mine()) != 0 {
		t.Errorf("gave a store to an account with another password: %v", err)
	}

	email := "seller-" + c.email
	if err := start(3, email, password); err != nil {
		t.Fatal(err)
	}

	seller := signIn(email)
	stores := seller.mine()
	if len(stores) != 1 || stores[0].Name != "Lapak Demo" || stores[0].Status != "approved" {
		t.Fatalf("got %+v", stores)
	}

	admin := newRoleClient(t, "admin")
	log := admin.auditLogs("entity=store:" + stores[0].Id).Data
	if len(log) != 1 || log[0].Action != "store.approve" || log[0].Actor != nil {
		t.Errorf("got %+v", log)
	}

	// The seller may change the store and the password; a restart keeps both.
	renamed := newStoreName()
	seller.store(seller.patch(stores[0].Id, `{"name":"`+renamed+`"}`), 200)
	if err := start(1, email, "a-different-password"); err != nil {
		t.Errorf("a restart failed: %v", err)
	}

	if stores := seller.mine(); len(stores) != 1 || stores[0].Name != renamed {
		t.Errorf("after a restart: %+v", stores)
	}
}

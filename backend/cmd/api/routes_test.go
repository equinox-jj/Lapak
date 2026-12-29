package main

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

func TestRoutesMatchContract(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}

	type operation struct {
		Security   *[]map[string]any
		Permission string `yaml:"x-permission"`
	}

	var spec struct {
		Paths map[string]struct {
			Get, Post, Put, Patch, Delete *operation
		}
	}

	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}

	// These check access in their service, because the owner needs no role yet.
	checkedByService := map[string]bool{
		"PATCH /v1/stores/:storeId":         true,
		"POST /v1/stores/:storeId/resubmit": true,
	}

	public, guest, permissions := map[string]bool{}, map[string]bool{}, map[string]string{}
	for path, item := range spec.Paths {
		for method, op := range map[string]*operation{
			"GET":    item.Get,
			"POST":   item.Post,
			"PUT":    item.Put,
			"PATCH":  item.Patch,
			"DELETE": item.Delete,
		} {
			if op == nil {
				continue
			}

			route := method + " " + strings.NewReplacer("{", ":", "}", "").Replace(path) // as Gin writes it
			if op.Security != nil {
				// An empty item means that no access token is needed.
				if len(*op.Security) == 0 {
					public[route] = true
				} else if slices.ContainsFunc(*op.Security, func(s map[string]any) bool { return len(s) == 0 }) {
					guest[route] = true
				}
			}

			if op.Permission != "" {
				permissions[route] = op.Permission
			} else if !checkedByService[route] &&
				(strings.HasPrefix(path, "/v1/admin/") || strings.HasPrefix(path, "/v1/stores/{storeId}")) {
				t.Errorf("%s needs an x-permission", route)
			}
		}
	}

	if !maps.Equal(publicRoutes, public) {
		t.Errorf("publicRoutes is %v, the contract has %v", publicRoutes, public)
	}

	if !maps.Equal(guestRoutes, guest) {
		t.Errorf("guestRoutes is %v, the contract has %v", guestRoutes, guest)
	}

	if !maps.Equal(routePermissions, permissions) {
		t.Errorf("routePermissions is %v, the contract has %v", routePermissions, permissions)
	}
}

package main

import (
	"maps"
	"os"
	"testing"

	"github.com/goccy/go-yaml"
)

func TestPublicRoutesMatchContract(t *testing.T) {
	data, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}

	var spec struct {
		Paths map[string]struct {
			Get, Post, Put, Patch, Delete *struct{ Security *[]any }
		}
	}

	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{}
	for path, item := range spec.Paths {
		for method, op := range map[string]*struct{ Security *[]any }{
			"GET":    item.Get,
			"POST":   item.Post,
			"PUT":    item.Put,
			"PATCH":  item.Patch,
			"DELETE": item.Delete,
		} {
			if op != nil && op.Security != nil && len(*op.Security) == 0 {
				want[method+" "+path] = true
			}
		}
	}

	if !maps.Equal(publicRoutes, want) {
		t.Errorf("publicRoutes is %v, the contract has %v", publicRoutes, want)
	}
}

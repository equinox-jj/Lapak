package access

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestGrantsCheck(t *testing.T) {
	storeA, storeB := uuid.New(), uuid.New()
	seller := grants{{&storeA, "voucher:manage"}, {&storeB, "chat:reply"}}
	admin := grants{{nil, "voucher:manage"}}

	tests := map[string]struct {
		grants  grants
		storeID *uuid.UUID
		want    error
	}{
		"own store":                     {seller, &storeA, nil},
		"other store":                   {seller, &storeB, ErrStoreNotFound},
		"store role on the platform":    {seller, nil, ErrForbidden},
		"platform role on the platform": {admin, nil, nil},
		"platform role on a store":      {admin, &storeA, ErrStoreNotFound},
		"no permission for a store":     {grants{{&storeA, "chat:reply"}}, &storeA, ErrForbidden},
		"no roles":                      {nil, nil, ErrForbidden},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if err := tt.grants.check("voucher:manage", tt.storeID); !errors.Is(err, tt.want) {
				t.Errorf("got %v, want %v", err, tt.want)
			}
		})
	}
}

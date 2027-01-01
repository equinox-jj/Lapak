package auth

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"

	"github.com/equinox-jj/Lapak/backend/internal/apperr"
)

func TestRegisterInputValidate(t *testing.T) {
	valid := RegisterInput{Email: "budi@example.com", Password: "0123456789", FullName: "Budi"}
	with := func(change func(*RegisterInput)) RegisterInput {
		in := valid
		change(&in)
		return in
	}

	tests := map[string]struct {
		in   RegisterInput
		want []string
	}{
		"valid": {
			valid,
			nil,
		},
		"every field missing": {
			RegisterInput{},
			[]string{"email REQUIRED", "password REQUIRED", "fullName REQUIRED"},
		},
		"invalid email": {
			with(func(in *RegisterInput) { in.Email = "budi" }),
			[]string{"email INVALID_FORMAT"},
		},
		"password of 9": {
			with(func(in *RegisterInput) { in.Password = "012345678" }),
			[]string{"password TOO_SHORT"},
		},
		"password counts runes": {
			with(func(in *RegisterInput) { in.Password = "ééééé" }),
			[]string{"password TOO_SHORT"},
		},
		"password too long": {
			with(func(in *RegisterInput) { in.Password = strings.Repeat("a", 129) }),
			[]string{"password TOO_LONG"},
		},
		"name too long": {
			with(func(in *RegisterInput) { in.FullName = strings.Repeat("a", 101) }),
			[]string{"fullName TOO_LONG"},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var (
				got []string
				e   *apperr.Error
			)

			if err := tt.in.validate(); errors.As(err, &e) {
				for _, f := range e.Fields {
					got = append(got, f.Name+" "+f.Code)
				}
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHashPassword(t *testing.T) {
	const password = "correct-horse-battery"
	hash, err := hashPassword(t.Context(), password)
	if err != nil {
		t.Fatal(err)
	}

	if other, err := hashPassword(t.Context(), password); err != nil || other == hash {
		t.Error("two hashes share a salt")
	}

	parts := strings.Split(hash, "$")
	if len(parts) != 6 || strings.Join(parts[:4], "$") != "$argon2id$v=19$m=19456,t=2,p=1" {
		t.Fatalf("not in PHC format: %s", hash)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatal(err)
	}

	want := base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32))
	if parts[5] != want {
		t.Error("the key does not match the password")
	}
}

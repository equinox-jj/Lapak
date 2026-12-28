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
	tests := map[string]struct {
		change func(*RegisterInput)
		want   []string
	}{
		"valid":                   {func(*RegisterInput) {}, nil},
		"every field missing":     {func(in *RegisterInput) { *in = RegisterInput{} }, []string{"email REQUIRED", "password REQUIRED", "fullName REQUIRED"}},
		"email without domain":    {func(in *RegisterInput) { in.Email = "budi" }, []string{"email INVALID_FORMAT"}},
		"email with name":         {func(in *RegisterInput) { in.Email = "Budi <budi@example.com>" }, []string{"email INVALID_FORMAT"}},
		"email too long":          {func(in *RegisterInput) { in.Email = strings.Repeat("a", 250) + "@b.co" }, []string{"email TOO_LONG"}},
		"password of 9":           {func(in *RegisterInput) { in.Password = "012345678" }, []string{"password TOO_SHORT"}},
		"password counts runes":   {func(in *RegisterInput) { in.Password = "ééééé" }, []string{"password TOO_SHORT"}},
		"password too long":       {func(in *RegisterInput) { in.Password = strings.Repeat("a", 129) }, []string{"password TOO_LONG"}},
		"name too long":           {func(in *RegisterInput) { in.FullName = strings.Repeat("a", 101) }, []string{"fullName TOO_LONG"}},
		"name PostgreSQL refuses": {func(in *RegisterInput) { in.FullName = "Bu\x00di" }, []string{"fullName INVALID_FORMAT"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			in := valid
			tt.change(&in)
			var got []string
			var e *apperr.Error
			if err := in.validate(); errors.As(err, &e) {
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
	hash := hashPassword(password)
	if hash == hashPassword(password) {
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

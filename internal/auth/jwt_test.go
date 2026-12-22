package auth

import (
	"crypto/rand"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestJWTValidation(t *testing.T) {
	key := rand.Text() + rand.Text()
	tokens, err := NewTokens(key, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tokens.Issue("u-1", "user")
	if err != nil {
		t.Fatal(err)
	}
	c, err := tokens.Parse(raw)
	if err != nil || c.Subject != "u-1" || c.Role != "user" || c.ExpiresAt.Sub(c.IssuedAt.Time) != time.Hour {
		t.Fatalf("invalid issued claims: %v", err)
	}
	for _, tc := range []struct {
		name   string
		method jwt.SigningMethod
		exp    *jwt.NumericDate
		key    string
	}{
		{"missing exp", jwt.SigningMethodHS256, nil, key},
		{"expired", jwt.SigningMethodHS256, jwt.NewNumericDate(time.Now().Add(-time.Hour)), key},
		{"wrong algorithm", jwt.SigningMethodHS512, c.ExpiresAt, key},
		{"bad signature", jwt.SigningMethodHS256, c.ExpiresAt, rand.Text()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := *c
			claims.ExpiresAt = tc.exp
			signed, err := jwt.NewWithClaims(tc.method, claims).SignedString([]byte(tc.key))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tokens.Parse(signed); err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}

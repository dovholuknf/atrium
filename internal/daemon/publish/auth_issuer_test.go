package publish

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func claimsWithIssuer(t *testing.T, cfgIssuer, tokIssuer string) error {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": tokIssuer, "aud": "atrium", "sub": "u1", "exp": time.Now().Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = "k1"
	raw, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	g := &Guard{}
	g.Jwks.keys = map[string]map[string]*rsa.PublicKey{"u": {"k1": &key.PublicKey}}
	g.Jwks.got = map[string]time.Time{"u": time.Now()}
	_, _, err = g.ClaimsOf(context.Background(), &Discovery{JWKSURL: "u"},
		AuthConfig{Issuer: cfgIssuer, ClientID: "atrium"}, raw)
	return err
}

func TestClaimsOfIssuerTrailingSlash(t *testing.T) {
	for _, c := range []struct {
		name, cfg, tok string
		ok             bool
	}{
		{"same", "https://idp.example/realm", "https://idp.example/realm", true},
		{"token has slash", "https://idp.example/realm", "https://idp.example/realm/", true},
		{"config has slash", "https://idp.example/realm/", "https://idp.example/realm", true},
		{"different path", "https://idp.example/realm", "https://idp.example/other/", false},
		{"different host", "https://idp.example/realm", "https://evil.example/realm", false},
		{"different scheme", "https://idp.example/realm", "http://idp.example/realm", false},
		{"two slashes", "https://idp.example/realm", "https://idp.example/realm//", false},
	} {
		if err := claimsWithIssuer(t, c.cfg, c.tok); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

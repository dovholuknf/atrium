//go:build integration

package daemon

import (
	"testing"
	"time"

	"github.com/dovholuknf/atrium/internal/daemon/publish"
	"github.com/golang-jwt/jwt/v5"
)

func TestReproIssuerWithTrailingSlashSignsIn(t *testing.T) {
	idp := newFakeIDP(t)
	d := idp.on(t)
	issuer := idp.srv.URL + "/"
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": issuer, "aud": "atrium", "sub": idp.sub, "email": idp.email,
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = "k1"
	signed, err := tok.SignedString(idp.key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := d.AuthConfig()
	cfg.Issuer = issuer
	disc := &publish.Discovery{Issuer: issuer, JWKSURL: idp.srv.URL + "/jwks"}
	if _, _, err := d.ClaimsOf(t.Context(), disc, cfg, signed); err != nil {
		t.Fatalf("a token from the issuer the provider publishes was refused: %v", err)
	}
}

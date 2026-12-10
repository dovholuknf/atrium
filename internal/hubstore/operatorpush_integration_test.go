//go:build integration

package hubstore

import "testing"

func TestOperatorPushTokenIsOffUntilOnAndRevokes(t *testing.T) {
	s := open(t)
	tok, err := s.NewOperatorPushToken()
	if err != nil {
		t.Fatal(err)
	}
	if ok, why := s.CheckOperatorPush(tok); ok || why == "" {
		t.Fatal("a token was taken while the switch was off")
	}
	if err := s.SetOperatorPushOn(true); err != nil {
		t.Fatal(err)
	}
	if ok, why := s.CheckOperatorPush(tok); !ok {
		t.Fatalf("the good token was refused: %s", why)
	}
	if ok, _ := s.CheckOperatorPush(tok + "x"); ok {
		t.Fatal("a wrong token was taken")
	}
	if h, _ := s.HubSetting(SettingOperatorPushHash); h == tok || h == "" {
		t.Fatalf("the store holds %q, not a hash", h)
	}
	if err := s.RevokeOperatorPushToken(); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.CheckOperatorPush(tok); ok {
		t.Fatal("a revoked token was taken")
	}
	if ok, _ := s.CheckOperatorPush(""); ok {
		t.Fatal("an empty token was taken after a revoke")
	}
}

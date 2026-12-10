package hubstore

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

const (
	// SettingOperatorPush is whether the operator may push to the hub with a token. Experimental, so unset is off.
	SettingOperatorPush = "git.operator_push"
	// SettingOperatorPushHash is the SHA-256 of the one operator token. The token itself is never kept.
	SettingOperatorPushHash = "git.operator_push_hash"
)

// OperatorPushOn reads the switch. Anything but on is off, and so is a store that cannot answer.
func (s *Store) OperatorPushOn() (bool, error) {
	v, err := s.HubSetting(SettingOperatorPush)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(v), "on"), nil
}

// SetOperatorPushOn turns it on or off. Off leaves the token in place but refuses it.
func (s *Store) SetOperatorPushOn(on bool) error {
	if on {
		return s.SetHubSetting(SettingOperatorPush, "on")
	}
	return s.SetHubSetting(SettingOperatorPush, "off")
}

// OperatorPushHasToken says whether a token has been made and not revoked.
func (s *Store) OperatorPushHasToken() (bool, error) {
	v, err := s.HubSetting(SettingOperatorPushHash)
	return v != "", err
}

// NewOperatorPushToken makes the operator's token, replacing any earlier one, and returns it once.
func (s *Store) NewOperatorPushToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := "atp_" + hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(tok))
	return tok, s.SetHubSetting(SettingOperatorPushHash, hex.EncodeToString(sum[:]))
}

// RevokeOperatorPushToken forgets the token.
func (s *Store) RevokeOperatorPushToken() error {
	return s.SetHubSetting(SettingOperatorPushHash, "")
}

// CheckOperatorPush says whether tok is the operator's token and the switch is on. why is a sentence for a refusal.
func (s *Store) CheckOperatorPush(tok string) (ok bool, why string) {
	on, err := s.OperatorPushOn()
	if err != nil {
		return false, "the hub could not read its settings"
	}
	if !on {
		return false, "pushing as the operator is off. turn on Operator pushes in Settings > Experimental features on the hub's board"
	}
	want, err := s.HubSetting(SettingOperatorPushHash)
	if err != nil {
		return false, "the hub could not read its settings"
	}
	sum := sha256.Sum256([]byte(tok))
	if want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(hex.EncodeToString(sum[:]))) != 1 {
		return false, "that operator push token is not good. make a new one in Settings > Experimental features and store it with git credential approve"
	}
	return true, ""
}

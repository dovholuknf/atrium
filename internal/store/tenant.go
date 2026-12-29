package store

import (
	"errors"
	"fmt"
	"strings"
)

// This atrium's name for itself, which prefixes a wire name. `wire_name` is unique and is the first thing registration
// matches, so the same name on two machines would silently hand one session another's card.

// SettingTenant is where the name is kept.
const SettingTenant = "tenant"

// TenantSep divides a tenant from the name a session chose for itself. NormalizeTenant keeps it out of a tenant name,
// so splitting on it is unambiguous.
const TenantSep = "/"

// Tenant returns this atrium's name, or empty when it has never been named.
func (s *Store) Tenant() string {
	v, err := s.Setting(SettingTenant)
	if err != nil {
		return ""
	}
	return v
}

// SetTenant names this atrium, once. A change is refused, because it would orphan every card registered under the old
// name.
func (s *Store) SetTenant(name string) error {
	name = NormalizeTenant(name)
	if name == "" {
		return errors.New("a tenant name has to have something in it")
	}
	if have := s.Tenant(); have != "" && have != name {
		return fmt.Errorf("this atrium is already called %q, and that cannot change: "+
			"every card registered under it would be orphaned", have)
	}
	return s.SetSetting(SettingTenant, name)
}

// NormalizeTenant puts a name into the one form everything else relies on:
// lower case, trimmed, and carrying nothing that would make a prefixed wire
// name ambiguous.
func NormalizeTenant(in string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(in)) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

// Qualify prefixes a session's own name with this atrium's. It is idempotent, and an unnamed atrium returns the name
// untouched.
func (s *Store) Qualify(name string) string {
	return qualifyAs(s.Tenant(), name)
}

// qualifyAs is Qualify with the tenant already read. Inside a transaction the
// tenant has to be read through that transaction: the pool holds one
// connection, the transaction has it, and s.Tenant would wait for it forever.
func qualifyAs(t, name string) string {
	if t == "" || name == "" {
		return name
	}
	if strings.HasPrefix(name, t+TenantSep) {
		return name
	}
	return t + TenantSep + name
}

// LocalName strips the tenant back off, for showing a card without repeating
// the machine's name on every row of a board that only has one.
func LocalName(name string) string {
	if i := strings.Index(name, TenantSep); i >= 0 {
		return name[i+len(TenantSep):]
	}
	return name
}

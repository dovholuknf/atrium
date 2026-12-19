package roomspec

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SetSettingsEnv sets key in settings.json's env block, never overriding a value or a file it cannot read, so the operator's own wins.
func SetSettingsEnv(f FS, path, key, value string) (changed bool, note string, err error) {
	top := map[string]json.RawMessage{}
	b, rerr := f.ReadFile(path)
	existed := rerr == nil
	if existed {
		if json.Unmarshal([]byte(strings.TrimPrefix(string(b), bom)), &top) != nil || top == nil {
			return false, path + " is not a JSON object atrium can read, so " + key + " was not set", nil
		}
	}
	env := map[string]json.RawMessage{}
	if raw, ok := top["env"]; ok {
		if json.Unmarshal(raw, &env) != nil || env == nil {
			return false, path + " has an env that is not an object, so " + key + " was not set", nil
		}
	}
	if raw, ok := env[key]; ok {
		var have string
		if json.Unmarshal(raw, &have) == nil && have == value {
			return false, "", nil
		}
		return false, fmt.Sprintf("%s is already set in %s and was left", key, path), nil
	}
	env[key], _ = json.Marshal(value)
	top["env"], _ = json.Marshal(env)
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return false, "", err
	}
	if existed {
		if berr := f.WriteFile(path+".atrium.bak", b, 0o644); berr != nil {
			return false, "", fmt.Errorf("back up %s: %w", path, berr)
		}
	}
	if werr := f.WriteFile(path, append(out, '\n'), 0o644); werr != nil {
		return false, "", fmt.Errorf("write %s: %w", path, werr)
	}
	return true, "", nil
}

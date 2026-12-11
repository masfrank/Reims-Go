package plugin

import (
	"fmt"
	"strings"
)

// SecretSettingWithPresence inspects a declared x-secret setting at the exact
// requested scope (app scope when vmName is empty/omitted; VM override scope
// otherwise) and distinguishes an unset key (present=false) from an explicitly
// saved empty string (present=true, val="").
func (m *Manager) SecretSettingWithPresence(pluginID, key string, vmName ...string) (string, bool, error) {
	info, ok := m.registry.Info(pluginID)
	if !ok || info.Settings == nil {
		return "", false, fmt.Errorf("plugin %q has no settings schema", pluginID)
	}
	property, ok := info.Settings.Properties[key]
	if !ok || !property.Secret {
		return "", false, fmt.Errorf("setting %q on plugin %q is not a secret", key, pluginID)
	}
	vm := ""
	if len(vmName) > 0 {
		vm = vmName[0]
	}

	m.mu.RLock()
	if m.state == nil {
		err := m.stateNotLoadedErr()
		m.mu.RUnlock()
		return "", false, err
	}
	rec := m.state.Plugins[pluginID]
	var raw any
	var present bool
	if rec != nil {
		if vm != "" {
			raw, present = rec.VMSettings[vm][key]
		} else {
			raw, present = rec.AppSettings[key]
		}
	}
	m.mu.RUnlock()

	if !present || raw == nil {
		return "", false, nil
	}
	text, ok := raw.(string)
	if !ok {
		return "", true, fmt.Errorf("secret setting %q has unexpected type %T", key, raw)
	}
	if text == "" {
		return "", true, nil
	}
	if strings.HasPrefix(text, protectedSecretPrefix) {
		plain, err := unprotectSettingSecret(text)
		return plain, true, err
	}
	return "", true, ErrSecretNotProtected
}

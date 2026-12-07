package config

import "testing"

func TestUnsetAppEnvIsProduction(t *testing.T) {
	t.Setenv("APP_ENV", "")
	c := Load()
	if c.IsDev() {
		t.Fatalf("unset APP_ENV must not enable dev mode, got AppEnv=%q", c.AppEnv)
	}
	if err := c.Validate(); err == nil {
		t.Fatalf("production config with default dev secrets must fail validation")
	}
}

func TestIsDevOnlyForExplicitValues(t *testing.T) {
	for env, want := range map[string]bool{
		"dev": true, "development": true, "local": true, "test": true, "DEV": true,
		"prod": false, "production": false, "staging": false, "": false, "deve": false,
	} {
		if got := (Config{AppEnv: env}).IsDev(); got != want {
			t.Errorf("IsDev(%q) = %v, want %v", env, got, want)
		}
	}
}

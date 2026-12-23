package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestLoadPrecedenceAndOverrides(t *testing.T) {
	dir := t.TempDir()
	yaml := filepath.Join(dir, "config.yml")
	env := filepath.Join(dir, ".env")
	if err := os.WriteFile(yaml, []byte("app:\n  port: 7000\n  api_key: yaml-secret\ndiary:\n  embedding:\n    api_key: yaml-embedding\nmemory:\n  llm:\n    api_key: yaml-llm\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env, []byte("# secrets\nNAMIDIARY_APP__PORT=7100\nNAMIDIARY_APP__API_KEY='env-file-secret'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NAMIDIARY_CONFIG", yaml)
	t.Setenv("NAMIDIARY_ENV_FILE", env)
	t.Setenv("NAMIDIARY_APP__PORT", "7200")
	t.Setenv("NAMIDIARY_APP__API_KEY", "process-secret")
	t.Setenv("NAMIDIARY_DIARY__PATCH_WINDOW", "90m")
	t.Setenv("NAMIDIARY_MEMORY__LLM__AGENTS__DREAM__TEMPERATURE", "0.7")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.App.Port != 7200 || c.App.APIKey != "process-secret" || c.Diary.PatchWindow != 90*time.Minute || *c.Memory.LLM.Agents.Dream.Temperature != 0.7 {
		t.Fatalf("unexpected config: %s", c.Masked())
	}
	masked := c.Masked()
	for _, secret := range []string{"process-secret", "yaml-embedding", "yaml-llm"} {
		if strings.Contains(masked, secret) {
			t.Fatal("secret leaked")
		}
	}
	// Remove a process variable to exercise .env over YAML; restore it after the test.
	if err := os.Unsetenv("NAMIDIARY_APP__PORT"); err != nil {
		t.Fatal(err)
	}
	c, err = Load()
	if err != nil || c.App.Port != 7100 {
		t.Fatalf(".env precedence: %v %d", err, c.App.Port)
	}
}
func TestAggregateValidation(t *testing.T) {
	c := Defaults()
	c.App.Port = -1
	c.App.Timezone = "Invalid/Zone"
	c.Memory.EntryMaxChars = 1
	c.Memory.LLM.BaseURL = "relative"
	e := strings.Join(c.Validate(), " ")
	for _, field := range []string{"app.port", "app.api_key", "app.timezone", "entry_max_chars", "base_url"} {
		if !strings.Contains(e, field) {
			t.Errorf("missing %s: %s", field, e)
		}
	}
}
func TestYAMLDurationAndMissingFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("NAMIDIARY_CONFIG", filepath.Join(dir, "missing.yml"))
	t.Setenv("NAMIDIARY_ENV_FILE", filepath.Join(dir, "missing.env"))
	t.Setenv("NAMIDIARY_APP__API_KEY", "api")
	t.Setenv("NAMIDIARY_DIARY__EMBEDDING__API_KEY", "embedding")
	t.Setenv("NAMIDIARY_MEMORY__LLM__API_KEY", "llm")
	c, err := Load()
	if err != nil || c.App.Port != 8188 {
		t.Fatalf("defaults %v", err)
	}
	path := filepath.Join(dir, "config.yml")
	if err := os.WriteFile(path, []byte("diary:\n  patch_window: 90m\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NAMIDIARY_CONFIG", path)
	c, err = Load()
	if err != nil || c.Diary.PatchWindow != 90*time.Minute {
		t.Fatalf("duration %v", err)
	}
}
func TestReviewDay(t *testing.T) {
	for _, tc := range []struct {
		day, date string
		due       bool
	}{
		{"sunday", "2026-12-27", true}, {"Sunday", "2026-12-28", false}, {"15", "2026-12-15", true}, {"15", "2026-12-16", false},
		{"5", "2026-12-15", false}, {"off", "2026-12-27", false}, {"sunday", "not a date", false}} {
		if got := (Review{Day: tc.day}).Due(tc.date); got != tc.due {
			t.Errorf("%s on %s: %v", tc.day, tc.date, got)
		}
	}
	for day, ok := range map[string]bool{"off": true, "MONDAY": true, "1": true, "28": true, "29": false, "0": false, "sun": false, "": false} {
		if (Review{Day: day}).validDay() != ok {
			t.Errorf("valid %q", day)
		}
	}
	// Unquoted YAML numbers and "off" must reach the string field intact.
	for _, day := range []string{"15", "off"} {
		path := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(path, []byte("memory:\n  review:\n    day: "+day+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NAMIDIARY_CONFIG", path)
		t.Setenv("NAMIDIARY_ENV_FILE", path+".missing")
		t.Setenv("NAMIDIARY_APP__API_KEY", "api")
		t.Setenv("NAMIDIARY_DIARY__EMBEDDING__API_KEY", "embedding")
		t.Setenv("NAMIDIARY_MEMORY__LLM__API_KEY", "llm")
		c, err := Load()
		if err != nil || c.Memory.Review.Day != day || c.Memory.Review.ContextDiaries != 14 {
			t.Fatalf("%s: %v %+v", day, err, c.Memory.Review)
		}
	}
}
func TestExampleConfigsMatchDefaults(t *testing.T) {
	for _, path := range []string{"../../config.example.yml", "../../docker_compose/copy-this-and-rename/config.example.yml"} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		c := Config{}
		if err = yaml.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		if got, want := c.Masked(), Defaults().Masked(); got != want {
			t.Errorf("%s differs from Defaults() in config.go; change both:\n%s\n%s", path, got, want)
		}
	}
}
func TestRetentionInDays(t *testing.T) {
	day := 24 * time.Hour
	load := func(raw, env string) (Config, error) {
		path := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(path, []byte("memory:\n  backup:\n    retention:\n      max_age: "+raw+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("NAMIDIARY_CONFIG", path)
		t.Setenv("NAMIDIARY_ENV_FILE", path+".missing")
		t.Setenv("NAMIDIARY_APP__API_KEY", "api")
		t.Setenv("NAMIDIARY_DIARY__EMBEDDING__API_KEY", "embedding")
		t.Setenv("NAMIDIARY_MEMORY__LLM__API_KEY", "llm")
		if env != "" {
			t.Setenv("NAMIDIARY_MEMORY__BACKUP__RETENTION__MAX_AGE", env)
		}
		return Load()
	}
	for raw, want := range map[string]time.Duration{"30d": 30 * day, "720h": 30 * day, "36h": 36 * time.Hour} {
		c, err := load(raw, "")
		if err != nil || time.Duration(c.Memory.Backup.Retention.MaxAge) != want {
			t.Errorf("%s: %v %v", raw, err, c.Memory.Backup.Retention)
		}
	}
	for _, raw := range []string{"0d", "-3d", "1.5d", "d", "30", "month"} {
		if _, err := load(raw, ""); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	c, err := load("30d", "14d")
	if err != nil || time.Duration(c.Memory.Backup.Retention.MaxAge) != 14*day || !strings.Contains(c.Masked(), `"14d"`) {
		t.Fatalf("environment override: %v %s", err, c.Masked())
	}
}

package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/config"
)

type testConfig struct {
	Addr    string        `env:"TCFG_ADDR" default:":8080"`
	DBURL   string        `env:"TCFG_DB_URL" required:"true"`
	Debug   bool          `env:"TCFG_DEBUG" default:"false"`
	Timeout time.Duration `env:"TCFG_TIMEOUT" default:"5s"`
	Tags    []string      `env:"TCFG_TAGS" default:"a,b"`

	Nested struct {
		Level string `env:"TCFG_LOG_LEVEL" default:"info"`
	}
}

func TestLoad_EnvAndDefaults(t *testing.T) {
	t.Setenv("TCFG_DB_URL", "postgres://x")
	t.Setenv("TCFG_TIMEOUT", "250ms")

	cfg, err := config.Load[testConfig]("/nonexistent/.env")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.DBURL != "postgres://x" || cfg.Debug ||
		cfg.Timeout != 250*time.Millisecond || cfg.Nested.Level != "info" {
		t.Fatalf("got %+v", cfg)
	}
	if len(cfg.Tags) != 2 || cfg.Tags[0] != "a" {
		t.Fatalf("slice default: %v", cfg.Tags)
	}
}

func TestLoad_RequiredMissing(t *testing.T) {
	_, err := config.Load[testConfig]("/nonexistent/.env")
	if err == nil || !contains(err, "TCFG_DB_URL is required") {
		t.Fatalf("got %v", err)
	}
}

func TestLoad_EnvFilePrecedence(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	localFile := filepath.Join(dir, ".env.local")

	os.WriteFile(envFile, []byte("TCFG_DB_URL=from-env-file\nTCFG_ADDR=:9999\n"), 0o600)             //nolint:errcheck
	os.WriteFile(localFile, []byte("# local overrides\nexport TCFG_DB_URL=\"from-local\"\n"), 0o600) //nolint:errcheck

	// files only: .env.local wins over .env
	cfg, err := config.Load[testConfig](localFile, envFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBURL != "from-local" || cfg.Addr != ":9999" {
		t.Fatalf("file precedence: %+v", cfg)
	}

	// OS env beats both files
	t.Setenv("TCFG_DB_URL", "from-os")
	cfg, err = config.Load[testConfig](localFile, envFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBURL != "from-os" {
		t.Fatalf("OS env must win: %+v", cfg)
	}
}

type validatedConfig struct {
	Min int `env:"TCFG_MIN" default:"10"`
	Max int `env:"TCFG_MAX" default:"5"`
}

func (c *validatedConfig) Validate() error {
	if c.Min > c.Max {
		return errors.New("MIN must not exceed MAX")
	}
	return nil
}

func TestLoad_ValidateHook(t *testing.T) {
	_, err := config.Load[validatedConfig]("/nonexistent/.env")
	if err == nil || !contains(err, "MIN must not exceed MAX") {
		t.Fatalf("got %v", err)
	}

	t.Setenv("TCFG_MAX", "20")
	if _, err := config.Load[validatedConfig]("/nonexistent/.env"); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_BadValue(t *testing.T) {
	t.Setenv("TCFG_DB_URL", "x")
	t.Setenv("TCFG_TIMEOUT", "not-a-duration")
	_, err := config.Load[testConfig]("/nonexistent/.env")
	if err == nil || !contains(err, "TCFG_TIMEOUT") {
		t.Fatalf("got %v", err)
	}
}

func contains(err error, substr string) bool {
	return err != nil && strings.Contains(err.Error(), substr)
}

type namedList []string

func TestLoad_NamedSliceType(t *testing.T) {
	t.Setenv("TCFG_NAMED", "a, b")
	cfg, err := config.Load[struct {
		List namedList `env:"TCFG_NAMED"`
	}]("/nonexistent/.env")
	if err != nil || len(cfg.List) != 2 || cfg.List[1] != "b" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestLoad_RequiredSetButEmpty(t *testing.T) {
	t.Setenv("TCFG_DB_URL", "")
	_, err := config.Load[testConfig]("/nonexistent/.env")
	if err == nil || !contains(err, "TCFG_DB_URL is required") {
		t.Fatalf("an empty value must not satisfy required, got %v", err)
	}
}

func TestLoad_NarrowNumbersDoNotWrap(t *testing.T) {
	type narrow struct {
		Small int8    `env:"TCFG_SMALL"`
		Ratio float32 `env:"TCFG_RATIO"`
	}
	t.Setenv("TCFG_SMALL", "300")
	t.Setenv("TCFG_RATIO", "1e300")
	_, err := config.Load[narrow]("/nonexistent/.env")
	if err == nil || !contains(err, "TCFG_SMALL") || !contains(err, "TCFG_RATIO") {
		t.Fatalf("out-of-range values must be errors, got %v", err)
	}

	t.Setenv("TCFG_SMALL", "-128")
	t.Setenv("TCFG_RATIO", "0.5")
	cfg, err := config.Load[narrow]("/nonexistent/.env")
	if err != nil || cfg.Small != -128 || cfg.Ratio != 0.5 {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestLoad_EnvFileComments(t *testing.T) {
	type fileConfig struct {
		Plain  string `env:"TCFG_F_PLAIN"`
		Quoted string `env:"TCFG_F_QUOTED"`
		Hash   string `env:"TCFG_F_HASH"`
		Inner  string `env:"TCFG_F_INNER"`
		Single string `env:"TCFG_F_SINGLE"`
	}
	envFile := filepath.Join(t.TempDir(), ".env")
	content := strings.Join([]string{
		`TCFG_F_PLAIN=value # a comment`,
		`TCFG_F_QUOTED="kept # inside quotes" # and a comment`,
		`TCFG_F_HASH=color#fff`,
		`TCFG_F_INNER="say "hi" twice"`,
		`TCFG_F_SINGLE='single'`,
	}, "\n")
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load[fileConfig](envFile)
	if err != nil {
		t.Fatal(err)
	}
	want := fileConfig{
		Plain:  "value",
		Quoted: "kept # inside quotes",
		Hash:   "color#fff",
		Inner:  `say "hi" twice`,
		Single: "single",
	}
	if *cfg != want {
		t.Fatalf("got  %+v\nwant %+v", *cfg, want)
	}
}

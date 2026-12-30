// Package config fills a struct from environment variables and from the files
// .env.local and .env in the working directory, which are meant for development.
// A program that may start in a folder of somebody else's, such as a daemon,
// turns the files off with [WithoutEnvFiles]. The package imports only the
// standard library.
//
// A field's tags say where its value comes from:
//
//	type Config struct {
//		HTTPAddr    string        `env:"HTTP_ADDR" default:":8080"`
//		DatabaseURL string        `env:"DATABASE_URL" required:"true"`
//		Debug       bool          `env:"DEBUG"`
//		Timeout     time.Duration `env:"TIMEOUT" default:"5s"`
//		Origins     []string      `env:"ORIGINS"` // comma-separated
//	}
//
//	cfg, err := config.Load[Config]()
//
// The types are string, bool, signed integers, floats, [time.Duration] and
// slices of strings. A struct field without an env tag is a section, whose own
// fields are filled. A variable that is set wins over .env.local, that over
// .env, and that over the default tag. [BindFlags] adds command-line flags,
// which win over all of them.
//
// An error names every variable that is missing or can't be parsed, not only the
// first. It has no type to check for, and quotes the value it couldn't parse, so
// don't tag a secret as anything but a string. A struct with a method
// Validate() error is checked by it after loading.
//
// Load the configuration once, in main, and pass it down. The functions keep no
// state and may be called from several goroutines. The package doesn't watch for
// changes and reads no other format than .env.
//
// The module is at v0: a minor version may change this API.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// Option configures LoadWith.
type Option func(*loadOptions)

type loadOptions struct {
	envFiles      []string
	deferValidate bool
}

// WithEnvFiles sets the .env files to read, earliest wins; missing files are
// fine. It replaces the default [".env.local", ".env"] list; with no paths no
// file is read, like WithoutEnvFiles.
func WithEnvFiles(paths ...string) Option {
	return func(o *loadOptions) { o.envFiles = append([]string{}, paths...) }
}

// WithoutEnvFiles reads the OS environment only — for daemons, whose working
// directory may hold a stranger's .env.
func WithoutEnvFiles() Option {
	return func(o *loadOptions) { o.envFiles = []string{} }
}

// DeferValidate skips the Validate hook in LoadWith; the caller runs
// Validate(cfg) itself once every source (flags, see BindFlags) has been
// applied. Missing required variables are still reported by LoadWith.
func DeferValidate() Option {
	return func(o *loadOptions) { o.deferValidate = true }
}

// Load populates T from the environment. envFiles defaults to
// [".env.local", ".env"]; earlier files win. Missing files are fine.
// After population, a `func (*T) Validate() error` method, if present, is
// called for cross-field rules.
func Load[T any](envFiles ...string) (*T, error) {
	if len(envFiles) == 0 {
		return LoadWith[T]()
	}
	return LoadWith[T](WithEnvFiles(envFiles...))
}

// MustLoad is Load that panics on error — for use in main().
func MustLoad[T any](envFiles ...string) *T {
	cfg, err := Load[T](envFiles...)
	if err != nil {
		panic(err)
	}
	return cfg
}

// LoadWith is Load configured by options. With none it reads
// [".env.local", ".env"] and runs the Validate hook, exactly like Load().
func LoadWith[T any](opts ...Option) (*T, error) {
	o := loadOptions{envFiles: []string{".env.local", ".env"}}
	for _, opt := range opts {
		opt(&o)
	}

	fileVars := map[string]string{}
	for _, path := range o.envFiles {
		vars, err := parseEnvFile(path)
		if err != nil {
			return nil, fmt.Errorf("config: %w", err)
		}
		for k, v := range vars {
			if _, exists := fileVars[k]; !exists { // earlier files win
				fileVars[k] = v
			}
		}
	}

	lookup := func(key string) (string, bool) {
		if v, ok := os.LookupEnv(key); ok {
			return v, true
		}
		v, ok := fileVars[key]
		return v, ok
	}

	var cfg T
	var errs []error
	populate(reflect.ValueOf(&cfg).Elem(), lookup, &errs)
	if len(errs) > 0 {
		return nil, fmt.Errorf("config: %w", errors.Join(errs...))
	}

	if !o.deferValidate {
		if err := Validate(&cfg); err != nil {
			return nil, err
		}
	}
	return &cfg, nil
}

// MustLoadWith is LoadWith that panics on error — for use in main().
func MustLoadWith[T any](opts ...Option) *T {
	cfg, err := LoadWith[T](opts...)
	if err != nil {
		panic(err)
	}
	return cfg
}

// Validate runs cfg's `func (*T) Validate() error` hook, if it has one — the
// second half of a DeferValidate load, called after flags are parsed. A nil
// cfg has nothing to validate.
func Validate[T any](cfg *T) error {
	if cfg == nil {
		return nil
	}
	if v, ok := any(cfg).(interface{ Validate() error }); ok {
		if err := v.Validate(); err != nil {
			return fmt.Errorf("config: validation: %w", err)
		}
	}
	return nil
}

func populate(v reflect.Value, lookup func(string) (string, bool), errs *[]error) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		field, value := t.Field(i), v.Field(i)
		if !field.IsExported() {
			continue
		}

		key, hasEnv := field.Tag.Lookup("env")
		if !hasEnv {
			// nested config sections recurse; everything else is ignored
			if field.Type.Kind() == reflect.Struct && field.Type != reflect.TypeOf(time.Time{}) {
				populate(value, lookup, errs)
			}
			continue
		}

		raw, found := lookup(key)
		if found && raw == "" && field.Tag.Get("required") == "true" {
			// `VAR=` and an unset ${VAR} in a compose file both arrive as ""
			*errs = append(*errs, fmt.Errorf("%s is required, but it is set to an empty value", key))
			continue
		}
		if !found {
			if def, ok := field.Tag.Lookup("default"); ok {
				raw = def
			} else if field.Tag.Get("required") == "true" {
				*errs = append(*errs, fmt.Errorf("%s is required", key))
				continue
			} else {
				continue // leave zero value
			}
		}

		if err := setValue(value, raw); err != nil {
			*errs = append(*errs, fmt.Errorf("%s: %w", key, err))
		}
	}
}

func setValue(v reflect.Value, raw string) error {
	switch v.Kind() {
	case reflect.String:
		v.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("parsing bool %q: %w", raw, err)
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.Type() == reflect.TypeOf(time.Duration(0)) {
			d, err := time.ParseDuration(raw)
			if err != nil {
				return fmt.Errorf("parsing duration %q: %w", raw, err)
			}
			v.SetInt(int64(d))
			return nil
		}
		// the field's own width, so 300 into an int8 is an error, not 44
		n, err := strconv.ParseInt(raw, 10, v.Type().Bits())
		if err != nil {
			return fmt.Errorf("parsing int %q: %w", raw, err)
		}
		v.SetInt(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(raw, v.Type().Bits())
		if err != nil {
			return fmt.Errorf("parsing float %q: %w", raw, err)
		}
		v.SetFloat(f)
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("unsupported slice type %s", v.Type())
		}
		// element-wise, so named slice and named element types both work
		out := reflect.MakeSlice(v.Type(), 0, strings.Count(raw, ",")+1)
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				elem := reflect.New(v.Type().Elem()).Elem()
				elem.SetString(p)
				out = reflect.Append(out, elem)
			}
		}
		v.Set(out)
	default:
		return fmt.Errorf("unsupported field type %s", v.Type())
	}
	return nil
}

// parseEnvFile reads a dotenv-style file: KEY=VALUE lines, # comments (whole
// lines, or after a value), optional `export ` prefixes and surrounding
// quotes. A missing file is not an error.
func parseEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	vars := map[string]string{}
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: not a KEY=VALUE line", path, n+1)
		}
		vars[strings.TrimSpace(key)] = envValue(value)
	}
	return vars, nil
}

// envValue strips the quotes and the trailing comment from the value part of
// a KEY=VALUE line. In an unquoted value a comment starts at a # that follows
// whitespace; a value that needs " #" itself goes in quotes.
func envValue(raw string) string {
	value := strings.TrimSpace(raw)
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		quote := value[0]
		if end := strings.IndexByte(value[1:], quote); end >= 0 {
			rest := strings.TrimSpace(value[end+2:])
			if rest == "" || strings.HasPrefix(rest, "#") {
				return value[1 : end+1]
			}
		}
		if value[len(value)-1] == quote {
			return value[1 : len(value)-1]
		}
		return value
	}
	for i := 1; i < len(value); i++ {
		if value[i] == '#' && (value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimSpace(value[:i])
		}
	}
	return value
}

package config_test

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/KucherenkoIvan/go-kernel/config"
)

func ExampleLoad() {
	_ = os.Setenv("EXAMPLE_ORIGINS", "https://a.example.net, https://b.example.net")
	defer func() { _ = os.Unsetenv("EXAMPLE_ORIGINS") }()

	type Config struct {
		Addr    string        `env:"EXAMPLE_ADDR" default:":8080"`
		Timeout time.Duration `env:"EXAMPLE_TIMEOUT" default:"5s"`
		Origins []string      `env:"EXAMPLE_ORIGINS"`
	}
	cfg, err := config.Load[Config]()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(cfg.Addr, cfg.Timeout, len(cfg.Origins))

	type Broken struct {
		URL  string `env:"EXAMPLE_URL" required:"true"`
		Port int    `env:"EXAMPLE_PORT" default:"none"`
	}
	_, err = config.Load[Broken]()
	fmt.Println(err)
	// Output:
	// :8080 5s 2
	// config: EXAMPLE_URL is required
	// EXAMPLE_PORT: parsing int "none": strconv.ParseInt: parsing "none": invalid syntax
}

// A flag wins over the environment.
func ExampleBindFlags() {
	type Config struct {
		Addr string `env:"EXAMPLE_ADDR" default:":8080" flag:"addr" help:"listen address"`
	}
	cfg, err := config.LoadWith[Config](config.WithoutEnvFiles(), config.DeferValidate())
	if err != nil {
		log.Fatal(err)
	}
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	if err := config.BindFlags(fs, cfg); err != nil {
		log.Fatal(err)
	}
	if err := fs.Parse([]string{"-addr", ":9000"}); err != nil {
		log.Fatal(err)
	}
	if err := config.Validate(cfg); err != nil {
		log.Fatal(err)
	}
	fmt.Println(cfg.Addr)
	// Output: :9000
}

package cache_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/KucherenkoIvan/go-kernel/cache"
)

func Example() {
	type product struct {
		Name  string
		Cents int
	}
	ctx := context.Background()
	store := cache.NewInMemory() // or cache.NewRedis(ctx, "redis://localhost:6379/0")
	defer func() { _ = store.Close() }()

	// load asks the cache first, and the source only when it has to.
	load := func(id string) product {
		if p, ok, err := cache.GetJSON[product](ctx, store, "product:"+id); err == nil && ok {
			fmt.Println("from the cache")
			return p
		}
		fmt.Println("from the source")
		p := product{Name: "Tea", Cents: 450}
		if err := cache.SetJSON(ctx, store, "product:"+id, p, time.Minute); err != nil {
			log.Print(err) // the product is still good
		}
		return p
	}
	fmt.Println(load("7"))
	fmt.Println(load("7"))
	// Output:
	// from the source
	// {Tea 450}
	// from the cache
	// {Tea 450}
}

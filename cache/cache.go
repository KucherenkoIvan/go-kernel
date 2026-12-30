// Package cache is a key-value cache behind one interface, [Store], with two
// implementations: [Redis] and, inside the process, [InMemory].
//
// InMemory is for a service that runs as one process, and for tests. Several
// replicas of a service that have to see the same entries need Redis. Neither is
// a place for data that exists nowhere else: an entry may be gone at any time.
// InMemory has no limit on its size, so give entries a time to live.
//
// Values are bytes; [GetJSON] and [SetJSON] store any type as JSON. A key that
// isn't there is no error: the methods report it by a bool or leave it out. The
// errors of Redis wrap those of the go-redis client, and the methods of InMemory return none.
// When the cache fails, go to the source of the data instead.
//
// Both stores may be used from several goroutines. Make them with [NewRedis] and
// [NewInMemory], as their zero values don't work, and close them.
//
// The module is at v0: a minor version may change this API.
package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Store is the cache. A ttl, the time an entry has to live, of 0 means that the
// entry stays until it is deleted. A negative ttl is not allowed: the two stores
// treat it differently. MSet is not atomic: another caller may see some of its
// values before the others.
type Store interface {
	// Get returns the value and whether the key exists.
	Get(ctx context.Context, key string) (value []byte, ok bool, err error)
	// Set stores the value; ttl == 0 keeps it until deleted.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// Has reports whether the key exists.
	Has(ctx context.Context, key string) (bool, error)
	// Delete removes keys, reporting how many existed.
	Delete(ctx context.Context, keys ...string) (int, error)

	// MGet returns the values that exist; missing keys are absent from the map.
	MGet(ctx context.Context, keys ...string) (map[string][]byte, error)
	// MSet stores all values with one shared ttl.
	MSet(ctx context.Context, values map[string][]byte, ttl time.Duration) error

	// TTL returns the remaining time-to-live. ok == false: no such key;
	// ok == true with ttl == 0: the key has no expiry.
	TTL(ctx context.Context, key string) (ttl time.Duration, ok bool, err error)
	// UpdateTTL sets a new ttl on an existing key, reporting whether it existed.
	UpdateTTL(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// GetJSON reads the value of key as JSON. The bool reports whether the key exists.
// A value that isn't JSON for a T is an error.
func GetJSON[T any](ctx context.Context, s Store, key string) (T, bool, error) {
	var zero T
	raw, ok, err := s.Get(ctx, key)
	if err != nil || !ok {
		return zero, false, err
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return zero, false, fmt.Errorf("cache: decoding %s: %w", key, err)
	}
	return value, true, nil
}

// SetJSON stores value as JSON under key. A ttl of 0 keeps it until it is deleted.
func SetJSON[T any](ctx context.Context, s Store, key string, value T, ttl time.Duration) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("cache: encoding %s: %w", key, err)
	}
	return s.Set(ctx, key, raw, ttl)
}

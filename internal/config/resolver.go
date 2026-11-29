package config

import (
	"errors"
	"fmt"
	"strconv"
	"sync"
)

// Values is the typed subset of urfave/cli used by Resolver. CLI already
// applies command-line values before process environment sources.
type Values interface {
	IsSet(string) bool
	String(string) string
	Int(string) int
}

// Resolver implements the single precedence contract for store-backed secrets:
// CLI -> process env -> secure store. urfave/cli marks a flag as set when
// either the command line or its env source supplied it (an explicitly empty
// env value included), so IsSet covers the first two tiers and a store miss
// resolves to the zero value. It never writes the process environment.
//
// The secure store is opened lazily on the first lookup that is not satisfied
// by CLI flags or environment variables, so containerised deployments with
// read-only root filesystems do not fail on startup when all values come from
// the environment.
type Resolver struct {
	values    Values
	openStore func() (Store, error)

	storeOnce sync.Once
	store     Store
	storeErr  error
}

func NewResolver(values Values) (*Resolver, error) {
	if values == nil {
		return nil, fmt.Errorf("config resolver values are required")
	}
	return &Resolver{values: values, openStore: NewStore}, nil
}

func (r *Resolver) getStore() (Store, error) {
	if r.store != nil {
		return r.store, nil
	}
	r.storeOnce.Do(func() {
		open := r.openStore
		if open == nil {
			open = NewStore
		}
		store, err := open()
		if err != nil {
			r.storeErr = fmt.Errorf("initialising secure config store: %w", err)
			return
		}
		r.store = store
	})
	return r.store, r.storeErr
}

func (r *Resolver) String(flagName, storeKey string) (string, error) {
	if r.values.IsSet(flagName) {
		return r.values.String(flagName), nil
	}
	store, err := r.getStore()
	if err != nil {
		return "", err
	}
	value, err := store.Get(storeKey)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading %s from the %s: %w", storeKey, storeName, err)
	}
	return value, nil
}

func (r *Resolver) Int(flagName, storeKey string) (int, error) {
	if r.values.IsSet(flagName) {
		return r.values.Int(flagName), nil
	}
	store, err := r.getStore()
	if err != nil {
		return 0, err
	}
	raw, err := store.Get(storeKey)
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading %s from the %s: %w", storeKey, storeName, err)
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid integer in secure config key %s: %w", storeKey, err)
	}
	return value, nil
}

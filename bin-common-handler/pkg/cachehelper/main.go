// Package cachehelper holds the stateless Redis cache helpers shared by the services: JSON get, set
// and delete by key and the connection check.
//
// The helpers depend on the standard library only. A Redis client is passed as the smallest
// interface a function needs, and the command result types are type parameters, so that the clients
// of the different go-redis major versions satisfy the same helpers without bin-common-handler
// importing go-redis. Errors of the client are returned unwrapped, so the services keep comparing
// them with the redis.Nil of their own go-redis version.
package cachehelper

import (
	"context"
	"encoding/json"
	"time"
)

// StringResult is a command result that yields a string, such as the result of GET and PING.
type StringResult interface {
	Result() (string, error)
}

// ErrResult is a command result that yields only an error, such as the result of SET and DEL.
type ErrResult interface {
	Err() error
}

// GetSerialize reads the value of the key and decodes the JSON into data.
// A client error, including the not found error of the client, is returned as is.
func GetSerialize[G StringResult](ctx context.Context, c interface {
	Get(ctx context.Context, key string) G
}, key string, data interface{}) error {
	tmp, err := c.Get(ctx, key).Result()
	if err != nil {
		return err
	}

	if err := json.Unmarshal([]byte(tmp), &data); err != nil {
		return err
	}
	return nil
}

// SetSerialize encodes data to JSON and stores it into the key with the ttl.
func SetSerialize[S ErrResult](ctx context.Context, c interface {
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) S
}, key string, data interface{}, ttl time.Duration) error {
	tmp, err := json.Marshal(data)
	if err != nil {
		return err
	}

	if err := c.Set(ctx, key, tmp, ttl).Err(); err != nil {
		return err
	}
	return nil
}

// DelSerialize deletes the key.
func DelSerialize[D ErrResult](ctx context.Context, c interface {
	Del(ctx context.Context, keys ...string) D
}, key string) error {
	if err := c.Del(ctx, key).Err(); err != nil {
		return err
	}
	return nil
}

// Ping checks the connection to the cache server.
func Ping[P StringResult](ctx context.Context, c interface {
	Ping(ctx context.Context) P
}) error {
	if _, err := c.Ping(ctx).Result(); err != nil {
		return err
	}
	return nil
}

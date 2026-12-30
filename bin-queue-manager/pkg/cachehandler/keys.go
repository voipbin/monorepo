package cachehandler

import (
	"context"
	"errors"
	"time"

	"github.com/go-redis/redis/v8"
)

// KeyGet returns the value of the key. It returns an empty string if the key does not exist.
func (h *handler) KeyGet(ctx context.Context, key string) (string, error) {
	res, err := h.Cache.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}

	return res, err
}

// KeySet sets the value of the key with the given ttl.
func (h *handler) KeySet(ctx context.Context, key string, value string, ttl time.Duration) error {
	return h.Cache.Set(ctx, key, value, ttl).Err()
}

// KeySetNX sets the value of the key only if the key does not exist. It returns true if it set the value.
func (h *handler) KeySetNX(ctx context.Context, key string, value string, ttl time.Duration) (bool, error) {
	return h.Cache.SetNX(ctx, key, value, ttl).Result()
}

// KeyDelete deletes the keys.
func (h *handler) KeyDelete(ctx context.Context, keys ...string) error {
	return h.Cache.Del(ctx, keys...).Err()
}

// HashSet sets the field of the hash and refreshes the ttl of the hash.
func (h *handler) HashSet(ctx context.Context, key string, field string, value string, ttl time.Duration) error {
	if err := h.Cache.HSet(ctx, key, field, value).Err(); err != nil {
		return err
	}

	return h.Cache.Expire(ctx, key, ttl).Err()
}

// HashGetAll returns all fields of the hash.
func (h *handler) HashGetAll(ctx context.Context, key string) (map[string]string, error) {
	return h.Cache.HGetAll(ctx, key).Result()
}

// SetAdd adds the member to the set.
func (h *handler) SetAdd(ctx context.Context, key string, member string) error {
	return h.Cache.SAdd(ctx, key, member).Err()
}

// SetRemove removes the member from the set.
func (h *handler) SetRemove(ctx context.Context, key string, member string) error {
	return h.Cache.SRem(ctx, key, member).Err()
}

// SetMembers returns the members of the set.
func (h *handler) SetMembers(ctx context.Context, key string) ([]string, error) {
	return h.Cache.SMembers(ctx, key).Result()
}

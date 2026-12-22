package cachehandler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-common-handler/pkg/cachehelper"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
)

// provisioningTokenKeyPrefix is the Redis key prefix for extension
// provisioning tokens (VOIP-1391). Value: extension UUID string.
const provisioningTokenKeyPrefix = "api-manager.provisioning_token."

// poppyAgentKeyPrefix is the Redis key prefix of the cached identity of a Poppy agent.
// The key is the prefix and the hex SHA-256 of the client id.
const poppyAgentKeyPrefix = "api-manager.poppy_agent."

// getSerialize returns cached serialized info.
//
//nolint:unused // reserved
func (h *handler) getSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.GetSerialize(ctx, h.Cache, key, data)
}

// setSerialize sets the info into the cache after serialization.
//
//nolint:unused // reserved
func (h *handler) setSerialize(ctx context.Context, key string, data interface{}) error {
	return cachehelper.SetSerialize(ctx, h.Cache, key, data, time.Hour*24)
}

// ProvisioningTokenSet stores an extension provisioning token in Redis with a TTL.
func (h *handler) ProvisioningTokenSet(ctx context.Context, token string, extensionID uuid.UUID, ttl time.Duration) error {
	key := provisioningTokenKeyPrefix + token
	if err := h.Cache.Set(ctx, key, extensionID.String(), ttl).Err(); err != nil {
		return err
	}
	return nil
}

// ProvisioningTokenGet retrieves the extension ID associated with a provisioning token.
func (h *handler) ProvisioningTokenGet(ctx context.Context, token string) (uuid.UUID, error) {
	key := provisioningTokenKeyPrefix + token
	val, err := h.Cache.Get(ctx, key).Result()
	if err != nil {
		return uuid.Nil, err
	}

	id, err := uuid.FromString(val)
	if err != nil {
		return uuid.Nil, fmt.Errorf("could not parse extension id from token: %w", err)
	}
	return id, nil
}

func poppyAgentKey(clientID string) string {
	sum := sha256.Sum256([]byte(clientID))
	return poppyAgentKeyPrefix + hex.EncodeToString(sum[:])
}

// PoppyAgentGet returns the cached identity record of a Poppy agent. A miss is a nil record and a nil error.
func (h *handler) PoppyAgentGet(ctx context.Context, clientID string) (*poppy.AgentRecord, error) {
	val, err := h.Cache.Get(ctx, poppyAgentKey(clientID)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		return nil, err
	}

	var res poppy.AgentRecord
	if errUnmarshal := json.Unmarshal(val, &res); errUnmarshal != nil {
		return nil, fmt.Errorf("could not parse the poppy agent record: %w", errUnmarshal)
	}

	return &res, nil
}

// PoppyAgentSet stores the identity record of a Poppy agent for the ttl.
func (h *handler) PoppyAgentSet(ctx context.Context, clientID string, rec *poppy.AgentRecord, ttl time.Duration) error {
	val, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("could not marshal the poppy agent record: %w", err)
	}

	return h.Cache.Set(ctx, poppyAgentKey(clientID), val, ttl).Err()
}

// PoppyAssertionUse records the jti of a client assertion for the ttl. It returns false when the jti
// of the client was recorded before.
func (h *handler) PoppyAssertionUse(ctx context.Context, clientID string, jti string, ttl time.Duration) (bool, error) {
	// the length of the client id keeps two different pairs apart
	sum := sha256.Sum256([]byte(strconv.Itoa(len(clientID)) + ":" + clientID + jti))

	return h.Cache.SetNX(ctx, "api-manager.poppy_assertion."+hex.EncodeToString(sum[:]), "1", ttl).Result()
}

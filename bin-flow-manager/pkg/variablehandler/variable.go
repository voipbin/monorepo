package variablehandler

import (
	"context"
	"fmt"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/pkg/logredact"
)

func (h *variableHandler) Create(ctx context.Context, activeflowID uuid.UUID, variables map[string]string) (*variable.Variable, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Create",
		"activeflow_id": activeflowID,
	})

	v := &variable.Variable{
		ID:        activeflowID,
		Variables: variables,
	}

	if err := h.db.VariableCreate(ctx, v); err != nil {
		log.Errorf("Could not create the variable. err: %v", err)
		return nil, err
	}

	res, err := h.Get(ctx, activeflowID)
	if err != nil {
		log.Errorf("Could not get created variable. err: %v", err)
		return nil, err
	}

	return res, nil
}

func (h *variableHandler) Get(ctx context.Context, id uuid.UUID) (*variable.Variable, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Get",
		"variable_id": id,
	})

	res, err := h.db.VariableGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get variable from the database. err: %v", err)
		return nil, err
	}

	return res, nil
}

func (h *variableHandler) Set(ctx context.Context, t *variable.Variable) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Set",
		"variable_id": t.ID,
	})

	if err := h.db.VariableUpdate(ctx, t); err != nil {

		log.Errorf("Could not update the variable. err: %v", err)
		return err

	}

	return nil
}

// maxLogKeyBytes limits the length of a user controlled key written to a log or an error.
const maxLogKeyBytes = 128

// IsReservedPoppyKey returns true if the key is under ReservedPrefixPoppy. The key is compared
// after TrimSpace and lower casing, the same way as the reserved voipbin. prefix of the initial
// variables, so no spelling variant passes.
func IsReservedPoppyKey(key string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), ReservedPrefixPoppy)
}

// reservedKeyError returns ErrReservedVariableKey with the (truncated, quoted) key.
func reservedKeyError(key string) error {
	if len(key) > maxLogKeyBytes {
		key = key[:maxLogKeyBytes]
	}
	return fmt.Errorf("%w. key: %q", ErrReservedVariableKey, key)
}

// SetVariable sets the variable with value.
// It rejects the whole request, storing nothing, if any key is under ReservedPrefixPoppy.
func (h *variableHandler) SetVariable(ctx context.Context, id uuid.UUID, variables map[string]string) error {
	for k := range variables {
		if IsReservedPoppyKey(k) {
			return reservedKeyError(k)
		}
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "SetVariable",
		"variable_id": id,
	})
	log.WithField("variables", variables).Debug("Setting a variable.")

	// get variable
	vars, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get variable. err: %v", err)
		return err
	}

	for k, v := range variables {
		val := h.substituteString(ctx, v, vars)
		vars.Variables[k] = val
	}

	if err := h.Set(ctx, vars); err != nil {
		log.Errorf("Could not set variable. err: %v", err)
		return err
	}

	return nil
}

// SetPoppyVariables is the trusted write of the poppy variables. Every key must start with
// exactly ReservedPrefixPoppy (no trimming, no case change) and have at least one more
// character. Nothing is stored if any key is invalid. The values are stored as they are,
// without variable substitution, so a value that carries visitor text cannot expand other
// variables. An empty map is a no-op.
func (h *variableHandler) SetPoppyVariables(ctx context.Context, id uuid.UUID, variables map[string]string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "SetPoppyVariables",
		"variable_id": id,
	})

	if len(variables) == 0 {
		return nil
	}

	for k := range variables {
		if !strings.HasPrefix(k, ReservedPrefixPoppy) || len(k) == len(ReservedPrefixPoppy) {
			if len(k) > maxLogKeyBytes {
				k = k[:maxLogKeyBytes]
			}
			return fmt.Errorf("%w. key: %q", ErrInvalidPoppyVariableKey, k)
		}
	}

	vars, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get variable. err: %v", err)
		return err
	}

	for k, v := range variables {
		logredact.RegisterSensitive(k, v)
		vars.Variables[k] = v
	}

	if err := h.Set(ctx, vars); err != nil {
		log.Errorf("Could not set variable. err: %v", err)
		return err
	}

	return nil
}

// DeleteVariable deletes the variable.
// It rejects a key under ReservedPrefixPoppy.
func (h *variableHandler) DeleteVariable(ctx context.Context, id uuid.UUID, key string) error {
	if IsReservedPoppyKey(key) {
		return reservedKeyError(key)
	}

	log := logrus.WithFields(logrus.Fields{
		"func":        "DeleteVariable",
		"variable_id": id,
		"key":         key,
	})
	log.Debugf("Deleting a variable.")

	// get variable
	v, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get variable. err: %v", err)
		return err
	}

	delete(v.Variables, key)
	if err := h.Set(ctx, v); err != nil {
		log.Errorf("Could not set variable. err: %v", err)
		return err
	}

	return nil
}

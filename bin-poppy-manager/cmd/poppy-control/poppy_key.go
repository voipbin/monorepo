package main

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/spf13/cobra"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-poppy-manager/internal/config"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
)

// keyStore is what the key command works on.
type keyStore struct {
	keys keyhandler.KeyHandler
	// dataReady reports whether the data of webchat-manager was copied.
	dataReady func(ctx context.Context) (bool, error)
	close     func()
}

// openKeyHandler opens only the database and the encryption keys, so the command does not depend on
// Redis or RabbitMQ. The signing key operations use no cache.
func openKeyHandler() (*keyStore, error) {
	crypto, err := keyhandler.NewCryptoFromEnv()
	if err != nil {
		return nil, err
	}

	db, err := commondatabasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return nil, fmt.Errorf("could not connect to the database. err: %w", err)
	}

	dbHandler := dbhandler.NewHandler(db, nil)

	return &keyStore{
		keys:      keyhandler.NewKeyHandler(dbHandler, crypto),
		dataReady: dbHandler.DataImportDone,
		close:     func() { _ = db.Close() },
	}, nil
}

func newPoppyKeyCommand(open func() (*keyStore, error)) *cobra.Command {
	cmd := &cobra.Command{Use: "poppy-key", Short: "Poppy signing key operations"}
	cmd.AddCommand(&cobra.Command{
		Use:          "reencrypt",
		Short:        "Encrypt the stored signing keys with the newest version of " + keyhandler.EnvEncryptionKeys,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := open()
			if err != nil {
				return err
			}
			defer store.close()

			// before the copy the table is empty, and "nothing to move" would be wrong
			ready, err := store.dataReady(cmd.Context())
			if err != nil {
				return err
			}
			if !ready {
				return fmt.Errorf("the data of webchat-manager was not copied yet, run this after the service copied it")
			}

			res, err := store.keys.Reencrypt(cmd.Context())
			if err != nil {
				return fmt.Errorf("could not re-encrypt the signing keys. err: %w", err)
			}

			return printReencrypt(cmd.OutOrStdout(), res)
		},
	})

	return cmd
}

// printReencrypt prints the result and returns an error when a key could not be moved.
func printReencrypt(out io.Writer, res *keyhandler.ReencryptResult) error {
	versions := make([]int, 0, len(res.Versions))
	for v := range res.Versions {
		versions = append(versions, v)
	}
	sort.Ints(versions)

	_, _ = fmt.Fprintf(out, "re-encrypted: %d, failed: %d\n", res.Moved, res.Failed)
	for _, v := range versions {
		_, _ = fmt.Fprintf(out, "keys with version %d: %d\n", v, res.Versions[v])
	}

	if res.Failed > 0 {
		return fmt.Errorf("%d signing keys could not be re-encrypted", res.Failed)
	}

	return nil
}

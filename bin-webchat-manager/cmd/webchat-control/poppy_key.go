package main

import (
	"fmt"
	"io"
	"sort"

	"github.com/spf13/cobra"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-webchat-manager/internal/config"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
)

// openKeyHandler opens only the database and the encryption keys, so the command does not depend on
// Redis or RabbitMQ. The signing key operations use no cache.
func openKeyHandler() (keyhandler.KeyHandler, func(), error) {
	crypto, err := keyhandler.NewCryptoFromEnv()
	if err != nil {
		return nil, nil, err
	}

	db, err := commondatabasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return nil, nil, fmt.Errorf("could not connect to the database. err: %w", err)
	}

	return keyhandler.NewKeyHandler(dbhandler.NewHandler(db, nil), crypto), func() { _ = db.Close() }, nil
}

func newPoppyKeyCommand(open func() (keyhandler.KeyHandler, func(), error)) *cobra.Command {
	cmd := &cobra.Command{Use: "poppy-key", Short: "Poppy signing key operations"}
	cmd.AddCommand(&cobra.Command{
		Use:          "reencrypt",
		Short:        "Encrypt the stored signing keys with the newest version of " + keyhandler.EnvEncryptionKeys,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			keys, closer, err := open()
			if err != nil {
				return err
			}
			defer closer()

			res, err := keys.Reencrypt(cmd.Context())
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

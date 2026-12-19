package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/controlcli"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-transfer-manager/internal/config"
	"monorepo/bin-transfer-manager/models/transfer"
	"monorepo/bin-transfer-manager/pkg/cachehandler"
	"monorepo/bin-transfer-manager/pkg/dbhandler"
	"monorepo/bin-transfer-manager/pkg/transferhandler"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const serviceName = "transfer-manager"

func main() {
	cmd := initCommand()
	if errExecute := cmd.Execute(); errExecute != nil {
		log.Fatalf("Execution failed: %v", errExecute)
	}
}

func initHandler() (transferhandler.TransferHandler, error) {
	db, err := commondatabasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return nil, errors.Wrapf(err, "could not connect to the database")
	}

	cache, err := initCache()
	if err != nil {
		commondatabasehandler.Close(db)
		return nil, errors.Wrapf(err, "could not initialize the cache")
	}

	return initTransferHandler(db, cache)
}

func initCache() (cachehandler.CacheHandler, error) {
	res := cachehandler.NewHandler(config.Get().RedisAddress, config.Get().RedisPassword, config.Get().RedisDatabase)
	if errConnect := res.Connect(); errConnect != nil {
		return nil, errors.Wrapf(errConnect, "could not connect to the cache")
	}
	return res, nil
}

func initTransferHandler(sqlDB *sql.DB, cache cachehandler.CacheHandler) (transferhandler.TransferHandler, error) {
	db := dbhandler.NewHandler(sqlDB, cache)
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, config.Get().RabbitMQAddress)
	sockHandler.Connect()

	reqHandler := requesthandler.NewRequestHandler(sockHandler, serviceName)

	return transferhandler.NewTransferHandler(reqHandler, db), nil
}

func initCommand() *cobra.Command {
	cmdRoot := &cobra.Command{
		Use:   "transfer-control",
		Short: "Voipbin Transfer Management CLI",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if errBind := viper.BindPFlags(cmd.Flags()); errBind != nil {
				return errors.Wrap(errBind, "failed to bind flags")
			}

			config.LoadGlobalConfig()
			return nil
		},
	}

	if err := config.Bootstrap(cmdRoot); err != nil {
		cobra.CheckErr(errors.Wrap(err, "failed to bind infrastructure config"))
	}

	cmdSub := &cobra.Command{Use: "transfer", Short: "Transfer operation"}
	cmdSub.AddCommand(cmdServiceStart())
	cmdSub.AddCommand(cmdGetByGroupcall())
	cmdSub.AddCommand(cmdGetByCall())

	cmdRoot.AddCommand(cmdSub)
	return cmdRoot
}

func cmdServiceStart() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service-start",
		Short: "Start a transfer service",
		RunE:  runServiceStart,
	}

	flags := cmd.Flags()
	flags.String("transfer-type", "", "Transfer type (attended, blind) (required)")
	flags.String("transferer-call-id", "", "Transferer call ID (required)")
	flags.String("transferee-addresses", "", "Transferee addresses JSON array (required)")

	return cmd
}

func runServiceStart(cmd *cobra.Command, args []string) error {
	handler, err := initHandler()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	transferType, err := controlcli.ResolveString(viper.GetString("transfer-type"), "Transfer type")
	if err != nil {
		return errors.Wrap(err, "failed to resolve transfer type")
	}

	transfererCallID, err := controlcli.ResolveUUID(viper.GetString("transferer-call-id"), "Transferer call ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve transferer call ID")
	}

	addressesStr, err := controlcli.ResolveString(viper.GetString("transferee-addresses"), "Transferee addresses")
	if err != nil {
		return errors.Wrap(err, "failed to resolve transferee addresses")
	}

	var addresses []commonaddress.Address
	if err := json.Unmarshal([]byte(addressesStr), &addresses); err != nil {
		return errors.Wrap(err, "failed to parse transferee addresses JSON")
	}

	res, err := handler.ServiceStart(context.Background(), transfer.Type(transferType), transfererCallID, addresses)
	if err != nil {
		return errors.Wrap(err, "failed to start transfer service")
	}

	return controlcli.PrintJSON(res)
}

func cmdGetByGroupcall() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get-by-groupcall",
		Short: "Get transfer by groupcall ID",
		RunE:  runGetByGroupcall,
	}

	flags := cmd.Flags()
	flags.String("groupcall-id", "", "Groupcall ID (required)")

	return cmd
}

func runGetByGroupcall(cmd *cobra.Command, args []string) error {
	handler, err := initHandler()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	groupcallID, err := controlcli.ResolveUUID(viper.GetString("groupcall-id"), "Groupcall ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve groupcall ID")
	}

	res, err := handler.GetByGroupcallID(context.Background(), groupcallID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve transfer")
	}

	return controlcli.PrintJSON(res)
}

func cmdGetByCall() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get-by-call",
		Short: "Get transfer by transferer call ID",
		RunE:  runGetByCall,
	}

	flags := cmd.Flags()
	flags.String("call-id", "", "Transferer Call ID (required)")

	return cmd
}

func runGetByCall(cmd *cobra.Command, args []string) error {
	handler, err := initHandler()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	callID, err := controlcli.ResolveUUID(viper.GetString("call-id"), "Transferer Call ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve call ID")
	}

	res, err := handler.GetByTransfererCallID(context.Background(), callID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve transfer")
	}

	return controlcli.PrintJSON(res)
}

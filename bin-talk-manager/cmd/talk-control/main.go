package main

import (
	"context"
	"fmt"
	"log"

	"github.com/go-redis/redis/v8"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/controlcli"
	"monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/migrationhandler"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	commonreq "monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-talk-manager/internal/config"
	"monorepo/bin-talk-manager/migrations"
	"monorepo/bin-talk-manager/models/chat"
	"monorepo/bin-talk-manager/models/message"
	"monorepo/bin-talk-manager/models/participant"
	"monorepo/bin-talk-manager/pkg/chathandler"
	"monorepo/bin-talk-manager/pkg/dbhandler"
	"monorepo/bin-talk-manager/pkg/messagehandler"
	"monorepo/bin-talk-manager/pkg/participanthandler"
	"monorepo/bin-talk-manager/pkg/reactionhandler"
)

const serviceName = "talk-manager"

func main() {
	cmd := initCommand()
	if errExecute := cmd.Execute(); errExecute != nil {
		log.Fatalf("Execution failed: %v", errExecute)
	}
}

// initHandlers is a variable so that tests can replace it.
var initHandlers = func() (chathandler.ChatHandler, messagehandler.MessageHandler, participanthandler.ParticipantHandler, reactionhandler.ReactionHandler, error) {
	db, err := databasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return nil, nil, nil, nil, errors.Wrap(err, "could not connect to the database")
	}

	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, config.Get().RabbitMQAddress)
	sockHandler.Connect()

	redisClient := redis.NewClient(&redis.Options{
		Addr:     config.Get().RedisAddress,
		Password: config.Get().RedisPassword,
		DB:       config.Get().RedisDatabase,
	})

	utilHandler := utilhandler.NewUtilHandler()
	dbHandler := dbhandler.New(db, redisClient, utilHandler)
	reqHandler := commonreq.NewRequestHandler(sockHandler, commonoutline.ServiceNameTalkManager)
	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameTalkEvent, serviceName, notifyhandler.WithGlobalTopicPublish())

	participantHandler := participanthandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)
	chatHandler := chathandler.New(dbHandler, participantHandler, notifyHandler, utilHandler)
	messageHandler := messagehandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)
	reactionHandler := reactionhandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)

	return chatHandler, messageHandler, participantHandler, reactionHandler, nil
}

func initCommand() *cobra.Command {
	cmdRoot := &cobra.Command{
		Use:   "talk-control",
		Short: "Voipbin Talk Management CLI",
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

	cmdRoot.AddCommand(cmdChat())
	cmdRoot.AddCommand(cmdMessage())
	cmdRoot.AddCommand(cmdParticipant())
	cmdRoot.AddCommand(cmdReaction())
	// the migrate commands open only the database, so they do not depend on Redis or RabbitMQ
	cmdRoot.AddCommand(migrationhandler.NewMigrateCommand("migrate", func() (*migrationhandler.Migrator, error) {
		return migrationhandler.New(config.Get().DatabaseDSN, migrations.FS, migrations.VersionTable)
	}))

	return cmdRoot
}

// ============ Chat Commands ============

func cmdChat() *cobra.Command {
	cmd := &cobra.Command{Use: "chat", Short: "Chat operations"}
	cmd.AddCommand(cmdChatCreate())
	cmd.AddCommand(cmdChatGet())
	cmd.AddCommand(cmdChatList())
	cmd.AddCommand(cmdChatUpdate())
	cmd.AddCommand(cmdChatDelete())
	return cmd
}

func cmdChatCreate() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new chat",
		RunE:  runChatCreate,
	}

	flags := cmd.Flags()
	flags.String("customer-id", "", "Customer ID (required)")
	flags.String("type", "", "Chat type: direct, group, talk (required)")
	flags.String("name", "", "Chat name")
	flags.String("detail", "", "Chat description")
	flags.String("creator-type", "", "Creator type (required)")
	flags.String("creator-id", "", "Creator ID (required)")

	return cmd
}

func runChatCreate(cmd *cobra.Command, args []string) error {
	customerID, err := controlcli.ResolveUUID(viper.GetString("customer-id"), "Customer ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve customer ID")
	}

	chatType := viper.GetString("type")
	if chatType == "" {
		return fmt.Errorf("chat type is required")
	}

	creatorType := viper.GetString("creator-type")
	if creatorType == "" {
		return fmt.Errorf("creator type is required")
	}

	creatorID, err := controlcli.ResolveUUID(viper.GetString("creator-id"), "Creator ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve creator ID")
	}

	chatHandler, _, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	res, err := chatHandler.ChatCreate(
		context.Background(),
		customerID,
		chat.Type(chatType),
		viper.GetString("name"),
		viper.GetString("detail"),
		creatorType,
		creatorID,
		[]participant.ParticipantInput{},
	)
	if err != nil {
		return errors.Wrap(err, "failed to create chat")
	}

	return controlcli.PrintJSON(res)
}

func cmdChatGet() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Get a chat by ID",
		RunE:  runChatGet,
	}

	flags := cmd.Flags()
	flags.String("id", "", "Chat ID (required)")

	return cmd
}

func runChatGet(cmd *cobra.Command, args []string) error {
	chatHandler, _, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	res, err := chatHandler.ChatGet(context.Background(), chatID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve chat")
	}

	return controlcli.PrintJSON(res)
}

func cmdChatList() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List chats",
		RunE:  runChatList,
	}

	flags := cmd.Flags()
	flags.String("customer-id", "", "Customer ID to filter (required)")
	flags.Uint64("size", 100, "Number of chats to retrieve")
	flags.String("token", "", "Pagination token")

	return cmd
}

func runChatList(cmd *cobra.Command, args []string) error {
	chatHandler, _, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	customerID, err := controlcli.ResolveUUID(viper.GetString("customer-id"), "Customer ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve customer ID")
	}

	filters := map[chat.Field]any{
		chat.FieldCustomerID: customerID,
	}

	size := viper.GetUint64("size")
	token := viper.GetString("token")

	res, err := chatHandler.ChatList(context.Background(), filters, token, size)
	if err != nil {
		return errors.Wrap(err, "failed to list chats")
	}

	return controlcli.PrintJSON(res)
}

func cmdChatUpdate() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update a chat",
		RunE:  runChatUpdate,
	}

	flags := cmd.Flags()
	flags.String("id", "", "Chat ID (required)")
	flags.String("name", "", "New chat name")
	flags.String("detail", "", "New chat description")

	return cmd
}

func runChatUpdate(cmd *cobra.Command, args []string) error {
	chatHandler, _, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	var name *string
	var detail *string

	if viper.IsSet("name") {
		n := viper.GetString("name")
		name = &n
	}

	if viper.IsSet("detail") {
		d := viper.GetString("detail")
		detail = &d
	}

	res, err := chatHandler.ChatUpdate(context.Background(), chatID, name, detail)
	if err != nil {
		return errors.Wrap(err, "failed to update chat")
	}

	return controlcli.PrintJSON(res)
}

func cmdChatDelete() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete a chat",
		RunE:  runChatDelete,
	}

	flags := cmd.Flags()
	flags.String("id", "", "Chat ID (required)")

	return cmd
}

func runChatDelete(cmd *cobra.Command, args []string) error {
	chatHandler, _, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	res, err := chatHandler.ChatDelete(context.Background(), chatID)
	if err != nil {
		return errors.Wrap(err, "failed to delete chat")
	}

	return controlcli.PrintJSON(res)
}

// ============ Message Commands ============

func cmdMessage() *cobra.Command {
	cmd := &cobra.Command{Use: "message", Short: "Message operations"}
	cmd.AddCommand(cmdMessageCreate())
	cmd.AddCommand(cmdMessageGet())
	cmd.AddCommand(cmdMessageList())
	cmd.AddCommand(cmdMessageDelete())
	return cmd
}

func cmdMessageCreate() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new message",
		RunE:  runMessageCreate,
	}

	flags := cmd.Flags()
	flags.String("chat-id", "", "Chat ID (required)")
	flags.String("parent-id", "", "Parent message ID (optional, for threaded replies)")
	flags.String("owner-type", "", "Owner type (required)")
	flags.String("owner-id", "", "Owner ID (required)")
	flags.String("type", "", "Message type (required)")
	flags.String("text", "", "Message text (required)")

	return cmd
}

func runMessageCreate(cmd *cobra.Command, args []string) error {
	_, messageHandler, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("chat-id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	ownerType := viper.GetString("owner-type")
	if ownerType == "" {
		return fmt.Errorf("owner type is required")
	}

	ownerID, err := controlcli.ResolveUUID(viper.GetString("owner-id"), "Owner ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve owner ID")
	}

	msgType := viper.GetString("type")
	if msgType == "" {
		return fmt.Errorf("message type is required")
	}

	text := viper.GetString("text")
	if text == "" {
		return fmt.Errorf("message text is required")
	}

	var parentID *uuid.UUID
	if viper.IsSet("parent-id") {
		pid, err := controlcli.ResolveUUID(viper.GetString("parent-id"), "Parent ID")
		if err != nil {
			return errors.Wrap(err, "failed to resolve parent ID")
		}
		parentID = &pid
	}

	req := messagehandler.MessageCreateRequest{
		ChatID:    chatID,
		ParentID:  parentID,
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Type:      msgType,
		Text:      text,
		Medias:    []message.Media{},
	}

	res, err := messageHandler.MessageCreate(context.Background(), req)
	if err != nil {
		return errors.Wrap(err, "failed to create message")
	}

	return controlcli.PrintJSON(res)
}

func cmdMessageGet() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Get a message by ID",
		RunE:  runMessageGet,
	}

	flags := cmd.Flags()
	flags.String("id", "", "Message ID (required)")

	return cmd
}

func runMessageGet(cmd *cobra.Command, args []string) error {
	_, messageHandler, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	messageID, err := controlcli.ResolveUUID(viper.GetString("id"), "Message ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve message ID")
	}

	res, err := messageHandler.MessageGet(context.Background(), messageID)
	if err != nil {
		return errors.Wrap(err, "failed to retrieve message")
	}

	return controlcli.PrintJSON(res)
}

func cmdMessageList() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List messages",
		RunE:  runMessageList,
	}

	flags := cmd.Flags()
	flags.String("chat-id", "", "Chat ID to filter (required)")
	flags.Uint64("size", 100, "Number of messages to retrieve")
	flags.String("token", "", "Pagination token")

	return cmd
}

func runMessageList(cmd *cobra.Command, args []string) error {
	_, messageHandler, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("chat-id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	filters := map[message.Field]any{
		message.FieldChatID: chatID,
	}

	size := viper.GetUint64("size")
	token := viper.GetString("token")

	res, err := messageHandler.MessageList(context.Background(), filters, token, size)
	if err != nil {
		return errors.Wrap(err, "failed to list messages")
	}

	return controlcli.PrintJSON(res)
}

func cmdMessageDelete() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Delete a message",
		RunE:  runMessageDelete,
	}

	flags := cmd.Flags()
	flags.String("id", "", "Message ID (required)")

	return cmd
}

func runMessageDelete(cmd *cobra.Command, args []string) error {
	_, messageHandler, _, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	messageID, err := controlcli.ResolveUUID(viper.GetString("id"), "Message ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve message ID")
	}

	res, err := messageHandler.MessageDelete(context.Background(), messageID)
	if err != nil {
		return errors.Wrap(err, "failed to delete message")
	}

	return controlcli.PrintJSON(res)
}

// ============ Participant Commands ============

func cmdParticipant() *cobra.Command {
	cmd := &cobra.Command{Use: "participant", Short: "Participant operations"}
	cmd.AddCommand(cmdParticipantAdd())
	cmd.AddCommand(cmdParticipantList())
	cmd.AddCommand(cmdParticipantRemove())
	return cmd
}

func cmdParticipantAdd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a participant to a chat",
		RunE:  runParticipantAdd,
	}

	flags := cmd.Flags()
	flags.String("chat-id", "", "Chat ID (required)")
	flags.String("owner-type", "", "Owner type (required)")
	flags.String("owner-id", "", "Owner ID (required)")

	return cmd
}

func runParticipantAdd(cmd *cobra.Command, args []string) error {
	_, _, participantHandler, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("chat-id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	ownerType := viper.GetString("owner-type")
	if ownerType == "" {
		return fmt.Errorf("owner type is required")
	}

	ownerID, err := controlcli.ResolveUUID(viper.GetString("owner-id"), "Owner ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve owner ID")
	}

	res, err := participantHandler.ParticipantAdd(context.Background(), chatID, ownerID, ownerType)
	if err != nil {
		return errors.Wrap(err, "failed to add participant")
	}

	return controlcli.PrintJSON(res)
}

func cmdParticipantList() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List participants in a chat",
		RunE:  runParticipantList,
	}

	flags := cmd.Flags()
	flags.String("customer-id", "", "Customer ID (required)")
	flags.String("chat-id", "", "Chat ID (required)")

	return cmd
}

func runParticipantList(cmd *cobra.Command, args []string) error {
	_, _, participantHandler, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	customerID, err := controlcli.ResolveUUID(viper.GetString("customer-id"), "Customer ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve customer ID")
	}

	chatID, err := controlcli.ResolveUUID(viper.GetString("chat-id"), "Chat ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve chat ID")
	}

	res, err := participantHandler.ParticipantList(context.Background(), customerID, chatID)
	if err != nil {
		return errors.Wrap(err, "failed to list participants")
	}

	return controlcli.PrintJSON(res)
}

func cmdParticipantRemove() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Remove a participant from a chat",
		RunE:  runParticipantRemove,
	}

	flags := cmd.Flags()
	flags.String("customer-id", "", "Customer ID (required)")
	flags.String("participant-id", "", "Participant ID (required)")

	return cmd
}

func runParticipantRemove(cmd *cobra.Command, args []string) error {
	_, _, participantHandler, _, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	customerID, err := controlcli.ResolveUUID(viper.GetString("customer-id"), "Customer ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve customer ID")
	}

	participantID, err := controlcli.ResolveUUID(viper.GetString("participant-id"), "Participant ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve participant ID")
	}

	err = participantHandler.ParticipantRemove(context.Background(), customerID, participantID)
	if err != nil {
		return errors.Wrap(err, "failed to remove participant")
	}

	fmt.Println(`{"status": "success", "message": "Participant removed"}`)
	return nil
}

// ============ Reaction Commands ============

func cmdReaction() *cobra.Command {
	cmd := &cobra.Command{Use: "reaction", Short: "Reaction operations"}
	cmd.AddCommand(cmdReactionAdd())
	cmd.AddCommand(cmdReactionRemove())
	return cmd
}

func cmdReactionAdd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a reaction to a message",
		RunE:  runReactionAdd,
	}

	flags := cmd.Flags()
	flags.String("message-id", "", "Message ID (required)")
	flags.String("emoji", "", "Emoji (required)")
	flags.String("owner-type", "", "Owner type (required)")
	flags.String("owner-id", "", "Owner ID (required)")

	return cmd
}

func runReactionAdd(cmd *cobra.Command, args []string) error {
	_, _, _, reactionHandler, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	messageID, err := controlcli.ResolveUUID(viper.GetString("message-id"), "Message ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve message ID")
	}

	emoji := viper.GetString("emoji")
	if emoji == "" {
		return fmt.Errorf("emoji is required")
	}

	ownerType := viper.GetString("owner-type")
	if ownerType == "" {
		return fmt.Errorf("owner type is required")
	}

	ownerID, err := controlcli.ResolveUUID(viper.GetString("owner-id"), "Owner ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve owner ID")
	}

	res, err := reactionHandler.ReactionAdd(context.Background(), messageID, emoji, ownerType, ownerID)
	if err != nil {
		return errors.Wrap(err, "failed to add reaction")
	}

	return controlcli.PrintJSON(res)
}

func cmdReactionRemove() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Remove a reaction from a message",
		RunE:  runReactionRemove,
	}

	flags := cmd.Flags()
	flags.String("message-id", "", "Message ID (required)")
	flags.String("emoji", "", "Emoji (required)")
	flags.String("owner-type", "", "Owner type (required)")
	flags.String("owner-id", "", "Owner ID (required)")

	return cmd
}

func runReactionRemove(cmd *cobra.Command, args []string) error {
	_, _, _, reactionHandler, err := initHandlers()
	if err != nil {
		return errors.Wrap(err, "failed to initialize handlers")
	}

	messageID, err := controlcli.ResolveUUID(viper.GetString("message-id"), "Message ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve message ID")
	}

	emoji := viper.GetString("emoji")
	if emoji == "" {
		return fmt.Errorf("emoji is required")
	}

	ownerType := viper.GetString("owner-type")
	if ownerType == "" {
		return fmt.Errorf("owner type is required")
	}

	ownerID, err := controlcli.ResolveUUID(viper.GetString("owner-id"), "Owner ID")
	if err != nil {
		return errors.Wrap(err, "failed to resolve owner ID")
	}

	res, err := reactionHandler.ReactionRemove(context.Background(), messageID, emoji, ownerType, ownerID)
	if err != nil {
		return errors.Wrap(err, "failed to remove reaction")
	}

	return controlcli.PrintJSON(res)
}

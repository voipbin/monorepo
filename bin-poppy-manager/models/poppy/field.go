package poppy

// Field represents database field names for Poppy
type Field string

const (
	FieldID         Field = "id"
	FieldCustomerID Field = "customer_id"

	FieldName             Field = "name"
	FieldStatus           Field = "status"
	FieldOrganizationName Field = "organization_name"
	FieldAgentDescription Field = "agent_description"

	FieldDomains Field = "domains"

	FieldSessionFlowID Field = "session_flow_id"
	FieldMessageFlowID Field = "message_flow_id"

	FieldDomainStatus  Field = "domain_status"
	FieldTMDomainCheck Field = "tm_domain_check"

	FieldBlockedClientIDs Field = "blocked_client_ids"

	FieldSignInEnabled        Field = "sign_in_enabled"
	FieldSignInEmailEnabled   Field = "sign_in_email_enabled"
	FieldSignInSourceNumber   Field = "sign_in_source_number"
	FieldSignInScopes         Field = "sign_in_scopes"
	FieldSignInDailySendLimit Field = "sign_in_daily_send_limit"

	FieldTMCreate Field = "tm_create"
	FieldTMUpdate Field = "tm_update"
	FieldTMDelete Field = "tm_delete"

	// filter only
	FieldDeleted Field = "deleted"
)

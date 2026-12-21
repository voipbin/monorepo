package poppy

// Field represents database field names for Poppy
type Field string

const (
	FieldID         Field = "id"
	FieldCustomerID Field = "customer_id"

	FieldName             Field = "name"
	FieldSlug             Field = "slug"
	FieldStatus           Field = "status"
	FieldOrganizationName Field = "organization_name"
	FieldAgentDescription Field = "agent_description"

	FieldDomains Field = "domains"

	FieldSessionFlowID Field = "session_flow_id"
	FieldMessageFlowID Field = "message_flow_id"

	FieldDomainStatus  Field = "domain_status"
	FieldTMDomainCheck Field = "tm_domain_check"

	FieldBlockedClientIDs Field = "blocked_client_ids"

	FieldTMCreate Field = "tm_create"
	FieldTMUpdate Field = "tm_update"
	FieldTMDelete Field = "tm_delete"

	// filter only
	FieldDeleted Field = "deleted"
)

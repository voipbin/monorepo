create table webchat_poppies(
  -- identity
  id                    binary(16),
  customer_id           binary(16),

  -- basic info
  name                  varchar(255),
  slug                  varchar(63),
  status                varchar(16),
  organization_name     varchar(255),
  agent_description     varchar(1024),

  domains               json,

  session_flow_id       binary(16),
  message_flow_id       binary(16),

  domain_status         varchar(16),
  tm_domain_check       datetime(6),

  blocked_client_ids    json,

  tm_create             datetime(6),
  tm_update             datetime(6),
  tm_delete             datetime(6),

  primary key(id)
);

create unique index idx_webchat_poppies_slug on webchat_poppies(slug);
create index idx_webchat_poppies_customer_id_tm_create on webchat_poppies(customer_id, tm_create);
create index idx_webchat_poppies_customer_id_tm_delete on webchat_poppies(customer_id, tm_delete);

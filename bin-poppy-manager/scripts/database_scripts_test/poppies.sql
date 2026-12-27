create table poppy_poppies(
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

  sign_in_enabled          tinyint(1),
  sign_in_source_number    varchar(32),
  sign_in_scopes           json,
  sign_in_daily_send_limit int,
  sign_in_email_enabled    tinyint(1) not null default 0,

  tm_create             datetime(6),
  tm_update             datetime(6),
  tm_delete             datetime(6),

  primary key(id)
);

create unique index idx_poppy_poppies_slug on poppy_poppies(slug);
create index idx_poppy_poppies_customer_id_tm_create on poppy_poppies(customer_id, tm_create);
create index idx_poppy_poppies_customer_id_tm_delete on poppy_poppies(customer_id, tm_delete);

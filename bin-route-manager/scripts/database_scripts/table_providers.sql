create table route_providers(
  -- identity
  id          binary(16),

  type      varchar(255),
  hostname  varchar(255),

  tech_prefix   varchar(255),
  tech_postfix  varchar(255),
  tech_headers  json,

  name      varchar(255),
  detail    text,

  metadata  json,

  codecs    varchar(255) NOT NULL DEFAULT '',

  -- health check
  health_status     varchar(64) default 'unknown',
  health_checked_at datetime(6),
  result_code       varchar(32) not null default '',

  -- timestamps
  tm_create datetime(6),  -- create
  tm_update datetime(6),  -- update
  tm_delete datetime(6),  -- delete

  primary key(id)
);

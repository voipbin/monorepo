.. _architecture-data:

Data Architecture
=================

.. note:: **AI Context**

   This page describes VoIPBin's data layer: shared MySQL database (schema organization, common table patterns, schema migrations applied by the owning services), Redis cache (cache-aside reads, refresh on write, key naming, TTLs), and stateless login tokens. Relevant when an AI agent needs to understand database schema conventions, caching strategies, or data consistency models.

VoIPBin uses a shared data layer with MySQL for persistent storage and Redis for caching, locks, and short-lived state. This architecture provides consistency across services while enabling high-performance data access.

Data Layer Overview
-------------------

VoIPBin's data architecture consists of three layers:

.. code::

    Data Architecture:

    +---------------------------------------------------------+
    |                   Application Layer                     |
    |                     (Microservices)                     |
    +--------------------+-------------------+----------------+
                         |                   |
                         |                   |
         +---------------v------+   +--------v-----------+
         |                      |   |                    |
         |   Redis Cache        |   |   MySQL Database   |
         |   (Hot Data)         |   |   (Persistent)     |
         |                      |   |                    |
         |  o Resource records  |   |  o All entities    |
         |  o Locks             |   |  o Relationships   |
         |  o Temporary data    |   |  o Setting history |
         |                      |   |                    |
         +----------------------+   +--------------------+

         Cache-Aside Pattern:
         1. Check cache first
         2. If miss, query database
         3. Store in cache for next time

MySQL Database
--------------

Most services use one shared MySQL database (``bin_manager``). The document search data of ``bin-rag-manager`` and the event history of ``bin-timeline-manager`` are kept in separate data stores, and the Asterisk configuration is kept in its own database (``asterisk``).

**Database Characteristics**

.. code::

    Shared Database Pattern:

    +--------------+  +--------------+  +--------------+
    |   Service A  |  |   Service B  |  |   Service C  |
    |              |  |              |  |              |
    |  call-mgr    |  |  flow-mgr    |  |  agent-mgr   |
    +------+-------+  +------+-------+  +------+-------+
           |                 |                 |
           |   Connection    |                 |
           |   Pooling       |                 |
           +--------+--------+-----------------+
                    |
                    v
         +----------------------------+
         |      MySQL Database        |
         |                            |
         |  +----------------------+  |
         |  |  call_calls          |  |
         |  |  call_confbridges    |  |
         |  |  agent_agents        |  |
         |  |  flow_flows          |  |
         |  |  customer_customers  |  |
         |  |  ... 100+ tables     |  |
         |  +----------------------+  |
         +----------------------------+

* **Shared Database**: Most services connect to the same database
* **Logical Separation**: Each table is owned and written by one service
* **Transactions**: Changes to several rows that belong together are committed together
* **Connection Pooling**: Each service maintains its own pool

**Schema Organization**

Table names start with the prefix of the service that owns them. The main tables by domain:

.. code::

    Table Organization:

    Communication Domain:
    o call_calls                   - Call records
    o call_confbridges             - Audio bridges that join calls
    o conference_conferences       - Conferences
    o message_messages             - SMS and MMS messages
    o talk_messages                - Chat messages
    o email_emails                 - Email records

    Workflow Domain:
    o flow_flows                   - Flow definitions, with their actions
    o flow_activeflows             - Running flows
    o queue_queues                 - Call queues
    o campaign_campaigns           - Campaign definitions

    Management Domain:
    o customer_customers           - Customer accounts, with webhook settings
    o customer_accesskeys          - API access keys
    o agent_agents                 - Agent records
    o billing_accounts             - Billing account balances
    o billing_billings             - Billing records

    Resource Domain:
    o number_numbers               - Phone numbers
    o call_recordings              - Call recordings
    o transcribe_transcribes       - Transcription jobs
    o transcribe_transcripts       - Transcript segments

**Common Table Pattern**

Most resource tables follow a common structure:

.. code::

    Common Table Schema:

    CREATE TABLE <service>_<resources> (
        id              BINARY(16) NOT NULL,        -- UUID
        customer_id     BINARY(16),                 -- Ownership

        -- Resource-specific fields
        name            VARCHAR(255),
        status          VARCHAR(255),
        detail          TEXT,

        -- Timestamps (UTC)
        tm_create       DATETIME(6),                -- Creation time
        tm_update       DATETIME(6),                -- Last update, NULL if never updated
        tm_delete       DATETIME(6),                -- Deletion time, NULL if not deleted

        PRIMARY KEY (id),
        KEY idx_<table>_customer_id (customer_id),
        KEY idx_<table>_create (tm_create)
    );

**Key Design Patterns:**

* **UUID Primary Keys**: Globally unique identifiers, stored as 16 bytes
* **Customer Ownership**: Resources of a customer have a customer_id. Platform tables, such as providers, do not
* **Soft Deletes**: tm_delete is NULL for active records and holds the deletion time for deleted records. Some records, such as chat participants and pins, are removed from the table instead
* **Microsecond Timestamps**: DATETIME(6) for precise ordering
* **Indexes per Table**: Each table has the indexes that its own queries need

**Data Access Patterns**

Services read a single record by ID through the cache. List queries go directly to MySQL:

.. code::

    Data Access Flow:

    Service Handler
         |
         |  1. Validate Input
         v
    +----------------------+
    |  Business Logic      |
    +------+---------------+
           |  2. Check Cache
           v
    +----------------------+
    |  Cache Handler       |
    |  (Redis)             |
    +------+---------------+
           |  Cache Miss
           |  3. Query DB
           v
    +----------------------+
    |  DB Handler          |
    |  (MySQL)             |
    +------+---------------+
           |  4. Store in Cache
           v
    +----------------------+
    |  Return Result       |
    +----------------------+

**Transaction Handling**

VoIPBin uses a transaction when several rows must change together. A write to a single row is one statement and needs no explicit transaction.

.. code::

    Transaction Example (charge for a finished call):

    BEGIN TRANSACTION
        |
        |  1. Lock the billing account and read its balance
        +--> SELECT ... FROM billing_accounts WHERE id = ? FOR UPDATE
        |
        |  2. Lock the billing record and check that it is not charged yet
        +--> SELECT status FROM billing_billings WHERE id = ? FOR UPDATE
        |
        |  3. Deduct from the balance
        +--> UPDATE billing_accounts SET balance_token = ?, balance_credit = ? ...
        |
        |  4. Close the billing record
        +--> UPDATE billing_billings SET status = 'end' ...
        |
        |  If all succeed:
        |    COMMIT
        |  If any fails:
        |    ROLLBACK
        |
    END TRANSACTION

* **Atomic**: All changes are committed together
* **Rollback on Error**: All changes are reverted if any step fails
* **Row Locks**: ``SELECT ... FOR UPDATE`` stops two workers from changing the same row at the same time

**Query Optimization**

VoIPBin keeps queries fast in these ways:

.. code::

    Query Optimization Strategies:

    1. Proper Indexing:
       +------------------------------------------------+
       | KEY idx_call_calls_customer_id                 |
       | ON call_calls (customer_id)                    |
       +------------------------------------------------+

       SELECT ... FROM call_calls
       WHERE customer_id = ? AND tm_delete IS NULL
       -> Uses index, fast lookup

    2. Explicit Columns:
       +------------------------------------------------+
       | SELECT id, status, tm_create, ...              |
       | FROM call_calls WHERE ...                      |
       +------------------------------------------------+
       -> The column list comes from the model, not from SELECT *

    3. Cursor Pagination:
       +------------------------------------------------+
       | SELECT ... FROM call_calls                     |
       | WHERE tm_create < <page_token>                 |
       | ORDER BY tm_create DESC                        |
       | LIMIT <page_size>                              |
       +------------------------------------------------+
       -> No OFFSET, so later pages stay fast

    4. Connection Pooling:
       +------------------------------------------------+
       | Each service instance has its own pool         |
       | A service can set the pool size and lifetime   |
       +------------------------------------------------+
       -> Reuse connections

.. note:: **AI Implementation Hint**

   Each table in the ``bin_manager`` database changes only through a new migration file in the ``migrations/`` directory of the service that owns it; the service applies pending migrations when it starts. Never modify the database schema directly. Most resources use UUID primary keys and soft deletes (``tm_delete`` is ``null`` for active records). List endpoints such as ``GET /calls`` exclude deleted records.

Database Migrations
-------------------

Every application table in the shared ``bin_manager`` database is owned by exactly one service. The owning service keeps its schema as numbered SQL files in its own ``migrations/`` directory and applies the pending files when it starts (golang-migrate). Each service records its progress in its own version table, ``<prefix>_schema_migrations``, so services migrate independently of each other. The Asterisk configuration database (``asterisk``) is the exception: its schema is still managed by Alembic in ``bin-dbscheme-manager``.

.. code::

    Migration Workflow (bin_manager tables):

    Development                 Owning Service Repo           Runtime
         |                            |                           |
         |  1. Schema Change          |                           |
         |     Needed                 |                           |
         v                            |                           |
    +-------------+                   |                           |
    | Add new     |                   |                           |
    | NNNNNN_*    |------------------>|                           |
    | up/down SQL |  migrations/      |                           |
    +-------------+                   |                           |
         |                            |                           |
         |  2. Verify on throwaway    |                           |
         |     databases              |                           |
         v                            |                           |
    +-------------+                   |                           |
    | Code Review |                   |                           |
    | & Approval  |                   |                           |
    +-------------+                   |                           |
         |                            |                           |
         |  3. Merge and Deploy       |                           |
         |                            |  4. Service starts and    |
         |                            |     applies pending files |
         |                            +-------------------------->>
         |                            |                           |
         |                            |  version recorded in      |
         |                            |  <prefix>_schema_migrations
         |                            |                           |

**Migration Best Practices:**

* **Version Control**: All migrations in git, next to the code of the owning service
* **Forward Only**: Never modify a merged migration file; add a new numbered file instead
* **One Change per File**: Each migration file holds a single statement with a matching down file
* **Backward Compatible**: Support gradual rollout (expand first, contract later)
* **Testing**: Verify migrations on throwaway databases before merging

Redis Cache
-----------

Redis provides fast access to frequently used data:

**Cache Architecture**

.. code::

    Redis Cache Pattern:

    Application Request
         |
         |  1. Generate Cache Key
         |     key = "call:123"
         v
    +--------------------+
    |  Check Redis       |
    |  GET call:123      |
    +----+---------------+
         |
         +- Cache Hit --------+
         |                    |
         |                    v
         |              +----------------+
         |              | Return Cached  |
         |              | Data (fast)    |
         |              +----------------+
         |
         +- Cache Miss -------+
         |                    |
         |                    v
         |              +----------------+
         |              | Query MySQL    |
         |              +----+-----------+
         |                   |
         |                   v
         |              +----------------+
         |              | Store in Redis |
         |              | SET call:123   |
         |              | EX 86400 (24h) |
         |              +----+-----------+
         |                   |
         |                   v
         |              +----------------+
         |              | Return Data    |
         |              +----------------+

**Cache Key Patterns**

VoIPBin uses structured cache keys:

.. code::

    Key Naming Convention:
    <resource>:<id>
    <service>:<resource>:<id>
    <service>:<resource>:<field>:<value>

    Examples:
    o call:<call_id>                          -> Full call record
    o flow:<flow_id>                          -> Flow definition
    o customer:<customer_id>                  -> Customer record
    o queue:queue:<queue_id>                  -> Queue record
    o ai:aicall:reference_id:<reference_id>   -> AI call found by its reference

    Advantages:
    o Predictable keys
    o Easy to refresh or delete
    o A record can also be found by a second field

**Data Structures**

VoIPBin uses these Redis data structures:

.. code::

    Redis Data Structures:

    1. String (JSON Record):
       SET call:<call_id> '{"id": "...", "status": "progressing", ...}' EX 86400
       GET call:<call_id>
       -> the whole record as JSON

    2. String (Lock):
       SET <lock_key> <value> NX EX <seconds>
       -> only one worker gets the lock

    3. Hash, List, Set (Short-Lived State):
       HSET, RPUSH, SADD with EXPIRE
       -> state shared by the instances of a service, for example
          the ringing state of an app call or the recent lines
          of a live AI conversation

**Cache Expiration**

Cached records have a Time-To-Live (TTL):

.. code::

    TTL Strategy:

    Data Type                 TTL                 Reason
    --------------------------------------------------------------------
    Resource records          24 hours            Refreshed on every write
    Outbound call settings    30 minutes          Rarely changes
    SIP endpoint lookups      3 minutes           Can change outside the service
    Email verification token  24 hours            Security
    Password reset token      1 hour              Security
    Locks                     Seconds to minutes  Released even if a worker stops

    Set TTL:
    SET key value EX 86400   # 24 hours
    EXPIRE key 86400         # Set TTL on existing key

**Cache Invalidation**

VoIPBin refreshes the cached record on updates instead of deleting it:

.. code::

    Cache Refresh Flow:

    Update Request
         |
         |  1. Update Database
         v
    +--------------------------+
    |  UPDATE call_calls       |
    |  SET status = 'hangup'   |
    |  WHERE id = <call_id>    |
    +----+---------------------+
         |
         |  2. Read the New Row
         v
    +--------------------------+
    |  SELECT ...              |
    |  FROM call_calls         |
    +----+---------------------+
         |
         |  3. Refresh Cache
         v
    +--------------------------+
    |  SET call:<call_id>      |
    |  EX 86400                |
    +----+---------------------+
         |
         |  4. Return Success
         v
    +--------------------------+
    |  Response to Client      |
    +--------------------------+

    Next Read:
    o Cache hit with the new data

    If the refresh fails, the write still succeeds.

**Cache Patterns**

.. code::

    Cache Patterns in VoIPBin:

    1. Read (Cache-Aside):
       Service checks cache -> Cache miss -> Query DB -> Store in cache

    2. Write (Refresh After Write):
       Service writes to DB -> Reads the new row -> Stores it in cache

Session Management
------------------

VoIPBin does not keep login sessions in Redis. A login returns a signed token (JWT) that carries the identity, so any API Gateway instance can check it without a session lookup.

**Token Structure**

.. code::

    Claims of a login token:

    +--------------------------------------------------+
    | type    : agent                                  |
    | agent   : agent record (id, customer_id,         |
    |           permission, ...)                       |
    | expire  : expiration time, 7 days after login    |
    +--------------------------------------------------+

**Token Lifecycle**

.. code::

    Token Flow:

    1. Login (POST /auth/login):
       +--------------------------------------------+
       | Check username and password                |
       | Check the customer account status          |
       | Sign a JWT that is valid for 7 days        |
       | Return it in the body and in a cookie      |
       +--------------------------------------------+

    2. Request:
       +--------------------------------------------+
       | Read the token from the request            |
       | Verify the signature and the expiration    |
       | Check the customer account status          |
       | Check the permission for the resource      |
       +--------------------------------------------+

    3. Expiration:
       +--------------------------------------------+
       | The API returns 401                        |
       | Log in again to get a new token            |
       +--------------------------------------------+

Data Consistency
----------------

VoIPBin ensures consistency across data layers:

**Consistency Model**

.. code::

    Consistency Strategy:

    Strong Consistency:        Eventual Consistency:
    +--------------+           +--------------+
    |   MySQL      |           |   Redis      |
    |  (Source of  |           |  (May be     |
    |   Truth)     |           |   stale)     |
    +------+-------+           +------+-------+
           |                          |
           |  Always consistent       |  May lag behind
           |  ACID transactions       |  Best effort
           |                          |
           +----------+---------------+
                      |
                Database is authoritative

**Write Path**

.. code::

    Write Flow (Strong Consistency):

    1. Write Request
       |
       v
    2. Update Database First
       +- INSERT or UPDATE one row, or
       +- a transaction for several rows
       |
       v
    3. Refresh Cache
       +- Read the new row
       +- SET cache_key value EX ttl
       |
       v
    4. Publish Event
       +- Notify subscribers
       |
       v
    5. Return Success

    The database is updated before the cache,
    so the cache never holds data that was not written.

**Read Path**

.. code::

    Read Flow (Eventual Consistency Acceptable):

    1. Read Request
       |
       v
    2. Check Cache
       +- Cache Hit -> Return (may be slightly stale)
       +- Cache Miss -> Continue
       |
       v
    3. Query Database
       +- SELECT * FROM table WHERE ...
       |
       v
    4. Store in Cache
       +- SET cache_key value EX ttl
       |
       v
    5. Return Result

Best Practices
--------------

**Database:**

* Change the schema only with a new migration file of the owning service
* Write only to the tables that your service owns, and use RPC to change data of another service
* Filter by indexed columns
* List the columns you need instead of ``SELECT *``
* Use a transaction when several rows must change together
* Use parameterized queries (prevent SQL injection)

**Cache:**

* Set a TTL on every cached record
* Refresh the cache after the database write, never before
* Use structured keys
* Read from MySQL when the cache misses or fails

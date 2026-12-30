# LINE webhook address: make it configurable

## Analysis

- `pkg/linehandler/setup.go` registers `https://hook.voipbin.net/v1.0/conversation/accounts/<account_id>` at LINE. The address is a constant; there is no setting.
- `Setup` runs on every LINE account create and update (`pkg/accounthandler`). `cmd/conversation-manager` and `cmd/conversation-control` both build the handler, so both register this address.
- A self-hosted installation therefore registers the VoIPBin Cloud address, and its LINE messages do not reach it.
- Reproduced at the base of this change: with `HOOK_PUBLIC_BASE_URL` set, a fake LINE server still received the Cloud address.
- LINE is the only channel whose address the service registers. WhatsApp and KakaoTalk addresses are registered by the customer at the provider.
- The receive path does not depend on the host: the hook manager forwards path and query only.
- Making the address configurable is one of two parts of a self-hosted fix. The other (a public hook path in the installation, setting this variable there, and newer images there) is outside this service and this change.

## Design

### Setting

`HOOK_PUBLIC_BASE_URL` (flag `hook_public_base_url`), default empty. `internal/config` only reads it.

### Rules (`pkg/linehandler`)

| Value | Result |
|---|---|
| unset or empty | `https://hook.voipbin.net` (the address registered today, unchanged) |
| `https://<host>[:port]`, with any number of trailing `/` | the value without the trailing `/` |
| anything else: scheme other than `https`, no host, a path, a query, a fragment, user information, unparsable | unusable |

The host check uses the host name, so `https://:443` is unusable. A bare `?` or `#` (empty query or fragment) is unusable too; the parsed URL drops an empty fragment, so `#` is checked on the value itself.

The registered address is `<base>/v1.0/conversation/accounts/<account_id>`.

An unusable value does not stop the service and never falls back to the Cloud address:

- the handler logs an error when it is built, so both binaries report it at start;
- `Setup` returns an error before it creates a LINE client or calls LINE. A create fails without storing the account. An update is stored and then answered with the error, as for any other setup failure.
- `Teardown`, sending, receiving, WhatsApp, KakaoTalk and SMS do not change.

The log and the error name the rule that failed and never print the value, because a value with user information can hold a password. The parse error of `net/url` quotes its input, so it is replaced by a fixed text, not wrapped.

An empty port (`https://<host>:`) is unusable. The port is otherwise not validated beyond what URL parsing does; a wrong port shows up as the error of the LINE call.

### Interface

`NewLineHandler(requestHandler, locker, hookPublicBaseURL, clientOptions...)`. Both binaries pass `config.Get().HookPublicBaseURL`. `conversation-manager` passes it from the `cfg` of `run`.

### Start log

- usable: info `Using the LINE webhook base URL. base_url: <base>`
- unusable: error `Invalid HOOK_PUBLIC_BASE_URL. LINE webhook registration fails until it is fixed. err: <rule>`

`conversation-control` builds the handler only for commands that need it (`migrate` does not).

## Out of scope

- The production compose file. The default keeps the current behaviour.
- Re-registering existing accounts. Saving an account registers it again.
- The RST documentation, which describes the Cloud address.

## Implementation plan

1. `internal/config/config.go`: field `HookPublicBaseURL`, flag, env binding, load.
2. `pkg/linehandler/webhook.go` (new): default constant and `parseHookBaseURL(value) (string, error)`.
3. `pkg/linehandler/main.go`: new parameter, fields `hookBaseURL` and `hookBaseURLErr`, start log.
4. `pkg/linehandler/setup.go`: return `hookBaseURLErr` first; build the address from `hookBaseURL`.
5. `cmd/conversation-manager/main.go`, `cmd/conversation-control/main.go`: pass the setting. Update the other `NewLineHandler` callers (tests) with `""`.
6. `docs/operations.md`: configuration table row; a section on the setting (rules, the two log lines, existing accounts keep the old address until they are saved again); the signature table line that quotes the Cloud address. The section also says: with an unusable value every LINE account update answers with an error after it is stored, and no `account_updated` event is published; `conversation-control` needs the same value as the service; without the setting nothing fails, and the start log shows the Cloud address.

## Verification

- Fake LINE server, exact request body: unset and empty give the Cloud address; a set value gives its address; a trailing `/` gives no `//`. The set value cases fail at the base.
- Each unusable form, including `https://:443`, `https://host?` and `https://host#`: `Setup` returns an error, the fake server receives no request, the error and the log do not contain the value, including a value that both holds user information and does not parse (`https://user:<password>@host:abc`).
- Config: the env variable and the flag reach `Config`; unset gives empty.
- Both binaries: the value from the config reaches the registered address or the start log.
- Accepted forms include a port and more than one trailing `/`.
- With an unusable value `Teardown` still calls LINE.
- Start log: the two lines.
- The tests of the two binaries use a value other than the default, so that a binary that does not pass the setting fails.
- `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run`, then `scripts/check-*.sh` and `python3 scripts/go-coverage.py`.

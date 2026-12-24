# bin-poppy-manager Architecture

## Role

Storage and rules of the Personal Agent Protocol ("Poppy"): the configurations, the public documents, the domain check,
the issuer signing keys and the sign-in items. The service was split out of bin-webchat-manager (VOIP-1831,
[design](../../docs/plans/2026-12-24-poppy-manager-split-design.md)). Until the callers have moved and the tables are
copied, both services hold this code and work on the same data: change Poppy behavior in both, or not at all.

The public HTTP routes, the sign-in pages and the session checks are in bin-api-manager; the conversations are in
bin-conversation-manager.

## Request routing

`pkg/listenhandler` consumes the queue `bin-manager.poppy-manager.request`. The routes are listed in
[domain.md](domain.md).

## Periodic jobs

| Job | Interval | Code |
|---|---|---|
| Domain check of the active configurations that are due | 5 minutes | `poppyhandler.DomainCheckRun` |
| Removal of ended sign-in items and superseded keys | 10 minutes | `signinhandler.CleanupRun` |

Both run in every replica and are idempotent. At the start the service also checks once that every stored signing key
can be used (`keyhandler.Check`) and logs the counts.

## Events

The service subscribes to no events and publishes none.

# cachehandler mapMutex concurrent access fix

## Problem
`cachehandler.handler.mapMutex` (`map[string]*redsync.Mutex`) is written by `ActiveflowGetWithLock` and read and deleted by `ActiveflowReleaseLock` from concurrent request goroutines with no protection. Go aborts the process with `fatal error: concurrent map writes` or `concurrent map read and map write`. The redis lock only serializes callers of the same activeflow id, not the map access.

A second defect: `ActiveflowReleaseLock` removed the entry with `defer` after the redis unlock. A new holder of the same id could store its entry in between and have it removed by the previous release, so its own release failed with `no mutex` and the redis lock stayed until expiry.

## Decision
Guard the map with a value-type `sync.Mutex` (`mapMutexLock`). It is held only around the map access and never while calling redis, and it is not nested with any other lock.

`ActiveflowReleaseLock` takes the entry out of the map under the guard first, then calls the redis unlock outside it. The entry is removed even when the unlock fails.

## Unchanged contract
- `CacheHandler` interface, dbhandler, activeflowhandler and mocks are not touched.
- A release without a held lock returns the error `no mutex`.
- A redis lock that expired before the release makes the unlock fail, and the entry is dropped.

## Out of scope
- Redis lock TTL expiry while a holder is still working (a late release can drop a newer holder's entry; no crash).

## Verification
- `Test_ActiveflowLock_concurrentDifferentIDs` fails on the old code with the fatal error, and with `-race` as a data race.
- `Test_ActiveflowLock_concurrentSameID` fails on the old code only with `-race` (data race). It is skipped with `-short`. It covers the map access and the leftover entries, and does not reliably reproduce the same-id handoff ordering.
- Both pass with `-race` after the change.
- Existing release, contention, not-cached and expired-lock tests keep passing.

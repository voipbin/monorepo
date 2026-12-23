# Public route for the Poppy documents

## 1. Goal

A domain owner can let a proxy on the domain fetch the two documents, `/.well-known/poppy.json` and
`/.well-known/oauth-protected-resource`, from VoIPBin. A saved setting is then served without
publishing the documents again. Today the documents are only available from the authenticated
management API, so every change needs a download and a new publication.

## 2. Contract

`GET https://<api host>/poppies/{poppy id}/domains/{domain}/documents/{name}`, no credentials, no
`/v1.0` prefix. `name` is `poppy.json` or `oauth-protected-resource`.

| Case | Answer |
|---|---|
| Active, not deleted Poppy, listed domain, known `name`, usable issuer | `200`, the same bytes and `Content-Type` as the management route, no `Content-Disposition` |
| Unknown id; an id that is not a lowercase canonical UUID, or the nil UUID (a slug included); inactive or deleted Poppy; domain that is not listed, empty or longer than 253 characters; unknown `name`; unusable issuer | `404 RESOURCE_NOT_FOUND`, one answer for all cases |
| Database or RPC failure | `5xx` |
| Over the rate limit | `429` (existing middleware) |

Both `200` and `404` carry `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.

The answer does not depend on the domain check (`unverified`, `failed` and stale results are served),
because a domain can only pass the check once it serves these documents.

An empty domain or id segment (`/domains//documents/...`) reaches the route and gets this `404`.
Requests that do not reach the route read no data and tell nothing about a Poppy: another method or
an encoded slash in the domain is answered like any other unknown path, and a trailing slash is
redirected to the path without it, as on every route of the router. The headers above are not part
of those answers.

## 3. Decisions

1. **The path carries the Poppy id, not the slug.** The existing public routes answer one `404` for a
   slug that is not served. A slug-keyed document route would show the name, description and
   permissions of an unverified Poppy to anyone who guesses the slug. The id can not be guessed. It
   is an identifier, not a secret: whoever knows it can read the documents, which are meant to be
   published and hold no secret.
2. **A separate RPC without a customer id.** `GET /v1/poppies/<id>/public-documents` with
   `{domain}`. The `documents` RPC keeps requiring the customer id.
3. **A database read that does not use the cache.** New `PoppyGetActiveByID` (id, `status` active,
   not deleted), the counterpart of `PoppyGetActiveBySlug`. The cached lookups are not used: the
   fresh lookup writes the row back to the cache, which anonymous traffic should not do.
4. **The same document builder** as the management route (`documents()`), so the bytes are equal.
   The domain is normalized the same way (an upper case domain is accepted, the documents name it in
   lowercase).
5. **The RPC does not use the request context** (`context.WithoutCancel`), like the conversation
   routes. The RPC timeout still applies.
6. **The router parameter is named `:slug`** although it holds the id: gin allows one parameter name
   per position, and the other routes under `/poppies/` use `:slug`.
7. **An own rate limit tier `poppy_documents`**, `RATE_LIMIT_POPPY_DOCUMENTS_RPS` and
   `RATE_LIMIT_POPPY_DOCUMENTS_BURST`, default 30 requests per second with a burst of 60. It shares
   no budget with the token and key routes. The default is higher than the issuer tier because one
   proxy address carries the requests of every client of its domain, the domain check included. The
   read is one primary key lookup.
8. **Not in OpenAPI**, like the other public routes at the root.
9. **No caching** in the API, so a saved setting is what the next request gets.

## 4. Data flow

```
client -> domain proxy -> api-manager (rate limit, path checks)
       -> RPC webchat-manager: PoppyGetActiveByID, issuer, domain, documents()
       <- {domain, poppy_json, oauth_protected_resource}
       <- the one document named in the path
```

webchat-manager answers "not found" for every refusal (no row, unusable issuer, domain not listed
or malformed) and `500` for a database or encoding error. api-manager turns "not found" into its own
`404`, so no reason of the service reaches the client.

## 5. Affected parts

- bin-webchat-manager: `dbhandler` (new lookup), `poppyhandler` (new method), `listenhandler`
  (request type, route), `docs/domain.md`.
- bin-common-handler: `requesthandler` method `WebchatV1PoppyPublicDocuments` and its mock.
- bin-api-manager: `servicehandler` method, public route, rate limit settings, `docs/routing.md`,
  `docs/architecture.md`, `docs/operations.md`, user documentation.
- No database change, no new event, no OpenAPI change.

## 6. Rollout

The change adds a route and an RPC. While services are replaced, a new api-manager that reaches an
old webchat-manager gets "not found" and answers `404` for a moment. Nothing uses the route before a
domain is configured to proxy it, so no order of the two deployments is needed.

## 7. User documentation

`poppy_publishing` describes the proxy way next to the download way, with one nginx example:

- `Host` and SNI are the API host, and the certificate is verified.
- The headers and the body of the visitor's request are not passed on (`proxy_pass_request_headers`
  and `proxy_pass_request_body` off, and an empty `Content-Length`, which nginx otherwise sends for
  the dropped body): the route needs none of them.
- `proxy_method GET`, because the route answers `GET` only. This removes `Cookie` and
  `Authorization`, and `CF-Connecting-IP` and `X-Forwarded-For`, which a CDN in front of an API host
  can refuse on a request that already carries them.
- A per-visitor `limit_req`: all visitors of the domain reach VoIPBin from the proxy's address and
  share one budget, which the domain check needs too.

The text says that a redirect does not pass the domain check, that a saved setting is public at
once, and that a change of the domains, the effective organization name (the name, when no
organization name is set) or the agent description makes the
domain status `unverified` until the next domain check, which the periodic job runs (the management
API has no call for it).

Also updated in `poppy_publishing`: the AI context at the top, the public route table, the rate limit
section (the new tier), the implementation hint, and the statement that every public route answers
`404` before verification. `poppy_signin` no longer says that a proxied domain has to publish again,
and `poppy_overview` no longer says that the management API publishes nothing. The sentences of
`poppy_overview` and `poppy_publishing` that say to download and publish again after a change say
that this is not needed for a proxied domain.

## 8. Verification

- Unit tests for each `404` case, comparing the answers with each other, and a slug shaped like a UUID.
- `unverified`, `failed` and stale configurations are served; the tests of the public state keep
  passing unchanged.
- The body and `Content-Type` equal those of the management route for the same documents.
- A request on the route does not use the `poppy_public` budget.
- A database or RPC failure is a `5xx`, not a `404`.
- Empty segments get the `404` with the headers; a trailing slash is redirected.
- A test that registers all public route groups on one engine (no router panic).
- `go test`, `golangci-lint` in the three changed services; repository check scripts; documentation build.

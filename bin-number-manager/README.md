# number-manager
Number-manager for telephone numbers management.

# test numbers
* +821100000001: test talk
* +821100000002: test conference
* +821100000003: test transcribe

# telnyx
account: <provider-account>
* +15734531118
* +14703298699

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-number-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.

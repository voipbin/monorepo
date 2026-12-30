# timeline-manager

<!-- Updated dependencies: 2026-03-15 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-timeline-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.

# bin-email-manager
The bin-email-manager is responsible for managing email delivery within the VoIPBin platform. It integrates with various email providers and ensures reliable email communication for VoIPBin services.

## Features
* Send emails via supported providers.
* Handle webhook events for delivery status updates.
* Seamless integration with VoIPBin flows for automated email actions.

## Webhook Configuration
The bin-email-manager supports webhook event reception to track email delivery status and related events.

## Supported Providers

* Mailgun (primary)
* SendGrid (fallback)

Configure the provider webhooks to point to the following endpoints:

```Mailgun: https://hook.voipbin.net/v1.0/emails/mailgun```

```Sendgrid: https://hook.voipbin.net/v1.0/emails/sendgrid```

For Mailgun, register the URL for the accepted, delivered, temporary failure, permanent failure, opened, clicked, unsubscribed and complained events. Opened and clicked events need open and click tracking enabled on the Mailgun domain.

<!-- Updated dependencies: 2026-02-20 -->

# Deploy

The service runs as a Docker Compose stack that Komodo deploys
(`komodo/docker-compose.yml`). The pipeline has no approval step (test -> build
on every branch push, test -> build -> deploy on main only).
`bin-email-manager-deploy` deploys the stack with
`.circleci/scripts/komodo-api-deploy.sh`.

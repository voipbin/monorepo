.. _self-hosting-main:

.. _installation-main:

************
Installation
************

.. note:: **AI Context**

   This page is a short overview of how to self-host the full VoIPBin
   platform on your own server with Docker Compose. The complete and
   authoritative guide is the installer's README at
   https://github.com/voipbin/voipbin/blob/main/install/README.md (the
   ``install/`` directory of https://github.com/voipbin/voipbin). Use that
   file for every detail: exact flags, external mode DNS records, Komodo,
   PSTN carrier setup, provider keys, upgrades, backup and restore, and
   troubleshooting. This page is for operators running their own VoIPBin
   instance, not for customers of the hosted service at https://voipbin.net.

VoIPBin is an opensource CPaaS platform. The installer brings up the full
stack on a single Linux host with Docker Compose: the API, the backend
services, the SIP and media servers (Kamailio, RTPEngine, Asterisk), the
databases and message bus, and the three web apps (Admin Console, Talk,
and Meet).

This page summarizes the requirements, the install command, the two
install modes, and the first login. For everything else, read the
`full installation guide <https://github.com/voipbin/voipbin/blob/main/install/README.md>`_.

Requirements
============

- Linux on x86_64 with systemd for the guided install.
- Docker Engine with Docker Compose v2 (version 2.24.4 or newer for the
  guided install).
- A multi-core machine with a few GB of free memory, and 15 GiB or more of
  free disk (3 GiB is the hard minimum).
- ``curl``, ``openssl``, ``jq``, ``python3`` with PyYAML (package
  ``python3-yaml``), and ``ss`` (iproute2) on the host.
- Internal mode uses mkcert certificates. The host setup installs mkcert
  with apt if it is missing; on a distribution without apt, install mkcert
  first.
- External mode only: a directly routable host (on-prem server, corporate
  LAN, or a cloud environment with multiple routable IPs) with separate IP
  addresses for the host, Kamailio, and RTPEngine. A single-public-IP cloud
  VM behind NAT is not supported yet.

Some features need your own provider credentials. For example, file
storage, recordings and knowledge bases need a Google Cloud project, a
service account key file and your own storage buckets:
``GCP_BUCKET_NAME_MEDIA`` (recordings and stored files; the default is a
placeholder) and ``GCP_BUCKET_NAME_TMP`` (file uploads and ZIP downloads of
recordings; empty by default). Recording uploads need the first one, file
uploads need both. Text-to-speech playback and transcription need a valid
Google Cloud service account key file, even if you use another provider
such as AWS for speech. Voice AI agents do not need this file when they
use Deepgram for speech-to-text and ElevenLabs or Cartesia for
text-to-speech. The full guide lists every provider key and how to apply
it.

Install
=======

.. code-block:: bash

    git clone https://github.com/voipbin/voipbin.git
    cd voipbin/install
    sudo ./voipbin install

The guided install checks the host, generates the configuration and
certificates, sets up Komodo as the deployment control plane, prepares the
host, starts the services, verifies them, and creates the first admin
account. It ends with the Admin Console URL, the admin email, and a random
password that is shown once.

The installer also offers a step-by-step script flow (``init.sh``,
``setup-host.sh``, ``start.sh``, ``check-install.sh``) that runs Docker
Compose directly, without Komodo. By default that flow creates no user
account; create the first admin on the server with
``read -rs VOIPBIN_ADMIN_PASSWORD && export VOIPBIN_ADMIN_PASSWORD`` (in bash; type
the password, nothing is echoed) and then
``./scripts/create-admin.sh --email <email>`` (the password is read from the
environment only). The full guide describes
both flows.

Install modes
=============

- **Internal mode** (default): the local test domain ``voipbin.test``,
  automatic DNS, and certificates from a local certificate authority. The
  install is reachable from the server and your LAN. Use it for
  development, demos, and evaluation.
- **External mode**: your real domain, DNS records you create at your DNS
  provider, and a TLS certificate you bring. Use it for a production or
  shared install. The full guide lists the required DNS records and the
  certificate steps.

Choose the mode and domain at install time. The domain is stored in
database state, so changing it later needs the reset or reinit steps in the
full guide.

First login and API access
==========================

Sign in to the Admin Console with the admin email and password that the
guided install printed. If you used the script flow, create that admin
account first with ``scripts/create-admin.sh`` as described in Install.
In internal mode the Admin Console is at
``http://admin.voipbin.test:3003``, Talk at ``http://talk.voipbin.test:3005``,
Meet at ``http://meet.voipbin.test:3004``, and the API at
``https://api.voipbin.test:8443``.

To call the API, use your own API host and port in place of
``api.voipbin.net``: log in with ``POST /auth/login`` on your API host to get
a token, then follow :ref:`Authentication <quickstart-authentication>` for
tokens and access keys. REST (``https://``) and WebSocket (``wss://``) URLs
both use the same API host and port.

**TLS trust.** In internal mode the local certificate authority is trusted
only on the server. To use the install from another machine, map the
``*.voipbin.test`` names to the server and accept the API certificate at
``https://api.voipbin.test:8443`` once. If a first request fails with a
certificate error, fix certificate trust before you troubleshoot
authentication. The full guide's networking, DNS, and SSL certificate
sections describe each step.

Operations
==========

After the install, ``sudo ./voipbin`` is the interactive CLI for day-to-day
operations: service status and logs, restarts, updates, and backup and
restore. The full installation guide covers these together with Komodo,
external mode, connecting a PSTN carrier, provider keys, upgrades, known
limitations, and troubleshooting.

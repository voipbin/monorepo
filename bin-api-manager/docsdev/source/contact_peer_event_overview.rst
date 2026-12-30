.. _contact-peer-event-overview:

Peer Events Overview
=====================

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free (read-only query against an existing log)
   * **Async:** No. ``GET /contact_peer_events`` is synchronous and returns results immediately.

VoIPBin's Peer Events API returns the raw, unfiltered log of peer/local address activity recorded by the platform. As of the Contact Interactions retirement (see below), :ref:`GET /contact_interactions <contact-overview>` now returns this **same raw, unfiltered** log via a legacy-compatible path — it no longer applies identity resolution or CRM eligibility filtering. Both endpoints may include rows for internal-resource peer types (agent extensions, AI participants, conference legs, SIP trunks); applications must filter or label these rows themselves before customer-facing display.

Use ``GET /contact_peer_events`` for new integrations. ``GET /contact_interactions`` is kept only for backward compatibility with existing callers and additionally accepts an ``address_id`` filter that ``contact_peer_events`` does not support; with ``contact_id`` it also searches the ``web_session`` addresses of the contact, which ``contact_peer_events`` does not.

With the Peer Events API you can:

- Search all recorded activity for a single ``peer_type`` + ``peer_target`` pair (e.g. a specific phone number)
- Search all recorded activity across the ``tel`` and ``email`` addresses of a contact
- Page through results using a cursor-based ``next_page_token``


How Peer Events Relates To Contact Interactions
-------------------------------------------------

::

    +-----------------------------------------------------------------------+
    |         Same Raw Data, Two Paths (one legacy, one current)            |
    +-----------------------------------------------------------------------+

    GET /contact_interactions (legacy)           GET /contact_peer_events (current)
    +--------------------------+                  +--------------------------+
    | Raw, unfiltered          |                  | Raw, unfiltered          |
    | Includes internal noise  |                  | Includes internal noise |
    | (agent/ai/conference)    |                  | (agent/ai/conference)   |
    | + supports address_id    |                  |                          |
    +--------------------------+                  +--------------------------+
              |                                             |
              v                                             v
        Kept for existing callers                   Recommended for new
        of the legacy endpoint                       integrations

Both endpoints return the identical unfiltered response shape and can be filtered by ``contact_id`` or by a single ``peer_type`` + ``peer_target`` pair; ``contact_interactions`` additionally accepts ``address_id``. Neither endpoint performs identity resolution or CRM eligibility filtering — that legacy behavior was retired.

.. note:: **AI Implementation Hint**

   Prefer ``GET /contact_peer_events`` for new integrations. ``GET /contact_interactions`` remains available for existing callers but returns the same raw data — it is not a filtered/curated alternative.


Agent console equivalents
---------------------------
Agent-facing consoles use ``GET /service_agents/contact_interactions`` and ``GET /service_agents/contact_peer_events`` instead of the top-level paths documented on this page -- see :ref:`Agent Console <service_agent-overview>` for the authentication model shared by all ``/service_agents/*`` endpoints. The response shape is identical (:ref:`TimelineManagerPeerEventListResponse <contact-peer-event-struct>`), and so are the filter rules:

- ``GET /service_agents/contact_interactions`` requires exactly one of ``peer_type``+``peer_target``, ``contact_id`` or ``address_id``, matching the top-level ``GET /contact_interactions``. A request with no filter or more than one returns ``400`` (``INVALID_FILTER``). There is no ``since`` parameter.
- ``GET /service_agents/contact_peer_events`` requires exactly one of ``contact_id`` or ``peer_type``+``peer_target``, matching the top-level ``GET /contact_peer_events`` behavior.


Filtering
---------

Exactly one filter is required per request:

**By Contact**

::

    GET https://api.voipbin.net/v1.0/contact_peer_events?contact_id=<contact_id>

Resolves the ``tel`` and ``email`` addresses of the contact and returns activity matching any of them.

**By Peer Address**

::

    GET https://api.voipbin.net/v1.0/contact_peer_events?peer_type=tel&peer_target=%2B155****4567

Returns activity for a single address directly, without needing a resolved contact record. Useful for ad-hoc lookups of a specific phone number or email address.

.. note:: **AI Implementation Hint**

   As with Contact lookups, URL-encode ``+`` as ``%2B`` in ``peer_target`` when the type is ``tel``.

.. note:: **Request vs. Response Shape**

   The filter query parameters (``peer_type`` / ``peer_target``) are two flat strings, but each returned row's ``peer`` and ``local`` fields are full Address objects (``type``/``target``/``target_name``/``name``/``detail``) — the platform's standard cross-service address shape, distinct from :ref:`Contact's Address <contact-struct-contact-address>` structure. This is intentional: the query-string filter stays simple (matching how you already search Contact Interactions), while the response gives you the complete address record for display. See :ref:`Structures <contact-peer-event-struct-peerevent>` for the full response field list.


Internal-Resource Noise
------------------------

Because this endpoint applies no filtering, ``peer_type`` may be a value your application does not otherwise expect from customer-facing endpoints, such as:

+------------+------------------------------------------------------------------+
| peer_type  | Description                                                      |
+------------+------------------------------------------------------------------+
| tel        | A phone number (customer-facing, same as Contact Interactions)   |
+------------+------------------------------------------------------------------+
| email      | An email address (customer-facing, same as Contact Interactions) |
+------------+------------------------------------------------------------------+
| agent      | An internal agent extension leg                                  |
+------------+------------------------------------------------------------------+
| ai         | An AI participant leg                                            |
+------------+------------------------------------------------------------------+
| conference | A conference bridge leg                                          |
+------------+------------------------------------------------------------------+
| sip        | A raw SIP trunk leg                                              |
+------------+------------------------------------------------------------------+

Applications displaying this data to end users are responsible for filtering or clearly labeling non-customer-facing rows themselves. This applies identically whether you call ``GET /contact_peer_events`` or the legacy ``GET /contact_interactions``.


Pagination
----------

Results are paginated with a cursor token, newest first.

::

    GET https://api.voipbin.net/v1.0/contact_peer_events?peer_type=tel&peer_target=%2B155****4567&page_size=50
         |
         v
    { "result": [...], "next_page_token": "2026-01-15T10:30:00.123000Z" }
         |
         v
    GET https://api.voipbin.net/v1.0/contact_peer_events?peer_type=tel&peer_target=%2B155****4567&page_size=50&page_token=2026-01-15T10:30:00.123000Z


Troubleshooting
----------------

* **400 Bad Request when filtering:**
    * **Cause:** Zero filters, or more than one filter (``contact_id`` together with ``peer_type``/``peer_target``), were provided.
    * **Fix:** Provide exactly one of ``contact_id`` or ``peer_type``+``peer_target``.

* **Unexpected agent/ai/conference rows in results:**
    * **Cause:** This is expected behavior — both Peer Events and (as of the Contact Interactions retirement) legacy Contact Interactions return raw, unfiltered activity by design.
    * **Fix:** Filter ``peer_type`` client-side; neither endpoint offers server-side CRM filtering anymore.

* **Empty result for a contact with known activity:**
    * **Cause:** The contact has no ``tel`` or ``email`` address, so there was nothing to search. ``GET /contact_interactions`` returns ``400`` (``CONTACT_HAS_NO_ADDRESSES``) instead when the contact has no address at all.
    * **Fix:** Verify the contact has addresses via ``GET /contacts/{id}``.


Related Documentation
----------------------

- :ref:`Contact Overview <contact-overview>` - Contact records and their registered addresses

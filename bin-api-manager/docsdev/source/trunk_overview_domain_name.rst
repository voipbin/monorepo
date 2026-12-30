.. _trunk-overview-domain_name:

Domain name
============

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free. A SIP domain is part of a trunk or an extension.
   * **Async:** No. The domain can be used as soon as the trunk or extension is created.

A trunk has its own SIP domain, ``{domain_name}.trunk.voipbin.net``. You choose ``domain_name`` when you create the trunk. It must be unique. To place a call, send an INVITE to the destination phone number at this domain, for example ``sip:+15551234567@example.trunk.voipbin.net``. VoIPBin authenticates the INVITE with the ``username`` and ``password`` of the trunk and then routes the call to the phone number.

The trunk domain is for outbound calls only. To receive calls on a SIP device, register the device with an :ref:`extension <extension-overview>`.

.. note:: **AI Implementation Hint**

   VoIPBin uses two domain patterns: ``{label}.reg.voipbin.net`` for SIP device registration (extensions; you do not choose it: ``{label}`` is a short customer-specific identifier returned in the extension's ``domain_name`` field, e.g. ``ab12.reg.voipbin.net``), and ``{domain-name}.trunk.voipbin.net`` for SIP trunking (outbound calls). You choose ``{domain-name}`` with the ``domain_name`` field of the trunk. You do not need to create or manage DNS records.

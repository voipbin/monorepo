.. _trunk-overview-trunking:

Trunking
========

.. note:: **AI Context**

   * **Complexity:** Medium
   * **Cost:** Your carrier charges you for outbound calls to phone numbers.
   * **Async:** No. Trunk configuration is synchronous. Calls placed through the trunk are asynchronous and tracked via ``GET https://api.voipbin.net/v1.0/calls/{id}``.

SIP trunking is a technology that enables organizations to make telephone calls over the internet, rather than traditional phone lines. Instead of using physical phone lines to connect to the public switched telephone network (PSTN), SIP trunking uses an internet connection to carry voice and other communications. SIP trunking is cost-effective, scalable and provides a range of features and benefits, such as better call quality, enhanced disaster recovery capabilities, and the ability to easily manage multiple locations or remote workers. Additionally, SIP trunking allows organizations to consolidate their voice and data networks, reducing the complexity and cost of their telecommunications infrastructure.

Server address
--------------
The trunk server address is built from the ``domain_name`` that you choose when you create the trunk.

`sip:{your voipbin trunk domain name}.trunk.voipbin.net`

Authentication
--------------
VoIPBin authenticates every new INVITE to a trunk with SIP digest authentication (username and password).

The trunk also has the ``ip`` authentication type and the ``allowed_ips`` list. They are stored only and not used for authentication. Use ``basic``.

Basic authentication
++++++++++++++++++++
To make a SIP outgoing call through a VoIPBin using basic authentication, you need to follow a few steps:

1. Choose a SIP client: You can use a software-based SIP client, such as Zoiper or X-Lite, or a hardware-based SIP phone, such as a Cisco or Grandstream phone.
2. Configure your SIP client: Use the ``username`` and ``password`` of the trunk, and the trunk server address as the domain and proxy.
3. Set the numbers: Dial the destination phone number in E.164 format (``+`` and country code). A trunk does not dial extensions. Send an active normal number of your account as the caller ID, not a virtual number (``+899``).
4. Initiate the call: Once you have configured your SIP client and set up your outgoing call settings, you can initiate the call by clicking on the call button or using a keypad command.
5. Authenticate your credentials: When you initiate the call, your SIP client sends your authentication credentials to the VoIPBin, using the basic authentication method. The VoIPBin then verifies your credentials and authorizes the call.
6. Make the call: Once your credentials are verified, the VoIPBin establishes the call and connects you with the destination address.

By following these steps, you can make a SIP outgoing call through VoIPBin using basic authentication. This process can be used for a variety of business and personal applications, such as remote work, conferencing, and customer support.

.. code::

    UA                                   VoIPBin                                 Destination

    |                                        |                                        |
    |---------------- INVITE --------------->|                                        |
    |<-- 407 Proxy Authentication Required --|                                        |
    |---------------- ACK ------------------>|                                        |
    |                                        |                                        |
    |-- INVITE with Proxy-Authorization ---->|                                        |
    |                                        |---------------- INVITE --------------->|
    |                                        |                                        |
    |                                        |<--------------- 100 Trying ------------|
    |<------------- 100 Trying --------------|                                        |
    |                                        |                                        |
    |                                        |<--------------- 180 Ringing -----------|
    |<------------- 180 Ringing -------------|                                        |
    |                                        |                                        |
    |                                        |<---------------- 200 OK ---------------|
    |<------------- 200 OK ------------------|                                        |
    |-------------- ACK -------------------->|                                        |
    |                                        |----------------- ACK ----------------->|
    |                                        |                                        |
    |                                        |                                        |
    |-------------- BYE -------------------->|                                        |
    |                                        |----------------- BYE ----------------->|
    |                                        |<---------------- 200 OK ---------------|
    |<------------- 200 OK ------------------|                                        |


.. note:: **AI Implementation Hint**

   The trunk server address format is ``sip:{your-domain}.trunk.voipbin.net``. When configuring a SIP client, use the trunk's ``username`` and ``password``, and set the SIP proxy/outbound-proxy to the trunk server address. VoIPBin uses 407 Proxy Authentication (not 401 WWW-Authenticate), so ensure your SIP client supports proxy authentication. An INVITE without credentials is always challenged.

Call handle
-------------------
Unlike VoIPBin's normal call handling, the VoIPBin handles trunking outbound calls in a different way. The VoIPBin executes special flow for the trunking call.
It executes the follow features:

* Enable the early media.
* Relay the hangup cause.

Early media handle
++++++++++++++++++
The VoIPBin enables the early-media feature for the trunking outbound call.

.. code::

    UA                                   VoIPBin                                 Destination

    |                                        |                                        |
    ===================================================================================
    |-- INVITE with Proxy-Authorization ---->|                                        |
    |                                        |---------------- INVITE --------------->|
    |                                        |<--------------- 100 Trying ------------|
    |<------------- 100 Trying --------------|                                        |
    |                                        |<--------------- 183 Session Progress --|
    |<------------- 183 Session Progress ----|                                        |
    |<------------- RTP Media ---------------|<---------------- RTP Media ------------|


Relay hangup cause
++++++++++++++++++
The VoIPBin delivers the hangup cause code from the outgoing call.

.. code::

    UA                                   VoIPBin                                 Destination

    |                                        |                                        |
    ===================================================================================
    |-- INVITE with Proxy-Authorization ---->|                                        |
    |                                        |---------------- INVITE --------------->|
    |                                        |<--------------- 100 Trying ------------|
    |<------------- 100 Trying --------------|                                        |
    |                                        |<--------------- 404 NOT FOUND ---------|
    |<------------- 404 NOT FOUND -----------|                                        |

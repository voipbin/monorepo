.. _availablenumber-struct:

Available Number
================

.. _availablenumber-struct-availablenumber:

Available Number
----------------

.. code::

    {
        "number": "<string>",
        "country": "<string>",
        "region": "<string>",
        "postal_code": "<string>",
        "features": []
    }

* ``number`` (string, E.164): The phone number in E.164 format (e.g., ``+12025551234``). This is the number to send to ``POST /numbers``.
* ``country`` (string): The two-letter ISO 3166-1 alpha-2 country code (e.g., ``US``, ``GB``, ``KR``). A virtual number has ``899``.
* ``region`` (string): The region or state within the country (e.g., ``CA`` for California). Empty for a virtual number.
* ``postal_code`` (string): Always an empty string. The number search does not return a postal code.
* ``features`` (array of enum string): The capabilities supported by this number. See :ref:`Features <availablenumber-struct-features>`.

.. note:: **AI Implementation Hint**

   Available numbers are returned by ``GET /available_numbers``. To get a number, use ``POST /numbers`` with the ``number`` value from this response. To use a normal number, run VoIPBin on your own server with your own carrier (see :ref:`Availability on voipbin Cloud <billing-account-cloud-availability>`). Virtual numbers are free; send ``"type": "virtual"`` with the number. Not all numbers support all features — check the ``features`` array first if specific capabilities (e.g., SMS, MMS) are required.

.. _availablenumber-struct-features:

Features
--------

All possible values in the ``features`` array:

=========== ===========
Feature     Description
=========== ===========
emergency   Number supports emergency calling (E911/E112)
fax         Number supports fax transmission
mms         Number supports MMS (multimedia messaging)
sms         Number supports SMS (text messaging)
voice       Number supports voice calls
=========== ===========

Example
-------

.. code::

    {
        "number": "+12025551234",
        "country": "US",
        "region": "DC",
        "postal_code": "",
        "features": [
            "voice",
            "sms",
            "mms"
        ]
    }

.. _storage_overview:

Overview
========

.. note:: **AI Context**

   * **Complexity:** Low
   * **Cost:** Free, up to the quota of 10 GB per customer.
   * **Async:** No. File uploads and downloads are synchronous. ``POST https://api.voipbin.net/v1.0/storage_files`` returns immediately with the file metadata. ``GET https://api.voipbin.net/v1.0/storage_files/{id}`` returns file details including a time-limited ``uri_download``.

VoIPBin's Storage API provides file management capabilities for storing and retrieving files associated with your communications. From call recordings to media attachments, the Storage API enables secure file operations within your allocated quota.

With the Storage API you can:

- Upload files to cloud storage
- Retrieve and download stored files
- Delete files to manage quota
- Monitor storage usage
- Access file metadata and URLs


How Storage Works
-----------------
VoIPBin storage provides cloud-based file management with quota limits.

**Storage Architecture**

::

    +-----------------------------------------------------------------------+
    |                         Storage System                                |
    +-----------------------------------------------------------------------+

    +-------------------+
    |  Storage Account  |
    |   (quota: 10GB)   |
    +--------+----------+
             |
             | contains
             v
    +--------+----------+--------+----------+--------+----------+
    |                   |                   |                   |
    v                   v                   v                   v
    +----------+   +----------+   +----------+   +----------+
    | recording|   |   media  |   |    rag   |   |   talk   |
    |  files   |   |   files  |   |   files  |   |   files  |
    +----------+   +----------+   +----------+   +----------+
         |              |              |              |
         v              v              v              v
    +---------+    +---------+    +---------+    +---------+
    | .wav    |    | .jpg    |    | .pdf    |    | any     |
    |         |    | .png    |    | .txt    |    | file    |
    +---------+    +---------+    +---------+    +---------+

**Key Components**

- **Storage Account**: Your allocated storage space with quota
- **Files**: Individual stored items with metadata
- **Quota**: Maximum storage limit (currently 10GB)
- **Files from received messages**: The attachments of a received MMS are stored as files of type ``media`` in your storage and count towards the quota. See :ref:`Receiving an MMS <message-overview-receiving-mms>`.
- **Download URL**: Secure link to access file content


File Operations
---------------
Core file management operations.

.. note:: **AI Implementation Hint**

   The ``uri_download`` field in file responses contains a time-limited signed URL. Always check ``tm_download_expire`` before using the URL. If the URL has expired, use ``GET https://api.voipbin.net/v1.0/storage_files/{id}/file`` which automatically refreshes the URL and redirects to the download. Do not cache or persist download URLs for long-term use.

**Upload a File**

.. note:: **AI Implementation Hint**

   ``POST /storage_files`` only accepts two multipart form fields: ``file`` (the binary content) and ``type`` (required, either ``rag`` for a knowledge base file or ``media`` for a file to attach to a message or an email, see :ref:`Message Overview <message-overview>` and :ref:`Email Overview <email-overview>`). Any other form field (e.g. ``name``) is ignored -- the resulting file record's ``name`` and ``detail`` fields are always empty for files created through this endpoint. The maximum upload size is 30 MB. This endpoint requires **CustomerAdmin** or **CustomerManager** permission.

.. code::

    $ curl -X POST 'https://api.voipbin.net/v1.0/storage_files?token=<token>' \
        --header 'Content-Type: multipart/form-data' \
        --form 'file=@/path/to/file.pdf' \
        --form 'type=rag'

**Response:**

.. code::

    {
        "id": "file-uuid-123",
        "customer_id": "customer-uuid-456",
        "owner_type": "agent",
        "owner_id": "agent-uuid-789",
        "reference_type": "",
        "reference_id": "00000000-0000-0000-0000-000000000000",
        "type": "rag",
        "name": "",
        "detail": "",
        "filename": "file.pdf",
        "filesize": 102400,
        "uri_download": "https://storage.googleapis.com/bucket-name/storage/file-uuid-123?X-Goog-Signature=...",
        "tm_download_expire": "2024-01-22T10:30:00Z",
        "tm_create": "2024-01-15T10:30:00Z",
        "tm_update": null,
        "tm_delete": null
    }

**List All Files**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/storage_files?token=<token>'

**Get File Details**

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/storage_files/<file-id>?token=<token>'

**Download a File (Direct)**

.. code::

    $ curl -L -X GET 'https://api.voipbin.net/v1.0/storage_files/<file-id>/file?token=<token>' \
        --output downloaded_file.pdf

.. note:: **AI Implementation Hint**

   ``GET https://api.voipbin.net/v1.0/storage_files/{id}/file`` returns an HTTP **307 Temporary Redirect** to a time-limited signed Google Cloud Storage URL. The ``Location`` header contains the actual download URL. Most HTTP clients (curl with ``-L``, browsers, ``requests`` with ``allow_redirects=True``) follow the redirect automatically. The ``{id}`` parameter is the file's UUID, obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/storage_files``. This endpoint requires **CustomerAdmin** or **CustomerManager** permission. If the stored download URL has expired, the server automatically refreshes it before redirecting -- so unlike ``uri_download`` from ``GET /storage_files/{id}``, you never need to worry about expiration.

**Response:**

The server responds with HTTP 307 and a ``Location`` header:

.. code::

    HTTP/1.1 307 Temporary Redirect
    Location: https://storage.googleapis.com/bucket-name/storage/file-uuid?X-Goog-Signature=...&X-Goog-Expires=...

The client follows the redirect and receives the file content directly from the storage backend.

**Delete a File**

.. code::

    $ curl -X DELETE 'https://api.voipbin.net/v1.0/storage_files/<file-id>?token=<token>'


Service Agent File Download
---------------------------
Service agents have their own file storage scoped to the authenticated agent. Files uploaded via ``POST /service_agents/files`` (e.g., talk attachments) can be downloaded using the same redirect pattern as storage files.

**Download a Service Agent File**

.. code::

    $ curl -L -X GET 'https://api.voipbin.net/v1.0/service_agents/files/<file-id>/file?token=<token>' \
        --output downloaded_file.pdf

.. note:: **AI Implementation Hint**

   ``GET https://api.voipbin.net/v1.0/service_agents/files/{id}/file`` behaves identically to the storage file download: it returns an HTTP **307 Temporary Redirect** to a time-limited signed URL. The ``{id}`` parameter is the file's UUID, obtained from the ``id`` field of ``GET https://api.voipbin.net/v1.0/service_agents/files``. Unlike ``GET /storage_files/{id}/file`` which requires CustomerAdmin or CustomerManager permission, this endpoint requires only that the file belongs to the same customer as the authenticated agent. If the download URL has expired, the server refreshes it automatically before redirecting.

**Response:**

The server responds with HTTP 307 and a ``Location`` header:

.. code::

    HTTP/1.1 307 Temporary Redirect
    Location: https://storage.googleapis.com/bucket-name/storage/file-uuid?X-Goog-Signature=...&X-Goog-Expires=...


Storage Account Management
--------------------------
Monitor and manage your storage usage.

**Get Storage Usage**

.. note:: **AI Implementation Hint**

   ``GET /storage_account`` (singular) always returns the storage account of the currently authenticated customer -- there is no ``id`` path parameter. It requires **CustomerAdmin** or **CustomerManager** permission. The response does not include an explicit ``quota`` field; the quota is a fixed platform default (currently 10 GB) applied server-side.

.. code::

    $ curl -X GET 'https://api.voipbin.net/v1.0/storage_account?token=<token>'

**Response:**

.. code::

    {
        "id": "storage-uuid-123",
        "customer_id": "customer-uuid-456",
        "total_file_count": 150,
        "total_file_size": 524288000,
        "tm_create": "2024-01-01T00:00:00Z",
        "tm_update": "2024-01-10T00:00:00Z",
        "tm_delete": null
    }

**Storage Account Administration**

The ``storage_accounts`` (plural) endpoints manage storage accounts across customers. List, create, and delete require **ProjectSuperAdmin** permission (platform operators only); getting a specific storage account by id only requires **CustomerAdmin** or **CustomerManager** on the account's own customer.

.. code::

    # List storage accounts (ProjectSuperAdmin)
    $ curl -X GET 'https://api.voipbin.net/v1.0/storage_accounts?token=<token>'

    # Create a storage account for a customer (ProjectSuperAdmin)
    $ curl -X POST 'https://api.voipbin.net/v1.0/storage_accounts?token=<token>' \
        --header 'Content-Type: application/json' \
        --data '{"customer_id": "customer-uuid-456"}'

    # Get a specific storage account by id (CustomerAdmin/CustomerManager of the owning customer)
    $ curl -X GET 'https://api.voipbin.net/v1.0/storage_accounts/<storage-account-id>?token=<token>'

    # Delete a specific storage account by id (ProjectSuperAdmin)
    $ curl -X DELETE 'https://api.voipbin.net/v1.0/storage_accounts/<storage-account-id>?token=<token>'

**Usage Breakdown**

::

    Storage Account:
    +-----------------------------------------------------------------------+
    |                                                                       |
    |  Quota:      10 GB (10,737,418,240 bytes)                            |
    |  Used:       500 MB (524,288,000 bytes)                              |
    |  Available:  9.5 GB                                                  |
    |  File Count: 150 files                                               |
    |                                                                       |
    |  Usage:      [#####------------------------------] 4.9%              |
    |                                                                       |
    +-----------------------------------------------------------------------+


File Types and Sources
----------------------
Storage holds various file types from different sources.

**Common File Types**

+-------------------+------------------+----------------------------------------+
| Category          | Extensions       | Source                                 |
+===================+==================+========================================+
| Call Recordings   | .wav             | Type recording. Stored after a         |
|                   |                  | recording ends                         |
+-------------------+------------------+----------------------------------------+
| Media Attachments | .jpg, .png, .gif | Type media. Uploaded for messages and  |
|                   |                  | emails, or received with an MMS        |
+-------------------+------------------+----------------------------------------+
| Knowledge Files   | .pdf, .docx,     | Type rag. Uploaded for a RAG           |
|                   | .txt, .md        |                                        |
+-------------------+------------------+----------------------------------------+
| Talk Attachments  | any              | Type talk. Uploaded by agents          |
+-------------------+------------------+----------------------------------------+

**File Sources**

::

    +-------------------+
    |  Call Recording   |---------------+
    +-------------------+               |
                                        v
    +-------------------+         +----------+
    |  Received MMS     |-------->| Storage  |
    +-------------------+         | Account  |
                                  +----------+
    +-------------------+               ^
    |  Upload           |---------------+
    |  (media/rag/talk) |
    +-------------------+


Quota Management
----------------
Manage storage within your allocated quota.

**Quota Check Flow**

::

    Upload Request
          |
          v
    +-------------------+
    | Check quota       |
    | Used + New file   |
    +--------+----------+
             |
             v
    +-------------------+     Within limit
    | Under quota?      |----------------------> Upload succeeds
    +--------+----------+
             |
             | Exceeds quota
             v
    +-------------------+
    | Upload rejected   |
    | HTTP 500, file is |
    | not stored        |
    +-------------------+

**Managing Quota**

- Delete unnecessary files to free space
- Download old recordings and keep them outside VoIPBin, then delete them
- Check the usage regularly with ``GET /storage_account``
- Keep free space for recordings. When the quota is full, the files of a new recording are not stored
- The quota is the same fixed value for every customer


Common Scenarios
----------------

**Scenario 1: Managing Call Recordings**

Store and access call recordings.

::

    1. Call with recording enabled
       +--------------------------------------------+
       | Recording ended                            |
       | Files saved to storage (type: recording)   |
       | File: call_<call-id>_<time>_in.wav         |
       | File: call_<call-id>_<time>_out.wav        |
       +--------------------------------------------+

    2. Access recording
       GET /storage_files?page_size=100
       -> List of files (filter client-side on the "type" or
          "reference_type" field; the API does not support a
          server-side type/reference_type query filter).
          "reference_id" is the recording ID

    3. Download recording
       GET /storage_files/{id}/file
       -> HTTP 307 redirect to signed download URL
       (or GET /storage_files/{id} for metadata + uri_download)

    4. Clean up old recordings
       DELETE /recordings/{recording-id}
       -> Deletes the recording and its files, frees storage space

**Scenario 2: Storage Cleanup**

Free up space when approaching quota.

::

    1. Check current usage
       GET /storage_account
       +--------------------------------------------+
       | total_file_size: 9878424781                |
       | -> 9.2 GB of 10 GB (92%), near the quota   |
       +--------------------------------------------+

    2. Identify large/old files
       GET /storage_files?page_size=100
       -> List files and sort client-side by "filesize" or
          "tm_create"; the API does not support server-side
          sort/order query parameters

    3. Delete unnecessary files
       DELETE /storage_files/{id}
       (repeat for multiple files)

    4. Verify freed space
       GET /storage_account
       +--------------------------------------------+
       | total_file_size: 6227702579                |
       | -> 5.8 GB of 10 GB (58%)                   |
       +--------------------------------------------+

**Scenario 3: Media File Management**

Handle media attachments from messages.

::

    Inbound MMS with image
         |
         v
    +--------------------------------------------+
    | Image saved to storage (type: media)       |
    | Size: 1.2 MB                               |
    +--------------------------------------------+
         |
         v
    Access via API or webhook
    +--------------------------------------------+
    | "medias" in the message webhook holds the  |
    | storage file IDs                           |
    | GET /storage_files/{id}/file to download   |
    +--------------------------------------------+


Best Practices
--------------

**1. Quota Management**

- Monitor usage regularly
- Check ``total_file_size`` on a schedule and alert from your own system; VoIPBin sends no usage event
- Clean up old files periodically
- Archive important files externally

**2. File Organization**

- Use descriptive file names
- Keep the file ID and its purpose in your own system. A file has no folder, and its ``name`` and ``detail`` cannot be changed after the upload

**3. Security**

- Download URLs are time-limited
- Don't share URLs publicly
- Delete sensitive files when no longer needed

**4. Performance**

- Delete files you no longer need
- Don't upload unnecessarily large files
- Use appropriate file formats


Troubleshooting
---------------

**Upload Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| Upload fails              | Check that the file is at most 30 MB and that  |
|                           | ``type`` is ``rag`` or ``media`` (400)         |
+---------------------------+------------------------------------------------+
| Quota exceeded            | The upload fails with 500. Check the storage   |
|                           | usage and delete old files.                    |
+---------------------------+------------------------------------------------+

**Download Issues**

+---------------------------+---------------------------------------------------+
| Symptom                   | Solution                                          |
+===========================+===================================================+
| Download URL expired      | Use ``GET https://api.voipbin.net/v1.0/           |
|                           | storage_files/{id}/file`` for automatic refresh   |
|                           |                                                   |
+---------------------------+---------------------------------------------------+
| 307 redirect not followed | Ensure your HTTP client follows redirects         |
|                           | (curl ``-L``, requests ``allow_redirects=True``)  |
+---------------------------+---------------------------------------------------+
| File not found            | Verify file ID; file may have been deleted        |
+---------------------------+---------------------------------------------------+

**Management Issues**

+---------------------------+------------------------------------------------+
| Symptom                   | Solution                                       |
+===========================+================================================+
| File count mismatch       | Allow time for sync; some operations are       |
|                           | eventually consistent                          |
+---------------------------+------------------------------------------------+
| Cannot delete file        | Check the file ID (404) and that you have the  |
|                           | admin or manager permission (403)              |
+---------------------------+------------------------------------------------+


Related Documentation
---------------------

- :ref:`Recording Overview <recording-overview>` - Call recordings
- :ref:`Transcribe Overview <transcribe-overview>` - Transcribing recordings
- :ref:`Message Overview <message-overview>` - Media attachments
- :ref:`Customer Overview <customer-overview>` - Account management


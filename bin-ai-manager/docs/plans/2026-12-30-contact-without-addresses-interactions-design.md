# get_contact_interactions: contact without addresses

## Problem
When the contact linked to a Case has no registered address, contact-manager answers `INVALID_ARGUMENT` / `CONTACT_HAS_NO_ADDRESSES`. The tool reports it as `failed: resource lookup failed`, although nothing failed.

## Options
| | A: state the fact | B: look up again by the Case's peer address |
|---|---|---|
| Changes | one error branch | second RPC, empty-peer handling, second failure path, labels on 0 and N rows |
| Other people's records | none are read | possible: an address can be shared or have moved to another contact |
| Meaning of the rows | no rows | rows of one address, easy to read as the contact's history |

**Decision: A.** It answers the need (tell the truth) with the smaller change. Cost: no history until an address is added to the contact. For a Case that came from a conversation, that conversation stays readable with `get_conversation_content`.

## Out of scope
contact-manager and API contracts, `CONTACT_NOT_FOUND`, the peer lookup of Cases without a contact, a contact whose addresses do not include the Case peer.

## Changes
`pkg/` paths are under `bin-ai-manager/`; the RST file is `bin-api-manager/docsdev/source/ai_struct_tool.rst`.

1. `pkg/aicallhandler/tool_insight.go`: match the error by reason `CONTACT_HAS_NO_ADDRESSES` only (not by status). Result `success`, type `interaction_list`, id = Case id, message:
   > The interaction history could not be checked: the contact linked to this case has no registered addresses to search by. This does not mean there are no prior interactions, so do not report it that way. The history can be searched after an address the customer uses is added to the contact.
2. `pkg/toolhandler/definitions.go`, and `ai_struct_tool.rst` (HTML rebuilt): add to the tool description
   > If the contact linked to the Case has no registered addresses, the result says the history could not be checked. That is not the same as having no past interactions.
3. Tests in `tool_insight_test.go`: the new reason gives the message above with a single lookup; another `INVALID_ARGUMENT` reason still fails. Existing not-found and peer cases stay as they are.

## Implementation
- Constant next to the handler: `interactionReasonContactHasNoAddresses = "CONTACT_HAS_NO_ADDRESSES"`; the message is the constant `msgInteractionsContactHasNoAddresses`.
- New helper `isContactHasNoAddressesErr(err)`: `errors.As` to `*cerrors.VoipbinError` and compare `Reason`.
- In the `err != nil` block of the interaction list, after the `isNotFoundErr` branch and before the error log: fill the success result and return. Log at Debug (an expected state, not an error).
- `definitions.go`: the sentence goes after the first paragraph of the tool description. `ai_struct_tool.rst`: the same sentence after the first paragraph of the `get_contact_interactions` section.
- Test table: two cases, both with a contact id, so the lookup is by contact. New reason: assert `success`, resource type `interaction_list`, resource id = Case id, and the whole message with `==`. Other reason (`INVALID_FILTER`): assert `failed` and the message `resource lookup failed`.
- HTML: in a scratch venv install `docsdev/requirements.txt` with `Sphinx==9.1.0` `furo==2025.12.19` and `Pygments==2.18.0` (the versions that reproduce the committed HTML), run `rm -rf build && python -m sphinx -M html source build` in `bin-api-manager/docsdev`, check that the new sentence is in `build/html/ai_struct_tool.html` and that the diff has no unrelated churn, then restore `build/doctrees` (`git restore`; doctrees embed the local checkout path) and stage only `git add -f bin-api-manager/docsdev/build/html` in the same commit, confirming nothing under `build/doctrees` is staged.

## Verification
Module verification workflow, coverage script, `scripts/check-*-conventions.sh` after committing, Sphinx clean build. Not verified: how a model words its answer.

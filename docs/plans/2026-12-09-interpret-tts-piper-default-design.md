# Interpretation TTS default: Piper for English and Spanish

## Problem
An interpretation with an empty `provider` sends the empty value to tts-manager, which fills in ElevenLabs. When the
ElevenLabs quota is spent the translation shows as text but is not heard.

## Rule (per flow)
In `startFlowMedia`, the provider sent to the speaking is derived from `(row.Provider, f.voiceID, f.listenerLang)`:

- `row.Provider == ""` and `f.voiceID == ""` and the base language of `f.listenerLang` is `en` or `es`: `piper`.
- anything else: `row.Provider` unchanged (explicit provider, a voice id, or another language).

The base language is lowercased, trimmed, and cut at the first `-` or `_`, the same as `baseLanguage` of tts-manager.

## Decisions
- Derived at start, not stored. The row has one provider column, so a per-flow choice cannot be stored there, and the
  documented contract is that `provider` keeps the requested value. Stored value and API response do not change.
- The tts-manager speaking record shows the provider really used (`piper`) while the interpretation row keeps the
  empty value. The public docs say that an empty provider means Piper for English and Spanish listeners.
- The language set is kept in sync with `localTTSLanguages` of tts-manager `resolve.go` by a cross reference in the
  helper comment (no import across services); tests also cover `fr-FR` (unchanged) and explicit `gcp` and `aws`.
- One decision point (`startFlowMedia`) covers Create (both endpoints), CreateForConfbridge and flow `interpret_start`.
- The speaking is created once per flow and the reaper never recreates it, so rotation is not affected.
- tts-manager is not changed (its empty provider default stays for other consumers).
- The language set is a small local helper in interpret-manager; no new shared package (admission rule).

## Risks
- There is no runtime fallback when the local TTS service is down or slow; that means no sound for en and es.
  Not addressed here (out of scope). Trigger to revisit: localtts availability alerts or synth latency growth.
- A deployment without localtts: tts-manager falls back to ElevenLabs for `piper` (`piper_fallback` log and metric
  increase), so the audible result is as before.
- Voices are `en_US-ljspeech-medium` and `es_MX-claude-high` for every en and es variant.

## Verify
- Unit: each branch, language spellings (`en-GB`, `ES_es`, `es`), both with a mixed pair, all three entry paths,
  stored provider unchanged.
- api-validator expectations are unchanged because the stored value does not change.

## Docs
bin-api-manager docsdev: interpret_overview.rst, interpret_struct.rst, flow_struct_action.rst (connect
`interpret_provider` and `interpret_start` `provider`); bin-openapi-manager: openapi.yaml (two option schemas),
paths/interprets/main.yaml, paths/service_agents/interprets.yaml; bin-flow-manager models/action/option.go comments;
docsdev HTML rebuilt.

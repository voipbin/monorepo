# Third party notices: localstt

This is not legal advice. Facts below were read from the cited public pages. The interpretation is not a legal opinion.

| Component | Version | License | Evidence |
|---|---|---|---|
| moonshine-voice (Python package and native library) | 0.1.6 | MIT | https://raw.githubusercontent.com/moonshine-ai/moonshine/main/LICENSE ("The code in this repo ... is licensed under the MIT License") |
| Moonshine model `small-streaming-en` | `quantized_26_11_02` | MIT | same LICENSE: "Moonshine models are released under the MIT License by default, in every language and at every size. This includes all streaming speech-to-text models and all English-language models." Model card of the same family on Hugging Face (tag `license:mit`, language en): https://huggingface.co/moonshine-ai/moonshine-streaming-small |
| Moonshine model `small-streaming-es` | `quantized_26_08_24` | MIT (streaming model) | same LICENSE: the only non-MIT speech-to-text models are the legacy non-streaming models for languages other than English, listed exhaustively (Spanish: Base only); "Any speech-to-text model not named in that list is MIT, including every streaming model". No Hugging Face model card for the Spanish streaming model was found; the Hugging Face repository `moonshine-ai/moonshine-es` (license tag `other`) is the legacy base-es model and is NOT used. |
| numpy, websockets, requests, and the other pinned Python dependencies | see `requirements.txt` | BSD, BSD, Apache-2.0 and similar permissive licenses | each package metadata |

## Notice printed by moonshine_voice

`moonshine_voice/download.py` (0.1.6), function `get_model_for_language`, prints "Using a model released under the non-commercial Moonshine Community License" for every download whose language is not `en`, regardless of the model architecture. The upstream LICENSE (above) says the streaming models are MIT. The notice is printed for every non-English download regardless of the model, and the upstream LICENSE and the Hugging Face model card state MIT for the streaming models; `small-streaming-es` is used under those MIT terms. The MIT license text of the models is the upstream LICENSE linked above. The image does not run that download code: the model files are fetched by `curl` from the URLs of the Moonshine download manifest and verified by sha256 (`models.sha256`). The legacy `base-es` model is not used.

## Model files

Downloaded at image build time from `https://download.moonshine.ai/model/<model>/<version>/<file>` and verified against `models.sha256`.

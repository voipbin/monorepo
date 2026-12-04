// Package language holds the list of languages that interpretation supports and small helpers
// to classify them.
package language

// Supported languages (BCP-47). ko-KR is listed, but speech recognition for it depends on a
// separate change of the transcribe service.
const (
	EnUS = "en-US"
	EnGB = "en-GB"
	EsES = "es-ES"
	FrFR = "fr-FR"
	DeDE = "de-DE"
	ItIT = "it-IT"
	PtBR = "pt-BR"
	JaJP = "ja-JP"
	KoKR = "ko-KR"
	ZhCN = "zh-CN"
)

// supported is the constant list of the supported languages, in the documented order.
var supported = []string{
	EnUS, EnGB, EsES, FrFR, DeDE, ItIT, PtBR, JaJP, KoKR, ZhCN,
}

// englishNames maps a language to its English name, used to build the translation prompt.
var englishNames = map[string]string{
	EnUS: "English (United States)",
	EnGB: "English (United Kingdom)",
	EsES: "Spanish (Spain)",
	FrFR: "French (France)",
	DeDE: "German (Germany)",
	ItIT: "Italian (Italy)",
	PtBR: "Portuguese (Brazil)",
	JaJP: "Japanese (Japan)",
	KoKR: "Korean (South Korea)",
	ZhCN: "Chinese (Simplified, China)",
}

// All returns a copy of the list of supported languages.
func All() []string {
	res := make([]string, len(supported))
	copy(res, supported)

	return res
}

// IsSupported returns true when the given language is in the supported list. The match is
// exact and case sensitive, so "en-us" and "en" are not supported.
func IsSupported(lang string) bool {
	for _, l := range supported {
		if l == lang {
			return true
		}
	}

	return false
}

// IsCJK returns true for the supported Japanese, Korean and Chinese languages. These languages
// have no word separators and carry more information per character, so the playback time
// estimate uses a lower characters-per-second rate for them.
func IsCJK(lang string) bool {
	switch lang {
	case JaJP, KoKR, ZhCN:
		return true
	default:
		return false
	}
}

// EnglishName returns the English name of the given supported language.
// It returns the language code itself for an unsupported one.
func EnglishName(lang string) string {
	if name, ok := englishNames[lang]; ok {
		return name
	}

	return lang
}

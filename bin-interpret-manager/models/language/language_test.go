package language

import (
	"reflect"
	"testing"
)

func Test_IsSupported(t *testing.T) {
	tests := []struct {
		name   string
		lang   string
		expect bool
	}{
		{"en-US", "en-US", true},
		{"en-GB", "en-GB", true},
		{"es-ES", "es-ES", true},
		{"fr-FR", "fr-FR", true},
		{"de-DE", "de-DE", true},
		{"it-IT", "it-IT", true},
		{"pt-BR", "pt-BR", true},
		{"ja-JP", "ja-JP", true},
		{"ko-KR", "ko-KR", true},
		{"zh-CN", "zh-CN", true},
		{"empty", "", false},
		{"language only", "en", false},
		{"lower case", "en-us", false},
		{"unsupported region", "es-MX", false},
		{"unsupported", "ru-RU", false},
		{"with space", " en-US", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := IsSupported(tt.lang); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_IsCJK(t *testing.T) {
	cjk := map[string]bool{JaJP: true, KoKR: true, ZhCN: true}

	for _, lang := range All() {
		if res := IsCJK(lang); res != cjk[lang] {
			t.Errorf("Wrong match. lang: %s, expect: %v, got: %v", lang, cjk[lang], res)
		}
	}

	if IsCJK("") || IsCJK("zh-TW") {
		t.Errorf("Wrong match. an empty or an unsupported language must not be CJK")
	}
}

func Test_All(t *testing.T) {
	expect := []string{"en-US", "en-GB", "es-ES", "fr-FR", "de-DE", "it-IT", "pt-BR", "ja-JP", "ko-KR", "zh-CN"}

	res := All()
	if !reflect.DeepEqual(res, expect) {
		t.Errorf("Wrong match. expect: %v, got: %v", expect, res)
	}

	// the returned list is a copy
	res[0] = "xx-XX"
	if !IsSupported("en-US") || IsSupported("xx-XX") || All()[0] != "en-US" {
		t.Errorf("Wrong match. a change of the returned list must not change the supported list")
	}
}

func Test_EnglishName(t *testing.T) {
	for _, lang := range All() {
		if name := EnglishName(lang); name == "" || name == lang {
			t.Errorf("Wrong match. lang: %s has no english name: %q", lang, name)
		}
	}

	if res := EnglishName("xx-XX"); res != "xx-XX" {
		t.Errorf("Wrong match. expect: xx-XX, got: %s", res)
	}
}

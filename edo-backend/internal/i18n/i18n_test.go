package i18n

import "testing"

func TestEveryCodeIsTranslated(t *testing.T) {
	for _, code := range Codes() {
		for _, lang := range Languages {
			if !Has(lang, code) {
				t.Errorf("%s has no text for %s", lang, code)
			}
		}
	}
}

func TestParams(t *testing.T) {
	got := T(Ru, CodeLocked, map[string]string{"minutes": "15"})
	want := "Учётная запись временно заблокирована. Повторите попытку через 15 мин."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUnknownCodeFallsBackToCode(t *testing.T) {
	if got := T(Uz, "NOPE", nil); got != "NOPE" {
		t.Errorf("got %q", got)
	}
}

func TestParse(t *testing.T) {
	cases := []struct {
		header, lang string
		ok           bool
	}{
		{"uz", Uz, true},
		{"uz-Cyrl", UzCyrl, true},
		{"uz-Cyrl-UZ", UzCyrl, true},
		{"kr", UzCyrl, true},
		{"uz-Latn-UZ", Uz, true},
		{"ru-RU,ru;q=0.9,en;q=0.8", Ru, true},
		{"en-US,ru;q=0.5", Ru, true},
		{"en-US,en;q=0.9", Uz, false},
		{"", Uz, false},
	}
	for _, c := range cases {
		lang, ok := Parse(c.header)
		if lang != c.lang || ok != c.ok {
			t.Errorf("Parse(%q) = %q, %v; want %q, %v", c.header, lang, ok, c.lang, c.ok)
		}
	}
}

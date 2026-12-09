package i18n

import (
	"fmt"
	"strings"
)

// Text is a name kept in several languages: {"uz": "...", "uz-Cyrl": "...", "ru": "..."}.
// Uzbek Latin is required; the others fall back to it.
type Text map[string]string

// Validate checks that the Uzbek Latin text is present and no unknown language is used.
// field names the JSON field in the error.
func (t Text) Validate(field string) error {
	if t[Uz] == "" {
		return fmt.Errorf("%s.uz is required", field)
	}
	for lang, v := range t {
		if !Valid(lang) {
			return fmt.Errorf("%s: unknown language %q", field, lang)
		}
		if len(v) > 500 {
			return fmt.Errorf("%s.%s is longer than 500 characters", field, lang)
		}
	}
	return nil
}

// ValidateAll is Validate plus: every language (uz, uz-Cyrl, ru) must be filled in.
func (t Text) ValidateAll(field string) error {
	if err := t.Validate(field); err != nil {
		return err
	}
	for _, lang := range Languages {
		if strings.TrimSpace(t[lang]) == "" {
			return fmt.Errorf("%s: uz, uz-Cyrl and ru are all required (%s is missing)", field, lang)
		}
	}
	return nil
}

// In returns the text in lang, or in Uzbek Latin when lang has none.
func (t Text) In(lang string) string {
	if v := t[lang]; v != "" {
		return v
	}
	return t[Uz]
}

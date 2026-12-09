// Package i18n holds the message catalogue in the three interface languages:
// Uzbek Latin (uz, the default), Uzbek Cyrillic (uz-Cyrl) and Russian (ru).
package i18n

import (
	"context"
	"embed"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	Uz     = "uz"
	UzCyrl = "uz-Cyrl"
	Ru     = "ru"

	Default = Uz
)

// Languages lists the supported languages, default first.
var Languages = []string{Uz, UzCyrl, Ru}

// Message codes. Business messages from the requirements keep their document ids (MSG-01 ...).
const (
	CodeInternal           = "ERR-INTERNAL"
	CodeNotFound           = "ERR-NOT-FOUND"
	CodeBadRequest         = "ERR-BAD-REQUEST"
	CodeMethodNotAllowed   = "ERR-METHOD-NOT-ALLOWED"
	CodeInvalidCredentials = "AUTH-INVALID-CREDENTIALS"
	CodeLocked             = "AUTH-LOCKED"
	CodeNoSession          = "AUTH-NO-SESSION"
	CodeForbidden          = "AUTH-FORBIDDEN"
	CodeLocalDisabled      = "AUTH-LOCAL-DISABLED"
	CodeValidation         = "ERR-VALIDATION"
	CodeConflict           = "ERR-CONFLICT"
	CodeProviderNotFound   = "AUTH-PROVIDER-NOT-FOUND"
	CodeSSONotConfigured   = "AUTH-SSO-NOT-CONFIGURED"
	CodeSSOUnavailable     = "AUTH-SSO-UNAVAILABLE"
	CodeSSOFailed          = "AUTH-SSO-FAILED"
	CodeNotRegistered      = "AUTH-NOT-REGISTERED"
	CodeNoRole             = "AUTH-NO-ROLE" // signed in at urban.uz, but no EDO_* role there
	CodeLastProvider       = "AUTH-LAST-PROVIDER"
	// The population register (PINFL lookup): not configured, has nobody, does not answer.
	CodePinflLookupOff    = "PINFL-LOOKUP-OFF"
	CodePinflNotFound     = "PINFL-NOT-FOUND"
	CodePinflLookupFailed = "PINFL-LOOKUP-FAILED"

	// Messages from section 6.4 of the requirements, under their document ids.
	MsgNoExecutor       = "MSG-01"
	MsgMainAndCo        = "MSG-02"
	MsgDueInPast        = "MSG-03"
	MsgTextOrFile       = "MSG-04"
	MsgNumberTaken      = "MSG-05"
	MsgInactiveExecutor = "MSG-06"
	MsgResultEmpty      = "MSG-07"
	MsgConfirmClose     = "MSG-09" // a question: the client confirms and repeats the request
	MsgConfirmStop      = "MSG-19" // a question, like MSG-09: asking to take a series off control
	MsgReasonRequired   = "MSG-10"
	MsgRejectReason     = "MSG-20"
	MsgUnitBusy         = "MSG-14" // a unit with active people or sub-units cannot be made inactive
	MsgUnitCycle        = "MSG-15" // a unit cannot move under its own sub-unit
	MsgCodeTaken        = "MSG-17" // organisation, position or employee code (login, e-mail) in use
	MsgLastAdmin        = "MSG-18" // the last administrator keeps the role

	// Replies of the Telegram bot.
	TgLinked        = "TG-LINKED"
	TgBadCode       = "TG-BAD-CODE"
	TgStopped       = "TG-STOPPED"
	TgHelp          = "TG-HELP"
	MsgNoAccess     = "MSG-12"
	MsgFileRejected = "MSG-08"
	CodeFilePending = "FILE-PENDING"
)

//go:embed locales/*.yml
var files embed.FS

var catalogue = mustLoad()

func mustLoad() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, lang := range Languages {
		raw, err := files.ReadFile("locales/" + lang + ".yml")
		if err != nil {
			panic(fmt.Sprintf("i18n: %v", err))
		}
		m := map[string]string{}
		if err := yaml.Unmarshal(raw, &m); err != nil {
			panic(fmt.Sprintf("i18n %s: %v", lang, err))
		}
		out[lang] = m
	}
	return out
}

// T returns the message for code in lang with {name} placeholders filled from params.
// Falls back to the default language, then to the code itself.
func T(lang, code string, params map[string]string) string {
	msg, ok := catalogue[lang][code]
	if !ok {
		if msg, ok = catalogue[Default][code]; !ok {
			return code
		}
	}
	for k, v := range params {
		msg = strings.ReplaceAll(msg, "{"+k+"}", v)
	}
	return msg
}

// Codes returns every code of the default language (used by tests).
func Codes() []string {
	out := make([]string, 0, len(catalogue[Default]))
	for c := range catalogue[Default] {
		out = append(out, c)
	}
	return out
}

// Has reports whether lang has its own text for code.
func Has(lang, code string) bool {
	_, ok := catalogue[lang][code]
	return ok
}

// Parse maps an Accept-Language header (or a single tag) to a supported language.
// ok is false when nothing in the header is supported.
func Parse(header string) (lang string, ok bool) {
	for _, part := range strings.Split(header, ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		switch {
		case tag == "uz-cyrl" || strings.HasPrefix(tag, "uz-cyrl-") || tag == "kr":
			return UzCyrl, true
		case tag == "uz" || strings.HasPrefix(tag, "uz-"):
			return Uz, true
		case tag == "ru" || strings.HasPrefix(tag, "ru-"):
			return Ru, true
		}
	}
	return Default, false
}

// Valid reports whether lang is one of the supported languages.
func Valid(lang string) bool {
	return lang == Uz || lang == UzCyrl || lang == Ru
}

type langKey struct{}

// WithLang stores the request language in ctx.
func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

// LangFrom returns the request language (default when not set).
func LangFrom(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok {
		return l
	}
	return Default
}

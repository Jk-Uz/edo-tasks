package customfield

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"edo-backend/internal/i18n"
)

func defs() []*Field {
	opt := func(code string, active bool) Option {
		return Option{Code: code, Label: i18n.Text{"uz": code}, Active: active}
	}
	return []*Field{
		{Code: "priority", Type: TypeSelect, Active: true, Required: true, Options: []Option{opt("high", true), opt("low", true), opt("old", false)}},
		{Code: "tags", Type: TypeMultiSelect, Active: true, Options: []Option{opt("a", true), opt("b", true), opt("gone", false)}},
		{Code: "budget", Type: TypeNumber, Active: true},
		{Code: "review_date", Type: TypeDate, Active: true},
		{Code: "urgent", Type: TypeBoolean, Active: true},
		{Code: "note", Type: TypeText, Active: true},
		{Code: "retired", Type: TypeText, Active: false, Required: true},
	}
}

// parse turns JSON into the map a decoded request body would give.
func parse(t *testing.T, s string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestValidateAccepts(t *testing.T) {
	got, err := Validate(defs(), parse(t, `{
		"priority": "high", "tags": ["a", "b", "a"], "budget": 1500.5,
		"review_date": "2026-12-31", "urgent": false, "note": ""}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"priority": "high", "tags": []string{"a", "b"}, // duplicates dropped
		"budget": 1500.5, "review_date": "2026-12-31", "urgent": false, // false is a value, "" is not
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]string{
		"required missing":           `{}`,
		"required empty":             `{"priority": ""}`,
		"required null":              `{"priority": null}`,
		"unknown option":             `{"priority": "medium"}`,
		"inactive option":            `{"priority": "old"}`,
		"select given a list":        `{"priority": ["high"]}`,
		"multi with inactive option": `{"priority": "high", "tags": ["a", "gone"]}`,
		"multi given text":           `{"priority": "high", "tags": "a"}`,
		"number as text":             `{"priority": "high", "budget": "1500"}`,
		"impossible date":            `{"priority": "high", "review_date": "2026-02-30"}`,
		"date in local format":       `{"priority": "high", "review_date": "31.12.2026"}`,
		"boolean as text":            `{"priority": "high", "urgent": "yes"}`,
		"text too long":              `{"priority": "high", "note": "` + strings.Repeat("я", 501) + `"}`,
		"unknown field":              `{"priority": "high", "salary": 1}`,
		"inactive field":             `{"priority": "high", "retired": "x"}`,
	}
	for name, body := range cases {
		if _, err := Validate(defs(), parse(t, body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTextLimitCountsCharactersNotBytes(t *testing.T) {
	// 500 Cyrillic letters are 1000 bytes but still 500 characters.
	if _, err := Validate(defs(), map[string]any{"priority": "high", "note": strings.Repeat("я", 500)}); err != nil {
		t.Errorf("500 Cyrillic characters rejected: %v", err)
	}
}

func TestInactiveRequiredFieldDoesNotBlock(t *testing.T) {
	if _, err := Validate(defs(), map[string]any{"priority": "low"}); err != nil {
		t.Errorf("an inactive required field blocked the task: %v", err)
	}
}

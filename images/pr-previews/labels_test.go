package main

import (
	"strings"
	"testing"
)

func TestDeveloper(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "empty", body: "", want: ""},
		{name: "none", body: "Fixes the login page.", want: ""},
		{name: "own line", body: "Fixes it.\n\nDeveloper: Ada Lovelace\n", want: "Ada Lovelace"},
		{name: "first line", body: "Developer: ada", want: "ada"},
		{name: "any case and space", body: "  developer :   Grace Hopper  ", want: "Grace Hopper"},
		{name: "CRLF", body: "Summary\r\nDeveloper: Ada\r\n", want: "Ada"},
		{name: "first of two", body: "Developer: Ada\nDeveloper: Grace", want: "Ada"},
		{name: "empty value skipped", body: "Developer:\nDeveloper: Grace", want: "Grace"},
		{name: "not at the start of a line", body: "The Developer: Ada wrote it", want: ""},
		{name: "in prose", body: "Ask the developer about it", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := developer(tt.body); got != tt.want {
				t.Errorf("developer(%q) = %q, want %q", tt.body, got, tt.want)
			}
		})
	}
}

func TestLabelValue(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"jeff", "jeff"},
		{"holos-agent[bot]", "holos-agent-bot"},
		{"Ada Lovelace", "Ada-Lovelace"},
		{"-x-", "x"},
		{"", ""},
		{"[]", ""},
		{"José", "Jos"},
		{strings.Repeat("a", 70), strings.Repeat("a", 63)},
		{strings.Repeat("a", 62) + "-b", strings.Repeat("a", 62)},
	}
	for _, tt := range tests {
		if got := labelValue(tt.in); got != tt.want {
			t.Errorf("labelValue(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

package redact

import (
	"encoding/json"
	"regexp"
	"strings"
)

var secretPattern = regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{16,}|AIza[0-9A-Za-z_-]{20,})\b`)
var keyEchoPattern = regexp.MustCompile(`(?i)\b(api[_-]?key|key|token)\b(\s*[:=]\s*)[A-Za-z0-9_-]{3,}`)

type Secrets struct {
	values map[string]struct{}
}

func New() *Secrets {
	return &Secrets{values: map[string]struct{}{}}
}

func (s *Secrets) Add(value string) {
	if len(value) >= 8 {
		s.values[value] = struct{}{}
	}
}

func (s *Secrets) Redact(text string) string {
	result := text
	for value := range s.values {
		result = strings.ReplaceAll(result, value, "<redacted>")
	}
	result = secretPattern.ReplaceAllString(result, "<redacted>")
	result = keyEchoPattern.ReplaceAllString(result, "$1$2<redacted>")
	return result
}

func (s *Secrets) Contains(text string) bool {
	for value := range s.values {
		if strings.Contains(text, value) {
			return true
		}
	}
	return secretPattern.MatchString(text)
}

func (s *Secrets) RedactJSON(value any) string {
	data, _ := json.MarshalIndent(value, "", "  ")
	return s.Redact(string(data))
}

func Sanitize(text string) string {
	return New().Redact(text)
}

package traffic

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// AnswerText is what the body of an answer says that is an error, in a few words, or "" when it says nothing a person can read: the message
// in JSON, or the first line of a text. A page says nothing.
func AnswerText(body string) string {
	body = strings.TrimSpace(body)
	var said any
	if json.Unmarshal([]byte(body), &said) == nil {
		return clip(messageIn(said, 3))
	}
	if body == "" || strings.ContainsAny(body[:1], "<{[") || strings.ContainsFunc(body, func(r rune) bool {
		return r == unicode.ReplacementChar || unicode.IsControl(r) && !unicode.IsSpace(r)
	}) {
		return ""
	}
	line, _, _ := strings.Cut(body, "\n")
	return clip(line)
}

// messageIn is the message in an answer, under one of the names that programs give it. A name can hold the message or what it is in.
func messageIn(said any, deep int) string {
	switch v := said.(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 && deep > 0 {
			return messageIn(v[0], deep-1)
		}
	case map[string]any:
		for _, name := range []string{"message", "Message", "errorMessage", "error_description", "detail", "error", "errors", "title", "msg"} {
			if s := messageIn(v[name], deep-1); s != "" && deep > 0 {
				return s
			}
		}
	}
	return ""
}

// Plain is a line of a log in words. Many programs write JSON: then it is its message, and after it what else the line says. Any other
// line stays as it is.
func Plain(line string) string {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return line
	}
	message, rest := "", []string{}
	for dec.More() {
		name, err := dec.Token()
		var value any
		if err != nil || dec.Decode(&value) != nil {
			return line
		}
		switch v := value.(type) {
		case string, json.Number, bool:
			switch text := fmt.Sprint(v); strings.ToLower(fmt.Sprint(name)) {
			case "message", "msg":
				message = text
			case "time", "timestamp", "ts", "level":
			default:
				rest = append(rest, fmt.Sprint(name, " ", text))
			}
		}
	}
	switch {
	case message == "":
		return line
	case len(rest) > 0:
		return message + " (" + strings.Join(rest, ", ") + ")"
	}
	return message
}

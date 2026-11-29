package domain

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ToolEventHeadRunes is how long a tool row's head may be.
const ToolEventHeadRunes = 120

// ToolEventHead is what a reader is told of a tool call or result whose body
// a conversation page leaves out: a call's argument (a shell command's first
// line, a patch's file, a path, a pattern or an address) or a result's first
// line, on one line and cut to ToolEventHeadRunes. Any other event, and a
// tool row that says none of these, gives "".
func ToolEventHead(event CIREvent) string {
	switch event.Kind {
	case EventToolCall:
		return toolCallHead(event.Input)
	case EventToolResult:
		return toolResultHead(event.Output)
	default:
		return ""
	}
}

func toolCallHead(input map[string]any) string {
	if command := toolCommand(input["command"]); command != "" {
		return headLine(command)
	}
	if command := toolCommand(input["cmd"]); command != "" {
		return headLine(command)
	}
	if patch, _ := input["input"].(string); strings.Contains(patch, "*** Begin Patch") {
		for _, line := range strings.Split(patch, "\n") {
			for _, prefix := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: "} {
				if file, ok := strings.CutPrefix(line, prefix); ok {
					return headLine(file)
				}
			}
		}
	}
	for _, key := range []string{"file_path", "notebook_path", "path", "pattern", "url", "query"} {
		if value, _ := input[key].(string); strings.TrimSpace(value) != "" {
			return headLine(value)
		}
	}
	return ""
}

// toolCommand is a command as one line of shell: a string, or an argument
// list, where a shell run with -c or -lc is the script it runs.
func toolCommand(value any) string {
	switch command := value.(type) {
	case string:
		return command
	case []any:
		parts := make([]string, 0, len(command))
		for _, part := range command {
			text, ok := part.(string)
			if !ok {
				return ""
			}
			parts = append(parts, text)
		}
		if len(parts) == 3 && (parts[1] == "-c" || parts[1] == "-lc") {
			return parts[2]
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

func toolResultHead(output any) string {
	switch value := output.(type) {
	case string:
		return headLine(value)
	case []any:
		for _, block := range value {
			fields, ok := block.(map[string]any)
			if !ok {
				return ""
			}
			if text, ok := fields["text"].(string); ok && strings.TrimSpace(text) != "" {
				return headLine(text)
			}
		}
	}
	return ""
}

// headLine is the first line of text that holds anything, with tabs and
// other control characters as spaces, cut to ToolEventHeadRunes with "…".
func headLine(text string) string {
	line := ""
	for _, candidate := range strings.Split(text, "\n") {
		if strings.TrimSpace(candidate) != "" {
			line = candidate
			break
		}
	}
	line = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ' '
		}
		return r
	}, line))
	if utf8.RuneCountInString(line) <= ToolEventHeadRunes {
		return line
	}
	runes := []rune(line)
	return strings.TrimRightFunc(string(runes[:ToolEventHeadRunes-1]), unicode.IsSpace) + "…"
}

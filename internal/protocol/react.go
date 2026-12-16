package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Component is one mounted React component. State holds its state hooks in order.
type Component struct {
	Depth int            `json:"depth"`
	Name  string         `json:"name"`
	Key   string         `json:"key,omitempty"`
	Props map[string]any `json:"props,omitempty"`
	State []any          `json:"state,omitempty"`
}

const (
	maxTreeLine  = 160
	maxMatchLine = 2000
	maxIndent    = 40
)

// ComponentLines prints a tree one component per line. Without a filter the lines are short.
func ComponentLines(components []Component, omitted int, filtered bool) string {
	limit := maxTreeLine
	if filtered {
		limit = maxMatchLine
	}
	var out strings.Builder
	for _, component := range components {
		line := strings.Repeat(" ", min(component.Depth, maxIndent)) + component.Name
		if component.Key != "" {
			line += fmt.Sprintf("  key=%q", component.Key)
		}
		if len(component.Props) > 0 {
			line += "  " + compactJSON(component.Props)
		}
		if len(component.State) > 0 {
			line += "  state=" + compactJSON(component.State)
		}
		if len(line) > limit {
			cut := limit
			for !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = line[:cut] + "…"
		}
		out.WriteString(line + "\n")
	}
	if omitted > 0 {
		fmt.Fprintf(&out, "(%d more components left out. Add or narrow a filter.)\n", omitted)
	}
	return out.String()
}

func compactJSON(value any) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(value) != nil {
		return "?"
	}
	return strings.TrimSuffix(out.String(), "\n")
}

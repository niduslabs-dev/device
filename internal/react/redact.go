package react

import (
	"regexp"

	"niduslabs.dev/device/internal/protocol"
)

const redacted = "[redacted]"

var (
	secretKey    = regexp.MustCompile(`(?i)token|secret|passw(or)?d|passcode|authori[sz]ation|cookie|credential|api[-_]?key|bearer|jwt|^otp$|^pin$`)
	bearerValue  = regexp.MustCompile(`(?i)\b(bearer|basic)\s+\S+`)
	jwtValue     = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]*)*`)
	secretParam  = regexp.MustCompile(`(?i)((?:token|secret|password|code|key|sig|signature|auth)=)[^&#\s]+`)
	opaqueRun    = regexp.MustCompile(`[A-Za-z0-9_+=-]{32,}`)
	uuidValue    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	digit        = regexp.MustCompile(`[0-9]`)
	maskedFields = []string{"value", "defaultValue", "text"}
)

func redactComponent(component *protocol.Component) {
	component.Key = redactString(component.Key)
	// A password field's text is under an ordinary name, and its owner usually holds it in state.
	if secure, _ := component.Props["secureTextEntry"].(bool); secure {
		for _, field := range maskedFields {
			if _, ok := component.Props[field]; ok {
				component.Props[field] = redacted
			}
		}
		for index := range component.State {
			component.State[index] = redacted
		}
	}
	for key, value := range component.Props {
		component.Props[key] = redactField(key, value)
	}
	for index, value := range component.State {
		component.State[index] = redactValue(value)
	}
}

func redactField(key string, value any) any {
	if secretKey.MatchString(key) {
		switch value.(type) {
		case nil, bool:
			return value
		}
		return redacted
	}
	return redactValue(value)
}

func redactValue(value any) any {
	switch typed := value.(type) {
	case string:
		return redactString(typed)
	case []any:
		// Headers and query entries often come as [name, value] pairs.
		if len(typed) == 2 {
			if name, ok := typed[0].(string); ok && secretKey.MatchString(name) {
				return []any{name, redacted}
			}
		}
		for index, item := range typed {
			typed[index] = redactValue(item)
		}
	case map[string]any:
		for key, item := range typed {
			typed[key] = redactField(key, item)
		}
	}
	return value
}

func redactString(text string) string {
	text = bearerValue.ReplaceAllString(text, "$1 "+redacted)
	text = jwtValue.ReplaceAllString(text, redacted)
	text = secretParam.ReplaceAllString(text, "${1}"+redacted)
	return opaqueRun.ReplaceAllStringFunc(text, func(run string) string {
		if uuidValue.MatchString(run) || !digit.MatchString(run) {
			return run
		}
		return redacted
	})
}

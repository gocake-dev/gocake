package view

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// FlashHelper renders the flash messages that controllers queued in the
// session (cakehttp.FlashMessage), CakePHP's FlashHelper. A layout shows
// them with {{(flash).Render "flash"}}.
type FlashHelper struct {
	view *View
}

// Render renders the stack of key ("flash" when empty) and removes it from
// the session, FlashHelper::render. Each message is rendered by its element
// (element/flash/default.html, ...) with the variables message, key,
// element and params. Options are name/value pairs that override what the
// message stored: "element" (a string), "params" (a map[string]any),
// and any other element variables, as PHP's $options + $message.
// A key without messages renders nothing.
//
// The message reaches the element as a string, which html/template
// escapes, unless its params set "escape" to false: then it is
// template.HTML and is written as it is. CakePHP's elements make that
// choice themselves with h(); in Go the helper makes it, so an element
// writes {{.message}} either way.
func (h *FlashHelper) Render(key string, options ...any) (template.HTML, error) {
	if key == "" {
		key = "flash"
	}
	overrides, err := flashRenderOptions(options)
	if err != nil {
		return "", err
	}
	req := h.view.Request()
	if req == nil {
		return "", nil
	}
	var out strings.Builder
	for _, m := range req.Flash().Consume(key) {
		if element, ok := overrides["element"].(string); ok {
			m.Element = element
		}
		if params, ok := overrides["params"].(map[string]any); ok {
			m.Params = params
		}
		vars := flashVars(m)
		for name, value := range overrides {
			vars[name] = value
		}
		if escape, ok := m.Params["escape"].(bool); ok && !escape {
			if message, ok := vars["message"].(string); ok {
				vars["message"] = template.HTML(message) //nolint:gosec // explicitly trusted params.escape=false
			}
		}
		html, err := h.view.Element(h.view.renderContext(), m.Element, vars)
		if err != nil {
			return "", err
		}
		out.WriteString(string(html))
	}
	return template.HTML(out.String()), nil //nolint:gosec // concatenated element output, escaped by html/template
}

func flashRenderOptions(options []any) (map[string]any, error) {
	if len(options)%2 != 0 {
		return nil, fmt.Errorf("flash render: odd number of name/value options")
	}
	overrides := map[string]any{}
	for i := 0; i < len(options); i += 2 {
		name, ok := options[i].(string)
		if !ok {
			return nil, fmt.Errorf("flash render: option name must be a string, not %T", options[i])
		}
		switch name {
		case "element":
			if _, ok := options[i+1].(string); !ok {
				return nil, fmt.Errorf("flash render: element must be a string, not %T", options[i+1])
			}
		case "params":
			if _, ok := options[i+1].(map[string]any); !ok {
				return nil, fmt.Errorf("flash render: params must be a map[string]any, not %T", options[i+1])
			}
		}
		overrides[name] = options[i+1]
	}
	return overrides, nil
}

// flashVars are the element's variables for m.
func flashVars(m cakehttp.FlashEntry) map[string]any {
	var message any = m.Message
	if escape, ok := m.Params["escape"].(bool); ok && !escape {
		message = template.HTML(m.Message) //nolint:gosec // the controller asked for it unescaped with escape=false
	}
	return map[string]any{"message": message, "key": m.Key, "element": m.Element, "params": m.Params}
}

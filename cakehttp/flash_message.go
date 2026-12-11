package cakehttp

import (
	"errors"
	"maps"
	"strings"
)

// FlashOptions are the options of a flash message, CakePHP's FlashMessage
// config and the options of FlashMessage::set. Given to a call, a set field
// overrides the stack's configuration (SetConfig); Params replaces the
// configured params, it is not merged with them.
type FlashOptions struct {
	// Key is the session key under Flash the message is stacked in,
	// "flash" by default; the view renders a key's stack.
	Key string
	// Element is the element that renders the message, below flash/:
	// "default" by default. "Plugin.name" names a plugin's element.
	Element string
	// Plugin is the plugin whose element renders the message; it overrides
	// a plugin named in Element.
	Plugin string
	// Params are handed to the element.
	Params map[string]any
	// Clear replaces the stack instead of adding to it.
	Clear bool
	// NoDuplicate leaves out a message whose text is already on the stack
	// (CakePHP's `duplicate` set to false).
	NoDuplicate bool
	// NoEscape asks the element not to escape the message, by setting the
	// param "escape" to false unless Params set it (CakePHP's `escape`
	// option set to false). Only for messages that are trusted HTML.
	NoEscape bool
}

// MaxFlashMessages is how many messages a key's stack holds. Setting one
// more drops the oldest, so that requests which add a message and never
// show the page (a redirect loop, a client that never follows) cannot grow
// the session without limit. CakePHP's stack has no bound.
const MaxFlashMessages = 20

// FlashEntry is one message of a stack, as the element receives it.
type FlashEntry struct {
	Message string
	Key     string
	Element string
	Params  map[string]any
}

// FlashMessage queues one-time messages in the session for the next page
// to show, CakePHP's FlashMessage. The request carries one
// (ServerRequest.Flash); the FlashComponent of controllers and the Flash
// helper of views use it. A stack is stored in the session under
// "Flash.<key>" as a list of {message, key, element, params} maps, as
// CakePHP stores it.
type FlashMessage struct {
	session *Session
	config  FlashOptions
}

// NewFlashMessage returns the flash message stack of session, with config
// as its configuration.
func NewFlashMessage(session *Session, config FlashOptions) *FlashMessage {
	return &FlashMessage{session: session, config: config}
}

// Config returns the configuration: the options every message starts
// from.
func (f *FlashMessage) Config() FlashOptions { return f.config }

// SetConfig replaces the configuration.
func (f *FlashMessage) SetConfig(config FlashOptions) { f.config = config }

// options is `$options += $this->getConfig()` with CakePHP's defaults.
func (f *FlashMessage) options(opts []FlashOptions) FlashOptions {
	var o FlashOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	c := f.config
	o.Key = firstNonEmpty(o.Key, c.Key, "flash")
	o.Element = firstNonEmpty(o.Element, c.Element, "default")
	o.Plugin = firstNonEmpty(o.Plugin, c.Plugin)
	if o.Params == nil {
		o.Params = c.Params
	}
	o.Clear = o.Clear || c.Clear
	o.NoDuplicate = o.NoDuplicate || c.NoDuplicate
	o.NoEscape = o.NoEscape || c.NoEscape
	return o
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Set adds message to its stack (FlashMessage::set). The element is
// "flash/<element>", or "<Plugin>.flash/<element>" for a plugin's. A stack
// keeps the last MaxFlashMessages messages.
func (f *FlashMessage) Set(message string, opts ...FlashOptions) {
	o := f.options(opts)
	params := maps.Clone(o.Params)
	if params == nil {
		params = map[string]any{}
	}
	if _, ok := params["escape"]; o.NoEscape && !ok {
		params["escape"] = false
	}
	plugin, element := "", o.Element
	if i := strings.Index(element, "."); i >= 0 {
		plugin, element = element[:i], element[i+1:]
	}
	if o.Plugin != "" {
		plugin = o.Plugin
	}
	element = "flash/" + element
	if plugin != "" {
		element = plugin + "." + element
	}
	var stack []any
	if !o.Clear {
		stack = entriesAsList(f.session.Read("Flash." + o.Key))
	}
	if o.NoDuplicate {
		for _, e := range stack {
			if m, ok := e.(map[string]any); ok && m["message"] == message {
				return
			}
		}
	}
	if n := len(stack) - (MaxFlashMessages - 1); n > 0 {
		stack = stack[n:]
	}
	stack = append(stack, map[string]any{
		"message": message,
		"key":     o.Key,
		"element": element,
		"params":  params,
	})
	f.session.Write("Flash."+o.Key, stack)
}

// entriesAsList is PHP's (array) cast of a stored stack.
func entriesAsList(v any) []any {
	switch s := v.(type) {
	case nil:
		return nil
	case []any:
		return append([]any(nil), s...)
	default:
		return []any{s}
	}
}

// SetError adds the message of err to its stack, with the element "error"
// unless the options name one, and the param "code" set to the error's
// HTTP status when it has one (FlashMessage::setExceptionMessage).
func (f *FlashMessage) SetError(err error, opts ...FlashOptions) {
	var o FlashOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Element == "" {
		o.Element = "error"
	}
	if _, ok := o.Params["code"]; !ok {
		o.Params = maps.Clone(o.Params)
		if o.Params == nil {
			o.Params = map[string]any{}
		}
		var code any
		if sc, ok := errors.AsType[StatusCoder](err); ok {
			code = sc.StatusCode()
		}
		o.Params["code"] = code
	}
	f.Set(err.Error(), o)
}

// Success adds message with the element "success"; an element in the
// options is ignored.
func (f *FlashMessage) Success(message string, opts ...FlashOptions) {
	f.setElement("success", message, opts)
}

// Error adds message with the element "error".
func (f *FlashMessage) Error(message string, opts ...FlashOptions) {
	f.setElement("error", message, opts)
}

// Warning adds message with the element "warning".
func (f *FlashMessage) Warning(message string, opts ...FlashOptions) {
	f.setElement("warning", message, opts)
}

// Info adds message with the element "info".
func (f *FlashMessage) Info(message string, opts ...FlashOptions) {
	f.setElement("info", message, opts)
}

func (f *FlashMessage) setElement(element, message string, opts []FlashOptions) {
	var o FlashOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Element = element
	f.Set(message, o)
}

// Consume returns the stack of key and removes it from the session; nil
// when there is none (FlashMessage::consume).
func (f *FlashMessage) Consume(key string) []FlashEntry {
	v := f.session.Consume("Flash." + key)
	if v == nil {
		return nil
	}
	list := entriesAsList(v)
	entries := make([]FlashEntry, 0, len(list))
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		entry := FlashEntry{}
		entry.Message, _ = m["message"].(string)
		entry.Key, _ = m["key"].(string)
		entry.Element, _ = m["element"].(string)
		entry.Params, _ = m["params"].(map[string]any)
		if entry.Params == nil {
			entry.Params = map[string]any{}
		}
		entries = append(entries, entry)
	}
	return entries
}

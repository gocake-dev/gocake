package controller

import (
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// FlashComponent queues flash messages for the next page a controller
// renders or redirects to, CakePHP's FlashComponent. It works on the
// request's cakehttp.FlashMessage; BaseController.Flash returns it:
//
//	c.Flash().Success("The article has been saved.")
type FlashComponent struct {
	base  BaseComponent
	flash *cakehttp.FlashMessage
}

func (f *FlashComponent) baseComponent() *BaseComponent { return &f.base }

// NewFlashComponent returns the component for the flash messages of req.
func NewFlashComponent(req *cakehttp.ServerRequest) *FlashComponent {
	var fm *cakehttp.FlashMessage
	if req != nil {
		fm = req.Flash()
	}
	return &FlashComponent{flash: fm}
}

func newFlashComponentFromRegistry(registry *ComponentRegistry, config map[string]any) (Component, error) {
	var req *cakehttp.ServerRequest
	if registry != nil && registry.Controller() != nil {
		req = registry.Controller().baseController().Request()
	}
	f := NewFlashComponent(req)
	if err := f.base.Init(f, registry, nil, config, nil); err != nil {
		return nil, err
	}
	if f.flash != nil && len(config) > 0 {
		opts := f.flash.Config()
		if v, ok := config["key"].(string); ok {
			opts.Key = v
		}
		if v, ok := config["element"].(string); ok {
			opts.Element = v
		}
		if v, ok := config["plugin"].(string); ok {
			opts.Plugin = v
		}
		if v, ok := config["params"].(map[string]any); ok {
			opts.Params = v
		}
		if v, ok := config["clear"].(bool); ok {
			opts.Clear = v
		}
		if v, ok := config["duplicate"].(bool); ok {
			opts.NoDuplicate = !v
		}
		if v, ok := config["escape"].(bool); ok {
			opts.NoEscape = !v
		}
		f.flash.SetConfig(opts)
	}
	return f, nil
}

// Config returns the configuration of the request's flash messages.
func (f *FlashComponent) Config() cakehttp.FlashOptions { return f.flash.Config() }

// SetConfig sets the configuration of the request's flash messages: the
// options every message starts from.
func (f *FlashComponent) SetConfig(config cakehttp.FlashOptions) { f.flash.SetConfig(config) }

// Set queues message (FlashComponent::set with a string).
func (f *FlashComponent) Set(message string, opts ...cakehttp.FlashOptions) {
	f.flash.Set(message, opts...)
}

// SetError queues the message of err with the element "error" and its
// status as the param "code" (FlashComponent::set with an exception).
func (f *FlashComponent) SetError(err error, opts ...cakehttp.FlashOptions) {
	f.flash.SetError(err, opts...)
}

// Success queues message with the element "success".
func (f *FlashComponent) Success(message string, opts ...cakehttp.FlashOptions) {
	f.Call("success", message, opts...)
}

// Error queues message with the element "error".
func (f *FlashComponent) Error(message string, opts ...cakehttp.FlashOptions) {
	f.Call("error", message, opts...)
}

// Warning queues message with the element "warning".
func (f *FlashComponent) Warning(message string, opts ...cakehttp.FlashOptions) {
	f.Call("warning", message, opts...)
}

// Info queues message with the element "info".
func (f *FlashComponent) Info(message string, opts ...cakehttp.FlashOptions) {
	f.Call("info", message, opts...)
}

// Call queues message with the element named after method, underscored,
// as FlashComponent::__call does for $this->Flash->myMessage(...): the
// element of the options is ignored, and their Plugin names the plugin
// whose element it is.
func (f *FlashComponent) Call(method, message string, opts ...cakehttp.FlashOptions) {
	var o cakehttp.FlashOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Element = utility.Underscore(method)
	if o.Plugin != "" {
		o.Element = o.Plugin + "." + o.Element
		o.Plugin = ""
	}
	f.flash.Set(message, o)
}

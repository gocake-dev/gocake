package view

import (
	"embed"
	"fmt"
	"io/fs"
	"time"
)

// BootstrapVersion is the version of Bootstrap the framework embeds.
const BootstrapVersion = "5.3.9"

// The URL paths of the embedded Bootstrap files, as a layout links them
// when the application serves Assets at its root. The version is part of
// the path, so the files can be cached for AssetCacheTime: an upgrade
// changes the URL.
const (
	BootstrapCSS = "/bootstrap/" + BootstrapVersion + "/bootstrap.min.css"
	BootstrapJS  = "/bootstrap/" + BootstrapVersion + "/bootstrap.bundle.min.js"
)

// ConfirmScript is the URL path of the framework's script that asks
// before an element with data-confirm-message acts (FormHelper's "confirm"
// option). The bootstrap template set's Button and PostButton write no
// inline onclick handler, so a layout using it links this file after
// BootstrapJS. PostLink still writes an onclick (a link cannot submit a
// form without one): a page under a strict Content-Security-Policy deletes
// with PostButton. The number in
// the path changes whenever the file does, as Bootstrap's version does.
const ConfirmScript = "/gocake/1/confirm.js"

// AssetURL returns the versioned URL path of a built-in framework asset by
// logical name so layouts do not hardcode asset version strings:
//
//   - "bootstrap", "bootstrap.css": BootstrapCSS
//   - "bootstrap.js": BootstrapJS
//   - "confirm", "confirm.js": ConfirmScript
//
// Templates can call this via the built-in {{asset "..."}} function, which
// also prepends the request's mount base path when mounted under a prefix.
func AssetURL(name string) (string, error) {
	switch name {
	case "bootstrap", "bootstrap.css":
		return BootstrapCSS, nil
	case "bootstrap.js":
		return BootstrapJS, nil
	case "confirm", "confirm.js":
		return ConfirmScript, nil
	default:
		return "", fmt.Errorf("view: unknown framework asset %q", name)
	}
}

// AssetCacheTime is how long a browser may keep a file of Assets.
const AssetCacheTime = 365 * 24 * time.Hour

//go:embed webroot
var webroot embed.FS

// Assets is the framework's own webroot: the compiled Bootstrap
// stylesheet and JavaScript bundle (copies of third_party/bootstrap),
// under bootstrap/<version>/, and ConfirmScript. An application serves it
// with
//
//	routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime})
//
// next to the middleware for its own webroot, and its layout links
// BootstrapCSS, BootstrapJS and ConfirmScript. The files carry no modification time.
func Assets() fs.FS {
	sub, err := fs.Sub(webroot, "webroot")
	if err != nil {
		// "webroot" is a valid path embedded above; Sub cannot fail.
		panic(err)
	}
	return sub
}

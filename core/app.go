package core

import "strings"

// ClassNames resolves the short names an application writes ("Posts",
// "Blog.Comments", "Admin/Users") to the full names of registered types
// and back, as CakePHP's App::className and App::shortName do for PHP
// classes. Go cannot look a type up by name at run time, so the names are
// those of a registry (the backslash-separated form CakePHP uses, such as
// `App\Controller\PostsController`) and Exists is the registry's lookup.
type ClassNames struct {
	// Namespace is the application's namespace (CakePHP's App.namespace);
	// empty when unset.
	Namespace string
	// Exists reports whether a full name is registered.
	Exists func(name string) bool
}

// ClassName returns the full name of class of the given type ("Controller",
// "Model/Table", a slash path) with suffix appended. A name containing a
// backslash is already full and is returned if it exists. A "Plugin.Name"
// is looked up in the plugin's namespace only; any other name in the
// application's namespace, then in "Cake". The bool is false when nothing
// is registered under the name.
func (c ClassNames) ClassName(class, typ, suffix string) (string, bool) {
	if c.Exists == nil {
		return "", false
	}
	if strings.Contains(class, `\`) {
		if c.Exists(class) {
			return class, true
		}
		return "", false
	}
	plugin, name := PluginSplit(class, false, "")
	full := `\` + strings.ReplaceAll(typ+`\`+name, "/", `\`) + suffix
	base := plugin
	if base == "" {
		base = c.Namespace
	}
	if base != "" {
		base = strings.ReplaceAll(strings.TrimRight(base, `\`), "/", `\`)
		if c.Exists(base + full) {
			return base + full, true
		}
	}
	if plugin != "" || !c.Exists("Cake"+full) {
		return "", false
	}
	return "Cake" + full, true
}

// ShortName is the inverse of ClassName: the name an application writes
// for the full name class of the given type, its last len(suffix) bytes
// removed.Names in the
// application's namespace and in "Cake" come back without a plugin; other
// namespaces become the plugin ("Vendor/Plugin.Name"). A class that is not
// of the type is returned with its backslashes turned into slashes.
func (c ClassNames) ShortName(class, typ, suffix string) string {
	class = strings.ReplaceAll(class, `\`, "/")
	typ = "/" + typ + "/"
	pos := strings.LastIndex(class, typ)
	if pos < 0 {
		return class
	}
	plugin := class[:pos]
	name := class[pos+len(typ):]
	if suffix != "" {
		// Cut as many bytes as the suffix has, whether or not they match.
		name = name[:max(len(name)-len(suffix), 0)]
	}
	if plugin == "Cake" || plugin == strings.ReplaceAll(c.Namespace, `\`, "/") {
		return name
	}
	return plugin + "." + name
}

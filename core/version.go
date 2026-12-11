package core

import "runtime/debug"

// ModulePath is the import path of gocake's module.
const ModulePath = "github.com/gocake-dev/gocake"

// UnknownVersion is what Version returns when the build does not record
// gocake's version.
const UnknownVersion = "unknown"

// Version returns the version of gocake the running program was built with
// ("v1.2.3"), read from the build information Go embeds in a binary. It is
// UnknownVersion when the program was not built from a released module: in
// gocake's own tests, or with a replace directive pointing at a checkout. It
// ports CakePHP's Configure::version, which reads the version from the
// framework's config/config.php and also says "unknown" when it cannot.
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return UnknownVersion
	}
	return versionFrom(info)
}

// versionFrom finds gocake's version in info: a dependency of the main
// module, or the main module itself.
func versionFrom(info *debug.BuildInfo) string {
	if info.Main.Path == ModulePath {
		return knownVersion(info.Main.Version)
	}
	for _, dep := range info.Deps {
		if dep.Path != ModulePath {
			continue
		}
		if dep.Replace != nil {
			return knownVersion(dep.Replace.Version)
		}
		return knownVersion(dep.Version)
	}
	return UnknownVersion
}

// knownVersion returns v, or UnknownVersion for the empty version and the
// "(devel)" Go reports for a module built from a working tree.
func knownVersion(v string) string {
	if v == "" || v == "(devel)" {
		return UnknownVersion
	}
	return v
}

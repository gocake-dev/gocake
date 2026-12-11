package command

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility"
)

type pluginAssetTarget struct {
	plugin     string
	srcPath    string
	destDir    string
	link       string
	namespaced bool
}

type pluginAssets struct {
	plugins *core.PluginCollection
	wwwRoot string
}

func (a *pluginAssets) collection() *core.PluginCollection {
	if a.plugins != nil {
		return a.plugins
	}
	return core.AppPlugins()
}

func (a *pluginAssets) list(io *console.ConsoleIo, name string) []pluginAssetTarget {
	col := a.collection()
	var names []string
	if name == "" {
		names = col.Loaded()
	} else {
		names = []string{name}
	}

	var targets []pluginAssetTarget
	for _, pluginName := range names {
		p, err := col.Get(pluginName)
		if err != nil {
			continue
		}
		src := filepath.Join(p.Path(), "webroot")
		info, err := os.Stat(src)
		if err != nil || !info.IsDir() {
			io.Verbose("")
			io.Verbose(fmt.Sprintf("Skipping plugin %s. It does not have webroot folder.", pluginName))
			continue
		}

		link := utility.Underscore(pluginName)
		destDir := a.wwwRoot
		namespaced := false
		if strings.Contains(link, "/") {
			namespaced = true
			parts := strings.Split(link, "/")
			link = parts[len(parts)-1]
			destDir = filepath.Join(append([]string{a.wwwRoot}, parts[:len(parts)-1]...)...)
		}

		targets = append(targets, pluginAssetTarget{
			plugin:     pluginName,
			srcPath:    src,
			destDir:    destDir,
			link:       link,
			namespaced: namespaced,
		})
	}
	return targets
}

func (a *pluginAssets) process(io *console.ConsoleIo, targets []pluginAssetTarget, copyMode, overwrite, relative bool) {
	for _, cfg := range targets {
		io.Out()
		io.Out("For plugin: " + cfg.plugin)
		io.Hr(0, 0)

		if cfg.namespaced {
			if info, err := os.Stat(cfg.destDir); err != nil || !info.IsDir() {
				if !createAssetDir(io, cfg.destDir) {
					continue
				}
			}
		}

		dest := filepath.Join(cfg.destDir, cfg.link)
		if copyMode {
			if (isSymlink(dest) || overwrite) && !removeAsset(io, cfg) {
				continue
			}
			if _, err := os.Lstat(dest); err == nil {
				io.Verbose(dest + " already exists")
			} else {
				copyAssetDir(io, cfg.srcPath, dest)
			}
			continue
		}

		if overwrite && pathExists(dest) {
			if !removeAsset(io, cfg) {
				continue
			}
		}

		if createSymlink(io, cfg.srcPath, dest, relative) {
			continue
		}

		if isSymlinkValid(cfg.srcPath, dest) {
			io.Verbose(dest + " already exists")
			continue
		}

		if !removeAsset(io, cfg) {
			continue
		}

		createSymlink(io, cfg.srcPath, dest, relative)
	}

	io.Out()
	io.Out("Done")
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func createAssetDir(io *console.ConsoleIo, dir string) bool {
	if err := os.MkdirAll(dir, 0o777); err != nil { //nolint:gosec // asset directories follow the user's umask
		io.Error("Failed creating directory " + dir)
		return false
	}
	io.Out("Created directory " + dir)
	return true
}

func createSymlink(io *console.ConsoleIo, target, link string, relative bool) bool {
	if relative {
		rel, err := makeRelativeSymlinkTarget(link, target)
		if err != nil {
			io.Error(err.Error())
			return false
		}
		target = rel
	}
	if err := os.Symlink(target, link); err != nil {
		return false
	}
	io.Out("Created symlink " + link)
	return true
}

func makeRelativeSymlinkTarget(link, target string) (string, error) {
	fromDir := filepath.Dir(link)
	if info, err := os.Stat(link); err == nil && info.IsDir() {
		fromDir = link
	}
	fromReal, err := filepath.EvalSymlinks(fromDir)
	if err != nil {
		return "", fmt.Errorf("invalid symlink base path %q: %w", fromDir, err)
	}
	toReal, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", fmt.Errorf("invalid symlink target path %q: %w", target, err)
	}
	return filepath.Rel(fromReal, toReal)
}

func isSymlinkValid(target, link string) bool {
	if !isSymlink(link) {
		return false
	}
	linked, err := os.Readlink(link)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(linked) {
		linked = filepath.Join(filepath.Dir(link), linked)
	}
	targetReal, err1 := filepath.EvalSymlinks(target)
	linkedReal, err2 := filepath.EvalSymlinks(linked)
	return err1 == nil && err2 == nil && targetReal == linkedReal
}

func removeAsset(io *console.ConsoleIo, cfg pluginAssetTarget) bool {
	if cfg.namespaced {
		if info, err := os.Stat(cfg.destDir); err != nil || !info.IsDir() {
			return true
		}
	}
	dest := filepath.Join(cfg.destDir, cfg.link)
	if isSymlink(dest) {
		if err := os.Remove(dest); err != nil {
			io.Error("Failed to unlink " + dest)
			return false
		}
		io.Out("Unlinked " + dest)
		return true
	}
	if !pathExists(dest) {
		return true
	}
	if err := os.RemoveAll(dest); err != nil {
		io.Error("Failed to delete " + dest)
		return false
	}
	io.Out("Deleted " + dest)
	return true
}

func copyAssetDir(io *console.ConsoleIo, src, dst string) bool {
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o777) //nolint:gosec // asset directories follow the user's umask
		}
		return copyFileContents(path, target)
	})
	if err != nil {
		io.Error("Error copying assets to directory " + dst)
		return false
	}
	io.Out("Copied assets to directory " + dst)
	return true
}

func copyFileContents(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- copies plugin asset files configured by the application
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	if err := os.MkdirAll(filepath.Dir(dst), 0o777); err != nil { //nolint:gosec // asset directories follow the user's umask
		return err
	}
	out, err := os.Create(dst) // #nosec G304 -- destination is inside the configured webroot
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// PluginAssetsCopyCommand copies plugin webroot assets into the application's
// webroot (`cake plugin assets copy [name] [--overwrite]`), porting CakePHP's
// PluginAssetsCopyCommand.
type PluginAssetsCopyCommand struct {
	Command
	assets pluginAssets
}

// NewPluginAssetsCopyCommand creates a PluginAssetsCopyCommand targeting wwwRoot.
func NewPluginAssetsCopyCommand(plugins *core.PluginCollection, wwwRoot string) *PluginAssetsCopyCommand {
	return &PluginAssetsCopyCommand{assets: pluginAssets{plugins: plugins, wwwRoot: wwwRoot}}
}

// Description describes the command in the help listing.
func (c *PluginAssetsCopyCommand) Description() string {
	return "Copy plugin assets to app's webroot."
}

// BuildOptionParser defines the optional plugin name argument and --overwrite.
func (c *PluginAssetsCopyCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name: "name",
			Help: "A specific plugin you want to copy assets for.",
		}).
		AddOption(console.OptionConfig{
			Name:    "overwrite",
			Help:    "Overwrite existing symlink / folder / files.",
			Boolean: true,
		})
}

// Execute copies plugin assets into the webroot.
func (c *PluginAssetsCopyCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	overwrite, _ := args.BooleanOption("overwrite")
	c.assets.process(io, c.assets.list(io, name), true, overwrite, false)
	return console.CodeSuccess, nil
}

// PluginAssetsSymlinkCommand symlinks plugin webroot assets into the
// application's webroot (`cake plugin assets symlink [name] [--overwrite] [--relative]`),
// porting CakePHP's PluginAssetsSymlinkCommand.
type PluginAssetsSymlinkCommand struct {
	Command
	assets pluginAssets
}

// NewPluginAssetsSymlinkCommand creates a PluginAssetsSymlinkCommand targeting wwwRoot.
func NewPluginAssetsSymlinkCommand(plugins *core.PluginCollection, wwwRoot string) *PluginAssetsSymlinkCommand {
	return &PluginAssetsSymlinkCommand{assets: pluginAssets{plugins: plugins, wwwRoot: wwwRoot}}
}

// Description describes the command in the help listing.
func (c *PluginAssetsSymlinkCommand) Description() string {
	return "Symlink (copy as fallback) plugin assets to app's webroot."
}

// BuildOptionParser defines the optional plugin name argument, --overwrite, and --relative.
func (c *PluginAssetsSymlinkCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name: "name",
			Help: "A specific plugin you want to symlink assets for.",
		}).
		AddOptions(
			console.OptionConfig{
				Name:    "overwrite",
				Help:    "Overwrite existing symlink / folder / files.",
				Boolean: true,
			},
			console.OptionConfig{
				Name:    "relative",
				Help:    "If symlink should be relative.",
				Boolean: true,
			},
		)
}

// Execute symlinks plugin assets into the webroot.
func (c *PluginAssetsSymlinkCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	overwrite, _ := args.BooleanOption("overwrite")
	relative, _ := args.BooleanOption("relative")
	c.assets.process(io, c.assets.list(io, name), false, overwrite, relative)
	return console.CodeSuccess, nil
}

// PluginAssetsRemoveCommand removes plugin asset symlinks or directories from
// the application's webroot (`cake plugin assets remove [name]`), porting
// CakePHP's PluginAssetsRemoveCommand.
type PluginAssetsRemoveCommand struct {
	Command
	assets pluginAssets
}

// NewPluginAssetsRemoveCommand creates a PluginAssetsRemoveCommand targeting wwwRoot.
func NewPluginAssetsRemoveCommand(plugins *core.PluginCollection, wwwRoot string) *PluginAssetsRemoveCommand {
	return &PluginAssetsRemoveCommand{assets: pluginAssets{plugins: plugins, wwwRoot: wwwRoot}}
}

// Description describes the command in the help listing.
func (c *PluginAssetsRemoveCommand) Description() string {
	return "Remove plugin assets from app's webroot."
}

// BuildOptionParser defines the optional plugin name argument.
func (c *PluginAssetsRemoveCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{
			Name: "name",
			Help: "A specific plugin you want to remove.",
		})
}

// Execute removes plugin assets from the webroot.
func (c *PluginAssetsRemoveCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	for _, cfg := range c.assets.list(io, name) {
		io.Out()
		io.Out("For plugin: " + cfg.plugin)
		io.Hr(0, 0)
		removeAsset(io, cfg)
	}
	io.Out()
	io.Out("Done")
	return console.CodeSuccess, nil
}

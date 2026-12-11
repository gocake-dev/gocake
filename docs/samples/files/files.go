// Package files is the sample of the files section of the documentation's
// utility page: listing a tree by glob, searching with a Finder and
// publishing a directory.
package files

import (
	"context"
	"path/filepath"

	"github.com/gocake-dev/gocake/utility/cakefs"
)

// Templates lists the files below dir whose path relative to dir matches
// glob, as forward-slash paths relative to dir.
func Templates(ctx context.Context, dir, glob string) ([]string, error) {
	var out []string
	isFile := func(f cakefs.File) bool { return f.IsFile() }
	for f, err := range cakefs.FindRecursive(ctx, dir, isFile) {
		if err != nil {
			return nil, err
		}
		rel := cakefs.MakeRelative(f.Path, dir)
		if cakefs.Matches(glob, rel) {
			out = append(out, rel)
		}
	}
	return out, nil
}

// Publish replaces target with a copy of source and records where the
// copy came from in a file next to it.
func Publish(ctx context.Context, source, target string) error {
	if err := cakefs.DeleteDir(ctx, target); err != nil {
		return err
	}
	if err := cakefs.CopyDir(ctx, source, target); err != nil {
		return err
	}
	return cakefs.DumpFile(ctx, filepath.Join(target, ".published"), source+"\n")
}

// Sources lists the Go files below each of dirs that are not tests,
// skipping vendor and testdata directories and anything hidden.
func Sources(ctx context.Context, dirs ...string) ([]string, error) {
	finder := new(cakefs.Finder).Name("*.go").NotName("*_test.go").
		Exclude("vendor").Exclude("testdata")
	for _, dir := range dirs {
		finder.In(dir)
	}
	var out []string
	for f, err := range finder.Files(ctx) {
		if err != nil {
			return nil, err
		}
		out = append(out, f.Path)
	}
	return out, nil
}
